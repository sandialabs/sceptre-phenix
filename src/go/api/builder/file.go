package builder

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"phenix/types/builder"
)

// DocumentFile is a Builder document read from the text of a file.
type DocumentFile struct {
	// Data is the canonical JSON encoding of the document. Digest is the
	// digest of the document, which a document reference uses to pin a file.
	// It is not the digest of the bytes of the file.
	Data   []byte
	Digest string
	// Document is the decoded, validated document.
	Document *builder.Document
}

// DocumentFileReason says why a Builder file cannot be used. The reasons are
// a closed set. A [DocumentFileError] never says more than its reason and the
// path it was asked for.
type DocumentFileReason string

const (
	// DocumentFileOutside is a path that is not below the directory Builder
	// files are read from, or is below a directory excluded from it.
	DocumentFileOutside DocumentFileReason = "outside"
	// DocumentFileMissing is a path where nothing exists. This includes a
	// path that continues through a regular file.
	DocumentFileMissing DocumentFileReason = "missing"
	// DocumentFileUnreadable is a file that cannot be opened or read. The
	// cause is permissions, a symbolic link that leaves the directory or has
	// an absolute target, an I/O error, or a path a document reference may
	// not hold.
	DocumentFileUnreadable DocumentFileReason = "unreadable"
	// DocumentFileNotRegular is a directory, a named pipe, a device or any
	// other path that is not a regular file.
	DocumentFileNotRegular DocumentFileReason = "not-regular"
	// DocumentFileTooLarge is a file, or a document, of more than
	// [MaxDocumentBytes].
	DocumentFileTooLarge DocumentFileReason = "too-large"
	// DocumentFileInvalid is a file that does not hold a valid Builder
	// document.
	DocumentFileInvalid DocumentFileReason = "invalid"
	// DocumentFileDigest is a file whose document does not have the digest
	// that the reference to the file pins. [ReadDocumentFile] never returns
	// it. The caller that holds the reference returns it.
	DocumentFileDigest DocumentFileReason = "digest"
)

// DocumentFileError says why a Builder file that a reference names cannot be
// used. Its message is a fixed sentence with the path. It holds nothing of the
// file content, because the caller did not supply the file.
type DocumentFileError struct {
	Reason DocumentFileReason
	// Path is the path the reference names.
	Path string
	// Root is the directory Builder files are read from, for
	// [DocumentFileOutside].
	Root string
	// Topology is the topology whose reference pins the file, for
	// [DocumentFileDigest].
	Topology string
}

func (e *DocumentFileError) Error() string {
	switch e.Reason {
	case DocumentFileOutside:
		return fmt.Sprintf(
			"Builder file %s is outside %s, the directory that phēnix reads Builder files from.", e.Path, e.Root,
		)
	case DocumentFileMissing:
		return fmt.Sprintf("Builder file %s does not exist on this server.", e.Path)
	case DocumentFileUnreadable:
		return fmt.Sprintf("Could not read Builder file %s.", e.Path)
	case DocumentFileNotRegular:
		return fmt.Sprintf("Builder file %s is not a regular file.", e.Path)
	case DocumentFileTooLarge:
		return fmt.Sprintf("Builder file %s is larger than 5 MiB.", e.Path)
	case DocumentFileInvalid:
		return fmt.Sprintf(
			"Builder file %s is not a valid Builder document. Upload it in Builder to see why.", e.Path,
		)
	case DocumentFileDigest:
		return fmt.Sprintf("Builder file %s does not match the digest that topology %s records for it.", e.Path, e.Topology)
	}

	return fmt.Sprintf("Cannot use Builder file %s.", e.Path)
}

// Unwrap lets [errors.Is] match the error of this package the reason
// corresponds to: [ErrNotFound], [ErrTooLarge], or else [ErrInvalid].
func (e *DocumentFileError) Unwrap() error {
	switch e.Reason {
	case DocumentFileMissing:
		return ErrNotFound
	case DocumentFileTooLarge:
		return ErrTooLarge
	case DocumentFileOutside, DocumentFileUnreadable, DocumentFileNotRegular, DocumentFileInvalid, DocumentFileDigest:
	}

	return ErrInvalid
}

// documentFileParsing gives the parser the text of only one Builder file at a
// time. Parsed YAML takes many times the memory of its text: about 400 MiB
// for 5 MiB of short list items. Every request for a document reads its file
// again, so concurrent requests would otherwise multiply that memory. Only
// parsing waits here, never the read of a file, which can hang.
var documentFileParsing sync.Mutex //nolint:gochecknoglobals // bounds the memory of this process

// ParseDocumentText decodes and validates the JSON or YAML text of a Builder
// file. It expands no "${NAME}". Its error quotes the text, so it is only for a
// caller that supplied the text.
func ParseDocumentText(text []byte) (*DocumentFile, error) {
	if len(text) == 0 {
		return nil, newValidationError("document", "must not be empty")
	}

	if int64(len(text)) > MaxDocumentBytes {
		return nil, newTooLargeError("document", int64(len(text)), MaxDocumentBytes)
	}

	data, err := builder.JSONFromText(text)
	if err != nil {
		return nil, newValidationCause("document", "is not a valid builder document", err)
	}

	canonical, doc, err := canonicalDocument(data)
	if err != nil {
		return nil, err
	}

	return &DocumentFile{Data: canonical, Digest: digestOf(canonical), Document: doc}, nil
}

// errNotRegular and errLarger are the errors of [readRegular] for a file that
// is a directory, a named pipe, a device or anything else but a regular file,
// and for one that is larger than its limit.
var (
	errNotRegular = errors.New("is not a regular file")
	errLarger     = errors.New("is larger")
)

