package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/lexer"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/types/checker"
	"github.com/elk-language/elk/value/symbol"
)

// Compiles Elk headers

func main() {
	env := types.NewGlobalEnvironmentWithoutHeaders()
	workingDir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	pathToMainFile := filepath.Join(workingDir, "headers", "main.elh")
	_, errList := checker.CheckFile(pathToMainFile, env, bitfield.BitField32FromBitFlag(checker.HeaderFlag), nil)
	if len(errList) > 0 {
		fmt.Println(errList.HumanString(true, lexer.Colorizer{}))
		os.Exit(1)
	}
	buffer := new(bytes.Buffer)
	buffer.WriteString(
		`
			package types

			// This file is auto-generated, please do not edit it manually

			import (
				"github.com/elk-language/elk/value/symbol"
			)

			func setupGlobalEnvironmentFromHeaders(env *GlobalEnvironment) {
				objectClass := env.StdSubtypeClass(symbol.C_Object)
				namespace := env.Root
				var method *Method
				_ = method
		`,
	)

	buffer.WriteString("\n// Define all namespaces\n")
	defineSubtypesWithinNamespace(buffer, env.Root)

	buffer.WriteString("\n// Define methods, constants\n")
	defineMethodsWithinNamespace(buffer, env.Root, env, true)

	buffer.WriteString(
		`
			}
		`,
	)

	os.WriteFile("types/headers.go", buffer.Bytes(), 0666)
}

func namespaceHasContent(namespace types.Namespace, env *types.GlobalEnvironment) bool {
	objectClass := env.StdSubtypeClass(symbol.C_Object)
	_, isSingleton := namespace.(*types.SingletonClass)
	return len(namespace.Constants()) > 0 ||
		len(namespace.Methods()) > 0 ||
		len(namespace.InstanceVariables()) > 0 ||
		!isSingleton && namespace.Parent() != nil && namespace.Parent() != objectClass
}

func defineMethodsWithinNamespace(buffer *bytes.Buffer, namespace types.Namespace, env *types.GlobalEnvironment, root bool) {
	namespaceClass, namespaceIsClass := namespace.(*types.Class)
	hasContent := namespaceHasContent(namespace, env)
	objectClass := env.StdSubtypeClass(symbol.C_Object)

	if !hasContent {
		return
	}

	if root {
		buffer.WriteString(
			`
				{
					namespace := env.Root
			`,
		)
	} else {
		var namespaceType string

		switch namespace.(type) {
		case *types.Class:
			namespaceType = "Class"
		case *types.Mixin:
			namespaceType = "Mixin"
		case *types.Interface:
			namespaceType = "Interface"
		case *types.Module:
			namespaceType = "Module"
		}
		fmt.Fprintf(
			buffer,
			`
				{
					namespace := namespace.MustSubtypeString(%q).(*%s)
			`,
			types.GetConstantName(namespace.Name()),
			namespaceType,
		)
	}
	buffer.WriteString("\n_ = namespace\n")

	setTypeParameters(buffer, namespace)

	if namespaceIsClass {
		superclass := namespaceClass.Superclass()
		if superclass != nil && superclass != objectClass {

			fmt.Fprintf(
				buffer,
				`namespace.SetParent(%s)
				`,
				namespaceToCode(superclass),
			)
		}
	}

	includeMixinsAndImplementInterfaces(buffer, namespace, env)
	defineMethods(buffer, namespace)
	defineConstants(buffer, namespace)
	defineInstanceVariables(buffer, namespace)
	singleton := namespace.Singleton()
	if singleton != nil {
		defineMethodsWithinSingleton(buffer, singleton, env)
	}
	defineMethodsWithinSubtypes(buffer, namespace, env)

	buffer.WriteString("}")
}

