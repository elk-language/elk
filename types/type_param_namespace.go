package types

import (
	"iter"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/value/symbol"
)

type TypeParamNamespace struct {
	docComment string
	ForMethod  bool
	constants  ConstantMap
	subtypes   ConstantMap
}

var _ Namespace = &TypeParamNamespace{}

func (t *TypeParamNamespace) traverse(parent Type, enter func(node, parent Type) TraverseOption, leave func(node, parent Type) TraverseOption) TraverseOption {
	switch enter(t, parent) {
	case TraverseBreak:
		return TraverseBreak
	default:
		return leave(t, parent)
	}
}

func NewTypeParamNamespace(docComment string, forMethod bool) *TypeParamNamespace {
	return &TypeParamNamespace{
		docComment: docComment,
		ForMethod:  forMethod,
		constants:  make(ConstantMap),
		subtypes:   make(ConstantMap),
	}
}

func (t *TypeParamNamespace) Copy() *TypeParamNamespace {
	return &TypeParamNamespace{
		docComment: t.docComment,
		ForMethod:  t.ForMethod,
		constants:  t.constants,
		subtypes:   t.subtypes,
	}
}

func (t *TypeParamNamespace) DeepCopyEnv(oldEnv, newEnv *GlobalEnvironment) *TypeParamNamespace {
	newNamespace := t.Copy()

	newNamespace.constants = ConstantsDeepCopyEnv(t.constants, oldEnv, newEnv)
	newNamespace.subtypes = ConstantsDeepCopyEnv(t.subtypes, oldEnv, newEnv)

	return newNamespace
}

func (t *TypeParamNamespace) DeclarationFiles() *concurrent.Set[string] {
	return nil
}

func (t *TypeParamNamespace) AllDeclarationFiles() iter.Seq[string] {
	return func(yield func(string) bool) {}
}

func (t *TypeParamNamespace) AddDeclarationFile(string) {
	panic("cannot add declaration files in a type param namespace")
}

func (t *TypeParamNamespace) AllUseFiles() iter.Seq[string] {
	return func(yield func(string) bool) {}
}

func (t *TypeParamNamespace) UseFiles() *concurrent.Set[string] {
	return nil
}

func (t *TypeParamNamespace) AddUseFile(string) {}

func (t *TypeParamNamespace) Name() string {
	return ""
}

func (t *TypeParamNamespace) FullName() string {
	return ""
}

func (t *TypeParamNamespace) IdentifierName() string {
	return ""
}

func (t *TypeParamNamespace) inspect() string {
	return t.docComment
}

func (t *TypeParamNamespace) InspectSignature() string {
	return t.docComment
}

func (t *TypeParamNamespace) InspectIdentifierSignature() string {
	return t.docComment
}

func (t *TypeParamNamespace) DocComment() string {
	return t.docComment
}

func (t *TypeParamNamespace) IdentifierDocComment() string {
	return t.docComment
}

func (t *TypeParamNamespace) SetDocComment(string) {
	panic("cannot set doc comment on type param namespace")
}

func (t *TypeParamNamespace) AppendDocComment(string) {
	panic("cannot append doc comment on type param namespace")
}

func (t *TypeParamNamespace) Parent() Namespace {
	return nil
}

func (t *TypeParamNamespace) SetParent(Namespace) {
	panic("cannot set parent of type param namespaces")
}

func (t *TypeParamNamespace) Singleton() *SingletonClass {
	return nil
}

func (t *TypeParamNamespace) SetSingleton(*SingletonClass) {
	panic("cannot set singleton class of closure")
}

func (t *TypeParamNamespace) IsDefined() bool {
	return false
}

func (t *TypeParamNamespace) SetDefined(bool) {
	panic("cannot set `defined` in type param namespace")
}

func (t *TypeParamNamespace) IsAbstract() bool {
	return true
}

func (t *TypeParamNamespace) IsSealed() bool {
	return true
}

func (t *TypeParamNamespace) IsPrimitive() bool {
	return true
}

func (t *TypeParamNamespace) IsImmutable() bool {
	return true
}

func (t *TypeParamNamespace) IsNative() bool {
	return false
}

func (t *TypeParamNamespace) IsGeneric() bool {
	return false
}

func (t *TypeParamNamespace) TypeParameters() []*TypeParameter {
	return nil
}

func (t *TypeParamNamespace) SetTypeParameters([]*TypeParameter) {
	panic("cannot set type parameters on a type parameter namespace")
}

