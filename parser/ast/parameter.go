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

// All nodes that should be valid in parameter declaration lists
// of methods or functions should implement this interface.
type ParameterNode interface {
	Node
	parameterNode()
	IsOptional() bool
}

func (*InvalidNode) parameterNode()            {}
func (*MacroArgumentNode) parameterNode()      {}
func (*FormalParameterNode) parameterNode()    {}
func (*MethodParameterNode) parameterNode()    {}
func (*SignatureParameterNode) parameterNode() {}
func (*AttributeParameterNode) parameterNode() {}

// checks whether the given parameter is a positional rest parameter.
func IsPositionalRestParam(p ParameterNode) bool {
	switch param := p.(type) {
	case *MethodParameterNode:
		return param.Kind == PositionalRestParameterKind
	case *FormalParameterNode:
		return param.Kind == PositionalRestParameterKind
	case *SignatureParameterNode:
		return param.Kind == PositionalRestParameterKind
	default:
		return false
	}
}

// checks whether the given parameter is a named rest parameter.
func IsNamedRestParam(p ParameterNode) bool {
	switch param := p.(type) {
	case *MethodParameterNode:
		return param.Kind == NamedRestParameterKind
	case *FormalParameterNode:
		return param.Kind == NamedRestParameterKind
	case *SignatureParameterNode:
		return param.Kind == NamedRestParameterKind
	default:
		return false
	}
}

// Indicates whether the parameter is a rest param
type ParameterKind uint8

const (
	NormalParameterKind ParameterKind = iota
	PositionalRestParameterKind
	NamedRestParameterKind
)

// Represents a formal parameter in function or struct declarations eg. `foo: String = 'bar'`
type FormalParameterNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Name        IdentifierNode // name of the variable
	TypeNode    TypeNode       // type of the variable
	Initialiser ExpressionNode // value assigned to the variable
	Kind        ParameterKind
}

func (n *FormalParameterNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var typeNode TypeNode
			if n.TypeNode != nil {
				typeNode = n.TypeNode.splice(loc, args, newFlags).(TypeNode)
			}

			var init ExpressionNode
			if n.Initialiser != nil {
				init = n.Initialiser.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &FormalParameterNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				comment:       n.comment,
				Name:          n.Name.splice(loc, args, newFlags).(IdentifierNode),
				TypeNode:      typeNode,
				Initialiser:   init,
				Kind:          n.Kind,
			}
		},
	)
}

func (n *FormalParameterNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::FormalParameterNode", env)
}

func (n *FormalParameterNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *FormalParameterNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewFormalParameterNode(n.loc, name.(IdentifierNode), typ, init, n.Kind)

	return fn(newNode, parent)
}

// Equal checks if the given FormalParameterNode is equal to another value.
func (n *FormalParameterNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*FormalParameterNode)
	if !ok {
		return false
	}

	if !n.Name.Equal(value.Ref(o.Name)) || n.Kind != o.Kind {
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

	return n.loc.Equal(o.loc)
}

func (n *FormalParameterNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*FormalParameterNode)
	if !ok {
		return false
	}

	if !n.Name.LaxEqual(value.Ref(o.Name)) || n.Kind != o.Kind {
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

// String returns a string representation of the FormalParameterNode.
func (f *FormalParameterNode) String() string {
	var buff strings.Builder

	buff.WriteString(f.Name.String())

	if f.TypeNode != nil {
		buff.WriteString(": ")
		buff.WriteString(f.TypeNode.String())
	}

	if f.Initialiser != nil {
		buff.WriteString(" = ")
		buff.WriteString(f.Initialiser.String())
	}

	return buff.String()
}

func (*FormalParameterNode) IsStatic() bool {
	return false
}

func (f *FormalParameterNode) IsOptional() bool {
	return f.Initialiser != nil
}

// Create a new formal parameter node eg. `foo: String = 'bar'`
func NewFormalParameterNode(loc *position.Location, name IdentifierNode, typ TypeNode, init ExpressionNode, kind ParameterKind) *FormalParameterNode {
	return &FormalParameterNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Name:          name,
		TypeNode:      typ,
		Initialiser:   init,
		Kind:          kind,
	}
}

func (*FormalParameterNode) Class() *value.Class {
	return value.FormalParameterNodeClass
}

func (*FormalParameterNode) DirectClass() *value.Class {
	return value.FormalParameterNodeClass
}

func (n *FormalParameterNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::FormalParameterNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

	buff.WriteString(",\n  kind: ")
	buff.WriteString(value.UInt8(n.Kind).Inspect())

	buff.WriteString("\n}")

	return buff.String()
}

func (n *FormalParameterNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *FormalParameterNode) Error() string {
	return n.Inspect()
}

// Represents a formal parameter in method declarations eg. `foo: String = 'bar'`
type MethodParameterNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Name                IdentifierNode // name of the variable
	TypeNode            TypeNode       // type of the variable
	Initialiser         ExpressionNode // value assigned to the variable
	SetInstanceVariable bool           // whether an instance variable with this name gets automatically assigned
	Kind                ParameterKind
}

