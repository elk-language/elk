package checker

import (
	"fmt"
	"slices"

	"github.com/elk-language/elk/lexer"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/position/diagnostic"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value/symbol"
)

type typedefState uint8

const (
	NEW_TYPEDEF typedefState = iota
	CHECKING_MACRO_TYPEDEF
	CHECKED_MACRO_TYPEDEF
	CHECKING_TYPEDEF
	CHECKED_TYPEDEF
	ERROR_TYPEDEF
)

type typeDefinitionChecks struct {
	m     map[string]*typeDefinitionCheck
	order []string
}

type typeDefinitionCheck struct {
	entries []*typeDefinitionCheckEntry
	typ     types.Type
	state   typedefState
}

func (t *typeDefinitionChecks) addEntry(name string, typ types.Type, entry *typeDefinitionCheckEntry) {
	existingCheck, ok := t.m[name]
	if ok {
		existingCheck.entries = append(existingCheck.entries, entry)
	} else {
		t.m[name] = &typeDefinitionCheck{
			typ: typ,
			entries: []*typeDefinitionCheckEntry{
				entry,
			},
		}
		t.order = append(t.order, name)
	}
}

func newTypeDefinitionChecks() *typeDefinitionChecks {
	return &typeDefinitionChecks{
		m: make(map[string]*typeDefinitionCheck),
	}
}

type typeDefinitionCheckEntry struct {
	diagnostics    *diagnostic.SyncDiagnosticList
	filename       string
	constantScopes []*constantScope
	node           ast.ExpressionNode
	isNative       bool
}

func newTypeDefinitionCheckEntry(diagnostics *diagnostic.SyncDiagnosticList, filename string, constScopes []*constantScope, node ast.ExpressionNode, isNative bool) *typeDefinitionCheckEntry {
	return &typeDefinitionCheckEntry{
		diagnostics:    diagnostics,
		filename:       filename,
		constantScopes: constScopes,
		node:           node,
		isNative:       isNative,
	}
}

func (c *Checker) replaceSimpleNamespacePlaceholder(placeholder *types.ConstantPlaceholder, subtype, constant types.Type) {
	placeholder.Replaced = true
	usingConst := placeholder.Container[placeholder.AsName]
	newConstant := types.NewConstant(
		usingConst.DocComment(),
		usingConst.Name(),
		usingConst.FullName(),
		constant,
		usingConst.DeclarationFile(),
	)
	newConstant.UseFiles().CopyElements(usingConst.UseFiles())
	placeholder.Container[placeholder.AsName] = newConstant

	placeholder.Sibling.Replaced = true
	subtypeContainer := placeholder.Sibling.Container
	usingSubtype := subtypeContainer[placeholder.AsName]
	newSubtype := types.NewConstant(
		usingSubtype.DocComment(),
		usingSubtype.Name(),
		usingSubtype.FullName(),
		subtype,
		usingSubtype.DeclarationFile(),
	)
	newSubtype.UseFiles().CopyElements(usingSubtype.UseFiles())
	subtypeContainer[placeholder.AsName] = newSubtype
}

func (c *Checker) registerNamespaceDeclarationCheck(name string, node ast.ExpressionNode, typ types.Type, isNative bool) {
	c.typeDefinitionChecks.addEntry(
		name,
		typ,
		newTypeDefinitionCheckEntry(
			c.currentDiagnostics,
			c.Filename,
			c.constantScopesCopy(),
			node,
			isNative,
		),
	)
}

func (c *Checker) replaceTypePlaceholder(previousConstantType, newType types.Type) {
	placeholder, ok := previousConstantType.(*types.ConstantPlaceholder)
	if !ok {
		return
	}

	placeholder = placeholder.Sibling
	placeholder.Replaced = true
	usingConst := placeholder.Container[placeholder.AsName]
	newConstant := types.NewConstant(
		usingConst.DocComment(),
		usingConst.Name(),
		usingConst.FullName(),
		newType,
		usingConst.DeclarationFile(),
	)
	newConstant.UseFiles().CopyElements(usingConst.UseFiles())
	placeholder.Container[placeholder.AsName] = newConstant
}

