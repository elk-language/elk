package lsp

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"fmt"
	"strconv"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lsp/headers"
	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) write(msg types.Type) {
	l.writeChan <- msg
}

func (l *lsp) workWrite(out *bufio.Writer) {
	for msg := range l.writeChan {
		msgBytes := encodeMessage(msg)
		_, err := out.Write(msgBytes)
		if err != nil {
			l.logger.Error("LSP message write error", "err", err)
		}
	}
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
