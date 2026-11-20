package middleware

import (
	"bufio"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"

	"phenix/util/plog"
	"phenix/web/rbac"
)

var tokenRegex = regexp.MustCompile(`(token=)(.+)(\?|$)`)

// RedactURI is a request URI fit to log. A query parameter whose name ends in
// token, also when the name is percent-encoded, holds a session token: RedactURI
// replaces its value and the rest of the URI with REDACTED.
func RedactURI(uri string) string {
	uri = tokenRegex.ReplaceAllString(uri, "${1}REDACTED")

	path, query, ok := strings.Cut(uri, "?")
	if !ok {
		return uri
	}

	params := strings.Split(query, "&")

	for i, param := range params {
		key, _, ok := strings.Cut(param, "=")
		if !ok {
			continue
		}

		// the token middleware reads the parameter by its decoded name
		if name, err := url.QueryUnescape(key); err == nil && strings.HasSuffix(name, "token") {
			return path + "?" + strings.Join(append(params[:i:i], key+"=REDACTED"), "&")
		}
	}

	return uri
}

// LogRequests logs requests along with ip/user/role that made the request
// this method redacts tokens in GET parameters.
func LogRequests(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// on a public path, a proxy JWT's parsed token is the user
		var user any
		if s, ok := r.Context().Value(ContextKeyUser).(string); ok {
			user = s
		}

		role := r.Context().Value(ContextKeyRole)
		if role != nil {
			roleObj, _ := role.(rbac.Role)
			role = roleObj.Spec.Name
		}

		plog.Info(plog.TypeHTTP, "HTTP request",
			"method", r.Method,
			"url", RedactURI(r.RequestURI),
			"address", r.RemoteAddr,
			"user", user,
			"role", role)
		h.ServeHTTP(w, r)
	})
}

// LogFull logs all http requests and responses completely, including sensitive data (e.g., passwords)
// Intended for development only. Does not log websocket messages.
func LogFull(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plog.Warn(
			plog.TypeSystem,
			"FULL HTTP LOGGING ENABLED. OUTPUT WILL CONTAIN SENSITIVE DATA. DEVELOPMENT ONLY",
		)

		req, err := httputil.DumpRequest(r, true)
		if err != nil {
			plog.Error(plog.TypeSystem, "error parsing http req", "err", err)
		} else {
			plog.Info(plog.TypeHTTP, "HTTP request", "request", string(req))
		}

		rec := &HijackableResponseRecorder{writer: w, ResponseRecorder: httptest.NewRecorder(), hijacked: false}
		h.ServeHTTP(rec, r)
		// if hijacked, can't touch anything. This applies for the websocket only
		if rec.hijacked {
			return
		}

		result := rec.Result()
		// a HEAD answer has no body, whatever its Content-Length says
		result.Request = r

		res, err := httputil.DumpResponse(result, true)
		if err != nil {
			plog.Error(plog.TypeSystem, "error parsing http res", "err", err)
		} else {
			plog.Info(plog.TypeHTTP, "HTTP response", "response", string(res))
		}

		// this copies the recorded response to the response writer
		maps.Copy(w.Header(), rec.Header())

		w.WriteHeader(rec.Code)
		_, _ = rec.Body.WriteTo(w)
	})
}

type HijackableResponseRecorder struct {
	*httptest.ResponseRecorder

	writer   http.ResponseWriter
	hijacked bool
}

func (r *HijackableResponseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := r.writer.(http.Hijacker); ok {
		r.hijacked = true

		return hj.Hijack()
	}

	return nil, nil, errors.New("not a hijacker")
}
