package types

import (
	"fmt"
	"iter"
	"slices"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/value/ivar"
	"github.com/elk-language/elk/value/symbol"
)

type NamespaceWithIvarIndices interface {
	Namespace
	IvarIndices() *ivar.IvarIndices
	SetIvarIndices(*ivar.IvarIndices)
	IsNative() bool
}

type Namespace interface {
	Type
	Identifier
	Name() string
	DocComment() string
	DeclarationFiles() *concurrent.Set[string]
	AllDeclarationFiles() iter.Seq[string]
	AddDeclarationFile(string)
	UseFiles() *concurrent.Set[string]
	AllUseFiles() iter.Seq[string]
	AddUseFile(string)
	SetDocComment(string)
	AppendDocComment(string)
	Parent() Namespace
	SetParent(Namespace)
	Singleton() *SingletonClass
	SetSingleton(*SingletonClass)
	IsAbstract() bool
	IsSealed() bool
	IsPrimitive() bool
	IsImmutable() bool
	IsGeneric() bool
	IsDefined() bool
	SetDefined(bool)
	IsNative() bool

	TypeParameters() []*TypeParameter
	SetTypeParameters([]*TypeParameter)

	Constants() ConstantMap
	Constant(name symbol.Symbol) (*Constant, bool)
	ConstantString(name string) (*Constant, bool)
	DefineConstant(docComment string, name symbol.Symbol, val Type, declaration string) *Constant
	DefineConstantWithFullName(docComment string, name symbol.Symbol, fullName string, val Type, declaration string) *Constant

	Subtypes() ConstantMap
	Subtype(name symbol.Symbol) (*Constant, bool)
	SubtypeString(name string) (*Constant, bool)
	MustSubtype(name symbol.Symbol) Type
	MustSubtypeString(name string) Type
	DefineSubtype(name symbol.Symbol, val Type) *Constant
	DefineSubtypeWithFullName(name symbol.Symbol, fullName string, val Type) *Constant

	Methods() MethodMap
	Method(name symbol.Symbol) *Method
	MethodString(name string) *Method
	DefineMethod(docComment string, flags bitfield.BitFlag16, name symbol.Symbol, typeParams []*TypeParameter, params []*Parameter, returnType, throwType Type) *Method
	SetMethod(name symbol.Symbol, method *Method)

	InstanceVariables() InstanceVariableMap
	InstanceVariable(name symbol.Symbol) *InstanceVariable
	InstanceVariableString(name string) *InstanceVariable
	DefineInstanceVariable(name symbol.Symbol, ivar *InstanceVariable)

	DefineClass(docComment string, primitive, abstract, sealed, noinit, immutable bool, name symbol.Symbol, parent Namespace, env *GlobalEnvironment, declaration string) *Class
	DefineModule(docComment string, name symbol.Symbol, env *GlobalEnvironment, declaration string) *Module
	DefineMixin(docComment string, abstract bool, name symbol.Symbol, env *GlobalEnvironment, declaration string) *Mixin
	DefineInterface(docComment string, name symbol.Symbol, env *GlobalEnvironment, declaration string) *Interface
}

func IsSingletonMacroContainerType(namespace Type) bool {
	switch namespace.(type) {
	case *Module, *SingletonClass, *UsingBufferNamespace:
		return true
	default:
		return false
	}
}

func IsSingletonMacroContainerNamespace(namespace Namespace) bool {
	switch namespace.(type) {
	case *Module, *SingletonClass, *UsingBufferNamespace:
		return true
	default:
		return false
	}
}

func SingletonMethodNamespace(namespace Namespace) Namespace {
	switch n := namespace.(type) {
	case *Class:
		return n.Singleton()
	case *Mixin:
		return n.Singleton()
	case *Module, *SingletonClass, *UsingBufferNamespace:
		return n
	default:
		return nil
	}
}

func TypeParametersDeepCopyEnv(typeParameters []*TypeParameter, oldEnv, newEnv *GlobalEnvironment) []*TypeParameter {
	newTypeParameters := make([]*TypeParameter, len(typeParameters))
	for name, typeParam := range typeParameters {
		newTypeParameters[name] = typeParam.DeepCopyEnv(oldEnv, newEnv)
	}
	return newTypeParameters
}

