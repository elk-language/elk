package lsp

import (
	"bufio"
	"os"
)

func (l *lsp) handleShutdownRequest(out *bufio.Writer) {
	switch l.state {
	case lspStateInitialized:
	default:
		l.logger.Error("unexpected LSP server state", "expected", "initialized", "got", l.state)
		// respond with an error
		return
	}

	// signal a shutdown and respond after all goroutines have halted
}

func (l *lsp) handleExitNotification() {
	if l.state != lspStateShutdown {
		l.logger.Error("unexpected LSP server state", "expected", "shutdown", "got", l.state)
		os.Exit(1)
	}

	l.logger.Info("exiting after exit notification")
	os.Exit(0)
}
