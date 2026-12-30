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

// Represents a ArrayList literal eg. `[1, 5, -6]`
type ArrayListLiteralNode struct {
	TypedNodeBase
	Elements []ExpressionNode
	Capacity ExpressionNode
	static   static
}

func (n *ArrayListLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &ArrayListLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *ArrayListLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ArrayListLiteralNode", env)
}

func (n *ArrayListLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Capacity != nil {
		if n.Capacity.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *ArrayListLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	var capacity ExpressionNode
	if n.Capacity != nil {
		mapped, err := n.Capacity.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		capacity = mapped.(ExpressionNode)
	}

	newNode := NewArrayListLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (l *ArrayListLiteralNode) IsStatic() bool {
	if l.static == staticUnset {
		if isExpressionSliceStatic(l.Elements) && isExpressionStatic(l.Capacity) {
			l.static = staticTrue
		} else {
			l.static = staticFalse
		}
	}
	return l.static == staticTrue
}

// Create a ArrayList literal node eg. `[1, 5, -6]`
func NewArrayListLiteralNode(loc *position.Location, elements []ExpressionNode, capacity ExpressionNode) *ArrayListLiteralNode {
	return &ArrayListLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewArrayListLiteralNode] but returns an interface
func NewArrayListLiteralNodeI(loc *position.Location, elements []ExpressionNode, capacity ExpressionNode) ExpressionNode {
	return NewArrayListLiteralNode(loc, elements, capacity)
}

func (*ArrayListLiteralNode) Class() *value.Class {
	return value.ArrayListLiteralNodeClass
}

func (*ArrayListLiteralNode) DirectClass() *value.Class {
	return value.ArrayListLiteralNodeClass
}

func (n *ArrayListLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ArrayListLiteralNode)
	if !ok {
		return false
	}

	if !n.Span().Equal(o.Span()) {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	if n.Capacity == o.Capacity {
		return true
	}

	if n.Capacity == nil || o.Capacity == nil {
		return false
	}

	return n.Capacity.Equal(value.Ref(o.Capacity))
}

func (n *ArrayListLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	if n.Capacity == o.Capacity {
		return true
	}

	if n.Capacity == nil || o.Capacity == nil {
		return false
	}

	return n.Capacity.LaxEqual(value.Ref(o.Capacity))
}

func (n *ArrayListLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteRune('[')

	var hasMultilineElements bool
	elementStrings := make([]string, len(n.Elements))

	for i, element := range n.Elements {
		elementString := element.String()
		elementStrings[i] = elementString
		if strings.ContainsRune(elementString, '\n') {
			hasMultilineElements = true
		}
	}

	if hasMultilineElements || len(n.Elements) > 10 {
		buff.WriteRune('\n')
		for i, elementStr := range elementStrings {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, elementStr, 1)
		}
		buff.WriteRune('\n')
	} else {
		for i, elementStr := range elementStrings {
			if i != 0 {
				buff.WriteString(", ")
			}
			buff.WriteString(elementStr)
		}
	}
	buff.WriteRune(']')

	if n.Capacity != nil {
		buff.WriteRune(':')

		parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Capacity)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(n.Capacity.String())
		if parens {
			buff.WriteRune(')')
		}
	}

	return buff.String()
}

func (n *ArrayListLiteralNode) Inspect() string {
	var buff strings.Builder

	buff.WriteString("Std::Elk::AST::ArrayListLiteralNode{\n")

	fmt.Fprintf(&buff, "span: %s", (*value.Location)(n.loc).Inspect())
	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  capacity: ")
	if n.Capacity == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Capacity.Inspect(), 1)
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *ArrayListLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ArrayListLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a word ArrayList literal eg. `\w[foo bar]`
type WordArrayListLiteralNode struct {
	TypedNodeBase
	Elements []WordCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *WordArrayListLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &WordArrayListLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *WordArrayListLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::WordArrayListLiteralNode", env)
}

