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

// Represents a closure eg. `|i| -> println(i)`, `|i| ~> println(i)`
type ClosureLiteralNode struct {
	TypedNodeBase
	Parameters []ParameterNode // formal parameters of the closure separated by semicolons
	ReturnType TypeNode
	ThrowType  TypeNode
	Body       []StatementNode // body of the closure
	Lambda     bool
	Pure       bool
}

func (n *ClosureLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			params := SpliceSlice(n.Parameters, loc, args, newFlags)

			var returnType TypeNode
			if n.ReturnType != nil {
				returnType = n.ReturnType.splice(loc, args, newFlags).(TypeNode)
			}

			var throwType TypeNode
			if n.ThrowType != nil {
				throwType = n.ThrowType.splice(loc, args, newFlags).(TypeNode)
			}

			body := SpliceSlice(n.Body, loc, args, newFlags)

			return &ClosureLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Parameters:    params,
				ReturnType:    returnType,
				ThrowType:     throwType,
				Pure:          n.Pure,
				Lambda:        n.Lambda,
				Body:          body,
			}
		},
	)
}

func (n *ClosureLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ClosureLiteralNode", env)
}

func (n *ClosureLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, param := range n.Parameters {
		if param.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.ReturnType != nil {
		if n.ReturnType.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.ThrowType != nil {
		if n.ThrowType.traverse(n, enter, leave) == TraverseBreak {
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

func (n *ClosureLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	params, err := traverseMapSlice(n.Parameters, n, fn)
	if err != nil {
		return nil, err
	}

	var retType TypeNode
	if n.ReturnType != nil {
		mapped, err := n.ReturnType.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		retType = mapped.(TypeNode)
	}

	var throwType TypeNode
	if n.ThrowType != nil {
		mapped, err := n.ThrowType.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		throwType = mapped.(TypeNode)
	}

	body, err := traverseMapSlice(n.Body, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewClosureLiteralNode(n.loc, params, retType, throwType, body, n.Lambda, n.Pure)

	return fn(newNode, parent)
}

func (n *ClosureLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ClosureLiteralNode)
	if !ok {
		return false
	}

	if len(n.Parameters) != len(o.Parameters) ||
		len(n.Body) != len(o.Body) {
		return false
	}

	if n.ReturnType == o.ReturnType {
	} else if n.ReturnType == nil || o.ReturnType == nil {
		return false
	} else if !n.ReturnType.Equal(value.Ref(o.ReturnType)) {
		return false
	}

	if n.ThrowType == o.ThrowType {
	} else if n.ThrowType == nil || o.ThrowType == nil {
		return false
	} else if !n.ThrowType.Equal(value.Ref(o.ThrowType)) {
		return false
	}

	for i, param := range n.Parameters {
		if !param.Equal(value.Ref(o.Parameters[i])) {
			return false
		}
	}

	for i, stmt := range n.Body {
		if !stmt.Equal(value.Ref(o.Body[i])) {
			return false
		}
	}

	return n.loc.Equal(o.loc) && n.Lambda == o.Lambda && n.Pure == o.Pure
}

func (n *ClosureLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ClosureLiteralNode)
	if !ok {
		return false
	}

	if len(n.Parameters) != len(o.Parameters) ||
		len(n.Body) != len(o.Body) {
		return false
	}

	if n.ReturnType == o.ReturnType {
	} else if n.ReturnType == nil || o.ReturnType == nil {
		return false
	} else if !n.ReturnType.LaxEqual(value.Ref(o.ReturnType)) {
		return false
	}

	if n.ThrowType == o.ThrowType {
	} else if n.ThrowType == nil || o.ThrowType == nil {
		return false
	} else if !n.ThrowType.LaxEqual(value.Ref(o.ThrowType)) {
		return false
	}

	for i, param := range n.Parameters {
		if !param.LaxEqual(value.Ref(o.Parameters[i])) {
			return false
		}
	}

	for i, stmt := range n.Body {
		if !stmt.LaxEqual(value.Ref(o.Body[i])) {
			return false
		}
	}

	return n.Lambda == o.Lambda && n.Pure == o.Pure
}

func (n *ClosureLiteralNode) String() string {
	var buff strings.Builder

	if n.Pure {
		buff.WriteString("pure ")
	}
	buff.WriteString("|")
	for i, param := range n.Parameters {
		if i != 0 {
			buff.WriteString(", ")
		}
		buff.WriteString(param.String())
	}
	buff.WriteRune('|')

	if n.ReturnType != nil {
		buff.WriteString(": ")
		buff.WriteString(n.ReturnType.String())
	}

	if n.ThrowType != nil {
		buff.WriteString(" ! ")
		buff.WriteString(n.ThrowType.String())
	}

	if n.Lambda {
		buff.WriteString(" ~>")
	} else {
		buff.WriteString(" ->")
	}

	if len(n.Body) == 1 {
		buff.WriteRune(' ')
		then := n.Body[0]
		parens := ExpressionPrecedence(n) > StatementPrecedence(then)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(then.String())
		if parens {
			buff.WriteRune(')')
		}
	} else {
		buff.WriteRune('\n')
		for _, stmt := range n.Body {
			indent.IndentString(&buff, stmt.String(), 1)
			buff.WriteRune('\n')
		}
		buff.WriteString("end")
	}

	return buff.String()
}

func (*ClosureLiteralNode) IsStatic() bool {
	return false
}

// Create a new closure expression node eg. `|i| -> println(i)`
func NewClosureLiteralNode(loc *position.Location, params []ParameterNode, retType TypeNode, throwType TypeNode, body []StatementNode, lambda bool, pure bool) *ClosureLiteralNode {
	return &ClosureLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Parameters:    params,
		ReturnType:    retType,
		ThrowType:     throwType,
		Body:          body,
		Lambda:        lambda,
		Pure:          pure,
	}
}

func (*ClosureLiteralNode) Class() *value.Class {
	return value.ClosureLiteralNodeClass
}

func (*ClosureLiteralNode) DirectClass() *value.Class {
	return value.ClosureLiteralNodeClass
}

func (n *ClosureLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ClosureLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  parameters: %[")
	if len(n.Parameters) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Parameters {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  return_type: ")
	if n.ReturnType == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.ReturnType.Inspect(), 1)
	}

	buff.WriteString(",\n  throw_type: ")
	if n.ThrowType == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.ThrowType.Inspect(), 1)
	}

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

	fmt.Fprintf(&buff, ",\n  lambda: %t", n.Lambda)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *ClosureLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ClosureLiteralNode) Error() string {
	return n.Inspect()
}