func ConstantsDeepCopyEnv(constants ConstantMap, oldEnv, newEnv *GlobalEnvironment) ConstantMap {
	newConstants := make(ConstantMap, len(constants))
	for constName, constant := range constants {
		newConstants[constName] = &Constant{
			name:            constName,
			fullName:        constant.fullName,
			Type:            DeepCopyEnv(constant.Type, oldEnv, newEnv),
			docComment:      constant.docComment,
			useFiles:        constant.useFiles.CloneUnsafeValue(),
			declarationFile: constant.declarationFile,
		}
	}
	return newConstants
}

func TypesDeepCopyEnv(types TypeMap, oldEnv, newEnv *GlobalEnvironment) TypeMap {
	newTypes := make(TypeMap, len(types))
	for typeName, typ := range types {
		newTypes[typeName] = DeepCopyEnv(typ, oldEnv, newEnv)
	}
	return newTypes
}

func InstanceVariablesDeepCopyEnv(ivars InstanceVariableMap, oldEnv, newEnv *GlobalEnvironment) InstanceVariableMap {
	newIvars := make(InstanceVariableMap, len(ivars))
	for name, ivar := range ivars {
		newIvars[name] = NewInstanceVariable(
			name,
			DeepCopyEnv(ivar.Type, oldEnv, newEnv),
			ivar.DocComment(),
			ivar.declarationFile,
			ivar.SingleAssignment,
		)
	}
	return newIvars
}

func MethodsDeepCopyEnv(methods MethodMap, oldEnv, newEnv *GlobalEnvironment) MethodMap {
	newMethods := make(MethodMap, len(methods))
	for methodName, method := range methods {
		newMethods[methodName] = method.DeepCopyEnv(oldEnv, newEnv)
	}
	return newMethods
}

func NamespaceHasAnyDefinableMethods(namespace Namespace) bool {
	for _, method := range namespace.Methods() {
		if method.IsDefinable() {
			return true
		}
	}

	return false
}

func ConstructTypeArgumentsFromTypeParameters(typeParams []*TypeParameter) *TypeArguments {
	typeArgMap := make(TypeArgumentMap, len(typeParams))
	typeArgOrder := make([]symbol.Symbol, len(typeParams))

	for i, typeParam := range typeParams {
		typeArg := NewTypeArgument(
			typeParam,
			typeParam.Variance,
		)
		typeArgMap[typeParam.Name] = typeArg
		typeArgOrder[i] = typeParam.Name
	}

	return NewTypeArguments(
		typeArgMap,
		typeArgOrder,
	)
}

func ConstructTypeArgumentsFromTypeParameterUpperBounds(typeParams []*TypeParameter) *TypeArguments {
	typeArgMap := make(TypeArgumentMap, len(typeParams))
	typeArgOrder := make([]symbol.Symbol, len(typeParams))

	for i, typeParam := range typeParams {
		arg := typeParam.UpperBound

		typeArg := NewTypeArgument(
			arg,
			typeParam.Variance,
		)
		typeArgMap[typeParam.Name] = typeArg
		typeArgOrder[i] = typeParam.Name
	}

	return NewTypeArguments(
		typeArgMap,
		typeArgOrder,
	)
}

func ConstructTypeArgumentsFromTypeParameterUpperBoundsAndVariance(typeParams []*TypeParameter, variance Variance) *TypeArguments {
	typeArgMap := make(TypeArgumentMap, len(typeParams))
	typeArgOrder := make([]symbol.Symbol, len(typeParams))

	for i, typeParam := range typeParams {
		arg := typeParam.UpperBound

		typeArg := NewTypeArgument(
			arg,
			variance,
		)
		typeArgMap[typeParam.Name] = typeArg
		typeArgOrder[i] = typeParam.Name
	}

	return NewTypeArguments(
		typeArgMap,
		typeArgOrder,
	)
}

func implementInterface(target Namespace, iface *Interface) {
	proxy := NewInterfaceProxy(iface, target.Parent())
	target.SetParent(proxy)
}

func ImplementInterface(target, interfaceNamespace Namespace) {
	switch implemented := interfaceNamespace.(type) {
	case *Interface:
		implementInterface(target, implemented)
	case *Generic:
		iface := implemented.Namespace.(*Interface)
		proxy := NewInterfaceProxy(iface, target.Parent())
		generic := NewGeneric(proxy, implemented.TypeArguments)
		target.SetParent(generic)
	default:
		panic(fmt.Sprintf("wrong interface type: %T", interfaceNamespace))
	}
}

