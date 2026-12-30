package types

import (
	"fmt"
	"iter"
	"slices"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lexer"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/value/symbol"
)

type MethodBody interface {
	MethodBody()
}

type ParameterKind uint8

func (p ParameterKind) String() string {
	return parameterKindNames[p]
}

var parameterKindNames = []string{
	NormalParameterKind:         "NormalParameterKind",
	DefaultValueParameterKind:   "DefaultValueParameterKind",
	PositionalRestParameterKind: "PositionalRestParameterKind",
	NamedRestParameterKind:      "NamedRestParameterKind",
}

const (
	NormalParameterKind ParameterKind = iota
	DefaultValueParameterKind
	PositionalRestParameterKind
	NamedRestParameterKind
)

type Parameter struct {
	Name             symbol.Symbol
	Type             Type
	declaration      *position.Location
	uses             []*position.Location
	docComment       string
	Kind             ParameterKind
	InstanceVariable bool
}

var _ LocalIdentifier = &Parameter{}

func (p *Parameter) Copy() *Parameter {
	return &Parameter{
		docComment:       p.docComment,
		Name:             p.Name,
		Type:             p.Type,
		Kind:             p.Kind,
		InstanceVariable: p.InstanceVariable,
		declaration:      p.declaration,
		uses:             slices.Clone(p.uses),
	}
}

func (p *Parameter) traverse(parent Type, enter func(node, parent Type) TraverseOption, leave func(node, parent Type) TraverseOption) TraverseOption {
	switch enter(p, parent) {
	case TraverseBreak:
		return TraverseBreak
	case TraverseContinue:
		return leave(p, parent)
	}

	if p.Type.traverse(p, enter, leave) == TraverseBreak {
		return TraverseBreak
	}

	return leave(p, parent)
}

func (p *Parameter) DeepCopyEnv(oldEnv, newEnv *GlobalEnvironment) *Parameter {
	newParam := p.Copy()
	newParam.Type = DeepCopyEnv(newParam.Type, oldEnv, newEnv)
	return newParam
}

func NewParameter(docComment string, name symbol.Symbol, typ Type, kind ParameterKind, instanceVariable bool) *Parameter {
	return &Parameter{
		docComment:       docComment,
		Name:             name,
		Type:             typ,
		Kind:             kind,
		InstanceVariable: instanceVariable,
	}
}

func (p *Parameter) LocalIdentifier() {}

func (p *Parameter) FullName() string {
	return p.Name.String()
}

func (p *Parameter) IdentifierName() string {
	return p.Name.String()
}

func (p *Parameter) InspectIdentifierSignature() string {
	var buf strings.Builder

	buf.WriteString("param ")
	buf.WriteString(p.inspect())

	return buf.String()
}

func (p *Parameter) AllUses() iter.Seq[*position.Location] {
	return slices.Values(p.uses)
}

func (p *Parameter) Uses() []*position.Location {
	return p.uses
}

func (p *Parameter) DocComment() string {
	return p.docComment
}

func (p *Parameter) IdentifierDocComment() string {
	return p.docComment
}

func (p *Parameter) Declaration() *position.Location {
	return p.declaration
}

func (p *Parameter) AllDeclarations() iter.Seq[*position.Location] {
	return func(yield func(*position.Location) bool) {
		if !yield(p.declaration) {
			return
		}
	}
}

func (p *Parameter) NameWithKind() string {
	name := p.Name.String()
	if p.InstanceVariable {
		name = "@" + name
	}
	switch p.Kind {
	case NormalParameterKind:
		return name
	case DefaultValueParameterKind:
		return fmt.Sprintf("%s = x", name)
	case PositionalRestParameterKind:
		return fmt.Sprintf("*%s", name)
	case NamedRestParameterKind:
		return fmt.Sprintf("**%s", name)
	default:
		panic("invalid parameter kind")
	}
}

