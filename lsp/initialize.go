package lsp

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/info"
	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/types/checker"
)

func (l *lsp) handleInitializeRequest(msg *schema.ReceivedMessage) {
	l.logger.Info("handling initialize request")

	l.lock()
	defer l.unlock()

	if l.state != lspStateNew {
		l.logger.Warn("invalid server state for initialize request", "state", l.state)

		l.addWriteMessageTask(
			buildErrorResponse(
				*msg.Base.ID,
				schema.ErrorCodesEnum.InvalidRequest,
				"invalid server state for initialize",
			),
		)
		return
	}

	l.state = lspStateInitialize

	var request schema.InitializeRequest
	err := json.Unmarshal(msg.Content, &request)
	if err != nil {
		l.logger.Warn("cannot decode initialize request", "err", err)

		l.addWriteMessageTask(
			buildErrorResponse(
				*msg.Base.ID,
				schema.ErrorCodesEnum.InvalidParams,
				fmt.Sprintf("invalid initialize request structure: %s", err),
			),
		)
		return
	}

	params := request.Params
	if params.RootUri != nil {
		l.rootURI = l.lspURIToFilePath(*params.RootUri)
	} else if params.RootPath != nil {
		l.rootURI = string(*params.RootPath)
	}

	clientCapabilities := params.Capabilities
	if general := clientCapabilities.General; general != nil {
		if slices.Contains(general.PositionEncodings, schema.PositionEncodingKindEnum.UTF8) {
			l.positionEncoding = schema.PositionEncodingKindEnum.UTF8
		}
	}

	if window := clientCapabilities.Window; window != nil {
		if window.WorkDoneProgress != nil {
			l.workDoneProgressSupported = *window.WorkDoneProgress
		}
		if showDocument := window.ShowDocument; showDocument != nil {
			l.showDocumentSupported = showDocument.Support
		}

		if showMessage := window.ShowMessage; showMessage != nil {
			if actionItem := showMessage.MessageActionItem; actionItem != nil {
				if actionItem.AdditionalPropertiesSupport != nil {
					l.additionalPropertiesSupported = *actionItem.AdditionalPropertiesSupport
				}
			}
		}
	}

	if workspace := clientCapabilities.Workspace; workspace != nil {
		if applyEdit := workspace.ApplyEdit; applyEdit != nil {
			l.workspaceApplyEditSupported = *applyEdit
		}
		if edit := workspace.WorkspaceEdit; edit != nil {
			if edit.SnippetEditSupport != nil {
				l.snippetTextEditSupported = *edit.SnippetEditSupport
			}
			if edit.DocumentChanges != nil {
				l.documentChangesSupported = *edit.DocumentChanges
			}
		}
		if didChangeWatchedFiles := workspace.DidChangeWatchedFiles; didChangeWatchedFiles != nil {
			if didChangeWatchedFiles.RelativePatternSupport != nil {
				l.didChangeWatchedFilesRelativePatternSupported = *didChangeWatchedFiles.RelativePatternSupport
			}
		}
		if workspace.Configuration != nil {
			l.workspaceConfigurationSupported = *workspace.Configuration
		}
		if semanticTokens := workspace.SemanticTokens; semanticTokens != nil {
			l.semanticTokensRefreshSupported = *semanticTokens.RefreshSupport
		}
		if codeLens := workspace.CodeLens; codeLens != nil {
			l.codeLensRefreshSupported = *codeLens.RefreshSupport
		}
		if inlayHints := workspace.InlayHint; inlayHints != nil {
			l.inlayHintsRefreshSupported = *inlayHints.RefreshSupport
		}
		if diagnostics := workspace.Diagnostics; diagnostics != nil {
			l.diagnosticsRefreshSupported = *diagnostics.RefreshSupport
		}
		if foldingRange := workspace.FoldingRange; foldingRange != nil {
			l.foldingRangeRefreshSupported = *foldingRange.RefreshSupport
		}
		if watcher := workspace.DidChangeWatchedFiles; watcher != nil {
			if watcher.DynamicRegistration != nil {
				l.fileWatcherSupported = *watcher.DynamicRegistration
			}
		}
	}

	if text := clientCapabilities.TextDocument; text != nil {
		if completion := text.Completion; completion != nil {
			if completionItem := completion.CompletionItem; completionItem != nil {
				if completionItem.SnippetSupport != nil {
					l.completionSnippetsSupported = *completionItem.SnippetSupport
				}
				if completionItem.CommitCharactersSupport != nil {
					l.completionCommitCharactersSupported = *completionItem.CommitCharactersSupport
				}
				if completionItem.PreselectSupport != nil {
					l.completionPreselectSupported = *completionItem.PreselectSupport
				}
				if completionItem.TagSupport != nil {
					l.completionTagsSupported = true
				}
				if completionItem.InsertReplaceSupport != nil {
					l.completionInsertReplaceSupported = *completionItem.InsertReplaceSupport
				}
				if completionItem.LabelDetailsSupport != nil {
					l.completionLabelDetailsSupported = *completionItem.LabelDetailsSupport
				}
			}
		}
		if signatureHelp := text.SignatureHelp; signatureHelp != nil {
			if signatureInfo := signatureHelp.SignatureInformation; signatureInfo != nil {
				if signatureInfo.ActiveParameterSupport != nil {
					l.signatureHelpActiveParameterSupported = *signatureInfo.ActiveParameterSupport
				}
				if signatureInfo.NoActiveParameterSupport != nil {
					l.signatureHelpNoActiveParameterSupported = *signatureInfo.NoActiveParameterSupport
				}
			}
		}
		if docSymbol := text.DocumentSymbol; docSymbol != nil {
			if hierarchySupport := docSymbol.HierarchicalDocumentSymbolSupport; hierarchySupport != nil {
				l.documentSymbolHierarchySupported = *hierarchySupport
			}
		}
		if codeAction := text.CodeAction; codeAction != nil {
			if codeActionLiteralSupport := codeAction.CodeActionLiteralSupport; codeActionLiteralSupport != nil {
				l.codeActionLiteralSupported = true
			}
		}
		if publishDiagnostics := text.PublishDiagnostics; publishDiagnostics != nil {
			if relatedInformationSupport := publishDiagnostics.RelatedInformation; relatedInformationSupport != nil {
				l.publishDiagnosticsRelatedInformationSupported = *relatedInformationSupport
			}
		}
		if semanticTokens := text.SemanticTokens; semanticTokens != nil {
			if augmentsSyntaxTokens := semanticTokens.AugmentsSyntaxTokens; augmentsSyntaxTokens != nil {
				l.semanticTokensAugmentSyntaxTokens = *augmentsSyntaxTokens
			}
		}
		if diagnostics := text.Diagnostic; diagnostics != nil {
			if relatedInfo := diagnostics.RelatedInformation; relatedInfo != nil {
				l.diagnosticsRelatedInformationSupported = *relatedInfo
			}
			if markupMessageSupport := diagnostics.MarkupMessageSupport; markupMessageSupport != nil {
				l.diagnosticsMarkupMessageSupported = *markupMessageSupport
			}
		}
	}

	l.logger.Info("saved client capabilities")

	resp := l.buildInitializeResponse(request.ID)
	l.addWriteMessageTask(resp)
	l.addInitTypecheckTask()
	if l.fileWatcherSupported {
		l.addRegisterFileWatcherTask()
	}
}

