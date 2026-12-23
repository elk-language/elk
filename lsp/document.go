package lsp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/elk-language/elk/bitfield"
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

		for fileGroup := range l.fileGroups.Values() {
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

	l.fileCache.Map.Unlock()
	file.Lock()
	for _, contentChange := range notification.Params.ContentChanges {
		rng := contentChange.Range
		if rng != nil {
			start, end := l.lspRangeToByteOffsets(rng, file)

			var buf bytes.Buffer
			buf.Write(file.Content[:start])
			buf.WriteString(contentChange.Text)
			buf.Write(file.Content[end:])
			file.Content = buf.Bytes()
		} else {
			file.Content = []byte(contentChange.Text)
		}
	}
	file.Version = int(doc.Version)
	file.Unlock()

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

	_, err = os.Stat(filename)
	if err == nil {
		// path exists; continue
	} else if errors.Is(err, os.ErrNotExist) {
		l.fileCache.Map.Unlock()
		// path does not exist
		l.handleFileDeleted(filename)
		return
	} else {
		// other failure, such as permission denied
		l.logger.Warn("error when inspecting stat of closed file", "err", err)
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

func (l *lsp) recheckFile(file *File, version int) bool {
	l.logger.Info("rechecking file", "path", file.Name, "version", version)
	file.Lock()

	if file.Version != version {
		l.logger.Info("dropping file recheck for old version", "currentVersion", file.Version, "version", version)
		file.Unlock()
		return true
	}

	if file.TypecheckCancel != nil {
		l.logger.Info("cancelling previous file recheck", "path", file.Name, "version", version)
		file.TypecheckCancel()
		file.TypecheckCancel = nil
	}

	node := parser.Parse(file.Name, string(file.Content))
	file.ParsedNode = node

	typecheckCancelCtx, typecheckCancel := context.WithCancel(l.ctx)
	file.TypecheckCancel = typecheckCancel

	for fileGroup := range l.fileGroups.Values() {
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
			return true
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
			return true
		default:
		}

		lspData, _ := nodeCopy.LSPData.(*checker.LSPData)
		if prevLSPData == nil || lspData != nil && lspData.Hash != prevLSPData.Hash {
			l.logger.Info("different signature hash after file recheck", "path", file.Name, "version", version)
			l.addCheckTask(&recheckFileGroupsOfFile{file: file, version: file.Version})
			break
		}
	}

	select {
	case <-typecheckCancelCtx.Done():
		l.logger.Info("terminating cancelled file recheck", "path", file.Name, "version", version)
		file.Unlock()
		return true
	default:
	}

	file.Unlock()

	l.publishDiagnosticsForFile(file)
	return false
}

func (l *lsp) recheckAllFileGroupsOfFile(file *File, version int) bool {
	l.lock()
	defer l.unlock()

	file.Lock()

	if file.Version != version {
		file.Unlock()
		return true
	}

	if file.TypecheckCancel != nil {
		file.TypecheckCancel()
		file.TypecheckCancel = nil
	}

	checkContext, checkCancel := context.WithCancel(l.ctx)
	file.TypecheckCancel = checkCancel

	file.Unlock()

	var wg sync.WaitGroup
	for fileGroup := range l.fileGroups.Values() {
		fileGroup.lock()
		if !fileGroup.files.Contains(file.Name) {
			fileGroup.unlock()
			continue
		}

		select {
		case <-checkContext.Done():
			fileGroup.unlock()
			return true
		default:
		}

		astCache := NewASTCache(l.fileCache, fileGroup)
		var flags bitfield.BitField32
		switch fileGroup.kind {
		case fileGroupKindSingletonTest, fileGroupKindTest:
			flags = bitfield.BitField32FromBitFlag(
				checker.LSPDataFlag | checker.LSPFlag | checker.TestSuiteFlag | checker.TestFileFlag,
			)
		default:
			flags = bitfield.BitField32FromBitFlag(
				checker.LSPDataFlag | checker.LSPFlag,
			)
		}
		typechecker := checker.NewWithFlags(flags)
		typechecker.ASTCache = astCache
		typechecker.Ctx = checkContext

		fileGroup.astCache = astCache
		fileGroup.checker = typechecker
		root := fileGroup.root
		fileGroup.unlock()

		wg.Go(func() {
			typechecker.CheckFile(root)
			typechecker.Ctx = l.ctx
		})
	}

	wg.Wait()

	select {
	case <-checkContext.Done():
		return true
	default:
	}

	l.publishDiagnostics()
	return false
}

func (l *lsp) recheckFileGroup(fileGroup *fileGroup, checkContext context.Context) bool {
	fileGroup.lock()

	select {
	case <-checkContext.Done():
		fileGroup.unlock()
		return true
	default:
	}

	astCache := NewASTCache(l.fileCache, fileGroup)
	var flags bitfield.BitField32
	switch fileGroup.kind {
	case fileGroupKindSingletonTest, fileGroupKindTest:
		flags = bitfield.BitField32FromBitFlag(
			checker.LSPDataFlag | checker.LSPFlag | checker.TestSuiteFlag | checker.TestFileFlag,
		)
	default:
		flags = bitfield.BitField32FromBitFlag(
			checker.LSPDataFlag | checker.LSPFlag,
		)
	}
	typechecker := checker.NewWithFlags(flags)
	typechecker.ASTCache = astCache
	typechecker.Ctx = checkContext

	fileGroup.astCache = astCache
	fileGroup.checker = typechecker
	root := fileGroup.root
	fileGroup.unlock()

	typechecker.CheckFile(root)
	typechecker.Ctx = l.ctx
	return false
}

func (l *lsp) handleFileDeleted(filePath string) {
	l.fileCache.Map.Delete(filePath)

	var fileGroupsToRecheck []*fileGroup
	for fileGroup := range l.fileGroups.Values() {
		fileGroup.lock()

		fileGroup.files.Remove(filePath)
		if !l.fileGroups.DeleteUnsafe(filePath) {
			fileGroupsToRecheck = append(fileGroupsToRecheck, fileGroup)
		}

		fileGroup.unlock()
	}

	var wg sync.WaitGroup
	for _, fileGroup := range fileGroupsToRecheck {
		wg.Go(func() {
			l.recheckFileGroup(fileGroup, context.Background())
		})
	}
}

func (l *lsp) handleFileChanged(filePath string) {
	file, _ := l.fileCache.Map.Get(filePath)
	if file == nil {
		return
	}

	file.Lock()
	defer file.Unlock()

	if file.Version == -1 {
		newContent, err := os.ReadFile(filePath)
		if err != nil {
			l.logger.Warn("cannot read changed file", "err", err)
			return
		}

		file.Content = newContent
		l.addCheckTask(&recheckFile{file: file, version: file.Version})
	}
}

func (l *lsp) handleFileCreated(filename string) {
	l.fileCache.Map.Lock()
	defer l.fileCache.Map.Unlock()

	file, _ := l.fileCache.Map.GetUnsafe(filename)
	if file == nil {
		newContent, err := os.ReadFile(filename)
		if err != nil {
			l.logger.Warn("cannot read file after created notification", "err", err)
			return
		}

		file = NewFileWithVersion(
			filename,
			newContent,
			nil,
			-1,
		)

		for fileGroup := range l.fileGroups.Values() {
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

		l.fileCache.Map.SetUnsafe(
			filename,
			file,
		)
		l.addCheckTask(&recheckFile{file: file, version: file.Version})
		return
	}

	file.Lock()
	defer file.Unlock()

	if file.Version != -1 {
		return
	}

	newContent, err := os.ReadFile(filename)
	if err != nil {
		l.logger.Warn("cannot read changed file", "err", err)
		return
	}

	file.Content = newContent
	l.addCheckTask(&recheckFile{file: file, version: file.Version})
}
