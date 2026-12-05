package rbac

import (
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/activeshadow/structs"
	"github.com/dgrijalva/jwt-go"
	"github.com/mitchellh/mapstructure"
	"golang.org/x/crypto/bcrypt"

	"phenix/api/config"
	"phenix/store"
	v1 "phenix/types/version/v1"
)

// passwordCost is the bcrypt cost of stored password hashes.
var passwordCost = bcrypt.DefaultCost //nolint:gochecknoglobals // tests lower it

/*
version: v1
kind: User
metadata:
	name: <username>
spec:
	username: <username>
	password: <bas64 encoded password>
	firstName: <first name>
	lastName: <last name>
	rbac:
		roleName: <role name>
		policies:
		- resources:
			- vms
			resourceNames:
			- foo_*
			- bar_inverter
			verbs:
			- list
		- resources:
			- vms/screenshot
			- vms/vnc
			resourceNames:
			- foo_*
			- bar_inverter
			verbs:
			- get
*/

var (
	ErrPasswordInvalid = errors.New("password invalid")

	// ErrUserExists is returned by [NewUser] for a name another user has.
	ErrUserExists = errors.New("user already exists")

	// ErrInvalidUsername is wrapped by every error that [ValidateUsername]
	// returns.
	ErrInvalidUsername = errors.New("invalid username")
)

