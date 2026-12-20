package schema

type Type interface {
	lspType()
}

type ReceivedMessage struct {
	Base    *AbstractMessage
	Content []byte
}

func NewReceivedMessage(base *AbstractMessage, content []byte) *ReceivedMessage {
	return &ReceivedMessage{
		Base:    base,
		Content: content,
	}
}

type AbstractMessage struct {
	JSONRPC string `json:"jsonrpc"`

	/**
	 * The request id.
	 */
	ID *ID `json:"id,omitempty"`

	/**
	 * The method to be invoked.
	 */
	Method *string `json:"method,omitempty"`

	/**
	 * The error object in case a request fails.
	 */
	Error *ResponseError `json:"error,omitempty"`
}

func (AbstractMessage) lspType() {}

type MessageKind uint8

var MessageKindEnum = struct {
	Request      MessageKind
	Response     MessageKind
	Notification MessageKind
	Invalid      MessageKind
}{
	Invalid:      0,
	Request:      1,
	Response:     2,
	Notification: 3,
}

func (k MessageKind) String() string {
	switch k {
	case MessageKindEnum.Request:
		return "request"
	case MessageKindEnum.Response:
		return "response"
	case MessageKindEnum.Notification:
		return "notification"
	case MessageKindEnum.Invalid:
		return "invalid"
	default:
		return "unknown"
	}
}

func (m *AbstractMessage) Kind() MessageKind {
	if m.Method == nil {
		if m.ID != nil {
			return MessageKindEnum.Response
		}

		return MessageKindEnum.Invalid
	}

	if m.ID == nil {
		return MessageKindEnum.Notification
	}

	return MessageKindEnum.Request
}

type Message struct {
	JSONRPC string `json:"jsonrpc"`
}

func (Message) lspType() {}

type MessageWithMethod struct {
	Message

	/**
	 * The method to be invoked.
	 */
	Method string `json:"method"`
}

type RequestMessage struct {
	MessageWithMethod

	/**
	 * The request id.
	 */
	ID ID `json:"id"`

	/**
	 * The method to be invoked.
	 */
	Method string `json:"method"`
}

var _ RequestMessageInterface = RequestMessage{}

func (r RequestMessage) GetID() ID {
	return r.ID
}

func (r RequestMessage) GetMethod() string {
	return r.Method
}

func (r RequestMessage) Request() {}

type RequestMessageInterface interface {
	GetID() ID
	GetMethod() string
	Request()
}

type ResponseMessage struct {
	Message

	/**
	 * The request id.
	 */
	ID *ID `json:"id,omitempty"`

	/**
	 * The error object in case a request fails.
	 */
	Error *ResponseError `json:"error,omitempty"`
}

var _ ResponseMessageInterface = ResponseMessage{}

func (r ResponseMessage) GetID() *ID {
	return r.ID
}

func (r ResponseMessage) GetError() *ResponseError {
	return r.Error
}

func (r ResponseMessage) Response() {}

type ResponseMessageInterface interface {
	GetID() *ID
	GetError() *ResponseError
	Response()
}

type NotificationMessage struct {
	MessageWithMethod
}

var _ NotificationMessageInterface = NotificationMessage{}

func (r NotificationMessage) GetMethod() string {
	return r.Method
}

func (r NotificationMessage) Notification() {}

type NotificationMessageInterface interface {
	GetMethod() string
	Notification()
}

type ResponseError struct {
	/**
	 * A number indicating the error type that occurred.
	 */
	Code ErrorCodes `json:"code"`

	/**
	 * A string providing a short description of the error.
	 */
	Message string `json:"message"`

	/**
	 * A primitive or structured value that contains additional
	 * information about the error. Can be omitted.
	 */
	Data LSPAny `json:"data,omitempty"`
}

type ErrorCodes Integer

