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

// Represents a double splat expression eg. `**foo`
type DoubleSplatExpressionNode struct {
	TypedNodeBase
	Value ExpressionNode
}

func (n *DoubleSplatExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &DoubleSplatExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value.splice(loc, args, newFlags).(ExpressionNode),
			}
		},
	)
}

func (n *DoubleSplatExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::DoubleSplatExpressionNode", env)
}

func (n *DoubleSplatExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *DoubleSplatExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewDoubleSplatExpressionNode(n.loc, val.(ExpressionNode))

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *DoubleSplatExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*DoubleSplatExpressionNode)
	if !ok {
		return false
	}

	return n.Value.Equal(value.Ref(o.Value)) &&
		n.loc.Equal(o.loc)
}

func (n *DoubleSplatExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*DoubleSplatExpressionNode)
	if !ok {
		return false
	}

	return n.Value.LaxEqual(value.Ref(o.Value))
}

// Return a string representation of the node.
func (n *DoubleSplatExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("**")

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

func (*DoubleSplatExpressionNode) IsStatic() bool {
	return false
}

func (*DoubleSplatExpressionNode) Class() *value.Class {
	return value.DoubleSplatExpressionNodeClass
}

func (*DoubleSplatExpressionNode) DirectClass() *value.Class {
	return value.DoubleSplatExpressionNodeClass
}

func (n *DoubleSplatExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::DoubleSplatExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *DoubleSplatExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *DoubleSplatExpressionNode) Error() string {
	return n.Inspect()
}

// Create a double splat expression node eg. `**foo`
func NewDoubleSplatExpressionNode(loc *position.Location, val ExpressionNode) *DoubleSplatExpressionNode {
	return &DoubleSplatExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}

// Represents a splat expression eg. `*foo`
type SplatExpressionNode struct {
	TypedNodeBase
	Value ExpressionNode
}

func (n *SplatExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &SplatExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value.splice(loc, args, newFlags).(ExpressionNode),
			}
		},
	)
}

func (n *SplatExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SplatExpressionNode", env)
}

func (n *SplatExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *SplatExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewSplatExpressionNode(n.loc, val.(ExpressionNode))

	return fn(newNode, parent)
}

func (n *SplatExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SplatExpressionNode)
	if !ok {
		return false
	}

	return n.Value.Equal(value.Ref(o.Value)) &&
		n.loc.Equal(o.loc)
}

func (n *SplatExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SplatExpressionNode)
	if !ok {
		return false
	}

	return n.Value.LaxEqual(value.Ref(o.Value))
}

func (n *SplatExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteRune('*')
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

func (*SplatExpressionNode) IsStatic() bool {
	return false
}

func (*SplatExpressionNode) Class() *value.Class {
	return value.SplatExpressionNodeClass
}

func (*SplatExpressionNode) DirectClass() *value.Class {
	return value.SplatExpressionNodeClass
}

func (n *SplatExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SplatExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *SplatExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SplatExpressionNode) Error() string {
	return n.Inspect()
}

// Create a splat expression node eg. `*foo`
func NewSplatExpressionNode(loc *position.Location, val ExpressionNode) *SplatExpressionNode {
	return &SplatExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}
