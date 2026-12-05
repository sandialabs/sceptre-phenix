package rbac

import (
	"encoding/base64"
	"maps"
	"strconv"
	"testing"
	"time"

	"github.com/dgrijalva/jwt-go"
	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"phenix/store/storetest"
	v1 "phenix/types/version/v1"
)

// tokenT is the part of [testing.T] and [rapid.T] the token helpers use.
type tokenT interface {
	Helper()
	Fatalf(format string, args ...any)
}

// proxyJWT is a JWT as a proxy mints it, with claims, for bob.
func proxyJWT(t tokenT, claims jwt.MapClaims) string {
	t.Helper()

	all := jwt.MapClaims{"sub": "bob"}
	maps.Copy(all, claims)

	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, all).SignedString([]byte("proxy key"))
	if err != nil {
		t.Fatalf("signing a proxy JWT: %v", err)
	}

	return signed
}

// expiringJWT is a proxy JWT for bob that expires at exp, made unique by id.
func expiringJWT(t tokenT, id string, exp time.Time) string {
	t.Helper()

	return proxyJWT(t, jwt.MapClaims{"jti": id, "exp": exp.Unix()})
}

// encoded is token as a user's record stores it.
func encoded(token string) string {
	return base64.StdEncoding.EncodeToString([]byte(token))
}

// newTokenUser stores the user bob with the tokens, base64 encoded, and
// returns it.
func newTokenUser(t *testing.T, tokens map[string]string) *User {
	t.Helper()

	storetest.UseBolt(t)
	lowerPasswordCost(t)

	u, err := NewUser("bob", "Testpass1!", "Bob", "Builder")
	if err != nil {
		t.Fatalf("NewUser(bob) error = %v", err)
	}

	for token, note := range tokens {
		if err := u.AddToken(token, note); err != nil {
			t.Fatalf("AddToken(%q) error = %v", note, err)
		}
	}

	return u
}

// storedTokens returns bob's stored tokens.
func storedTokens(t *testing.T) map[string]string {
	t.Helper()

	stored, err := GetUser("bob")
	if err != nil {
		t.Fatalf("GetUser(bob) error = %v", err)
	}

	return stored.Spec.Tokens
}

// Two sessions behind the proxy, such as a browser and a CLI client, both
// stay signed in, beside the user's API and password session tokens, and
// signing in again with a token already held keeps one copy.
//
//nolint:paralleltest // replaces the store
func TestAddTokenKeepsEveryProxiedSession(t *testing.T) {
	var (
		hour    = time.Now().Add(time.Hour)
		browser = expiringJWT(t, "browser", hour)
		cli     = expiringJWT(t, "cli", hour.Add(time.Minute))
	)

	u := newTokenUser(t, map[string]string{"api": "ci", "password session": "2026-12-05T10:00:00Z"})

	for _, token := range []string{browser, cli, browser} {
		if err := u.AddToken(token, tokenProxied); err != nil {
			t.Fatalf("AddToken(proxied) error = %v", err)
		}
	}

	stored, err := GetUser("bob")
	if err != nil {
		t.Fatalf("GetUser(bob) error = %v", err)
	}

	for name, token := range map[string]string{"browser": browser, "cli": cli} {
		if err := stored.ValidateToken(token); err != nil {
			t.Errorf("ValidateToken(%s proxy JWT) = %v, want nil", name, err)
		}
	}

	want := map[string]string{
		encoded("api"):              "ci",
		encoded("password session"): "2026-12-05T10:00:00Z",
		encoded(browser):            tokenProxied,
		encoded(cli):                tokenProxied,
	}
	if diff := cmp.Diff(want, stored.Spec.Tokens); diff != "" {
		t.Errorf("tokens mismatch (-want +got):\n%s", diff)
	}

	if got, want := stored.GetProxyToken(), encoded(cli); got != want {
		t.Errorf("GetProxyToken() = %q, want the CLI token %q, which expires last", got, want)
	}
}

// A new proxied token drops the stored proxied tokens that expired or that
// no request can match, and keeps one without an exp claim or with exp 0,
// which jwt-go treats as unset, and every token that is not proxied, expired
// or not.
//
//nolint:paralleltest // replaces the store
func TestAddTokenDropsExpiredProxiedTokens(t *testing.T) {
	var (
		past      = time.Now().Add(-time.Minute)
		expired   = expiringJWT(t, "expired", past)
		noExp     = proxyJWT(t, jwt.MapClaims{"jti": "no exp"})
		textExp   = proxyJWT(t, jwt.MapClaims{"jti": "text exp", "exp": "tomorrow"})
		zeroExp   = proxyJWT(t, jwt.MapClaims{"jti": "exp 0", "exp": 0})
		apiOld    = expiringJWT(t, "api", past)
		fresh     = expiringJWT(t, "fresh", time.Now().Add(time.Hour))
		expiredRe = expiringJWT(t, "expired, signing in again", past)
	)

	u := newTokenUser(t, map[string]string{"api": "ci", apiOld: "old api token"})

	// as stored before this change, or by a proxy that minted them
	for _, token := range []string{expired, "not a JWT", noExp, textExp, zeroExp} {
		if err := u.update(func(spec *v1.UserSpec) { spec.Tokens[encoded(token)] = tokenProxied }); err != nil {
			t.Fatalf("storing a proxied token: %v", err)
		}
	}

	if err := u.AddToken(fresh, tokenProxied); err != nil {
		t.Fatalf("AddToken(fresh) error = %v", err)
	}

	want := map[string]string{
		encoded("api"):   "ci",
		encoded(apiOld):  "old api token",
		encoded(noExp):   tokenProxied,
		encoded(textExp): tokenProxied,
		encoded(zeroExp): tokenProxied,
		encoded(fresh):   tokenProxied,
	}
	if diff := cmp.Diff(want, storedTokens(t)); diff != "" {
		t.Errorf("tokens after a new proxied token mismatch (-want +got):\n%s", diff)
	}

	// the token a sign-in brings is stored even when it has expired
	if err := u.AddToken(expiredRe, tokenProxied); err != nil {
		t.Fatalf("AddToken(expired) error = %v", err)
	}

	if _, ok := storedTokens(t)[encoded(expiredRe)]; !ok {
		t.Error("AddToken(expired proxied token) did not store it")
	}
}

