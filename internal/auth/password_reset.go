package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
)

const (
	maxPasswordBytes = 72 // bcrypt's limit
	maxResetsPerHour = 5
)

var (
	ErrInvalidEmail     = errors.New("invalid email address")
	ErrEmailTaken       = errors.New("this email is already in use")
	ErrInvalidResetLink = errors.New("this reset link is invalid or has expired")
	ErrInvalidCode      = errors.New("the code is wrong or has expired")
	ErrTooManyRequests  = errors.New("please wait a minute before asking for another code")
	ErrPasswordTooLong  = fmt.Errorf("password must be at most %d bytes", maxPasswordBytes)
	ErrEmailNotSent     = errors.New("the email could not be sent, please try again later")
)

// RequestPasswordReset emails a reset link if the address belongs to an active
// admin. The handler runs it in the background and always sends the same
// reply, so nobody can find out which emails are registered.
func (as *AuthService) RequestPasswordReset(ctx context.Context, email string) error {
	email, err := NormalizeEmail(email)
	if err != nil {
		return nil
	}
	// Check the settings first, so a bad setup doesn't use up the hourly limit.
	if err := CheckFrontendURL(as.config.FrontendURL); err != nil {
		return err
	}

	token, hash, err := newResetToken()
	if err != nil {
		return err
	}
	saved, err := as.saveResetToken(ctx, email, hash)
	if err != nil || !saved {
		return err
	}

	// The token goes after the #. Browsers don't send that part to servers,
	// so it stays out of access logs and Referer headers.
	link := strings.TrimRight(as.config.FrontendURL, "/") + "/reset-password#token=" + token
	return as.sendEmail(ctx, email, "Reset your password", fmt.Sprintf(
		`<p>Someone asked to reset your admin password.</p>
<p><a href="%s">Choose a new password</a></p>
<p>This link works once and expires in 10 minutes. If this wasn't you, ignore this email.</p>`, link))
}

// saveResetToken returns false when the email isn't an active admin's or the
// limit has been reached.
func (as *AuthService) saveResetToken(ctx context.Context, email string, hash []byte) (bool, error) {
	tx, err := as.config.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	qtx := as.queries.WithTx(tx)

	userID, err := qtx.LockAdminByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	recent, err := qtx.CountRecentPasswordResets(ctx, userID)
	if err != nil {
		return false, err
	}
	if recent.LastMinute > 0 || recent.LastHour >= maxResetsPerHour {
		as.logger.Warn("password reset limit reached", "user_id", userID)
		return false, nil
	}

	// Older links keep working. They can't be guessed, and cancelling them
	// would let anyone who knows the email break the link the owner just got.
	if err := qtx.CreatePasswordReset(ctx, dm_svc_db.CreatePasswordResetParams{
		UserID:    userID,
		TokenHash: hash,
	}); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// ResetPasswordWithLink sets a new password using the token from the link.
func (as *AuthService) ResetPasswordWithLink(ctx context.Context, token, password string) error {
	// Check the password first, so a short one doesn't use up the link.
	if err := CheckNewPassword(password); err != nil {
		return err
	}

	tx, err := as.config.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	qtx := as.queries.WithTx(tx)

	user, err := qtx.UsePasswordReset(ctx, hashResetToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidResetLink
	}
	if err != nil {
		return err
	}

	// bcrypt is slow on purpose, so only run it once the link is known to be valid.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	if err := qtx.SetPasswordAndLogoutEverywhere(ctx, dm_svc_db.SetPasswordAndLogoutEverywhereParams{
		ID:           user.ID,
		PasswordHash: hash,
	}); err != nil {
		return err
	}
	if err := qtx.CancelPendingResets(ctx, user.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	if user.Email != nil {
		as.sendInBackground(*user.Email, "Your password was changed",
			`<p>Your admin password was just reset using an email link.</p>
<p>If this wasn't you, secure your email account and reset your password again now.</p>`)
	}
	return nil
}