var ErrorCodesEnum = struct {
	// Defined by JSON-RPC
	ParseError     ErrorCodes
	InvalidRequest ErrorCodes
	MethodNotFound ErrorCodes
	InvalidParams  ErrorCodes
	InternalError  ErrorCodes

	/**
	 * This is the start range of JSON-RPC reserved error codes.
	 * It doesn't denote a real error code. No LSP error codes should
	 * be defined between the start and end range. For backwards
	 * compatibility the `ServerNotInitialized` and the `UnknownErrorCode`
	 * are left in the range.
	 *
	 * @since 3.16.0
	 */
	JsonrpcReservedErrorRangeStart ErrorCodes

	/** @deprecated use jsonrpcReservedErrorRangeStart */
	ServerErrorStart ErrorCodes

	/**
	 * Error code indicating that a server received a notification or
	 * request before the server received the `initialize` request.
	 */
	ServerNotInitialized ErrorCodes
	UnknownErrorCode     ErrorCodes

	/**
	 * This is the end range of JSON-RPC reserved error codes.
	 * It doesn't denote a real error code.
	 *
	 * @since 3.16.0
	 */
	JsonrpcReservedErrorRangeEnd ErrorCodes

	/** @deprecated use jsonrpcReservedErrorRangeEnd */
	ServerErrorEnd ErrorCodes

	/**
	 * This is the start range of LSP reserved error codes.
	 * It doesn't denote a real error code.
	 *
	 * @since 3.16.0
	 */
	LspReservedErrorRangeStart ErrorCodes

	/**
	 * A request failed but it was syntactically correct, e.g the
	 * method name was known and the parameters were valid. The error
	 * message should contain human readable information about why
	 * the request failed.
	 *
	 * @since 3.17.0
	 */
	RequestFailed ErrorCodes

	/**
	 * The server cancelled the request. This error code should
	 * only be used for requests that explicitly support being
	 * server cancellable.
	 *
	 * @since 3.17.0
	 */
	ServerCancelled ErrorCodes

	/**
	 * The server detected that the content of a document got
	 * modified outside normal conditions. A server should
	 * NOT send this error code if it detects a content change
	 * in its unprocessed messages. The result even computed
	 * on an older state might still be useful for the client.
	 *
	 * If a client decides that a result is not of any use anymore
	 * the client should cancel the request.
	 */
	ContentModified ErrorCodes

	/**
	 * The client has canceled a request and a server has detected
	 * the cancel.
	 */
	RequestCancelled ErrorCodes

	/**
	 * This is the end range of LSP reserved error codes.
	 * It doesn't denote a real error code.
	 *
	 * @since 3.16.0
	 */
	LspReservedErrorRangeEnd ErrorCodes
}{
	ParseError:                     -32700,
	InvalidRequest:                 -32600,
	MethodNotFound:                 -32601,
	InvalidParams:                  -32602,
	InternalError:                  -32603,
	JsonrpcReservedErrorRangeStart: -32099,
	ServerErrorStart:               -32099,
	ServerNotInitialized:           -32002,
	UnknownErrorCode:               -32001,
	JsonrpcReservedErrorRangeEnd:   -32000,
	ServerErrorEnd:                 -32000,
	LspReservedErrorRangeStart:     -32899,
	RequestFailed:                  -32803,
	ServerCancelled:                -32802,
	ContentModified:                -32801,
	RequestCancelled:               -32800,
	LspReservedErrorRangeEnd:       -32800,
}

type ProgressToken string

type WorkDoneProgressParams struct {
	/**
	 * An optional token that a server can use to report work done progress.
	 */
	WorkDoneToken *ProgressToken `json:"workDoneToken,omitempty"`
}

type DocumentUri string
type URI = string

/**
 * The LSP any type.
 *
 * @since 3.17.0
 */
type LSPAny = any

/**
 * Defines an integer number in the range of -2^31 to 2^31 - 1.
 */
type Integer int

/**
 * Defines an unsigned integer number in the range of 0 to 2^31 - 1.
 */
type UInteger int

type WorkspaceFolder struct {
	/**
	 * The associated URI for this workspace folder.
	 */
	URI URI `json:"uri"`

	/**
	 * The name of the workspace folder. Used to refer to this
	 * workspace folder in the user interface.
	 */
	Name string `json:"name"`
}

/**
 * A type indicating how positions are encoded,
 * specifically what column offsets mean.
 *
 * @since 3.17.0
 */
type PositionEncodingKind string

/**
* A set of predefined position encoding kinds.
*
* @since 3.17.0
 */
var PositionEncodingKindEnum = struct {
	/**
	* Character offsets count UTF-8 code units (i.e. bytes).
	 */
	UTF8 PositionEncodingKind

	/**
	* Character offsets count UTF-16 code units.
	*
	* This is the default and must always be supported
	* by servers.
	 */
	UTF16 PositionEncodingKind

	/**
	* Character offsets count UTF-32 code units.
	*
	* Implementation note: these are the same as Unicode code points,
	* so this `PositionEncodingKind` may also be used for an
	* encoding-agnostic representation of character offsets.
	 */
	UTF32 PositionEncodingKind
}{
	UTF8:  "utf-8",
	UTF16: "utf-16",
	UTF32: "utf-32",
}

type TraceValue string

var TraceValueEnum = struct {
	Off      TraceValue
	Messages TraceValue
	Verbose  TraceValue
}{
	Off:      "off",
	Messages: "messages",
	Verbose:  "verbose",
}

