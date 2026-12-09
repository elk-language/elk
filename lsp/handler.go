package lsp

import (
	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) handleMessage(msg *types.ReceivedMessage) {
	kind := msg.Base.Kind()
	switch kind {
	case types.MessageKindEnum.Notification:
		l.handleNotification(msg)
	case types.MessageKindEnum.Request:
		l.handleRequest(msg)
	case types.MessageKindEnum.Response:
		l.handleResponse(msg)
	default:
		l.logger.Warn("received invalid message kind")
		return
	}
}
