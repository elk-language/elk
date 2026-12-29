package ast

import (
	"fmt"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/indent"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
)

// Represents a `go` expression eg. `go foo()`, `go; foo(); end`
type GoExpressionNode struct {
	TypedNodeBase
	HasDefer bool
	Body     []StatementNode
}

func (n *GoExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &GoExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				HasDefer:      n.HasDefer,
				Body:          SpliceSlice(n.Body, loc, args, newFlags),
			}
		},
	)
}

func (n *GoExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::GoExpressionNode", env)
}

func (n *GoExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, stmt := range n.Body {
		if stmt.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *GoExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	body, err := traverseMapSlice(n.Body, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewGoExpressionNode(n.loc, body)

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *GoExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*GoExpressionNode)
	if !ok {
		return false
	}

	if len(n.Body) != len(o.Body) {
		return false
	}

	for i, stmt := range n.Body {
		if !stmt.Equal(value.Ref(o.Body[i])) {
			return false
		}
	}

	return n.loc.Equal(o.loc)
}

func (n *GoExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*GoExpressionNode)
	if !ok {
		return false
	}

	if len(n.Body) != len(o.Body) {
		return false
	}

	for i, stmt := range n.Body {
		if !stmt.LaxEqual(value.Ref(o.Body[i])) {
			return false
		}
	}

	return true
}

// Return a string representation of the node.
func (n *GoExpressionNode) String() string {
	var buff strings.Builder

	if len(n.Body) == 1 {
		buff.WriteString("go ")

		then := n.Body[0]
		parens := ExpressionPrecedence(n) > StatementPrecedence(then)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(then.String())
		if parens {
			buff.WriteRune(')')
		}
	} else {
		buff.WriteString("go\n")
		for _, stmt := range n.Body {
			indent.IndentString(&buff, stmt.String(), 1)
			buff.WriteString("\n")
		}
		buff.WriteString("end")
	}

	return buff.String()
}

func (*GoExpressionNode) IsStatic() bool {
	return false
}

// Create a new `go` expression node eg. `go foo()`, `go; foo(); end`
func NewGoExpressionNode(loc *position.Location, body []StatementNode) *GoExpressionNode {
	return &GoExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Body:          body,
	}
}

func (*GoExpressionNode) Class() *value.Class {
	return value.GoExpressionNodeClass
}

func (*GoExpressionNode) DirectClass() *value.Class {
	return value.GoExpressionNodeClass
}

func (n *GoExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::GoExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  body: %[")
	if len(n.Body) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Body {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString("\n}")

	return buff.String()
}

func (n *GoExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *GoExpressionNode) Error() string {
	return n.Inspect()
}
