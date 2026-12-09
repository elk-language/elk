package lsp

import (
	"os"

	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) handleShutdownRequest(msg *types.ReceivedMessage) {
	l.lock()

	id := *msg.Base.ID
	method := *msg.Base.Method

	switch l.state {
	case lspStateInitialized:
	case lspStateNew:
		l.unlock()

		l.logger.Error("tried to shutdown before initialized")

		l.write(
			buildErrorResponse(
				id,
				method,
				types.ErrorCodesEnum.ServerNotInitialized,
				"tried to shutdown before the server was initialized",
			),
		)
		return
	default:
		l.unlock()

		l.logger.Error("unexpected LSP server state", "expected", "initialized", "got", l.state)

		l.write(
			buildErrorResponse(
				id,
				method,
				types.ErrorCodesEnum.InvalidRequest,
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

	l.write(
		buildShutdownResponse(id),
	)
}

func buildShutdownResponse(id string) *types.ResponseMessage {
	return &types.ResponseMessage{
		JSONRPC: "2.0",
		ID:      new(id),
	}
}

func (l *lsp) handleExitNotification() {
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
