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

// Represents a Record pattern eg. `%{ foo: 5, bar: a, 5 => >= 10 }`
type RecordPatternNode struct {
	NodeBase
	Elements []PatternNode
}

func (n *RecordPatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &RecordPatternNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Elements: SpliceSlice(n.Elements, loc, args, newFlags),
			}
		},
	)
}

func (n *RecordPatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::RecordPatternNode", env)
}

func (n *RecordPatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *RecordPatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewRecordPatternNode(n.loc, elements)

	return fn(newNode, parent)
}

func (n *RecordPatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RecordPatternNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) ||
		!n.loc.Equal(o.loc) {
		return false
	}

	for i, element := range n.Elements {
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *RecordPatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RecordPatternNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *RecordPatternNode) String() string {
	var buff strings.Builder

	buff.WriteString("%{")

	for i, element := range n.Elements {
		if i != 0 {
			buff.WriteString(", ")
		}
		buff.WriteString(element.String())
	}

	buff.WriteString("}")

	return buff.String()
}

func (m *RecordPatternNode) IsStatic() bool {
	return false
}

// Create a Record pattern node eg. `%{ foo: 5, bar: a, 5 => >= 10 }`
func NewRecordPatternNode(loc *position.Location, elements []PatternNode) *RecordPatternNode {
	return &RecordPatternNode{
		NodeBase: NodeBase{loc: loc},
		Elements: elements,
	}
}

// Same as [NewRecordPatternNode] but returns an interface
func NewRecordPatternNodeI(loc *position.Location, elements []PatternNode) PatternNode {
	return NewRecordPatternNode(loc, elements)
}

func (*RecordPatternNode) Class() *value.Class {
	return value.RecordPatternNodeClass
}

func (*RecordPatternNode) DirectClass() *value.Class {
	return value.RecordPatternNodeClass
}

func (n *RecordPatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::RecordPatternNode{\n  loc: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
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

func (n *RecordPatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *RecordPatternNode) Error() string {
	return n.Inspect()
}
