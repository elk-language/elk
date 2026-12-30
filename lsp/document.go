package lsp

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/parser"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/types/checker"
)

func (l *lsp) handleTextDocumentHoverRequest(msg *schema.ReceivedMessage) {
	l.logger.Info("handling textDocument/hover request")

	var request schema.TextDocumentHoverRequest
	err := json.Unmarshal(msg.Content, &request)
	if err != nil {
		l.logger.Warn("could not decode textDocument/hover request", "err", err)
		return
	}

	pos := request.Params.Position
	filename := l.lspURIToFilePath(request.Params.TextDocument.URI)
	file, ok := l.fileCache.Map.Get(filename)
	if !ok {
		l.logger.Warn("hover for nonexistent document", "filename", filename)
		l.addWriteMessageTask(&schema.TextDocumentHoverResponse{
			JSONRPC: "2.0",
			ID:      msg.Base.ID,
			Result:  nil,
		})
		return
	}
	file.Lock()

	var hover *schema.Hover
	offset := l.lspPositionToByteOffset(pos, file.Content)

	l.logger.Info(
		"parsed hover data",
		"file", filename,
		"lspLine", pos.Line,
		"lspCharacter", pos.Character,
		"byteOffset", offset,
	)
fileGroupLoop:
	for _, fileGroup := range l.snapshotFileGroups() {
		fileGroup.lock()

		typedNode, _ := fileGroup.astCache.Map.Get(filename)
		if typedNode == nil {
			fileGroup.unlock()
			continue
		}
		lspData := typedNode.LSPData.(*checker.LSPData)

		var hoverBuf strings.Builder
		var hoverIdentInstance *checker.IdentifierInstance

	identLoop:
		for _, idInstance := range lspData.IdentifierIndex.All() {
			if offset < idInstance.Span.StartPos.ByteOffset {
				break identLoop
			}
			if offset > idInstance.Span.EndPos.ByteOffset {
				continue identLoop
			}

			if hoverIdentInstance == nil {
				hoverIdentInstance = idInstance
				continue
			}

			if idInstance.Span.ByteCount() < hoverIdentInstance.Span.ByteCount() {
				hoverIdentInstance = idInstance
				continue
			}
		}

		var hoverIdent types.Identifier
		var hoverSpan *position.Span
		if hoverIdentInstance != nil {
			hoverSpan = hoverIdentInstance.Span
			hoverIdent = hoverIdentInstance.Identifier
			if hoverBuf.Len() > 0 {
				hoverBuf.WriteString("\n\n---\n")
			}
			hoverBuf.WriteString(hoverIdentInstance.InspectMarkdown())
		}

		file, _ := l.fileCache.Map.Get(filename)
		syntaxNode := file.ParsedNode

		if hoverMethod, ok := hoverIdent.(*types.Method); ok && hoverMethod.IsMacro() {
			// hovered over a macro, add the expanded AST
			macroNode := narrowestMacroNodeAtOffset(syntaxNode, offset)
			if macroNode != nil {
				expandedNode := narrowestSurroundingNode(typedNode, macroNode.Span())
				if macroNode != expandedNode {
					if hoverBuf.Len() > 0 {
						hoverBuf.WriteString("\n\n---\n")
					}
					hoverBuf.WriteString("Expanded Macro:\n```\n")
					hoverBuf.WriteString(expandedNode.String())
					hoverBuf.WriteString("\n```")
				}
			}
		}

		narrowestSyntaxNode := narrowestNodeAtOffset(syntaxNode, offset)
		narrowestTypedNode := narrowestSurroundingNode(typedNode, narrowestSyntaxNode.Span())

		if narrowestTypedNode != nil && nodeTypeIsHoverable(narrowestTypedNode) {
			typ := fileGroup.checker.TypeOf(narrowestTypedNode)

			typedNodeSpan := narrowestTypedNode.Location().Root().Span
			if hoverSpan == nil || hoverSpan.Equal(typedNodeSpan) {
				if typ != nil && !types.IsVoid(typ) && !types.IsUntyped(typ) {
					hoverSpan = typedNodeSpan
					widerType := fileGroup.checker.ToNonLiteral(typ, true)
					if hoverBuf.Len() > 0 {
						hoverBuf.WriteString("\n\n---\n")
					}
					hoverBuf.WriteString("Type:\n")
					hoverBuf.WriteString("```\n")
					hoverBuf.WriteString(types.Inspect(typ))
					if widerType != typ {
						hoverBuf.WriteString(" <: ")
						hoverBuf.WriteString(types.Inspect(widerType))
					}
					hoverBuf.WriteString("\n```")
				}
			}
		}

		if hoverBuf.Len() > 0 {
			hover = &schema.Hover{
				Range: l.spanToLSP(hoverSpan, file),
				Contents: schema.MarkupContent{
					Kind:  schema.MarkupKindEnum.Markdown,
					Value: hoverBuf.String(),
				},
			}
			fileGroup.unlock()
			break fileGroupLoop
		}

		fileGroup.unlock()
	}

	file.Unlock()

	l.logger.Info(
		"hover response",
		"filename", filename,
		"hover", fmt.Sprint(hover),
	)
	response := &schema.TextDocumentHoverResponse{
		JSONRPC: "2.0",
		ID:      msg.Base.ID,
		Result:  hover,
	}
	l.addWriteMessageTask(response)
}