// Above maxProxiedTokens, a new proxied token drops the ones without an exp
// claim and then those that expire first, keeps the new one even when it
// expires first, and does not count the tokens that are not proxied.
//
//nolint:paralleltest // replaces the store
func TestAddTokenCapsProxiedTokens(t *testing.T) {
	now := time.Now()

	var (
		tokens = make([]string, 0, maxProxiedTokens+3)
		want   = map[string]string{encoded("api"): "ci"}
	)

	// stored out of order of expiry: session i expires in (i*7 mod 13)+2 hours
	for i := range maxProxiedTokens + 3 {
		hours := (i*7)%13 + 2
		token := expiringJWT(t, strconv.Itoa(i), now.Add(time.Duration(hours)*time.Hour))
		tokens = append(tokens, token)

		// the 9 that expire last, in 6 to 14 hours
		if hours >= 6 {
			want[encoded(token)] = tokenProxied
		}
	}

	u := newTokenUser(t, map[string]string{"api": "ci", proxyJWT(t, jwt.MapClaims{"jti": "no exp"}): tokenProxied})

	for _, token := range tokens {
		if err := u.AddToken(token, tokenProxied); err != nil {
			t.Fatalf("AddToken(proxied) error = %v", err)
		}
	}

	last := expiringJWT(t, "last", now.Add(time.Hour))
	if err := u.AddToken(last, tokenProxied); err != nil {
		t.Fatalf("AddToken(last) error = %v", err)
	}

	want[encoded(last)] = tokenProxied

	if diff := cmp.Diff(want, storedTokens(t)); diff != "" {
		t.Errorf("tokens past the cap mismatch (-want +got):\n%s", diff)
	}
}

// genUserTokensToken is a stored token: proxied or not, unreadable, without
// an exp claim, or expiring within a day of now either way.
func genUserTokensToken(now time.Time) *rapid.Generator[[2]string] {
	return rapid.Custom(func(t *rapid.T) [2]string {
		id := rapid.StringMatching(`[a-z]{1,4}`).Draw(t, "id")
		note := rapid.SampledFrom([]string{tokenProxied, "ci", "2026-12-05T10:00:00Z"}).Draw(t, "note")

		var token string

		switch rapid.IntRange(0, 3).Draw(t, "kind") {
		case 0:
			token = "not a JWT " + id
		case 1:
			token = proxyJWT(t, jwt.MapClaims{"jti": id})
		default:
			exp := now.Add(time.Duration(rapid.IntRange(-24, 24).Draw(t, "hours")) * time.Hour)
			token = expiringJWT(t, id, exp)
		}

		return [2]string{encoded(token), note}
	})
}

// pruneProxiedTokens keeps the new token and each token that is not proxied,
// at most maxProxiedTokens proxied ones, none expired or unreadable, and
// drops none that expires after one it keeps.
func TestPruneProxiedTokensProperties(t *testing.T) {
	t.Parallel()

	now := time.Now()

	rapid.Check(t, func(t *rapid.T) {
		tokens := map[string]string{}
		for _, tok := range rapid.SliceOfN(genUserTokensToken(now), 0, 2*maxProxiedTokens).Draw(t, "tokens") {
			tokens[tok[0]] = tok[1]
		}

		keep := encoded(expiringJWT(t, "keep", now.Add(time.Hour)))
		tokens[keep] = tokenProxied

		before := make(map[string]string, len(tokens))
		maps.Copy(before, tokens)

		pruneProxiedTokens(tokens, keep, now)

		proxied := 0

		for enc, note := range before {
			_, kept := tokens[enc]

			switch {
			case note != tokenProxied || enc == keep:
				if !kept {
					t.Fatalf("pruneProxiedTokens dropped %q (%s), want it kept", enc, note)
				}
			case !kept:
				continue
			default:
				proxied++

				got := readProxiedToken(enc)
				if !got.readable || (got.hasExp && now.Unix() > got.exp) {
					t.Fatalf("pruneProxiedTokens kept %+v, which is unreadable or expired", got)
				}

				for dropped := range before {
					if _, ok := tokens[dropped]; ok || before[dropped] != tokenProxied {
						continue
					}

					if d := readProxiedToken(dropped); d.readable && (!d.hasExp || now.Unix() <= d.exp) &&
						compareProxied(d, got) > 0 {
						t.Fatalf("pruneProxiedTokens dropped %+v and kept %+v, which expires first", d, got)
					}
				}
			}
		}

		if proxied > maxProxiedTokens-1 {
			t.Fatalf("pruneProxiedTokens kept %d proxied tokens beside the new one, want at most %d", proxied, maxProxiedTokens-1)
		}
	})
}
