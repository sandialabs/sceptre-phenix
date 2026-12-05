package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dgrijalva/jwt-go"
	"github.com/google/go-cmp/cmp"

	v1 "phenix/types/version/v1"
	"phenix/web/rbac"
)

// refused is what Auth told its RefusalFunc of a request.
type refused struct {
	Path, Reason, User string
	Verified           bool
}

// recordRefusals returns an option recording the refusals Auth reports, and
// the function listing them.
func recordRefusals() (AuthOption, func() []refused) {
	var got []refused

	return OnRefusal(func(r *http.Request, ref Refusal) {
			got = append(got, refused{Path: r.URL.Path, Reason: ref.Reason, User: ref.User, Verified: ref.Verified})
		}), func() []refused {
			defer func() { got = nil }()

			return got
		}
}

// claimsToken returns a token with claims signed with key.
func claimsToken(t *testing.T, claims jwt.MapClaims, key string) string {
	t.Helper()

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(key))
	if err != nil {
		t.Fatalf("signing a token: %v", err)
	}

	return signed
}

// Auth tells its RefusalFunc why it refused each request, and the user the
// token names when it read one, and refuses with the same status as before.
//
//nolint:paralleltest // replaces the store
func TestAuthReportsRefusals(t *testing.T) {
	useBoltStore(t)

	user, err := rbac.NewUser("alice", "password", "", "")
	if err != nil {
		t.Fatalf("rbac.NewUser(alice) error = %v", err)
	}

	if err := user.SetRole(&rbac.Role{Spec: &v1.RoleSpec{Name: "Global Viewer"}}); err != nil {
		t.Fatalf("SetRole(Global Viewer) error = %v", err)
	}

	valid := signedToken(t, "alice", testJWTKey)
	if err := user.AddToken(valid, "test"); err != nil {
		t.Fatalf("AddToken() error = %v", err)
	}

	var (
		hour     = time.Hour
		expired  = claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": time.Now().Add(-hour).Unix()}, testJWTKey)
		noUser   = claimsToken(t, jwt.MapClaims{"exp": time.Now().Add(hour).Unix()}, testJWTKey)
		mallory  = signedToken(t, "mallory", testJWTKey)
		otherKey = signedToken(t, "alice", "other-key")
		// a token alice never held, which a later expiry tells from valid
		revoked = claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": time.Now().Add(2 * hour).Unix()}, testJWTKey)
	)

	opt, refusals := recordRefusals()
	auth := Auth(testJWTKey, "", opt)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, tc := range []struct {
		name, header string
		status       int
		want         []refused
	}{
		{"no token", "", http.StatusForbidden, []refused{{"/api/v1/vms", RefusedMissing, "", true}}},
		{"a header not of a bearer token", "Token " + valid, http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedMalformed, "", true}}},
		{"a token of too few segments", "Bearer garbage", http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedMalformed, "", true}}},
		{"a token signed with another key", "Bearer " + otherKey, http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedInvalid, "", true}}},
		{"an expired token", "Bearer " + expired, http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedExpired, "", true}}},
		{"a token naming no user", "Bearer " + noUser, http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedInvalid, "", true}}},
		{"a token of an unknown user", "Bearer " + mallory, http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedUnknownUser, "mallory", true}}},
		{"a token its user does not hold", "Bearer " + revoked, http.StatusUnauthorized, []refused{{"/api/v1/vms", RefusedRevoked, "alice", true}}},
		{"a valid token", "Bearer " + valid, http.StatusOK, nil},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vms", nil)
		if tc.header != "" {
			r.Header.Set("X-Phenix-Auth-Token", tc.header)
		}

		w := httptest.NewRecorder()
		auth.ServeHTTP(w, r)

		if w.Code != tc.status {
			t.Errorf("GET /api/v1/vms with %s = %d, want %d", tc.name, w.Code, tc.status)
		}

		if diff := cmp.Diff(tc.want, refusals()); diff != "" {
			t.Errorf("GET /api/v1/vms with %s refusals mismatch (-want +got):\n%s", tc.name, diff)
		}
	}

	proxyOpt, proxyRefusals := recordRefusals()
	proxied := Auth(testJWTKey, "X-Forwarded-User", proxyOpt)(http.NotFoundHandler())

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vms", nil)
	r.Header.Set("X-Phenix-Auth-Token", "Bearer "+valid)
	r.Header.Set("X-Forwarded-User", "bob")

	proxied.ServeHTTP(httptest.NewRecorder(), r)

	if diff := cmp.Diff([]refused{{"/api/v1/vms", RefusedProxyUser, "alice", true}}, proxyRefusals()); diff != "" {
		t.Errorf("a proxy user header naming another user: refusals mismatch (-want +got):\n%s", diff)
	}

	// a proxy JWT's signature is not checked, so the user it names is not verified
	forgedOpt, forgedRefusals := recordRefusals()
	forged := Auth("proxy-jwt", "", forgedOpt)(http.NotFoundHandler())

	r = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vms", nil)
	r.Header.Set("X-Phenix-Auth-Token", "Bearer "+otherKey)

	w := httptest.NewRecorder()
	forged.ServeHTTP(w, r)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("GET /api/v1/vms with a forged proxy JWT = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	if diff := cmp.Diff([]refused{{"/api/v1/vms", RefusedRevoked, "alice", false}}, forgedRefusals()); diff != "" {
		t.Errorf("a forged proxy JWT naming alice: refusals mismatch (-want +got):\n%s", diff)
	}

	// a health probe's refusal names the path probed, not the one Authenticator checks
	probeOpt, probeRefusals := recordRefusals()

	if Authenticator(testJWTKey, "", probeOpt)(request(t, expired, true)) {
		t.Error("Authenticator(key, \"\")(an expired token) = true, want false")
	}

	if diff := cmp.Diff([]refused{{"/readyz", RefusedExpired, "", true}}, probeRefusals()); diff != "" {
		t.Errorf("Authenticator refusals mismatch (-want +got):\n%s", diff)
	}
}

