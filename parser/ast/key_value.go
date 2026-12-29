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

// Represents a key value expression eg. `foo => bar`
type KeyValueExpressionNode struct {
	TypedNodeBase
	Key    ExpressionNode
	Value  ExpressionNode
	static static
}

func (n *KeyValueExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			key := n.Key.splice(loc, args, newFlags).(ExpressionNode)
			val := n.Value.splice(loc, args, newFlags).(ExpressionNode)

			return &KeyValueExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Key:           key,
				Value:         val,
			}
		},
	)
}

func (n *KeyValueExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::KeyValueExpressionNode", env)
}

func (n *KeyValueExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Key.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	if n.Value.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *KeyValueExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	key, err := n.Key.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewKeyValueExpressionNode(n.loc, key.(ExpressionNode), val.(ExpressionNode))

	return fn(newNode, parent)
}

func (n *KeyValueExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*KeyValueExpressionNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Key.Equal(value.Ref(o.Key)) &&
		n.Value.Equal(value.Ref(o.Value))
}

func (n *KeyValueExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*KeyValueExpressionNode)
	if !ok {
		return false
	}

	return n.Key.LaxEqual(value.Ref(o.Key)) &&
		n.Value.LaxEqual(value.Ref(o.Value))
}

func (n *KeyValueExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString(n.Key.String())
	buff.WriteString(" => ")
	buff.WriteString(n.Value.String())

	return buff.String()
}

func (k *KeyValueExpressionNode) IsStatic() bool {
	if k.static == staticUnset {
		if areExpressionsStatic(k.Key, k.Value) {
			k.static = staticTrue
		} else {
			k.static = staticFalse
		}
	}
	return k.static == staticTrue
}

// Create a key value expression node eg. `foo => bar`
func NewKeyValueExpressionNode(loc *position.Location, key, val ExpressionNode) *KeyValueExpressionNode {
	return &KeyValueExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Key:           key,
		Value:         val,
	}
}

func (*KeyValueExpressionNode) Class() *value.Class {
	return value.KeyValueExpressionNodeClass
}

func (*KeyValueExpressionNode) DirectClass() *value.Class {
	return value.KeyValueExpressionNodeClass
}

func (n *KeyValueExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::KeyValueExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  key: ")
	indent.IndentStringFromSecondLine(&buff, n.Key.Inspect(), 1)

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *KeyValueExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *KeyValueExpressionNode) Error() string {
	return n.Inspect()
}

// Represents a symbol value expression eg. `foo: bar`
type SymbolKeyValueExpressionNode struct {
	NodeBase
	Key   IdentifierNode
	Value ExpressionNode
}

func (n *SymbolKeyValueExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &SymbolKeyValueExpressionNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Key:      n.Key.splice(loc, args, newFlags).(IdentifierNode),
				Value:    n.Value.splice(loc, args, newFlags).(ExpressionNode),
			}
		},
	)
}

func (n *SymbolKeyValueExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SymbolKeyValueExpressionNode", env)
}

func (n *SymbolKeyValueExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *SymbolKeyValueExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewSymbolKeyValueExpressionNode(n.loc, n.Key, val.(ExpressionNode))

	return fn(newNode, parent)
}

func (n *SymbolKeyValueExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolKeyValueExpressionNode)
	if !ok {
		return false
	}

	return n.Key != o.Key &&
		n.Value.Equal(value.Ref(o.Value)) &&
		n.loc.Equal(o.loc)
}

func (n *SymbolKeyValueExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolKeyValueExpressionNode)
	if !ok {
		return false
	}

	return n.Key != o.Key &&
		n.Value.LaxEqual(value.Ref(o.Value))
}

func (n *SymbolKeyValueExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString(n.Key.String())
	buff.WriteString(": ")
	buff.WriteString(n.Value.String())

	return buff.String()
}

func (s *SymbolKeyValueExpressionNode) IsStatic() bool {
	return s.Value.IsStatic()
}

// Create a symbol key value node eg. `foo: bar`
func NewSymbolKeyValueExpressionNode(loc *position.Location, key IdentifierNode, val ExpressionNode) *SymbolKeyValueExpressionNode {
	return &SymbolKeyValueExpressionNode{
		NodeBase: NodeBase{loc: loc},
		Key:      key,
		Value:    val,
	}
}

func (*SymbolKeyValueExpressionNode) Class() *value.Class {
	return value.SymbolKeyValueExpressionNodeClass
}

func (*SymbolKeyValueExpressionNode) DirectClass() *value.Class {
	return value.SymbolKeyValueExpressionNodeClass
}

func (n *SymbolKeyValueExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SymbolKeyValueExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  key: ")
	indent.IndentStringFromSecondLine(&buff, n.Key.Inspect(), 1)

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *SymbolKeyValueExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SymbolKeyValueExpressionNode) Error() string {
	return n.Inspect()
}

