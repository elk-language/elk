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

// Pattern with two operands eg. `> 10 && < 50`
type BinaryPatternNode struct {
	TypedNodeBase
	Op    *token.Token // operator
	Left  PatternNode  // left hand side
	Right PatternNode  // right hand side
}

func (n *BinaryPatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &BinaryPatternNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Op:            n.Op.Splice(loc, newFlags),
				Left:          n.Left.splice(loc, args, newFlags).(PatternNode),
				Right:         n.Right.splice(loc, args, newFlags).(PatternNode),
			}
		},
	)
}

func (n *BinaryPatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::BinaryPatternNode", env)
}

func (n *BinaryPatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Left.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}
	if n.Right.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *BinaryPatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	left, err := n.Left.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	right, err := n.Right.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewBinaryPatternNode(n.loc, n.Op, left.(PatternNode), right.(PatternNode))

	return fn(newNode, parent)
}

func (n *BinaryPatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BinaryPatternNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Op.Equal(o.Op) &&
		n.Left.Equal(value.Ref(o.Left)) &&
		n.Right.Equal(value.Ref(o.Right))
}

func (n *BinaryPatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BinaryPatternNode)
	if !ok {
		return false
	}

	return n.Op.LaxEqual(o.Op) &&
		n.Left.LaxEqual(value.Ref(o.Left)) &&
		n.Right.LaxEqual(value.Ref(o.Right))
}

func (n *BinaryPatternNode) String() string {
	var buff strings.Builder

	associativity := PatternAssociativity(n)

	var leftParen bool
	var rightParen bool
	if associativity == LEFT_ASSOCIATIVE {
		leftParen = PatternPrecedence(n) > PatternPrecedence(n.Left)
		rightParen = PatternPrecedence(n) >= PatternPrecedence(n.Right)
	} else {
		leftParen = PatternPrecedence(n) >= PatternPrecedence(n.Left)
		rightParen = PatternPrecedence(n) > PatternPrecedence(n.Right)
	}

	if leftParen {
		buff.WriteRune('(')
	}
	buff.WriteString(n.Left.String())
	if leftParen {
		buff.WriteRune(')')
	}

	buff.WriteRune(' ')
	buff.WriteString(n.Op.FetchValue())
	buff.WriteRune(' ')

	if rightParen {
		buff.WriteRune('(')
	}
	buff.WriteString(n.Right.String())
	if rightParen {
		buff.WriteRune(')')
	}

	return buff.String()
}

func (*BinaryPatternNode) IsStatic() bool {
	return false
}

// Create a new binary pattern node eg. `> 10 && < 50`
func NewBinaryPatternNode(loc *position.Location, op *token.Token, left, right PatternNode) *BinaryPatternNode {
	return &BinaryPatternNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Op:            op,
		Left:          left,
		Right:         right,
	}
}

// Same as [NewBinaryPatternNode] but returns an interface
func NewBinaryPatternNodeI(loc *position.Location, op *token.Token, left, right PatternNode) PatternNode {
	return NewBinaryPatternNode(loc, op, left, right)
}

func (*BinaryPatternNode) Class() *value.Class {
	return value.BinaryPatternNodeClass
}

func (*BinaryPatternNode) DirectClass() *value.Class {
	return value.BinaryPatternNodeClass
}

func (n *BinaryPatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::BinaryPatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  op: ")
	indent.IndentStringFromSecondLine(&buff, (*value.Token)(n.Op).Inspect(), 1)

	buff.WriteString(",\n  left: ")
	indent.IndentStringFromSecondLine(&buff, n.Left.Inspect(), 1)

	buff.WriteString(",\n  right: ")
	indent.IndentStringFromSecondLine(&buff, n.Right.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *BinaryPatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *BinaryPatternNode) Error() string {
	return n.Inspect()
}
