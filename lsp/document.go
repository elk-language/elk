package lsp

import (
	"encoding/json/v2"

	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleDocumentDidOpenNotification(msg *schema.ReceivedMessage) {
	l.logger.Info("handling textDocument/didOpen notification")

	var notification schema.DidOpenTextDocumentNotification
	err := json.Unmarshal(msg.Content, &notification)
	if err != nil {
		l.logger.Warn("could not decode textDocument/didOpen notification", "err", err)
		return
	}

	doc := notification.Params.TextDocument
	filename := l.lspURIToFilePath(doc.URI)
	l.fileCache.Map.Lock()

	file, _ := l.fileCache.Map.GetUnsafe(filename)
	if file != nil {
		file.Lock()
		file.Content = []byte(doc.Text)
		file.Version = int(doc.Version)
		file.Unlock()
	} else {
		l.fileCache.Map.SetUnsafe(
			filename,
			NewFileWithVersion(
				filename,
				[]byte(doc.Text),
				nil,
				int(doc.Version),
			),
		)
	}

	l.fileCache.Map.Unlock()
}
