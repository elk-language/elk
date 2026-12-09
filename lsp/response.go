package lsp

import (
	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) handleResponse(msg *types.ReceivedMessage) {
	id := *msg.Base.ID
	l.logger.Warn("received unexpected response", "id", id)
}