func (c *Checker) registerNamedTypeCheck(node *ast.TypeDefinitionNode) {
	if c.TypeOf(node) != nil {
		return
	}
	container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(node.Constant)
	constantName := symbol.ToSymbol(extractConstantName(node.Constant))
	node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)

	switch constant.(type) {
	case *types.ConstantPlaceholder, nil:
	default:
		c.addRedeclaredConstantError(fullConstantName, node.Constant.Location())
	}

	namedType := types.NewNamedType(node.DocComment(), fullConstantName, nil, node.Location().FilePath)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(fullConstantName, node.DocComment(), node.Location())
	}
	container.DefineConstant("", constantName, types.NoValue{}, "")
	container.DefineSubtype(constantName, namedType)
	node.SetType(namedType)
	c.replaceTypePlaceholder(constant, namedType)

	c.typeDefinitionChecks.addEntry(
		namedType.Name,
		namedType,
		newTypeDefinitionCheckEntry(
			c.currentDiagnostics,
			c.Filename,
			c.constantScopesCopy(),
			node,
			false,
		),
	)
}

func (c *Checker) registerGenericNamedTypeCheck(node *ast.GenericTypeDefinitionNode) {
	if c.TypeOf(node) != nil {
		return
	}
	container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(node.Constant)
	constantName := symbol.ToSymbol(extractConstantName(node.Constant))
	node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)
	switch constant.(type) {
	case *types.ConstantPlaceholder, nil:
	default:
		c.addRedeclaredConstantError(fullConstantName, node.Constant.Location())
	}

	namedType := types.NewGenericNamedType(
		node.DocComment(),
		fullConstantName,
		nil,
		nil,
		node.Location().FilePath,
	)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(fullConstantName, node.DocComment(), node.Location())
	}
	container.DefineConstant("", constantName, types.NoValue{}, "")
	container.DefineSubtype(constantName, namedType)
	node.SetType(namedType)
	c.replaceTypePlaceholder(constant, namedType)

	c.typeDefinitionChecks.addEntry(
		namedType.Name,
		namedType,
		newTypeDefinitionCheckEntry(
			c.currentDiagnostics,
			c.Filename,
			c.constantScopesCopyWithoutCache(),
			node,
			false,
		),
	)
}

func (c *Checker) checkTypeIfNecessary(name string, location *position.Location) (ok bool) {
	if c.phase != initPhase {
		return true
	}
	typedefCheck, ok := c.typeDefinitionChecks.m[name]
	if !ok {
		return true
	}

	return c.checkTypeDefinition(typedefCheck, location)
}

func (c *Checker) checkNamedType(node *ast.TypeDefinitionNode) bool {
	namedType := c.TypeOf(node).(*types.NamedType)
	typeNode := c.checkTypeNode(node.TypeNode)
	typ := c.TypeOf(typeNode)
	namedType.Type = typ

	if c.LSPData != nil {
		c.LSPData.HashInput.Add(namedType.InspectSignature())
	}

	return true
}

func (c *Checker) checkGenericNamedType(node *ast.GenericTypeDefinitionNode) bool {
	namedType := c.TypeOf(node).(*types.GenericNamedType)

	typeParams := make([]*types.TypeParameter, 0, len(node.TypeParameters))
	typeParamMod := types.NewTypeParamNamespace(fmt.Sprintf("Type Parameter Container of %s", namedType.Name), false)
	c.pushConstScope(newConstantScope(typeParamMod, node.Span()))

	var defaultSeen bool
	for _, typeParamNode := range node.TypeParameters {
		varNode, ok := typeParamNode.(*ast.VariantTypeParameterNode)
		if !ok {
			continue
		}
		if varNode.Default != nil {
			defaultSeen = true
		} else if defaultSeen {
			c.addFailure(
				fmt.Sprintf(
					"required type parameter `%s` cannot appear after optional type parameters",
					lexer.Colorize(varNode.Name),
				),
				varNode.Location(),
			)
		}

		t := c.checkTypeParameterNode(varNode, typeParamMod, false)
		typeParams = append(typeParams, t)
		typeParamNode.SetType(t)
		typeParamMod.DefineSubtype(t.Name, t)
		typeParamMod.DefineConstant("", t.Name, types.NoValue{}, "")
	}

	prevMode := c.mode
	c.mode = namedGenericTypeDefinitionMode

	node.TypeNode = c.checkTypeNode(node.TypeNode)
	typ := c.TypeOf(node.TypeNode)
	namedType.Type = typ
	namedType.TypeParameters = typeParams

	if c.LSPData != nil {
		c.LSPData.HashInput.Add(namedType.InspectSignature())
	}

	c.mode = prevMode
	c.popConstScope(node.Span().EndPos)

	return true
}

// Check type definitions fully with error reporting
// after top level macros have been expanded.
func (c *Checker) checkTypeDefinitions() {
	for _, typeName := range c.typeDefinitionChecks.order {
		typedefCheck := c.typeDefinitionChecks.m[typeName]
		c.checkTypeDefinition(typedefCheck, nil)
	}
	c.typeDefinitionChecks = newTypeDefinitionChecks()
}