func defineMethodsWithinSingleton(buffer *bytes.Buffer, namespace types.Namespace, env *types.GlobalEnvironment) {
	hasContent := namespaceHasContent(namespace, env)

	if !hasContent {
		return
	}

	fmt.Fprint(
		buffer,
		`
				{
					namespace := namespace.Singleton()
			`,
	)
	buffer.WriteString("\n_ = namespace\n")

	setTypeParameters(buffer, namespace)

	includeMixinsAndImplementInterfaces(buffer, namespace, env)
	defineMethods(buffer, namespace)
	defineConstants(buffer, namespace)
	defineInstanceVariables(buffer, namespace)
	singleton := namespace.Singleton()
	if singleton != nil {
		defineMethodsWithinNamespace(buffer, singleton, env, false)
	}
	defineMethodsWithinSubtypes(buffer, namespace, env)

	buffer.WriteString("}")
}

func includeMixinsAndImplementInterfaces(buffer *bytes.Buffer, namespace types.Namespace, env *types.GlobalEnvironment) {
	buffer.WriteString("\n// Include mixins and implement interfaces\n")
	for parent := range types.Backward(types.DirectlyIncludedAndImplemented(namespace)) {
		switch p := parent.(type) {
		case *types.MixinWithWhere:
			fmt.Fprintf(
				buffer,
				`
					{
						// %s
						mixin := NewMixin("", false, "", env)
				`,
				p.InspectExtend(),
			)

			buffer.WriteString("mixinWithWhere := IncludeMixinWithWhere(namespace, mixin, ")
			createTypeParametersForMixinWithWhere(buffer, p.Where)
			buffer.WriteString(")\n")

			fmt.Fprint(
				buffer,
				`
					{
						namespace := mixinWithWhere
						_ = namespace
				`,
			)
			defineTypeParametersInSubtypes(buffer, p)
			defineMethods(buffer, p)

			buffer.WriteString("}\n")
			buffer.WriteString("}\n")
		case *types.MixinProxy:
			fmt.Fprintf(
				buffer,
				`IncludeMixin(namespace, %s)
				`,
				namespaceToCode(p),
			)
		case *types.InterfaceProxy:
			fmt.Fprintf(
				buffer,
				`ImplementInterface(namespace, %s)
				`,
				namespaceToCode(p),
			)
		case *types.Generic:
			switch p.Namespace.(type) {
			case *types.MixinProxy:
				fmt.Fprintf(
					buffer,
					`IncludeMixin(namespace, %s)
					`,
					namespaceToCode(p),
				)
			case *types.InterfaceProxy:
				fmt.Fprintf(
					buffer,
					`ImplementInterface(namespace, %s)
					`,
					namespaceToCode(p),
				)
			}
		}
	}
}

func setTypeParameters(buffer *bytes.Buffer, namespace types.Namespace) {
	if !namespace.IsGeneric() {
		return
	}

	buffer.WriteString("\n// Set up type parameters\nvar typeParam *TypeParameter\n")
	fmt.Fprintf(
		buffer,
		"typeParams := make([]*TypeParameter, %d)\n",
		len(namespace.TypeParameters()),
	)

	for i, param := range namespace.TypeParameters() {
		fmt.Fprintf(
			buffer,
			`
				typeParam = NewTypeParameter(symbol.ToSymbol(%[1]q), namespace, Never{}, Any{}, nil, %[2]s, %[4]q)
				typeParams[%[3]d] = typeParam
				namespace.DefineSubtype(symbol.ToSymbol(%[1]q), typeParam)
				namespace.DefineConstant("", symbol.ToSymbol(%[1]q), NoValue{}, "")
			`,
			param.Name.String(),
			param.Variance.String(),
			i,
			position.PlaceholderElkPathFilename(param.DeclarationFile()),
		)

		if !types.IsNever(param.LowerBound) {
			fmt.Fprintf(
				buffer,
				"typeParam.LowerBound = %s\n",
				typeToCode(param.LowerBound, false),
			)
		}
		if !types.IsAny(param.UpperBound) {
			fmt.Fprintf(
				buffer,
				"typeParam.UpperBound = %s\n",
				typeToCode(param.UpperBound, false),
			)
		}
		if param.Default != nil {
			fmt.Fprintf(
				buffer,
				"typeParam.Default = %s\n",
				typeToCode(param.Default, false),
			)
		}
	}

	buffer.WriteString("\nnamespace.SetTypeParameters(typeParams)\n\n")
}

