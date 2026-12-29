package auth_test

import (
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/weborpanel/webor/internal/auth"
	"github.com/weborpanel/webor/internal/config"
)

func TestStepUpUsesPasswordThenTOTP(t *testing.T) {
	db, err := config.OpenDB(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acct := &auth.Account{DB: db}
	plain, _, err := acct.EnsureSetupToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := acct.CompleteSetup(plain, "admin@example.com", "correct-horse"); err != nil {
		t.Fatal(err)
	}

	if m, _ := acct.StepUpMethod(); m != auth.StepUpPassword {
		t.Fatalf("method without 2FA = %q", m)
	}
	if err := acct.VerifyStepUp("wrong", "127.0.0.1"); err == nil {
		t.Fatal("wrong password accepted")
	}
	if err := acct.VerifyStepUp("correct-horse", "127.0.0.1"); err != nil {
		t.Fatalf("password: %v", err)
	}

	secret, _, err := acct.BeginTOTPEnrollment("Webor")
	if err != nil {
		t.Fatal(err)
	}
	code, err := totp.GenerateCode(secret, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if err := acct.ConfirmTOTP(code); err != nil {
		t.Fatal(err)
	}
	if m, _ := acct.StepUpMethod(); m != auth.StepUpTOTP {
		t.Fatalf("method with 2FA = %q", m)
	}
	if err := acct.VerifyStepUp("correct-horse", "127.0.0.1"); err == nil {
		t.Fatal("password accepted once 2FA is on")
	}
	if err := acct.VerifyStepUp(code, "127.0.0.1"); err != nil {
		t.Fatalf("totp: %v", err)
	}
}
