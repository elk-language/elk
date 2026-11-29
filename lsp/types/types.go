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
type TraceValue string
type LSPAny = any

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
