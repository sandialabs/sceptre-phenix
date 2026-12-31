package notes

import (
	"context"
	"sync"

	"github.com/gofrs/uuid/v5"

	"phenix/util/plog"
)

type (
	noteUUID   struct{}
	noteFlush  struct{}
	noteFields struct{}
)

type warn struct {
	note error
	seen bool
}

type info struct {
	note string
	seen bool
}

var (
	errs     = make(map[string][]warn) //nolint:gochecknoglobals // package level notes storage
	warnings = make(map[string][]warn) //nolint:gochecknoglobals // package level notes storage
	infos    = make(map[string][]info) //nolint:gochecknoglobals // package level notes storage

	errsMutex     sync.RWMutex //nolint:gochecknoglobals // package level notes storage
	warningsMutex sync.RWMutex //nolint:gochecknoglobals // package level notes storage
	infosMutex    sync.RWMutex //nolint:gochecknoglobals // package level notes storage
)

func Context(ctx context.Context, flush bool) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}

	uuid := uuid.Must(uuid.NewV4()).String()
	ctx = context.WithValue(ctx, noteUUID{}, uuid)

	return context.WithValue(ctx, noteFlush{}, flush)
}

// WithFields returns a copy of ctx whose notes are logged with fields, which are log keys and values such as "exp"
// and the name of an experiment. The fields tell the notes of several contexts apart in the log.
func WithFields(ctx context.Context, fields ...any) context.Context {
	return context.WithValue(ctx, noteFields{}, fields)
}

// fields are the log fields that WithFields gave ctx, or none.
func fields(ctx context.Context) []any {
	f, _ := ctx.Value(noteFields{}).([]any)

	return f
}

// Release forgets the errors, warnings and info notes of ctx. Call it when
// the notes of a context made with [Context] are no longer needed, so that
// they do not stay in memory for the life of the process.
func Release(ctx context.Context) {
	uuid, ok := ctx.Value(noteUUID{}).(string)
	if !ok {
		return
	}

	errsMutex.Lock()
	delete(errs, uuid)
	errsMutex.Unlock()

	warningsMutex.Lock()
	delete(warnings, uuid)
	warningsMutex.Unlock()

	infosMutex.Lock()
	delete(infos, uuid)
	infosMutex.Unlock()
}

// Flushes reports whether ctx logs a note added with flush set at once, as the CLI's context does; the web's keeps
// its notes for the caller to read.
func Flushes(ctx context.Context) bool {
	flushable, _ := ctx.Value(noteFlush{}).(bool)

	return flushable
}

func AddErrors(ctx context.Context, flush bool, e ...error) {
	uuid, ok := ctx.Value(noteUUID{}).(string)

	if !ok {
		return
	}

	flushable, _ := ctx.Value(noteFlush{}).(bool)

	errsMutex.Lock()
	defer errsMutex.Unlock()

	for _, n := range e {
		note := warn{note: n} //nolint:exhaustruct // partial initialization

		if flushable && flush {
			plog.Error(plog.TypeSystem, n.Error(), fields(ctx)...)
			note.seen = true
		} else {
			note.seen = false
		}

		errs[uuid] = append(errs[uuid], note)
	}
}

func AddWarnings(ctx context.Context, flush bool, w ...error) {
	uuid, ok := ctx.Value(noteUUID{}).(string)

	if !ok {
		return
	}

	flushable, _ := ctx.Value(noteFlush{}).(bool)

	warningsMutex.Lock()
	defer warningsMutex.Unlock()

	for _, n := range w {
		note := warn{note: n} //nolint:exhaustruct // partial initialization

		if flushable && flush {
			plog.Warn(plog.TypeSystem, n.Error(), fields(ctx)...)
			note.seen = true
		} else {
			note.seen = false
		}

		warnings[uuid] = append(warnings[uuid], note)
	}
}

func AddInfo(ctx context.Context, flush bool, i ...string) {
	uuid, ok := ctx.Value(noteUUID{}).(string)

	if !ok {
		return
	}

	flushable, _ := ctx.Value(noteFlush{}).(bool)

	infosMutex.Lock()
	defer infosMutex.Unlock()

	for _, n := range i {
		note := info{note: n} //nolint:exhaustruct // partial initialization

		if flushable && flush {
			plog.Info(plog.TypeSystem, n, fields(ctx)...)
			note.seen = true
		} else {
			note.seen = false
		}

		infos[uuid] = append(infos[uuid], note)
	}
}

// Warnings gives the warnings of ctx that are not yet logged or read, or all of them when all is set, and marks
// them as read. It changes the notes, so it holds the write lock.
func Warnings(ctx context.Context, all bool) []error {
	uuid, ok := ctx.Value(noteUUID{}).(string)

	if !ok {
		return nil
	}

	warningsMutex.Lock()
	defer warningsMutex.Unlock()

	if all {
		w := make([]error, len(warnings[uuid]))

		for idx, err := range warnings[uuid] {
			w[idx] = err.note

			err.seen = true
			warnings[uuid][idx] = err
		}

		return w
	}

	var w []error

	for idx, err := range warnings[uuid] {
		if err.seen {
			continue
		}

		w = append(w, err.note)

		err.seen = true
		warnings[uuid][idx] = err
	}

	return w
}

// Info gives the info notes of ctx that are not yet logged or read, or all of them when all is set, and marks them
// as read. It changes the notes, so it holds the write lock.
func Info(ctx context.Context, all bool) []string {
	uuid, ok := ctx.Value(noteUUID{}).(string)

	if !ok {
		return nil
	}

	infosMutex.Lock()
	defer infosMutex.Unlock()

	if all {
		i := make([]string, len(infos[uuid]))

		for idx, info := range infos[uuid] {
			i[idx] = info.note

			info.seen = true
			infos[uuid][idx] = info
		}

		return i
	}

	var i []string

	for idx, info := range infos[uuid] {
		if info.seen {
			continue
		}

		i = append(i, info.note)

		info.seen = true
		infos[uuid][idx] = info
	}

	return i
}

func PrettyPrint(ctx context.Context, all bool) {
	uuid, ok := ctx.Value(noteUUID{}).(string)

	if !ok {
		return
	}

	errsMutex.RLock()
	defer errsMutex.RUnlock()

	for _, e := range errs[uuid] {
		if all || !e.seen {
			plog.Error(plog.TypeSystem, e.note.Error(), fields(ctx)...)
		}
	}

	warningsMutex.RLock()
	defer warningsMutex.RUnlock()

	for _, w := range warnings[uuid] {
		if all || !w.seen {
			plog.Warn(plog.TypeSystem, w.note.Error(), fields(ctx)...)
		}
	}

	infosMutex.RLock()
	defer infosMutex.RUnlock()

	for _, i := range infos[uuid] {
		if all || !i.seen {
			plog.Info(plog.TypeSystem, i.note, fields(ctx)...)
		}
	}
}
