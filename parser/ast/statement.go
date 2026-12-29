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

// Represents a single statement, so for example
// a single valid "line" of Elk code.
// Usually its an expression optionally terminated with a newline or a semicolon.
type StatementNode interface {
	Node
	SetPrepended(bool)
	Prepended() bool
	statementNode()
}

func (*InvalidNode) statementNode()             {}
func (*ExpressionStatementNode) statementNode() {}
func (*EmptyStatementNode) statementNode()      {}
func (*ImportStatementNode) statementNode()     {}
func (*ParameterStatementNode) statementNode()  {}
func (*TypeStatementNode) statementNode()       {}
func (*PatternStatementNode) statementNode()    {}

// Expression optionally terminated with a newline or a semicolon.
type ExpressionStatementNode struct {
	NodeBase
	Expression ExpressionNode
	prepended  bool
}

func (n *ExpressionStatementNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &ExpressionStatementNode{
				NodeBase:   NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Expression: n.Expression.splice(loc, args, newFlags).(ExpressionNode),
				prepended:  n.prepended,
			}
		},
	)
}

func (n *ExpressionStatementNode) Prepended() bool {
	return n.prepended
}

func (n *ExpressionStatementNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *ExpressionStatementNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ExpressionStatementNode", env)
}

func (n *ExpressionStatementNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *ExpressionStatementNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	expr, err := n.Expression.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewExpressionStatementNode(n.loc, expr.(ExpressionNode))

	return fn(newNode, parent)
}

func (e *ExpressionStatementNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ExpressionStatementNode)
	if !ok {
		return false
	}

	return o.loc.Equal(o.loc) &&
		e.Expression.Equal(value.Ref(o.Expression))
}

func (e *ExpressionStatementNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ExpressionStatementNode)
	if !ok {
		return false
	}

	return e.Expression.LaxEqual(value.Ref(o.Expression))
}

// Return a string representation of the node.
func (e *ExpressionStatementNode) String() string {
	return e.Expression.String()
}

func (e *ExpressionStatementNode) IsStatic() bool {
	return e.Expression.IsStatic()
}

func (e *ExpressionStatementNode) Class() *value.Class {
	return value.ExpressionStatementNodeClass
}

func (e *ExpressionStatementNode) DirectClass() *value.Class {
	return value.ExpressionStatementNodeClass
}

func (n *ExpressionStatementNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ExpressionStatementNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  expression: ")
	indent.IndentStringFromSecondLine(&buff, n.Expression.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *ExpressionStatementNode) ToValue() value.Value {
	return value.Ref(n)
}

func (e *ExpressionStatementNode) Error() string {
	return e.Inspect()
}

// Create a new expression statement node eg. `5 * 2\n`
func NewExpressionStatementNode(loc *position.Location, expr ExpressionNode) *ExpressionStatementNode {
	return &ExpressionStatementNode{
		NodeBase:   NodeBase{loc: loc},
		Expression: expr,
	}
}

// Same as [NewExpressionStatementNode] but returns an interface
func NewExpressionStatementNodeI(loc *position.Location, expr ExpressionNode) StatementNode {
	return &ExpressionStatementNode{
		NodeBase:   NodeBase{loc: loc},
		Expression: expr,
	}
}

// Represents an empty statement eg. a statement with only a semicolon or a newline.
type EmptyStatementNode struct {
	NodeBase
	prepended bool
}

func (n *EmptyStatementNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &EmptyStatementNode{
				NodeBase:  NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				prepended: n.prepended,
			}
		},
	)
}

func (n *EmptyStatementNode) Prepended() bool {
	return n.prepended
}

func (n *EmptyStatementNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *EmptyStatementNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::EmptyStatementNode", env)
}

func (n *EmptyStatementNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *EmptyStatementNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	newNode := NewEmptyStatementNode(n.loc)

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *EmptyStatementNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*EmptyStatementNode)
	if !ok {
		return false
	}

	return n.loc.Equal(o.loc)
}

func (n *EmptyStatementNode) LaxEqual(other value.Value) bool {
	_, ok := other.SafeAsReference().(*EmptyStatementNode)
	if !ok {
		return false
	}

	return true
}

// Return a string representation of the node.
func (n *EmptyStatementNode) String() string {
	return ""
}

func (*EmptyStatementNode) IsStatic() bool {
	return false
}

func (e *EmptyStatementNode) Class() *value.Class {
	return value.EmptyStatementNodeClass
}

func (e *EmptyStatementNode) DirectClass() *value.Class {
	return value.EmptyStatementNodeClass
}

func (e *EmptyStatementNode) Inspect() string {
	return fmt.Sprintf("Std::Elk::AST::EmptyStatementNode{location: %s}", (*value.Location)(e.loc).Inspect())
}

func (n *EmptyStatementNode) ToValue() value.Value {
	return value.Ref(n)
}

