package driver

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
)

func TestUploadFile(t *testing.T) {
	tests := map[string]struct {
		status  int
		body    string
		wantURL string
	}{
		"accepted":      {200, `{"secure_url":"https://res.cloudinary.com/x/a.png"}`, "https://res.cloudinary.com/x/a.png"},
		"bad API key":   {401, `{"error":{"message":"Invalid api_key secret-detail"}}`, ""},
		"rejected file": {400, `{"error":{"message":"Invalid image file"}}`, ""},
		"no URL":        {200, `{}`, ""},
		"not JSON":      {502, `<html>Bad gateway</html>`, ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			called := false
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()

			cld, err := cloudinary.NewFromParams("test", "key", "secret")
			if err != nil {
				t.Fatal(err)
			}
			cld.Upload.Config.API.UploadPrefix = server.URL
			h := NewDriverHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), DriverService{}, cld)

			url, err := h.uploadFile(t.Context(), strings.NewReader("data"), uploader.UploadParams{})
			if !called {
				t.Fatal("the fake Cloudinary server was not used")
			}
			if url != tc.wantURL {
				t.Errorf("url = %q, want %q", url, tc.wantURL)
			}
			if tc.wantURL == "" && !errors.Is(err, errUploadFailed) {
				t.Errorf("err = %v, want errUploadFailed", err)
			}
			if tc.wantURL != "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}
