package auth

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

const (
	CLIAccessPrefix  = "wbr_cli_"
	CLIRefreshPrefix = "wbr_clr_"
	CLIAccessTTL     = 12 * time.Hour
	CLIRefreshTTL    = 30 * 24 * time.Hour
	CLIDeviceTTL     = 15 * time.Minute
)

// CLICredential is a laptop session. It can apply manifests and write secrets. It cannot approve.
type CLICredential struct {
	ID        string
	ExpiresAt time.Time
	RevokedAt *time.Time
}

// StartCLIDevice begins a device-code login. The panel URL is chosen by the client, not this function.
func (a *Account) StartCLIDevice() (deviceCode, userCode string, expires time.Time, err error) {
	deviceCode, deviceHash, err := NewToken(32)
	if err != nil {
		return "", "", time.Time{}, err
	}
	userCode, err = newUserCode()
	if err != nil {
		return "", "", time.Time{}, err
	}
	id, _, err := NewToken(16)
	if err != nil {
		return "", "", time.Time{}, err
	}
	now := a.now()
	expires = now.Add(CLIDeviceTTL)
	_, err = a.DB.Exec(
		`INSERT INTO cli_devices (id, device_hash, user_code, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		id, deviceHash, userCode, now.Format(time.RFC3339Nano), expires.Format(time.RFC3339Nano),
	)
	if err != nil {
		return "", "", time.Time{}, err
	}
	return deviceCode, userCode, expires, nil
}

// ApproveCLIDevice marks a device as signed in. Caller must already have passed password and TOTP.
func (a *Account) ApproveCLIDevice(userCode string) error {
	userCode = normalizeUserCode(userCode)
	if userCode == "" {
		return fmt.Errorf("user code is required")
	}
	now := a.now()
	res, err := a.DB.Exec(
		`UPDATE cli_devices SET approved_at = ? WHERE user_code = ? AND approved_at IS NULL AND expires_at > ?`,
		now.Format(time.RFC3339Nano), userCode, now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return fmt.Errorf("device code not found or expired")
	}
	return nil
}

// ExchangeCLIDevice returns an access token and a refresh token once the device is approved.
func (a *Account) ExchangeCLIDevice(deviceCode string) (access, refresh string, exp time.Time, err error) {
	hash := HashToken(deviceCode)
	var id, approved sql.NullString
	var expires string
	err = a.DB.QueryRow(
		`SELECT id, approved_at, expires_at FROM cli_devices WHERE device_hash = ?`, hash,
	).Scan(&id, &approved, &expires)
	if err == sql.ErrNoRows {
		return "", "", time.Time{}, fmt.Errorf("device code not found")
	}
	if err != nil {
		return "", "", time.Time{}, err
	}
	expAt, _ := time.Parse(time.RFC3339Nano, expires)
	if a.now().After(expAt) {
		return "", "", time.Time{}, fmt.Errorf("device code expired")
	}
	if !approved.Valid || approved.String == "" {
		return "", "", time.Time{}, fmt.Errorf("authorization pending")
	}
	access, accessHash, err := NewToken(32)
	if err != nil {
		return "", "", time.Time{}, err
	}
	refresh, refreshHash, err := NewToken(32)
	if err != nil {
		return "", "", time.Time{}, err
	}
	access = CLIAccessPrefix + access
	refresh = CLIRefreshPrefix + refresh
	accessHash = HashToken(access)
	refreshHash = HashToken(refresh)
	now := a.now()
	accessExp := now.Add(CLIAccessTTL)
	refreshExp := now.Add(CLIRefreshTTL)
	credID, _, err := NewToken(16)
	if err != nil {
		return "", "", time.Time{}, err
	}
	tx, err := a.DB.Begin()
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(
		`INSERT INTO cli_credentials (id, token_hash, refresh_hash, created_at, expires_at, refresh_expires_at) VALUES (?, ?, ?, ?, ?, ?)`,
		credID, accessHash, refreshHash, now.Format(time.RFC3339Nano), accessExp.Format(time.RFC3339Nano), refreshExp.Format(time.RFC3339Nano),
	); err != nil {
		return "", "", time.Time{}, err
	}
	if _, err := tx.Exec(`UPDATE cli_devices SET credential_id = ? WHERE id = ?`, credID, id.String); err != nil {
		return "", "", time.Time{}, err
	}
	if err := tx.Commit(); err != nil {
		return "", "", time.Time{}, err
	}
	return access, refresh, accessExp, nil
}

// LookupCLI validates an access token.
func (a *Account) LookupCLI(plain string) (*CLICredential, error) {
	if !strings.HasPrefix(plain, CLIAccessPrefix) {
		return nil, fmt.Errorf("not a cli token")
	}
	return a.lookupCLIHash(HashToken(plain), false)
}

// RefreshCLI rotates an access token. The refresh token stays until it expires or logout.
func (a *Account) RefreshCLI(refresh string) (access string, exp time.Time, err error) {
	if !strings.HasPrefix(refresh, CLIRefreshPrefix) {
		return "", time.Time{}, fmt.Errorf("not a refresh token")
	}
	cred, err := a.lookupCLIHash(HashToken(refresh), true)
	if err != nil {
		return "", time.Time{}, err
	}
	access, accessHash, err := NewToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	access = CLIAccessPrefix + access
	accessHash = HashToken(access)
	now := a.now()
	exp = now.Add(CLIAccessTTL)
	_, err = a.DB.Exec(`UPDATE cli_credentials SET token_hash = ?, expires_at = ? WHERE id = ?`, accessHash, exp.Format(time.RFC3339Nano), cred.ID)
	return access, exp, err
}

// RevokeCLI revokes the credential for an access or refresh token.
func (a *Account) RevokeCLI(plain string) error {
	var col string
	switch {
	case strings.HasPrefix(plain, CLIAccessPrefix):
		col = "token_hash"
	case strings.HasPrefix(plain, CLIRefreshPrefix):
		col = "refresh_hash"
	default:
		return fmt.Errorf("not a cli token")
	}
	now := a.now().Format(time.RFC3339Nano)
	_, err := a.DB.Exec(`UPDATE cli_credentials SET revoked_at = ? WHERE `+col+` = ? AND revoked_at IS NULL`, now, HashToken(plain))
	return err
}

func (a *Account) lookupCLIHash(hash string, refresh bool) (*CLICredential, error) {
	col := "token_hash"
	expCol := "expires_at"
	if refresh {
		col = "refresh_hash"
		expCol = "refresh_expires_at"
	}
	row := a.DB.QueryRow(`SELECT id, `+expCol+`, revoked_at FROM cli_credentials WHERE `+col+` = ?`, hash)
	var c CLICredential
	var exp string
	var revoked sql.NullString
	if err := row.Scan(&c.ID, &exp, &revoked); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("invalid cli token")
		}
		return nil, err
	}
	if revoked.Valid && revoked.String != "" {
		return nil, fmt.Errorf("cli token revoked")
	}
	var err error
	if c.ExpiresAt, err = time.Parse(time.RFC3339Nano, exp); err != nil {
		c.ExpiresAt, _ = time.Parse(time.RFC3339, exp)
	}
	if a.now().After(c.ExpiresAt) {
		return nil, fmt.Errorf("cli token expired")
	}
	return &c, nil
}

func newUserCode() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, 8)
	for i := range b {
		out[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(out[:4]) + "-" + string(out[4:]), nil
}

func normalizeUserCode(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "")
	if len(s) == 8 && !strings.Contains(s, "-") {
		s = s[:4] + "-" + s[4:]
	}
	return s
}
