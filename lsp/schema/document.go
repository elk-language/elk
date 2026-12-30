package schema

// Notification sent from the client to the server
// when a file has been opened by the client.
type DidOpenTextDocumentNotification struct {
	NotificationMessage
	Params DidOpenTextDocumentParams `json:"params"`
}

// Notification sent from the client to the server
// when a file has been changed by the client.
type DidChangeTextDocumentNotification struct {
	NotificationMessage
	Params DidChangeTextDocumentParams `json:"params"`
}

// Notification sent from the client to the server
// when a file has been closed by the client.
type DidCloseTextDocumentNotification struct {
	NotificationMessage
	Params DidCloseTextDocumentParams `json:"params"`
}

// The hover request is sent from the client to the server to request hover information at a given text document position.
type TextDocumentHoverRequest struct {
	RequestMessage
	Params HoverParams `json:"params"`
}

type TextDocumentHoverResponse struct {
	ResponseMessage
	Result *Hover `json:"result"`
}

type DidOpenTextDocumentParams struct {
	/**
	 * The document that was opened.
	 */
	TextDocument TextDocumentItem `json:"textDocument"`
}

type TextDocumentItem struct {
	/**
	 * The text document's URI.
	 */
	URI DocumentUri `json:"uri"`

	/**
	 * The text document's language identifier.
	 */
	LanguageID string `json:"languageId"`

	/**
	 * The version number of this document (it will increase after each
	 * change, including undo/redo).
	 */
	Version Integer `json:"version"`

	/**
	 * The content of the opened text document.
	 */
	Text string `json:"text"`
}

type DidChangeTextDocumentParams struct {
	/**
	 * The document that did change. The version number points
	 * to the version after all provided content changes have
	 * been applied.
	 */
	TextDocument VersionedTextDocumentIdentifier `json:"textDocument"`

	/**
	 * The actual content changes. The content changes describe single state
	 * changes to the document. So if there are two content changes c1 (at
	 * array index 0) and c2 (at array index 1) for a document in state S then
	 * c1 moves the document from S to S' and c2 from S' to S''. So c1 is
	 * computed on the state S and c2 is computed on the state S'.
	 *
	 * To mirror the content of a document using change events use the following
	 * approach:
	 * - start with the same initial content
	 * - apply the 'textDocument/didChange' notifications in the order you
	 *   receive them.
	 * - apply the `TextDocumentContentChangeEvent`s in a single notification
	 *   in the order you receive them.
	 */
	ContentChanges []*TextDocumentContentChangeEvent `json:"contentChanges"`
}

type VersionedTextDocumentIdentifier struct {
	TextDocumentIdentifier

	/**
	 * The version number of this document.
	 *
	 * The version number of a document will increase after each change,
	 * including undo/redo. The number doesn't need to be consecutive.
	 */
	Version Integer `json:"version"`
}

type TextDocumentIdentifier struct {
	/**
	 * The text document's URI.
	 */
	URI DocumentUri `json:"uri"`
}

/**
 * An event describing a change to a text document. If only a text is provided
 * it is considered to be the full content of the document.
 *
 * Union: `TextDocumentContentChangePartial | TextDocumentContentChangeWholeDocument`
 */
type TextDocumentContentChangeEvent struct {
	/**
	 * The range of the document that changed.
	 */
	Range *Range `json:"range,omitempty"`

	/**
	* The optional length of the range that got replaced.
	*
	* @deprecated use range instead.
	 */
	RangeLength *UInteger `json:"rangeLength,omitempty"`

	/**
	* The new text for the provided range.
	 */
	Text string `json:"text"`
}

type DidCloseTextDocumentParams struct {
	/**
	 * The document that was closed.
	 */
	TextDocument TextDocumentIdentifier `json:"textDocument"`
}

type HoverParams struct {
	TextDocumentPositionParams
	WorkDoneProgressParams
}

type TextDocumentPositionParams struct {
	/**
	 * The text document.
	 */
	TextDocument TextDocumentIdentifier `json:"textDocument"`

	/**
	 * The position inside the text document.
	 */
	Position *Position `json:"position"`
}

/**
 * The result of a hover request.
 */
type Hover struct {
	/**
	 * The hover's content.
	 */
	Contents MarkupContent `json:"contents"`

	/**
	 * An optional range is a range inside a text document
	 * that is used to visualize a hover, e.g. by changing the background color.
	 */
	Range *Range `json:"range,omitempty"`
}
