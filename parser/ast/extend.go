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

// Represents an `extend where` block expression eg.
//
//	extend where T < Foo
//		def hello then println("awesome!")
//	end
type ExtendWhereBlockExpressionNode struct {
	TypedNodeBase
	Body  []StatementNode
	Where []TypeParameterNode
}

func (n *ExtendWhereBlockExpressionNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &ExtendWhereBlockExpressionNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Body:          SpliceSlice(n.Body, loc, args, newFlags),
				Where:         SpliceSlice(n.Where, loc, args, newFlags),
			}
		},
	)
}

func (n *ExtendWhereBlockExpressionNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ExtendWhereBlockExpressionNode", env)
}

func (n *ExtendWhereBlockExpressionNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, where := range n.Where {
		if where.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	for _, stmt := range n.Body {
		if stmt.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *ExtendWhereBlockExpressionNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	where, err := traverseMapSlice(n.Where, n, fn)
	if err != nil {
		return nil, err
	}

	body, err := traverseMapSlice(n.Body, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewExtendWhereBlockExpressionNode(n.loc, body, where)

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *ExtendWhereBlockExpressionNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ExtendWhereBlockExpressionNode)
	if !ok {
		return false
	}

	if len(n.Body) != len(o.Body) ||
		len(n.Where) != len(o.Where) {
		return false
	}

	for i, stmt := range n.Body {
		if !stmt.Equal(value.Ref(o.Body[i])) {
			return false
		}
	}

	for i, param := range n.Where {
		if !param.Equal(value.Ref(o.Where[i])) {
			return false
		}
	}

	return n.loc.Equal(o.loc)
}

func (n *ExtendWhereBlockExpressionNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ExtendWhereBlockExpressionNode)
	if !ok {
		return false
	}

	if len(n.Body) != len(o.Body) ||
		len(n.Where) != len(o.Where) {
		return false
	}

	for i, stmt := range n.Body {
		if !stmt.LaxEqual(value.Ref(o.Body[i])) {
			return false
		}
	}

	for i, param := range n.Where {
		if !param.LaxEqual(value.Ref(o.Where[i])) {
			return false
		}
	}

	return true
}

// Return a string representation of the node.
func (n *ExtendWhereBlockExpressionNode) String() string {
	var buff strings.Builder

	buff.WriteString("extend where ")

	for i, param := range n.Where {
		if i != 0 {
			buff.WriteString(", ")
		}
		buff.WriteString(param.String())
	}

	buff.WriteString("\n")

	for _, stmt := range n.Body {
		indent.IndentString(&buff, stmt.String(), 1)
		buff.WriteString("\n")
	}

	buff.WriteString("end")

	return buff.String()
}

func (*ExtendWhereBlockExpressionNode) SkipTypechecking() bool {
	return false
}

func (*ExtendWhereBlockExpressionNode) IsStatic() bool {
	return false
}

// Create a new `singleton` block expression node eg.
//
//	singleton
//		def hello then println("awesome!")
//	end
func NewExtendWhereBlockExpressionNode(loc *position.Location, body []StatementNode, where []TypeParameterNode) *ExtendWhereBlockExpressionNode {
	return &ExtendWhereBlockExpressionNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Body:          body,
		Where:         where,
	}
}

func (*ExtendWhereBlockExpressionNode) Class() *value.Class {
	return value.ExtendWhereBlockExpressionNodeClass
}

func (*ExtendWhereBlockExpressionNode) DirectClass() *value.Class {
	return value.ExtendWhereBlockExpressionNodeClass
}

func (n *ExtendWhereBlockExpressionNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ExtendWhereBlockExpressionNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  body: %[")
	if len(n.Body) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Body {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  where: %[")
	if len(n.Where) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Where {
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

func (n *ExtendWhereBlockExpressionNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ExtendWhereBlockExpressionNode) Error() string {
	return n.Inspect()
}