// Macros can be inherited, so we need to resolve the
// inheritance in a simple way (ignoring generics etc) without
// reporting errors, because not all types may be defined
// (some types are yet to be generated by macros).
//
// We define the parents in this stage with TemporaryParent.
// We will resolve the inheritance chain fully with error reporting
// after top-level macro expansion.
func (c *Checker) checkTypeDefinitionsForMacros() {
	for _, typeName := range c.typeDefinitionChecks.order {
		typedefCheck := c.typeDefinitionChecks.m[typeName]
		c.checkTypeDefinitionForMacros(typedefCheck, nil)
	}
}

func (c *Checker) checkTypeDefinitionForMacros(typedefCheck *typeDefinitionCheck, location *position.Location) bool {
	if typedefCheck.state == ERROR_TYPEDEF {
		return false
	}

	if typedefCheck.state == CHECKING_MACRO_TYPEDEF {
		c.addFailure(
			fmt.Sprintf("type `%s` circularly references itself", types.InspectWithColor(typedefCheck.typ)),
			location,
		)
		typedefCheck.state = ERROR_TYPEDEF
		return false
	}
	if typedefCheck.state == CHECKED_MACRO_TYPEDEF {
		return true
	}

	typedefCheck.state = CHECKING_MACRO_TYPEDEF

	prevFilename := c.Filename
	prevDiagnostics := c.currentDiagnostics
	prevConstantScopes := c.constantScopes
	for _, entry := range typedefCheck.entries {
		c.Filename = entry.filename
		c.currentDiagnostics = entry.diagnostics
		c.constantScopes = entry.constantScopes
		switch n := entry.node.(type) {
		case *ast.IncludeExpressionNode:
			for _, constant := range n.Constants {
				c.includeMixinForMacro(constant)
			}
		case *ast.ClassDeclarationNode:
			c.checkSuperclassForMacro(n)
		}
	}
	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.constantScopes = prevConstantScopes

	typedefCheck.state = CHECKED_MACRO_TYPEDEF
	return true
}

func (c *Checker) removeTemporaryParents(typ types.Type) {
	switch typ := typ.(type) {
	case *types.Mixin:
		typ.RemoveTemporaryParents(c.runtimeEnv)
	case *types.Class:
		typ.RemoveTemporaryParents(c.runtimeEnv)
	case *types.Module:
		typ.RemoveTemporaryParents()
	case *types.SingletonClass:
		typ.RemoveTemporaryParents(c.runtimeEnv)
	}
}

func (c *Checker) checkTypeDefinition(typedefCheck *typeDefinitionCheck, location *position.Location) bool {
	if typedefCheck.state == ERROR_TYPEDEF {
		return false
	}

	if typedefCheck.state == CHECKING_TYPEDEF {
		c.addFailure(
			fmt.Sprintf("type `%s` circularly references itself", types.InspectWithColor(typedefCheck.typ)),
			location,
		)
		typedefCheck.state = ERROR_TYPEDEF
		return false
	}
	if typedefCheck.state == CHECKED_TYPEDEF {
		return true
	}

	typedefCheck.state = CHECKING_TYPEDEF

	prevFilename := c.Filename
	prevDiagnostics := c.currentDiagnostics
	prevConstantScopes := c.constantScopes

	c.removeTemporaryParents(typedefCheck.typ)

	for _, entry := range typedefCheck.entries {
		c.Filename = entry.filename
		c.currentDiagnostics = entry.diagnostics
		c.constantScopes = entry.constantScopes
		switch n := entry.node.(type) {
		case *ast.TypeDefinitionNode:
			c.checkNamedType(n)
		case *ast.GenericTypeDefinitionNode:
			c.checkGenericNamedType(n)
		case *ast.IncludeExpressionNode:
			for _, constant := range n.Constants {
				c.includeMixin(constant, entry.isNative)
			}
			n.SetType(types.Untyped{})
		case *ast.ImplementExpressionNode:
			for _, constant := range n.Constants {
				c.implementInterface(constant)
			}
			n.SetType(types.Untyped{})
		case *ast.ClassDeclarationNode:
			c.checkClassInheritance(n, entry.isNative)
		case *ast.MixinDeclarationNode:
			c.checkMixinTypeParameters(n)
		case *ast.InterfaceDeclarationNode:
			c.checkInterfaceTypeParameters(n)
		case *ast.ExtendWhereBlockExpressionNode:
			c.checkExtendWhere(n)
		}
	}
	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.constantScopes = prevConstantScopes

	typedefCheck.state = CHECKED_TYPEDEF
	return true
}

