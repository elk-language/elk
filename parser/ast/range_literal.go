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

// Check whether the node can be used as a range pattern element.
func IsValidRangePatternElement(node Node) bool {
	switch node.(type) {
	case *TrueLiteralNode, *FalseLiteralNode, *NilLiteralNode, *CharLiteralNode,
		*RawCharLiteralNode, *RawStringLiteralNode, *DoubleQuotedStringLiteralNode,
		*InterpolatedStringLiteralNode, *SimpleSymbolLiteralNode, *InterpolatedSymbolLiteralNode,
		*FloatLiteralNode, *Float64LiteralNode, *Float32LiteralNode, *BigFloatLiteralNode,
		*IntLiteralNode, *Int64LiteralNode, *UInt64LiteralNode, *Int32LiteralNode, *UInt32LiteralNode,
		*Int16LiteralNode, *UInt16LiteralNode, *Int8LiteralNode, *UInt8LiteralNode,
		*PublicConstantNode, *PrivateConstantNode, *ConstantLookupNode, *UnaryExpressionNode:
		return true
	default:
		return false
	}
}

// Represents a Range literal eg. `1...5`
type RangeLiteralNode struct {
	TypedNodeBase
	Start  ExpressionNode
	End    ExpressionNode
	Op     *token.Token
	static static
}

func (n *RangeLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var start ExpressionNode
			if n.Start != nil {
				start = n.Start.splice(loc, args, newFlags).(ExpressionNode)
			}

			var end ExpressionNode
			if n.End != nil {
				end = n.End.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &RangeLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Start:         start,
				End:           end,
				Op:            n.Op.Splice(loc, newFlags),
			}
		},
	)
}

func (n *RangeLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::RangeLiteralNode", env)
}

func (n *RangeLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Start != nil {
		if n.Start.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.End != nil {
		if n.End.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *RangeLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	var start ExpressionNode
	if n.Start != nil {
		mapped, err := n.Start.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		start = mapped.(ExpressionNode)
	}

	var end ExpressionNode
	if n.End != nil {
		mapped, err := n.End.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		end = mapped.(ExpressionNode)
	}

	newNode := NewRangeLiteralNode(n.loc, n.Op, start, end)

	return fn(newNode, parent)
}

func (n *RangeLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RangeLiteralNode)
	if !ok {
		return false
	}

	return n.Start.Equal(value.Ref(o.Start)) &&
		n.End.Equal(value.Ref(o.End)) &&
		n.Op.Equal(o.Op) &&
		n.loc.Equal(o.loc)
}

func (n *RangeLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*RangeLiteralNode)
	if !ok {
		return false
	}

	return n.Start.LaxEqual(value.Ref(o.Start)) &&
		n.End.LaxEqual(value.Ref(o.End)) &&
		n.Op.LaxEqual(o.Op)
}

func (n *RangeLiteralNode) String() string {
	var buff strings.Builder

	leftParen := ExpressionPrecedence(n) > ExpressionPrecedence(n.Start)
	rightParen := ExpressionPrecedence(n) >= ExpressionPrecedence(n.End)

	if leftParen {
		buff.WriteRune('(')
	}
	buff.WriteString(n.Start.String())
	if leftParen {
		buff.WriteRune(')')
	}

	buff.WriteString(n.Op.String())

	if rightParen {
		buff.WriteRune('(')
	}
	buff.WriteString(n.End.String())
	if rightParen {
		buff.WriteRune(')')
	}

	return buff.String()
}

func (r *RangeLiteralNode) IsStatic() bool {
	if r.static == staticUnset {
		if areExpressionsStatic(r.Start, r.End) {
			r.static = staticTrue
		} else {
			r.static = staticFalse
		}
	}
	return r.static == staticTrue
}

// Create a Range literal node eg. `1...5`
func NewRangeLiteralNode(loc *position.Location, op *token.Token, start, end ExpressionNode) *RangeLiteralNode {
	return &RangeLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Op:            op,
		Start:         start,
		End:           end,
	}
}

func (*RangeLiteralNode) Class() *value.Class {
	return value.RangeLiteralNodeClass
}

func (*RangeLiteralNode) DirectClass() *value.Class {
	return value.RangeLiteralNodeClass
}

func (n *RangeLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::RangeLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  start: ")
	if n.Start == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Start.Inspect(), 1)
	}

	buff.WriteString(",\n  end: ")
	if n.End == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.End.Inspect(), 1)
	}

	buff.WriteString(",\n  op: ")
	indent.IndentStringFromSecondLine(&buff, (*value.Token)(n.Op).Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *RangeLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *RangeLiteralNode) Error() string {
	return n.Inspect()
}
