package ast

import (
	"fmt"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
)

// Char literal eg. `a`
type CharLiteralNode struct {
	TypedNodeBase
	Value rune // value of the string literal
}

func (n *CharLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &CharLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value,
			}
		},
	)
}

func (n *CharLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::CharLiteralNode", env)
}

func (n *CharLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *CharLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewCharLiteralNode(n.loc, n.Value)

	return fn(newNode, parent)
}

func (n *CharLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*CharLiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value && n.loc.Equal(o.loc)
}

func (n *CharLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*CharLiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value
}

func (n *CharLiteralNode) String() string {
	return value.Char(n.Value).Inspect()
}

func (*CharLiteralNode) IsStatic() bool {
	return true
}

func (*CharLiteralNode) Class() *value.Class {
	return value.CharLiteralNodeClass
}

func (*CharLiteralNode) DirectClass() *value.Class {
	return value.CharLiteralNodeClass
}

func (n *CharLiteralNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::CharLiteralNode{location: %s, value: %s}",
		(*value.Location)(n.loc).Inspect(),
		value.Char(n.Value).Inspect(),
	)
}

func (n *CharLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *CharLiteralNode) Error() string {
	return n.Inspect()
}

// Create a new char literal node eg. `c"a"`
func NewCharLiteralNode(loc *position.Location, val rune) *CharLiteralNode {
	return &CharLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}

// Raw Char literal eg. r`a`
type RawCharLiteralNode struct {
	TypedNodeBase
	Value rune // value of the char literal
}

func (n *RawCharLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &RawCharLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value,
			}
		},
	)
}

func (n *RawCharLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::RawCharLiteralNode", env)
}

func (n *RawCharLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *RawCharLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewRawCharLiteralNode(n.loc, n.Value)

	return fn(newNode, parent)
}

func (n *RawCharLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RawCharLiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value &&
		n.loc.Equal(o.loc)
}

func (n *RawCharLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RawCharLiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value
}

func (n *RawCharLiteralNode) String() string {
	return "r" + value.Char(n.Value).Inspect()
}

func (*RawCharLiteralNode) IsStatic() bool {
	return true
}

func (*RawCharLiteralNode) Class() *value.Class {
	return value.RawCharLiteralNodeClass
}

func (*RawCharLiteralNode) DirectClass() *value.Class {
	return value.RawCharLiteralNodeClass
}

func (n *RawCharLiteralNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::RawCharLiteralNode{location: %s, value: %s}",
		(*value.Location)(n.loc).Inspect(),
		value.Char(n.Value).Inspect(),
	)
}

func (n *RawCharLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *RawCharLiteralNode) Error() string {
	return n.Inspect()
}

// Create a new raw char literal node eg. r`a`
func NewRawCharLiteralNode(loc *position.Location, val rune) *RawCharLiteralNode {
	return &RawCharLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}