func (e *EmptyStatementNode) Error() string {
	return e.Inspect()
}

// Create a new empty statement node.
func NewEmptyStatementNode(loc *position.Location) *EmptyStatementNode {
	return &EmptyStatementNode{
		NodeBase: NodeBase{loc: loc},
	}
}

// Represents an import statement eg. `import "./foo/bar.elk"`
type ImportStatementNode struct {
	NodeBase
	Path      StringLiteralNode
	FsPaths   []string // resolved file system paths
	prepended bool
}

func (n *ImportStatementNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &ImportStatementNode{
				NodeBase:  NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Path:      n.Path,
				FsPaths:   n.FsPaths,
				prepended: n.prepended,
			}
		},
	)
}

func (n *ImportStatementNode) Prepended() bool {
	return n.prepended
}

func (n *ImportStatementNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *ImportStatementNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ImportStatementNode", env)
}

func (n *ImportStatementNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Path.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *ImportStatementNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	path, err := n.Path.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewImportStatementNode(n.loc, path.(StringLiteralNode))

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *ImportStatementNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ImportStatementNode)
	if !ok {
		return false
	}

	return n.Path.Equal(value.Ref(o.Path)) && n.loc.Equal(o.loc)
}

func (n *ImportStatementNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ImportStatementNode)
	if !ok {
		return false
	}

	return n.Path.LaxEqual(value.Ref(o.Path))
}

// Return a string representation of the node.
func (n *ImportStatementNode) String() string {
	var buff strings.Builder

	buff.WriteString("import ")
	buff.WriteString(n.Path.String())

	return buff.String()
}

func (i *ImportStatementNode) IsStatic() bool {
	return false
}

func (e *ImportStatementNode) Class() *value.Class {
	return value.ImportStatementNodeClass
}

func (e *ImportStatementNode) DirectClass() *value.Class {
	return value.ImportStatementNodeClass
}

func (e *ImportStatementNode) Inspect() string {
	return fmt.Sprintf("Std::Elk::AST::ImportStatementNode{location: %s, path: %q}", (*value.Location)(e.loc).Inspect(), e.Path.Inspect())
}

func (n *ImportStatementNode) ToValue() value.Value {
	return value.Ref(n)
}

func (e *ImportStatementNode) Error() string {
	return e.Inspect()
}

// Create a new import statement node eg. `import "foo"`
func NewImportStatementNode(loc *position.Location, path StringLiteralNode) *ImportStatementNode {
	return &ImportStatementNode{
		NodeBase: NodeBase{loc: loc},
		Path:     path,
	}
}

// Formal parameter optionally terminated with a newline or a semicolon.
type ParameterStatementNode struct {
	NodeBase
	Parameter ParameterNode
	prepended bool
}

func (n *ParameterStatementNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &ParameterStatementNode{
				NodeBase:  NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Parameter: n.Parameter.splice(loc, args, newFlags).(ParameterNode),
				prepended: n.prepended,
			}
		},
	)
}

func (n *ParameterStatementNode) Prepended() bool {
	return n.prepended
}

func (n *ParameterStatementNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *ParameterStatementNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ParameterStatementNode", env)
}

func (n *ParameterStatementNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Parameter.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *ParameterStatementNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	param, err := n.Parameter.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewParameterStatementNode(n.loc, param.(ParameterNode))

	return fn(newNode, parent)
}

func (n *ParameterStatementNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ParameterStatementNode)
	if !ok {
		return false
	}

	return n.Parameter.Equal(value.Ref(o.Parameter)) &&
		n.loc.Equal(o.loc)
}

func (n *ParameterStatementNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ParameterStatementNode)
	if !ok {
		return false
	}

	return n.Parameter.LaxEqual(value.Ref(o.Parameter))
}

// Return a string representation of the node.
func (n *ParameterStatementNode) String() string {
	return n.Parameter.String()
}

func (*ParameterStatementNode) IsStatic() bool {
	return false
}

func (*ParameterStatementNode) Class() *value.Class {
	return value.ParameterStatementNodeClass
}

func (*ParameterStatementNode) DirectClass() *value.Class {
	return value.ParameterStatementNodeClass
}

func (n *ParameterStatementNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ParameterStatementNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  parameter: ")
	indent.IndentStringFromSecondLine(&buff, n.Parameter.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *ParameterStatementNode) ToValue() value.Value {
	return value.Ref(n)
}

func (e *ParameterStatementNode) Error() string {
	return e.Inspect()
}

// Create a new formal parameter statement node eg. `foo: Bar\n`
func NewParameterStatementNode(loc *position.Location, param ParameterNode) *ParameterStatementNode {
	return &ParameterStatementNode{
		NodeBase:  NodeBase{loc: loc},
		Parameter: param,
	}
}

// Same as [NewParameterStatementNode] but returns an interface
func NewParameterStatementNodeI(loc *position.Location, param ParameterNode) StructBodyStatementNode {
	return &ParameterStatementNode{
		NodeBase:  NodeBase{loc: loc},
		Parameter: param,
	}
}

// Type optionally terminated with a newline or a semicolon.
type TypeStatementNode struct {
	NodeBase
	TypeNode  TypeNode
	prepended bool
}

func (n *TypeStatementNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &TypeStatementNode{
				NodeBase:  NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				TypeNode:  n.TypeNode.splice(loc, args, newFlags).(TypeNode),
				prepended: n.prepended,
			}
		},
	)
}

