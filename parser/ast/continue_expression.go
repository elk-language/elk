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

// Represents a `continue` expression eg. `continue`, `continue "foo"`
type ContinueExpressionNode struct {
	NodeBase
	Label IdentifierNode
	Value ExpressionNode
}

func (n *ContinueExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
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

			return &ContinueExpressionNode{
				NodeBase: NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Label:    label,
				Value:    val,
			}
		},
	)
}

func (n *ContinueExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ContinueExpressionNode", env)
}

func (n *ContinueExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *ContinueExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewContinueExpressionNode(n.loc, label, val)

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *ContinueExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ContinueExpressionNode)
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

func (n *ContinueExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ContinueExpressionNode)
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

// Return a string representation of the node.
func (n *ContinueExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("continue")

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

func (*ContinueExpressionNode) Type(*types.GlobalEnvironment) types.Type {
	return types.Never{}
}

func (*ContinueExpressionNode) IsStatic() bool {
	return false
}

// Create a new `continue` expression node eg. `continue`, `continue "foo"`
func NewContinueExpressionNode(loc *position.Location, label IdentifierNode, val ExpressionNode) *ContinueExpressionNode {
	return &ContinueExpressionNode{
		NodeBase: NodeBase{loc: loc},
		Label:    label,
		Value:    val,
	}
}

func (*ContinueExpressionNode) Class() *value.Class {
	return value.ContinueExpressionNodeClass
}

func (*ContinueExpressionNode) DirectClass() *value.Class {
	return value.ContinueExpressionNodeClass
}

func (n *ContinueExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ContinueExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *ContinueExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ContinueExpressionNode) Error() string {
	return n.Inspect()
}