func includeMixin(target Namespace, mixin *Mixin) {
	proxy := NewMixinProxy(mixin, target.Parent())
	target.SetParent(proxy)
}

func IncludeMixinWithWhere(target Namespace, mixin *Mixin, where []*TypeParameter) *MixinWithWhere {
	proxy := NewMixinProxy(mixin, target.Parent())
	mixinWithWhere := NewMixinWithWhere(proxy, target, where)
	target.SetParent(mixinWithWhere)
	return mixinWithWhere
}

func IncludeMixin(target, includedNamespace Namespace) {
	switch included := includedNamespace.(type) {
	case *Mixin:
		includeMixin(target, included)
	case *Generic:
		includedMixin := included.Namespace.(*Mixin)
		proxy := NewMixinProxy(includedMixin, target.Parent())
		generic := NewGeneric(proxy, included.TypeArguments)
		target.SetParent(generic)
	default:
		panic(fmt.Sprintf("wrong mixin type: %T", includedNamespace))
	}
}

// Includes a mixin temporarily in the macro expansion stage
func IncludeMixinForMacro(target Namespace, mixin *Mixin) {
	proxy := NewMixinProxy(mixin, target.Parent())
	temp := NewTemporaryParent(proxy)
	target.SetParent(temp)
}

func NamespaceDeclaresInstanceVariables(namespace Namespace) bool {
	for parent := range Parents(namespace) {
		if len(parent.InstanceVariables()) > 0 {
			return true
		}
	}

	return false
}

func NamespaceDeclaresMutableInstanceVariables(namespace Namespace) bool {
	for parent := range Parents(namespace) {
		for _, ivar := range parent.InstanceVariables() {
			if ivar == nil {
				continue
			}
			if !ivar.SingleAssignment {
				return true
			}
		}
	}

	return false
}

func GetInstanceVariableInNamespace(namespace Namespace, name symbol.Symbol) (*InstanceVariable, Namespace) {
	for parent := range Parents(namespace) {
		ivar := parent.InstanceVariable(name)
		if ivar != nil {
			return ivar, parent
		}
	}

	return nil, nil
}

func NamespacesAreEqual(left, right Namespace) bool {
	if left == right {
		return true
	}

	switch l := left.(type) {
	case *Mixin:
		switch r := right.(type) {
		case *MixinProxy:
			return l == r.Mixin
		}
	case *MixinProxy:
		switch r := right.(type) {
		case *Mixin:
			return l.Mixin == r
		case *MixinProxy:
			return l.Mixin == r.Mixin
		}
	case *Interface:
		switch r := right.(type) {
		case *InterfaceProxy:
			return l == r.Interface
		}
	case *InterfaceProxy:
		switch r := right.(type) {
		case *Interface:
			return l.Interface == r
		case *InterfaceProxy:
			return l.Interface == r.Interface
		}
	}

	return false
}

func GetConstantPath(fullConstantPath string) []string {
	return strings.Split(fullConstantPath, "::")
}

func GetConstantName(fullConstantPath string) string {
	constantPath := GetConstantPath(fullConstantPath)
	return constantPath[len(constantPath)-1]
}

func NameToConstantOk(fullSubtypePath string, env *GlobalEnvironment) (result Type, ok bool) {
	if env.Root == nil {
		return nil, false
	}

	subtypePath := GetConstantPath(fullSubtypePath)
	var namespace Namespace = env.Root
	var currentType Type = namespace
	for _, subtypeName := range subtypePath[:len(subtypePath)-1] {
		if namespace == nil {
			return nil, false
		}
		constant, ok := namespace.SubtypeString(subtypeName)
		if !ok {
			return nil, false
		}
		currentType = constant.Type

		namespace, _ = currentType.(Namespace)
	}
	constant, ok := namespace.ConstantString(subtypePath[len(subtypePath)-1])
	if !ok {
		return nil, false
	}

	return constant.Type, true
}

func NameToTypeOk(fullSubtypePath string, env *GlobalEnvironment) (Type, bool) {
	if env.Root == nil {
		return nil, false
	}

	subtypePath := GetConstantPath(fullSubtypePath)
	var namespace Namespace = env.Root
	var currentType Type = namespace
	for _, subtypeName := range subtypePath {
		if namespace == nil {
			return nil, false
		}
		constant, ok := namespace.SubtypeString(subtypeName)
		if !ok {
			return nil, false
		}
		currentType = constant.Type

		namespace, _ = currentType.(Namespace)
	}

	return currentType, true
}