func (n *TypeStatementNode) Prepended() bool {
	return n.prepended
}

func (n *TypeStatementNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *TypeStatementNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::TypeStatementNode", env)
}

func (n *TypeStatementNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.TypeNode.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *TypeStatementNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	typeNode, err := n.TypeNode.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewTypeStatementNode(n.loc, typeNode.(TypeNode))

	return fn(newNode, parent)
}

func (n *TypeStatementNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*TypeStatementNode)
	if !ok {
		return false
	}

	return n.TypeNode.Equal(value.Ref(o.TypeNode)) &&
		n.loc.Equal(o.loc)
}

func (n *TypeStatementNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*TypeStatementNode)
	if !ok {
		return false
	}

	return n.TypeNode.LaxEqual(value.Ref(o.TypeNode))
}

// Return a string representation of the node.
func (n *TypeStatementNode) String() string {
	return n.TypeNode.String()
}

func (*TypeStatementNode) IsStatic() bool {
	return false
}

func (*TypeStatementNode) Class() *value.Class {
	return value.TypeStatementNodeClass
}

func (*TypeStatementNode) DirectClass() *value.Class {
	return value.TypeStatementNodeClass
}

func (n *TypeStatementNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::TypeStatementNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  type_node: ")
	indent.IndentStringFromSecondLine(&buff, n.TypeNode.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *TypeStatementNode) ToValue() value.Value {
	return value.Ref(n)
}

func (e *TypeStatementNode) Error() string {
	return e.Inspect()
}

// Create a new type statement node eg. `Bar | Foo\n`
func NewTypeStatementNode(loc *position.Location, typeNode TypeNode) *TypeStatementNode {
	return &TypeStatementNode{
		NodeBase: NodeBase{loc: loc},
		TypeNode: typeNode,
	}
}

// Pattern optionally terminated with a newline or a semicolon.
type PatternStatementNode struct {
	NodeBase
	Pattern   PatternNode
	prepended bool
}

func (n *PatternStatementNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &PatternStatementNode{
				NodeBase:  NodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags)},
				Pattern:   n.Pattern.splice(loc, args, newFlags).(PatternNode),
				prepended: n.prepended,
			}
		},
	)
}

func (n *PatternStatementNode) Prepended() bool {
	return n.prepended
}

func (n *PatternStatementNode) SetPrepended(t bool) {
	n.prepended = t
}

func (n *PatternStatementNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::PatternStatementNode", env)
}

func (n *PatternStatementNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	if n.Pattern.traverse(n, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(n, parent)
}

func (n *PatternStatementNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	pattern, err := n.Pattern.traverseMap(n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewPatternStatementNode(n.loc, pattern.(PatternNode))

	return fn(newNode, parent)
}

func (n *PatternStatementNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*PatternStatementNode)
	if !ok {
		return false
	}

	return n.Pattern.Equal(value.Ref(o.Pattern)) &&
		n.loc.Equal(o.loc)
}

func (n *PatternStatementNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*PatternStatementNode)
	if !ok {
		return false
	}

	return n.Pattern.LaxEqual(value.Ref(o.Pattern))
}

// Return a string representation of the node.
func (n *PatternStatementNode) String() string {
	return n.Pattern.String()
}

func (*PatternStatementNode) IsStatic() bool {
	return false
}

func (*PatternStatementNode) Class() *value.Class {
	return value.PatternStatementNodeClass
}

func (*PatternStatementNode) DirectClass() *value.Class {
	return value.PatternStatementNodeClass
}

func (n *PatternStatementNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::PatternStatementNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  pattern: ")
	indent.IndentStringFromSecondLine(&buff, n.Pattern.Inspect(), 1)

	buff.WriteString("\n}")

	return buff.String()
}

func (n *PatternStatementNode) ToValue() value.Value {
	return value.Ref(n)
}

func (e *PatternStatementNode) Error() string {
	return e.Inspect()
}

// Create a new pattern statement node eg. `Foo(n: 1 || nil)\n`
func NewPatternStatementNode(loc *position.Location, pattern PatternNode) *PatternStatementNode {
	return &PatternStatementNode{
		NodeBase: NodeBase{loc: loc},
		Pattern:  pattern,
	}
}
