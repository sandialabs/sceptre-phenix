package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"

	"phenix/store"
	"phenix/web/weberror"
)

func TestLoginUnknownUserLooksLikeWrongPassword(t *testing.T) {
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)

	m := store.NewMockStore(ctrl)
	m.EXPECT().Get(gomock.Any()).Return(store.ErrNotExist).AnyTimes()

	original := store.DefaultStore

	t.Cleanup(func() { store.DefaultStore = original }) //nolint:reassign // restore test double

	store.DefaultStore = m //nolint:reassign // install test double

	const username = "nobody@example.com"

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/v1/login",
		strings.NewReader(`{"user":"`+username+`","pass":"wrong"}`),
	)

	rec := httptest.NewRecorder()
	weberror.ErrorHandler(Login).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for an unknown user, got %d", rec.Code)
	}

	if strings.Contains(rec.Body.String(), username) {
		t.Fatalf("response echoes the username: %q", rec.Body.String())
	}
}

// Two sessions of one user behind a proxy that mints JWTs, such as a browser
// and a CLI client, each sign in with their own JWT and both stay signed in.
func TestProxyJWTSessionsBothStaySignedIn(t *testing.T) {
	useTestUser(t, testRole(resourceUsers, verbGet, "alice"))

	server := serveContract(t, func(o *serverOptions) { o.jwtKey = "proxy-jwt" }).URL

	sessions := map[string]string{
		"browser": signedJWT(t, "alice", "proxy key", time.Now().Add(time.Hour)),
		"cli":     signedJWT(t, "alice", "proxy key", time.Now().Add(2*time.Hour)),
	}

	for _, name := range []string{"browser", "cli"} {
		if resp := signedIn(t, http.MethodGet, server+"/api/v1/login", "", sessions[name]); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/login with the %s JWT = %d, want %d: %s",
				name, resp.StatusCode, http.StatusOK, readBody(t, resp))
		}
	}

	for name, session := range sessions {
		if resp := signedIn(t, http.MethodGet, server+"/api/v1/users/alice", "", session); resp.StatusCode != http.StatusOK {
			t.Errorf("GET /api/v1/users/alice with the %s JWT after both signed in = %d, want %d: %s",
				name, resp.StatusCode, http.StatusOK, readBody(t, resp))
		}
	}
}

// Behind a proxy that mints JWTs, an expired JWT signs in, signs up and calls
// the API no more than an expired signed token calls the API, even one alice
// still holds.
func TestProxyJWTExpiredTokenIsRefused(t *testing.T) {
	useTestUser(t, testRole(resourceUsers, verbGet, "alice"))

	server := serveContract(t, func(o *serverOptions) { o.jwtKey = "proxy-jwt" }).URL

	expired := heldJWT(t, "alice", time.Now().Add(-time.Minute))

	want := authAnswer{http.StatusUnauthorized, weberror.CodeFor(http.StatusUnauthorized), "Token is expired"}

	for _, req := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/v1/login", ""},
		{http.MethodPost, "/api/v1/login", ""},
		{http.MethodPost, "/api/v1/signup", `{"username":"alice","first_name":"Alice","last_name":"A"}`},
		{http.MethodGet, "/api/v1/users/alice", ""},
	} {
		resp := signedIn(t, req.method, server+req.path, req.body, expired)

		got := authAnswer{Status: resp.StatusCode}
		if body := readBody(t, resp); resp.StatusCode >= http.StatusBadRequest {
			got.Message = errorMessage(t, resp.StatusCode, body)
			got.Code = weberror.CodeFor(resp.StatusCode)
		}

		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s %s with an expired proxy JWT mismatch (-want +got):\n%s", req.method, req.path, diff)
		}
	}
}