func NameToType(fullSubtypePath string, env *GlobalEnvironment) Type {
	subtypePath := GetConstantPath(fullSubtypePath)
	var namespace Namespace = env.Root
	var currentType Type = namespace
	for _, subtypeName := range subtypePath {
		if namespace == nil {
			panic(
				fmt.Sprintf(
					"`%s` is not a namespace",
					InspectWithColor(currentType),
				),
			)
		}
		constant, ok := namespace.SubtypeString(subtypeName)
		if !ok {
			panic(
				fmt.Sprintf(
					"Undefined subtype `%s` in namespace `%s`",
					subtypeName,
					InspectWithColor(namespace),
				),
			)
		}
		currentType = constant.Type

		namespace, _ = currentType.(Namespace)
	}

	return currentType
}

func PathToNestedSubtype(path []symbol.Symbol, namespace Namespace) Type {
	var currentType Type = namespace
	for _, subtypeName := range path {
		if namespace == nil {
			panic(
				fmt.Sprintf(
					"`%s` is not a namespace",
					InspectWithColor(currentType),
				),
			)
		}
		constant, ok := namespace.Subtype(subtypeName)
		if !ok {
			panic(
				fmt.Sprintf(
					"Undefined subtype `%s` in namespace `%s`",
					subtypeName,
					InspectWithColor(namespace),
				),
			)
		}
		currentType = constant.Type

		namespace, _ = currentType.(Namespace)
	}

	return currentType
}

func GetType(namespace Namespace, path ...symbol.Symbol) Type {
	return PathToNestedSubtype(path, namespace)
}

func GetNamespace(namespace Namespace, path ...symbol.Symbol) Namespace {
	return PathToNestedNamespace(path, namespace)
}

func NameToNamespace(fullSubtypePath string, env *GlobalEnvironment) Namespace {
	return NameToType(fullSubtypePath, env).(Namespace)
}

func PathToNestedNamespace(path []symbol.Symbol, namespace Namespace) Namespace {
	return PathToNestedSubtype(path, namespace).(Namespace)
}

// Iterate over direct parents of the given namespace (including itself).
func DirectParents(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(parent Namespace) bool) {
		for parent := namespace; parent != nil; parent = parent.Parent() {
			if !yield(parent) {
				return
			}
		}
	}
}

func InspectInheritance(namespace Namespace) string {
	var buff strings.Builder

	i := 0
	for parent := range Parents(namespace) {
		if i > 0 {
			buff.WriteString(" > ")
		}
		fmt.Fprintf(&buff, "%s: %T", InspectWithColor(parent), parent)
		i++
	}

	return buff.String()
}

// Iterate over every parent of the given namespace (including itself).
func Parents(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(parent Namespace) bool) {
		if namespace == nil {
			return
		}
		namespaces := []Namespace{namespace}
		seenParents := make(ds.Set[string])

		for len(namespaces) > 0 {
			// Pop an element from the stack
			currentParent := namespaces[len(namespaces)-1]
			namespaces = namespaces[0 : len(namespaces)-1]

		parentLoop:
			for {
				if currentParent == nil {
					break
				}

				name := currentParent.Name()
				if len(name) > 0 && seenParents.Contains(name) {
					currentParent = currentParent.Parent()
					continue
				}
				seenParents.Add(name)

				switch cn := currentParent.(type) {
				case *MixinProxy:
					mixinParent := cn.Parent()
					if mixinParent != nil {
						namespaces = append(namespaces, mixinParent)
					}
					if !yield(currentParent) {
						return
					}

					currentParent = cn.Mixin.parent
					continue parentLoop
				case *InterfaceProxy:
					ifaceParent := cn.Parent()
					if ifaceParent != nil {
						namespaces = append(namespaces, ifaceParent)
					}
					if !yield(currentParent) {
						return
					}

					currentParent = cn.Interface.parent
					continue parentLoop
				case *Generic:
					switch g := cn.Namespace.(type) {
					case *MixinProxy:
						genericParent := cn.Parent()
						if genericParent != nil {
							namespaces = append(namespaces, genericParent)
						}
						if !yield(currentParent) {
							return
						}

						currentParent = g.Mixin.parent
						continue parentLoop
					case *InterfaceProxy:
						genericParent := cn.Parent()
						if genericParent != nil {
							namespaces = append(namespaces, genericParent)
						}
						if !yield(currentParent) {
							return
						}

						currentParent = g.Interface.parent
						continue parentLoop
					}
				case *TemporaryParent:
					switch t := cn.Namespace.(type) {
					case *MixinProxy:
						mixinParent := t.Parent()
						if mixinParent != nil {
							namespaces = append(namespaces, mixinParent)
						}
						if !yield(currentParent) {
							return
						}

						currentParent = t.Mixin.parent
						continue parentLoop
					}
				}

				if !yield(currentParent) {
					return
				}

				currentParent = currentParent.Parent()
			}
		}
	}
}

