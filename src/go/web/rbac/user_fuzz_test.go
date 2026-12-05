package rbac

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dgrijalva/jwt-go"
)

// usernameModel is a byte-by-byte reading of the rule that ValidateUsername
// documents.
func usernameModel(u string) bool {
	if u == "" {
		return false
	}

	for i := range len(u) {
		c := u[i]
		alnum := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'

		if !alnum && (i == 0 || !strings.ContainsRune("._@+-", rune(c))) {
			return false
		}
	}

	return true
}

// FuzzValidateUsername checks ValidateUsername against usernameModel, and
// checks each name it accepts with usernameCheck.
func FuzzValidateUsername(f *testing.F) {
	for _, name := range []string{
		"", "alice#tag", "alice?x", "a/b", "a%2Fb", ".", "..", ".alice", "-alice", "a*", "a[b]", `a\b`, "a b", "élan",
		"alice", "user@example.org", "j.doe+lab_1-x", "0", "alice\n", "a\x00",
	} {
		f.Add(name)
	}

	f.Fuzz(func(t *testing.T, name string) {
		if err := usernameCheck(name); err != nil {
			t.Fatal(err)
		}
	})
}

// usernameCheck checks ValidateUsername(name) against usernameModel, and that
// a name it accepts is one URL path segment as it is, not a dot segment, and a
// resource name pattern that matches only itself.
func usernameCheck(name string) error {
	text := func(err error) string { return fmt.Sprint(err) }

	err := ValidateUsername(name)

	if want := usernameModel(name); (err == nil) != want {
		return fmt.Errorf("ValidateUsername(%q) = %s, want accepted: %t", name, text(err), want)
	}

	if err != nil {
		if !errors.Is(err, ErrInvalidUsername) {
			return fmt.Errorf("ValidateUsername(%q) = %w, want an error that wraps %w", name, err, ErrInvalidUsername)
		}

		return nil
	}

	if got := url.PathEscape(name); got != name {
		return fmt.Errorf("url.PathEscape(%q) = %q, want it unchanged", name, got)
	}

	if strings.HasPrefix(name, ".") || strings.ContainsAny(name, `*?[]\/!`) {
		return fmt.Errorf("ValidateUsername(%q) accepted a dot segment or a pattern character", name)
	}

	if matched, err := filepath.Match(name, name); !matched || err != nil {
		return fmt.Errorf("filepath.Match(%q, %q) = %t, %s, want true, nil", name, name, matched, text(err))
	}

	if matched, err := filepath.Match(name, name+"x"); matched || err != nil {
		return fmt.Errorf("filepath.Match(%q, %q) = %t, %s, want false, nil", name, name+"x", matched, text(err))
	}

	return nil
}

// fuzzJWTHeader is a JWT header that jwt-go accepts, base64url encoded.
const fuzzJWTHeader = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9" // {"alg":"HS256","typ":"JWT"}

// proxiedClaims is the part of a proxiedToken that readProxiedToken reads.
type proxiedClaims struct {
	readable, hasExp bool
	exp, iat         int64
}

// payloadToken is a stored token with fuzzJWTHeader and payload as its
// claims.
func payloadToken(payload []byte) string {
	return encoded(fuzzJWTHeader + "." + base64.RawURLEncoding.EncodeToString(payload) + ".sig")
}

// proxiedModel reads stored token enc by the rules that readProxiedToken and
// jwt-go document, without either. It returns false when it cannot tell
// whether jwt-go accepts the header: the token is then unreadable or has the
// claims it returns.
func proxiedModel(enc string) (proxiedClaims, bool) {
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return proxiedClaims{}, true
	}

	parts := strings.Split(string(raw), ".")
	if len(parts) != 3 {
		return proxiedClaims{}, true
	}

	// jwt-go pads each segment to a multiple of 4 and decodes it as base64url
	seg := parts[1] + strings.Repeat("=", (4-len(parts[1])%4)%4)

	payload, err := base64.URLEncoding.DecodeString(seg)
	if err != nil {
		return proxiedClaims{}, true
	}

	claims := payloadModel(payload)

	return claims, !claims.readable || parts[0] == fuzzJWTHeader
}

// payloadModel reads the claims payload of a JWT as jwt-go decodes it: the
// first JSON value, an object or null, with every number a float64.
func payloadModel(payload []byte) proxiedClaims {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()

	var claims map[string]any
	if err := dec.Decode(&claims); err != nil || !floatsOnly(claims) {
		return proxiedClaims{}
	}

	exp, hasExp := unixModel(claims["exp"])
	iat, _ := unixModel(claims["iat"])

	return proxiedClaims{readable: true, hasExp: hasExp && exp != 0, exp: exp, iat: iat}
}

// floatsOnly reports whether every number in v parses as a float64, as
// encoding/json requires to decode it into an interface value.
func floatsOnly(v any) bool {
	switch v := v.(type) {
	case json.Number:
		_, err := strconv.ParseFloat(string(v), 64)

		return err == nil
	case map[string]any:
		for _, e := range v {
			if !floatsOnly(e) {
				return false
			}
		}
	case []any:
		for _, e := range v {
			if !floatsOnly(e) {
				return false
			}
		}
	}

	return true
}

// unixModel is the claim v as a float64, truncated toward zero and clamped to
// int64, and false when v is not a number.
func unixModel(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}

	f, err := strconv.ParseFloat(string(n), 64)
	if err != nil {
		return 0, false
	}

	i, _ := big.NewFloat(f).Int(nil)

	switch {
	case i.Cmp(big.NewInt(math.MaxInt64)) > 0:
		return math.MaxInt64, true
	case i.Cmp(big.NewInt(math.MinInt64)) < 0:
		return math.MinInt64, true
	}

	return i.Int64(), true
}

