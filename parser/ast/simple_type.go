package ast

import (
	"fmt"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
)

// `bool` literal.
type BoolLiteralNode struct {
	NodeBase
}

func (n *BoolLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &BoolLiteralNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
			}
		},
	)
}

func (n *BoolLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::BoolLiteralNode", env)
}

func (n *BoolLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *BoolLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewBoolLiteralNode(n.loc)

	return fn(newNode, parent)
}

func (n *BoolLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BoolLiteralNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc)
}

func (n *BoolLiteralNode) LaxEqual(other value.Value) bool {
	_, ok := other.SafeAsReference().(*BoolLiteralNode)
	if !ok {
		return false
	}

	return true
}

func (n *BoolLiteralNode) String() string {
	return "bool"
}

func (*BoolLiteralNode) IsStatic() bool {
	return true
}

func (*BoolLiteralNode) Type(globalEnv *types.GlobalEnvironment) types.Type {
	return types.Bool{}
}

func (*BoolLiteralNode) Class() *value.Class {
	return value.BoolLiteralNodeClass
}

func (*BoolLiteralNode) DirectClass() *value.Class {
	return value.BoolLiteralNodeClass
}

func (n *BoolLiteralNode) Inspect() string {
	return fmt.Sprintf("Std::Elk::AST::BoolLiteralNode{location: %s}", (*value.Location)(n.loc).Inspect())
}

func (n *BoolLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *BoolLiteralNode) Error() string {
	return n.Inspect()
}

// Create a new `bool` literal node.
func NewBoolLiteralNode(loc *position.Location) *BoolLiteralNode {
	return &BoolLiteralNode{
		NodeBase: NodeBase{loc: loc},
	}
}

// `void` type.
type VoidTypeNode struct {
	NodeBase
}

func (n *VoidTypeNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &VoidTypeNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
			}
		},
	)
}

func (n *VoidTypeNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::VoidTypeNode", env)
}

func (n *VoidTypeNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *VoidTypeNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewVoidTypeNode(n.loc)

	return fn(newNode, parent)
}

func (n *VoidTypeNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*VoidTypeNode)
	if !ok {
		return false
	}
	return n.loc.Equal(o.loc)
}

func (n *VoidTypeNode) LaxEqual(other value.Value) bool {
	_, ok := other.SafeAsReference().(*VoidTypeNode)
	if !ok {
		return false
	}
	return true
}

func (n *VoidTypeNode) String() string {
	return "void"
}

func (*VoidTypeNode) IsStatic() bool {
	return true
}

func (*VoidTypeNode) Class() *value.Class {
	return value.VoidTypeNodeClass
}

func (*VoidTypeNode) DirectClass() *value.Class {
	return value.VoidTypeNodeClass
}

func (n *VoidTypeNode) Inspect() string {
	return fmt.Sprintf("Std::Elk::AST::VoidTypeNode{location: %s}", (*value.Location)(n.loc).Inspect())
}

func (n *VoidTypeNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *VoidTypeNode) Error() string {
	return n.Inspect()
}

// Create a new `void` type node.
func NewVoidTypeNode(loc *position.Location) *VoidTypeNode {
	return &VoidTypeNode{
		NodeBase: NodeBase{loc: loc},
	}
}

// `never` type.
type NeverTypeNode struct {
	NodeBase
}

func (n *NeverTypeNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &NeverTypeNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
			}
		},
	)
}

func (n *NeverTypeNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::NeverTypeNode", env)
}

func (n *NeverTypeNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *NeverTypeNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewNeverTypeNode(n.loc)

	return fn(newNode, parent)
}

func (n *NeverTypeNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*NeverTypeNode)
	if !ok {
		return false
	}
	return n.loc.Equal(o.loc)
}

func (n *NeverTypeNode) LaxEqual(other value.Value) bool {
	_, ok := other.SafeAsReference().(*NeverTypeNode)
	if !ok {
		return false
	}
	return true
}

func (n *NeverTypeNode) String() string {
	return "never"
}

func (*NeverTypeNode) IsStatic() bool {
	return true
}

func (*NeverTypeNode) Type(globalEnv *types.GlobalEnvironment) types.Type {
	return types.Never{}
}

func (*NeverTypeNode) Class() *value.Class {
	return value.VoidTypeNodeClass
}

func (*NeverTypeNode) DirectClass() *value.Class {
	return value.VoidTypeNodeClass
}

func (n *NeverTypeNode) Inspect() string {
	return fmt.Sprintf("Std::Elk::AST::NeverTypeNode{location: %s}", (*value.Location)(n.loc).Inspect())
}

func (n *NeverTypeNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *NeverTypeNode) Error() string {
	return n.Inspect()
}

// Create a new `never` type node.
func NewNeverTypeNode(loc *position.Location) *NeverTypeNode {
	return &NeverTypeNode{
		NodeBase: NodeBase{loc: loc},
	}
}

// `any` type.
type AnyTypeNode struct {
	NodeBase
}

func (n *AnyTypeNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &AnyTypeNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
			}
		},
	)
}

func (n *AnyTypeNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::AnyTypeNode", env)
}

func (n *AnyTypeNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *AnyTypeNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewAnyTypeNode(n.loc)

	return fn(newNode, parent)
}

func (n *AnyTypeNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*AnyTypeNode)
	if !ok {
		return false
	}
	return n.loc.Equal(o.loc)
}

func (n *AnyTypeNode) LaxEqual(other value.Value) bool {
	_, ok := other.SafeAsReference().(*AnyTypeNode)
	if !ok {
		return false
	}
	return true
}

func (n *AnyTypeNode) String() string {
	return "any"
}

func (*AnyTypeNode) IsStatic() bool {
	return true
}

func (*AnyTypeNode) Type(globalEnv *types.GlobalEnvironment) types.Type {
	return types.Any{}
}

func (*AnyTypeNode) Class() *value.Class {
	return value.AnyTypeNodeClass
}

func (*AnyTypeNode) DirectClass() *value.Class {
	return value.AnyTypeNodeClass
}

func (n *AnyTypeNode) Inspect() string {
	return fmt.Sprintf("Std::Elk::AST::AnyTypeNode{location: %s}", (*value.Location)(n.loc).Inspect())
}

func (n *AnyTypeNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *AnyTypeNode) Error() string {
	return n.Inspect()
}

// Create a new `any` type node.
func NewAnyTypeNode(loc *position.Location) *AnyTypeNode {
	return &AnyTypeNode{
		NodeBase: NodeBase{loc: loc},
	}
}