/**
 * The kind of resource operations supported by the client.
 */
type ResourceOperationKind string

var ResourceOperationKindEnum = struct {
	/**
	* Supports creating new files and folders.
	 */
	Create ResourceOperationKind

	/**
	* Supports renaming existing files and folders.
	 */
	Rename ResourceOperationKind

	/**
	* Supports deleting existing files and folders.
	 */
	Delete ResourceOperationKind
}{
	Create: "create",
	Rename: "rename",
	Delete: "delete",
}

type FailureHandlingKind string

var FailureHandlingKindEnum = struct {
	/**
	* Applying the workspace change is simply aborted if one of the changes
	* provided fails. All operations executed before the failing operation
	* stay executed.
	 */
	Abort FailureHandlingKind

	/**
	* All operations are executed transactionally. That means they either all
	* succeed or no changes at all are applied to the workspace.
	 */
	Transactional FailureHandlingKind

	/**
	* If the workspace edit contains only textual file changes they are
	* executed transactionally. If resource changes (create, rename or delete
	* file) are part of the change the failure handling strategy is abort.
	 */
	TextOnlyTransactional FailureHandlingKind

	/**
	* The client tries to undo the operations already executed. But there is no
	* guarantee that this is succeeding.
	 */
	Undo FailureHandlingKind
}{
	Abort:                 "abort",
	Transactional:         "transactional",
	TextOnlyTransactional: "textOnlyTransactional",
	Undo:                  "undo",
}

/**
 * A symbol kind.
 */
type SymbolKind int

var SymbolKindEnum = struct {
	File          SymbolKind
	Module        SymbolKind
	Namespace     SymbolKind
	Package       SymbolKind
	Class         SymbolKind
	Method        SymbolKind
	Property      SymbolKind
	Field         SymbolKind
	Constructor   SymbolKind
	Enum          SymbolKind
	Interface     SymbolKind
	Function      SymbolKind
	Variable      SymbolKind
	Constant      SymbolKind
	String        SymbolKind
	Number        SymbolKind
	Boolean       SymbolKind
	Array         SymbolKind
	Object        SymbolKind
	Key           SymbolKind
	Null          SymbolKind
	EnumMember    SymbolKind
	Struct        SymbolKind
	Event         SymbolKind
	Operator      SymbolKind
	TypeParameter SymbolKind
}{
	File:          1,
	Module:        2,
	Namespace:     3,
	Package:       4,
	Class:         5,
	Method:        6,
	Property:      7,
	Field:         8,
	Constructor:   9,
	Enum:          10,
	Interface:     11,
	Function:      12,
	Variable:      13,
	Constant:      14,
	String:        15,
	Number:        16,
	Boolean:       17,
	Array:         18,
	Object:        19,
	Key:           20,
	Null:          21,
	EnumMember:    22,
	Struct:        23,
	Event:         24,
	Operator:      25,
	TypeParameter: 26,
}

/**
 * Symbol tags are extra annotations that tweak the rendering of a symbol.
 *
 * @since 3.16
 */
type SymbolTag int

var SymbolTagEnum = struct {
	/**
	* Render a symbol as obsolete, usually using a strike-out.
	 */
	Deprecated SymbolTag
}{
	Deprecated: 1,
}

/**
 * How whitespace and indentation is handled during completion
 * item insertion.
 *
 * @since 3.16.0
 */
type InsertTextMode int

var InsertTextModeEnum = struct {
	/**
	* The insertion or replace strings are taken as-is. If the
	* value is multiline, the lines below the cursor will be
	* inserted using the indentation defined in the string value.
	* The client will not apply any kind of adjustments to the
	* string.
	 */
	AsIs InsertTextMode

	/**
	* The editor adjusts leading whitespace of new lines so that
	* they match the indentation up to the cursor of the line for
	* which the item is accepted.
	*
	* Consider a line like this: <2tabs><cursor><3tabs>foo. Accepting a
	* multi line completion item is indented using 2 tabs and all
	* following lines inserted will be indented using 2 tabs as well.
	 */
	AdjustIndentation InsertTextMode
}{
	AsIs:              1,
	AdjustIndentation: 2,
}

/**
 * Describes the content type that a client supports in various
 * result literals like `Hover`, `ParameterInfo` or `CompletionItem`.
 *
 * Please note that `MarkupKinds` must not start with a `$`. These kinds
 * are reserved for internal usage.
 */
type MarkupKind string

var MarkupKindEnum = struct {
	/**
	* Plain text is supported as a content format.
	 */
	PlainText MarkupKind

	/**
	* Markdown is supported as a content format.
	 */
	Markdown MarkupKind
}{
	PlainText: "plaintext",
	Markdown:  "markdown",
}