// ReadDocumentFile reads the Builder document at path below root and outside
// excluded, for a caller that did not choose the path. It opens the file
// through [os.Root], so a link must have a relative target that stays below
// root. Every failure is a [DocumentFileError], which tells nothing of the file.
func ReadDocumentFile(root string, excluded []string, path string) (*DocumentFile, error) {
	fail := func(reason DocumentFileReason) error {
		return &DocumentFileError{Reason: reason, Path: path, Root: root, Topology: ""}
	}

	// Decoding a reference validates it, so this refuses only a path that
	// came here some other way. A path that is not clean could name a file
	// above root, and a path without a document extension could name the
	// store file.
	if ValidateDocumentPath(path) != nil {
		return nil, fail(DocumentFileUnreadable)
	}

	base, relative, served := servedDocumentPath(root, excluded, path)
	if !served {
		return nil, fail(DocumentFileOutside)
	}

	data, reason := readRegularFile(base, relative)
	if reason != "" {
		return nil, fail(reason)
	}

	// A defer unlocks it, so a parser that panics does not make every later
	// file wait.
	file, err := func() (*DocumentFile, error) {
		documentFileParsing.Lock()
		defer documentFileParsing.Unlock()

		return ParseDocumentText(data)
	}()

	switch {
	case errors.Is(err, ErrTooLarge):
		return nil, fail(DocumentFileTooLarge)
	case err != nil:
		// The cause quotes the file, so it goes no further.
		return nil, fail(DocumentFileInvalid)
	}

	return file, nil
}

// servedDocumentPath returns the directory [ReadDocumentFile] opens for
// path and the path relative to it. It returns false for a path that is not
// below root or is below an excluded directory. The directories are those of
// this process: a relative one is below its working directory.
func servedDocumentPath(root string, excluded []string, path string) (string, string, bool) {
	if root == "" {
		return "", "", false
	}

	directories := make([]string, 0, len(excluded)+1)

	for _, directory := range append([]string{root}, excluded...) {
		if directory == "" {
			continue
		}

		absolute, err := filepath.Abs(directory)
		if err != nil {
			return "", "", false
		}

		directories = append(directories, absolute)
	}

	base, exclusions := directories[0], directories[1:]

	relative, below := pathBelow(base, path)
	if !below || belowAny(exclusions, path) || linksIntoExcluded(exclusions, path) {
		return "", "", false
	}

	return base, relative, true
}

// pathBelow reports whether path names something below the directory, and
// returns the path relative to it. The directory itself is not below it. It
// resolves no link: it compares both as they are written.
func pathBelow(directory, path string) (string, bool) {
	if directory == "" {
		return "", false
	}

	relative, err := filepath.Rel(filepath.Clean(directory), path)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}

	return relative, true
}

// belowAny reports whether path names something below one of the
// directories (see [pathBelow]).
func belowAny(directories []string, path string) bool {
	for _, directory := range directories {
		if _, below := pathBelow(directory, path); below {
			return true
		}
	}

	return false
}

// linksIntoExcluded reports whether path resolves, through the symbolic
// links in place now, to a file below an excluded directory. The excluded
// directory can itself be named through links. A path that cannot be
// resolved resolves nowhere. Opening it reports why.
func linksIntoExcluded(excluded []string, path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}

	for _, directory := range excluded {
		if _, below := pathBelow(directory, resolved); below {
			return true
		}

		target, err := filepath.EvalSymlinks(directory)
		if err != nil {
			continue
		}

		if _, below := pathBelow(target, resolved); below {
			return true
		}
	}

	return false
}

// readRegularFile returns the content of the regular file at the relative
// path below root, of at most [MaxDocumentBytes], or why it cannot be read.
func readRegularFile(root, relative string) ([]byte, DocumentFileReason) {
	directory, err := os.OpenRoot(root)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, DocumentFileMissing
	case err != nil:
		return nil, DocumentFileUnreadable
	}

	defer func() { _ = directory.Close() }()

	data, err := readFileIn(directory, relative, MaxDocumentBytes)

	switch {
	case err == nil:
		return data, ""
	// A path through a regular file is missing, the same as a path through a
	// name that does not exist. Thus the answer does not say which names below
	// root are files.
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return nil, DocumentFileMissing
	case errors.Is(err, errNotRegular):
		return nil, DocumentFileNotRegular
	case errors.Is(err, errLarger):
		return nil, DocumentFileTooLarge
	}

	return nil, DocumentFileUnreadable
}

// readFileIn returns the content of the regular file of the given name in
// root, of at most limit bytes. Its error says why the file cannot be used.
func readFileIn(root *os.Root, name string, limit int64) ([]byte, error) {
	// Opening a named pipe for reading waits for a writer unless the open is
	// non-blocking.
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, unreadableFile(err)
	}

	defer func() { _ = file.Close() }()

	return readRegular(file, limit)
}

// readRegular returns the content of an open regular file, of at most limit
// bytes. Only the read bounds it, because the size a file reports is not
// always the size of its content, and the file can grow.
func readRegular(file *os.File, limit int64) ([]byte, error) {
	info, err := file.Stat()

	switch {
	case err != nil:
		return nil, unreadableFile(err)
	case !info.Mode().IsRegular():
		return nil, errNotRegular
	}

	data, err := io.ReadAll(io.LimitReader(file, limit+1))

	switch {
	case err != nil:
		return nil, unreadableFile(err)
	case int64(len(data)) > limit:
		return nil, fmt.Errorf("%w than %d bytes", errLarger, limit)
	}

	return data, nil
}

// unreadableFile is the error for a file that cannot be opened or read.
func unreadableFile(err error) error {
	return fmt.Errorf("the server cannot read the file: %w", err)
}