func createTypeParametersForMixinWithWhere(buffer *bytes.Buffer, typeParams []*types.TypeParameter) {
	buffer.WriteString(`[]*TypeParameter{`)
	for _, param := range typeParams {
		fmt.Fprintf(
			buffer,
			"NewTypeParameter(symbol.ToSymbol(%q), mixin, %s, %s, %s, %s, %q)",
			param.Name.String(),
			typeToCode(param.LowerBound, false),
			typeToCode(param.UpperBound, false),
			typeToCode(param.Default, false),
			param.Variance.String(),
			position.PlaceholderElkPathFilename(param.DeclarationFile()),
		)
	}
	buffer.WriteString("}")
}

func createTypeParameters(buffer *bytes.Buffer, typeParams []*types.TypeParameter) {
	buffer.WriteString(`[]*TypeParameter{`)
	for _, param := range typeParams {
		fmt.Fprintf(
			buffer,
			"%s,",
			typeToCode(param, true),
		)
	}
	buffer.WriteString("}")
}

func defineTypeParametersInSubtypes(buffer *bytes.Buffer, namespace types.Namespace) {
	for _, subtype := range types.SortedSubtypes(namespace) {
		param, ok := subtype.Type.(*types.TypeParameter)
		if !ok {
			continue
		}

		defineSubtype(buffer, param, param.Name.String())
	}
}

func defineConstants(buffer *bytes.Buffer, namespace types.Namespace) {
	buffer.WriteString("\n// Define constants\n")
	for name, constant := range types.SortedConstants(namespace) {
		fmt.Fprintf(
			buffer,
			"namespace.DefineConstant(%q, symbol.ToSymbol(%q), %s, %q)\n",
			constant.DocComment(),
			name.String(),
			typeToCode(constant.Type, false),
			position.PlaceholderElkPathFilename(constant.DeclarationFile()),
		)
	}
}

func defineInstanceVariables(buffer *bytes.Buffer, namespace types.Namespace) {
	buffer.WriteString("\n// Define instance variables\n")
	for ivar := range types.SortedOwnInstanceVariables(namespace) {
		fmt.Fprintf(
			buffer,
			"namespace.DefineInstanceVariable(symbol.ToSymbol(%q), NewInstanceVariable(symbol.ToSymbol(%q), %s, %q, %q, %t))\n",
			ivar.Name().String(),
			ivar.Name().String(),
			typeToCode(ivar.Type, false),
			ivar.DocComment(),
			position.PlaceholderElkPathFilename(ivar.DeclarationFile()),
			ivar.SingleAssignment,
		)
	}
}

func defineMethodsWithinSubtypes(buffer *bytes.Buffer, namespace types.Namespace, env *types.GlobalEnvironment) {
	for _, subtype := range types.SortedSubtypes(namespace) {
		subtypeNamespace, ok := subtype.Type.(types.Namespace)
		if !ok {
			continue
		}
		if subtypeNamespace == namespace {
			continue
		}

		defineMethodsWithinNamespace(buffer, subtypeNamespace, env, false)
	}
}

func methodConstructorArguments(buffer *bytes.Buffer, methodName symbol.Symbol, method *types.Method) {
	fmt.Fprintf(
		buffer,
		"%q, 0",
		method.DocComment(),
	)

	if method.IsAbstract() {
		buffer.WriteString("| METHOD_ABSTRACT_FLAG")
	}
	if method.IsSealed() {
		buffer.WriteString("| METHOD_SEALED_FLAG")
	}
	if method.IsNative() {
		buffer.WriteString("| METHOD_NATIVE_FLAG")
	}
	if method.IsGenerator() {
		buffer.WriteString("| METHOD_GENERATOR_FLAG")
	}
	if method.IsAsync() {
		buffer.WriteString("| METHOD_ASYNC_FLAG")
	}
	if method.IsPure() {
		buffer.WriteString("| METHOD_PURE_FLAG")
	}
	if method.IsOverload() {
		buffer.WriteString("| METHOD_OVERLOAD_FLAG")
	}

	fmt.Fprintf(
		buffer,
		", symbol.ToSymbol(%q), ",
		methodName.String(),
	)

	if len(method.TypeParameters) > 0 {
		buffer.WriteString("[]*TypeParameter{")
		for _, param := range method.TypeParameters {
			fmt.Fprintf(
				buffer,
				"%s,",
				typeToCode(param, true),
			)
		}
		buffer.WriteString("}, ")
	} else {
		buffer.WriteString("nil, ")
	}

	if len(method.Params) > 0 {
		buffer.WriteString("[]*Parameter{")
		for _, param := range method.Params {
			fmt.Fprintf(
				buffer,
				"NewParameter(%q, symbol.ToSymbol(%q), %s, %s, %t),",
				param.DocComment(),
				param.Name.String(),
				typeToCode(param.Type, false),
				param.Kind,
				param.InstanceVariable,
			)
		}
		buffer.WriteString("}, ")
	} else {
		buffer.WriteString("nil, ")
	}

	fmt.Fprintf(
		buffer,
		"%s, %s",
		typeToCode(method.ReturnType, false),
		typeToCode(method.ThrowType, false),
	)
}

