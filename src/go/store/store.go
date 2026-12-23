package store

import "errors"

var (
	ErrExist    = errors.New("config already exists")
	ErrNotExist = errors.New("config does not exist")
	// ErrConflict is returned by Update and Delete when Config.IfRevision is
	// set and the stored config is at another revision.
	ErrConflict = errors.New("config changed after the caller read it")
)

type (
	Component string
)

const (
	ComponentConfigs Component = "configs"
)

// RecordTx reads and writes records in one transaction of a [RecordStore]
// (see [RecordStore.RecordTxn]). Each method works as the method of the same
// name of RecordStore does, and sees the writes made before it in the same
// transaction. Other readers see none of them until the transaction commits.
type RecordTx interface {
	GetRecord(namespace, key string) (Record, error)
	CreateRecord(namespace, key string, value []byte) (Record, error)
	UpdateRecord(namespace, key string, value []byte, expectedRevision int64) (Record, error)
	DeleteRecord(namespace, key string, expectedRevision int64) error
	DeleteRecordPrefix(namespace, prefix string) (int, error)
}

// RecordStore is the interface for persisting generic, non-config records (for
// example builder draft metadata and document content). Records are
// opaque byte values organized by namespace and key. Each record has a
// store-assigned, monotonically increasing revision for optimistic concurrency
// control.
type RecordStore interface {
	// ListRecords returns every record in the given namespace whose key starts
	// with the given prefix, ordered by key. An empty prefix matches every record
	// in the namespace. Listing an unknown namespace returns no records and no
	// error.
	ListRecords(namespace, prefix string) (Records, error)

	// ListRecordKeys returns only the ordered keys matching namespace and prefix.
	// Implementations must not load record values.
	ListRecordKeys(namespace, prefix string) ([]string, error)

	// GetRecord returns the record stored at the given namespace and key. It
	// returns a *RecordNotExistError if the record does not exist.
	GetRecord(namespace, key string) (Record, error)

	// CreateRecord persists the given value at the given namespace and key if
	// no record already exists there, and returns the created record. It
	// returns a *RecordExistError if a record already exists.
	CreateRecord(namespace, key string, value []byte) (Record, error)

	// UpdateRecord replaces the value stored at the given namespace and key
	// only if the stored revision matches the expected revision, and returns
	// the updated record. Passing AnyRevision skips the revision check. It
	// returns a *RecordNotExistError if the record does not exist, and a
	// *RecordConflictError if the revision does not match.
	UpdateRecord(namespace, key string, value []byte, expectedRevision int64) (Record, error)

	// DeleteRecord removes the record stored at the given namespace and key
	// only if the stored revision matches the expected revision. Passing
	// AnyRevision skips the revision check. It returns a *RecordNotExistError
	// if the record does not exist, and a *RecordConflictError if the revision
	// does not match.
	DeleteRecord(namespace, key string, expectedRevision int64) error

	// DeleteRecordPrefix removes every record in the given namespace whose key
	// starts with the given prefix, and returns the number of records deleted.
	// The prefix must not be empty, so an entire namespace cannot be deleted
	// by accident.
	DeleteRecordPrefix(namespace, prefix string) (int, error)

	// RecordTxn runs fn in one transaction and commits all its writes when fn
	// returns nil, else none. It returns the error of fn as it is, or the commit
	// failure. fn must use only the [RecordTx] it gets and must not call the
	// store, which may hold a lock that the call needs.
	RecordTxn(fn func(RecordTx) error) error
}

// Store is the interface that identifies all the required functionality for a
// config store.
type Store interface {
	RecordStore

	// Init is used to initialize a config store with options generic to all store
	// implementations. Once for a store, it gives the stored configs that have no
	// revision one, when it can write them.
	Init(...Option) error

	// List returns a list of configs of the given kind(s) from the store.
	List(...string) (Configs, error)

	// Get initializes the given config with data from the store.
	Get(*Config) error

	// Create persists the given config to the store if it doesn't already
	// exist, and sets its Metadata.Revision. It ignores Config.IfRevision.
	Create(*Config) error

	// Update persists the given config to the store if it already exists, and
	// sets its Metadata.Revision to the new revision. When Config.IfRevision is
	// not zero, it returns ErrConflict unless the stored config is at that
	// revision.
	Update(*Config) error

	// Delete removes the given config from the config store. When
	// Config.IfRevision is not zero, it returns ErrConflict unless the stored
	// config is at that revision.
	Delete(*Config) error

	// IsInitialized checks if the given phenix component has been initialized.
	// This is used to avoid re-initializing the default configs.
	IsInitialized(Component) bool

	// InitializeComponent marks the given phenix component as initialized in
	// the store.
	InitializeComponent(Component) error
}
