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
