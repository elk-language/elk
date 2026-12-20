package lsp

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"fmt"
	"strconv"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lsp/headers"
	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) writeMessage(out *bufio.Writer, msg schema.Type) {
	switch msg := msg.(type) {
	case schema.RequestMessageInterface:
		l.logger.Info("writing LSP message", "kind", "request", "method", msg.GetMethod(), "id", msg.GetID())
	case schema.ResponseMessageInterface:
		var idString string
		id := msg.GetID()
		if id != nil {
			idString = id.String()
		}
		l.logger.Info("writing LSP message", "kind", "response", "id", idString)
	case schema.NotificationMessageInterface:
		l.logger.Info("writing LSP message", "kind", "notification", "method", msg.GetMethod())
	default:
		l.logger.Info("writing LSP message")
	}

	msgBytes := encodeMessage(msg)
	_, err := out.Write(msgBytes)
	if err != nil {
		l.logger.Error("LSP message write error", "err", err)
	}
	err = out.Flush()
	if err != nil {
		l.logger.Error("LSP message flush error", "err", err)
	}
}

const contentType = "application/vscode-jsonrpc; charset=utf-8"

func buildHeaders(contentLength int) *headers.Headers {
	return headers.New(
		ds.MakePair("Content-Type", contentType),
		ds.MakePair("Content-Length", strconv.Itoa(contentLength)),
	)
}

func encodeMessage(msg schema.Type) []byte {
	encodedBody, err := json.Marshal(msg)
	if err != nil {
		panic(fmt.Sprintf("LSP message encoding error: %s", err))
	}

	var buf bytes.Buffer
	encodedHeaders := headers.Encode(buildHeaders(len(encodedBody)))
	buf.Write(encodedHeaders)
	buf.Write(encodedBody)

	return buf.Bytes()
}