func (p *Parameter) inspect() string {
	buffer := new(strings.Builder)
	switch p.Kind {
	case PositionalRestParameterKind:
		buffer.WriteRune('*')
	case NamedRestParameterKind:
		buffer.WriteString("**")
	}
	buffer.WriteString(p.Name.String())

	switch p.Kind {
	case DefaultValueParameterKind:
		buffer.WriteRune('?')
	}

	buffer.WriteString(": ")
	buffer.WriteString(Inspect(p.Type))
	return buffer.String()
}

func (p *Parameter) IsPositionalRest() bool {
	return p.Kind == PositionalRestParameterKind
}

func (p *Parameter) IsNamedRest() bool {
	return p.Kind == NamedRestParameterKind
}

func (p *Parameter) HasDefaultValue() bool {
	return p.Kind == DefaultValueParameterKind
}

func (p *Parameter) ToNonLiteral(env *GlobalEnvironment) Type {
	return p
}

func (*Parameter) IsLiteral() bool {
	return false
}

func (p *Parameter) IsOptional() bool {
	switch p.Kind {
	case DefaultValueParameterKind:
		return true
	default:
		return false
	}
}

type AstNode interface {
	position.LocationInterface
}

const (
	METHOD_ABSTRACT_FLAG bitfield.BitFlag16 = 1 << iota
	METHOD_SEALED_FLAG
	METHOD_NATIVE_FLAG
	METHOD_COMPILED_FLAG
	METHOD_NAMED_REST_PARAM_FLAG
	METHOD_INSTANCE_VARIABLES_CHECKED_FLAG
	METHOD_ATTRIBUTE_FLAG
	METHOD_GENERATOR_FLAG
	METHOD_ASYNC_FLAG
	METHOD_OVERLOAD_FLAG
	METHOD_PURE_FLAG
	METHOD_MACRO_FLAG
	METHOD_HAS_DEFER_FLAG
	// used in using expression placeholders
	METHOD_PLACEHOLDER_FLAG
	METHOD_CHECKED_FLAG
	METHOD_REPLACED_FLAG
)

type Method struct {
	docComment         string
	fullName           string
	Name               symbol.Symbol
	OptionalParamCount int
	PostParamCount     int
	OverloadId         int
	Flags              bitfield.BitField16

	Params         []*Parameter
	TypeParameters []*TypeParameter
	Overloads      []*Method
	DerivedFrom    []*Method // List of methods this method is derived from, mainly used in methods on union types
	Base           *Method
	ReturnType     Type
	ThrowType      Type
	DefinedUnder   Namespace
	Body           MethodBody
	location       *position.Location
	useFiles       *concurrent.Set[string]
	// used to detect methods that circularly reference constants
	UsedInConstants              ds.Set[symbol.Symbol] // set of constants in which this method is called
	UsedConstants                ds.Set[symbol.Symbol] // set of constants references in this method's body
	InitialisedInstanceVariables ds.Set[symbol.Symbol] // a set of names of instance variables that have been initialised, used when checking constructors
	CalledMethods                []*Method             // list of methods called in this method's body
	Node                         AstNode
}

var _ GlobalIdentifier = &Method{}

func (m *Method) traverse(parent Type, enter func(node, parent Type) TraverseOption, leave func(node, parent Type) TraverseOption) TraverseOption {
	switch enter(m, parent) {
	case TraverseBreak:
		return TraverseBreak
	default:
		return leave(m, parent)
	}
}

func NewMethodPlaceholder(fullName string, name symbol.Symbol, definedUnder Namespace, location *position.Location) *Method {
	m := &Method{
		fullName:     fullName,
		Name:         name,
		DefinedUnder: definedUnder,
		location:     location,
	}
	m.SetPlaceholder(true)
	return m
}

func (m *Method) WithoutOverloads() *Method {
	if len(m.Overloads) == 0 {
		return m
	}

	copy := m.Copy()
	copy.Overloads = nil
	return copy
}