/**
* Completion item tags are extra annotations that tweak the rendering of a
* completion item.
*
* @since 3.15.0
 */
type CompletionItemTag int

var CompletionItemTagEnum = struct {
	/**
	* Render a completion as obsolete, usually using a strike-out.
	 */
	Deprecated CompletionItemTag
}{
	Deprecated: 1,
}

/**
 * The kind of a completion entry.
 */
type CompletionItemKind int

var CompletionItemKindEnum = struct {
	Text          CompletionItemKind
	Method        CompletionItemKind
	Function      CompletionItemKind
	Constructor   CompletionItemKind
	Field         CompletionItemKind
	Variable      CompletionItemKind
	Class         CompletionItemKind
	Interface     CompletionItemKind
	Module        CompletionItemKind
	Property      CompletionItemKind
	Unit          CompletionItemKind
	Value         CompletionItemKind
	Enum          CompletionItemKind
	Keyword       CompletionItemKind
	Snippet       CompletionItemKind
	Color         CompletionItemKind
	File          CompletionItemKind
	Reference     CompletionItemKind
	Folder        CompletionItemKind
	EnumMember    CompletionItemKind
	Constant      CompletionItemKind
	Struct        CompletionItemKind
	Event         CompletionItemKind
	Operator      CompletionItemKind
	TypeParameter CompletionItemKind
}{
	Text:          1,
	Method:        2,
	Function:      3,
	Constructor:   4,
	Field:         5,
	Variable:      6,
	Class:         7,
	Interface:     8,
	Module:        9,
	Property:      10,
	Unit:          11,
	Value:         12,
	Enum:          13,
	Keyword:       14,
	Snippet:       15,
	Color:         16,
	File:          17,
	Reference:     18,
	Folder:        19,
	EnumMember:    20,
	Constant:      21,
	Struct:        22,
	Event:         23,
	Operator:      24,
	TypeParameter: 25,
}

/**
 * The kind of a code action.
 *
 * Kinds are a hierarchical list of identifiers separated by `.`,
 * e.g. `"refactor.extract.function"`.
 *
 * The set of kinds is open and the client needs to announce
 * the kinds it supports to the server during initialization.
 */
type CodeActionKind string

/**
* A set of predefined code action kinds.
 */
var CodeActionKindEnum = struct {
	/**
	* Empty kind.
	 */
	Empty CodeActionKind

	/**
	* Base kind for quickfix actions: 'quickfix'.
	 */
	QuickFix CodeActionKind

	/**
	* Base kind for refactoring actions: 'refactor'.
	 */
	Refactor CodeActionKind

	/**
	* Base kind for refactoring extraction actions: 'refactor.extract'.
	*
	* Example extract actions:
	*
	* - Extract method
	* - Extract function
	* - Extract variable
	* - Extract interface from class
	* - ...
	 */
	RefactorExtract CodeActionKind

	/**
	* Base kind for refactoring inline actions: 'refactor.inline'.
	*
	* Example inline actions:
	*
	* - Inline function
	* - Inline variable
	* - Inline constant
	* - ...
	 */
	RefactorInline CodeActionKind

	/**
	* Base kind for refactoring move actions: 'refactor.move'
	*
	* Example move actions:
	*
	* - Move a function to a new file
	* - Move a property between classes
	* - Move method to base class
	* - ...
	*
	* @since 3.18.0
	 */
	RefactorMove CodeActionKind

	/**
	* Base kind for refactoring rewrite actions: 'refactor.rewrite'.
	*
	* Example rewrite actions:
	*
	* - Convert JavaScript function to class
	* - Add or remove parameter
	* - Encapsulate field
	* - Make method static
	* - ...
	 */
	RefactorRewrite CodeActionKind

	/**
	* Base kind for source actions: `source`.
	*
	* Source code actions apply to the entire file.
	 */
	Source CodeActionKind

	/**
	* Base kind for an organize imports source action:
	* `source.organizeImports`.
	 */
	SourceOrganizeImports CodeActionKind

	/**
	* Base kind for a 'fix all' source action: `source.fixAll`.
	*
	* 'Fix all' actions automatically fix errors that have a clear fix that
	* do not require user input. They should not suppress errors or perform
	* unsafe fixes such as generating new types or classes.
	*
	* @since 3.17.0
	 */
	SourceFixAll CodeActionKind

	/**
	* Base kind for all code actions applying to the entire notebook's scope. CodeActionKinds using
	* this should always begin with `notebook.`
	*
	* @since 3.18.0
	 */
	Notebook CodeActionKind
}{
	Empty:                 "",
	QuickFix:              "quickfix",
	Refactor:              "refactor",
	RefactorExtract:       "refactor.extract",
	RefactorInline:        "refactor.inline",
	RefactorMove:          "refactor.move",
	RefactorRewrite:       "refactor.rewrite",
	Source:                "source",
	SourceOrganizeImports: "source.organizeImports",
	SourceFixAll:          "source.fixAll",
	Notebook:              "notebook",
}

