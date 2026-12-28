package lsp

import (
	"testing"

	"github.com/elk-language/elk/parser"
	"github.com/elk-language/elk/parser/ast"
)

func TestNarrowestNodeAtOffsetIfKeyword(t *testing.T) {
	src := "foo\nif true\n  1\nend\n"
	node := parser.Parse("main.elk", src)

	iOffset := 4 // first character of `if`
	fOffset := 5 // second character of `if`

	iNode := narrowestNodeAtOffset(node, iOffset)
	if _, ok := iNode.(*ast.IfExpressionNode); !ok {
		t.Fatalf("hover on `i` of `if` selected %T, want *ast.IfExpressionNode", iNode)
	}

	fNode := narrowestNodeAtOffset(node, fOffset)
	if _, ok := fNode.(*ast.IfExpressionNode); !ok {
		t.Fatalf("hover on `f` of `if` selected %T, want *ast.IfExpressionNode", fNode)
	}
}