func (c *Checker) includeMixinForMacro(node ast.ComplexConstantNode) {
	prevMode := c.mode
	c.mode = inheritanceMode

	constantType := c.getComplexConstantTypeForMacro(node)

	c.mode = prevMode

	if types.IsUntyped(constantType) || constantType == nil {
		return
	}
	target := c.currentConstScope().container

	var mixin *types.Mixin
	switch con := constantType.(type) {
	case *types.Mixin:
		mixin = con
	case *types.Generic:
		var ok bool
		mixin, ok = con.Namespace.(*types.Mixin)
		if !ok {
			return
		}
	default:
		return
	}

	if c.isSubtypeOfMixin(target, mixin) {
		return
	}

	switch t := target.(type) {
	case *types.Class, *types.SingletonClass, *types.Mixin:
		types.IncludeMixinForMacro(t, mixin)
	}
}

func (c *Checker) includeMixin(node ast.ComplexConstantNode, isNative bool) {
	prevMode := c.mode
	c.mode = inheritanceMode

	n := c.checkComplexConstantType(node)
	constantType := c.TypeOf(n)

	c.mode = prevMode

	if types.IsUntyped(constantType) || constantType == nil {
		return
	}
	target := c.currentConstScope().container

	var constantNamespace types.Namespace
	var mixin *types.Mixin
	switch con := constantType.(type) {
	case *types.Mixin:
		constantNamespace = con
		mixin = con
	case *types.Generic:
		var ok bool
		mixin, ok = con.Namespace.(*types.Mixin)
		if !ok {
			c.addFailure(
				"only mixins can be included",
				node.Location(),
			)
			return
		}
		isAlreadyIncluded, includedNamespace := c.includesMixin(target, mixin)
		includedGeneric, isGeneric := includedNamespace.(*types.Generic)
		if isAlreadyIncluded && isGeneric && !c.isTheSameType(con, includedGeneric, nil) {
			c.addFailure(
				fmt.Sprintf(
					"cannot include mixin `%s` since `%s` has already been included",
					types.InspectWithColor(con),
					types.InspectWithColor(includedGeneric),
				),
				node.Location(),
			)
			return
		}
		constantNamespace = con
	default:
		c.addFailure(
			"only mixins can be included",
			node.Location(),
		)
		return
	}
	node.SetType(constantNamespace)

	if c.isSubtypeOfMixin(target, mixin) {
		return
	}

	if target.IsPrimitive() && types.NamespaceDeclaresInstanceVariables(constantNamespace) {
		c.addFailure(
			fmt.Sprintf(
				"cannot include mixin with instance variables `%s` in primitive `%s`",
				types.InspectWithColor(constantType),
				types.InspectWithColor(target),
			),
			node.Location(),
		)
	}

	if target.IsImmutable() && types.NamespaceDeclaresMutableInstanceVariables(constantNamespace) {
		c.addFailure(
			fmt.Sprintf(
				"cannot include mixin with mutable instance variables `%s` in immutable `%s`",
				types.InspectWithColor(constantType),
				types.InspectWithColor(target),
			),
			node.Location(),
		)
	}

	switch t := target.(type) {
	case *types.Class, *types.SingletonClass, *types.Mixin:
		types.IncludeMixin(t, constantNamespace)
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot include `%s` in `%s`",
				types.InspectWithColor(constantType),
				types.InspectWithColor(t),
			),
			node.Location(),
		)
		return
	}

	if c.LSPData != nil {
		c.LSPData.AddHashInput("include %s, %s", types.Inspect(target), types.Inspect(constantNamespace))
	}

	if c.shouldCompile() && !isNative {
		c.compiler.CompileInclude(target, mixin, position.DefaultLocation)
	}
}

func (c *Checker) implementInterface(node ast.ComplexConstantNode) {
	prevMode := c.mode
	c.mode = inheritanceMode

	n := c.checkComplexConstantType(node)
	constantType := c.TypeOf(n)

	c.mode = prevMode

	if types.IsUntyped(constantType) || constantType == nil {
		return
	}
	var constantNamespace types.Namespace
	switch con := constantType.(type) {
	case *types.Interface:
		constantNamespace = con
	case *types.Generic:
		if _, ok := con.Namespace.(*types.Interface); !ok {
			c.addFailure(
				"only interfaces can be implemented",
				node.Location(),
			)
			return
		}
		constantNamespace = con
	default:
		c.addFailure(
			"only interfaces can be implemented",
			node.Location(),
		)
		return
	}

	target := c.currentConstScope().container

	switch t := target.(type) {
	case *types.Class:
		types.ImplementInterface(t, constantNamespace)
	case *types.Mixin:
		types.ImplementInterface(t, constantNamespace)
	case *types.Interface:
		types.ImplementInterface(t, constantNamespace)
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot implement `%s` in `%s`",
				types.InspectWithColor(constantType),
				types.InspectWithColor(t),
			),
			node.Location(),
		)
	}
}