// With proxy JWTs, a request without the proxy's token, or with one that does
// not parse, is reported as refused.
func TestProxyJWTReportsRefusals(t *testing.T) {
	opt, refusals := recordRefusals()
	auth := Auth("proxy-jwt", "", opt)(http.NotFoundHandler())

	for _, tc := range []struct {
		name, header, want string
	}{
		{"no token", "", RefusedMissing},
		{"a header not of a bearer token", "Token abc", RefusedMalformed},
		{"a token that does not parse", "Bearer garbage", RefusedMalformed},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/vms", nil)
		if tc.header != "" {
			r.Header.Set("X-Phenix-Auth-Token", tc.header)
		}

		w := httptest.NewRecorder()
		auth.ServeHTTP(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("GET /api/v1/vms with %s = %d, want %d", tc.name, w.Code, http.StatusBadRequest)
		}

		if diff := cmp.Diff([]refused{{"/api/v1/vms", tc.want, "", false}}, refusals()); diff != "" {
			t.Errorf("GET /api/v1/vms with %s refusals mismatch (-want +got):\n%s", tc.name, diff)
		}
	}
}

// answer is the status and decoded JSON body Auth answered with.
type answer struct {
	Status int
	Body   map[string]any
}

// serve has auth answer a request of method to path with the bearer token.
func serve(t *testing.T, auth http.Handler, method, path, token string) answer {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), method, path, nil)
	r.Header.Set("X-Phenix-Auth-Token", "Bearer "+token)

	w := httptest.NewRecorder()
	auth.ServeHTTP(w, r)

	got := answer{Status: w.Code}

	if w.Code != http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &got.Body); err != nil {
			t.Fatalf("%s %s: decoding the body %q: %v", method, path, w.Body, err)
		}
	}

	return got
}

