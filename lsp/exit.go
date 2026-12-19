package lsp

import (
	"os"

	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleShutdownRequest(msg *schema.ReceivedMessage) {
	l.logger.Info("handling shutdown request")

	l.lock()

	id := *msg.Base.ID

	switch l.state {
	case lspStateInitialized:
	case lspStateNew:
		l.unlock()

		l.logger.Error("tried to shutdown before initialized")

		l.addWriteMessageTask(
			buildErrorResponse(
				id,
				schema.ErrorCodesEnum.ServerNotInitialized,
				"tried to shutdown before the server was initialized",
			),
		)
		return
	default:
		l.unlock()

		l.logger.Error("unexpected LSP server state", "expected", "initialized", "got", l.state)

		l.addWriteMessageTask(
			buildErrorResponse(
				id,
				schema.ErrorCodesEnum.InvalidRequest,
				"invalid server state for shutdown",
			),
		)
		return
	}

	l.state = lspStateShutdown

	l.cancel()
	os.Stdin.Close()

	l.wg.Wait()
	l.unlock()

	l.addWriteMessageTask(
		buildShutdownResponse(id),
	)
}

func buildShutdownResponse(id schema.ID) *schema.ResponseMessage {
	return &schema.ResponseMessage{
		JSONRPC: "2.0",
		ID:      new(id),
	}
}

func (l *lsp) handleExitNotification() {
	l.logger.Info("handling exit notification")

	l.lock()
	if l.state != lspStateShutdown {
		l.unlock()
		l.logger.Error("unexpected LSP server state", "expected", "shutdown", "got", l.state)
		os.Exit(1)
	}

	l.unlock()
	l.logger.Info("exiting after exit notification")
	os.Exit(0)
}
