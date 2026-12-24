package lsp

import (
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elk-language/elk/lsp/schema"
)

func newTestLSP(t *testing.T) *lsp {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	return newLSP(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		ctx,
		cancel,
	)
}

func closeNotification(t *testing.T, path string) *schema.ReceivedMessage {
	t.Helper()

	content, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didClose",
		"params": map[string]any{
			"textDocument": map[string]any{
				"uri": "file://" + filepath.ToSlash(path),
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	method := "textDocument/didClose"
	return schema.NewReceivedMessage(
		&schema.AbstractMessage{JSONRPC: "2.0", Method: &method},
		content,
	)
}

func lockMapWithin(t *testing.T, l *lsp, timeout time.Duration) {
	t.Helper()

	done := make(chan struct{})
	go func() {
		l.fileCache.Map.Lock()
		l.fileCache.Map.Unlock()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("file cache map stayed locked")
	}
}

func TestDidCloseDeletedFileUnlocksMap(t *testing.T) {
	l := newTestLSP(t)
	path := filepath.Join(t.TempDir(), "gone.elk")
	l.fileCache.Map.Set(path, NewFileWithVersion(path, []byte("x"), nil, 1))

	done := make(chan struct{})
	go func() {
		l.handleDocumentDidCloseNotification(closeNotification(t, path))
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("didClose deadlocked for a deleted file")
	}

	lockMapWithin(t, l, time.Second)
}

func TestDidCloseExistingFileUnlocksMap(t *testing.T) {
	l := newTestLSP(t)
	path := filepath.Join(t.TempDir(), "open.elk")
	if err := os.WriteFile(path, []byte("const A = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	l.fileCache.Map.Set(path, NewFileWithVersion(path, []byte("const A = 1\n"), nil, 1))

	l.handleDocumentDidCloseNotification(closeNotification(t, path))
	lockMapWithin(t, l, time.Second)

	file, ok := l.fileCache.Map.Get(path)
	if !ok {
		t.Fatal("closed file was removed from the cache")
	}
	if file.Version != -1 {
		t.Fatalf("closed file version = %d, want -1", file.Version)
	}
}

func TestHandleFileChangedOpenFileDoesNotHoldMap(t *testing.T) {
	l := newTestLSP(t)
	path := filepath.Join(t.TempDir(), "open.elk")
	l.fileCache.Map.Set(path, NewFileWithVersion(path, []byte("x"), nil, 3))

	l.handleFileChanged(path)
	lockMapWithin(t, l, time.Second)
}

func TestAddCheckTaskQueuesRecheck(t *testing.T) {
	l := newTestLSP(t)
	file := NewFile("a.elk", []byte("x"), nil)

	l.addCheckTask(&recheckFile{file: file, version: 1})

	select {
	case task := <-l.checkTasksChan:
		recheck, ok := task.(*recheckFile)
		if !ok {
			t.Fatalf("queued task type = %T, want *recheckFile", task)
		}
		if recheck.file != file || recheck.version != 1 {
			t.Fatalf("queued recheck file=%p version=%d, want file=%p version=1", recheck.file, recheck.version, file)
		}
	case <-time.After(time.Second):
		t.Fatal("addCheckTask did not queue a task")
	}
}