// iterate over every mixin that is included in the given namespace
func IncludedMixins(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(mixin Namespace) bool) {
		seenMixins := make(ds.Set[string])

		for parent := range Parents(namespace.Parent()) {
			switch n := parent.(type) {
			case *MixinProxy:
			case *Generic:
				if _, ok := n.Namespace.(*MixinProxy); !ok {
					continue
				}
			default:
				continue
			}

			name := parent.Name()
			if seenMixins.Contains(name) {
				continue
			}

			if !yield(parent) {
				return
			}

			seenMixins.Add(name)
		}
	}
}

// iterate backward over an iterator
func Backward[T any](iterator iter.Seq[T]) iter.Seq[T] {
	return func(yield func(element T) bool) {
		for _, element := range slices.Backward(slices.Collect(iterator)) {
			if !yield(element) {
				return
			}
		}
	}
}

// iterate over every mixin that is directly included in the given namespace
func DirectlyIncludedMixins(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(mixin Namespace) bool) {
		seenMixins := make(ds.Set[string])

		for parent := namespace.Parent(); parent != nil; parent = parent.Parent() {
			switch n := parent.(type) {
			case *MixinProxy:
			case *Generic:
				if _, ok := n.Namespace.(*MixinProxy); !ok {
					continue
				}
			case *Class:
				return
			default:
				continue
			}

			name := parent.Name()
			if seenMixins.Contains(name) {
				continue
			}

			if !yield(parent) {
				return
			}

			seenMixins.Add(name)
		}
	}
}

// iterate over every mixin that is directly included and
// every interface that is directly implemented in the given namespace
func DirectlyIncludedAndImplemented(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(mixin Namespace) bool) {
		seenMixins := make(ds.Set[string])

		for parent := namespace.Parent(); parent != nil; parent = parent.Parent() {
			switch n := parent.(type) {
			case *MixinProxy, *InterfaceProxy, *MixinWithWhere:
			case *Generic:
				switch n.Namespace.(type) {
				case *MixinProxy, *InterfaceProxy:
				default:
					continue
				}
			case *Class:
				return
			default:
				continue
			}

			name := parent.Name()
			if seenMixins.Contains(name) {
				continue
			}

			if !yield(parent) {
				return
			}

			seenMixins.Add(name)
		}
	}
}

// iterate over every interface that is implemented in the given namespace
func ImplementedInterfaces(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(iface Namespace) bool) {
		seenInterfaces := make(ds.Set[string])

		for parent := range Parents(namespace.Parent()) {
			switch n := parent.(type) {
			case *InterfaceProxy:
			case *Generic:
				if _, ok := n.Namespace.(*InterfaceProxy); !ok {
					continue
				}
			default:
				continue
			}

			name := parent.Name()
			if seenInterfaces.Contains(name) {
				continue
			}

			if !yield(parent) {
				return
			}

			seenInterfaces.Add(name)
		}
	}
}

// iterate over every interface that is directly implemented in the given namespace
func DirectlyImplementedInterfaces(namespace Namespace) iter.Seq[Namespace] {
	return func(yield func(iface Namespace) bool) {
		seenInterfaces := make(ds.Set[string])

		for parent := namespace.Parent(); parent != nil; parent = parent.Parent() {
			switch n := parent.(type) {
			case *InterfaceProxy:
			case *Generic:
				if _, ok := n.Namespace.(*InterfaceProxy); !ok {
					continue
				}
			case *Class:
				return
			default:
				continue
			}

			name := parent.Name()
			if seenInterfaces.Contains(name) {
				continue
			}

			if !yield(parent) {
				return
			}

			seenInterfaces.Add(name)
		}
	}
}

