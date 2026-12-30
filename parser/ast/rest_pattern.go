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

// Represents a rest element in a list pattern eg. `*a`
type RestPatternNode struct {
	NodeBase
	Identifier IdentifierNode
}

func (n *RestPatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &RestPatternNode{
				NodeBase:   NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Identifier: n.Identifier.splice(loc, args, newFlags).(IdentifierNode),
			}
		},
	)
}

func (n *RestPatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::RestPatternNode", env)
}

func (n *RestPatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Identifier.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *RestPatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	ident, err := n.Identifier.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewRestPatternNode(n.loc, ident.(IdentifierNode))

	return fn(newNode, parent)
}

func (n *RestPatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RestPatternNode)
	if !ok {
		return false
	}

	return n.Identifier.Equal(value.Ref(o.Identifier)) &&
		n.loc.Equal(o.loc)
}

func (n *RestPatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RestPatternNode)
	if !ok {
		return false
	}

	return n.Identifier.LaxEqual(value.Ref(o.Identifier))
}

func (n *RestPatternNode) String() string {
	var buff strings.Builder

	buff.WriteRune('*')
	buff.WriteString(n.Identifier.String())

	return buff.String()
}

func (r *RestPatternNode) IsStatic() bool {
	return false
}

// Create a rest pattern node eg. `*a`
func NewRestPatternNode(loc *position.Location, ident IdentifierNode) *RestPatternNode {
	return &RestPatternNode{
		NodeBase:   NodeBase{loc: loc},
		Identifier: ident,
	}
}

func (*RestPatternNode) Class() *value.Class {
	return value.RestPatternNodeClass
}

func (*RestPatternNode) DirectClass() *value.Class {
	return value.RestPatternNodeClass
}

func (n *RestPatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::RestPatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  identifier: ")
	indent.IndentStringFromSecondLine(&buff, n.Identifier.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *RestPatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *RestPatternNode) Error() string {
	return n.Inspect()
}
