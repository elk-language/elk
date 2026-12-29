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

// Represents a class declaration eg. `class Foo; end`
type ClassDeclarationNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Abstract       bool
	Sealed         bool
	Primitive      bool
	Immutable      bool
	NoInit         bool
	HasDefer       bool
	Constant       ExpressionNode      // The constant that will hold the class value
	TypeParameters []TypeParameterNode // Generic type variable definitions
	Superclass     ExpressionNode      // the super/parent class of this class
	Body           []StatementNode     // body of the class
	Bytecode       value.Method
}

func (n *ClassDeclarationNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var constant ExpressionNode
			if n.Constant != nil {
				constant = n.Constant.splice(loc, args, newFlags).(ExpressionNode)
			}

			typeParams := SpliceSlice(n.TypeParameters, loc, args, newFlags)

			var superclass ExpressionNode
			if n.Superclass != nil {
				superclass = n.Superclass.splice(loc, args, newFlags).(ExpressionNode)
			}

			body := SpliceSlice(n.Body, loc, args, newFlags)

			return &ClassDeclarationNode{
				TypedNodeBase:  TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Abstract:       n.Abstract,
				Sealed:         n.Sealed,
				Primitive:      n.Primitive,
				Immutable:      n.Immutable,
				NoInit:         n.NoInit,
				HasDefer:       n.HasDefer,
				Constant:       constant,
				TypeParameters: typeParams,
				Superclass:     superclass,
				Body:           body,
				Bytecode:       n.Bytecode,
			}
		},
	)
}

func (n *ClassDeclarationNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ClassDeclarationNode", env)
}