// Iterate over every subtype
func AllSubtypes(namespace Namespace) iter.Seq2[symbol.Symbol, *Constant] {
	return func(yield func(name symbol.Symbol, constant *Constant) bool) {
		for name, typ := range namespace.Subtypes() {
			if !yield(name, typ) {
				break
			}
		}
	}
}

// Iterate over every subtype, sorted by name
func SortedSubtypes(namespace Namespace) iter.Seq2[symbol.Symbol, *Constant] {
	return func(yield func(name symbol.Symbol, constant *Constant) bool) {
		subtypes := namespace.Subtypes()
		names := symbol.SortKeys(subtypes)

		for _, name := range names {
			typ := subtypes[name]
			if !yield(name, typ) {
				break
			}
		}
	}
}

// Iterate over every constant that is not a subtype
func AllConstants(namespace Namespace) iter.Seq2[symbol.Symbol, *Constant] {
	return func(yield func(name symbol.Symbol, constant *Constant) bool) {
		for name, typ := range namespace.Constants() {
			if _, ok := namespace.Subtype(name); ok {
				continue
			}

			if !yield(name, typ) {
				break
			}
		}
	}
}

// Iterate over every constant that is not a subtype, sorted by name
func SortedConstants(namespace Namespace) iter.Seq2[symbol.Symbol, *Constant] {
	return func(yield func(name symbol.Symbol, constant *Constant) bool) {
		constants := namespace.Constants()
		names := symbol.SortKeys(constants)
		for _, name := range names {
			constant := constants[name]
			if _, ok := namespace.Subtype(name); ok {
				continue
			}

			if !yield(name, constant) {
				break
			}
		}
	}
}

// Iterate over every method defined in the given namespace including the inherited ones
func AllMethods(namespace Namespace) iter.Seq2[symbol.Symbol, *Method] {
	return func(yield func(name symbol.Symbol, method *Method) bool) {
		seenMethods := make(ds.Set[symbol.Symbol])

		for parent := range Parents(namespace) {
			for name, method := range parent.Methods() {
				if seenMethods.Contains(name) {
					continue
				}

				if !yield(name, method) {
					return
				}
				seenMethods.Add(name)
			}
		}
	}
}

// Iterate over every method defined in the given namespace including the inherited ones, sorted by name
func SortedMethods(namespace Namespace) iter.Seq2[symbol.Symbol, *Method] {
	return func(yield func(name symbol.Symbol, method *Method) bool) {
		seenMethods := make(ds.Set[symbol.Symbol])

		for parent := range Parents(namespace) {
			methods := parent.Methods()
			names := symbol.SortKeys(methods)
			for _, name := range names {
				method := methods[name]
				if seenMethods.Contains(name) {
					continue
				}

				if !yield(name, method) {
					return
				}
				seenMethods.Add(name)
			}
		}
	}
}

// Iterate over every method defined directly under the given namespace
func OwnMethods(namespace Namespace) iter.Seq2[symbol.Symbol, *Method] {
	return func(yield func(name symbol.Symbol, method *Method) bool) {
		for name, method := range namespace.Methods() {
			if !yield(name, method) {
				break
			}
		}
	}
}

// Iterate over every method defined directly under the given namespace, sorted by name
func SortedOwnMethods(namespace Namespace) iter.Seq2[symbol.Symbol, *Method] {
	return func(yield func(name symbol.Symbol, method *Method) bool) {
		methods := namespace.Methods()
		names := symbol.SortKeys(methods)

		for _, name := range names {
			method := methods[name]
			if !yield(name, method) {
				break
			}
		}
	}
}

type InstanceVariable struct {
	name             symbol.Symbol
	Type             Type
	docComment       string
	SingleAssignment bool
	declarationFile  string
	useFiles         *concurrent.Set[string]
}

var _ GlobalIdentifier = &InstanceVariable{}

func (i *InstanceVariable) Identifier(namespace Namespace) string {
	return fmt.Sprintf("%s@%s", namespace.Name(), i.name.String())
}

func (i *InstanceVariable) IdentifierName() string {
	return fmt.Sprintf("@%s", i.name.String())
}

func (i *InstanceVariable) FullName() string {
	return i.IdentifierName()
}