func narrowestSurroundingNode(root ast.Node, span *position.Span) ast.Node {
	var narrowest ast.Node
	ast.Traverse(
		root,
		func(node, parent ast.Node) ast.TraverseOption {
			if stmt, ok := node.(ast.StatementNode); ok && stmt.Prepended() {
				return ast.TraverseSkip
			}

			loc := node.Location()
			locRoot := loc.Root()
			if loc == nil || loc.FilePath != locRoot.FilePath || !locRoot.SpanIsWithin(span) {
				return ast.TraverseContinue
			}

			if narrowest == nil {
				narrowest = node
				return ast.TraverseContinue
			}

			if locRoot.ByteCount() < narrowest.Location().Root().ByteCount() {
				narrowest = node
			}

			return ast.TraverseContinue
		},
		nil,
	)
	return narrowest
}

func narrowestMacroNodeAtOffset(root ast.Node, offset int) ast.Node {
	var narrowest ast.Node
	ast.Traverse(
		root,
		func(node, parent ast.Node) ast.TraverseOption {
			if stmt, ok := node.(ast.StatementNode); ok && stmt.Prepended() {
				return ast.TraverseSkip
			}

			loc := node.Location()
			if loc == nil || !loc.ByteIsWithin(offset) {
				return ast.TraverseSkip
			}

			switch node.(type) {
			case *ast.MacroCallNode, *ast.ReceiverlessMacroCallNode, *ast.ScopedMacroCallNode:
			default:
				return ast.TraverseContinue
			}

			if narrowest == nil {
				narrowest = node
				return ast.TraverseContinue
			}

			if node.Location().ByteCount() < narrowest.Location().ByteCount() {
				narrowest = node
			}

			return ast.TraverseContinue
		},
		nil,
	)
	return narrowest
}

func narrowestNodeAtOffset(root ast.Node, offset int) ast.Node {
	var narrowest ast.Node
	ast.Traverse(
		root,
		func(node, parent ast.Node) ast.TraverseOption {
			if stmt, ok := node.(ast.StatementNode); ok && stmt.Prepended() {
				return ast.TraverseSkip
			}

			loc := node.Location()
			if loc == nil || !loc.ByteIsWithin(offset) {
				return ast.TraverseSkip
			}

			if narrowest == nil {
				narrowest = node
				return ast.TraverseContinue
			}

			if node.Location().ByteCount() < narrowest.Location().ByteCount() {
				narrowest = node
			}

			return ast.TraverseContinue
		},
		nil,
	)
	return narrowest
}

