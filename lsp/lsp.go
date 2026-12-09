package lsp

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lsp/headers"
	"github.com/elk-language/elk/lsp/types"
)

type lspState uint8

const (
	lspStateNew lspState = iota
	lspStateInitialize
	lspStateInitialized
	lspStateShutdown
)

type lsp struct {
	logger                                        *slog.Logger
	rootURI                                       string
	positionEncoding                              types.PositionEncodingKind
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

func newLSP(logger *slog.Logger) *lsp {
	return &lsp{
		logger:                            logger,
		positionEncoding:                  types.PositionEncodingKindEnum.UTF16,
		semanticTokensAugmentSyntaxTokens: true,
	}
}

func Start() {
	logfile, err := os.OpenFile(".elk-lsp-log", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0666)
	if err != nil {
		panic(fmt.Sprintf("LSP open log file error: %s", err))
	}
	defer logfile.Close()

	lsp := newLSP(
		slog.New(slog.NewTextHandler(logfile, &slog.HandlerOptions{})),
	)

	lsp.run()
}

func (l *lsp) run() {
	l.serve(bufio.NewReader(os.Stdin), bufio.NewWriter(os.Stdout))
}

// serve reads framed LSP messages until the client closes the stream.
func (l *lsp) serve(in *bufio.Reader, out *bufio.Writer) {
	for {
		msg, err := readMessage(in)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			l.logger.Error("failed to read LSP message", "err", err)
			return
		}

		method, content, err := decodeMessageBase(msg)
		if err != nil {
			l.logger.Error("failed to decode LSP message", "err", err)
			continue
		}

		l.logger.Info("received LSP message", "method", method, "bytes", len(content))

		switch method {
		case "initialize":
			err = l.handleInitializeRequest(content, out)
			if err != nil {
				l.logger.Error("error handling initialize LSP request", "err", err)
			}
		case "initialized":
			l.handleInitializedNotification()
		case "shutdown":
			l.handleShutdownRequest(out)
		case "exit":
			l.handleExitNotification()
		}
	}
}

func readMessage(in *bufio.Reader) ([]byte, error) {
	messageBuff := make([]byte, 0, 20)
	tmpBuf := make([]byte, 10)
	var headerMap *headers.Headers

headerLoop:
	for {
		bytesRead, err := in.Read(tmpBuf)
		if err != nil {
			return nil, err
		}

		messageBuff = append(messageBuff, tmpBuf[:bytesRead]...)
		lexer := headers.NewLexer(messageBuff)
		tokens := lexer.Lex()
		if lexer.ReachedEnd() {
			headerMap, err = headers.Parse(headers.NewSliceTokenProvider(tokens))
			if err != nil {
				return nil, err
			}
			messageBuff = messageBuff[lexer.Cursor():]
			break headerLoop
		}
	}

	strLength, ok := headerMap.GetOk("Content-Length")
	if !ok {
		return nil, errors.New("missing Content-Length header")
	}

	length, err := strconv.Atoi(strLength)
	if err != nil {
		return nil, err
	}

	tmpBuf = make([]byte, length-len(messageBuff))
	_, err = io.ReadFull(in, tmpBuf)
	if err != nil {
		return nil, err
	}

	contentBuf := make([]byte, 0, length)
	contentBuf = append(contentBuf, messageBuff...)
	contentBuf = append(contentBuf, tmpBuf...)
	return contentBuf, nil
}

const contentType = "application/vscode-jsonrpc; charset=utf-8"

func buildHeaders(contentLength int) *headers.Headers {
	return headers.New(
		ds.MakePair("Content-Type", contentType),
		ds.MakePair("Content-Length", strconv.Itoa(contentLength)),
	)
}

func encodeMessage(msg types.Type) []byte {
	encoded, err := json.Marshal(msg)
	if err != nil {
		panic(fmt.Sprintf("LSP message encoding error: %s", err))
	}

	var buf bytes.Buffer
	encodedHeaders := headers.Encode(buildHeaders(len(encoded)))
	buf.Write(encodedHeaders)

	return buf.Bytes()
}

func decodeMessageBase(content []byte) (string, []byte, error) {
	var message types.MessageWithMethod
	err := json.Unmarshal(content, &message)
	if err != nil {
		return "", nil, fmt.Errorf("message content decoding error: %w", err)
	}

	return message.Method, content, nil
}
