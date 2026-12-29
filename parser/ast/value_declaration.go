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

// Represents a value declaration eg. `val foo: String`
type ValueDeclarationNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Name        IdentifierNode // name of the value
	TypeNode    TypeNode       // type of the value
	Initialiser ExpressionNode // value assigned to the value
}

func (n *ValueDeclarationNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			name := n.Name.splice(loc, args, newFlags).(IdentifierNode)

			var typeNode TypeNode
			if n.TypeNode != nil {
				typeNode = n.TypeNode.splice(loc, args, newFlags).(TypeNode)
			}

			var init ExpressionNode
			if n.Initialiser != nil {
				init = n.Initialiser.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &ValueDeclarationNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Name:          name,
				TypeNode:      typeNode,
				Initialiser:   init,
			}
		},
	)
}

func (n *ValueDeclarationNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ValueDeclarationNode", env)
}

func (n *ValueDeclarationNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Name.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	if n.TypeNode != nil {
		if n.TypeNode.traverse(n, enter, leave) == TraverseBreak {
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

func (n *ValueDeclarationNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	name, err := n.Name.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	var typ TypeNode
	if n.TypeNode != nil {
		mapped, err := n.TypeNode.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		typ = mapped.(TypeNode)
	}

	var init ExpressionNode
	if n.Initialiser != nil {
		mapped, err := n.Initialiser.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		init = mapped.(ExpressionNode)
	}

	newNode := NewValueDeclarationNode(n.loc, name.(IdentifierNode), typ, init)

	return fn(newNode, parent)
}

func (n *ValueDeclarationNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ValueDeclarationNode)
	if !ok {
		return false
	}

	if !n.Name.Equal(value.Ref(o.Name)) ||
		!n.loc.Equal(o.loc) {
		return false
	}

	if n.TypeNode == o.TypeNode {
	} else if n.TypeNode == nil || o.TypeNode == nil {
		return false
	} else if !n.TypeNode.Equal(value.Ref(o.TypeNode)) {
		return false
	}

	if n.Initialiser == o.Initialiser {
	} else if n.Initialiser == nil || o.Initialiser == nil {
		return false
	} else if !n.Initialiser.Equal(value.Ref(o.Initialiser)) {
		return false
	}

	return true
}

func (n *ValueDeclarationNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ValueDeclarationNode)
	if !ok {
		return false
	}

	if !n.Name.LaxEqual(value.Ref(o.Name)) {
		return false
	}

	if n.TypeNode == o.TypeNode {
	} else if n.TypeNode == nil || o.TypeNode == nil {
		return false
	} else if !n.TypeNode.LaxEqual(value.Ref(o.TypeNode)) {
		return false
	}

	if n.Initialiser == o.Initialiser {
	} else if n.Initialiser == nil || o.Initialiser == nil {
		return false
	} else if !n.Initialiser.LaxEqual(value.Ref(o.Initialiser)) {
		return false
	}

	return true
}

func (n *ValueDeclarationNode) String() string {
	var buff strings.Builder

	buff.WriteString("val ")
	buff.WriteString(n.Name.String())

	if n.TypeNode != nil {
		buff.WriteString(": ")
		buff.WriteString(n.TypeNode.String())
	}

	if n.Initialiser != nil {
		buff.WriteString(" = ")
		buff.WriteString(n.Initialiser.String())
	}

	return buff.String()
}

func (*ValueDeclarationNode) IsStatic() bool {
	return false
}

// Create a new value declaration node eg. `val foo: String`
func NewValueDeclarationNode(loc *position.Location, name IdentifierNode, typ TypeNode, init ExpressionNode) *ValueDeclarationNode {
	return &ValueDeclarationNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Name:          name,
		TypeNode:      typ,
		Initialiser:   init,
	}
}

func (*ValueDeclarationNode) Class() *value.Class {
	return value.ValueDeclarationNodeClass
}

func (*ValueDeclarationNode) DirectClass() *value.Class {
	return value.ValueDeclarationNodeClass
}

func (n *ValueDeclarationNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ValueDeclarationNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  name: ")
	indent.IndentStringFromSecondLine(&buff, n.Name.Inspect(), 1)

	buff.WriteString(",\n  type_node: ")
	if n.TypeNode == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.TypeNode.Inspect(), 1)
	}

	buff.WriteString(",\n  initialiser: ")
	if n.Initialiser == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Initialiser.Inspect(), 1)
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *ValueDeclarationNode) ToValue() value.Value {
	return value.Ref(n)
}

func (v *ValueDeclarationNode) Error() string {
	return v.Inspect()
}
