package ast

import (
	"fmt"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/token"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
)

// Represents a syntax error.
type InvalidNode struct {
	NodeBase
	Token     *token.Token
	prepended bool
}

func IsInvalid(node Node) bool {
	_, ok := node.(*InvalidNode)
	return ok
}

func (n *InvalidNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &InvalidNode{
				NodeBase:  NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Token:     n.Token.Splice(loc, newFlags),
				prepended: n.prepended,
			}
		},
	)
}

func (n *InvalidNode) Prepended() bool {
	return n.prepended
}

func (n *InvalidNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *InvalidNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::InvalidNode", env)
}

func (n *InvalidNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	return leave(n, parent)
}

func (n *InvalidNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewInvalidNode(n.loc, n.Token)

	return fn(newNode, parent)
}

func (n *InvalidNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*InvalidNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc) &&
		n.Token.Equal(o.Token)
}

func (n *InvalidNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*InvalidNode)
	if !ok {
		return false
	}

	return n.Token.LaxEqual(o.Token)
}

func (n *InvalidNode) String() string {
	return "<invalid>"
}

func (*InvalidNode) SetType(types.Type) {}

func (*InvalidNode) IsStatic() bool {
	return false
}

func (*InvalidNode) IsOptional() bool {
	return false
}

func (*InvalidNode) Class() *value.Class {
	return value.InvalidNodeClass
}

func (*InvalidNode) DirectClass() *value.Class {
	return value.InvalidNodeClass
}

func (n *InvalidNode) Inspect() string {
	return fmt.Sprintf(
		"Std::Elk::AST::InvalidNode{span: %s, token: %s}",
		(*value.Location)(n.loc).Inspect(),
		(*value.Token)(n.Token).Inspect(),
	)
}

func (n *InvalidNode) ToValue() value.Value {
	return value.Ref(n)
}

func (p *InvalidNode) Error() string {
	return p.Inspect()
}

// Create a new invalid node.
func NewInvalidNode(loc *position.Location, tok *token.Token) *InvalidNode {
	return &InvalidNode{
		NodeBase: NodeBase{loc: loc},
		Token:    tok,
	}
}

func NewInvalidExpressionNode(loc *position.Location, tok *token.Token) ExpressionNode {
	return NewInvalidNode(loc, tok)
}

func NewInvalidPatternNode(loc *position.Location, tok *token.Token) PatternNode {
	return NewInvalidNode(loc, tok)
}

func NewInvalidLiteralPatternNode(loc *position.Location, tok *token.Token) LiteralPatternNode {
	return NewInvalidNode(loc, tok)
}