func (l *lsp) buildInitializeResponse(reqId schema.ID) *schema.InitializeResponse {
	return &schema.InitializeResponse{
		JSONRPC: "2.0",
		ID:      &reqId,
		Result: schema.InitializeResult{
			ServerInfo: &schema.ServerInfo{
				Name:    "elk",
				Version: &info.Version,
			},
			Capabilities: schema.ServerCapabilities{
				PositionEncoding: &l.positionEncoding,
				TextDocumentSync: &schema.TextDocumentSyncKindEnum.Incremental,
			},
		},
	}
}

func (l *lsp) addRegisterFileWatcherTask() {
	l.addTask(registerFileWatcherTask{})
}

func (l *lsp) addInitTypecheckTask() {
	l.addTask(initTypecheckTask{})
}

func (l *lsp) initTypecheck() {
	var wg sync.WaitGroup

	wg.Go(func() {
		// program entry point
		l.initFileGroup(fileGroupKindMain, filepath.Join(l.rootURI, "main.{elk,elh}"))
	})
	wg.Go(func() {
		// library entry point
		l.initFileGroup(fileGroupKindInit, filepath.Join(l.rootURI, "init.{elk,elh}"))
	})
	wg.Go(func() {
		// test entry point
		l.initFileGroup(fileGroupKindTest, filepath.Join(l.rootURI, "main.elk.test"))
	})
	wg.Wait()

	wg.Go(func() {
		// singleton program files
		l.initSingletonFileGroups(fileGroupKindSingleton, filepath.Join(l.rootURI, "**/*.{elk,elh}"))
	})
	wg.Go(func() {
		// singleton test files
		l.initSingletonFileGroups(fileGroupKindSingletonTest, filepath.Join(l.rootURI, "**/*.elk.test"))
	})
	wg.Wait()

	l.publishDiagnostics()
}

