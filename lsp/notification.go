package lsp

import (
	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) handleNotification(msg *types.ReceivedMessage) {
	method := *msg.Base.Method
	switch method {
	case "initialized":
		l.handleInitializedNotification()
	case "exit":
		l.handleExitNotification()
	default:
		l.logger.Warn("received unknown notification", "method", method)
	}
}