func (m *Method) Copy() *Method {
	return &Method{
		Base:                         m.Base,
		OverloadId:                   m.OverloadId,
		fullName:                     m.fullName,
		Name:                         m.Name,
		docComment:                   m.docComment,
		Params:                       m.Params,
		OptionalParamCount:           m.OptionalParamCount,
		PostParamCount:               m.PostParamCount,
		Flags:                        m.Flags,
		TypeParameters:               m.TypeParameters,
		ReturnType:                   m.ReturnType,
		ThrowType:                    m.ThrowType,
		DefinedUnder:                 m.DefinedUnder,
		Body:                         m.Body,
		location:                     m.location,
		UsedInConstants:              m.UsedInConstants,
		UsedConstants:                m.UsedConstants,
		CalledMethods:                m.CalledMethods,
		InitialisedInstanceVariables: m.InitialisedInstanceVariables,
		Node:                         m.Node,
		Overloads:                    m.Overloads,
		useFiles:                     m.useFiles,
	}
}

func (m *Method) DeepCopyEnv(oldEnv, newEnv *GlobalEnvironment) *Method {
	var newDefinedUnder Namespace

	if m.DefinedUnder != nil && !IsCallable(m.DefinedUnder) {
		newDefinedUnder = DeepCopyEnv(m.DefinedUnder, oldEnv, newEnv).(Namespace)
		if newMethod := newDefinedUnder.Method(m.Name); newMethod != nil {
			return newMethod
		}
	}

	newMethod := &Method{
		OverloadId:                   m.OverloadId,
		fullName:                     m.fullName,
		Name:                         m.Name,
		docComment:                   m.docComment,
		OptionalParamCount:           m.OptionalParamCount,
		PostParamCount:               m.PostParamCount,
		Flags:                        m.Flags,
		Body:                         m.Body,
		location:                     m.location,
		UsedInConstants:              m.UsedInConstants,
		UsedConstants:                m.UsedConstants,
		InitialisedInstanceVariables: m.InitialisedInstanceVariables,
		Node:                         m.Node,
		useFiles:                     m.useFiles.Clone(),
	}
	if newDefinedUnder != nil {
		newMethod.DefinedUnder = newDefinedUnder
		newMethod.DefinedUnder.SetMethod(newMethod.Name, newMethod)
	}

	newOverloads := make([]*Method, len(m.Overloads))
	for i, overload := range m.Overloads {
		newOverloads[i] = overload.DeepCopyEnv(oldEnv, newEnv)
	}
	newMethod.Overloads = newOverloads

	if m.Base != nil {
		newMethod.Base = DeepCopyEnv(m.Base, oldEnv, newEnv).(*Method)
	}

	newMethod.ThrowType = DeepCopyEnv(m.ThrowType, oldEnv, newEnv)
	newMethod.ReturnType = DeepCopyEnv(m.ReturnType, oldEnv, newEnv)

	newParameters := make([]*Parameter, len(m.Params))
	for i, param := range m.Params {
		newParameters[i] = param.DeepCopyEnv(oldEnv, newEnv)
	}
	newMethod.Params = newParameters

	newTypeParameters := make([]*TypeParameter, len(m.TypeParameters))
	for i, typeParam := range m.TypeParameters {
		newTypeParameters[i] = typeParam.DeepCopyEnv(oldEnv, newEnv)
	}
	newMethod.TypeParameters = newTypeParameters

	newCalledMethods := make([]*Method, len(m.CalledMethods))
	for i, calledMethod := range m.CalledMethods {
		newCalledMethods[i] = calledMethod.DeepCopyEnv(oldEnv, newEnv)
	}
	newMethod.CalledMethods = newCalledMethods

	return newMethod
}

func (m *Method) CreateAlias(newName symbol.Symbol) *Method {
	alias := m.Copy()
	alias.Name = newName
	alias.Base = m
	return alias
}

func (m *Method) AllOverloads() iter.Seq[*Method] {
	return func(yield func(*Method) bool) {
		if !yield(m) {
			return
		}

		for _, overload := range m.Overloads {
			if !yield(overload) {
				return
			}
		}
	}
}

