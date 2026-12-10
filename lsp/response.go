package lsp

import (
	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleResponse(msg *schema.ReceivedMessage) {
	id := *msg.Base.ID
	l.logger.Warn("received unexpected response", "id", id)
}
