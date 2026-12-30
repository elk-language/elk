package schema

// Notification sent from the server to the client to publish diagnostics
type PublishDiagnosticsNotification struct {
	NotificationMessage
	Params PublishDiagnosticsParams `json:"params"`
}

type PublishDiagnosticsParams struct {
	/**
	 * The URI for which diagnostic information is reported.
	 */
	URI DocumentUri `json:"uri"`

	/**
	 * Optionally, the version number of the document the diagnostics are
	 * published for.
	 *
	 * @since 3.15.0
	 */
	Version *Integer `json:"version,omitempty"`

	/**
	 * An array of diagnostic information items.
	 */
	Diagnostics []*Diagnostic `json:"diagnostics"`
}

type Diagnostic struct {
	/**
	 * The range at which the message applies.
	 */
	Range *Range `json:"range"`

	/**
	 * The diagnostic's severity. To avoid interpretation mismatches when a
	 * server is used with different clients it is highly recommended that
	 * servers always provide a severity value. If omitted, it’s recommended
	 * for the client to interpret it as an Error severity.
	 */
	Severity *DiagnosticSeverity `json:"severity,omitempty"`

	/**
	 * The diagnostic's code, which might appear in the user interface.
	 *
	 * Union: `integer | string`
	 */
	Code LSPAny `json:"code,omitempty"`

	/**
	 * An optional property to describe the error code.
	 *
	 * @since 3.16.0
	 */
	CodeDescription *CodeDescription `json:"codeDescription,omitempty"`

	/**
	 * A human-readable string describing the source of this
	 * diagnostic, e.g. 'typescript' or 'super lint'.
	 */
	Source *string `json:"source,omitempty"`

	/**
	 * The diagnostic's message.
	 *
	 * @since 3.18.0 - support for MarkupContent. This is guarded by the client
	 * capability `textDocument.diagnostic.markupMessageSupport`.
	 *
	 * Union: `string | MarkupContent`
	 */
	Message LSPAny `json:"message"`

	/**
	 * Additional metadata about the diagnostic.
	 *
	 * @since 3.15.0
	 */
	Tags []DiagnosticTag `json:"tags,omitempty"`

	/**
	 * An array of related diagnostic information, e.g. when symbol-names within
	 * a scope collide all definitions can be marked via this property.
	 */
	RelatedInformation []*DiagnosticRelatedInformation `json:"relatedInformation,omitempty"`

	/**
	 * A data entry field that is preserved between a
	 * `textDocument/publishDiagnostics` notification and
	 * `textDocument/codeAction` request.
	 *
	 * @since 3.16.0
	 */
	Data LSPAny `json:"data,omitempty"`
}

type DiagnosticSeverity int

var DiagnosticSeverityEnum = struct {
	/**
	 * Reports an error.
	 */
	Error DiagnosticSeverity

	/**
	 * Reports a warning.
	 */
	Warning DiagnosticSeverity

	/**
	 * Reports information.
	 */
	Information DiagnosticSeverity

	/**
	 * Reports a hint.
	 */
	Hint DiagnosticSeverity
}{
	Error:       1,
	Warning:     2,
	Information: 3,
	Hint:        4,
}

/**
 * Represents a related message and source code location for a diagnostic.
 * This should be used to point to code locations that cause or are related to
 * a diagnostic, e.g. when duplicating a symbol in a scope.
 */
type DiagnosticRelatedInformation struct {
	/**
	 * The location of this related diagnostic information.
	 */
	Location *Location `json:"location"`

	/**
	 * The message of this related diagnostic information.
	 */
	Message string `json:"message"`
}
