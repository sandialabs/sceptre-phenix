package mm

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"phenix/util/mm/mmcli"
)

// ErrUnsafeArg is returned for a value minimega would not take as the one
// literal argument phenix writes it into a command as. It is
// mmcli.ErrUnsafeArg, so [errors.Is] matches the errors of both packages.
var ErrUnsafeArg = mmcli.ErrUnsafeArg

// ErrArgSyntax is returned for a value that minimega cannot split into arguments: a quote with no end, or a
// backslash before a character that minimega does not escape.
var ErrArgSyntax = errors.New("minimega cannot split the arguments")

// SplitArgs splits s into arguments as minimega splits a command line. White space separates arguments, single or
// double quotes group text, a backslash escapes \, ", ', #, r, n or t, and a "#" outside quotes starts a comment.
func SplitArgs(s string) ([]string, error) {
	var (
		args    []string
		content strings.Builder
		quote   rune
		escaped bool
		emit    bool // a quoted empty string is an argument
	)

	escapes := map[rune]rune{'r': '\r', 'n': '\n', 't': '\t', '\\': '\\', '"': '"', '\'': '\'', '#': '#'}

	for _, r := range s {
		switch {
		case escaped:
			v, ok := escapes[r]
			if !ok {
				return nil, fmt.Errorf("%w: %q has an unexpected escaped character %q", ErrArgSyntax, s, r)
			}

			content.WriteRune(v)

			escaped = false
		case r == '\\':
			escaped = true
		case quote != 0 && r == quote:
			quote, emit = 0, true
		case quote != 0:
			content.WriteRune(r)
		case r == '"' || r == '\'':
			quote = r
		case r == '#':
			return appendArg(args, &content, emit), nil
		case unicode.IsSpace(r):
			args, emit = appendArg(args, &content, emit), false
		default:
			content.WriteRune(r)
		}
	}

	switch {
	case escaped:
		return nil, fmt.Errorf("%w: %q ends with a backslash", ErrArgSyntax, s)
	case quote != 0:
		return nil, fmt.Errorf("%w: %q has no closing %c", ErrArgSyntax, s, quote)
	}

	return appendArg(args, &content, emit), nil
}

// appendArg appends the argument in content to args, when it is not empty or emit is set, and resets content.
func appendArg(args []string, content *strings.Builder, emit bool) []string {
	if content.Len() > 0 || emit {
		args = append(args, content.String())
		content.Reset()
	}

	return args
}

// ValidateArg returns an error wrapping ErrUnsafeArg unless minimega takes s, written bare, as one literal
// argument: s is not empty, has no white space, quote, backslash or "#", and passes ValidateQuotedArg.
func ValidateArg(s string) error {
	if s == "" {
		return fmt.Errorf("%w: empty value", ErrUnsafeArg)
	}

	if i := strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(`'#`, r) }); i >= 0 {
		return unsafeRune(s, i)
	}

	return ValidateQuotedArg(s)
}

// ValidateQuotedArg returns an error wrapping ErrUnsafeArg unless minimega takes s, double-quoted, as one literal
// argument: UTF-8 with no quote, backslash, "$", control character but \n or \t, or file:/http:/https:/tar: scheme.
func ValidateQuotedArg(s string) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %q is not UTF-8", ErrUnsafeArg, s)
	}

	unsafe := func(r rune) bool {
		return r == '"' || r == '\\' || r == '$' || (unicode.IsControl(r) && r != '\n' && r != '\t')
	}

	if i := strings.IndexFunc(s, unsafe); i >= 0 {
		return unsafeRune(s, i)
	}

	if scheme, ok := fetchedScheme(s); ok {
		return fmt.Errorf("%w: %q starts with the %s: scheme minimega fetches", ErrUnsafeArg, s, scheme)
	}

	return nil
}

// fetchedScheme returns the URL scheme of s if minimega replaces an argument s
// with a local file it fetches: file:, http:, https: or tar:.
func fetchedScheme(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil {
		return "", false
	}

	switch u.Scheme {
	case "file", "http", "https", "tar":
		return u.Scheme, true
	}

	return "", false
}

// ValidateUnexpanded returns an error wrapping ErrUnsafeArg if minimega would
// change s before it runs a command with s in it. minimega expands environment
// variables ($VAR, ${VAR}, $1) in every argument, also in quotes, and replaces
// an argument that starts with a file:, http:, https: or tar: scheme with a
// local file. s can hold several words, such as a whole command.
func ValidateUnexpanded(s string) error {
	if os.Expand(s, func(string) string { return "" }) != s {
		return fmt.Errorf("%w: minimega expands the $ in %q as an environment variable", ErrUnsafeArg, s)
	}

	for _, word := range append([]string{s}, strings.Fields(s)...) {
		if scheme, ok := fetchedScheme(strings.Trim(word, `"'`)); ok {
			return fmt.Errorf("%w: minimega reads %q in %q as a %s URL", ErrUnsafeArg, word, s, scheme)
		}
	}

	return nil
}

// maxCommandLen is the longest command, in bytes, that ValidateCommand takes.
// minimega reads a script with a [bufio.Scanner], which stops at a 64 KiB line.
const maxCommandLen = 4096

// ValidateCommand returns an error wrapping ErrUnsafeArg unless phenix can
// write s as one line of a minimega script that minimega runs as written: s is
// UTF-8, not blank, at most 4096 bytes, has no "$" and no control character
// (so no line break), and passes ValidateUnexpanded. It does not check that
// minimega knows the command.
func ValidateCommand(s string) error {
	if len(s) > maxCommandLen {
		return fmt.Errorf("%w: command is %d bytes, the limit is %d", ErrUnsafeArg, len(s), maxCommandLen)
	}

	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %q is not UTF-8", ErrUnsafeArg, s)
	}

	if strings.TrimSpace(s) == "" {
		return fmt.Errorf("%w: empty command", ErrUnsafeArg)
	}

	if i := strings.IndexFunc(s, func(r rune) bool { return r == '$' || unicode.IsControl(r) }); i >= 0 {
		return unsafeRune(s, i)
	}

	return ValidateUnexpanded(s)
}

// ValidateTags returns the ValidateQuotedArg error of the first VM tag key or
// value, in key order, minimega would not take as written.
func ValidateTags(tags map[string]string) error {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	for _, k := range keys {
		if err := ValidateQuotedArg(k); err != nil {
			return fmt.Errorf("tag key: %w", err)
		}

		if err := ValidateQuotedArg(tags[k]); err != nil {
			return fmt.Errorf("value of tag %q: %w", k, err)
		}
	}

	return nil
}

func unsafeRune(s string, i int) error {
	r, _ := utf8.DecodeRuneInString(s[i:])

	return fmt.Errorf("%w: %q contains %q", ErrUnsafeArg, s, r)
}
