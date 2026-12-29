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

// Represents a `typeof` expression eg. `typeof foo()`
type TypeofExpressionNode struct {
	TypedNodeBase
	Value ExpressionNode
}

func (n *TypeofExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &TypeofExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value.splice(loc, args, newFlags).(ExpressionNode),
			}
		},
	)
}

func (n *TypeofExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::TypeofExpressionNode", env)
}

func (n *TypeofExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Value.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *TypeofExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewTypeofExpressionNode(n.loc, val.(ExpressionNode))

	return fn(newNode, parent)
}

func (n *TypeofExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*TypeofExpressionNode)
	if !ok {
		return false
	}

	return n.Value.Equal(value.Ref(o.Value)) &&
		n.loc.Equal(o.loc)
}

func (n *TypeofExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*TypeofExpressionNode)
	if !ok {
		return false
	}

	return n.Value.LaxEqual(value.Ref(o.Value))
}

func (n *TypeofExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("typeof ")
	parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Value)
	if parens {
		buff.WriteRune('(')
	}
	buff.WriteString(n.Value.String())
	if parens {
		buff.WriteRune(')')
	}

	return buff.String()
}

func (*TypeofExpressionNode) IsStatic() bool {
	return false
}

// Create a new `typeof` expression node eg. `typeof foo()`
func NewTypeofExpressionNode(loc *position.Location, val ExpressionNode) *TypeofExpressionNode {
	return &TypeofExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}

func (*TypeofExpressionNode) Class() *value.Class {
	return value.TypeofExpressionNodeClass
}

func (*TypeofExpressionNode) DirectClass() *value.Class {
	return value.TypeofExpressionNodeClass
}

func (n *TypeofExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::TypeofExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *TypeofExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *TypeofExpressionNode) Error() string {
	return n.Inspect()
}
