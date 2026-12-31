package lsp

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elk-language/elk"
	"github.com/elk-language/elk/env"
	_ "github.com/elk-language/elk/ext/std/test"
	"github.com/elk-language/elk/lsp/schema"
)

func init() {
	env.ELKPATH = filepath.Join(env.ELKPATH, "..")
}

const testFileSource = `describe "Date" ->
	should "return current date" ->
		d := Date.now
		assert! d <<: Date
		assert! d.to_string match %/^\d{4}-\d{2}-\d{2}$/
	end

	should "raise format error for leading space" ->
		assert_throws! Date.parse(" 7", "%-C") match FormatError
	end
end
`

func assertTestFileTypechecked(t *testing.T, l *lsp, path string) {
	t.Helper()

	for _, fileGroup := range l.snapshotFileGroups() {
		if fileGroup.files.Contains(path) {
			return
		}
	}
	t.Fatalf("test file %s was not typechecked", path)
}

func testFile(t *testing.T) (string, []byte) {
	t.Helper()

	path := filepath.Join(t.TempDir(), "sample.elk.test")
	content := []byte(testFileSource)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path, content
}

func startTestLSP(t *testing.T, root string) *lsp {
	t.Helper()

	elk.InitGlobalEnvironment()

	l := newTestLSP(t)
	l.rootURI = root
	l.state = lspStateInitialized

	go func() {
		for {
			select {
			case <-l.ctx.Done():
				return
			case <-l.tasksChan:
			}
		}
	}()
	go l.workCheckTasks()
	return l
}

func assertHoverOn(t *testing.T, l *lsp, path string, content []byte, needle string) {
	t.Helper()

	line, character := positionOf(t, content, needle)
	assertHoverReturns(t, l, path, line, character)
}

func positionOf(t *testing.T, content []byte, needle string) (int, int) {
	t.Helper()

	text := string(content)
	idx := strings.Index(text, needle)
	if idx < 0 {
		t.Fatalf("fixture missing %q", needle)
	}

	line := strings.Count(text[:idx], "\n")
	lastNewline := strings.LastIndex(text[:idx], "\n")
	return line, idx - lastNewline - 1
}

func assertHoverReturns(t *testing.T, l *lsp, path string, line, character int) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		defer close(done)
		l.handleTextDocumentHoverRequest(hoverMessage(t, path, line, character))
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("hover on %s at %d:%d hung", path, line, character)
	}
}

func hoverMessage(t *testing.T, path string, line, character int) *schema.ReceivedMessage {
	t.Helper()

	content, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "textDocument/hover",
		"params": map[string]any{
			"textDocument": map[string]any{
				"uri": "file://" + filepath.ToSlash(path),
			},
			"position": map[string]any{
				"line":      line,
				"character": character,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	method := "textDocument/hover"
	id := schema.NewIntegerID(1)
	return schema.NewReceivedMessage(
		&schema.AbstractMessage{JSONRPC: "2.0", Method: &method, ID: &id},
		content,
	)
}
