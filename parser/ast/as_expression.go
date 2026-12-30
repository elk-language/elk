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

// Represents an as type downcast eg. `foo as String`
type AsExpressionNode struct {
	TypedNodeBase
	Value       ExpressionNode
	RuntimeType ComplexConstantNode
}

func (n *AsExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &AsExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value.splice(loc, args, newFlags).(ExpressionNode),
				RuntimeType:   n.RuntimeType.splice(loc, args, newFlags).(ComplexConstantNode),
			}
		},
	)
}

func (n *AsExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::AsExpressionNode", env)
}

func (n *AsExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Value.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}
	if n.RuntimeType.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *AsExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	runtimeType, err := n.RuntimeType.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewAsExpressionNode(n.loc, val.(ExpressionNode), runtimeType.(ComplexConstantNode))

	return fn(newNode, parent)
}

func (*AsExpressionNode) IsStatic() bool {
	return false
}

func (*AsExpressionNode) Class() *value.Class {
	return value.PublicIdentifierNodeClass
}

func (*AsExpressionNode) DirectClass() *value.Class {
	return value.PublicIdentifierNodeClass
}

func (n *AsExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*AsExpressionNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Value.Equal(value.Ref(o.Value)) &&
		n.RuntimeType.Equal(value.Ref(o.RuntimeType))
}

func (n *AsExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*AsExpressionNode)
	if !ok {
		return false
	}

	return n.Value.LaxEqual(value.Ref(o.Value)) &&
		n.RuntimeType.LaxEqual(value.Ref(o.RuntimeType))
}

func (n *AsExpressionNode) String() string {
	var buff strings.Builder

	parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Value)
	if parens {
		buff.WriteRune('(')
	}
	buff.WriteString(n.Value.String())
	if parens {
		buff.WriteRune(')')
	}

	buff.WriteString(" as ")

	buff.WriteString(n.RuntimeType.String())

	return buff.String()
}

func (n *AsExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::AsExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString(",\n  runtime_type: ")
	indent.IndentStringFromSecondLine(&buff, n.RuntimeType.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *AsExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *AsExpressionNode) Error() string {
	return n.Inspect()
}

// Create a new private constant node eg. `_Foo`.
func NewAsExpressionNode(loc *position.Location, val ExpressionNode, runtimeType ComplexConstantNode) *AsExpressionNode {
	return &AsExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
		RuntimeType:   runtimeType,
	}
}