// validUsername matches a username that is one URL path segment as it is,
// and that is not a dot segment or a resource name pattern.
var validUsername = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+-]*$`)

// ValidateUsername returns an error that wraps [ErrInvalidUsername] when u
// does not start with an ASCII letter or digit, or contains a character other
// than ASCII letters, digits, '.', '_', '@', '+' and '-'.
func ValidateUsername(u string) error {
	if !validUsername.MatchString(u) {
		return fmt.Errorf(
			"%w %q: start with a letter or digit, and use only letters, digits, '.', '_', '@', '+' and '-'",
			ErrInvalidUsername, u,
		)
	}

	return nil
}

const tokenProxied = "proxied"

// maxProxiedTokens is the most proxied tokens a user keeps, one for each
// session behind the proxy, such as a browser or a CLI client. It bounds the
// user's record for a client that signs in again and again.
const maxProxiedTokens = 10

// userLocks holds a mutex per user name that serializes changes to the user's
// record in one phenix process (see [User.update]).
var userLocks sync.Map //nolint:gochecknoglobals // one lock per user for the process

type User struct {
	Spec *v1.UserSpec

	config *store.Config
}

// NewUser creates and stores the user u with the password p. For a name
// another user has, the error wraps [ErrUserExists]. For a name that
// [ValidateUsername] refuses, the error wraps [ErrInvalidUsername].
func NewUser(u, p, firstName, lastName string) (*User, error) {
	if err := ValidateUsername(u); err != nil {
		return nil, err
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(p), passwordCost)
	if err != nil {
		return nil, fmt.Errorf("hashing password: %w", err)
	}

	spec := &v1.UserSpec{ //nolint:exhaustruct // partial initialization
		Username:  u,
		Password:  string(hashed),
		FirstName: firstName,
		LastName:  lastName,
	}

	c := &store.Config{ //nolint:exhaustruct // partial initialization
		Version:  "phenix.sandia.gov/v1",
		Kind:     "User",
		Metadata: store.ConfigMetadata{Name: u}, //nolint:exhaustruct // partial initialization
		Spec:     structs.MapDefaultCase(spec, structs.CASESNAKE),
	}

	if err := store.Create(c); err != nil {
		if errors.Is(err, store.ErrExist) {
			return nil, fmt.Errorf("creating user %s: %w", u, ErrUserExists)
		}

		return nil, fmt.Errorf("creating user %s: %w", u, err)
	}

	return &User{Spec: spec, config: c}, nil
}

func GetUsers() ([]*User, error) {
	configs, err := config.List("user")
	if err != nil {
		return nil, fmt.Errorf("getting user configs: %w", err)
	}

	users := make([]*User, len(configs))

	for i, c := range configs {
		var u v1.UserSpec

		err := mapstructure.Decode(c.Spec, &u)
		if err != nil {
			return nil, fmt.Errorf("decoding user config: %w", err)
		}

		users[i] = &User{Spec: &u, config: &c}
	}

	return users, nil
}

func GetUser(uname string) (*User, error) {
	c, err := config.Get("user/" + uname)
	if err != nil {
		return nil, fmt.Errorf("getting user config: %w", err)
	}

	var u v1.UserSpec
	if err := mapstructure.Decode(c.Spec, &u); err != nil {
		return nil, fmt.Errorf("decoding user config: %w", err)
	}

	return &User{Spec: &u, config: c}, nil
}

func (u User) Username() string {
	return u.Spec.Username
}

func (u User) FirstName() string {
	return u.Spec.FirstName
}

func (u User) LastName() string {
	return u.Spec.LastName
}

func (u User) RoleName() string {
	if u.Spec.Role == nil {
		disabled, err := RoleFromConfig("disabled")
		if err != nil {
			return ""
		}

		return disabled.Spec.Name
	}

	return u.Spec.Role.Name
}

func (u User) UpdateFirstName(name string) error {
	err := u.update(func(spec *v1.UserSpec) {
		spec.FirstName = name
	})
	if err != nil {
		return fmt.Errorf("updating user first name: %w", err)
	}

	return nil
}

func (u User) UpdateLastName(name string) error {
	err := u.update(func(spec *v1.UserSpec) {
		spec.LastName = name
	})
	if err != nil {
		return fmt.Errorf("updating user last name: %w", err)
	}

	return nil
}

func (u User) UpdatePassword(old, newPass string) error {
	if err := u.ValidatePassword(old); err != nil {
		return err
	}

	hashed, err := bcrypt.GenerateFromPassword([]byte(newPass), passwordCost)
	if err != nil {
		return fmt.Errorf("generating password hash: %w", err)
	}

	err = u.update(func(spec *v1.UserSpec) {
		spec.Password = string(hashed)
	})
	if err != nil {
		return fmt.Errorf("updating user password: %w", err)
	}

	return nil
}

// GetProxyToken returns the stored proxied token, base64 encoded, with the
// latest exp, or "" when the user has none. A token without an exp ranks
// lowest.
func (u User) GetProxyToken() string {
	var (
		latest proxiedToken
		found  bool
	)

	for enc, note := range u.Spec.Tokens {
		if note != tokenProxied {
			continue
		}

		if t := readProxiedToken(enc); !found || compareProxied(t, latest) > 0 {
			latest, found = t, true
		}
	}

	return latest.enc
}

// AddToken stores token for the user with note. A proxied token (note
// "proxied") also drops the user's other proxied tokens that are expired or
// unreadable, and those that expire first above [maxProxiedTokens].
func (u User) AddToken(token, note string) error {
	enc := base64.StdEncoding.EncodeToString([]byte(token))

	err := u.update(func(spec *v1.UserSpec) {
		if spec.Tokens == nil {
			spec.Tokens = make(map[string]string)
		}

		spec.Tokens[enc] = note

		if note == tokenProxied {
			pruneProxiedTokens(spec.Tokens, enc, time.Now())
		}
	})
	if err != nil {
		return fmt.Errorf("persisting new user token: %w", err)
	}

	return nil
}

func (u User) DeleteToken(token string) error {
	enc := base64.StdEncoding.EncodeToString([]byte(token))

	err := u.update(func(spec *v1.UserSpec) {
		delete(spec.Tokens, enc)
	})
	if err != nil {
		return fmt.Errorf("deleting user token: %w", err)
	}

	return nil
}

func (u User) ValidateToken(token string) error {
	enc := base64.StdEncoding.EncodeToString([]byte(token))

	if _, ok := u.Spec.Tokens[enc]; ok {
		return nil
	}

	return errors.New("token not found for user")
}

func (u User) ValidatePassword(p string) error {
	err := bcrypt.CompareHashAndPassword([]byte(u.Spec.Password), []byte(p))
	if err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			return ErrPasswordInvalid
		}

		return err
	}

	return nil
}

func (u User) Save() error {
	err := store.Update(u.config)
	if err != nil {
		return fmt.Errorf("updating user in store: %w", err)
	}

	return nil
}

func (u User) Role() (Role, error) {
	if u.Spec.Role == nil {
		disabled, err := RoleFromConfig("disabled")
		if err != nil {
			return Role{}, fmt.Errorf("getting disabled role: %w", err)
		}

		return *disabled, nil
	}

	return *newRole(u.Spec.Role, nil), nil
}

func (u *User) SetRole(role *Role) error {
	err := u.update(func(spec *v1.UserSpec) {
		spec.Role = role.Spec
	})
	if err != nil {
		return fmt.Errorf("setting user role: %w", err)
	}

	return nil
}

// update applies change to the user's stored record under the user's lock and
// saves it, so parallel requests keep each other's changes.
func (u User) update(change func(spec *v1.UserSpec)) error {
	return u.updateIf(func(spec *v1.UserSpec) bool {
		change(spec)

		return true
	})
}

// updateIf is update, but saves nothing when change reports no change.
func (u User) updateIf(change func(spec *v1.UserSpec) bool) error {
	name := u.config.Metadata.Name

	lock, _ := userLocks.LoadOrStore(name, new(sync.Mutex))
	mu, _ := lock.(*sync.Mutex)

	mu.Lock()
	defer mu.Unlock()

	current, err := GetUser(name)
	if err != nil {
		return err
	}

	if !change(current.Spec) {
		*u.Spec = *current.Spec
		*u.config = *current.config

		return nil
	}

	current.config.Spec = structs.MapDefaultCase(current.Spec, structs.CASESNAKE)

	if err := current.Save(); err != nil {
		return err
	}

	*u.Spec = *current.Spec
	*u.config = *current.config

	return nil
}

// proxiedToken is a stored proxied token with the claims that order it,
// read without checking the signature, as the proxy-jwt middleware reads it.
type proxiedToken struct {
	enc      string // the token as stored, base64 encoded
	readable bool   // the proxy-jwt middleware can parse the token
	hasExp   bool
	exp      int64 // the exp claim, in Unix seconds
	iat      int64 // the iat claim, in Unix seconds, or 0
}

// readProxiedToken reads the exp and iat claims of the stored token enc.
func readProxiedToken(enc string) proxiedToken {
	t := proxiedToken{enc: enc} //nolint:exhaustruct // filled below when readable

	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return t
	}

	token, _, err := new(jwt.Parser).ParseUnverified(string(raw), jwt.MapClaims{})
	if err != nil {
		return t
	}

	claims, _ := token.Claims.(jwt.MapClaims)

	t.readable = true
	t.exp, t.hasExp = unixClaim(claims["exp"])
	t.hasExp = t.hasExp && t.exp != 0 // jwt-go treats exp 0 as unset
	t.iat, _ = unixClaim(claims["iat"])

	return t
}

// unixClaim returns the NumericDate claim v in Unix seconds, and false when
// it is not a number. The unverified parser decodes numbers as float64.
func unixClaim(v any) (int64, bool) {
	n, ok := v.(float64)

	switch {
	case !ok:
		return 0, false
	case n >= math.MaxInt64:
		return math.MaxInt64, true
	case n <= math.MinInt64:
		return math.MinInt64, true
	}

	return int64(n), true
}

// compareProxied orders proxied tokens from the one to drop first to the one
// to keep last: unreadable ones, then those without an exp claim, then by
// exp, iat and the stored text.
func compareProxied(a, b proxiedToken) int {
	rank := func(b bool) int {
		if b {
			return 1
		}

		return 0
	}

	return cmp.Or(
		cmp.Compare(rank(a.readable), rank(b.readable)),
		cmp.Compare(rank(a.hasExp), rank(b.hasExp)),
		cmp.Compare(a.exp, b.exp),
		cmp.Compare(a.iat, b.iat),
		strings.Compare(a.enc, b.enc),
	)
}

// pruneProxiedTokens deletes from tokens each proxied token other than keep
// that the proxy-jwt middleware cannot parse, so that no request can match,
// or whose exp is before now. It then deletes the others in [compareProxied]
// order until at most maxProxiedTokens-1 remain beside keep. A token without
// an exp claim is kept until the cap drops it, as the proxy-jwt middleware
// accepts it.
func pruneProxiedTokens(tokens map[string]string, keep string, now time.Time) {
	var others []proxiedToken

	for enc, note := range tokens {
		if note != tokenProxied || enc == keep {
			continue
		}

		t := readProxiedToken(enc)
		if !t.readable || (t.hasExp && now.Unix() > t.exp) {
			delete(tokens, enc)

			continue
		}

		others = append(others, t)
	}

	if extra := len(others) - (maxProxiedTokens - 1); extra > 0 {
		slices.SortFunc(others, compareProxied)

		for _, t := range others[:extra] {
			delete(tokens, t.enc)
		}
	}
}