// Represents a symbol value pattern eg. `foo: bar`
type SymbolKeyValuePatternNode struct {
	NodeBase
	Key   IdentifierNode
	Value PatternNode
}

func (n *SymbolKeyValuePatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &SymbolKeyValuePatternNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Key:      n.Key.splice(loc, args, newFlags).(IdentifierNode),
				Value:    n.Value.splice(loc, args, newFlags).(PatternNode),
			}
		},
	)
}

func (n *SymbolKeyValuePatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SymbolKeyValuePatternNode", env)
}

func (n *SymbolKeyValuePatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Key.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	if n.Value.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *SymbolKeyValuePatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	key, err := n.Key.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewSymbolKeyValuePatternNode(n.loc, key.(IdentifierNode), val.(PatternNode))

	return fn(newNode, parent)
}

func (n *SymbolKeyValuePatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolKeyValuePatternNode)
	if !ok {
		return false
	}

	return n.Key.Equal(o.Key.ToValue()) &&
		n.Value.Equal(value.Ref(o.Value)) &&
		n.loc.Equal(o.loc)
}

func (n *SymbolKeyValuePatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolKeyValuePatternNode)
	if !ok {
		return false
	}

	return n.Key.LaxEqual(o.Key.ToValue()) &&
		n.Value.LaxEqual(value.Ref(o.Value))
}

func (n *SymbolKeyValuePatternNode) String() string {
	var buff strings.Builder

	buff.WriteString(n.Key.String())
	buff.WriteString(": ")
	buff.WriteString(n.Value.String())

	return buff.String()
}

func (s *SymbolKeyValuePatternNode) IsStatic() bool {
	return false
}

func (*SymbolKeyValuePatternNode) Class() *value.Class {
	return value.SymbolKeyValuePatternNodeClass
}

func (*SymbolKeyValuePatternNode) DirectClass() *value.Class {
	return value.SymbolKeyValuePatternNodeClass
}

func (n *SymbolKeyValuePatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SymbolKeyValuePatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  key: ")
	indent.IndentStringFromSecondLine(&buff, n.Key.Inspect(), 1)

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *SymbolKeyValuePatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SymbolKeyValuePatternNode) Error() string {
	return n.Inspect()
}

// Create a symbol key value node eg. `foo: bar`
func NewSymbolKeyValuePatternNode(loc *position.Location, key IdentifierNode, val PatternNode) *SymbolKeyValuePatternNode {
	return &SymbolKeyValuePatternNode{
		NodeBase: NodeBase{loc: loc},
		Key:      key,
		Value:    val,
	}
}

// Represents a key value pattern eg. `foo => bar`
type KeyValuePatternNode struct {
	NodeBase
	Key   LiteralPatternNode
	Value PatternNode
}

func (n *KeyValuePatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &KeyValuePatternNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Key:      n.Key.splice(loc, args, newFlags).(LiteralPatternNode),
				Value:    n.Value.splice(loc, args, newFlags).(PatternNode),
			}
		},
	)
}

func (n *KeyValuePatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::KeyValuePatternNode", env)
}

func (n *KeyValuePatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Key.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	if n.Value.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *KeyValuePatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	key, err := n.Key.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	val, err := n.Value.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewKeyValuePatternNode(n.loc, key.(LiteralPatternNode), val.(PatternNode))

	return fn(newNode, parent)
}

func (n *KeyValuePatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*KeyValuePatternNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Key.Equal(value.Ref(o.Key)) &&
		n.Value.Equal(value.Ref(o.Value))
}

func (n *KeyValuePatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*KeyValuePatternNode)
	if !ok {
		return false
	}

	return n.Key.LaxEqual(value.Ref(o.Key)) &&
		n.Value.LaxEqual(value.Ref(o.Value))
}

func (n *KeyValuePatternNode) String() string {
	var buff strings.Builder

	buff.WriteString(n.Key.String())
	buff.WriteString(" => ")
	buff.WriteString(n.Value.String())

	return buff.String()
}

func (k *KeyValuePatternNode) IsStatic() bool {
	return false
}

func (*KeyValuePatternNode) Class() *value.Class {
	return value.KeyValuePatternNodeClass
}

func (*KeyValuePatternNode) DirectClass() *value.Class {
	return value.KeyValuePatternNodeClass
}

func (n *KeyValuePatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SymbolKeyValuePatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  key: ")
	indent.IndentStringFromSecondLine(&buff, n.Key.Inspect(), 1)

	buff.WriteString(",\n  value: ")
	indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *KeyValuePatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *KeyValuePatternNode) Error() string {
	return n.Inspect()
}

// Create a key value pattern node eg. `foo => bar`
func NewKeyValuePatternNode(loc *position.Location, key LiteralPatternNode, val PatternNode) *KeyValuePatternNode {
	return &KeyValuePatternNode{
		NodeBase: NodeBase{loc: loc},
		Key:      key,
		Value:    val,
	}
}
