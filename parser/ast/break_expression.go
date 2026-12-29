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

// Represents a `break` expression eg. `break`, `break false`
type BreakExpressionNode struct {
	NodeBase
	Label IdentifierNode
	Value ExpressionNode
}

func (n *BreakExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var label IdentifierNode
			if n.Label != nil {
				label = n.Label.splice(loc, args, newFlags).(IdentifierNode)
			}
			var val ExpressionNode
			if n.Value != nil {
				val = n.Value.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &BreakExpressionNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Label:    label,
				Value:    val,
			}
		},
	)
}

func (n *BreakExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::BreakExpressionNode", env)
}

func (n *BreakExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Label != nil {
		if n.Label.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Value != nil {
		if n.Value.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *BreakExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	var label IdentifierNode
	if n.Label != nil {
		mapped, err := n.Label.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		label = mapped.(IdentifierNode)
	}

	var val ExpressionNode
	if n.Value != nil {
		mapped, err := n.Value.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		val = mapped.(ExpressionNode)
	}

	newNode := NewBreakExpressionNode(n.loc, label, val)

	return fn(newNode, parent)
}

func (n *BreakExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BreakExpressionNode)
	if !ok {
		return false
	}

	if n.Label == o.Label {
	} else if n.Label == nil || o.Label == nil {
		return false
	} else if !n.Label.Equal(value.Ref(o.Label)) {
		return false
	}

	if n.Value == o.Value {
	} else if n.Value == nil || o.Value == nil {
		return false
	} else if !n.Value.Equal(value.Ref(o.Value)) {
		return false
	}

	return n.loc.Equal(o.loc)
}

func (n *BreakExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BreakExpressionNode)
	if !ok {
		return false
	}

	if n.Label == o.Label {
	} else if n.Label == nil || o.Label == nil {
		return false
	} else if !n.Label.LaxEqual(value.Ref(o.Label)) {
		return false
	}

	if n.Value == o.Value {
	} else if n.Value == nil || o.Value == nil {
		return false
	} else if !n.Value.LaxEqual(value.Ref(o.Value)) {
		return false
	}

	return true
}

func (n *BreakExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("break")

	if n.Label != nil {
		buff.WriteRune('[')
		buff.WriteString(n.Label.String())
		buff.WriteRune(']')
	}

	if n.Value != nil {
		buff.WriteRune(' ')

		parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Value)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(n.Value.String())
		if parens {
			buff.WriteRune(')')
		}
	}

	return buff.String()
}

func (*BreakExpressionNode) IsStatic() bool {
	return false
}

func (*BreakExpressionNode) Type(*types.GlobalEnvironment) types.Type {
	return types.Never{}
}

// Create a new `break` expression node eg. `break`
func NewBreakExpressionNode(loc *position.Location, label IdentifierNode, val ExpressionNode) *BreakExpressionNode {
	return &BreakExpressionNode{
		NodeBase: NodeBase{loc: loc},
		Label:    label,
		Value:    val,
	}
}

func (*BreakExpressionNode) Class() *value.Class {
	return value.BreakExpressionNodeClass
}

func (*BreakExpressionNode) DirectClass() *value.Class {
	return value.BreakExpressionNodeClass
}

func (n *BreakExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::BreakExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  label: ")
	if n.Label == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Label.Inspect(), 1)
	}

	buff.WriteString(",\n  value: ")
	if n.Value == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Value.Inspect(), 1)
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *BreakExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *BreakExpressionNode) Error() string {
	return n.Inspect()
}
