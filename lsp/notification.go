package lsp

import (
	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleNotification(msg *schema.ReceivedMessage) {
	method := *msg.Base.Method
	switch method {
	case "initialized":
		l.handleInitializedNotification()
	case "exit":
		l.handleExitNotification()
	case "textDocument/didOpen":
		l.handleDocumentDidOpenNotification(msg)
	case "textDocument/didChange":
		l.handleDocumentDidChangeNotification(msg)
	case "textDocument/didClose":
		l.handleDocumentDidCloseNotification(msg)
	case "workspace/didChangeWatchedFiles":
		l.handleWorkspaceDidChangeWatchedFiles(msg)
	default:
		l.logger.Warn("received unknown notification", "method", method)
	}
}
