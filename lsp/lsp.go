package lsp

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/lsp/schema"
)

type lspState uint8

const (
	lspStateNew lspState = iota
	lspStateInitialize
	lspStateInitialized
	lspStateShutdown
)

type lsp struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	mu     sync.Mutex

	fileCache                                     *FileCache
	fileGroups                                    *concurrent.Map[string, *fileGroup]
	logger                                        *slog.Logger
	tasksChan                                     chan task
	checkTasksChan                                chan checkTask
	rootURI                                       string
	positionEncoding                              schema.PositionEncodingKind
	requestIDCounter                              int
	state                                         lspState
	workDoneProgressSupported                     bool
	showDocumentSupported                         bool
	additionalPropertiesSupported                 bool
	workspaceApplyEditSupported                   bool
	snippetTextEditSupported                      bool
	documentChangesSupported                      bool
	didChangeWatchedFilesRelativePatternSupported bool
	workspaceConfigurationSupported               bool
	semanticTokensRefreshSupported                bool
	codeLensRefreshSupported                      bool
	inlayHintsRefreshSupported                    bool
	diagnosticsRefreshSupported                   bool
	foldingRangeRefreshSupported                  bool
	fileWatcherSupported                          bool
	completionSnippetsSupported                   bool
	completionCommitCharactersSupported           bool
	completionPreselectSupported                  bool
	completionTagsSupported                       bool
	completionInsertReplaceSupported              bool
	completionLabelDetailsSupported               bool
	signatureHelpActiveParameterSupported         bool
	signatureHelpNoActiveParameterSupported       bool
	documentSymbolHierarchySupported              bool
	codeActionLiteralSupported                    bool
	publishDiagnosticsRelatedInformationSupported bool
	semanticTokensAugmentSyntaxTokens             bool
	diagnosticsRelatedInformationSupported        bool
	diagnosticsMarkupMessageSupported             bool
}

func newLSP(logger *slog.Logger, ctx context.Context, cancel context.CancelFunc) *lsp {
	return &lsp{
		ctx:                               ctx,
		cancel:                            cancel,
		logger:                            logger,
		positionEncoding:                  schema.PositionEncodingKindEnum.UTF16,
		tasksChan:                         make(chan task, 50),
		checkTasksChan:                    make(chan checkTask, 50),
		fileCache:                         NewFileCache(),
		fileGroups:                        concurrent.NewMap[string, *fileGroup](),
		semanticTokensAugmentSyntaxTokens: true,
	}
}

func (l *lsp) snapshotFileGroups() []*fileGroup {
	groups := make([]*fileGroup, 0)
	for fileGroup := range l.fileGroups.Values() {
		groups = append(groups, fileGroup)
	}
	return groups
}

func (l *lsp) snapshotFiles() []*File {
	files := make([]*File, 0)
	for _, file := range l.fileCache.Map.All() {
		files = append(files, file)
	}
	return files
}

func (l *lsp) lock() {
	l.mu.Lock()
}

func (l *lsp) unlock() {
	l.mu.Unlock()
}

func (l *lsp) nextRequestId() schema.ID {
	l.lock()
	defer l.unlock()

	id := l.requestIDCounter
	l.requestIDCounter++
	return schema.NewIntegerID(schema.Integer(id))
}

const logfileName = ".elk_lsp_log"

func (l *lsp) Go(fn func()) bool {
	l.lock()
	if l.state == lspStateShutdown {
		l.unlock()
		return false
	}

	l.wg.Add(1)
	l.unlock()

	go func() {
		defer l.wg.Done()
		fn()
	}()

	return true
}

func Start() {
	logfile, err := os.OpenFile(logfileName, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
	if err != nil {
		panic(fmt.Sprintf("LSP open log file error: %s", err))
	}
	defer logfile.Close()

	ctx, cancel := context.WithCancel(context.Background())
	lsp := newLSP(
		slog.New(slog.NewTextHandler(logfile, &slog.HandlerOptions{})),
		ctx,
		cancel,
	)

	lsp.run(
		bufio.NewReader(os.Stdin),
		bufio.NewWriter(os.Stdout),
	)
}

func (l *lsp) run(in *bufio.Reader, out *bufio.Writer) {
	l.Go(func() {
		l.workRead(in)
	})

	l.Go(func() {
		l.workTasks(out)
	})

	l.Go(func() {
		l.workCheckTasks()
	})

	l.wg.Wait()
}