func (t *TypeParamNamespace) Constants() ConstantMap {
	return t.constants
}

func (t *TypeParamNamespace) Constant(name symbol.Symbol) (*Constant, bool) {
	result, ok := t.constants[name]
	return result, ok
}

func (t *TypeParamNamespace) ConstantString(name string) (*Constant, bool) {
	return t.Constant(symbol.ToSymbol(name))
}

func (t *TypeParamNamespace) DefineConstant(docComment string, name symbol.Symbol, val Type, declaration string) *Constant {
	constant := NewConstant(
		docComment,
		name,
		"",
		val,
		declaration,
	)
	t.constants[name] = constant
	return constant
}

func (t *TypeParamNamespace) DefineConstantWithFullName(docComment string, name symbol.Symbol, fullName string, val Type, declaration string) *Constant {
	constant := NewConstant(
		docComment,
		name,
		fullName,
		val,
		declaration,
	)
	t.constants[name] = constant
	return constant
}

func (t *TypeParamNamespace) Subtypes() ConstantMap {
	return nil
}

func (t *TypeParamNamespace) Subtype(name symbol.Symbol) (*Constant, bool) {
	result, ok := t.subtypes[name]
	return result, ok
}

func (t *TypeParamNamespace) MustSubtypeString(name string) Type {
	return t.subtypes[symbol.ToSymbol(name)].Type
}

func (t *TypeParamNamespace) MustSubtype(name symbol.Symbol) Type {
	return t.subtypes[name].Type
}

func (t *TypeParamNamespace) SubtypeString(name string) (*Constant, bool) {
	return t.Subtype(symbol.ToSymbol(name))
}

func (t *TypeParamNamespace) DefineSubtype(name symbol.Symbol, val Type) *Constant {
	constant := NewConstant(
		"",
		name,
		"",
		val,
		"",
	)
	t.subtypes[name] = constant
	return constant
}

func (t *TypeParamNamespace) DefineSubtypeWithFullName(name symbol.Symbol, fullName string, val Type) *Constant {
	constant := NewConstant(
		"",
		name,
		"",
		val,
		"",
	)
	t.subtypes[name] = constant
	return constant
}

func (t *TypeParamNamespace) Methods() MethodMap {
	return nil
}

func (t *TypeParamNamespace) Method(name symbol.Symbol) *Method {
	return nil
}

func (t *TypeParamNamespace) MethodString(name string) *Method {
	return nil
}

func (t *TypeParamNamespace) DefineMethod(docComment string, flags bitfield.BitFlag16, name symbol.Symbol, typeParams []*TypeParameter, params []*Parameter, returnType, throwType Type) *Method {
	panic("cannot define methods on type param namespaces")
}

func (t *TypeParamNamespace) SetMethod(name symbol.Symbol, method *Method) {
}

func (t *TypeParamNamespace) InstanceVariables() InstanceVariableMap {
	return nil
}

func (t *TypeParamNamespace) InstanceVariable(name symbol.Symbol) *InstanceVariable {
	return nil
}

func (t *TypeParamNamespace) InstanceVariableString(name string) *InstanceVariable {
	return nil
}

func (t *TypeParamNamespace) DefineInstanceVariable(name symbol.Symbol, ivar *InstanceVariable) {
	panic("cannot define instance variables on type param namespaces")
}

func (t *TypeParamNamespace) DefineClass(docComment string, primitive, abstract, sealed, noinit, immutable bool, name symbol.Symbol, parent Namespace, env *GlobalEnvironment, decl string) *Class {
	panic("cannot define classes on type param namespaces")
}

func (t *TypeParamNamespace) DefineModule(docComment string, name symbol.Symbol, env *GlobalEnvironment, decl string) *Module {
	panic("cannot define module on type param namespaces")
}

func (t *TypeParamNamespace) DefineMixin(docComment string, abstract bool, name symbol.Symbol, env *GlobalEnvironment, decl string) *Mixin {
	panic("cannot define mixins on type param namespaces")
}

func (t *TypeParamNamespace) DefineInterface(docComment string, name symbol.Symbol, env *GlobalEnvironment, decl string) *Interface {
	panic("cannot define interfaces on type param namespaces")
}

func (t *TypeParamNamespace) ToNonLiteral(env *GlobalEnvironment) Type {
	return t
}

func (*TypeParamNamespace) IsLiteral() bool {
	return false
}