func (n *WordArrayListLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Capacity != nil {
		if n.Capacity.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *WordArrayListLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	var capacity ExpressionNode
	if n.Capacity != nil {
		mapped, err := n.Capacity.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		capacity = mapped.(ExpressionNode)
	}

	newNode := NewWordArrayListLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (n *WordArrayListLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*WordArrayListLiteralNode)
	if !ok {
		return false
	}

	if !n.loc.Equal(o.loc) ||
		len(n.Elements) != len(o.Elements) {
		return false
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.Equal(value.Ref(o.Capacity)) {
		return false
	}

	for i, element := range n.Elements {
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *WordArrayListLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*WordArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.LaxEqual(value.Ref(o.Capacity)) {
		return false
	}

	for i, element := range n.Elements {
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *WordArrayListLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("\\w[")

	var i int
	for _, element := range n.Elements {
		element, ok := element.(*RawStringLiteralNode)
		if !ok {
			continue
		}
		if i != 0 {
			buff.WriteRune(' ')
		}
		buff.WriteString(element.Value)
		i++
	}

	buff.WriteRune(']')

	if n.Capacity != nil {
		buff.WriteRune(':')

		parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Capacity)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(n.Capacity.String())
		if parens {
			buff.WriteRune(')')
		}
	}

	return buff.String()
}

func (w *WordArrayListLiteralNode) IsStatic() bool {
	if w.static == staticUnset {
		if isExpressionStatic(w.Capacity) {
			w.static = staticTrue
		} else {
			w.static = staticFalse
		}
	}
	return w.static == staticTrue
}

// Create a word ArrayList literal node eg. `\w[foo bar]`
func NewWordArrayListLiteralNode(loc *position.Location, elements []WordCollectionContentNode, capacity ExpressionNode) *WordArrayListLiteralNode {
	return &WordArrayListLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewWordArrayListLiteralNode] but returns an interface.
func NewWordArrayListLiteralExpressionNode(loc *position.Location, elements []WordCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewWordArrayListLiteralNode(loc, elements, capacity)
}

// Same as [NewWordArrayListLiteralNode] but returns an interface.
func NewWordArrayListLiteralPatternNode(loc *position.Location, elements []WordCollectionContentNode) LiteralPatternNode {
	return NewWordArrayListLiteralNode(loc, elements, nil)
}

func (*WordArrayListLiteralNode) Class() *value.Class {
	return value.WordArrayListLiteralNodeClass
}

func (*WordArrayListLiteralNode) DirectClass() *value.Class {
	return value.WordArrayListLiteralNodeClass
}

func (n *WordArrayListLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::WordArrayListLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  capacity: ")
	if n.Capacity == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Capacity.Inspect(), 1)
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *WordArrayListLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *WordArrayListLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a symbol ArrayList literal eg. `\s[foo bar]`
type SymbolArrayListLiteralNode struct {
	TypedNodeBase
	Elements []SymbolCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *SymbolArrayListLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &SymbolArrayListLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *SymbolArrayListLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SymbolArrayListLiteralNode", env)
}

func (n *SymbolArrayListLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Capacity != nil {
		if n.Capacity.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *SymbolArrayListLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	var capacity ExpressionNode
	if n.Capacity != nil {
		mapped, err := n.Capacity.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		capacity = mapped.(ExpressionNode)
	}

	newNode := NewSymbolArrayListLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (n *SymbolArrayListLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) ||
		!n.loc.Equal(o.loc) {
		return false
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.Equal(value.Ref(o.Capacity)) {
		return false
	}

	for i, element := range n.Elements {
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *SymbolArrayListLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.LaxEqual(value.Ref(o.Capacity)) {
		return false
	}

	for i, element := range n.Elements {
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *SymbolArrayListLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("\\s[")

	var i int
	for _, element := range n.Elements {
		element, ok := element.(*SimpleSymbolLiteralNode)
		if !ok {
			continue
		}
		if i != 0 {
			buff.WriteString(" ")
		}
		buff.WriteString(element.Content)
		i++
	}

	buff.WriteRune(']')

	if n.Capacity != nil {
		buff.WriteRune(':')

		parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Capacity)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(n.Capacity.String())
		if parens {
			buff.WriteRune(')')
		}
	}

	return buff.String()
}

func (s *SymbolArrayListLiteralNode) IsStatic() bool {
	if s.static == staticUnset {
		if isExpressionStatic(s.Capacity) {
			s.static = staticTrue
		} else {
			s.static = staticFalse
		}
	}
	return s.static == staticTrue
}

// Create a symbol ArrayList literal node eg. `\s[foo bar]`
func NewSymbolArrayListLiteralNode(loc *position.Location, elements []SymbolCollectionContentNode, capacity ExpressionNode) *SymbolArrayListLiteralNode {
	return &SymbolArrayListLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewSymbolArrayListLiteralNode] but returns an interface.
func NewSymbolArrayListLiteralExpressionNode(loc *position.Location, elements []SymbolCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewSymbolArrayListLiteralNode(loc, elements, capacity)
}

// Same as [NewSymbolArrayListLiteralNode] but returns an interface.
func NewSymbolArrayListLiteralPatternNode(loc *position.Location, elements []SymbolCollectionContentNode) LiteralPatternNode {
	return NewSymbolArrayListLiteralNode(loc, elements, nil)
}

func (*SymbolArrayListLiteralNode) Class() *value.Class {
	return value.SymbolArrayListLiteralNodeClass
}

func (*SymbolArrayListLiteralNode) DirectClass() *value.Class {
	return value.SymbolArrayListLiteralNodeClass
}

func (n *SymbolArrayListLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SymbolArrayListLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  capacity: ")
	if n.Capacity == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Capacity.Inspect(), 1)
	}
	buff.WriteString("\n}")

	return buff.String()
}

func (n *SymbolArrayListLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SymbolArrayListLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a hex ArrayList literal eg. `\x[ff ee]`
type HexArrayListLiteralNode struct {
	TypedNodeBase
	Elements []IntCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *HexArrayListLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &HexArrayListLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *HexArrayListLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::HexArrayListLiteralNode", env)
}

func (n *HexArrayListLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Capacity != nil {
		if n.Capacity.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *HexArrayListLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	var capacity ExpressionNode
	if n.Capacity != nil {
		mapped, err := n.Capacity.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		capacity = mapped.(ExpressionNode)
	}

	newNode := NewHexArrayListLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *HexArrayListLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*HexArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.Equal(value.Ref(o.Capacity)) {
		return false
	}

	return n.loc.Equal(o.loc)
}

func (n *HexArrayListLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*HexArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.LaxEqual(value.Ref(o.Capacity)) {
		return false
	}

	return true
}

// Return a string representation of the node.
func (n *HexArrayListLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("\\x[")

	var i int
	for _, element := range n.Elements {
		element, ok := element.(*IntLiteralNode)
		if !ok {
			continue
		}
		if i != 0 {
			buff.WriteRune(' ')
		}

		buff.WriteString(element.Value[2:]) // skip "0x"
		i++
	}
	buff.WriteRune(']')

	if n.Capacity != nil {
		buff.WriteRune(':')

		parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Capacity)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(n.Capacity.String())
		if parens {
			buff.WriteRune(')')
		}
	}

	return buff.String()
}

func (h *HexArrayListLiteralNode) IsStatic() bool {
	if h.static == staticUnset {
		if isExpressionStatic(h.Capacity) {
			h.static = staticTrue
		} else {
			h.static = staticFalse
		}
	}
	return h.static == staticTrue
}

// Create a hex ArrayList literal node eg. `\x[ff ee]`
func NewHexArrayListLiteralNode(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) *HexArrayListLiteralNode {
	return &HexArrayListLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewHexArrayListLiteralNode] but returns an interface.
func NewHexArrayListLiteralExpressionNode(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewHexArrayListLiteralNode(loc, elements, capacity)
}

// Same as [NewHexArrayListLiteralNode] but returns an interface.
func NewHexArrayListLiteralPatternNode(loc *position.Location, elements []IntCollectionContentNode) LiteralPatternNode {
	return NewHexArrayListLiteralNode(loc, elements, nil)
}

func (*HexArrayListLiteralNode) Class() *value.Class {
	return value.HexArrayListLiteralNodeClass
}

func (*HexArrayListLiteralNode) DirectClass() *value.Class {
	return value.HexArrayListLiteralNodeClass
}

func (n *HexArrayListLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::HexArrayListLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  capacity: ")
	if n.Capacity == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Capacity.Inspect(), 1)
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *HexArrayListLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *HexArrayListLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a bin ArrayList literal eg. `\b[11 10]`
type BinArrayListLiteralNode struct {
	TypedNodeBase
	Elements []IntCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *BinArrayListLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &BinArrayListLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *BinArrayListLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::BinArrayListLiteralNode", env)
}

func (n *BinArrayListLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	if n.Capacity != nil {
		if n.Capacity.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *BinArrayListLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	var capacity ExpressionNode
	if n.Capacity != nil {
		mapped, err := n.Capacity.traverseMap(n, fn)
		if err != nil {
			return nil, err
		}
		capacity = mapped.(ExpressionNode)
	}

	newNode := NewBinArrayListLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (b *BinArrayListLiteralNode) IsStatic() bool {
	if b.static == staticUnset {
		if isExpressionStatic(b.Capacity) {
			b.static = staticTrue
		} else {
			b.static = staticFalse
		}
	}
	return b.static == staticTrue
}

func (n *BinArrayListLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BinArrayListLiteralNode)
	if !ok {
		return false
	}

	if !n.Span().Equal(o.Span()) {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if element == o.Elements[i] {
			continue
		}
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.Equal(value.Ref(o.Capacity)) {
		return false
	}

	return true
}

func (n *BinArrayListLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BinArrayListLiteralNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if element == o.Elements[i] {
			continue
		}
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	if n.Capacity == o.Capacity {
	} else if n.Capacity == nil || o.Capacity == nil {
		return false
	} else if !n.Capacity.LaxEqual(value.Ref(o.Capacity)) {
		return false
	}

	return true
}

func (n *BinArrayListLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("\\b[")
	var i int
	for _, element := range n.Elements {
		element, ok := element.(*IntLiteralNode)
		if !ok {
			continue
		}
		if i != 0 {
			buff.WriteRune(' ')
		}

		buff.WriteString(element.Value[2:]) // skip "0b"
		i++
	}
	buff.WriteRune(']')

	if n.Capacity != nil {
		buff.WriteRune(':')

		parens := ExpressionPrecedence(n) > ExpressionPrecedence(n.Capacity)
		if parens {
			buff.WriteRune('(')
		}
		buff.WriteString(n.Capacity.String())
		if parens {
			buff.WriteRune(')')
		}
	}

	return buff.String()
}

// Create a bin ArrayList literal node eg. `\b[11 10]`
func NewBinArrayListLiteralNode(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) *BinArrayListLiteralNode {
	return &BinArrayListLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewBinArrayListLiteralNode] but returns an interface.
func NewBinArrayListLiteralExpressionNode(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewBinArrayListLiteralNode(loc, elements, capacity)
}

// Same as [NewBinArrayListLiteralNode] but returns an interface.
func NewBinArrayListLiteralPatternNode(loc *position.Location, elements []IntCollectionContentNode) LiteralPatternNode {
	return NewBinArrayListLiteralNode(loc, elements, nil)
}

func (*BinArrayListLiteralNode) Class() *value.Class {
	return value.BinArrayListLiteralNodeClass
}

func (*BinArrayListLiteralNode) DirectClass() *value.Class {
	return value.BinArrayListLiteralNodeClass
}

func (n *BinArrayListLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::BinArrayListLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
			if i != 0 {
				buff.WriteString(",\n")
			}
			indent.IndentString(&buff, element.Inspect(), 2)
		}
		buff.WriteString("\n  ")
	}
	buff.WriteRune(']')

	buff.WriteString(",\n  capacity: ")
	if n.Capacity == nil {
		buff.WriteString("nil")
	} else {
		indent.IndentStringFromSecondLine(&buff, n.Capacity.Inspect(), 1)
	}

	buff.WriteString("\n}")

	return buff.String()
}

func (n *BinArrayListLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *BinArrayListLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a List pattern eg. `[1, a, >= 10]`
type ListPatternNode struct {
	TypedNodeBase
	Elements    []PatternNode
	ElementType types.Type
}

func (n *ListPatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &ListPatternNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      SpliceSlice(n.Elements, loc, args, newFlags),
				ElementType:   n.ElementType,
			}
		},
	)
}

func (n *ListPatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::ListPatternNode", env)
}

func (n *ListPatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
	switch enter(n, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseSkip:
		return leave(n, parent)
	}

	for _, elem := range n.Elements {
		if elem.traverse(n, enter, leave) == TraverseBreak {
			return TraverseBreak
		}
	}

	return leave(n, parent)
}

func (n *ListPatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewListPatternNode(n.loc, elements)

	return fn(newNode, parent)
}

func (n *ListPatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ListPatternNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.Equal(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return n.loc.Equal(o.loc)
}

func (n *ListPatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*ListPatternNode)
	if !ok {
		return false
	}

	if len(n.Elements) != len(o.Elements) {
		return false
	}

	for i, element := range n.Elements {
		if !element.LaxEqual(value.Ref(o.Elements[i])) {
			return false
		}
	}

	return true
}

func (n *ListPatternNode) String() string {
	var buff strings.Builder

	buff.WriteRune('[')
	for i, element := range n.Elements {
		if i != 0 {
			buff.WriteString(", ")
		}
		buff.WriteString(element.String())
	}
	buff.WriteRune(']')

	return buff.String()
}

func (l *ListPatternNode) IsStatic() bool {
	return false
}

func (*ListPatternNode) Class() *value.Class {
	return value.ListPatternNodeClass
}

func (*ListPatternNode) DirectClass() *value.Class {
	return value.ListPatternNodeClass
}

func (n *ListPatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::ListPatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

	buff.WriteString(",\n  elements: %[")
	if len(n.Elements) > 0 {
		buff.WriteRune('\n')
		for i, element := range n.Elements {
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

func (n *ListPatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *ListPatternNode) Error() string {
	return n.Inspect()
}

// Create a List pattern node eg. `[1, a, >= 10]`
func NewListPatternNode(loc *position.Location, elements []PatternNode) *ListPatternNode {
	return &ListPatternNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
	}
}

// Same as [NewListPatternNode] but returns an interface
func NewListPatternNodeI(loc *position.Location, elements []PatternNode) PatternNode {
	return NewListPatternNode(loc, elements)
}