// StartEmailChange emails a code to the new address. The account keeps its
// current email until ConfirmEmailChange gets that code.
func (as *AuthService) StartEmailChange(ctx context.Context, userID string, req domain.ChangeEmailRequest) error {
	email, err := NormalizeEmail(req.NewEmail)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(userID)
	if err != nil {
		return err
	}
	user, err := as.queries.GetUserByID(ctx, id)
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword(user.PasswordHash, []byte(req.CurrentPassword)) != nil {
		return ErrWrongCurrentPassword
	}

	code, err := newEmailCode()
	if err != nil {
		return err
	}
	codeHash, err := bcrypt.GenerateFromPassword([]byte(code), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	saved, err := as.queries.SaveEmailChange(ctx, dm_svc_db.SaveEmailChangeParams{
		UserID:   id,
		NewEmail: email,
		CodeHash: string(codeHash),
	})
	if err != nil {
		return err
	}
	if saved == 0 {
		return ErrTooManyRequests
	}

	if err := as.sendEmail(ctx, email, "Confirm your email", fmt.Sprintf(
		`<p>Your confirmation code is <strong>%s</strong>.</p>
<p>It expires in 10 minutes. If you didn't ask for this, ignore this email.</p>`, code)); err != nil {
		as.logger.Error("failed to send email code", "error", err)
		return ErrEmailNotSent
	}
	return nil
}

// ConfirmEmailChange saves the new email once the code is correct.
func (as *AuthService) ConfirmEmailChange(ctx context.Context, userID, code string) error {
	id, err := uuid.Parse(userID)
	if err != nil {
		return err
	}

	// Not in the transaction below: a wrong guess must stay counted.
	pending, err := as.queries.TryEmailChange(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidCode
	}
	if err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(pending.CodeHash), []byte(code)) != nil {
		return ErrInvalidCode
	}

	tx, err := as.config.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	qtx := as.queries.WithTx(tx)

	// No row means the code was used, replaced or cancelled in the meantime.
	deleted, err := qtx.DeleteEmailChange(ctx, dm_svc_db.DeleteEmailChangeParams{
		UserID:   id,
		CodeHash: pending.CodeHash,
	})
	if err != nil {
		return err
	}
	if deleted == 0 {
		return ErrInvalidCode
	}

	user, err := qtx.GetUserByID(ctx, id)
	if err != nil {
		return err
	}
	if err := qtx.SetUserEmail(ctx, dm_svc_db.SetUserEmailParams{ID: id, Email: pending.NewEmail}); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			return ErrEmailTaken
		}
		return err
	}
	// Links already sent to the old address must stop working.
	if err := qtx.CancelPendingResets(ctx, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}

	if user.Email != nil && *user.Email != pending.NewEmail {
		as.sendInBackground(*user.Email, "Your email was changed",
			`<p>The email on your admin account was changed, so this address can no longer reset its password.</p>
<p>If this wasn't you, change your password now.</p>`)
	}
	return nil
}

// sendInBackground is for alerts: if one fails, the change it reports is
// already saved, so the error is only logged.
func (as *AuthService) sendInBackground(to, subject, html string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := as.sendEmail(ctx, to, subject, html); err != nil {
			as.logger.Error("failed to send alert email", "subject", subject, "error", err)
		}
	}()
}

// NormalizeEmail trims and lowercases an address and checks that it is valid.
func NormalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	addr, err := mail.ParseAddress(email)
	// ParseAddress also accepts "Name <a@b.com>"; only allow the plain address.
	if err != nil || addr.Address != email || len(email) > 254 {
		return "", ErrInvalidEmail
	}
	return email, nil
}

// CheckFrontendURL requires https, except on localhost. The link must use this
// setting and never the request's Host header: an attacker can fake that
// header, and the link would then send the token to their site.
func CheckFrontendURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("FRONTEND_URL is missing or invalid")
	}
	if u.Scheme == "https" || (u.Scheme == "http" && u.Hostname() == "localhost") {
		return nil
	}
	return errors.New("FRONTEND_URL must start with https://")
}

// CheckNewPassword checks the length of a new password.
func CheckNewPassword(password string) error {
	if len(password) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	if len(password) > maxPasswordBytes {
		return ErrPasswordTooLong
	}
	return nil
}

// newResetToken returns the token for the link and the hash for the database.
func newResetToken() (string, []byte, error) {
	b := make([]byte, 32) // 256 random bits, so it can't be guessed
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, hashResetToken(token), nil
}

// hashResetToken can use fast SHA-256 because the token is long and random.
// Passwords and 6-digit codes are guessable, so they need slow bcrypt instead.
func hashResetToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func newEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n), nil
}
