package lsp

import (
	"encoding/json/v2"

	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/parser"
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

	var file *File
	file, _ = l.fileCache.Map.GetUnsafe(filename)
	if file != nil {
		file.Lock()
		file.Content = []byte(doc.Text)
		file.Version = int(doc.Version)
		file.Unlock()
	} else {
		file = NewFileWithVersion(
			filename,
			[]byte(doc.Text),
			nil,
			int(doc.Version),
		)
		l.fileCache.Map.SetUnsafe(
			filename,
			file,
		)
	}

	l.fileCache.Map.Unlock()

	l.recheckFile(file)
}

func (l *lsp) recheckFile(file *File) {
	file.Lock()
	defer file.Unlock()

	node := parser.Parse(file.Name, string(file.Content))
	file.Node = node

	for _, fileGroup := range l.fileGroups {
		if !fileGroup.files.Contains(file.Name) {
			continue
		}

		fileGroup.checker.RecheckFileForLSP(file.Node)
	}
}