func (n *ClassDeclarationNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Constant != nil {
		if n.Constant.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	for _, param := range n.TypeParameters {
		if param.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Superclass != nil {
		if n.Superclass.traverse(n, enter, leave) == TraverseBreak {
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

func (n *ClassDeclarationNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	var constant ExpressionNode
	if n.Constant != nil {
		mapped, err := n.Constant.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		constant = mapped.(ExpressionNode)
	}

	typeParams, err := traverseMapSlice(n.TypeParameters, n, fn)
	if err != nil {
		return nil, err
	}

	var superclass ExpressionNode
	if n.Superclass != nil {
		mapped, err := n.Superclass.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		superclass = mapped.(ExpressionNode)
	}

	body, err := traverseMapSlice(n.Body, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewClassDeclarationNode(
		n.loc,
		n.DocComment(),
		n.Abstract,
		n.Sealed,
		n.Primitive,
		n.NoInit,
		n.Immutable,
		constant,
		typeParams,
		superclass,
		body,
	)

	return fn(newNode, parent)
}

func (n *ClassDeclarationNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ClassDeclarationNode)
	if !ok {
		return false
	}

	if n.Abstract != o.Abstract ||
		n.Sealed != o.Sealed ||
		n.Primitive != o.Primitive ||
		n.Immutable != o.Immutable ||
		n.NoInit != o.NoInit {
		return false
	}

	if n.Constant == o.Constant {
	} else if n.Constant == nil || o.Constant == nil {
		return false
	} else if !n.Constant.Equal(value.Ref(o.Constant)) {
		return false
	}

	if n.Superclass == o.Superclass {
	} else if n.Superclass == nil || o.Superclass == nil {
		return false
	} else if !n.Superclass.Equal(value.Ref(o.Superclass)) {
		return false
	}

	if len(n.TypeParameters) != len(o.TypeParameters) ||
		len(n.Body) != len(o.Body) {
		return false
	}

	for i, param := range n.TypeParameters {
		if !param.Equal(value.Ref(o.TypeParameters[i])) {
			return false
		}
	}

	for i, stmt := range n.Body {
		if !stmt.Equal(value.Ref(o.Body[i])) {
			return false
		}
	}

	return n.loc.Equal(o.loc)
}

func (n *ClassDeclarationNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ClassDeclarationNode)
	if !ok {
		return false
	}

	if n.Abstract != o.Abstract ||
		n.Sealed != o.Sealed ||
		n.Primitive != o.Primitive ||
		n.Immutable != o.Immutable ||
		n.NoInit != o.NoInit {
		return false
	}

	if n.Constant == o.Constant {
	} else if n.Constant == nil || o.Constant == nil {
		return false
	} else if !n.Constant.LaxEqual(value.Ref(o.Constant)) {
		return false
	}

	if n.Superclass == o.Superclass {
	} else if n.Superclass == nil || o.Superclass == nil {
		return false
	} else if !n.Superclass.LaxEqual(value.Ref(o.Superclass)) {
		return false
	}

	if len(n.TypeParameters) != len(o.TypeParameters) ||
		len(n.Body) != len(o.Body) {
		return false
	}

	for i, param := range n.TypeParameters {
		if !param.LaxEqual(value.Ref(o.TypeParameters[i])) {
			return false
		}
	}

	for i, stmt := range n.Body {
		if !stmt.LaxEqual(value.Ref(o.Body[i])) {
			return false
		}
	}

	return true
}

func (n *ClassDeclarationNode) String() string {
	var buff strings.Builder

	doc := n.DocComment()
	if len(doc) > 0 {
		buff.WriteString("##[\n")
		indent.IndentString(&buff, doc, 1)
		buff.WriteString("\n]##\n")
	}

	if n.Abstract {
		buff.WriteString("abstract ")
	}

	if n.Immutable {
		buff.WriteString("immutable ")
	}

	if n.Sealed {
		buff.WriteString("sealed ")
	}

	if n.Primitive {
		buff.WriteString("primitive ")
	}

	if n.NoInit {
		buff.WriteString("noinit ")
	}

	buff.WriteString("class")
	if n.Constant != nil {
		buff.WriteRune(' ')
		buff.WriteString(n.Constant.String())
	}

	if len(n.TypeParameters) > 0 {
		buff.WriteRune('[')
		for i, param := range n.TypeParameters {
			if i > 0 {
				buff.WriteString(", ")
			}
			buff.WriteString(param.String())
		}
		buff.WriteRune(']')
	}

	if n.Superclass != nil {
		buff.WriteString(" < ")
		buff.WriteString(n.Superclass.String())
	}

	if len(n.Body) == 0 {
		buff.WriteString("; end")
		return buff.String()
	}

	buff.WriteRune('\n')
	for _, stmt := range n.Body {
		indent.IndentString(&buff, stmt.String(), 1)
		buff.WriteRune('\n')
	}

	buff.WriteString("end")

	return buff.String()
}

func (*ClassDeclarationNode) SkipTypechecking() bool {
	return false
}

func (*ClassDeclarationNode) IsStatic() bool {
	return false
}

// Create a new class declaration node eg. `class Foo; end`
func NewClassDeclarationNode(
	loc *position.Location,
	docComment string,
	abstract bool,
	sealed bool,
	primitive bool,
	noinit bool,
	immutable bool,
	constant ExpressionNode,
	typeParams []TypeParameterNode,
	superclass ExpressionNode,
	body []StatementNode,
) *ClassDeclarationNode {

	return &ClassDeclarationNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		DocCommentableNodeBase: DocCommentableNodeBase{
			comment: docComment,
		},
		Abstract:       abstract,
		Sealed:         sealed,
		Primitive:      primitive,
		NoInit:         noinit,
		Immutable:      immutable,
		Constant:       constant,
		TypeParameters: typeParams,
		Superclass:     superclass,
		Body:           body,
	}
}

func (*ClassDeclarationNode) Class() *value.Class {
	return value.ClassDeclarationNodeClass
}

func (*ClassDeclarationNode) DirectClass() *value.Class {
	return value.ClassDeclarationNodeClass
}

func (n *ClassDeclarationNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ClassDeclarationNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	fmt.Fprintf(&buff, ",\n  abstract: %t", n.Abstract)
	fmt.Fprintf(&buff, ",\n  immutable: %t", n.Immutable)
	fmt.Fprintf(&buff, ",\n  sealed: %t", n.Sealed)
	fmt.Fprintf(&buff, ",\n  primitive: %t", n.Primitive)
	fmt.Fprintf(&buff, ",\n  noinit: %t", n.NoInit)

	buff.WriteString(",\n  doc_comment: ")
	indent.IndentStringFromSecondLine(&buff, value.String(n.DocComment()).Inspect(), 1)

	buff.WriteString(",\n  constant: ")
	if n.Constant == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Constant.Inspect(), 1)
	}

	buff.WriteString(",\n  type_parameters: %[")
	if len(n.TypeParameters) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.TypeParameters {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  superclass: ")
	if n.Superclass == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Superclass.Inspect(), 1)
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

	buff.WriteString("\n}")

	return buff.String()
}

func (n *ClassDeclarationNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ClassDeclarationNode) Error() string {
	return n.Inspect()
}
