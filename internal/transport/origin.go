package transport

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Robotech-Org/driver-management/utils/responses"
)

// blockUnknownOrigins rejects changes (POST, PATCH, DELETE...) sent by websites
// that are not in the CORS list. CORS alone is not enough: it stops another
// site from reading our reply, but browsers still send some POST requests,
// with the user's login cookies.
//
// It must run after the CORS middleware, which sets Access-Control-Allow-Origin
// only for allowed websites, so there is just one list to maintain.
func blockUnknownOrigins(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}

		// Browsers send Origin with every cross-site POST, PATCH or DELETE.
		// Clients that aren't browsers (the GPS app, curl) normally don't send
		// it, and they can't be tricked into using someone's cookies.
		origin := r.Header.Get("Origin")
		allowed := w.Header().Get("Access-Control-Allow-Origin") != ""
		if origin == "" || allowed || isSameOrigin(origin, r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		responses.ErrorJSONResponse(errors.New("requests from this website are not allowed"), http.StatusForbidden, w, nil)
	})
}

// isSameOrigin covers pages served by this server, such as Swagger UI.
func isSameOrigin(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}