func (c *Checker) checkInterfaceTypeParameters(node *ast.InterfaceDeclarationNode) {
	iface, ok := c.TypeOf(node).(*types.Interface)
	if !ok {
		return
	}
	c.pushConstScope(newLocalConstantScope(iface, node.Span()))

	typeParams := c.checkNamespaceTypeParameters(
		iface.Checked,
		node.TypeParameters,
		iface,
		iface.TypeParameters(),
		node.Location(),
	)
	if typeParams != nil {
		iface.SetTypeParameters(typeParams)
	}
	iface.Checked = true

	if c.LSPData != nil {
		c.LSPData.HashInput.Add(iface.InspectSignature())
	}

	c.popConstScope(node.Span().EndPos)
}

func (c *Checker) checkMixinTypeParameters(node *ast.MixinDeclarationNode) {
	mixin, ok := c.TypeOf(node).(*types.Mixin)
	if !ok {
		return
	}
	c.pushConstScope(newLocalConstantScope(mixin, node.Span()))

	typeParams := c.checkNamespaceTypeParameters(
		mixin.Checked,
		node.TypeParameters,
		mixin,
		mixin.TypeParameters(),
		node.Location(),
	)
	if typeParams != nil {
		mixin.SetTypeParameters(typeParams)
	}
	mixin.Checked = true

	if c.LSPData != nil {
		c.LSPData.HashInput.Add(mixin.InspectSignature())
	}

	c.popConstScope(node.Span().EndPos)
}

func (c *Checker) checkNamespaceTypeParameters(
	checked bool,
	typeParamNodes []ast.TypeParameterNode,
	namespace types.Namespace,
	oldTypeParams []*types.TypeParameter,
	location *position.Location,
) []*types.TypeParameter {
	prevMode := c.mode
	c.mode = inheritanceMode
	defer c.setMode(prevMode)

	if !checked {
		if len(typeParamNodes) > 0 {
			typeParams := make([]*types.TypeParameter, 0, len(typeParamNodes))
			var defaultSeen bool
			for _, typeParamNode := range typeParamNodes {
				varNode, ok := typeParamNode.(*ast.VariantTypeParameterNode)
				if !ok {
					continue
				}
				if varNode.Default != nil {
					defaultSeen = true
				} else if defaultSeen {
					c.addFailure(
						fmt.Sprintf(
							"required type parameter `%s` cannot appear after optional type parameters",
							lexer.Colorize(varNode.Name),
						),
						varNode.Location(),
					)
				}

				t := c.initTypeParameterNode(varNode, namespace)
				typeParams = append(typeParams, t)
				typeParamNode.SetType(t)
				namespace.DefineSubtype(t.Name, t)
				namespace.DefineConstant("", t.Name, types.NoValue{}, "")
				c.finishCheckingTypeParameterNode(t, varNode)
			}

			return typeParams
		}
		return nil
	}

	if len(typeParamNodes) != len(oldTypeParams) {
		c.addFailure(
			fmt.Sprintf(
				"type parameter count mismatch in `%s`, got: %d, expected: %d",
				types.InspectWithColor(namespace),
				len(typeParamNodes),
				len(oldTypeParams),
			),
			location,
		)
		return nil
	}

	for i := range len(oldTypeParams) {
		typeParamNode := typeParamNodes[i]
		oldTypeParam := oldTypeParams[i]

		varNode, ok := typeParamNode.(*ast.VariantTypeParameterNode)
		if !ok {
			continue
		}

		newTypeParam := c.checkTypeParameterNode(varNode, namespace, false)
		typeParamNode.SetType(newTypeParam)

		if newTypeParam.Name != oldTypeParam.Name ||
			newTypeParam.Variance != oldTypeParam.Variance ||
			!c.isTheSameType(newTypeParam.LowerBound, oldTypeParam.LowerBound, nil) ||
			!c.isTheSameType(newTypeParam.UpperBound, oldTypeParam.UpperBound, nil) {
			c.addFailure(
				fmt.Sprintf(
					"type parameter mismatch in `%s`, is `%s`, should be `%s`",
					types.InspectWithColor(namespace),
					newTypeParam.InspectSignature(),
					oldTypeParam.InspectSignature(),
				),
				location,
			)
		}
	}

	return nil
}

