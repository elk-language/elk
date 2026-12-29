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

// Represents a variable declaration with patterns eg. `var [foo, { bar }] = baz()`
type VariablePatternDeclarationNode struct {
	NodeBase
	Pattern     PatternNode
	Initialiser ExpressionNode // value assigned to the variable
}

func (n *VariablePatternDeclarationNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &VariablePatternDeclarationNode{
				NodeBase:    NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Pattern:     n.Pattern.splice(loc, args, newFlags).(PatternNode),
				Initialiser: n.Initialiser.splice(loc, args, newFlags).(ExpressionNode),
			}
		},
	)
}

func (n *VariablePatternDeclarationNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::VariablePatternDeclarationNode", env)
}

func (n *VariablePatternDeclarationNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Pattern != nil {
		if n.Pattern.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Initialiser != nil {
		if n.Initialiser.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *VariablePatternDeclarationNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	var pattern PatternNode
	if n.Pattern != nil {
		mapped, err := n.Pattern.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		pattern = mapped.(PatternNode)
	}

	var init ExpressionNode
	if n.Initialiser != nil {
		mapped, err := n.Initialiser.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		init = mapped.(ExpressionNode)
	}

	newNode := NewVariablePatternDeclarationNode(n.loc, pattern, init)

	return fn(newNode, parent)
}

func (n *VariablePatternDeclarationNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*VariablePatternDeclarationNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Pattern.Equal(value.Ref(o.Pattern)) &&
		n.Initialiser.Equal(value.Ref(o.Initialiser))
}

func (n *VariablePatternDeclarationNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*VariablePatternDeclarationNode)
	if !ok {
		return false
	}

	return n.Pattern.LaxEqual(value.Ref(o.Pattern)) &&
		n.Initialiser.LaxEqual(value.Ref(o.Initialiser))
}

func (n *VariablePatternDeclarationNode) String() string {
	var buff strings.Builder

	buff.WriteString("var ")
	buff.WriteString(n.Pattern.String())
	buff.WriteString(" = ")
	buff.WriteString(n.Initialiser.String())

	return buff.String()
}

func (*VariablePatternDeclarationNode) IsStatic() bool {
	return false
}

func (*VariablePatternDeclarationNode) Class() *value.Class {
	return value.VariablePatternDeclarationNodeClass
}

func (*VariablePatternDeclarationNode) DirectClass() *value.Class {
	return value.VariablePatternDeclarationNodeClass
}

func (n *VariablePatternDeclarationNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::VariablePatternDeclarationNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  pattern: ")
	indent.IndentStringFromSecondLine(&buff, n.Pattern.Inspect(), 1)

	buff.WriteString(",\n  initialiser: ")
	indent.IndentStringFromSecondLine(&buff, n.Initialiser.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *VariablePatternDeclarationNode) ToValue() value.Value {
	return value.Ref(n)
}

func (v *VariablePatternDeclarationNode) Error() string {
	return v.Inspect()
}

// Create a new variable declaration node with patterns eg. `var [foo, { bar }] = baz()`
func NewVariablePatternDeclarationNode(loc *position.Location, pattern PatternNode, init ExpressionNode) *VariablePatternDeclarationNode {
	return &VariablePatternDeclarationNode{
		NodeBase:    NodeBase{loc: loc},
		Pattern:     pattern,
		Initialiser: init,
	}
}