func (l *lsp) initFileGroup(kind fileGroupKind, rootGlob string) {
	baseDir, pattern := doublestar.SplitPattern(rootGlob)
	fsys := os.DirFS(baseDir)
	filePaths, err := doublestar.Glob(fsys, pattern)
	if err != nil {
		l.logger.Error("invalid glob pattern", "err", err)
		return
	}

	if len(filePaths) == 0 {
		l.logger.Info("no matched root file for file group", "glob", rootGlob)
		return
	}

	fsPaths := make([]string, 0, len(filePaths))
	for _, filename := range filePaths {
		filename := filepath.Join(baseDir, filename)
		info, err := os.Stat(filename)
		if os.IsNotExist(err) {
			l.logger.Info("matched root file for file group does not exist", "path", filename)
			continue
		}
		if info.IsDir() {
			l.logger.Info("matched root file for file group is a directory", "path", filename)
			continue
		}

		fsPaths = append(fsPaths, filename)
	}

	if len(fsPaths) == 0 {
		l.logger.Info("no valid root file for file group", "glob", rootGlob)
		return
	}

	fsPath := fsPaths[0]
	fg := newFileGroup(fsPath, kind)
	astCache := NewASTCache(l.fileCache, fg)

	var flags bitfield.BitField32
	switch kind {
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
	typechecker.Ctx = l.ctx
	typechecker.ASTCache = astCache
	fg.astCache = astCache
	fg.checker = typechecker

	l.fileGroups.Set(fg.root, fg)
	typechecker.CheckFile(fsPath)
}

func (l *lsp) initSingletonFileGroups(kind fileGroupKind, rootGlob string) {
	baseDir, pattern := doublestar.SplitPattern(rootGlob)
	fsys := os.DirFS(baseDir)
	filePaths, err := doublestar.Glob(fsys, pattern)
	if err != nil {
		l.logger.Error("invalid glob pattern", "err", err)
		return
	}

	if len(filePaths) == 0 {
		l.logger.Info("no matched singleton files", "glob", rootGlob)
		return
	}

	fsPaths := make([]string, 0, len(filePaths))

filePathsLoop:
	for _, filename := range filePaths {
		filename := filepath.Join(baseDir, filename)
		for fileGroup := range l.fileGroups.Values() {
			if fileGroup.files.Contains(filename) {
				// skip files that have already been registered in a file group
				continue filePathsLoop
			}
		}

		info, err := os.Stat(filename)
		if os.IsNotExist(err) {
			l.logger.Info("matched singleton file not exist", "path", filename)
			continue
		}
		if info.IsDir() {
			l.logger.Info("matched singleton file is a directory", "path", filename)
			continue
		}

		fsPaths = append(fsPaths, filename)
	}

	var wg sync.WaitGroup
	for _, fsPath := range fsPaths {
		fg := newFileGroup(fsPath, kind)
		astCache := NewASTCache(l.fileCache, fg)
		var flags bitfield.BitField32
		switch kind {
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
		typechecker.Ctx = l.ctx
		typechecker.ASTCache = astCache
		fg.astCache = astCache
		fg.checker = typechecker

		l.fileGroups.Set(fg.root, fg)

		wg.Go(func() {
			typechecker.CheckFile(fsPath)
		})
	}

	wg.Wait()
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