func (m *Method) ReversedOverloads() iter.Seq[*Method] {
	return func(yield func(*Method) bool) {
		for i := len(m.Overloads) - 1; i >= 0; i-- {
			overload := m.Overloads[i]
			if !yield(overload) {
				return
			}
		}

		if !yield(m) {
			return
		}
	}
}

func (m *Method) RegisterOverload(overload *Method) {
	m.Overloads = append(m.Overloads, overload)
	overload.OverloadId = len(m.Overloads)
	overload.Name = symbol.ToSymbol(fmt.Sprintf("%s@%d", overload.Name.String(), len(m.Overloads)))

	m.DefinedUnder.SetMethod(overload.Name, overload)
}

func (m *Method) FullName() string {
	return m.fullName
}

func (m *Method) IdentifierName() string {
	return m.Name.String()
}

func (m *Method) DocComment() string {
	return m.docComment
}

func (m *Method) IdentifierDocComment() string {
	var buf strings.Builder

	if m.docComment != "" {
		buf.WriteString(m.docComment)
	}

	if len(m.Params) > 0 {
		buf.WriteString("\n\nParameters:")
		for _, param := range m.Params {
			buf.WriteString("\n - `")
			buf.WriteString(Inspect(param))
			buf.WriteString("`")
			if param.docComment != "" {
				buf.WriteString(" - ")
				buf.WriteString(param.docComment)
			}
		}
	}

	if !IsVoid(m.ReturnType) {
		buf.WriteString("\n\nReturns: ")
		buf.WriteString("`")
		buf.WriteString(Inspect(m.ReturnType))
		buf.WriteString("`")
	}

	if !IsNever(m.ThrowType) {
		buf.WriteString("\n\nThrows: ")
		buf.WriteString("`")
		buf.WriteString(Inspect(m.ThrowType))
		buf.WriteString("`")
	}

	return buf.String()
}

func (m *Method) Location() *position.Location {
	return m.location
}

func (m *Method) SetLocation(location *position.Location) {
	m.location = location
}

func (m *Method) AllDeclarationFiles() iter.Seq[string] {
	return func(yield func(string) bool) {
		yield(m.DeclarationFile())
	}
}

func (m *Method) DeclarationFile() string {
	return m.location.FilePath
}

func (m *Method) UseFiles() *concurrent.Set[string] {
	return m.useFiles
}

func (m *Method) AllUseFiles() iter.Seq[string] {
	return m.useFiles.All()
}

func (m *Method) AddUseFile(file string) {
	m.useFiles.Add(file)
}

func (m *Method) IsInit() bool {
	return m.Name == symbol.S_init
}

func (m *Method) IsGeneric() bool {
	return len(m.TypeParameters) > 0
}

func (m *Method) AreInstanceVariablesChecked() bool {
	return m.Flags.HasFlag(METHOD_INSTANCE_VARIABLES_CHECKED_FLAG)
}

func (m *Method) SetInstanceVariablesChecked(val bool) *Method {
	m.SetFlag(METHOD_INSTANCE_VARIABLES_CHECKED_FLAG, val)
	return m
}

func (m *Method) HasNamedRestParam() bool {
	return m.Flags.HasFlag(METHOD_NAMED_REST_PARAM_FLAG)
}

func (m *Method) SetNamedRestParam(val bool) *Method {
	m.SetFlag(METHOD_NAMED_REST_PARAM_FLAG, val)
	return m
}

func (m *Method) IsPlaceholder() bool {
	return m.Flags.HasFlag(METHOD_PLACEHOLDER_FLAG)
}

func (m *Method) SetPlaceholder(val bool) *Method {
	m.SetFlag(METHOD_PLACEHOLDER_FLAG, val)
	return m
}

func (m *Method) IsGenerator() bool {
	return m.Flags.HasFlag(METHOD_GENERATOR_FLAG)
}