func (c *Checker) checkSuperclassForMacro(node *ast.ClassDeclarationNode) {
	class, ok := c.TypeOf(node).(*types.Class)
	if !ok || class.Checked {
		return
	}
	c.pushConstScope(newLocalConstantScope(class, node.Span()))
	defer c.popConstScope(node.Span().EndPos)

	var superclassType types.Type
	var superclass types.Namespace

superclassSwitch:
	switch node.Superclass.(type) {
	case *ast.NilLiteralNode:
	case nil:
		superclass = c.runtimeEnv.StdSubtypeClass(symbol.C_Object)
		superclassType = superclass
	default:
		prevMode := c.mode
		c.mode = inheritanceMode

		superclassType = c.getComplexConstantTypeForMacro(node.Superclass)

		c.mode = prevMode

		switch s := superclassType.(type) {
		case *types.Class:
			superclass = s
		case *types.Generic:
			superclass = s
			if _, ok := s.Namespace.(*types.Class); !ok {
				break superclassSwitch
			}
		default:
			break superclassSwitch
		}
	}

	if superclass == nil {
		return
	}

	temp := types.NewTemporaryParent(superclass)
	class.SetParent(temp)
}

func (c *Checker) checkClassInheritance(node *ast.ClassDeclarationNode, isNative bool) {
	class, ok := c.TypeOf(node).(*types.Class)
	if !ok {
		return
	}
	c.pushConstScope(newLocalConstantScope(class, node.Span()))
	typeParams := c.checkNamespaceTypeParameters(
		class.Checked,
		node.TypeParameters,
		class,
		class.TypeParameters(),
		node.Location(),
	)
	if typeParams != nil {
		class.SetTypeParameters(typeParams)
	}

	var superclassType types.Type
	var superclass types.Namespace

superclassSwitch:
	switch node.Superclass.(type) {
	case *ast.NilLiteralNode:
	case nil:
		superclass = c.runtimeEnv.StdSubtypeClass(symbol.C_Object)
		superclassType = superclass
	default:
		prevMode := c.mode
		c.mode = inheritanceMode

		node.Superclass = c.checkComplexConstantType(node.Superclass)
		superclassType = c.TypeOf(node.Superclass)

		c.mode = prevMode

		switch s := superclassType.(type) {
		case *types.Class:
			superclass = s
		case *types.Generic:
			superclass = s
			if _, ok := s.Namespace.(*types.Class); !ok {
				c.addFailure(
					fmt.Sprintf("`%s` is not a class", types.InspectWithColor(superclassType)),
					node.Superclass.Location(),
				)
				break superclassSwitch
			}
		default:
			if !types.IsUntyped(superclassType) && superclassType != nil {
				c.addFailure(
					fmt.Sprintf("`%s` is not a class", types.InspectWithColor(superclassType)),
					node.Superclass.Location(),
				)
			}
			break superclassSwitch
		}

		if superclass.IsSealed() && !c.IsHeader() {
			c.addFailure(
				fmt.Sprintf("cannot inherit from sealed class `%s`", types.InspectWithColor(superclassType)),
				node.Superclass.Location(),
			)
		}
		if class.IsPrimitive() && !superclass.IsPrimitive() {
			c.addFailure(
				fmt.Sprintf("class `%s` must not be primitive to inherit from non-primitive class `%s`", types.InspectWithColor(class), types.InspectWithColor(superclassType)),
				node.Superclass.Location(),
			)
		}
		if class.IsImmutable() && !superclass.IsImmutable() {
			c.addFailure(
				fmt.Sprintf("class `%s` must be mutable to inherit from mutable class `%s`", types.InspectWithColor(class), types.InspectWithColor(superclassType)),
				node.Superclass.Location(),
			)
		}

	}

	var previousSuperclass types.Type = class.Superclass()
	if !class.Checked && previousSuperclass == nil && superclass != nil {
		class.SetParent(superclass)
	} else if !c.isTheSameType(previousSuperclass, superclass, nil) {
		var location *position.Location
		if node.Superclass == nil {
			location = node.Location()
		} else {
			location = node.Superclass.Location()
		}

		if previousSuperclass == nil {
			previousSuperclass = types.Nil{}
		}
		c.addFailure(
			fmt.Sprintf(
				"superclass mismatch in `%s`, got `%s`, expected `%s`",
				types.InspectWithColor(class),
				types.InspectWithColor(superclassType),
				types.InspectWithColor(previousSuperclass),
			),
			location,
		)
	}
	if c.LSPData != nil {
		c.LSPData.HashInput.Add(class.InspectSignature())
	}

	class.Checked = true
	if c.shouldCompile() && !isNative {
		c.compiler.CompileClassInheritance(class, position.DefaultLocation)
	}

	c.popConstScope(node.Span().EndPos)
}