func (i *InstanceVariable) Name() symbol.Symbol {
	return i.name
}

func (i *InstanceVariable) Kind() string {
	if i.SingleAssignment {
		return "value"
	}
	return "variable"
}

func (i *InstanceVariable) DocComment() string {
	return i.docComment
}

func (i *InstanceVariable) IdentifierDocComment() string {
	return i.docComment
}

func (i *InstanceVariable) DeclarationFile() string {
	return i.declarationFile
}

func (i *InstanceVariable) InspectSignature() string {
	var buf strings.Builder

	if i.SingleAssignment {
		buf.WriteString("val ")
	} else {
		buf.WriteString("var ")
	}

	buf.WriteString("@")
	buf.WriteString(i.name.String())
	buf.WriteString(": ")
	buf.WriteString(Inspect(i.Type))

	return buf.String()
}

func (i *InstanceVariable) InspectIdentifierSignature() string {
	return i.InspectSignature()
}

func (i *InstanceVariable) AllDeclarationFiles() iter.Seq[string] {
	return func(yield func(string) bool) {
		yield(i.declarationFile)
	}
}

func (i *InstanceVariable) UseFiles() *concurrent.Set[string] {
	return i.useFiles
}

func (i *InstanceVariable) AllUseFiles() iter.Seq[string] {
	return i.useFiles.All()
}

func (i *InstanceVariable) AddUseFile(file string) {
	i.useFiles.Add(file)
}

func (i *InstanceVariable) Copy() *InstanceVariable {
	return &InstanceVariable{
		name:             i.name,
		Type:             i.Type,
		docComment:       i.docComment,
		declarationFile:  i.declarationFile,
		SingleAssignment: i.SingleAssignment,
		useFiles:         i.useFiles,
	}
}

func NewInstanceVariable(name symbol.Symbol, typ Type, docComment string, declarationFile string, singleAssignment bool) *InstanceVariable {
	return &InstanceVariable{
		name:             name,
		Type:             typ,
		docComment:       docComment,
		declarationFile:  declarationFile,
		SingleAssignment: singleAssignment,
		useFiles:         concurrent.NewSet[string](),
	}
}

// Iterate over every instance variable defined in the given namespace including the inherited ones
func AllInstanceVariables(namespace Namespace) iter.Seq2[*InstanceVariable, Namespace] {
	return func(yield func(ivar *InstanceVariable, namespace Namespace) bool) {
		seenIvars := make(ds.Set[symbol.Symbol])

		for parent := range Parents(namespace) {
			for name, ivar := range parent.InstanceVariables() {
				if name == symbol.S_empty || seenIvars.Contains(name) {
					continue
				}

				if !yield(ivar, parent) {
					return
				}
				seenIvars.Add(name)
			}
		}
	}
}

// Iterate over every instance variable defined in the given namespace including the inherited ones
func SortedInstanceVariables(namespace Namespace) iter.Seq2[*InstanceVariable, Namespace] {
	return func(yield func(ivar *InstanceVariable, namespace Namespace) bool) {
		seenIvars := make(ds.Set[symbol.Symbol])

		for parent := range Parents(namespace) {
			ivars := parent.InstanceVariables()
			names := symbol.SortKeys(ivars)
			for _, name := range names {
				ivar := ivars[name]
				if name == symbol.S_empty || seenIvars.Contains(name) {
					continue
				}

				if !yield(ivar, parent) {
					return
				}
				seenIvars.Add(name)
			}
		}
	}
}

// Iterate over every instance variable defined directly under the given namespace
func OwnInstanceVariables(namespace Namespace) iter.Seq[*InstanceVariable] {
	return func(yield func(ivar *InstanceVariable) bool) {
		for name, ivar := range namespace.InstanceVariables() {
			if name == symbol.S_empty {
				continue
			}
			if !yield(ivar) {
				break
			}
		}
	}
}

// Iterate over every instance variable defined directly under the given namespace, sorted by name
func SortedOwnInstanceVariables(namespace Namespace) iter.Seq[*InstanceVariable] {
	return func(yield func(ivar *InstanceVariable) bool) {
		ivars := namespace.InstanceVariables()
		names := symbol.SortKeys(ivars)

		for _, name := range names {
			if name == symbol.S_empty {
				continue
			}
			ivar := ivars[name]
			if !yield(ivar) {
				break
			}
		}
	}
}
