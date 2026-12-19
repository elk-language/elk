package lsp

import (
	"encoding/json/v2"

	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/parser"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/types/checker"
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

	l.addCheckTask(&recheckFile{file: file, version: file.Version})
	l.recheckFile(file, file.Version)
}

func (l *lsp) recheckFile(file *File, version int) {
	file.Lock()
	defer file.Unlock()

	if file.Version != version {
		return
	}

	node := parser.Parse(file.Name, string(file.Content))
	file.ParsedNode = node

	l.lock()
	defer l.unlock()

	for _, fileGroup := range l.fileGroups {
		if !fileGroup.files.Contains(file.Name) {
			continue
		}

		nodeCopy := ast.DeepCopyGeneric(node)
		prevNode := fileGroup.astCache.GetAST(file.Name)
		prevLSPData, _ := prevNode.LSPData.(*checker.LSPData)

		fileGroup.checker.RecheckFileForLSP(nodeCopy)
		lspData, _ := nodeCopy.LSPData.(*checker.LSPData)
		if prevLSPData == nil || lspData != nil && lspData.Hash != prevLSPData.Hash {
			l.addCheckTask(&recheckFileGroupsOfFile{file: file, version: file.Version})
			break
		}
	}
}
