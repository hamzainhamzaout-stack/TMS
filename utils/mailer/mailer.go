// Package mailer sends emails through Resend (HTTP) or any SMTP server.
package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Robotech-Org/driver-management/utils/gens"
	"github.com/google/uuid"
)

var ErrNotConfigured = errors.New("email is not set up: set FROM_EMAIL and either RESEND_API_KEY or MAIL_HOST")

var (
	resendURL = "https://api.resend.com/emails" // replaced in tests
	firstWait = time.Second                     // doubles after each try; shorter in tests
	client    = &http.Client{Timeout: 8 * time.Second}
)

const (
	maxAttempts = 3
	// For all tries together. Less than the 30 seconds background emails get.
	totalTimeout = 25 * time.Second
)

// Configured reports whether the settings needed to send email are present.
func Configured() bool {
	return os.Getenv("FROM_EMAIL") != "" &&
		(os.Getenv("RESEND_API_KEY") != "" || os.Getenv("MAIL_HOST") != "")
}

// Send uses Resend when RESEND_API_KEY is set, otherwise SMTP (MAIL_*).
// Only Resend is retried: plain SMTP can't prevent duplicate emails.
func Send(ctx context.Context, to, subject, html string) error {
	if !Configured() {
		return ErrNotConfigured
	}
	if key := os.Getenv("RESEND_API_KEY"); key != "" {
		return sendWithResend(ctx, key, to, subject, html)
	}
	_, err := gens.SendEmail(to, subject, html)
	return err
}

// sendWithResend tries up to maxAttempts times if the problem looks temporary.
// Every try uses the same idempotency key, so if Resend already accepted the
// email but we never got its reply, a retry doesn't send it again.
func sendWithResend(ctx context.Context, key, to, subject, html string) error {
	ctx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	body, err := json.Marshal(map[string]any{
		"from":    os.Getenv("FROM_EMAIL"),
		"to":      []string{to},
		"subject": subject,
		"html":    html,
	})
	if err != nil {
		return err
	}

	idempotencyKey := uuid.NewString() // new for each email, shared by its retries
	wait := firstWait
	for attempt := 1; ; attempt++ {
		retry, retryAfter, err := postToResend(ctx, key, idempotencyKey, body)
		if err == nil {
			return nil
		}
		if !retry || attempt == maxAttempts {
			return fmt.Errorf("attempt %d: %w", attempt, err)
		}

		pause := max(wait, retryAfter)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= pause {
			return fmt.Errorf("attempt %d, no time left to retry: %w", attempt, err)
		}
		select {
		case <-time.After(pause):
		case <-ctx.Done():
			return fmt.Errorf("attempt %d, stopped waiting to retry: %w", attempt, err)
		}
		wait *= 2
	}
}

// postToResend makes one try. retry says whether trying again could help, and
// retryAfter is how long Resend asked us to wait (0 if it didn't say).
func postToResend(ctx context.Context, key, idempotencyKey string, body []byte) (retry bool, retryAfter time.Duration, err error) {
	// A new reader for every try, because sending the request uses it up.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, resendURL, bytes.NewReader(body))
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)

	resp, err := client.Do(req)
	if err != nil {
		return true, 0, err // couldn't connect, or no reply in time
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode <= 299 {
		return false, 0, nil
	}

	reason, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if seconds, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && seconds > 0 {
		retryAfter = time.Duration(seconds) * time.Second
	}
	// 429: slow down. 5xx: a problem at Resend. 409: an earlier try with the
	// same key is still running. Anything else (such as a wrong API key) would
	// fail every time.
	retry = resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusConflict ||
		resp.StatusCode >= 500
	return retry, retryAfter, fmt.Errorf("resend returned %d: %s", resp.StatusCode, reason)
}
