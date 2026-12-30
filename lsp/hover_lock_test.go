package lsp

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
)

func TestFileGroupReaderDoesNotDeadlockWithGetASTParse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.elk")
	if err := os.WriteFile(path, []byte("const A = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	l := newTestLSP(t)
	fg := newFileGroup(path, fileGroupKindSingleton)
	cache := NewASTCache(l.fileCache, fg)
	fg.astCache = cache

	fg.lock()

	parseDone := make(chan struct{})
	go func() {
		_, _, err := cache.GetASTParse(path)
		if err != nil {
			t.Errorf("GetASTParse: %v", err)
		}
		close(parseDone)
	}()

	time.Sleep(50 * time.Millisecond)
	select {
	case <-parseDone:
		t.Fatal("GetASTParse finished while the file group was locked")
	default:
	}

	got := make(chan struct{})
	go func() {
		_, _ = cache.Map.Get(path)
		close(got)
	}()

	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("AST cache lock stayed held while GetASTParse waited for the file group")
	}

	fg.unlock()

	select {
	case <-parseDone:
	case <-time.After(2 * time.Second):
		t.Fatal("GetASTParse hung")
	}
}

func TestHoverOnOpenTestFileReturns(t *testing.T) {
	path, content := testFile(t)
	l := startTestLSP(t, filepath.Dir(path))

	l.initTypecheck()
	l.handleDocumentDidOpenNotification(didOpenMessage(t, path, string(content), 1))

	file, ok := l.fileCache.Map.Get(path)
	if !ok {
		t.Fatal("opened test file missing from cache")
	}
	l.recheckFile(file, 1)

	assertNoLocationCycles(t, l, path)
	assertHoverReturns(t, l, path, 4, 4)
	assertHoverReturns(t, l, path, 439, 6)
}

func TestHoverDuringTestFileTypecheckReturns(t *testing.T) {
	path, content := testFile(t)
	l := startTestLSP(t, filepath.Dir(path))

	var wg sync.WaitGroup
	wg.Go(l.initTypecheck)
	l.handleDocumentDidOpenNotification(didOpenMessage(t, path, string(content), 1))

	assertHoverReturns(t, l, path, 4, 4)
	wg.Wait()
	assertHoverReturns(t, l, path, 439, 6)
}

func testFile(t *testing.T) (string, []byte) {
	t.Helper()

	path, err := filepath.Abs(filepath.Join("..", "..", "test", "dupa.elk.test"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, content
}

func startTestLSP(t *testing.T, root string) *lsp {
	t.Helper()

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

func assertNoLocationCycles(t *testing.T, l *lsp, path string) {
	t.Helper()

	for _, fileGroup := range l.snapshotFileGroups() {
		node, ok := fileGroup.astCache.Map.Get(path)
		if !ok || node == nil {
			continue
		}
		ast.Traverse(node, func(n, _ ast.Node) ast.TraverseOption {
			loc := n.Location()
			if loc != nil && locationHasCycle(loc) {
				t.Fatalf("location cycle in %s at %s", path, loc.String())
			}
			return ast.TraverseContinue
		}, nil)
	}
}

func locationHasCycle(loc *position.Location) bool {
	seen := make(map[*position.Location]struct{})
	for loc != nil {
		if _, ok := seen[loc]; ok {
			return true
		}
		seen[loc] = struct{}{}
		loc = loc.Parent
	}
	return false
}

func didOpenMessage(t *testing.T, path, text string, version int) *schema.ReceivedMessage {
	t.Helper()

	content, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{
				"uri":        "file://" + filepath.ToSlash(path),
				"languageId": "elk",
				"version":    version,
				"text":       text,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	method := "textDocument/didOpen"
	return schema.NewReceivedMessage(
		&schema.AbstractMessage{JSONRPC: "2.0", Method: &method},
		content,
	)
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