// proxiedRank is the group of t in the compareProxied order: unreadable, no
// exp claim, then an exp claim.
func proxiedRank(t proxiedToken) int {
	switch {
	case !t.readable:
		return 0
	case !t.hasExp:
		return 1
	}

	return 2
}

// FuzzReadProxiedToken checks readProxiedToken against proxiedModel, both on
// a token with a fuzzed claims payload and on a fuzzed stored token, and
// checks compareProxied against fixed tokens of each group.
func FuzzReadProxiedToken(f *testing.F) {
	exp := time.Unix(1_700_000_000, 0)

	for _, payload := range []string{
		`{"sub":"bob","exp":1700000000,"iat":1699990000}`, `{"jti":"no exp"}`, `{"exp":"tomorrow"}`, `{"exp":0}`,
		`{"exp":0.5}`, `{"exp":-0.5}`, `{"exp":-0}`, `{"exp":1000000000.9}`, `{"exp":-1}`, `{"exp":true}`,
		`{"exp":null}`, `{"exp":{"n":1}}`, `{"exp":[1]}`, `{"exp":1e300}`, `{"exp":-1e300}`, `{"exp":1e400}`,
		`{"exp":9223372036854775807}`, `{"exp":9223372036854775295}`, `{"exp":9223372036854775296}`,
		`{"exp":-9223372036854775808}`, `{"exp":-9223372036854777856}`, `{"exp":1e-400}`,
		`{"iat":0.5}`, `{"iat":"now"}`, `{"exp":2,"iat":-1e300}`, `{"exp":2,"iat":1e300}`, `{"exp":1,"exp":"x"}`,
		`{"jti":"x","n":[1e400]}`, `{"exp":1}trailing`, `{"exp":1} {"exp":2}`, `{"exp":`, `{bad`, ``, `null`, `[]`,
		`1`, `"exp"`, "{\"exp\":1,\"sub\":\"\xff\"}",
	} {
		f.Add([]byte(payload), "")
	}

	for _, enc := range []string{
		"", "!!!", "not base64", encoded("not a JWT"), encoded("a.b"), encoded("a.b.c.d"),
		encoded(fuzzJWTHeader + "..sig"), encoded(fuzzJWTHeader + ".e30"), encoded(fuzzJWTHeader + ".e30=.sig"),
		encoded(fuzzJWTHeader + ".e30.sig.x"), encoded(fuzzJWTHeader + ".!!.sig"), encoded("e30.e30.sig"),
		encoded("eyJhbGciOiJub25lIn0.e30."), encoded("eyJhbGciOiJYWCJ9.e30.sig"), encoded("bearer " + fuzzJWTHeader + ".e30.sig"),
		proxyJWT(f, jwt.MapClaims{"exp": exp.Unix()}),
		base64.URLEncoding.EncodeToString([]byte(proxyJWT(f, jwt.MapClaims{"exp": exp.Unix()}))),
		encoded(expiringJWT(f, "expired", exp)), encoded(proxyJWT(f, jwt.MapClaims{"jti": "no exp"})),
		encoded(proxyJWT(f, jwt.MapClaims{"jti": "text exp", "exp": "tomorrow"})),
		encoded(proxyJWT(f, jwt.MapClaims{"jti": "exp 0", "exp": 0})),
	} {
		f.Add([]byte("{}"), enc)
	}

	others := []proxiedToken{
		readProxiedToken(encoded("not a JWT")),
		readProxiedToken(encoded(proxyJWT(f, jwt.MapClaims{"jti": "no exp"}))),
		readProxiedToken(encoded(expiringJWT(f, "other", exp))),
	}

	f.Fuzz(func(t *testing.T, payload []byte, enc string) {
		for _, enc := range []string{payloadToken(payload), enc} {
			if err := proxiedCheck(enc, others); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// proxiedCheck checks readProxiedToken(enc) against proxiedModel, and
// compareProxied of it with itself and with each of others.
func proxiedCheck(enc string, others []proxiedToken) error {
	tok := readProxiedToken(enc)
	got := proxiedClaims{readable: tok.readable, hasExp: tok.hasExp, exp: tok.exp, iat: tok.iat}

	want, sure := proxiedModel(enc)

	switch {
	case tok.enc != enc:
		return fmt.Errorf("readProxiedToken(%q).enc = %q, want the input", enc, tok.enc)
	case got != want && (sure || got != proxiedClaims{}):
		return fmt.Errorf("readProxiedToken(%q) = %+v, want %+v (or unreadable: %t)", enc, got, want, !sure)
	case !got.readable && (got.hasExp || got.exp != 0 || got.iat != 0):
		return fmt.Errorf("readProxiedToken(%q) = %+v, unreadable with claims", enc, got)
	case got.hasExp && got.exp == 0:
		return fmt.Errorf("readProxiedToken(%q) = %+v, exp 0 counted as an exp claim", enc, got)
	case compareProxied(tok, tok) != 0:
		return fmt.Errorf("compareProxied(%+v, itself) = %d, want 0", tok, compareProxied(tok, tok))
	}

	for _, o := range others {
		ab, ba := min(max(compareProxied(tok, o), -1), 1), min(max(compareProxied(o, tok), -1), 1)

		if ab != -ba {
			return fmt.Errorf("compareProxied(%+v, %+v) = %d and %d reversed, want opposite signs", tok, o, ab, ba)
		}

		if r := min(max(proxiedRank(tok)-proxiedRank(o), -1), 1); r != 0 && ab != r {
			return fmt.Errorf("compareProxied(%+v, %+v) = %d, want %d by readable and exp", tok, o, ab, r)
		}
	}

	return nil
}
