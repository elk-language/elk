package lsp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"os"

	"github.com/bmatcuk/doublestar/v4"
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

		l.lock()
		for _, fileGroup := range l.fileGroups {
			fileGroup.lock()
			for glob := range fileGroup.importGlobs {
				ok, err := doublestar.Match(glob, filename)
				if err != nil {
					l.logger.Info("invalid import glob", "glob", glob)
				}
				if ok {
					fileGroup.files.Add(filename)
				}
			}
			fileGroup.unlock()
		}
		l.unlock()

		l.fileCache.Map.SetUnsafe(
			filename,
			file,
		)
	}

	l.fileCache.Map.Unlock()

	l.addCheckTask(&recheckFile{file: file, version: file.Version})
}

func (l *lsp) handleDocumentDidChangeNotification(msg *schema.ReceivedMessage) {
	l.logger.Info("handling textDocument/didChange notification")

	var notification schema.DidChangeTextDocumentNotification
	err := json.Unmarshal(msg.Content, &notification)
	if err != nil {
		l.logger.Warn("could not decode textDocument/didChange notification", "err", err)
		return
	}

	doc := notification.Params.TextDocument
	filename := l.lspURIToFilePath(doc.URI)
	l.fileCache.Map.Lock()

	var file *File
	file, _ = l.fileCache.Map.GetUnsafe(filename)
	if file == nil {
		l.logger.Warn("received didChange for nonexistent document", "filename", filename, "uri", doc.URI)
		l.fileCache.Map.Unlock()
		return
	}

	file.Lock()
	for _, contentChange := range notification.Params.ContentChanges {
		switch contentChange := contentChange.(type) {
		case *schema.TextDocumentContentChangeWholeDocument:
			file.Content = []byte(contentChange.Text)
		case *schema.TextDocumentContentChangePartial:
			start, end := l.lspRangeToByteOffsets(contentChange.Range, file)

			var buf bytes.Buffer
			buf.Write(file.Content[:start])
			buf.WriteString(contentChange.Text)
			buf.Write(file.Content[end:])
			file.Content = buf.Bytes()
		}
	}
	file.Version = int(doc.Version)
	file.Unlock()

	l.fileCache.Map.Unlock()

	l.addCheckTask(&recheckFile{file: file, version: file.Version})
}

func (l *lsp) handleDocumentDidCloseNotification(msg *schema.ReceivedMessage) {
	l.logger.Info("handling textDocument/didClose notification")

	var notification schema.DidCloseTextDocumentNotification
	err := json.Unmarshal(msg.Content, &notification)
	if err != nil {
		l.logger.Warn("could not decode textDocument/didClose notification", "err", err)
		return
	}

	doc := notification.Params.TextDocument
	filename := l.lspURIToFilePath(doc.URI)
	l.fileCache.Map.Lock()

	var file *File
	file, _ = l.fileCache.Map.GetUnsafe(filename)
	if file == nil {
		l.logger.Warn("received didClose for nonexistent document", "filename", filename, "uri", doc.URI)
		l.fileCache.Map.Unlock()
		return
	}

	content, err := os.ReadFile(filename)
	if err != nil {
		l.logger.Warn("error when reading closed file", "err", err)
		l.fileCache.Map.DeleteUnsafe(filename)
		l.fileCache.Map.Unlock()
		l.addCheckTask(&recheckFileGroupsOfFile{file: file, version: -1})
		return
	}

	file.Lock()
	file.Content = content
	file.Version = -1
	file.Unlock()

	l.fileCache.Map.Unlock()

	l.addCheckTask(&recheckFile{file: file, version: file.Version})
}

func (l *lsp) recheckFile(file *File, version int) {
	l.logger.Info("rechecking file", "path", file.Name, "version", version)
	file.Lock()

	if file.Version != version {
		l.logger.Info("dropping file recheck for old version", "currentVersion", file.Version, "version", version)
		file.Unlock()
		return
	}

	if file.TypecheckCancel != nil {
		l.logger.Info("cancelling previous file recheck", "path", file.Name, "version", version)
		file.TypecheckCancel()
		file.TypecheckCancel = nil
	}

	node := parser.Parse(file.Name, string(file.Content))
	file.ParsedNode = node

	l.lock()

	typecheckCancelCtx, typecheckCancel := context.WithCancel(l.ctx)
	file.TypecheckCancel = typecheckCancel

	for _, fileGroup := range l.fileGroups {
		fileGroup.lock()
		if !fileGroup.files.Contains(file.Name) {
			fileGroup.unlock()
			continue
		}

		select {
		case <-typecheckCancelCtx.Done():
			l.logger.Info("terminating cancelled file recheck", "path", file.Name, "version", version)
			fileGroup.unlock()
			file.Unlock()
			l.unlock()
			return
		default:
		}

		nodeCopy := ast.DeepCopyGeneric(node)
		prevNode := fileGroup.astCache.GetAST(file.Name)
		prevLSPData, _ := prevNode.LSPData.(*checker.LSPData)

		typechecker := fileGroup.checker
		typechecker.Ctx = typecheckCancelCtx
		typechecker.SetLSPRecheck(true)
		typechecker.Filename = file.Name
		fileGroup.unlock()

		typechecker.RecheckFileForLSP(nodeCopy)

		select {
		case <-typecheckCancelCtx.Done():
			l.logger.Info("terminating cancelled file recheck", "path", file.Name, "version", version)
			file.Unlock()
			l.unlock()
			return
		default:
		}

		lspData, _ := nodeCopy.LSPData.(*checker.LSPData)
		if prevLSPData == nil || lspData != nil && lspData.Hash != prevLSPData.Hash {
			l.logger.Info("different signature hash after file recheck", "path", file.Name, "version", version)
			l.addCheckTask(&recheckFileGroupsOfFile{file: file, version: file.Version})
			break
		}
	}

	l.unlock()

	select {
	case <-typecheckCancelCtx.Done():
		l.logger.Info("terminating cancelled file recheck", "path", file.Name, "version", version)
		file.Unlock()
		return
	default:
	}

	file.Unlock()

	l.publishDiagnosticsForFile(file)
}
