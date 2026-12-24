package lsp

import (
	"fmt"

	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleRequest(msg *schema.ReceivedMessage) {
	switch *msg.Base.Method {
	case "initialize":
		l.handleInitializeRequest(msg)
	case "shutdown":
		l.handleShutdownRequest(msg)
	case "textDocument/hover":
		l.handleTextDocumentHoverRequest(msg)
	default:
		l.handleUnknownRequest(msg)
	}
}

func (l *lsp) handleUnknownRequest(msg *schema.ReceivedMessage) {
	id := *msg.Base.ID
	method := *msg.Base.Method

	l.logger.Warn("received unknown request", "method", method)

	l.addWriteMessageTask(
		buildErrorResponse(
			id,
			schema.ErrorCodesEnum.MethodNotFound,
			fmt.Sprintf("method `%s` cannot be handled by this server", method),
		),
	)
}
