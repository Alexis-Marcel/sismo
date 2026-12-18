package web

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

const cookieName = "sismo_token"

// RequireBearer lets in only the requests carrying the token in an
// "Authorization: Bearer" header; everyone when the token is empty.
func RequireBearer(token string, next http.Handler) http.Handler {
	if token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sameToken(bearer(r), token) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// auth lets in a request carrying the token as a bearer or as the cookie;
// GET /?token=... sets the cookie and redirects to a URL without it.
func (o Options) auth(next http.Handler) http.Handler {
	if o.Token == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if t := r.URL.Query().Get("token"); t != "" && r.Method == http.MethodGet {
			if !sameToken(t, o.Token) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
			http.SetCookie(w, &http.Cookie{
				Name: cookieName, Value: t, Path: "/", HttpOnly: true, Secure: secure,
				SameSite: http.SameSiteLaxMode, MaxAge: 365 * 24 * 3600,
			})
			q := r.URL.Query()
			q.Del("token")
			u := *r.URL
			u.RawQuery = q.Encode()
			http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
			return
		}
		if sameToken(bearer(r), o.Token) {
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(cookieName); err == nil && sameToken(c.Value, o.Token) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("sismo: open this page once as /?token=<MCP_TOKEN>\n"))
	})
}

// bearer is the token of the request's "Authorization: Bearer" header, ""
// without one.
func bearer(r *http.Request) string {
	t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return t
}

// sameToken compares in constant time; an empty token never matches.
func sameToken(got, want string) bool {
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