func (c *Checker) checkExtendWhere(node *ast.ExtendWhereBlockExpressionNode) {
	currentNamespace := c.currentConstScope().container
	if !currentNamespace.IsGeneric() {
		c.addFailure(
			fmt.Sprintf(
				"cannot use `%s` since namespace `%s` is not generic",
				lexer.Colorize("extend where"),
				types.InspectWithColor(currentNamespace),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return
	}

	mixin := types.NewMixin("", false, "", c.runtimeEnv)
	originalTypeParams := currentNamespace.TypeParameters()
	for _, typeParam := range originalTypeParams {
		mixin.DefineSubtypeWithFullName(
			typeParam.Name,
			fmt.Sprintf("%s::%s", currentNamespace.Name(), typeParam.Name.String()),
			typeParam,
		)
	}
	mixin.SetInstanceVariables(currentNamespace.InstanceVariables())

	prevMode := c.mode
	c.mode = inheritanceMode
	var where []*types.TypeParameter
	for _, whereTypeParamNode := range node.Where {
		whereTypeParamNode := whereTypeParamNode.(*ast.VariantTypeParameterNode)
		whereTypeParam := c.checkTypeParameterNode(whereTypeParamNode, mixin, true)
		originalTypeParamIndex := slices.IndexFunc(
			originalTypeParams,
			func(tp *types.TypeParameter) bool {
				return tp.Name == whereTypeParam.Name
			},
		)
		if originalTypeParamIndex == -1 {
			c.addFailure(
				fmt.Sprintf(
					"cannot add where constraints to nonexistent type parameter `%s`",
					lexer.Colorize(whereTypeParamNode.Name),
				),
				whereTypeParamNode.Location(),
			)
			continue
		}
		originalTypeParam := originalTypeParams[originalTypeParamIndex]

		var newLowerBound types.Type
		if whereTypeParam.LowerBound == nil {
			newLowerBound = originalTypeParam.LowerBound
		} else {
			if !c.isSubtype(originalTypeParam.LowerBound, whereTypeParam.LowerBound, nil) {
				c.addFailure(
					fmt.Sprintf(
						"type parameter `%s` in where clause should have a wider lower bound, has `%s`, should have `%s` or its supertype",
						lexer.Colorize(whereTypeParamNode.Name),
						types.InspectWithColor(whereTypeParam.LowerBound),
						types.InspectWithColor(originalTypeParam.LowerBound),
					),
					whereTypeParamNode.Location(),
				)
				continue
			}
			newLowerBound = whereTypeParam.LowerBound
		}

		var newUpperBound types.Type
		if whereTypeParam.UpperBound == nil {
			newUpperBound = originalTypeParam.UpperBound
		} else {
			if !c.isSubtype(whereTypeParam.UpperBound, originalTypeParam.UpperBound, nil) {
				c.addFailure(
					fmt.Sprintf(
						"type parameter `%s` in where clause should have a narrower upper bound, has `%s`, should have `%s` or its subtype",
						lexer.Colorize(whereTypeParamNode.Name),
						types.InspectWithColor(whereTypeParam.UpperBound),
						types.InspectWithColor(originalTypeParam.UpperBound),
					),
					whereTypeParamNode.Location(),
				)
				continue
			}
			newUpperBound = whereTypeParam.UpperBound
		}

		if whereTypeParam.Variance != types.INVARIANT {
			c.addFailure(
				fmt.Sprintf(
					"cannot modify the variance of type parameter `%s` in a where clause",
					lexer.Colorize(whereTypeParamNode.Name),
				),
				whereTypeParamNode.Location(),
			)
			continue
		}
		whereTypeParam.LowerBound = newLowerBound
		whereTypeParam.UpperBound = newUpperBound
		where = append(where, whereTypeParam)

		narrowerTypeParam := originalTypeParam.Copy()
		narrowerTypeParam.LowerBound = newLowerBound
		narrowerTypeParam.UpperBound = newUpperBound
		mixin.DefineSubtypeWithFullName(
			whereTypeParam.Name,
			fmt.Sprintf("%s::%s", currentNamespace.Name(), whereTypeParam.Name.String()),
			narrowerTypeParam,
		)
	}
	c.mode = prevMode

	mixinWithWhere := types.IncludeMixinWithWhere(currentNamespace, mixin, where)
	node.SetType(mixinWithWhere)
}

func (c *Checker) checkTypeParameterNode(node *ast.VariantTypeParameterNode, namespace types.Namespace, leaveNil bool) *types.TypeParameter {
	var variance types.Variance
	switch node.Variance {
	case ast.INVARIANT:
		variance = types.INVARIANT
	case ast.COVARIANT:
		variance = types.COVARIANT
	case ast.CONTRAVARIANT:
		variance = types.CONTRAVARIANT
	}

	var lowerType types.Type
	if node.LowerBound != nil {
		node.LowerBound = c.checkTypeNode(node.LowerBound)
		lowerType = c.TypeOf(node.LowerBound)
	} else if !leaveNil {
		lowerType = types.Never{}
	}

	var upperType types.Type
	if node.UpperBound != nil {
		node.UpperBound = c.checkTypeNode(node.UpperBound)
		upperType = c.TypeOf(node.UpperBound)
	} else if !leaveNil {
		upperType = types.Any{}
	}

	var def types.Type
	if node.Default != nil {
		node.Default = c.checkTypeNode(node.Default)
		def = c.TypeOf(node.Default)

		if lowerType != nil && !c.isSubtype(lowerType, def, node.Location()) ||
			upperType != nil && !c.isSubtype(def, upperType, node.Location()) {
			c.addFailure(
				fmt.Sprintf(
					"type parameter `%s` has an invalid default `%s`, should be a subtype of `%s` and supertype of `%s`",
					lexer.Colorize(node.Name),
					types.InspectWithColor(def),
					types.InspectWithColor(upperType),
					types.InspectWithColor(lowerType),
				),
				node.Default.Location(),
			)
		}
	}

	typeParam := types.NewTypeParameter(
		symbol.ToSymbol(node.Name),
		namespace,
		lowerType,
		upperType,
		def,
		variance,
		node.Location().FilePath,
	)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(typeParam.FullName(), "", node.Location())
	}
	return typeParam
}

func (c *Checker) initTypeParameterNode(node *ast.VariantTypeParameterNode, namespace types.Namespace) *types.TypeParameter {
	var variance types.Variance
	switch node.Variance {
	case ast.INVARIANT:
		variance = types.INVARIANT
	case ast.COVARIANT:
		variance = types.COVARIANT
	case ast.CONTRAVARIANT:
		variance = types.CONTRAVARIANT
	}

	typeParam := types.NewTypeParameter(
		symbol.ToSymbol(node.Name),
		namespace,
		nil,
		nil,
		nil,
		variance,
		node.Location().FilePath,
	)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(typeParam.FullName(), "", node.Location())
	}

	return typeParam
}

