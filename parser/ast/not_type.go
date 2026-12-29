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

// Represents a not type eg. `~String`
type NotTypeNode struct {
	TypedNodeBase
	TypeNode TypeNode // right hand side
}

func (n *NotTypeNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &NotTypeNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				TypeNode:      n.TypeNode.splice(loc, args, newFlags).(TypeNode),
			}
		},
	)
}

func (n *NotTypeNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::NotTypeNode", env)
}

func (n *NotTypeNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *NotTypeNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	typ, err := n.TypeNode.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewNotTypeNode(n.loc, typ.(TypeNode))

	return fn(newNode, parent)
}

func (n *NotTypeNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*NotTypeNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.TypeNode.Equal(value.Ref(o.TypeNode))
}

func (n *NotTypeNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*NotTypeNode)
	if !ok {
		return false
	}

	return n.TypeNode.LaxEqual(value.Ref(o.TypeNode))
}

func (n *NotTypeNode) String() string {
	var buff strings.Builder

	buff.WriteRune('~')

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

func (*NotTypeNode) IsStatic() bool {
	return false
}

// Create a new not type node eg. `~String`
func NewNotTypeNode(loc *position.Location, typ TypeNode) *NotTypeNode {
	return &NotTypeNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		TypeNode:      typ,
	}
}

func (*NotTypeNode) Class() *value.Class {
	return value.NotTypeNodeClass
}

func (*NotTypeNode) DirectClass() *value.Class {
	return value.NotTypeNodeClass
}

func (n *NotTypeNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::NotTypeNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  type_node: ")
	indent.IndentStringFromSecondLine(&buff, n.TypeNode.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *NotTypeNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *NotTypeNode) Error() string {
	return n.Inspect()
}
