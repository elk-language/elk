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

// Represents a `while` expression eg. `while i < 5 then i += 5`
type WhileExpressionNode struct {
	TypedNodeBase
	Condition ExpressionNode  // while condition
	ThenBody  []StatementNode // then expression body
}

func (n *WhileExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &WhileExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Condition:     n.Condition.splice(loc, args, newFlags).(ExpressionNode),
				ThenBody:      SpliceSlice(n.ThenBody, loc, args, newFlags),
			}
		},
	)
}

func (n *WhileExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::WhileExpressionNode", env)
}

func (n *WhileExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Condition != nil {
		if n.Condition.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	for _, stmt := range n.ThenBody {
		if stmt.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *WhileExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	var cond ExpressionNode
	if n.Condition != nil {
		mapped, err := n.Condition.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		cond = mapped.(ExpressionNode)
	}

	then, err := traverseMapSlice(n.ThenBody, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewWhileExpressionNode(n.loc, cond, then)

	return fn(newNode, parent)
}

func (n *WhileExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*WhileExpressionNode)
	if !ok {
		return false
	}

	if !n.Condition.Equal(value.Ref(o.Condition)) ||
		!n.loc.Equal(o.loc) ||
		len(n.ThenBody) != len(o.ThenBody) {
		return false
	}

	for i, stmt := range n.ThenBody {
		if !stmt.Equal(value.Ref(o.ThenBody[i])) {
			return false
		}
	}

	return true
}

func (n *WhileExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*WhileExpressionNode)
	if !ok {
		return false
	}

	if !n.Condition.LaxEqual(value.Ref(o.Condition)) ||
		len(n.ThenBody) != len(o.ThenBody) {
		return false
	}

	for i, stmt := range n.ThenBody {
		if !stmt.LaxEqual(value.Ref(o.ThenBody[i])) {
			return false
		}
	}

	return true
}

func (n *WhileExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("while ")
	buff.WriteString(n.Condition.String())

	buff.WriteRune('\n')
	for _, stmt := range n.ThenBody {
		indent.IndentString(&buff, stmt.String(), 1)
		buff.WriteRune('\n')
	}
	buff.WriteString("end")

	return buff.String()
}

func (*WhileExpressionNode) IsStatic() bool {
	return false
}

// Create a new `while` expression node eg. `while i < 5 then i += 5`
func NewWhileExpressionNode(loc *position.Location, cond ExpressionNode, then []StatementNode) *WhileExpressionNode {
	return &WhileExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Condition:     cond,
		ThenBody:      then,
	}
}

func (*WhileExpressionNode) Class() *value.Class {
	return value.WhileExpressionNodeClass
}

func (*WhileExpressionNode) DirectClass() *value.Class {
	return value.WhileExpressionNodeClass
}

func (n *WhileExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::WhileExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  condition: ")
	indent.IndentStringFromSecondLine(&buff, n.Condition.Inspect(), 1)

	buff.WriteString(",\n  then_body: %[")
	if len(n.ThenBody) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.ThenBody {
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

func (n *WhileExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *WhileExpressionNode) Error() string {
	return n.Inspect()
}
