package types

import (
	"fmt"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/value/ivar"
	"github.com/elk-language/elk/value/symbol"
)

type Class struct {
	parent         Namespace
	immutable      bool
	noinit         bool
	abstract       bool
	sealed         bool
	primitive      bool
	native         bool
	defined        bool
	compiled       bool
	Checked        bool
	singleton      *SingletonClass
	typeParameters []*TypeParameter
	ivarIndices    *ivar.IvarIndices
	Children       ds.Set[*Class]
	NamespaceBase
}

func (c *Class) traverse(parent Type, enter func(node, parent Type) TraverseOption, leave func(node, parent Type) TraverseOption) TraverseOption {
	switch enter(c, parent) {
	case TraverseBreak:
		return TraverseBreak
	default:
		return leave(c, parent)
	}
}

func (c *Class) InspectIdentifierSignature() string {
	return c.InspectSignature()
}

func (c *Class) InspectSignature() string {
	var buf strings.Builder

	if c.immutable {
		buf.WriteString("immutable ")
	}

	if c.noinit {
		buf.WriteString("noinit ")
	}

	if c.abstract {
		buf.WriteString("abstract ")
	}

	if c.sealed {
		buf.WriteString("sealed ")
	}

	if c.primitive {
		buf.WriteString("primitive ")
	}

	if c.native {
		buf.WriteString("native ")
	}

	buf.WriteString("class ")
	buf.WriteString(c.name)

	if len(c.typeParameters) > 0 {
		buf.WriteByte('[')
		for i, typeParam := range c.typeParameters {
			if i != 0 {
				buf.WriteString(", ")
			}
			buf.WriteString(typeParam.InspectSignature())
		}
		buf.WriteByte(']')
	}

	superclass := c.Superclass()
	if superclass != nil {
		buf.WriteString(" < ")
		buf.WriteString(Inspect(superclass))
	}

	return buf.String()
}

func (c *Class) IvarIndices() *ivar.IvarIndices {
	return c.ivarIndices
}

func (c *Class) SetIvarIndices(in *ivar.IvarIndices) {
	c.ivarIndices = in
}

func (c *Class) AttachedObjectName() string {
	if len(c.name) < 1 {
		return ""
	}
	if c.name[0] != '&' {
		return ""
	}

	return c.name[1:]
}

func (c *Class) IsGeneric() bool {
	return len(c.typeParameters) > 0
}

func (c *Class) TypeParameters() []*TypeParameter {
	return c.typeParameters
}

func (c *Class) SetTypeParameters(t []*TypeParameter) {
	c.typeParameters = t
}

func (c *Class) SetNoInit(noinit bool) *Class {
	c.noinit = noinit
	return c
}

func (c *Class) IsNoInit() bool {
	return c.noinit
}

func (c *Class) SetImmutable(immutable bool) *Class {
	c.immutable = immutable
	return c
}

func (c *Class) IsImmutable() bool {
	return c.immutable
}

func (c *Class) SetAbstract(abstract bool) *Class {
	c.abstract = abstract
	return c
}

func (c *Class) IsAbstract() bool {
	return c.abstract
}

func (c *Class) SetSealed(sealed bool) *Class {
	c.sealed = sealed
	return c
}

func (c *Class) IsSealed() bool {
	return c.sealed
}

func (c *Class) SetNative(native bool) *Class {
	c.native = native
	return c
}

func (c *Class) IsNative() bool {
	return c.native
}

func (c *Class) SetPrimitive(primitive bool) *Class {
	c.primitive = primitive
	return c
}

func (c *Class) IsPrimitive() bool {
	return c.primitive
}

func (c *Class) IsDefined() bool {
	return c.defined
}

func (c *Class) SetDefined(val bool) {
	c.defined = val
}

func (c *Class) IsCompiled() bool {
	return c.compiled
}

func (c *Class) SetCompiled(val bool) {
	c.compiled = val
}

func (c *Class) Parent() Namespace {
	return c.parent
}

func (c *Class) Singleton() *SingletonClass {
	return c.singleton
}

func (c *Class) SetSingleton(singleton *SingletonClass) {
	c.singleton = singleton
}

func getClass(namespace Namespace) Namespace {
	switch namespace := namespace.(type) {
	case *Class:
		return namespace
	case *Generic:
		if _, ok := namespace.Namespace.(*Class); ok {
			return namespace
		}
	case *TemporaryParent:
		return getClass(namespace.Namespace)
	}
	return nil
}

func (c *Class) Superclass() Namespace {
	var currentParent Namespace = c.parent
	for {
		if currentParent == nil {
			return nil
		}
		if class := getClass(currentParent); class != nil {
			return class
		}

		currentParent = currentParent.Parent()
	}
}

func (c *Class) SetParent(parent Namespace) {
	c.parent = parent
	c.registerAsChild(parent)

	superclass := c.Superclass()
	if superclass != nil && c.singleton != nil {
		singleton := superclass.Singleton()
		c.singleton.parent = singleton
		singleton.registerAsChild(c.singleton)
	}
}

func (c *Class) registerAsChild(parent Namespace) {
	switch parent := parent.(type) {
	case *Class:
		if parent.Children == nil {
			parent.Children = ds.Set[*Class]{}
		}
		parent.Children.Add(c)
	case *Generic:
		c.registerAsChild(parent.Namespace)
	}
}

func (c *Class) RemoveTemporaryParents(env *GlobalEnvironment) {
	if _, ok := c.parent.(*TemporaryParent); !ok {
		return
	}

	c.parent = nil
	c.singleton.parent = env.StdSubtypeClass(symbol.C_Class)
}

