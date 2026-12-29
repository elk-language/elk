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

// Represents a HashSet literal eg. `^[1, 5, -6]`
type HashSetLiteralNode struct {
	TypedNodeBase
	Elements []ExpressionNode
	Capacity ExpressionNode
	static   static
}

func (n *HashSetLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)
			var capacity ExpressionNode

			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &HashSetLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *HashSetLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::HashSetLiteralNode", env)
}

func (n *HashSetLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *HashSetLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewHashSetLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

// Check if this node equals another node.
func (n *HashSetLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*HashSetLiteralNode)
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

func (n *HashSetLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*HashSetLiteralNode)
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
func (n *HashSetLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("^[")

	var hasMultilineArgs bool
	elementStrings := make([]string, len(n.Elements))

	for i, element := range n.Elements {
		elementString := element.String()
		elementStrings[i] = elementString
		if strings.ContainsRune(elementString, '\n') {
			hasMultilineArgs = true
		}
	}

	if hasMultilineArgs || len(n.Elements) > 10 {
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

func (s *HashSetLiteralNode) IsStatic() bool {
	if s.static == staticUnset {
		if isExpressionSliceStatic(s.Elements) && areExpressionsStatic(s.Capacity) {
			s.static = staticTrue
		} else {
			s.static = staticFalse
		}
	}
	return s.static == staticTrue
}

// Create a HashSet literal node eg. `^[1, 5, -6]`
func NewHashSetLiteralNode(loc *position.Location, elements []ExpressionNode, capacity ExpressionNode) *HashSetLiteralNode {
	return &HashSetLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewHashSetLiteralNode] but returns an interface
func NewHashSetLiteralNodeI(loc *position.Location, elements []ExpressionNode, capacity ExpressionNode) ExpressionNode {
	return NewHashSetLiteralNode(loc, elements, capacity)
}

func (*HashSetLiteralNode) Class() *value.Class {
	return value.HashSetLiteralNodeClass
}

func (*HashSetLiteralNode) DirectClass() *value.Class {
	return value.HashSetLiteralNodeClass
}

func (n *HashSetLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::HashSetLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *HashSetLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *HashSetLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a word HashSet literal eg. `^w[foo bar]`
type WordHashSetLiteralNode struct {
	TypedNodeBase
	Elements []WordCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *WordHashSetLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &WordHashSetLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *WordHashSetLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::WordHashSetLiteralNode", env)
}

func (n *WordHashSetLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *WordHashSetLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewWordHashSetLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (n *WordHashSetLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*WordHashSetLiteralNode)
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

func (n *WordHashSetLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*WordHashSetLiteralNode)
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

func (n *WordHashSetLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("^w[")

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

func (w *WordHashSetLiteralNode) IsStatic() bool {
	if w.static == staticUnset {
		if areExpressionsStatic(w.Capacity) {
			w.static = staticTrue
		} else {
			w.static = staticFalse
		}
	}
	return w.static == staticTrue
}

// Create a word HashSet literal node eg. `^w[foo bar]`
func NewWordHashSetLiteralNode(loc *position.Location, elements []WordCollectionContentNode, capacity ExpressionNode) *WordHashSetLiteralNode {
	return &WordHashSetLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewWordHashSetLiteralNode] but returns an interface.
func NewWordHashSetLiteralNodeI(loc *position.Location, elements []WordCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewWordHashSetLiteralNode(loc, elements, capacity)
}

// Same as [NewWordHashSetLiteralNode] but returns an interface.
func NewWordHashSetLiteralPatternNode(loc *position.Location, elements []WordCollectionContentNode) LiteralPatternNode {
	return NewWordHashSetLiteralNode(loc, elements, nil)
}

func (*WordHashSetLiteralNode) Class() *value.Class {
	return value.WordHashSetLiteralNodeClass
}

func (*WordHashSetLiteralNode) DirectClass() *value.Class {
	return value.WordHashSetLiteralNodeClass
}

func (n *WordHashSetLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::WordHashSetLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *WordHashSetLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *WordHashSetLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a symbol HashSet literal eg. `^s[foo bar]`
type SymbolHashSetLiteralNode struct {
	TypedNodeBase
	Elements []SymbolCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *SymbolHashSetLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &SymbolHashSetLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *SymbolHashSetLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SymbolHashSetLiteralNode", env)
}

func (n *SymbolHashSetLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *SymbolHashSetLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewSymbolHashSetLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (n *SymbolHashSetLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolHashSetLiteralNode)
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

func (n *SymbolHashSetLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SymbolHashSetLiteralNode)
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

func (n *SymbolHashSetLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("^s[")

	var i int
	for _, element := range n.Elements {
		element, ok := element.(*SimpleSymbolLiteralNode)
		if !ok {
			continue
		}
		if i != 0 {
			buff.WriteRune(' ')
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

func (s *SymbolHashSetLiteralNode) IsStatic() bool {
	if s.static == staticUnset {
		if isExpressionStatic(s.Capacity) {
			s.static = staticTrue
		} else {
			s.static = staticFalse
		}
	}
	return s.static == staticTrue
}

// Create a symbol HashSet literal node eg. `^s[foo bar]`
func NewSymbolHashSetLiteralNode(loc *position.Location, elements []SymbolCollectionContentNode, capacity ExpressionNode) *SymbolHashSetLiteralNode {
	return &SymbolHashSetLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewSymbolHashSetLiteralNode] but returns an interface.
func NewSymbolHashSetLiteralNodeI(loc *position.Location, elements []SymbolCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewSymbolHashSetLiteralNode(loc, elements, capacity)
}

// Same as [NewSymbolHashSetLiteralNode] but returns an interface.
func NewSymbolHashSetLiteralPatternNode(loc *position.Location, elements []SymbolCollectionContentNode) LiteralPatternNode {
	return NewSymbolHashSetLiteralNode(loc, elements, nil)
}

func (*SymbolHashSetLiteralNode) Class() *value.Class {
	return value.SymbolHashSetLiteralNodeClass
}

func (*SymbolHashSetLiteralNode) DirectClass() *value.Class {
	return value.SymbolHashSetLiteralNodeClass
}

func (n *SymbolHashSetLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SymbolHashSetLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *SymbolHashSetLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SymbolHashSetLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a hex HashSet literal eg. `^x[ff ee]`
type HexHashSetLiteralNode struct {
	TypedNodeBase
	Elements []IntCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *HexHashSetLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &HexHashSetLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *HexHashSetLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::HexHashSetLiteralNode", env)
}

func (n *HexHashSetLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *HexHashSetLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewHexHashSetLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (h *HexHashSetLiteralNode) IsStatic() bool {
	if h.static == staticUnset {
		if isExpressionStatic(h.Capacity) {
			h.static = staticTrue
		} else {
			h.static = staticFalse
		}
	}
	return h.static == staticTrue
}

// Check if this node equals another node.
func (n *HexHashSetLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*HexHashSetLiteralNode)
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

func (n *HexHashSetLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*HexHashSetLiteralNode)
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
func (n *HexHashSetLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("^x[")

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

// Create a hex HashSet literal node eg. `^x[ff ee]`
func NewHexHashSetLiteralNode(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) *HexHashSetLiteralNode {
	return &HexHashSetLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewHexHashSetLiteralNode] but returns an interface.
func NewHexHashSetLiteralNodeI(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewHexHashSetLiteralNode(loc, elements, capacity)
}

// Same as [NewHexHashSetLiteralNode] but returns an interface.
func NewHexHashSetLiteralPatternNode(loc *position.Location, elements []IntCollectionContentNode) LiteralPatternNode {
	return NewHexHashSetLiteralNode(loc, elements, nil)
}

func (*HexHashSetLiteralNode) Class() *value.Class {
	return value.HexHashSetLiteralNodeClass
}

func (*HexHashSetLiteralNode) DirectClass() *value.Class {
	return value.HexHashSetLiteralNodeClass
}

func (n *HexHashSetLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::HexHashSetLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *HexHashSetLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *HexHashSetLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a bin HashSet literal eg. `^b[11 10]`
type BinHashSetLiteralNode struct {
	TypedNodeBase
	Elements []IntCollectionContentNode
	Capacity ExpressionNode
	static   static
}

func (n *BinHashSetLiteralNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			elements := SpliceSlice(n.Elements, loc, args, newFlags)

			var capacity ExpressionNode
			if n.Capacity != nil {
				capacity = n.Capacity.splice(loc, args, newFlags).(ExpressionNode)
			}

			return &BinHashSetLiteralNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      elements,
				Capacity:      capacity,
			}
		},
	)
}

func (n *BinHashSetLiteralNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::BinHashSetLiteralNode", env)
}

func (n *BinHashSetLiteralNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *BinHashSetLiteralNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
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

	newNode := NewBinHashSetLiteralNode(n.loc, elements, capacity)

	return fn(newNode, parent)
}

func (n *BinHashSetLiteralNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BinHashSetLiteralNode)
	if !ok {
		return false
	}

	if !n.loc.Equal(o.loc) {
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

func (n *BinHashSetLiteralNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*BinHashSetLiteralNode)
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

func (n *BinHashSetLiteralNode) String() string {
	var buff strings.Builder

	buff.WriteString("^b[")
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

func (b *BinHashSetLiteralNode) IsStatic() bool {
	if b.static == staticUnset {
		if isExpressionStatic(b.Capacity) {
			b.static = staticTrue
		} else {
			b.static = staticFalse
		}
	}
	return b.static == staticTrue
}

// Create a bin HashSet literal node eg. `^b[11 10]`
func NewBinHashSetLiteralNode(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) *BinHashSetLiteralNode {
	return &BinHashSetLiteralNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
		Capacity:      capacity,
	}
}

// Same as [NewBinHashSetLiteralNode] but returns an interface.
func NewBinHashSetLiteralNodeI(loc *position.Location, elements []IntCollectionContentNode, capacity ExpressionNode) ExpressionNode {
	return NewBinHashSetLiteralNode(loc, elements, capacity)
}

// Same as [NewBinHashSetLiteralNode] but returns an interface.
func NewBinHashSetLiteralPatternNode(loc *position.Location, elements []IntCollectionContentNode) LiteralPatternNode {
	return NewBinHashSetLiteralNode(loc, elements, nil)
}

func (*BinHashSetLiteralNode) Class() *value.Class {
	return value.BinHashSetLiteralNodeClass
}

func (*BinHashSetLiteralNode) DirectClass() *value.Class {
	return value.BinHashSetLiteralNodeClass
}

func (n *BinHashSetLiteralNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::BinHashSetLiteralNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *BinHashSetLiteralNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *BinHashSetLiteralNode) Error() string {
	return n.Inspect()
}

// Represents a Set pattern eg. `^[1, "foo"]`
type SetPatternNode struct {
	TypedNodeBase
	Elements []PatternNode
}

func (n *SetPatternNode) splice(loc *position.Location, args *[]Node, flags bitfield.BitField8) Node {
	return spliceNewNode(
		n,
		flags,
		func(newFlags bitfield.BitField8) Node {
			return &SetPatternNode{
				TypedNodeBase: TypedNodeBase{loc: position.SpliceLocation(loc, n.loc, newFlags), typ: n.typ},
				Elements:      SpliceSlice(n.Elements, loc, args, newFlags),
			}
		},
	)
}

func (n *SetPatternNode) MacroType(env *types.GlobalEnvironment) types.Type {
	return types.NameToType("Std::Elk::AST::SetPatternNode", env)
}

func (n *SetPatternNode) traverse(parent Node, enter func(node, parent Node) TraverseOption, leave func(node, parent Node) TraverseOption) TraverseOption {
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

func (n *SetPatternNode) traverseMap(parent Node, fn func(node, parent Node) (Node, error)) (Node, error) {
	elements, err := traverseMapSlice(n.Elements, n, fn)
	if err != nil {
		return nil, err
	}

	newNode := NewSetPatternNode(n.loc, elements)

	return fn(newNode, parent)
}

func (n *SetPatternNode) Equal(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SetPatternNode)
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

func (n *SetPatternNode) LaxEqual(other value.Value) bool {
	o, ok := other.SafeAsReference().(*SetPatternNode)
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

func (n *SetPatternNode) String() string {
	var buff strings.Builder
	buff.WriteString("^[")
	for i, element := range n.Elements {
		if i != 0 {
			buff.WriteString(", ")
		}
		buff.WriteString(element.String())
	}
	buff.WriteRune(']')
	return buff.String()
}

func (s *SetPatternNode) IsStatic() bool {
	return false
}

func (*SetPatternNode) Class() *value.Class {
	return value.SetPatternNodeClass
}

func (*SetPatternNode) DirectClass() *value.Class {
	return value.SetPatternNodeClass
}

func (n *SetPatternNode) Inspect() string {
	var buff strings.Builder

	fmt.Fprintf(&buff, "Std::Elk::AST::SetPatternNode{\n  location: %s", (*value.Location)(n.loc).Inspect())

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

func (n *SetPatternNode) ToValue() value.Value {
	return value.Ref(n)
}

func (n *SetPatternNode) Error() string {
	return n.Inspect()
}

// Create a Set pattern node eg. `^[1, "foo"]`
func NewSetPatternNode(loc *position.Location, elements []PatternNode) *SetPatternNode {
	return &SetPatternNode{
		TypedNodeBase: TypedNodeBase{loc: loc},
		Elements:      elements,
	}
}

// Same as [NewSetPatternNode] but returns an interface
func NewSetPatternNodeI(loc *position.Location, elements []PatternNode) PatternNode {
	return NewSetPatternNode(loc, elements)
}