/**
 * Code action tags are extra annotations that tweak the behavior of a code action.
 *
 * @since 3.18.0
 */
type CodeActionTag int

var CodeActionTagEnum = struct {
	/**
	* Marks the code action as LLM-generated.
	 */
	LLMGenerated CodeActionTag
}{
	LLMGenerated: 1,
}

type PrepareSupportDefaultBehavior int

var PrepareSupportDefaultBehaviorEnum = struct {
	/**
	 * The client's default behavior is to select the identifier
	 * according to the language's syntax rule.
	 */
	Identifier PrepareSupportDefaultBehavior
}{
	Identifier: 1,
}

/**
 * The diagnostic tags.
 *
 * @since 3.15.0
 */
type DiagnosticTag int

var DiagnosticTagEnum = struct {
	/**
	* Unused or unnecessary code.
	*
	* Clients are allowed to render diagnostics with this tag faded out
	* instead of having an error squiggle.
	 */
	Unnecessary DiagnosticTag

	/**
	* Deprecated or obsolete code.
	*
	* Clients are allowed to render diagnostics with this tag strike through.
	 */
	Deprecated DiagnosticTag
}{
	Unnecessary: 1,
	Deprecated:  2,
}

/**
 * A set of predefined range kinds.
 *
 * The type is a string since the value set is extensible
 */
type FoldingRangeKind string

var FoldingRangeKindEnum = struct {
	/**
	* Folding range for a comment
	 */
	Comment FoldingRangeKind

	/**
	* Folding range for imports or includes
	 */
	Imports FoldingRangeKind

	/**
	* Folding range for a region (e.g. `#region`)
	 */
	Region FoldingRangeKind
}{
	Comment: "comment",
	Imports: "imports",
	Region:  "region",
}

type TokenFormat string

var TokenFormatEnum = struct {
	Relative TokenFormat
}{
	Relative: "relative",
}

/**
 * Regular Expression Engines
 *
 * @since 3.18.0
 */
type RegularExpressionEngineKind string

var RegularExpressionEngineKindEnum = struct {
	ES2020 RegularExpressionEngineKind
}{
	ES2020: "ES2020",
}

type Position struct {
	/**
	 * Line position in a document (zero-based).
	 */
	Line UInteger `json:"line"`

	/**
	 * Character offset on a line in a document (zero-based). The meaning of this
	 * offset is determined by the negotiated `PositionEncodingKind`.
	 *
	 * If the character value is greater than the line length it defaults back
	 * to the line length.
	 */
	Character UInteger `json:"character"`
}

type Range struct {
	/**
	 * The range's start position.
	 */
	Start *Position `json:"start"`

	/**
	 * The range's end position.
	 */
	End *Position `json:"end"`
}

type Location struct {
	URI   DocumentUri `json:"uri"`
	Range *Range      `json:"range"`
}

/**
 * Structure to capture a description for an error code.
 *
 * @since 3.16.0
 */
type CodeDescription struct {
	/**
	 * A URI to open with more information about the diagnostic error.
	 */
	Href URI `json:"href"`
}

/**
 * A `MarkupContent` literal represents a string value whose content is
 * interpreted based on its kind flag. Currently, the protocol supports
 * `plaintext` and `markdown` as markup kinds.
 *
 * If the kind is `markdown` then the value can contain fenced code blocks like
 * in GitHub issues.
 *
 * Here is an example how such a string can be constructed using
 * JavaScript / TypeScript:
 * ```typescript
 * let markdown: MarkupContent = {
 * 	kind: MarkupKind.Markdown,
 * 	value: [
 * 		'# Header',
 * 		'Some text',
 * 		'```typescript',
 * 		'someCode();',
 * 		'```'
 * 	].join('\n')
 * };
 * ```
 *
 * *Please Note* that clients might sanitize the returned markdown. A client
 * could decide to remove HTML from the markdown to avoid script execution.
 */
type MarkupContent struct {
	/**
	 * The type of the Markup.
	 */
	Kind MarkupKind `json:"kind"`

	/**
	 * The content itself.
	 */
	Value string `json:"value"`
}
