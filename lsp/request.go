package lsp

import (
	"fmt"

	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) handleRequest(msg *types.ReceivedMessage) {
	switch *msg.Base.Method {
	case "initialize":
		l.handleInitializeRequest(msg)
	case "shutdown":
		l.handleShutdownRequest(msg)
	default:
		l.handleUnknownRequest(msg)
	}
}

func (l *lsp) handleUnknownRequest(msg *types.ReceivedMessage) {
	id := *msg.Base.ID
	method := *msg.Base.Method

	l.logger.Warn("received unknown request", "method", method)

	l.write(
		buildErrorResponse(
			id,
			method,
			types.ErrorCodesEnum.MethodNotFound,
			fmt.Sprintf("method `%s` cannot be handled by this server", method),
		),
	)
}