func nodeTypeIsHoverable(node ast.Node) bool {
	switch node.(type) {
	case *ast.StructDeclarationNode, *ast.ModuleDeclarationNode, *ast.ClassDeclarationNode,
		*ast.InterfaceDeclarationNode, *ast.MixinDeclarationNode, *ast.MethodDefinitionNode,
		*ast.MethodSignatureDefinitionNode, *ast.AliasDeclarationNode, *ast.AliasDeclarationEntry,
		*ast.MacroDefinitionNode, *ast.TypeDefinitionNode, *ast.GenericTypeDefinitionNode:
		return false
	default:
		return true
	}
}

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
	version := file.Version
	file.Unlock()

	l.addCheckTask(&recheckFile{file: file, version: version})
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
	file, _ := l.fileCache.Map.Get(filename)
	if file == nil {
		l.logger.Warn("received didClose for nonexistent document", "filename", filename, "uri", doc.URI)
		return
	}

	_, err = os.Stat(filename)
	if err == nil {
		// path exists; continue
	} else if errors.Is(err, os.ErrNotExist) {
		l.handleFileDeleted(filename)
		return
	} else {
		l.logger.Warn("error when inspecting stat of closed file", "err", err)
		return
	}

	content, err := os.ReadFile(filename)
	if err != nil {
		l.logger.Warn("error when reading closed file", "err", err)
		l.fileCache.Map.Delete(filename)
		l.addCheckTask(&recheckFileGroupsOfFile{file: file, version: -1})
		return
	}

	file.Lock()
	file.Content = content
	file.Version = -1
	file.Unlock()

	l.addCheckTask(&recheckFile{file: file, version: -1})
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
	file.Unlock()

	for _, fileGroup := range l.snapshotFileGroups() {
		fileGroup.lock()
		if !fileGroup.files.Contains(file.Name) {
			fileGroup.unlock()
			continue
		}

		select {
		case <-typecheckCancelCtx.Done():
			l.logger.Info("terminating cancelled file recheck", "path", file.Name, "version", version)
			fileGroup.unlock()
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
		return true
	default:
	}

	file.Lock()
	currentVersion := file.Version
	file.Unlock()
	if currentVersion != version {
		return true
	}

	l.publishDiagnosticsForFile(file)
	return false
}

func (l *lsp) recheckAllFileGroupsOfFile(file *File, version int) bool {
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
	for _, fileGroup := range l.snapshotFileGroups() {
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

func (l *lsp) addFileToMatchingGroups(filename string) {
	for _, fileGroup := range l.snapshotFileGroups() {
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
}

func (l *lsp) handleFileDeleted(filePath string) {
	l.fileCache.Map.Delete(filePath)

	l.fileGroups.Delete(filePath)
	var fileGroupsToRecheck []*fileGroup
	for _, fileGroup := range l.snapshotFileGroups() {
		fileGroup.lock()
		fileGroup.files.Remove(filePath)
		fileGroup.unlock()
		fileGroupsToRecheck = append(fileGroupsToRecheck, fileGroup)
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
	if file.Version != -1 {
		file.Unlock()
		return
	}

	newContent, err := os.ReadFile(filePath)
	if err != nil {
		file.Unlock()
		l.logger.Warn("cannot read changed file", "err", err)
		return
	}

	file.Content = newContent
	version := file.Version
	file.Unlock()

	l.addCheckTask(&recheckFile{file: file, version: version})
}

func (l *lsp) handleFileCreated(filename string) {
	file, _ := l.fileCache.Map.Get(filename)
	if file != nil {
		l.handleFileChanged(filename)
		return
	}

	newContent, err := os.ReadFile(filename)
	if err != nil {
		l.logger.Warn("cannot read file after created notification", "err", err)
		return
	}

	l.fileCache.Map.Lock()
	file, _ = l.fileCache.Map.GetUnsafe(filename)
	if file != nil {
		l.fileCache.Map.Unlock()
		l.handleFileChanged(filename)
		return
	}

	file = NewFileWithVersion(
		filename,
		newContent,
		nil,
		-1,
	)
	l.fileCache.Map.SetUnsafe(filename, file)
	l.fileCache.Map.Unlock()

	l.addFileToMatchingGroups(filename)
	l.addCheckTask(&recheckFile{file: file, version: file.Version})
}