func (c *Checker) finishCheckingTypeParameterNode(typ *types.TypeParameter, node *ast.VariantTypeParameterNode) {
	var lowerType types.Type
	if node.LowerBound != nil {
		node.LowerBound = c.checkTypeNode(node.LowerBound)
		lowerType = c.TypeOf(node.LowerBound)
	} else {
		lowerType = types.Never{}
	}

	var upperType types.Type
	if node.UpperBound != nil {
		node.UpperBound = c.checkTypeNode(node.UpperBound)
		upperType = c.TypeOf(node.UpperBound)
	} else {
		upperType = types.Any{}
	}

	var def types.Type
	if node.Default != nil {
		node.Default = c.checkTypeNode(node.Default)
		def = c.TypeOf(node.Default)

		if lowerType != nil && !c.isSubtype(lowerType, def, node.Location()) ||
			upperType != nil && !c.isSubtype(def, upperType, node.Location()) {
			c.addFailure(
				fmt.Sprintf(
					"type parameter `%s` has an invalid default `%s`, should be a subtype of `%s` and supertype of `%s`",
					lexer.Colorize(node.Name),
					types.InspectWithColor(def),
					types.InspectWithColor(upperType),
					types.InspectWithColor(lowerType),
				),
				node.Default.Location(),
			)
		}
	}

	typ.LowerBound = lowerType
	typ.UpperBound = upperType
	typ.Default = def
}

func (c *Checker) ResolveGenericParent(namespace types.Namespace, targetParent types.Namespace) *types.Generic {
	var generics []*types.Generic

	for parent := range types.Parents(namespace) {
		switch p := parent.(type) {
		case *types.NamespacePlaceholder:
			switch n := p.Namespace.(type) {
			case *types.Module:
				parent = n
			default:
				if n.Singleton() == nil {
					continue
				}
				parent = n.Singleton()
			}
		case *types.Generic:
			generics = append(generics, p)

			if !c.IsTheSameNamespace(p.Namespace, targetParent) {
				continue
			}

			if len(generics) < 1 {
				return p
			}

			result := p
			for i := len(generics) - 1; i >= 0; i-- {
				generic := generics[i]
				result = c.replaceTypeParametersInGeneric(result, generic.ArgumentMap, false)
			}
			return result
		}
	}

	return nil
}