func (m *Method) SetGenerator(val bool) *Method {
	m.SetFlag(METHOD_GENERATOR_FLAG, val)
	return m
}

func (m *Method) IsAsync() bool {
	return m.Flags.HasFlag(METHOD_ASYNC_FLAG)
}

func (m *Method) SetAsync(val bool) *Method {
	m.SetFlag(METHOD_ASYNC_FLAG, val)
	return m
}

func (m *Method) IsOverload() bool {
	return m.Flags.HasFlag(METHOD_OVERLOAD_FLAG)
}

func (m *Method) SetOverload(val bool) *Method {
	m.SetFlag(METHOD_OVERLOAD_FLAG, val)
	return m
}

func (m *Method) IsPure() bool {
	return m.Flags.HasFlag(METHOD_PURE_FLAG)
}

func (m *Method) SetPure(val bool) *Method {
	m.SetFlag(METHOD_PURE_FLAG, val)
	return m
}

func (m *Method) IsRegisteredOverload() bool {
	return m.OverloadId != 0
}

func (m *Method) IsMacro() bool {
	return m.Flags.HasFlag(METHOD_MACRO_FLAG)
}

func (m *Method) SetMacro(val bool) *Method {
	m.SetFlag(METHOD_MACRO_FLAG, val)
	return m
}

func (m *Method) HasDefer() bool {
	return m.Flags.HasFlag(METHOD_HAS_DEFER_FLAG)
}

func (m *Method) SetHasDefer(val bool) *Method {
	m.SetFlag(METHOD_HAS_DEFER_FLAG, val)
	return m
}

func (m *Method) IsReplaced() bool {
	return m.Flags.HasFlag(METHOD_REPLACED_FLAG)
}

func (m *Method) SetReplaced(val bool) *Method {
	m.SetFlag(METHOD_REPLACED_FLAG, val)
	return m
}

func (m *Method) IsChecked() bool {
	return m.Flags.HasFlag(METHOD_CHECKED_FLAG)
}

func (m *Method) SetChecked(val bool) *Method {
	m.SetFlag(METHOD_CHECKED_FLAG, val)
	return m
}

func (m *Method) IsAbstract() bool {
	return m.Flags.HasFlag(METHOD_ABSTRACT_FLAG)
}

func (m *Method) SetAbstract(abstract bool) *Method {
	m.SetFlag(METHOD_ABSTRACT_FLAG, abstract)
	return m
}

func (m *Method) IsDefinable() bool {
	if m.IsCompiled() || m.IsMacro() || m.IsNative() {
		return false
	}

	if m.Base != nil {
		return m.Base.Body != nil || m.Base.IsAttribute() || m.Base.IsNative()
	}

	return m.Body != nil || m.IsAttribute()
}

func (m *Method) IsSetter() bool {
	nameString := m.Name.String()
	if len(nameString) < 1 {
		return false
	}

	return nameString[len(nameString)-1] == '='
}

func (m *Method) IsCompilable() bool {
	return !m.IsAbstract() && !m.IsCompiled() && !m.IsAttribute()
}

func (m *Method) IsCompiled() bool {
	return m.Flags.HasFlag(METHOD_COMPILED_FLAG)
}

func (m *Method) SetCompiled(compiled bool) *Method {
	m.SetFlag(METHOD_COMPILED_FLAG, compiled)
	return m
}

func (m *Method) IsSealed() bool {
	return m.Flags.HasFlag(METHOD_SEALED_FLAG)
}

func (m *Method) SetSealed(sealed bool) *Method {
	m.SetFlag(METHOD_SEALED_FLAG, sealed)
	return m
}

func (m *Method) IsNative() bool {
	return m.Flags.HasFlag(METHOD_NATIVE_FLAG)
}

func (m *Method) SetNative(native bool) *Method {
	m.SetFlag(METHOD_NATIVE_FLAG, native)
	return m
}