func NewClass(
	docComment string,
	abstract,
	sealed,
	primitive,
	noinit,
	immutable bool,
	name string,
	parent Namespace,
	env *GlobalEnvironment,
) *Class {
	class := &Class{
		primitive:     primitive,
		sealed:        sealed,
		abstract:      abstract,
		noinit:        noinit,
		immutable:     immutable,
		native:        env.Init,
		NamespaceBase: MakeNamespaceBase(docComment, name),
	}
	class.singleton = NewSingletonClass(class, env.StdSubtypeClass(symbol.C_Class))
	class.SetParent(parent)

	return class
}

func NewClassWithDetails(
	docComment string,
	abstract,
	sealed,
	primitive bool,
	name string,
	parent Namespace,
	consts ConstantMap,
	subtypes ConstantMap,
	methods MethodMap,
	env *GlobalEnvironment,
) *Class {
	class := &Class{
		primitive: primitive,
		abstract:  abstract,
		sealed:    sealed,
		native:    env.Init,
		NamespaceBase: NamespaceBase{
			docComment:       docComment,
			name:             name,
			constants:        consts,
			subtypes:         subtypes,
			methods:          methods,
			declarationFiles: concurrent.MakeSet[string](),
			useFiles:         concurrent.MakeSet[string](),
		},
	}
	class.singleton = NewSingletonClass(class, env.StdSubtypeClass(symbol.C_Class))
	class.SetParent(parent)

	return class
}

func (c *Class) DefineMethod(docComment string, flags bitfield.BitFlag16, name symbol.Symbol, typeParams []*TypeParameter, params []*Parameter, returnType, throwType Type) *Method {
	method := NewMethod(docComment, flags, name, typeParams, params, returnType, throwType, c)
	c.SetMethod(name, method)
	return method
}

func (c *Class) inspect() string {
	return c.name
}

func (c *Class) ToNonLiteral(env *GlobalEnvironment) Type {
	return c
}

func (*Class) IsLiteral() bool {
	return false
}

func (c *Class) Copy() *Class {
	return &Class{
		parent:         c.parent,
		noinit:         c.noinit,
		primitive:      c.primitive,
		sealed:         c.sealed,
		abstract:       c.abstract,
		defined:        c.defined,
		native:         c.native,
		compiled:       c.compiled,
		singleton:      c.singleton,
		typeParameters: c.typeParameters,
		NamespaceBase: NamespaceBase{
			docComment:       c.docComment,
			name:             c.name,
			constants:        c.constants,
			subtypes:         c.subtypes,
			methods:          c.methods,
			declarationFiles: concurrent.MakeSet[string](),
			useFiles:         concurrent.MakeSet[string](),
		},
	}
}

func (c *Class) DeepCopyEnv(oldEnv, newEnv *GlobalEnvironment) *Class {
	classConstantPath := GetConstantPath(c.name)
	parentNamespace := DeepCopyNamespacePath(classConstantPath[:len(classConstantPath)-1], oldEnv, newEnv)

	if newType, ok := NameToTypeOk(c.name, newEnv); ok {
		return newType.(*Class)
	}

	newClass := &Class{
		noinit:        c.noinit,
		abstract:      c.abstract,
		sealed:        c.sealed,
		primitive:     c.primitive,
		defined:       c.defined,
		native:        c.native,
		compiled:      c.compiled,
		Checked:       c.Checked,
		NamespaceBase: MakeNamespaceBase(c.docComment, c.name),
	}
	classConstantName := classConstantPath[len(classConstantPath)-1]
	parentNamespace.DefineSubtype(symbol.ToSymbol(classConstantName), newClass)

	newClass.singleton = nil
	newClass.singleton = DeepCopyEnv(c.singleton, oldEnv, newEnv).(*SingletonClass)

	newClass.typeParameters = TypeParametersDeepCopyEnv(c.typeParameters, oldEnv, newEnv)
	newClass.methods = MethodsDeepCopyEnv(c.methods, oldEnv, newEnv)
	newClass.instanceVariables = InstanceVariablesDeepCopyEnv(c.instanceVariables, oldEnv, newEnv)
	newClass.constants = ConstantsDeepCopyEnv(c.constants, oldEnv, newEnv)
	newClass.subtypes = ConstantsDeepCopyEnv(c.subtypes, oldEnv, newEnv)

	if c.parent != nil {
		newClass.parent = DeepCopyEnv(c.parent, oldEnv, newEnv).(Namespace)
	}
	return newClass
}

// Used for debugging deep copies of types
func (c *Class) inspectInheritance() {
	fmt.Printf("Inheritance: ")
	for p := range Parents(c) {
		fmt.Printf(" -> %s(%T:%p", I(p), p, p)
		switch p := p.(type) {
		case *Generic:
			fmt.Printf(" %T:%p", p.Namespace, p.Namespace)
			fmt.Printf("[&:%p", p.ArgumentMap)
			for _, val := range p.ArgumentMap {
				switch t := val.Type.(type) {
				case *TypeParameter:
					fmt.Printf(" %s:%p", t.InspectSignatureWithColor(), t)
				}
			}
			fmt.Print("]")
			switch n := p.Namespace.(type) {
			case *InterfaceProxy:
				fmt.Printf(" %T:%p", n.Interface, n.Interface)
			case *MixinProxy:
				fmt.Printf(" %T:%p", n.Mixin, n.Mixin)
			}
		}

		fmt.Print(")")
	}
	fmt.Println()
}