// With proxy JWTs, a token whose exp is past or whose nbf is later is refused
// as a signed token with that exp or nbf is. A token whose exp is not a number
// is refused as a token naming no user, where a signed token would pass. This
// holds on every path, sign-in and sign-up included, even while its user holds
// it. One without exp, with exp 0,
// with a later exp, or with a later iat is accepted.
//
//nolint:paralleltest // replaces the store
func TestProxyJWTRefusesExpiredTokens(t *testing.T) {
	useBoltStore(t)

	user, err := rbac.NewUser("alice", "password", "", "")
	if err != nil {
		t.Fatalf("rbac.NewUser(alice) error = %v", err)
	}

	if err := user.SetRole(&rbac.Role{Spec: &v1.RoleSpec{Name: "Global Viewer"}}); err != nil {
		t.Fatalf("SetRole(Global Viewer) error = %v", err)
	}

	const proxyKey = "proxy key"

	var (
		past  = time.Now().Add(-time.Minute).Unix()
		later = time.Now().Add(time.Hour).Unix()
		ok    = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
		vms   = "/api/v1/vms"
	)

	signed := Auth(testJWTKey, "")(ok)
	signedExpired := serve(t, signed, http.MethodGet, vms,
		claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": past}, testJWTKey))
	signedNotYet := serve(t, signed, http.MethodGet, vms,
		claimsToken(t, jwt.MapClaims{"sub": "alice", "nbf": later}, testJWTKey))
	noUser := serve(t, Auth("proxy-jwt", "")(ok), http.MethodGet, vms,
		claimsToken(t, jwt.MapClaims{"exp": later}, proxyKey))

	type refusedToken struct {
		token, reason string
		want          answer
	}

	var (
		refusedTokens = map[string]refusedToken{
			"a past exp": {
				claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": past}, proxyKey), RefusedExpired, signedExpired,
			},
			"a negative exp": {
				claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": -1}, proxyKey), RefusedExpired, signedExpired,
			},
			"a string exp": {
				claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": "1"}, proxyKey), RefusedInvalid, noUser,
			},
			"a boolean exp": {
				claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": true}, proxyKey), RefusedInvalid, noUser,
			},
			"a null exp": {
				claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": nil}, proxyKey), RefusedInvalid, noUser,
			},
			"a later nbf": {
				claimsToken(t, jwt.MapClaims{"sub": "alice", "nbf": later}, proxyKey), RefusedInvalid, signedNotYet,
			},
		}
		accepted = map[string]string{
			"no exp":      claimsToken(t, jwt.MapClaims{"sub": "alice"}, proxyKey),
			"exp 0":       claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": 0}, proxyKey),
			"a later exp": claimsToken(t, jwt.MapClaims{"sub": "alice", "exp": later}, proxyKey),
			"a past nbf":  claimsToken(t, jwt.MapClaims{"sub": "alice", "nbf": past}, proxyKey),
			"a later iat": claimsToken(t, jwt.MapClaims{"sub": "alice", "iat": later}, proxyKey),
		}
	)

	// alice holds each token, so only its time claims can refuse it
	for _, tc := range refusedTokens {
		if err := user.AddToken(tc.token, "test"); err != nil {
			t.Fatalf("AddToken() error = %v", err)
		}
	}

	for _, token := range accepted {
		if err := user.AddToken(token, "test"); err != nil {
			t.Fatalf("AddToken() error = %v", err)
		}
	}

	opt, refusals := recordRefusals()
	auth := Auth("proxy-jwt", "", opt)(ok)

	requests := []struct{ method, path string }{
		{http.MethodGet, vms},
		{http.MethodGet, "/api/v1/login"},
		{http.MethodPost, "/api/v1/login"},
		{http.MethodPost, "/api/v1/signup"},
	}

	for _, req := range requests {
		for name, tc := range refusedTokens {
			got := serve(t, auth, req.method, req.path, tc.token)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("%s %s with %s: answer mismatch (-want +got):\n%s", req.method, req.path, name, diff)
			}

			if diff := cmp.Diff([]refused{{req.path, tc.reason, "", false}}, refusals()); diff != "" {
				t.Errorf("%s %s with %s refusals mismatch (-want +got):\n%s", req.method, req.path, name, diff)
			}
		}

		for name, token := range accepted {
			if got := serve(t, auth, req.method, req.path, token); got.Status != http.StatusOK {
				t.Errorf("%s %s with %s = %d %v, want %d", req.method, req.path, name, got.Status, got.Body, http.StatusOK)
			}

			if got := refusals(); len(got) != 0 {
				t.Errorf("%s %s with %s refusals = %v, want none", req.method, req.path, name, got)
			}
		}
	}

	for name, want := range map[string]answer{"expired": signedExpired, "not yet valid": signedNotYet, "no user": noUser} {
		if want.Status != http.StatusUnauthorized {
			t.Errorf("the %s token's answer = %+v, want status %d", name, want, http.StatusUnauthorized)
		}
	}
}