func defineMethods(buffer *bytes.Buffer, namespace types.Namespace) {
	buffer.WriteString("\n// Define methods\n")

	for methodName, method := range types.SortedOwnMethods(namespace) {
		if method.IsRegisteredOverload() {
			continue
		}

		isInit := methodName == symbol.S_init
		hasOverloads := len(method.Overloads) > 0

		if isInit || hasOverloads {
			buffer.WriteString("method = ")
		}
		buffer.WriteString("namespace.DefineMethod(")

		methodConstructorArguments(buffer, methodName, method)

		buffer.WriteString(")\n")

		ivars := namespace.InstanceVariables()
		if isInit && len(ivars) > 0 {
			buffer.WriteString("ivars := method.InitialisedInstanceVariables\n")
			for name := range namespace.InstanceVariables() {
				if name == symbol.S_empty {
					continue
				}

				fmt.Fprintf(
					buffer,
					"ivars.Add(symbol.ToSymbol(%q))\n",
					name.String(),
				)
			}
		}

		if hasOverloads {
			for _, overload := range method.Overloads {
				buffer.WriteString("method.RegisterOverload(NewMethod(")
				methodConstructorArguments(buffer, methodName, overload)
				buffer.WriteString(", namespace))\n")
			}
		}
	}
}

func defineSubtypesWithinNamespace(buffer *bytes.Buffer, namespace types.Namespace) {
	for name, subtype := range types.SortedSubtypes(namespace) {
		if subtype.Type == namespace {
			continue
		}
		switch s := subtype.Type.(type) {
		case *types.Class:
			defineClass(buffer, s, name.String())
		case *types.Mixin:
			defineMixin(buffer, s, name.String())
		case *types.Module:
			defineModule(buffer, s, name.String())
		case *types.Interface:
			defineInterface(buffer, s, name.String())
		case *types.TypeParameter:
		default:
			defineSubtype(buffer, s, name.String())
		}
	}
}

func defineSubtype(buffer *bytes.Buffer, subtype types.Type, name string) {
	fmt.Fprintf(
		buffer,
		"namespace.DefineSubtype(symbol.ToSymbol(%q), %s)\n",
		name,
		typeToCode(subtype, true),
	)
}

func serializeLocation(loc *position.Location) string {
	if loc == nil {
		return "nil"
	}
	return fmt.Sprintf(
		"position.NewLocation(%q, %s)",
		loc.PlaceholderElkPathFilename(),
		serializeSpan(loc.Span),
	)
}

func serializeSpan(span *position.Span) string {
	if span == nil {
		return "nil"
	}
	return fmt.Sprintf(
		"position.NewSpan(%s, %s)",
		serializePosition(span.StartPos),
		serializePosition(span.EndPos),
	)
}

func serializePosition(pos *position.Position) string {
	if pos == nil {
		return "nil"
	}
	return fmt.Sprintf(
		"position.New(%d, %d, %d)",
		pos.ByteOffset,
		pos.Line,
		pos.Column,
	)
}

