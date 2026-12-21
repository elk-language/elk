package lsp

import (
	"testing"

	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/position"
)

func TestSpanToLSPIncludesLastCharacter(t *testing.T) {
	l := &lsp{positionEncoding: schema.PositionEncodingKindEnum.UTF16}
	file := NewFile("dupa.elk", []byte("const Dupa = 5\nDupa + 5u64\n"), nil)

	// "Dupa" on line 2 starts at byte 15 and ends at byte 18.
	span := position.NewSpan(
		position.New(15, 2, 1),
		position.New(18, 2, 4),
	)

	rng := l.spanToLSP(span, file)
	if rng.Start.Line != 1 || rng.Start.Character != 0 {
		t.Fatalf("start = %d:%d, want 1:0", rng.Start.Line, rng.Start.Character)
	}
	if rng.End.Line != 1 || rng.End.Character != 4 {
		t.Fatalf("end = %d:%d, want 1:4", rng.End.Line, rng.End.Character)
	}
}

func TestSpanToLSPExclusiveEndAfterNewline(t *testing.T) {
	l := &lsp{positionEncoding: schema.PositionEncodingKindEnum.UTF16}
	file := NewFile("dupa.elk", []byte("ab\ncd\n"), nil)

	// Inclusive span covering "ab\n".
	span := position.NewSpan(
		position.New(0, 1, 1),
		position.New(2, 1, 3),
	)

	rng := l.spanToLSP(span, file)
	if rng.End.Line != 1 || rng.End.Character != 0 {
		t.Fatalf("end = %d:%d, want 1:0", rng.End.Line, rng.End.Character)
	}
}

func TestSpanToLSPUTF8MultibyteLastCharacter(t *testing.T) {
	l := &lsp{positionEncoding: schema.PositionEncodingKindEnum.UTF16}
	content := []byte("ąę")
	file := NewFile("dupa.elk", content, nil)

	// "ę" is two UTF-8 bytes starting at offset 2. Inclusive end is the last byte.
	span := position.NewSpan(
		position.New(2, 1, 2),
		position.New(3, 1, 2),
	)

	rng := l.spanToLSP(span, file)
	if rng.Start.Character != 1 {
		t.Fatalf("start character = %d, want 1", rng.Start.Character)
	}
	if rng.End.Character != 2 {
		t.Fatalf("end character = %d, want 2", rng.End.Character)
	}
}
