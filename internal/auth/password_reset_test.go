package auth

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/utils/tokenGen"
	"github.com/google/uuid"
)

func TestNormalizeEmail(t *testing.T) {
	if got, err := NormalizeEmail("  Owner@Example.COM "); err != nil || got != "owner@example.com" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "owner", "Owner <owner@example.com>", "a@b.com\r\nBcc: x@y.com", strings.Repeat("a", 250) + "@b.com"} {
		if _, err := NormalizeEmail(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestCheckFrontendURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://app.example.com":       true,
		"http://localhost:3000":         true,
		"http://app.example.com":        false,
		"http://localhost.evil.com":     false,
		"javascript:alert(1)":           false,
		"https://app.example.com#token": false,
		"":                              false,
	} {
		if err := CheckFrontendURL(raw); (err == nil) != ok {
			t.Errorf("%q: err = %v, want ok = %v", raw, err, ok)
		}
	}
}

func TestResetToken(t *testing.T) {
	a, hash, err := newResetToken()
	if err != nil {
		t.Fatal(err)
	}
	b, _, _ := newResetToken()
	if a == b || len(a) != 43 || !bytes.Equal(hash, hashResetToken(a)) || bytes.Equal(hash, hashResetToken(b)) {
		t.Fatalf("bad tokens: %q %q", a, b)
	}
}

func TestEmailCodeIsSixDigits(t *testing.T) {
	for range 100 {
		if code, err := newEmailCode(); err != nil || len(code) != 6 {
			t.Fatalf("got %q, %v", code, err)
		}
	}
}

func TestLoginTokensCannotReplaceEachOther(t *testing.T) {
	t.Setenv("SECRET_KEY", "test")
	user := &dm_svc_db.User{ID: uuid.New(), Status: "active"}
	access, refresh, err := tokenGen.GenerateTokens(user, dm_svc_db.Role{Name: RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	reset, err := tokenGen.GeneratePasswordResetToken(user.ID.String())
	if err != nil {
		t.Fatal(err)
	}

	for name, token := range map[string]string{"access": access, "refresh": refresh} {
		if _, err := tokenGen.ValidatePasswordResetToken(token); err == nil {
			t.Errorf("%s token worked as a password reset token", name)
		}
	}
	if _, err := tokenGen.ValidatePasswordResetToken(reset); err != nil {
		t.Errorf("real reset token rejected: %v", err)
	}

	h := AuthMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	for token, want := range map[string]int{access: 200, refresh: 401, reset: 401} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		req.AddCookie(&http.Cookie{Name: "accessToken", Value: token})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("got %d, want %d", rec.Code, want)
		}
	}
}