func (m *Method) IsAttribute() bool {
	return m.Flags.HasFlag(METHOD_ATTRIBUTE_FLAG)
}

func (m *Method) SetAttribute(val bool) *Method {
	m.SetFlag(METHOD_ATTRIBUTE_FLAG, val)
	return m
}

func (m *Method) SetFlag(flag bitfield.BitFlag16, val bool) {
	if val {
		m.Flags.SetFlag(flag)
	} else {
		m.Flags.UnsetFlag(flag)
	}
}

func NewMethod(docComment string, flags bitfield.BitFlag16, name symbol.Symbol, typeParams []*TypeParameter, params []*Parameter, returnType Type, throwType Type, definedUnder Namespace) *Method {
	var optParamCount int
	var hasNamedRestParam bool
	postParamCount := -1
	for _, param := range params {
		switch param.Kind {
		case NormalParameterKind:
			if postParamCount != -1 {
				postParamCount++
			}
		case DefaultValueParameterKind:
			optParamCount++
			if postParamCount != -1 {
				postParamCount++
			}
		case PositionalRestParameterKind:
			postParamCount++
		case NamedRestParameterKind:
			hasNamedRestParam = true
		}
	}
	m := &Method{
		Name:               name,
		TypeParameters:     typeParams,
		docComment:         docComment,
		Params:             params,
		ReturnType:         returnType,
		ThrowType:          throwType,
		DefinedUnder:       definedUnder,
		OptionalParamCount: optParamCount,
		PostParamCount:     postParamCount,
		useFiles:           concurrent.NewSet[string](),
		UsedInConstants:    make(ds.Set[symbol.Symbol]),
		UsedConstants:      make(ds.Set[symbol.Symbol]),
		Flags:              bitfield.BitField16FromBitFlag(flags),
	}
	if hasNamedRestParam {
		m.SetNamedRestParam(true)
	}
	if name == symbol.S_init {
		m.InitialisedInstanceVariables = make(ds.Set[symbol.Symbol])
	}

	return m
}

func (m *Method) RequiredParamCount() int {
	requiredParamCount := len(m.Params) - m.OptionalParamCount
	if m.HasNamedRestParam() {
		requiredParamCount--
	}
	if m.HasPositionalRestParam() {
		requiredParamCount--
	}
	return requiredParamCount
}

func (m *Method) ExpectedParamCountString() string {
	requiredParamCount := m.RequiredParamCount()
	if m.HasNamedRestParam() || m.HasPositionalRestParam() {
		return fmt.Sprintf("%d...", requiredParamCount)
	}

	if requiredParamCount == len(m.Params) {
		return fmt.Sprintf("%d", requiredParamCount)
	}

	return fmt.Sprintf("%d...%d", requiredParamCount, len(m.Params))
}

func (m *Method) NamedRestParam() *Parameter {
	if m.HasNamedRestParam() {
		return m.Params[len(m.Params)-1]
	}
	return nil
}

func (m *Method) HasPositionalRestParam() bool {
	return m.PostParamCount != -1
}

func (m *Method) PositionalRestParamIndex() int {
	if m.PostParamCount == -1 {
		return -1
	}

	index := len(m.Params) - 1 - m.PostParamCount
	if m.HasNamedRestParam() {
		index--
	}
	return index
}

func (m *Method) PositionalRestParam() *Parameter {
	index := m.PositionalRestParamIndex()
	if index == -1 {
		return nil
	}
	return m.Params[index]
}

func (m *Method) NamespacedName() string {
	return m.inspect()
}

func (m *Method) inspect() string {
	return inspectMethod(m.DefinedUnder, m.Name)
}