func (n *MethodParameterNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var typeNode TypeNode
			if n.TypeNode != nil {
				typeNode = n.TypeNode.splice(loc, args, newFlags).(TypeNode)
			}

			var init ExpressionNode
			if n.Initialiser != nil {
				init = n.Initialiser.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &MethodParameterNode{
				comment:             n.comment,
				TypedNodeBase:       TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Name:                n.Name.splice(loc, args, newFlags).(IdentifierNode),
				TypeNode:            typeNode,
				Initialiser:         init,
				SetInstanceVariable: n.SetInstanceVariable,
				Kind:                n.Kind,
			}
		},
	)
}

func (n *MethodParameterNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::MethodParameterNode", env)
}

func (n *MethodParameterNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *MethodParameterNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewMethodParameterNode(
		n.loc,
		name.(IdentifierNode),
		n.SetInstanceVariable,
		typ,
		init,
		n.Kind,
	)

	return fn(newNode, parent)
}

func (n *MethodParameterNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*MethodParameterNode)
	if !ok {
		return false
	}

	if n.Initialiser == o.Initialiser {
	} else if n.Initialiser == nil || o.Initialiser == nil {
		return false
	} else if !n.Initialiser.Equal(value.Ref(o.Initialiser)) {
		return false
	}

	if n.TypeNode == o.TypeNode {
	} else if n.TypeNode == nil || o.TypeNode == nil {
		return false
	} else if !n.TypeNode.Equal(value.Ref(o.TypeNode)) {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Name.Equal(value.Ref(o.Name)) &&
		n.SetInstanceVariable == o.SetInstanceVariable &&
		n.Kind == o.Kind
}

func (n *MethodParameterNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*MethodParameterNode)
	if !ok {
		return false
	}

	if n.Initialiser == o.Initialiser {
	} else if n.Initialiser == nil || o.Initialiser == nil {
		return false
	} else if !n.Initialiser.LaxEqual(value.Ref(o.Initialiser)) {
		return false
	}

	if n.TypeNode == o.TypeNode {
	} else if n.TypeNode == nil || o.TypeNode == nil {
		return false
	} else if !n.TypeNode.LaxEqual(value.Ref(o.TypeNode)) {
		return false
	}

	return n.Name.LaxEqual(value.Ref(o.Name)) &&
		n.SetInstanceVariable == o.SetInstanceVariable &&
		n.Kind == o.Kind
}

func (n *MethodParameterNode) String() string {
	var buff strings.Builder

	switch n.Kind {
	case PositionalRestParameterKind:
		buff.WriteRune('*')
	case NamedRestParameterKind:
		buff.WriteString("**")
	}

	if n.SetInstanceVariable {
		buff.WriteRune('@')
	}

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

func (*MethodParameterNode) IsStatic() bool {
	return false
}

func (f *MethodParameterNode) IsOptional() bool {
	return f.Initialiser != nil
}

func (*MethodParameterNode) Class() *value.Class {
	return value.MethodParameterNodeClass
}

func (*MethodParameterNode) DirectClass() *value.Class {
	return value.MethodParameterNodeClass
}

func (n *MethodParameterNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::MethodParameterNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

	buff.WriteString(",\n  kind: ")
	buff.WriteString(value.UInt8(n.Kind).Inspect())

	buff.WriteString("\n}")

	return buff.String()
}

func (n *MethodParameterNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *MethodParameterNode) Error() string {
	return n.Inspect()
}

// Create a new formal parameter node eg. `foo: String = 'bar'`
func NewMethodParameterNode(loc *position.Location, name IdentifierNode, setIvar bool, typ TypeNode, init ExpressionNode, kind ParameterKind) *MethodParameterNode {
	return &MethodParameterNode{
		TypedNodeBase:       TypedNodeBase{loc: loc},
		SetInstanceVariable: setIvar,
		Name:                name,
		TypeNode:            typ,
		Initialiser:         init,
		Kind:                kind,
	}
}

// Represents a signature parameter in method and function signatures eg. `foo?: String`
type SignatureParameterNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Name     IdentifierNode // name of the variable
	TypeNode TypeNode       // type of the variable
	Optional bool           // whether this parameter is optional
	Kind     ParameterKind
}

func (n *SignatureParameterNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var typeNode TypeNode
			if n.TypeNode != nil {
				typeNode = n.TypeNode.splice(loc, args, newFlags).(TypeNode)
			}

			return &SignatureParameterNode{
				comment:       n.comment,
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Name:          n.Name.splice(loc, args, newFlags).(IdentifierNode),
				TypeNode:      typeNode,
				Optional:      n.Optional,
				Kind:          n.Kind,
			}
		},
	)
}

func (n *SignatureParameterNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SignatureParameterNode", env)
}

func (n *SignatureParameterNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

	return leave(n, parent)
}

func (n *SignatureParameterNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewSignatureParameterNode(n.loc, name.(IdentifierNode), typ, n.Optional, n.Kind)

	return fn(newNode, parent)
}

