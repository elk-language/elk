package lsp

import (
	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleMessage(msg *schema.ReceivedMessage) {
	kind := msg.Base.Kind()
	switch kind {
	case schema.MessageKindEnum.Notification:
		l.handleNotification(msg)
	case schema.MessageKindEnum.Request:
		l.handleRequest(msg)
	case schema.MessageKindEnum.Response:
		l.handleResponse(msg)
	default:
		l.logger.Warn("received invalid message kind")
		return
	}
}
