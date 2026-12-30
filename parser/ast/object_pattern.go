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

// Represents an Object pattern eg. `Foo(foo: 5, bar: a, c)`
type ObjectPatternNode struct {
	TypedNodeBase
	ObjectType ComplexConstantNode
	Attributes []PatternNode
}

func (n *ObjectPatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &ObjectPatternNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				ObjectType:    n.ObjectType.splice(loc, args, newFlags).(ComplexConstantNode),
				Attributes:    SpliceSlice(n.Attributes, loc, args, newFlags),
			}
		},
	)
}

func (n *ObjectPatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ObjectPatternNode", env)
}

func (n *ObjectPatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.ObjectType.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	for _, attr := range n.Attributes {
		if attr.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *ObjectPatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	objectType, err := n.ObjectType.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	attrs, err := traverseMapSlice(n.Attributes, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewObjectPatternNode(n.loc, objectType.(ComplexConstantNode), attrs)

	return fn(newNode, parent)
}

func (n *ObjectPatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ObjectPatternNode)
	if !ok {
		return false
	}

	if len(n.Attributes) != len(o.Attributes) {
		return false
	}

	for i, attr := range n.Attributes {
		if !attr.Equal(value.Ref(o.Attributes[i])) {
			return false
		}
	}

	return n.loc.Equal(o.loc) &&
		n.ObjectType.Equal(value.Ref(o.ObjectType))
}

func (n *ObjectPatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ObjectPatternNode)
	if !ok {
		return false
	}

	if len(n.Attributes) != len(o.Attributes) {
		return false
	}

	for i, attr := range n.Attributes {
		if !attr.LaxEqual(value.Ref(o.Attributes[i])) {
			return false
		}
	}

	return n.ObjectType.LaxEqual(value.Ref(o.ObjectType))
}

func (n *ObjectPatternNode) String() string {
	var buff strings.Builder

	buff.WriteString(n.ObjectType.String())
	buff.WriteRune('(')

	for i, attr := range n.Attributes {
		if i > 0 {
			buff.WriteString(", ")
		}
		buff.WriteString(attr.String())
	}

	buff.WriteRune(')')

	return buff.String()
}

func (m *ObjectPatternNode) IsStatic() bool {
	return false
}

// Create an Object pattern node eg. `Foo(foo: 5, bar: a, c)`
func NewObjectPatternNode(loc *position.Location, objectType ComplexConstantNode, attrs []PatternNode) *ObjectPatternNode {
	return &ObjectPatternNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		ObjectType:    objectType,
		Attributes:    attrs,
	}
}

func (*ObjectPatternNode) Class() *value.Class {
	return value.ObjectPatternNodeClass
}

func (*ObjectPatternNode) DirectClass() *value.Class {
	return value.ObjectPatternNodeClass
}

func (n *ObjectPatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ObjectPatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  object_type: ")
	indent.IndentStringFromSecondLine(&buff, n.ObjectType.Inspect(), 1)

	buff.WriteString(",\n  attributes: %[")
	if len(n.Attributes) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Attributes {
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

func (n *ObjectPatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ObjectPatternNode) Error() string {
	return n.Inspect()
}
