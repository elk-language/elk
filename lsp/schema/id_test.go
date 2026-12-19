package schema

import (
	"encoding/json/v2"
	"testing"
)

func TestAbstractMessageNumericID(t *testing.T) {
	var msg AbstractMessage
	err := json.Unmarshal([]byte(`{"jsonrpc":"2.0","id":0,"method":"initialize"}`), &msg)
	if err != nil {
		t.Fatalf("decode numeric id: %v", err)
	}
	if msg.ID == nil {
		t.Fatal("expected request id")
	}
	if got := msg.ID.String(); got != "0" {
		t.Fatalf("id = %q, want 0", got)
	}
	if msg.Kind() != MessageKindEnum.Request {
		t.Fatalf("kind = %v, want request", msg.Kind())
	}
}

func TestAbstractMessageStringID(t *testing.T) {
	var msg AbstractMessage
	err := json.Unmarshal([]byte(`{"jsonrpc":"2.0","id":"abc","method":"shutdown"}`), &msg)
	if err != nil {
		t.Fatalf("decode string id: %v", err)
	}
	if msg.ID == nil || msg.ID.String() != "abc" {
		t.Fatalf("id = %#v, want abc", msg.ID)
	}
}

func TestInitializeRequestNumericID(t *testing.T) {
	var req InitializeRequest
	err := json.Unmarshal([]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), &req)
	if err != nil {
		t.Fatalf("decode initialize request: %v", err)
	}
	if req.ID.String() != "1" {
		t.Fatalf("id = %q, want 1", req.ID.String())
	}
}

func TestResponseEchoesNumericID(t *testing.T) {
	id := NewIntegerID(7)
	resp := ResponseMessage{
		JSONRPC: "2.0",
		ID:      &id,
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode marshaled response: %v", err)
	}
	num, ok := decoded["id"].(float64)
	if !ok {
		t.Fatalf("response id type = %T (%v), want number", decoded["id"], decoded["id"])
	}
	if num != 7 {
		t.Fatalf("response id = %v, want 7", num)
	}
}

func TestResponseEchoesStringID(t *testing.T) {
	id := NewStringID("req-1")
	resp := ResponseMessage{
		JSONRPC: "2.0",
		ID:      &id,
	}
	encoded, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode marshaled response: %v", err)
	}
	got, ok := decoded["id"].(string)
	if !ok || got != "req-1" {
		t.Fatalf("response id = %#v, want req-1", decoded["id"])
	}
}
