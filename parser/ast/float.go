package ast

import (
	"fmt"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
)

// Float literal eg. `5.2`, `.5`, `45e20`
type FloatLiteralNode struct {
	TypedNodeBase
	Value string
}

func (n *FloatLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &FloatLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value,
			}
		},
	)
}

func (n *FloatLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::FloatLiteralNode", env)
}

func (n *FloatLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *FloatLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewFloatLiteralNode(n.loc, n.Value)

	return fn(newNode, parent)
}

func (n *FloatLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*FloatLiteralNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Value == o.Value
}

func (n *FloatLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*FloatLiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value
}

func (n *FloatLiteralNode) String() string {
	return n.Value
}

func (*FloatLiteralNode) IsStatic() bool {
	return true
}

func (*FloatLiteralNode) Class() *value.Class {
	return value.FloatLiteralNodeClass
}

func (*FloatLiteralNode) DirectClass() *value.Class {
	return value.FloatLiteralNodeClass
}

func (n *FloatLiteralNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::FloatLiteralNode{location: %s, value: %q}",
		(*value.Location)(n.loc).Inspect(),
		n.Value,
	)
}

func (n *FloatLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *FloatLiteralNode) Error() string {
	return n.Inspect()
}

// Create a new float literal node eg. `5.2`, `.5`, `45e20`
func NewFloatLiteralNode(loc *position.Location, val string) *FloatLiteralNode {
	return &FloatLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}

// BigFloat literal eg. `5.2bf`, `.5bf`, `45e20bf`
type BigFloatLiteralNode struct {
	TypedNodeBase
	Value string
}

func (n *BigFloatLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &BigFloatLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value,
			}
		},
	)
}

func (n *BigFloatLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::BigFloatLiteralNode", env)
}

func (n *BigFloatLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *BigFloatLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewBigFloatLiteralNode(n.loc, n.Value)

	return fn(newNode, parent)
}

func (n *BigFloatLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BigFloatLiteralNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Value == o.Value
}

func (n *BigFloatLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BigFloatLiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value
}

func (n *BigFloatLiteralNode) String() string {
	return fmt.Sprintf("%sbf", n.Value)
}

func (*BigFloatLiteralNode) IsStatic() bool {
	return true
}

func (*BigFloatLiteralNode) Class() *value.Class {
	return value.BigFloatLiteralNodeClass
}

func (*BigFloatLiteralNode) DirectClass() *value.Class {
	return value.BigFloatLiteralNodeClass
}

func (n *BigFloatLiteralNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::BigFloatLiteralNode{location: %s, value: %q}",
		(*value.Location)(n.loc).Inspect(),
		n.Value,
	)
}

func (n *BigFloatLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *BigFloatLiteralNode) Error() string {
	return n.Inspect()
}

// Create a new BigFloat literal node eg. `5.2bf`, `.5bf`, `45e20bf`
func NewBigFloatLiteralNode(loc *position.Location, val string) *BigFloatLiteralNode {
	return &BigFloatLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}

// Float64 literal eg. `5.2f64`, `.5f64`, `45e20f64`
type Float64LiteralNode struct {
	TypedNodeBase
	Value string
}

func (n *Float64LiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &Float64LiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value,
			}
		},
	)
}

func (n *Float64LiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::Float64LiteralNode", env)
}

func (n *Float64LiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *Float64LiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewFloat64LiteralNode(n.loc, n.Value)

	return fn(newNode, parent)
}

func (n *Float64LiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*Float64LiteralNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Value == o.Value
}

func (n *Float64LiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*Float64LiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value
}

func (n *Float64LiteralNode) String() string {
	return fmt.Sprintf("%sf64", n.Value)
}

func (*Float64LiteralNode) IsStatic() bool {
	return true
}

func (*Float64LiteralNode) Class() *value.Class {
	return value.Float64LiteralNodeClass
}

func (*Float64LiteralNode) DirectClass() *value.Class {
	return value.Float64LiteralNodeClass
}

func (n *Float64LiteralNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::Float64LiteralNode{location: %s, value: %q}",
		(*value.Location)(n.loc).Inspect(),
		n.Value,
	)
}

func (n *Float64LiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *Float64LiteralNode) Error() string {
	return n.Inspect()
}

// Create a new Float64 literal node eg. `5.2f64`, `.5f64`, `45e20f64`
func NewFloat64LiteralNode(loc *position.Location, val string) *Float64LiteralNode {
	return &Float64LiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}

// Float32 literal eg. `5.2f32`, `.5f32`, `45e20f32`
type Float32LiteralNode struct {
	TypedNodeBase
	Value string
}

func (n *Float32LiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &Float32LiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Value:         n.Value,
			}
		},
	)
}

func (n *Float32LiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::Float32LiteralNode", env)
}

func (n *Float32LiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *Float32LiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewFloat32LiteralNode(n.loc, n.Value)

	return fn(newNode, parent)
}

func (n *Float32LiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*Float32LiteralNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Value == o.Value
}

func (n *Float32LiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*Float32LiteralNode)
	if !ok {
		return false
	}

	return n.Value == o.Value
}

func (n *Float32LiteralNode) String() string {
	return fmt.Sprintf("%sf32", n.Value)
}

func (*Float32LiteralNode) IsStatic() bool {
	return true
}

func (*Float32LiteralNode) Class() *value.Class {
	return value.Float32LiteralNodeClass
}

func (*Float32LiteralNode) DirectClass() *value.Class {
	return value.Float32LiteralNodeClass
}

func (n *Float32LiteralNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::Float32LiteralNode{location: %s, value: %q}",
		(*value.Location)(n.loc).Inspect(),
		n.Value,
	)
}

func (n *Float32LiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *Float32LiteralNode) Error() string {
	return n.Inspect()
}

// Create a new Float32 literal node eg. `5.2f32`, `.5f32`, `45e20f32`
func NewFloat32LiteralNode(loc *position.Location, val string) *Float32LiteralNode {
	return &Float32LiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Value:         val,
	}
}
