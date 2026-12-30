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

// Represents a `singleton` block expression eg.
//
//	singleton
//		def hello then println("awesome!")
//	end
type SingletonBlockExpressionNode struct {
	TypedNodeBase
	HasDefer bool
	Body     []StatementNode // do expression body
	Bytecode value.Method
}

func (n *SingletonBlockExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &SingletonBlockExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				HasDefer:      n.HasDefer,
				Body:          SpliceSlice(n.Body, loc, args, newFlags),
				Bytecode:      n.Bytecode,
			}
		},
	)
}

func (n *SingletonBlockExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SingletonBlockExpressionNode", env)
}

func (n *SingletonBlockExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *SingletonBlockExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	body, err := traverseMapSlice(n.Body, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewSingletonBlockExpressionNode(n.loc, body)

	return fn(newNode, parent)
}

func (n *SingletonBlockExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SingletonBlockExpressionNode)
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

func (n *SingletonBlockExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SingletonBlockExpressionNode)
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

func (n *SingletonBlockExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("singleton\n")

	for _, stmt := range n.Body {
		indent.IndentString(&buff, stmt.String(), 1)
		buff.WriteString("\n")
	}

	buff.WriteString("end")

	return buff.String()
}

func (*SingletonBlockExpressionNode) SkipTypechecking() bool {
	return false
}

func (*SingletonBlockExpressionNode) IsStatic() bool {
	return false
}

func (*SingletonBlockExpressionNode) Class() *value.Class {
	return value.DoExpressionNodeClass
}

func (*SingletonBlockExpressionNode) DirectClass() *value.Class {
	return value.DoExpressionNodeClass
}

func (n *SingletonBlockExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SingletonBlockExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *SingletonBlockExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SingletonBlockExpressionNode) Error() string {
	return n.Inspect()
}

// Create a new `singleton` block expression node eg.
//
//	singleton
//		def hello then println("awesome!")
//	end
func NewSingletonBlockExpressionNode(loc *position.Location, body []StatementNode) *SingletonBlockExpressionNode {
	return &SingletonBlockExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Body:          body,
	}
}
