package schema

/**
 * Describe options to be used when registering for file system change events.
 */
type DidChangeWatchedFilesRegistrationOptions struct {
	/**
	 * The watchers to register.
	 */
	Watchers []FileSystemWatcher `json:"watchers"`
}

type FileSystemWatcher struct {
	/**
	 * The glob pattern to watch. See {@link GlobPattern glob pattern}
	 * for more detail.
	 *
	 * @since 3.17.0 support for relative patterns.
	 */
	GlobPattern GlobPattern `json:"globPattern"`

	/**
	 * The kind of events of interest. If omitted, it defaults
	 * to WatchKind.Create | WatchKind.Change | WatchKind.Delete
	 * which is 7.
	 */
	Kind *WatchKind `json:"kind,omitempty"`
}

type WatchKind UInteger

var WatchKindEnum = struct {
	/**
	 * Interested in create events.
	 */
	Create WatchKind

	/**
	 * Interested in change events.
	 */
	Change WatchKind

	/**
	 * Interested in delete events.
	 */
	Delete WatchKind
}{
	Create: 1,
	Change: 2,
	Delete: 4,
}

/**
 * The file event type.
 */
type FileChangeType int

var FileChangeTypeEnum = struct {
	/**
	 * The file got created.
	 */
	Created FileChangeType

	/**
	 * The file got changed.
	 */
	Changed FileChangeType

	/**
	 * The file got deleted.
	 */
	Deleted FileChangeType
}{
	Created: 1,
	Changed: 2,
	Deleted: 3,
}

/**
 * An event describing a file change.
 */
type FileEvent struct {
	/**
	 * The file's URI.
	 */
	URI DocumentUri `json:"uri"`

	/**
	 * The change type.
	 */
	Type FileChangeType `json:"type"`
}

// The watched files notification is sent from the client to the server
// when the client detects changes to files and folders
// watched by the language client
// (note although the name suggest that only file events are sent,
// it is about file system events which include folders as well).
type DidChangeWatchedFilesNotification struct {
	NotificationMessage
	Params DidChangeWatchedFilesParams `json:"params"`
}

type DidChangeWatchedFilesParams struct {
	/**
	 * The actual file events.
	 */
	Changes []*FileEvent `json:"changes"`
}
