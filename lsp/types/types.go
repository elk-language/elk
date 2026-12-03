package types

type Type interface {
	lspType()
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
	ID string `json:"id"`

	/**
	 * The method to be invoked.
	 */
	Method string `json:"method"`
}

type ResponseMessage struct {
	Message

	/**
	 * The request id.
	 */
	ID *string `json:"id,omitempty"`

	/**
	 * The error object in case a request fails.
	 */
	Error *ResponseError `json:"error,omitempty"`
}

type ResponseError struct {
	/**
	 * A number indicating the error type that occurred.
	 */
	Code Integer `json:"code"`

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

type NotificationMessage struct {
	MessageWithMethod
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
