package vm

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"

	"phenix/api/experiment"
	"phenix/util/file"
	"phenix/util/mm"
)

const (
	// maxRecordingName is the most bytes of the name of an uploaded recording, the limit of the file systems of Linux.
	maxRecordingName = 255

	// gzipMagic is the start of each gzip file, and so of each screen recording.
	gzipMagic = "\x1f\x8b"

	bytesPerMiB = 1 << 20
)

var (
	// ErrInvalidRecordingName is the error for a file whose name an uploaded recording cannot have.
	ErrInvalidRecordingName = errors.New(
		"a recording file name must have only letters, digits, '.', '_' and '-', start with a letter or a digit, " +
			"and end in .kb or .fb",
	)

	// ErrNotScreenRecording is the error for a .fb file that can never play.
	ErrNotScreenRecording = errors.New("not a screen recording: the file is not gzip data")

	// ErrNoRecordingFiles is the error for an upload with no file.
	ErrNoRecordingFiles = errors.New("no files to upload")
)

// uploadNameRegex is the name of an uploaded recording. A replay puts the name in a minimega command, so it has none of
// the characters that minimega gives a meaning.
var uploadNameRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.(kb|fb)$`)

// RecordingFile is one file to upload: its base name and its content.
type RecordingFile struct {
	Name string
	Data io.Reader
}

// UploadedRecording is a file that UploadRecordings saved, relative to the experiment's files directory.
type UploadedRecording struct {
	Path string
	Size int64
}

// UploadRecordings saves each file that next gives, until next returns [io.EOF], in the recordings folder of the
// experiment, which can be stopped. A file whose name has the form of a recording name (see ParseRecordingName) gets the
// start time of that name as its modification time, if a file time can hold it. When one fails, it removes the files that it saved before, and
// returns no file. Its error wraps file.ErrExists for a file that any node has, and file.ErrTooLarge for one over the
// limit of opts. It does not check what a keyboard recording holds.
func UploadRecordings(
	expName string, opts RecordingOptions, next func() (RecordingFile, error),
) ([]UploadedRecording, error) {
	if _, err := CheckTarget(expName, "", false); err != nil {
		return nil, err
	}

	var saved []UploadedRecording

	for {
		upload, err := next()
		if err == io.EOF { //nolint:errorlint // an error that wraps io.EOF is a source that ended too early
			break
		}

		var uploaded UploadedRecording

		if err == nil {
			uploaded, err = uploadRecording(expName, opts, upload)
		}

		if err != nil {
			return nil, undoUpload(expName, saved, err)
		}

		saved = append(saved, uploaded)
	}

	if len(saved) == 0 {
		return nil, ErrNoRecordingFiles
	}

	return saved, nil
}

// uploadRecording saves upload in the recordings folder of the experiment expName. A file that it saved but whose time
// it cannot set does not stay.
func uploadRecording(expName string, opts RecordingOptions, upload RecordingFile) (UploadedRecording, error) {
	if err := validateRecordingName(upload.Name); err != nil {
		return UploadedRecording{}, err
	}

	data := upload.Data

	if path.Ext(upload.Name) == "."+mm.RecordingScreen {
		buffered := bufio.NewReader(data)

		head, err := buffered.Peek(len(gzipMagic))
		if err != nil && !errors.Is(err, io.EOF) {
			return UploadedRecording{}, err
		}

		if !bytes.Equal(head, []byte(gzipMagic)) {
			return UploadedRecording{}, fmt.Errorf("%w: %s", ErrNotScreenRecording, upload.Name)
		}

		data = buffered
	}

	saved := file.RecordingsDir + "/" + upload.Name

	size, err := experiment.CopyNewFile(expName, saved, data, opts.MaxSizeMiB*bytesPerMiB)
	if errors.Is(err, file.ErrTooLarge) {
		return UploadedRecording{}, fmt.Errorf(
			"%w: %s is larger than %d MiB (ui.recordings.max-size)", file.ErrTooLarge, saved, opts.MaxSizeMiB,
		)
	}

	if err != nil {
		return UploadedRecording{}, err
	}

	uploaded := UploadedRecording{Path: saved, Size: size}

	// the time of the upload would give the recording a wrong duration
	if _, started, _, ok := ParseRecordingName(upload.Name); ok && fileTimeHolds(started) {
		if err := experiment.SetNewFileTime(expName, saved, started); err != nil {
			return UploadedRecording{}, undoUpload(expName, []UploadedRecording{uploaded}, err)
		}
	}

	return uploaded, nil
}

// validateRecordingName returns an error wrapping ErrInvalidRecordingName unless name is a name that an uploaded
// recording can have.
func validateRecordingName(name string) error {
	if !uploadNameRegex.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrInvalidRecordingName, name)
	}

	if len(name) > maxRecordingName {
		return fmt.Errorf("%w: %q is longer than %d bytes", ErrInvalidRecordingName, name, maxRecordingName)
	}

	if mm.IsPasteFile(name) {
		return fmt.Errorf("%w: %q: the prefix %s is reserved for console pastes", ErrInvalidRecordingName, name, mm.PastePrefix)
	}

	return nil
}

// undoUpload removes the files saved of an upload that failed with err. It returns err, joined with the error of each
// file that it could not remove.
func undoUpload(expName string, saved []UploadedRecording, err error) error {
	errs := make([]error, 0, 1+len(saved))
	errs = append(errs, err)

	for _, uploaded := range saved {
		errs = append(errs, experiment.RemoveNewFile(expName, uploaded.Path))
	}

	return errors.Join(errs...)
}
