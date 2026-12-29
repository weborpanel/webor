package auth

import (
	"fmt"
	"strings"
)

const (
	StepUpPassword = "password"
	StepUpTOTP     = "totp"
)

// StepUpMethod is what VerifyStepUp expects: the authenticator code when 2FA
// is on, otherwise the account password.
func (a *Account) StepUpMethod() (string, error) {
	adm, err := a.GetAdmin()
	if err != nil {
		return "", err
	}
	if adm.TOTPConfirmed {
		return StepUpTOTP, nil
	}
	return StepUpPassword, nil
}

// VerifyStepUp re-checks the signed-in admin before a sensitive read. It
// shares the login rate limit so it cannot be used to guess the password.
func (a *Account) VerifyStepUp(secret, ip string) error {
	adm, err := a.GetAdmin()
	if err != nil {
		return fmt.Errorf("invalid credentials")
	}
	key := ip + "|" + adm.Email
	if err := a.AllowLogin(key); err != nil {
		return err
	}
	var ok bool
	if adm.TOTPConfirmed {
		ok = ValidateTOTP(adm.TOTPSecret, strings.TrimSpace(secret))
	} else {
		ok = secret != "" && CheckPassword(adm.PasswordHash, secret)
	}
	_ = a.RecordLoginAttempt(key, ok)
	if !ok {
		if adm.TOTPConfirmed {
			return fmt.Errorf("invalid authenticator code")
		}
		return fmt.Errorf("wrong password")
	}
	return nil
}