func inspectMethod(namespace Namespace, methodName symbol.Symbol) string {
	switch scope := namespace.(type) {
	case *Class, *Mixin:
		return fmt.Sprintf("%s.:%s", scope.Name(), methodName.String())
	case *Interface:
		return fmt.Sprintf("%s.:%s", scope.Name(), methodName.String())
	case *Module:
		return fmt.Sprintf("%s::%s", scope.Name(), methodName.String())
	case *SingletonClass:
		return fmt.Sprintf("%s::%s", scope.AttachedObject.Name(), methodName.String())
	case *Callable:
		return "call"
	case *MixinWithWhere:
		return inspectMethod(scope.Namespace, methodName)
	default:
		panic(fmt.Sprintf("method with invalid DefinedUnder: %#v, name: %s", namespace, methodName.String()))
	}
}

func (m *Method) InspectSignatureWithModifiersAndNamespace(showModifiers bool, namespace bool) string {
	buffer := new(strings.Builder)

	if showModifiers {
		if m.IsPure() {
			buffer.WriteString("pure ")
		}
		if m.IsAbstract() {
			buffer.WriteString("abstract ")
		}
		if m.IsSealed() {
			buffer.WriteString("sealed ")
		}
		if m.IsNative() {
			buffer.WriteString("native ")
		}
	}

	if m.IsMacro() {
		buffer.WriteString("macro ")

		if namespace {
			buffer.WriteString(m.inspect())
		} else {
			name := m.Name.String()
			buffer.WriteString(name[:len(name)-1])
		}
	} else {
		buffer.WriteString("def ")

		if namespace {
			buffer.WriteString(m.inspect())
		} else {
			buffer.WriteString(m.Name.String())
		}
	}

	if len(m.TypeParameters) > 0 {
		buffer.WriteRune('[')
		firstIteration := true
		for _, param := range m.TypeParameters {
			if !firstIteration {
				buffer.WriteString(", ")
			} else {
				firstIteration = false
			}
			switch param.Variance {
			case COVARIANT:
				buffer.WriteRune('+')
			case CONTRAVARIANT:
				buffer.WriteRune('-')
			case BIVARIANT:
				buffer.WriteString("+-")
			}
			buffer.WriteString(param.Name.String())
			if !IsNever(param.LowerBound) {
				buffer.WriteString(" > ")
				buffer.WriteString(Inspect(param.LowerBound))
			}
			if !IsAny(param.UpperBound) {
				buffer.WriteString(" < ")
				buffer.WriteString(Inspect(param.UpperBound))
			}
		}
		buffer.WriteRune(']')
	}

	buffer.WriteRune('(')
	firstIteration := true
	for _, param := range m.Params {
		if !firstIteration {
			buffer.WriteString(", ")
		} else {
			firstIteration = false
		}
		if param.IsPositionalRest() {
			buffer.WriteRune('*')
		} else if param.IsNamedRest() {
			buffer.WriteString("**")
		}
		buffer.WriteString(param.Name.String())
		if param.HasDefaultValue() {
			buffer.WriteRune('?')
		}
		buffer.WriteString(": ")
		buffer.WriteString(Inspect(param.Type))
	}
	buffer.WriteRune(')')
	returnType := m.ReturnType
	if returnType == nil {
		returnType = Void{}
	}
	buffer.WriteString(": ")
	buffer.WriteString(Inspect(returnType))

	throwType := m.ThrowType
	if throwType != nil && !IsNever(throwType) {
		buffer.WriteString(" ! ")
		buffer.WriteString(Inspect(throwType))
	}

	return buffer.String()
}

func (m *Method) InspectSignatureWithModifiers(showModifiers bool) string {
	return m.InspectSignatureWithModifiersAndNamespace(showModifiers, false)
}

func (m *Method) InspectIdentifierSignature() string {
	return m.InspectSignatureWithModifiersAndNamespace(true, true)
}

func (m *Method) InspectSignature() string {
	return m.InspectSignatureWithModifiers(true)
}

func (m *Method) InspectSignatureWithColor(showModifiers bool) string {
	return lexer.Colorize(m.InspectSignatureWithModifiers(showModifiers))
}

func (m *Method) ToNonLiteral(env *GlobalEnvironment) Type {
	return m
}

func (*Method) IsLiteral() bool {
	return false
}
