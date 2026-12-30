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

// Represents an instance type eg. `%self`
type InstanceOfTypeNode struct {
	TypedNodeBase
	TypeNode TypeNode // right hand side
}

func (n *InstanceOfTypeNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &InstanceOfTypeNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				TypeNode:      n.TypeNode.splice(loc, args, newFlags).(TypeNode),
			}
		},
	)
}

func (n *InstanceOfTypeNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::InstanceOfTypeNode", env)
}

func (n *InstanceOfTypeNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.TypeNode.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *InstanceOfTypeNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	typ, err := n.TypeNode.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewInstanceOfTypeNode(n.loc, typ.(TypeNode))

	return fn(newNode, parent)
}

// Equal checks if this node equals the other node.
func (n *InstanceOfTypeNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*InstanceOfTypeNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.TypeNode.Equal(value.Ref(o.TypeNode))
}

func (n *InstanceOfTypeNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*InstanceOfTypeNode)
	if !ok {
		return false
	}

	return n.TypeNode.LaxEqual(value.Ref(o.TypeNode))
}

// String returns the string representation of this node.
func (n *InstanceOfTypeNode) String() string {
	var buff strings.Builder

	buff.WriteRune('%')

	parens := TypePrecedence(n) > TypePrecedence(n.TypeNode)
	if parens {
		buff.WriteRune('(')
	}
	buff.WriteString(n.TypeNode.String())
	if parens {
		buff.WriteRune(')')
	}

	return buff.String()
}

func (*InstanceOfTypeNode) IsStatic() bool {
	return false
}

// Create a new instance of type node eg. `%self`
func NewInstanceOfTypeNode(loc *position.Location, typ TypeNode) *InstanceOfTypeNode {
	return &InstanceOfTypeNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		TypeNode:      typ,
	}
}

func (*InstanceOfTypeNode) Class() *value.Class {
	return value.InstanceOfTypeNodeClass
}

func (*InstanceOfTypeNode) DirectClass() *value.Class {
	return value.InstanceOfTypeNodeClass
}

func (n *InstanceOfTypeNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::InstanceOfTypeNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  type_node: ")
	indent.IndentStringFromSecondLine(&buff, n.TypeNode.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *InstanceOfTypeNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *InstanceOfTypeNode) Error() string {
	return n.Inspect()
}