func defineClass(buffer *bytes.Buffer, class *types.Class, constantName string) {
	hasSubtypes := len(class.Subtypes()) > 0
	if hasSubtypes {
		buffer.WriteString(`{ namespace :=`)
	}

	var initialSuperclass string
	if class.Superclass() == nil {
		initialSuperclass = "nil"
	} else {
		initialSuperclass = "objectClass"
	}

	fmt.Fprintf(
		buffer,
		`namespace.TryDefineClass(%q, %t, %t, %t, %t, %t, symbol.ToSymbol(%q), %s, env, "")
		`,
		class.DocComment(),
		class.IsAbstract(),
		class.IsSealed(),
		class.IsPrimitive(),
		class.IsNoInit(),
		class.IsImmutable(),
		constantName,
		initialSuperclass,
	)

	defineSubtypesWithinNamespace(buffer, class)
	if hasSubtypes {
		buffer.WriteString("_ = namespace\n")
		buffer.WriteString("}\n")
	}
}

func defineMixin(buffer *bytes.Buffer, mixin *types.Mixin, constantName string) {
	hasSubtypes := len(mixin.Subtypes()) > 0
	if hasSubtypes {
		buffer.WriteString(`{ namespace :=`)
	}

	fmt.Fprintf(
		buffer,
		`namespace.TryDefineMixin(%q, %t, symbol.ToSymbol(%q), env, "")
		`,
		mixin.DocComment(),
		mixin.IsAbstract(),
		constantName,
	)

	defineSubtypesWithinNamespace(buffer, mixin)
	if hasSubtypes {
		buffer.WriteString("_ = namespace\n")
		buffer.WriteString("}\n")
	}
}

func defineModule(buffer *bytes.Buffer, module *types.Module, constantName string) {
	hasSubtypes := len(module.Subtypes()) > 0
	if hasSubtypes {
		buffer.WriteString(`{ namespace :=`)
	}

	fmt.Fprintf(
		buffer,
		`namespace.TryDefineModule(%q, symbol.ToSymbol(%q), env, "")
		`,
		module.DocComment(),
		constantName,
	)

	defineSubtypesWithinNamespace(buffer, module)
	if hasSubtypes {
		buffer.WriteString("_ = namespace\n")
		buffer.WriteString("}\n")
	}
}

func defineInterface(buffer *bytes.Buffer, iface *types.Interface, constantName string) {
	hasSubtypes := len(iface.Subtypes()) > 0
	if hasSubtypes {
		buffer.WriteString(`{ namespace :=`)
	}

	fmt.Fprintf(
		buffer,
		`namespace.TryDefineInterface(%q, symbol.ToSymbol(%q), env, "")
		`,
		iface.DocComment(),
		constantName,
	)

	defineSubtypesWithinNamespace(buffer, iface)
	if hasSubtypes {
		buffer.WriteString("_ = namespace\n")
		buffer.WriteString("}\n")
	}
}

// Serialise the type to Go code
func namespaceToCode(typ types.Namespace) string {
	switch t := typ.(type) {
	case nil:
		return "nil"
	case *types.Class:
		return fmt.Sprintf(
			"NameToType(%q, env).(*Class)",
			t.Name(),
		)
	case *types.SingletonClass:
		return fmt.Sprintf(
			"NameToNamespace(%q, env).Singleton()",
			t.AttachedObject.Name(),
		)
	case *types.Mixin:
		return fmt.Sprintf(
			"NameToType(%q, env).(*Mixin)",
			t.Name(),
		)
	case *types.MixinProxy:
		return fmt.Sprintf(
			"NameToType(%q, env).(*Mixin)",
			t.Name(),
		)
	case *types.Module:
		return fmt.Sprintf(
			"NameToType(%q, env).(*Module)",
			t.Name(),
		)
	case *types.Interface:
		return fmt.Sprintf(
			"NameToType(%q, env).(*Interface)",
			t.Name(),
		)
	case *types.InterfaceProxy:
		return fmt.Sprintf(
			"NameToType(%q, env).(*Interface)",
			t.Name(),
		)
	case *types.Generic:
		return typeToCode(typ, false)
	case *types.TypeParamNamespace:
		return fmt.Sprintf("NewTypeParamNamespace(%q, %t)", t.DocComment(), t.ForMethod)
	case *types.Callable:
		return typeToCode(typ, false)
	default:
		panic(
			fmt.Sprintf("invalid type: %T", typ),
		)
	}
}

