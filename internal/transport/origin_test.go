package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Robotech-Org/driver-management/internal/wiring"
)

func TestOnlyKnownWebsitesCanMakeChanges(t *testing.T) {
	router := NewRoutes(&wiring.DependencyContainer{})

	for origin, allowed := range map[string]bool{
		"": true, // not a browser
		"https://driver-management-client-production.up.railway.app": true,
		"https://driver-management-client-staging.up.railway.app":    true,
		"https://dmc-seven-kappa.vercel.app":                         true,
		"https://dmc-seven-kappa.vercl.app":                          false, // old typo
		"https://erp-system-eta-nine.vercel.app":                     false, // removed
		"https://mahiseid.et":                                        true,
		"http://localhost:3000":                                      true,
		"https://api.example.com":                                    true, // this server (Swagger UI)
		"https://evil-stranger.up.railway.app":                       false,
		"https://evil.example.com":                                   false,
		"https://api.example.com.evil.com":                           false,
		"null":                                                       false, // e.g. a sandboxed iframe
	} {
		for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
			// No cookie, so a request that gets past the origin check stops at 401.
			req := httptest.NewRequest(method, "/admin/driver/1", strings.NewReader("{}"))
			if method == http.MethodPost {
				req = httptest.NewRequest(method, "/admin/driver/", strings.NewReader("{}"))
			}
			req.Host = "api.example.com"
			// A browser can send this without asking for CORS permission first.
			req.Header.Set("Content-Type", "text/plain")
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			want := http.StatusForbidden
			if allowed {
				want = http.StatusUnauthorized
			}
			if rec.Code != want {
				t.Errorf("%s from %q: got %d, want %d", method, origin, rec.Code, want)
			}
		}
	}
}

func TestStrangersRailwayAppCannotReadReplies(t *testing.T) {
	router := NewRoutes(&wiring.DependencyContainer{})
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.Header.Set("Origin", "https://evil-stranger.up.railway.app")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("stranger's site is allowed: %q", got)
	}
}
