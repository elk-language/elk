package headers

import (
	"bytes"
	"fmt"
	"testing"
)

func TestParseHeaderBlock(t *testing.T) {
	body := []byte(`{"jsonrpc":"2.0","method":"initialized"}`)
	var raw bytes.Buffer
	fmt.Fprintf(&raw, "Content-Length: %d\r\n", len(body))
	fmt.Fprintf(&raw, "Content-Type: application/vscode-jsonrpc; charset=utf-8\r\n")
	fmt.Fprintf(&raw, "X-Trace: bar:baz\r\n")
	raw.WriteString("\r\n")
	raw.Write(body)

	got, err := ParseWithSource(raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	checks := []struct {
		key  string
		want string
	}{
		{"Content-Length", fmt.Sprint(len(body))},
		{"Content-Type", "application/vscode-jsonrpc; charset=utf-8"},
		{"X-Trace", "bar:baz"},
	}
	for _, check := range checks {
		val, ok := got.GetOk(check.key)
		if !ok {
			t.Errorf("%#v\n", got)
			t.Errorf("missing header %s", check.key)
			continue
		}
		if val != check.want {
			t.Errorf("%s = %q, want %q", check.key, val, check.want)
		}
	}
}
