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

// Represents a wrapper for a macro argument
type MacroArgumentNode struct {
	NodeBase
	Expression ExpressionNode
}

func (n *MacroArgumentNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	newFlags := flags
	newFlags.SetFlag(position.SpliceWithinMacroArgumentFlag)

	return &MacroArgumentNode{
		loc:        position.SpliceLocation(loc, n.loc, newFlags),
		Expression: n.Expression.splice(loc, args, newFlags).(ExpressionNode),
	}
}

func (m *MacroArgumentNode) Type(globalEnv *types.GlobalEnvironment) types.Type {
	return m.Expression.Type(globalEnv)
}

func (*MacroArgumentNode) IsOptional() bool {
	return false
}

func (n *MacroArgumentNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::MacroArgumentNode", env)
}

func (n *MacroArgumentNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Expression.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *MacroArgumentNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	expr, err := n.Expression.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewMacroArgumentNode(n.loc, expr.(ExpressionNode))

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *MacroArgumentNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*MacroArgumentNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Expression.Equal(value.Ref(o.Expression))
}

func (n *MacroArgumentNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*MacroArgumentNode)
	if !ok {
		return false
	}

	return n.Expression.LaxEqual(value.Ref(o.Expression))
}

// Return a string representation of the node.
func (n *MacroArgumentNode) String() string {
	return n.Expression.String()
}

func (m *MacroArgumentNode) IsStatic() bool {
	return m.Expression.IsStatic()
}

func (*MacroArgumentNode) Class() *value.Class {
	return value.MacroArgumentNodeClass
}

func (*MacroArgumentNode) DirectClass() *value.Class {
	return value.MacroArgumentNodeClass
}

func (n *MacroArgumentNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::MacroArgumentNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  expression: ")
	indent.IndentStringFromSecondLine(&buff, n.Expression.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *MacroArgumentNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *MacroArgumentNode) Error() string {
	return n.Inspect()
}

// Create a new macro argument node
func NewMacroArgumentNode(loc *position.Location, expr ExpressionNode) *MacroArgumentNode {
	return &MacroArgumentNode{
		NodeBase:   NodeBase{loc: loc},
		Expression: expr,
	}
}
