package ast

import (
	"fmt"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/indent"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/token"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
)

// Postfix expression eg. `foo++`, `bar--`
type PostfixExpressionNode struct {
	TypedNodeBase
	Op         *token.Token // operator
	Expression ExpressionNode
}

func (n *PostfixExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &PostfixExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Op:            n.Op.Splice(loc, newFlags),
				Expression:    n.Expression.splice(loc, args, newFlags).(ExpressionNode),
			}
		},
	)
}

func (n *PostfixExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::PostfixExpressionNode", env)
}

func (n *PostfixExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *PostfixExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	expr, err := n.Expression.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewPostfixExpressionNode(n.loc, n.Op, expr.(ExpressionNode))

	return fn(newNode, parent)
}

func (n *PostfixExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*PostfixExpressionNode)
	if !ok {
		return false
	}

	return n.Op.Equal(o.Op) &&
		n.Expression.Equal(value.Ref(o.Expression)) &&
		n.loc.Equal(o.loc)
}

func (n *PostfixExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*PostfixExpressionNode)
	if !ok {
		return false
	}

	return n.Op.LaxEqual(o.Op) &&
		n.Expression.LaxEqual(value.Ref(o.Expression))
}

func (n *PostfixExpressionNode) String() string {
	var buff strings.Builder

	parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Expression)
	if parens {
		buff.WriteRune('(')
	}
	buff.WriteString(n.Expression.String())
	if parens {
		buff.WriteRune(')')
	}

	buff.WriteString(n.Op.String())

	return buff.String()
}

func (i *PostfixExpressionNode) IsStatic() bool {
	return false
}

// Create a new postfix expression node.
func NewPostfixExpressionNode(loc *position.Location, op *token.Token, expr ExpressionNode) *PostfixExpressionNode {
	return &PostfixExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Op:            op,
		Expression:    expr,
	}
}

func (*PostfixExpressionNode) Class() *value.Class {
	return value.PostfixExpressionNodeClass
}

func (*PostfixExpressionNode) DirectClass() *value.Class {
	return value.PostfixExpressionNodeClass
}

func (n *PostfixExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::PostfixExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  op: ")
	indent.IndentStringFromSecondLine(&buff, (*value.Token)(n.Op).Inspect(), 1)

	buff.WriteString(",\n  expression: ")
	indent.IndentStringFromSecondLine(&buff, n.Expression.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *PostfixExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (p *PostfixExpressionNode) Error() string {
	return p.Inspect()
}
