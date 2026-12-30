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

// Represents a `%if` expression eg. `%if foo then println("bar")`
// It's an if expression used in AST templates (quote blocks) to conditionally build ASTs
type UnquoteIfExpressionNode struct {
	TypedNodeBase
	Condition ExpressionNode  // if condition
	ThenBody  []StatementNode // then expression body
	ElseBody  []StatementNode // else expression body
}

func (n *UnquoteIfExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &UnquoteIfExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Condition:     n.Condition.splice(loc, args, newFlags).(ExpressionNode),
				ThenBody:      SpliceSlice(n.ThenBody, loc, args, newFlags),
				ElseBody:      SpliceSlice(n.ElseBody, loc, args, newFlags),
			}
		},
	)
}

func (n *UnquoteIfExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::UnquoteIfExpressionNode", env)
}

func (n *UnquoteIfExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Condition.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	for _, stmt := range n.ThenBody {
		if stmt.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	for _, stmt := range n.ElseBody {
		if stmt.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *UnquoteIfExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	cond, err := n.Condition.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	then, err := traverseMapSlice(n.ThenBody, n, fn)
	if err != nil {
		return nil, err
	}

	els, err := traverseMapSlice(n.ElseBody, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewUnquoteIfExpressionNode(n.loc, cond.(ExpressionNode), then, els)

	return fn(newNode, parent)
}

func (n *UnquoteIfExpressionNode) ifExpression() {}

func (n *UnquoteIfExpressionNode) SetElseBody(body []StatementNode) {
	n.ElseBody = body
}

// Check if this node equals another node.
func (n *UnquoteIfExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*UnquoteIfExpressionNode)
	if !ok {
		return false
	}

	if !n.Condition.Equal(value.Ref(o.Condition)) ||
		!n.loc.Equal(o.loc) {
		return false
	}

	if len(n.ThenBody) != len(o.ThenBody) ||
		len(n.ElseBody) != len(o.ElseBody) {
		return false
	}

	for i, element := range n.ThenBody {
		if !element.Equal(value.Ref(o.ThenBody[i])) {
			return false
		}
	}

	for i, element := range n.ElseBody {
		if !element.Equal(value.Ref(o.ElseBody[i])) {
			return false
		}
	}

	return true
}

func (n *UnquoteIfExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*UnquoteIfExpressionNode)
	if !ok {
		return false
	}

	if !n.Condition.LaxEqual(value.Ref(o.Condition)) {
		return false
	}

	if len(n.ThenBody) != len(o.ThenBody) ||
		len(n.ElseBody) != len(o.ElseBody) {
		return false
	}

	for i, element := range n.ThenBody {
		if !element.LaxEqual(value.Ref(o.ThenBody[i])) {
			return false
		}
	}

	for i, element := range n.ElseBody {
		if !element.LaxEqual(value.Ref(o.ElseBody[i])) {
			return false
		}
	}

	return true
}

// Return a string representation of the node.
func (n *UnquoteIfExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("%if ")
	buff.WriteString(n.Condition.String())
	buff.WriteRune('\n')

	for _, stmt := range n.ThenBody {
		indent.IndentString(&buff, stmt.String(), 1)
		buff.WriteRune('\n')
	}

	if len(n.ElseBody) > 0 {
		then := n.ElseBody[0]
		parens := ExpressionPrecedence(n) > StatementPrecedence(then)
		if len(n.ElseBody) == 1 && !parens {
			buff.WriteString("else ")
			buff.WriteString(then.String())
		} else {
			buff.WriteString("else\n")
			for _, stmt := range n.ElseBody {
				indent.IndentString(&buff, stmt.String(), 1)
				buff.WriteRune('\n')
			}
			buff.WriteString("end")
		}
	} else {
		buff.WriteString("end")
	}

	return buff.String()
}

func (*UnquoteIfExpressionNode) IsStatic() bool {
	return false
}

// Create a new `if` expression node eg. `if foo then println("bar")`
func NewUnquoteIfExpressionNode(loc *position.Location, cond ExpressionNode, then, els []StatementNode) *UnquoteIfExpressionNode {
	return &UnquoteIfExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		ThenBody:      then,
		Condition:     cond,
		ElseBody:      els,
	}
}

func NewUnquoteIfExpressionNodeI(loc *position.Location, cond ExpressionNode, then, els []StatementNode) IfExpressionInterface {
	return NewUnquoteIfExpressionNode(loc, cond, then, els)
}

func (*UnquoteIfExpressionNode) Class() *value.Class {
	return value.UnquoteIfExpressionNodeClass
}

func (*UnquoteIfExpressionNode) DirectClass() *value.Class {
	return value.UnquoteIfExpressionNodeClass
}

func (n *UnquoteIfExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::UnquoteIfExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

	buff.WriteString(",\n  else_body: %[")
	if len(n.ElseBody) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.ElseBody {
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

func (n *UnquoteIfExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *UnquoteIfExpressionNode) Error() string {
	return n.Inspect()
}