func (n *SignatureParameterNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SignatureParameterNode)
	if !ok {
		return false
	}

	if n.TypeNode == o.TypeNode {
	} else if n.TypeNode == nil || o.TypeNode == nil {
		return false
	} else if !n.TypeNode.Equal(value.Ref(o.TypeNode)) {
		return false
	}

	return n.Name.Equal(value.Ref(o.Name)) &&
		n.Optional == o.Optional &&
		n.Kind == o.Kind &&
		n.loc.Equal(o.loc)
}

func (n *SignatureParameterNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SignatureParameterNode)
	if !ok {
		return false
	}

	if n.TypeNode == o.TypeNode {
	} else if n.TypeNode == nil || o.TypeNode == nil {
		return false
	} else if !n.TypeNode.LaxEqual(value.Ref(o.TypeNode)) {
		return false
	}

	return n.Name.LaxEqual(value.Ref(o.Name)) &&
		n.Optional == o.Optional &&
		n.Kind == o.Kind
}

func (n *SignatureParameterNode) String() string {
	var buff strings.Builder

	buff.WriteString(n.Name.String())

	if n.Optional {
		buff.WriteRune('?')
	}

	if n.TypeNode != nil {
		buff.WriteString(": ")
		buff.WriteString(n.TypeNode.String())
	}

	return buff.String()
}

func (*SignatureParameterNode) IsStatic() bool {
	return false
}

func (f *SignatureParameterNode) IsOptional() bool {
	return f.Optional
}

func (*SignatureParameterNode) Class() *value.Class {
	return value.SignatureParameterNodeClass
}

func (*SignatureParameterNode) DirectClass() *value.Class {
	return value.SignatureParameterNodeClass
}

func (n *SignatureParameterNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SignatureParameterNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  name: ")
	indent.IndentStringFromSecondLine(&buff, n.Name.Inspect(), 1)

	buff.WriteString(",\n  type_node: ")
	if n.TypeNode == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.TypeNode.Inspect(), 1)
	}

	fmt.Fprintf(&buff, ",\n  optional: %t", n.Optional)

	buff.WriteString(",\n  kind: ")
	buff.WriteString(value.UInt8(n.Kind).Inspect())

	buff.WriteString("\n}")

	return buff.String()
}

func (n *SignatureParameterNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SignatureParameterNode) Error() string {
	return n.Inspect()
}

// Create a new signature parameter node eg. `foo?: String`
func NewSignatureParameterNode(loc *position.Location, name IdentifierNode, typ TypeNode, opt bool, kind ParameterKind) *SignatureParameterNode {
	return &SignatureParameterNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Name:          name,
		TypeNode:      typ,
		Optional:      opt,
		Kind:          kind,
	}
}

// Represents an attribute declaration in getters, setters and accessors eg. `foo: String`
type AttributeParameterNode struct {
	TypedNodeBase
	DocCommentableNodeBase
	Name        IdentifierNode // name of the variable
	TypeNode    TypeNode       // type of the variable
	Initialiser ExpressionNode // value assigned to the variable
}

func (n *AttributeParameterNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			var typeNode TypeNode
			if n.TypeNode != nil {
				typeNode = n.TypeNode.splice(loc, args, newFlags).(TypeNode)
			}

			var init ExpressionNode
			if n.Initialiser != nil {
				init = n.Initialiser.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &AttributeParameterNode{
				comment:       n.comment,
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Name:          n.Name.splice(loc, args, newFlags).(IdentifierNode),
				TypeNode:      typeNode,
				Initialiser:   init,
			}
		},
	)
}

func (n *AttributeParameterNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::AttributeParameterNode", env)
}

func (n *AttributeParameterNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *AttributeParameterNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewAttributeParameterNode(n.loc, name.(IdentifierNode), typ, init)

	return fn(newNode, parent)
}

func (*AttributeParameterNode) IsStatic() bool {
	return false
}

func (a *AttributeParameterNode) IsOptional() bool {
	return a.Initialiser != nil
}

func (*AttributeParameterNode) Class() *value.Class {
	return value.AttributeParameterNodeClass
}

func (*AttributeParameterNode) DirectClass() *value.Class {
	return value.AttributeParameterNodeClass
}

func (n *AttributeParameterNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*AttributeParameterNode)
	if !ok {
		return false
	}

	if !n.loc.Equal(o.loc) {
		return false
	}

	if !n.Name.Equal(value.Ref(o.Name)) {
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

func (n *AttributeParameterNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*AttributeParameterNode)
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

func (n *AttributeParameterNode) String() string {
	var buff strings.Builder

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

func (n *AttributeParameterNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::AttributeParameterNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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
		buff.WriteString(n.Initialiser.Inspect())
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *AttributeParameterNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *AttributeParameterNode) Error() string {
	return n.Inspect()
}

// Create a new attribute declaration in getters, setters and accessors eg. `foo: String`
func NewAttributeParameterNode(loc *position.Location, name IdentifierNode, typ TypeNode, init ExpressionNode) *AttributeParameterNode {
	return &AttributeParameterNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Name:          name,
		TypeNode:      typ,
		Initialiser:   init,
	}
}
