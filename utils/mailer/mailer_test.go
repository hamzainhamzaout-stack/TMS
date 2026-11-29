package mailer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendWithResend(t *testing.T) {
	status := http.StatusOK
	var auth string
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
	}))
	defer server.Close()

	oldURL := resendURL
	resendURL = server.URL
	defer func() { resendURL = oldURL }()
	t.Setenv("RESEND_API_KEY", "test-key")
	t.Setenv("FROM_EMAIL", "app@example.com")

	if err := Send(context.Background(), "owner@example.com", "Hi", "<p>Hello</p>"); err != nil {
		t.Fatal(err)
	}
	if auth != "Bearer test-key" || got["from"] != "app@example.com" || got["subject"] != "Hi" ||
		got["html"] != "<p>Hello</p>" || got["to"].([]any)[0] != "owner@example.com" {
		t.Fatalf("wrong request: auth=%q body=%v", auth, got)
	}

	status = http.StatusForbidden
	if err := Send(context.Background(), "owner@example.com", "Hi", "x"); err == nil {
		t.Fatal("a rejected email must return an error")
	}
}

func TestSendNotConfigured(t *testing.T) {
	t.Setenv("RESEND_API_KEY", "")
	t.Setenv("MAIL_HOST", "")
	if err := Send(context.Background(), "a@example.com", "s", "b"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("got %v", err)
	}
}

// fakeResend answers each try with the next status (0 = drop the connection
// without replying) and records the idempotency key and body of every try.
func fakeResend(t *testing.T, retryAfter string, statuses ...int) (keys, bodies *[]string) {
	t.Helper()
	keys, bodies = &[]string{}, &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		status := statuses[min(len(*keys), len(statuses)-1)]
		*keys = append(*keys, r.Header.Get("Idempotency-Key"))
		*bodies = append(*bodies, string(body))
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		if retryAfter != "" {
			w.Header().Set("Retry-After", retryAfter)
		}
		w.WriteHeader(status)
	}))
	oldURL, oldWait := resendURL, firstWait
	resendURL, firstWait = server.URL, time.Millisecond
	t.Cleanup(func() {
		server.Close()
		resendURL, firstWait = oldURL, oldWait
	})
	t.Setenv("RESEND_API_KEY", "test-key")
	t.Setenv("FROM_EMAIL", "app@example.com")
	return keys, bodies
}

func TestResendRetries(t *testing.T) {
	tests := map[string]struct {
		statuses  []int
		wantTries int
		wantOK    bool
	}{
		"works first time":          {[]int{200}, 1, true},
		"server error, then works":  {[]int{500, 200}, 2, true},
		"lost reply, then works":    {[]int{0, 200}, 2, true},
		"slow down, then works":     {[]int{429, 200}, 2, true},
		"still running, then works": {[]int{409, 200}, 2, true},
		"stops after 3 tries":       {[]int{503}, 3, false},
		"wrong key: no retry":       {[]int{401}, 1, false},
		"refused: no retry":         {[]int{403}, 1, false},
		"bad request: no retry":     {[]int{422}, 1, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			keys, bodies := fakeResend(t, "", tc.statuses...)
			err := Send(context.Background(), "owner@example.com", "Hi", "x")
			if (err == nil) != tc.wantOK || len(*keys) != tc.wantTries {
				t.Fatalf("err = %v after %d tries, want ok = %v after %d", err, len(*keys), tc.wantOK, tc.wantTries)
			}
			for i := range *keys {
				if (*keys)[i] == "" || (*keys)[i] != (*keys)[0] || (*bodies)[i] != (*bodies)[0] || !strings.Contains((*bodies)[i], "owner@example.com") {
					t.Fatalf("try %d must repeat the same key and email", i+1)
				}
			}
		})
	}
}

func TestEachEmailGetsItsOwnKey(t *testing.T) {
	keys, _ := fakeResend(t, "", 200)
	for range 2 {
		if err := Send(context.Background(), "owner@example.com", "Hi", "x"); err != nil {
			t.Fatal(err)
		}
	}
	if (*keys)[0] == (*keys)[1] {
		t.Fatal("two emails shared a key, so Resend would skip the second one")
	}
}

func TestRetryAfter(t *testing.T) {
	t.Run("waits as long as asked", func(t *testing.T) {
		keys, _ := fakeResend(t, "1", 429, 200)
		start := time.Now()
		if err := Send(context.Background(), "owner@example.com", "Hi", "x"); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took < time.Second || len(*keys) != 2 {
			t.Fatalf("took %v for %d tries", took, len(*keys))
		}
	})
	t.Run("gives up at once if the wait is too long", func(t *testing.T) {
		keys, _ := fakeResend(t, "3600", 429)
		start := time.Now()
		err := Send(context.Background(), "owner@example.com", "Hi", "x")
		if took := time.Since(start); err == nil || took > time.Second || len(*keys) != 1 {
			t.Fatalf("err = %v, took %v for %d tries", err, took, len(*keys))
		}
	})
}
