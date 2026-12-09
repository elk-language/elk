package lsp

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lsp/headers"
)

func TestServeReadsMessages(t *testing.T) {
	first := []byte(`{"jsonrpc":"2.0","method":"initialized"}`)
	second := []byte(`{"jsonrpc":"2.0","id":"1","method":"initialize"}`)
	var input bytes.Buffer
	input.Write(frame(first))
	input.Write(frame(second))

	var output bytes.Buffer

	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(t.Context())
	server := newLSP(
		slog.New(slog.NewTextHandler(&logs, nil)),
		ctx,
		cancel,
	)
	server.run(bufio.NewReader(&input), bufio.NewWriter(&output))

	text := logs.String()
	for _, method := range []string{"initialized", "initialize"} {
		if !strings.Contains(text, method) {
			t.Errorf("log missing %s:\n%s", method, text)
		}
	}
}

func TestReadMessageRequiresContentLength(t *testing.T) {
	var raw bytes.Buffer
	raw.WriteString("Content-Type: application/vscode-jsonrpc; charset=utf-8\r\n")
	raw.WriteString("\r\n")
	raw.WriteString(`{}`)

	_, err := readMessage(bufio.NewReader(&raw))
	if err == nil {
		t.Fatal("expected an error")
	}
}

func frame(body []byte) []byte {
	headerBytes := headers.Encode(headers.New(
		ds.MakePair("Content-Type", contentType),
		ds.MakePair("Content-Length", fmt.Sprint(len(body))),
	))
	return append(headerBytes, body...)
}