// Serialise the type to Go code
func typeToCode(typ types.Type, init bool) string {
	switch t := typ.(type) {
	case nil:
		return "nil"
	case types.Any:
		return "Any{}"
	case types.Self:
		return "Self{}"
	case types.Void:
		return "Void{}"
	case types.Nil:
		return "Nil{}"
	case types.Bool:
		return "Bool{}"
	case types.True:
		return "True{}"
	case types.False:
		return "False{}"
	case types.Never:
		return "Never{}"
	case types.Untyped:
		return "Nothing{}"
	case *types.Not:
		return fmt.Sprintf(
			"NewNot(%s)",
			typeToCode(t.Type, init),
		)
	case *types.NamedType:
		if init {
			return fmt.Sprintf(
				"NewNamedType(%q, %q, %s, %q)",
				t.DocComment(),
				t.Name,
				typeToCode(t.Type, init),
				position.PlaceholderElkPathFilename(t.DeclarationFile()),
			)
		}

		return fmt.Sprintf(
			"NameToType(%q, env)",
			t.Name,
		)
	case *types.TypeParameter:
		namespaceName := t.Namespace.Name()
		if init || len(namespaceName) == 0 {
			return fmt.Sprintf(
				"NewTypeParameter(symbol.ToSymbol(%q), %s, %s, %s, %s, %s, %q)",
				t.Name.String(),
				namespaceToCode(t.Namespace),
				typeToCode(t.LowerBound, false),
				typeToCode(t.UpperBound, false),
				typeToCode(t.Default, false),
				t.Variance.String(),
				position.PlaceholderElkPathFilename(t.DeclarationFile()),
			)
		}

		return fmt.Sprintf(
			`NameToType("%s::%s", env)`,
			namespaceName,
			t.Name.String(),
		)
	case *types.Class:
		return fmt.Sprintf(
			"NameToType(%q, env)",
			t.Name(),
		)
	case *types.SingletonClass:
		return fmt.Sprintf(
			"NameToNamespace(%q, env).Singleton()",
			t.AttachedObject.Name(),
		)
	case *types.Mixin:
		return fmt.Sprintf(
			"NameToType(%q, env)",
			t.Name(),
		)
	case *types.Module:
		return fmt.Sprintf(
			"NameToType(%q, env)",
			t.Name(),
		)
	case *types.Interface:
		return fmt.Sprintf(
			"NameToType(%q, env)",
			t.Name(),
		)
	case *types.Nilable:
		return fmt.Sprintf(
			"NewNilable(%s)",
			typeToCode(t.Type, init),
		)
	case *types.Union:
		buff := new(strings.Builder)
		buff.WriteString("NewUnion(")
		for _, element := range t.Elements {
			fmt.Fprintf(
				buff,
				"%s, ",
				typeToCode(element, init),
			)
		}
		buff.WriteRune(')')
		return buff.String()
	case *types.Intersection:
		buff := new(strings.Builder)
		buff.WriteString("NewIntersection(")
		for _, element := range t.Elements {
			fmt.Fprintf(
				buff,
				"%s, ",
				typeToCode(element, init),
			)
		}
		buff.WriteRune(')')
		return buff.String()
	case *types.SymbolLiteral:
		return fmt.Sprintf("NewSymbolLiteral(%q)", t.Value)
	case *types.StringLiteral:
		return fmt.Sprintf("NewStringLiteral(%q)", t.Value)
	case *types.CharLiteral:
		return fmt.Sprintf("NewCharLiteral(%q)", t.Value)
	case *types.FloatLiteral:
		return fmt.Sprintf("NewFloatLiteral(%q)", t.Value)
	case *types.Float32Literal:
		return fmt.Sprintf("NewFloat32Literal(%q)", t.Value)
	case *types.Float64Literal:
		return fmt.Sprintf("NewFloat64Literal(%q)", t.Value)
	case *types.IntLiteral:
		return fmt.Sprintf("NewIntLiteral(%q)", t.Value)
	case *types.Int64Literal:
		return fmt.Sprintf("NewInt64Literal(%q)", t.Value)
	case *types.Int32Literal:
		return fmt.Sprintf("NewInt32Literal(%q)", t.Value)
	case *types.Int16Literal:
		return fmt.Sprintf("NewInt16Literal(%q)", t.Value)
	case *types.Int8Literal:
		return fmt.Sprintf("NewInt8Literal(%q)", t.Value)
	case *types.UIntLiteral:
		return fmt.Sprintf("NewUIntLiteral(%q)", t.Value)
	case *types.UInt64Literal:
		return fmt.Sprintf("NewUInt64Literal(%q)", t.Value)
	case *types.UInt32Literal:
		return fmt.Sprintf("NewUInt32Literal(%q)", t.Value)
	case *types.UInt16Literal:
		return fmt.Sprintf("NewUInt16Literal(%q)", t.Value)
	case *types.UInt8Literal:
		return fmt.Sprintf("NewUInt8Literal(%q)", t.Value)
	case *types.SingletonOf:
		return fmt.Sprintf("NewSingletonOf(%s)", typeToCode(t.Type, init))
	case *types.InstanceOf:
		return fmt.Sprintf("NewInstanceOf(%s)", typeToCode(t.Type, init))
	case *types.Generic:
		buff := new(strings.Builder)
		fmt.Fprintf(
			buff,
			"NewGeneric(%s, NewTypeArguments(TypeArgumentMap{",
			namespaceToCode(t.Namespace),
		)
		for name, arg := range t.TypeArguments.AllArguments() {
			fmt.Fprintf(
				buff,
				"symbol.ToSymbol(%q): NewTypeArgument(%s, %s),",
				name.String(),
				typeToCode(arg.Type, init),
				arg.Variance.String(),
			)
		}
		buff.WriteString("}, []symbol.Symbol{")

		for _, name := range t.TypeArguments.ArgumentOrder {
			fmt.Fprintf(
				buff,
				"symbol.ToSymbol(%q),",
				name.String(),
			)
		}
		buff.WriteString("}))")

		return buff.String()
	case *types.TypeParamNamespace:
		return fmt.Sprintf("NewTypeParamNamespace(%q, %t)", t.DocComment(), t.ForMethod)
	case *types.Callable:
		buff := new(strings.Builder)
		fmt.Fprintf(
			buff,
			"NewCallableWithMethod(%q, 0",
			t.Body.DocComment(),
		)

		if t.Body.IsAbstract() {
			buff.WriteString("| METHOD_ABSTRACT_FLAG")
		}
		if t.Body.IsSealed() {
			buff.WriteString("| METHOD_SEALED_FLAG")
		}
		if t.Body.IsNative() {
			buff.WriteString("| METHOD_NATIVE_FLAG")
		}
		if t.Body.IsGenerator() {
			buff.WriteString("| METHOD_GENERATOR_FLAG")
		}
		if t.Body.IsAsync() {
			buff.WriteString("| METHOD_ASYNC_FLAG")
		}

		fmt.Fprintf(
			buff,
			", symbol.ToSymbol(%q), ",
			t.Body.Name.String(),
		)

		if len(t.Body.TypeParameters) > 0 {
			buff.WriteString("[]*TypeParameter{")
			for _, param := range t.Body.TypeParameters {
				fmt.Fprintf(
					buff,
					"%s.(*TypeParameter),",
					typeToCode(param, false),
				)
			}
			buff.WriteString("}, ")
		} else {
			buff.WriteString("nil, ")
		}

		if len(t.Body.Params) > 0 {
			buff.WriteString("[]*Parameter{")
			for _, param := range t.Body.Params {
				fmt.Fprintf(
					buff,
					"NewParameter(%q, symbol.ToSymbol(%q), %s, %s, %t),",
					param.DocComment(),
					param.Name.String(),
					typeToCode(param.Type, false),
					param.Kind,
					param.InstanceVariable,
				)
			}
			buff.WriteString("}, ")
		} else {
			buff.WriteString("nil, ")
		}

		fmt.Fprintf(
			buff,
			"%s, %s, %t)",
			typeToCode(t.Body.ReturnType, false),
			typeToCode(t.Body.ThrowType, false),
			t.IsClosure,
		)
		return buff.String()
	default:
		panic(
			fmt.Sprintf("invalid type: %T", typ),
		)
	}
}
