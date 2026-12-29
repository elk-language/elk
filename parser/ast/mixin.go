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

// Represents a mixin declaration eg. `mixin Foo; end`
type MixinDeclarationNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Abstract              bool
	HasDefer              bool
	Constant              ExpressionNode      // The constant that will hold the mixin value
	TypeParameters        []TypeParameterNode // Generic type variable definitions
	Body                  []StatementNode     // body of the mixin
	IncludesAndImplements []ExpressionNode
	Bytecode              value.Method
}

func (n *MixinDeclarationNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var constant ExpressionNode
			if n.Constant != nil {
				constant = n.Constant.splice(loc, args, newFlags).(ExpressionNode)
			}

			typeParams := SpliceSlice(n.TypeParameters, loc, args, newFlags)
			body := SpliceSlice(n.Body, loc, args, newFlags)
			includes := SpliceSlice(n.IncludesAndImplements, loc, args, newFlags)

			return &MixinDeclarationNode{
				TypedNodeBase:          TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				DocCommentableNodeBase: n.DocCommentableNodeBase,
				HasDefer:               n.HasDefer,
				Abstract:               n.Abstract,
				Constant:               constant,
				TypeParameters:         typeParams,
				Body:                   body,
				IncludesAndImplements:  includes,
				Bytecode:               n.Bytecode,
			}
		},
	)
}

func (n *MixinDeclarationNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::MixinDeclarationNode", env)
}

func (n *MixinDeclarationNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

	for _, stmt := range n.Body {
		if stmt.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *MixinDeclarationNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	body, err := traverseMapSlice(n.Body, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewMixinDeclarationNode(n.loc, n.DocComment(), n.Abstract, constant, typeParams, body)

	return fn(newNode, parent)
}

func (n *MixinDeclarationNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*MixinDeclarationNode)
	if !ok {
		return false
	}

	if n.Abstract != o.Abstract ||
		!n.loc.Equal(o.loc) ||
		n.comment != o.comment {
		return false
	}

	if n.Constant == o.Constant {
	} else if n.Constant == nil || o.Constant == nil {
		return false
	} else if !n.Constant.Equal(value.Ref(o.Constant)) {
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

	return true
}

func (n *MixinDeclarationNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*MixinDeclarationNode)
	if !ok {
		return false
	}

	if n.Abstract != o.Abstract ||
		n.comment != o.comment {
		return false
	}

	if n.Constant == o.Constant {
	} else if n.Constant == nil || o.Constant == nil {
		return false
	} else if !n.Constant.LaxEqual(value.Ref(o.Constant)) {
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

func (n *MixinDeclarationNode) String() string {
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

	buff.WriteString("mixin ")
	buff.WriteString(n.Constant.String())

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

	if len(n.Body) == 0 {
		buff.WriteString("; end")
		return buff.String()
	}

	buff.WriteString("\n")
	for _, stmt := range n.Body {
		indent.IndentString(&buff, stmt.String(), 1)
		buff.WriteString("\n")
	}
	buff.WriteString("end")

	return buff.String()
}

func (*MixinDeclarationNode) SkipTypechecking() bool {
	return false
}

func (*MixinDeclarationNode) IsStatic() bool {
	return false
}

// Create a new mixin declaration node eg. `mixin Foo; end`
func NewMixinDeclarationNode(
	loc *position.Location,
	docComment string,
	abstract bool,
	constant ExpressionNode,
	typeParams []TypeParameterNode,
	body []StatementNode,
) *MixinDeclarationNode {

	return &MixinDeclarationNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		DocCommentableNodeBase: DocCommentableNodeBase{
			comment: docComment,
		},
		Abstract:       abstract,
		Constant:       constant,
		TypeParameters: typeParams,
		Body:           body,
	}
}

func (*MixinDeclarationNode) Class() *value.Class {
	return value.MixinDeclarationNodeClass
}

func (*MixinDeclarationNode) DirectClass() *value.Class {
	return value.MixinDeclarationNodeClass
}

func (n *MixinDeclarationNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::MixinDeclarationNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	fmt.Fprintf(&buff, ",\n  abstract: %t", n.Abstract)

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

func (n *MixinDeclarationNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *MixinDeclarationNode) Error() string {
	return n.Inspect()
}
