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

func (c *Checker) constantLocation(node ast.ExpressionNode) *position.Location {
	switch node := node.(type) {
	case *ast.ConstantLookupNode:
		return c.constantLocation(node.Right)
	default:
		return node.Location()
	}
}

// Checks whether all constants specified in `using` statements have been defined
func (c *Checker) checkConstantPlaceholders() {
	for _, placeholder := range c.constantPlaceholders {
		if placeholder.Checked || placeholder.Sibling != nil && placeholder.Sibling.Checked {
			continue
		}
		placeholder.Checked = true
		if placeholder.Replaced || placeholder.Sibling != nil && placeholder.Sibling.Replaced {
			continue
		}

		prevDiagnostics := c.currentDiagnostics
		programNode := c.ASTCache.GetAST(placeholder.Location.FilePath)
		c.currentDiagnostics = programNode.Diagnostics

		c.addFailureWithLocation(
			fmt.Sprintf("undefined type or constant `%s`", lexer.Colorize(placeholder.FullName)),
			placeholder.Location,
		)
		c.currentDiagnostics = prevDiagnostics
	}
	c.constantPlaceholders = nil
}

type constantDefinitionChecks struct {
	m     map[string]*constantDefinitionCheck
	order []string
}

func newConstantDefinitionChecks() *constantDefinitionChecks {
	return &constantDefinitionChecks{
		m: make(map[string]*constantDefinitionCheck),
	}
}

type constState uint8

const (
	NEW_CONST constState = iota
	CHECKING_CONST
	CHECKED_CONST
)

type constantDefinitionCheck struct {
	diagnostics       *diagnostic.SyncDiagnosticList
	lspData           *LSPData
	constName         symbol.Symbol
	filename          string
	constantScopes    []*constantScope
	methodScopes      []*methodScope
	referencedMethods []*types.Method
	node              *ast.ConstantDeclarationNode
	namespace         types.Namespace
	state             constState
}

func (c *Checker) registerConstantCheck(fullName string, constName symbol.Symbol, namespace types.Namespace, node *ast.ConstantDeclarationNode) {
	c.constantChecks.m[fullName] = &constantDefinitionCheck{
		diagnostics:    c.currentDiagnostics,
		lspData:        c.LSPData,
		constantScopes: c.constantScopesCopy(),
		methodScopes:   c.methodScopesCopy(),
		node:           node,
		filename:       c.Filename,
		namespace:      namespace,
		constName:      constName,
	}
	c.constantChecks.order = append(c.constantChecks.order, fullName)
}

func (c *Checker) addRedeclaredConstantError(name string, location *position.Location) {
	c.addFailure(
		fmt.Sprintf("cannot redeclare constant `%s`", lexer.Colorize(name)),
		location,
	)
}

func (c *Checker) replaceConstantPlaceholder(previousConstantType, newType types.Type) {
	placeholder, ok := previousConstantType.(*types.ConstantPlaceholder)
	if !ok {
		return
	}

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

func (c *Checker) hoistConstantDeclaration(node *ast.ConstantDeclarationNode) {
	switch c.mode {
	case topLevelMode, moduleMode,
		classMode, mixinMode,
		interfaceMode, singletonMode:
	default:
		c.addFailure(
			"constants cannot be declared in this context",
			node.Location(),
		)
		return
	}
	container, constantType, fullConstantName := c.resolveConstantForConstantDeclaration(node.Constant)
	if container == nil {
		node.SetType(types.Untyped{})
		return
	}

	constantName := symbol.ToSymbol(extractConstantName(node.Constant))
	node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)

	if !c.IsLSPRecheck() {
		switch constantType.(type) {
		case *types.ConstantPlaceholder, nil:
		default:
			c.addRedeclaredConstantError(fullConstantName, node.Location())
		}
	}

	if node.Initialiser == nil {
		if !c.IsHeader() {
			c.addFailure(
				"constants must be initialised",
				node.Location(),
			)
		}
	} else if node.Initialiser.IsStatic() {
		node.Initialiser = c.checkExpression(node.Initialiser)
		init := node.Initialiser
		actualType := c.typeOfGuardVoid(init)

		typ := actualType
		if node.TypeNode != nil {
			node.TypeNode = c.checkTypeNode(node.TypeNode)
			declaredType := c.TypeOf(node.TypeNode)
			c.checkCanAssign(actualType, declaredType, init.Location())
			typ = declaredType
		}

		constant := container.DefineConstant(node.DocComment(), constantName, typ, node.Location().FilePath)
		if c.LSPData != nil {
			c.addIdentifierInstance(constant, c.constantLocation(node.Constant))
			c.LSPData.AddDeclaration(fullConstantName, node.DocComment(), node.Location())
			c.LSPData.AddHashInput("%s", constant.InspectSignature())
		}
		node.SetType(typ)
		c.replaceConstantPlaceholder(constantType, typ)
		if c.shouldCompile() {
			c.compiler.CompileConstantDeclaration(node, container, constantName)
		}
		return
	}

	if node.TypeNode == nil {
		c.addFailure(
			"non-static constants must have an explicit type",
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return
	}

	node.TypeNode = c.checkTypeNode(node.TypeNode)
	declaredType := c.TypeOf(node.TypeNode)
	constant := container.DefineConstant(node.DocComment(), constantName, declaredType, node.Location().FilePath)
	if c.LSPData != nil {
		c.addIdentifierInstance(constant, c.constantLocation(node.Constant))
		c.LSPData.AddDeclaration(fullConstantName, node.DocComment(), node.Location())
		c.LSPData.AddHashInput("%s", constant.InspectSignature())
	}
	node.SetType(declaredType)
	c.registerConstantCheck(fullConstantName, constantName, container, node)
	c.replaceConstantPlaceholder(constantType, declaredType)
}

// Check constant definitions
func (c *Checker) checkConstants() {
	prevFilename := c.Filename
	prevDiagnostics := c.currentDiagnostics
	prevConstScopes := c.constantScopes
	prevMethodScopes := c.methodScopes
	prevLSPData := c.LSPData
	prevPhase := c.phase

	c.phase = constantCheckPhase
	for _, constName := range c.constantChecks.order {
		constCheck := c.constantChecks.m[constName]
		c.Filename = constCheck.filename
		c.currentDiagnostics = constCheck.diagnostics
		c.LSPData = constCheck.lspData
		c.constantScopes = constCheck.constantScopes
		c.methodScopes = constCheck.methodScopes
		c.checkConstantDeclaration(constName, constCheck, nil)
		c.methodCache.Slice = nil // reset the method cache
	}

	c.phase = prevPhase
	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.constantScopes = prevConstScopes
	c.methodScopes = prevMethodScopes
	c.LSPData = prevLSPData
	c.constantChecks = newConstantDefinitionChecks()
}

func (c *Checker) checkConstantIfNecessary(name string, location *position.Location) (ok bool) {
	if c.phase != constantCheckPhase {
		return true
	}
	check, ok := c.constantChecks.m[name]
	if !ok {
		return true
	}

	return c.checkConstantDeclaration(name, check, location)
}

func (c *Checker) namespaceSingleton(namespace types.Namespace) types.Namespace {
	switch n := namespace.(type) {
	case *types.Module:
		return n
	case *types.Class:
		return n.Singleton()
	case *types.Mixin:
		return n.Singleton()
	case *types.Interface:
		return n.Singleton()
	case *types.NamespacePlaceholder:
		if n.IsResolved() {
			return c.namespaceSingleton(n.Namespace)
		}
		return n
	case *types.Generic:
		return c.namespaceSingleton(n.Namespace)
	default:
		return n
	}
}

func (c *Checker) checkConstantDeclaration(name string, check *constantDefinitionCheck, location *position.Location) bool {
	switch check.state {
	case CHECKING_CONST:
		c.addFailure(
			fmt.Sprintf("constant `%s` circularly references itself", lexer.Colorize(name)),
			location,
		)
		return false
	case CHECKED_CONST:
		c.methodCache.AppendUnsafe(check.referencedMethods...)
		return true
	}
	check.state = CHECKING_CONST

	prevSelf := c.selfType
	c.selfType = c.namespaceSingleton(check.namespace)
	defer func() {
		c.selfType = prevSelf
	}()

	node := check.node
	declaredType := c.TypeOf(node.TypeNode)
	node.Initialiser = c.checkExpression(node.Initialiser)
	init := node.Initialiser
	if init != nil {
		actualType := c.typeOfGuardVoid(init)
		c.checkCanAssign(actualType, declaredType, init.Location())
	}

	symbolName := symbol.ToSymbol(name)
	check.referencedMethods = slices.Clone(c.methodCache.Slice)
	for _, method := range c.methodCache.Slice {
		method.UsedInConstants.Add(symbolName)
	}

	if c.shouldCompile() {
		c.compiler.CompileConstantDeclaration(node, check.namespace, check.constName)
	}

	check.state = CHECKED_CONST
	return true
}

func (c *Checker) constantLookupType(node *ast.ConstantLookupNode) *ast.PublicConstantNode {
	constant, name := c.resolveConstantLookupType(node)
	var typ types.Type
	if constant == nil {
		typ = types.Untyped{}
	} else {
		typ = c.resolveGenericType(constant.Type, node.Location())
		constant.AddUseFile(node.Location().FilePath)
		if c.LSPData != nil {
			c.LSPData.AddUse(name, node.Right.Location())
		}
	}

	newNode := ast.NewPublicConstantNode(
		node.Location(),
		name,
	)
	newNode.SetType(typ)
	return newNode
}

func (c *Checker) resolveConstantType(constantExpression ast.ExpressionNode) (types.Type, string) {
	switch constant := constantExpression.(type) {
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.resolveConstantType(constant.Expression)
	case *ast.PublicConstantNode:
		if constant.SkipTypechecking() {
			return c.TypeOf(constant), constant.Value
		}
		constantType, name := c.resolveType(constant.Value, constant.Location())
		if constantType == nil {
			return types.Untyped{}, name
		} else {
			constantType.AddUseFile(constant.Location().FilePath)
			if c.LSPData != nil {
				c.LSPData.AddUse(name, constant.Location())
				c.addIdentifierInstance(constantType, constant.Location())
			}
			return constantType.Type, name
		}
	case *ast.PrivateConstantNode:
		constantType, name := c.resolveType(constant.Value, constant.Location())
		if constantType == nil {
			return types.Untyped{}, name
		} else {
			constantType.AddUseFile(constant.Location().FilePath)
			if c.LSPData != nil {
				c.LSPData.AddUse(name, constant.Location())
				c.addIdentifierInstance(constantType, constant.Location())
			}
			return constantType.Type, name
		}
	case *ast.ConstantLookupNode:
		constantType, name := c.resolveConstantLookupType(constant)
		if constantType == nil {
			return types.Untyped{}, name
		} else {
			constantType.AddUseFile(constant.Location().FilePath)
			if c.LSPData != nil {
				c.LSPData.AddUse(name, constant.Location())
				c.addIdentifierInstance(constantType, constant.Location())
			}
			return constantType.Type, name
		}
	case *ast.GenericConstantNode:
		typeNode, name := c.checkGenericConstantType(constant)
		return c.TypeOf(typeNode), name
	default:
		if c.HasLSPData() {
			return nil, ""
		}
		panic(fmt.Sprintf("invalid constant node: %T", constantExpression))
	}
}

func (c *Checker) resolveConstant(constantExpression ast.ExpressionNode) (*types.Constant, string) {
	switch constant := constantExpression.(type) {
	case *ast.PublicConstantNode:
		return c.resolvePublicConstant(constant.Value, constant.Location())
	case *ast.PrivateConstantNode:
		return c.resolvePrivateConstant(constant.Value, constant.Location())
	case *ast.ConstantLookupNode:
		return c.resolveConstantLookup(constant, nil, constant.Location())
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.resolveConstant(constant.Expression)
	default:
		return nil, ""
	}
}

func (c *Checker) resolveConstantSubtype(constantExpression ast.ExpressionNode) (*types.Constant, string) {
	switch constant := constantExpression.(type) {
	case *ast.PublicConstantNode:
		return c.resolveType(constant.Value, constant.Location())
	case *ast.PrivateConstantNode:
		return c.resolveType(constant.Value, constant.Location())
	case *ast.ConstantLookupNode:
		return c.resolveConstantLookupType(constant)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.resolveConstantSubtype(constant.Expression)
	default:
		return nil, ""
	}
}

func (c *Checker) addInvalidValueInExpressionError(constantName string, location *position.Location) {
	c.addFailure(
		fmt.Sprintf("`%s` cannot be used as a value in expressions", lexer.Colorize(constantName)),
		location,
	)
}

func (c *Checker) normaliseConstantType(typ types.Type, name string) (types.Type, string) {
	switch typ := typ.(type) {
	case *types.SingletonClass:
		if typ.AttachedObjectName() == name {
			return types.NewExact(typ), name
		}
	case *types.Module:
		if typ.Name() == name {
			return types.NewExact(typ), name
		}
	}

	return typ, name
}

func (c *Checker) resolveConstantLookup(node *ast.ConstantLookupNode, typ types.Type, location *position.Location) (*types.Constant, string) {
	var leftContainerType types.Type
	var leftContainerName string

	switch l := node.Left.(type) {
	case ast.InferredExpressionNode:
		name, namespace := c.inferConstantLookupNamespace(node.Left, typ, location)
		if namespace != nil {
			if c.LSPData != nil {
				c.addIdentifierInstance(namespace, location)
			}

			leftContainerName = name
			leftContainerType = namespace
		} else {
			return nil, ""
		}
	case *ast.PublicConstantNode:
		if l.SkipTypechecking() {
			leftContainerType = c.TypeOf(l)
			leftContainerName = l.Value
		} else {
			constant, constantName := c.resolvePublicConstant(l.Value, l.Location())
			leftContainerName = constantName
			if constant != nil {
				leftContainerType = constant.Type
			}
		}
	case *ast.PrivateConstantNode:
		constant, constantName := c.resolvePrivateConstant(l.Value, l.Location())
		leftContainerName = constantName
		if constant != nil {
			leftContainerType = constant.Type
		}
	case nil:
		leftContainerType = c.runtimeEnv.Root
	case *ast.ConstantLookupNode:
		constant, constantName := c.resolveConstantLookup(l, typ, location)
		leftContainerName = constantName
		if constant != nil {
			leftContainerType = constant.Type
		}
	default:
		c.addFailure(
			fmt.Sprintf("invalid constant node %T", node),
			node.Location(),
		)
		return nil, ""
	}

	var rightName string
	switch r := node.Right.(type) {
	case *ast.PublicConstantNode:
		rightName = r.Value
	case *ast.PrivateConstantNode:
		rightName = r.Value
		c.addFailure(
			fmt.Sprintf("cannot read private constant `%s`", rightName),
			node.Location(),
		)
	default:
		c.addFailure(
			fmt.Sprintf("invalid constant node %T", node),
			node.Location(),
		)
		return nil, ""
	}

	constantName := types.MakeFullConstantName(leftContainerName, rightName)
	if leftContainerType == nil {
		return nil, constantName
	}

	var leftContainer types.Namespace
	switch l := leftContainerType.(type) {
	case *types.Module:
		leftContainer = l
	case *types.SingletonClass:
		leftContainer = l.AttachedObject
	default:
		c.addFailure(
			fmt.Sprintf("cannot read constants from `%s`, it is not a constant container", leftContainerName),
			node.Location(),
		)
		return nil, constantName
	}

	constant, ok := leftContainer.ConstantString(rightName)
	if !ok {
		c.addFailure(
			fmt.Sprintf("undefined constant `%s`", constantName),
			node.Right.Location(),
		)
		return nil, constantName
	}
	if len(constant.FullName()) > 0 {
		constantName = constant.FullName()
	}
	if types.IsNoValue(constant.Type) || types.IsConstantPlaceholder(constant.Type) {
		c.addInvalidValueInExpressionError(constantName, node.Right.Location())
		return nil, constantName
	}

	if !c.checkConstantIfNecessary(constantName, node.Right.Location()) {
		return nil, constantName
	}
	c.addIdentifierInstance(constant, node.Right.Location())
	return constant, constantName
}

// Get the type of the public constant with the given name
func (c *Checker) resolvePublicConstant(name string, location *position.Location) (*types.Constant, string) {
	for i := range len(c.constantScopes) {
		constScope := c.constantScopes[len(c.constantScopes)-i-1]
		constant, ok := constScope.container.ConstantString(name)
		if !ok {
			continue
		}

		var fullName string
		if len(constant.FullName()) > 0 {
			fullName = constant.FullName()
		} else {
			fullName = types.MakeFullConstantName(constScope.container.Name(), name)
		}
		if !c.checkConstantIfNecessary(fullName, location) {
			return nil, fullName
		}

		if types.IsNoValue(constant.Type) || types.IsConstantPlaceholder(constant.Type) {
			c.addInvalidValueInExpressionError(fullName, location)
			return nil, fullName
		}
		c.addIdentifierInstance(constant, location)
		return constant, fullName

	}

	c.addFailure(
		fmt.Sprintf("undefined constant `%s`", lexer.Colorize(name)),
		location,
	)
	return nil, name
}

// Get the type of the private constant with the given name
func (c *Checker) resolvePrivateConstant(name string, location *position.Location) (*types.Constant, string) {
	for i := range len(c.constantScopes) {
		constScope := c.constantScopes[len(c.constantScopes)-i-1]
		if constScope.kind != scopeLocalKind {
			continue
		}
		constant, ok := constScope.container.ConstantString(name)
		if !ok {
			continue
		}

		var fullName string
		if len(constant.FullName()) > 0 {
			fullName = constant.FullName()
		} else {
			fullName = types.MakeFullConstantName(constScope.container.Name(), name)
		}
		if !c.checkConstantIfNecessary(fullName, location) {
			return nil, fullName
		}

		if types.IsNoValue(constant.Type) || types.IsConstantPlaceholder(constant.Type) {
			c.addInvalidValueInExpressionError(fullName, location)
			return nil, fullName
		}
		c.addIdentifierInstance(constant, location)
		return constant, fullName
	}

	c.addFailure(
		fmt.Sprintf("undefined constant `%s`", name),
		location,
	)
	return nil, name
}

func (c *Checker) addToConstantCache(name symbol.Symbol) {
	if c.phase == methodCheckPhase {
		c.method.UsedConstants.Add(name)
	}
}

func (c *Checker) inferConstantLookupNamespace(currentNamespace ast.ExpressionNode, typ types.Type, loc *position.Location) (string, types.Namespace) {
	if typ == nil {
		c.addFailure("namespace is impossible to infer", loc)
		return "", nil
	}

	switch typ := typ.(type) {
	case *types.Module:
		return typ.Name(), typ
	case *types.Class:
		return typ.Name(), typ.Singleton()
	case *types.Mixin:
		return typ.Name(), typ.Singleton()
	case *types.Interface:
		return typ.Name(), typ.Singleton()
	case *types.NamespacePlaceholder:
		if typ.IsResolved() {
			return c.inferConstantLookupNamespace(currentNamespace, typ.Namespace, loc)
		}
	case *types.Generic:
		return c.inferConstantLookupNamespace(currentNamespace, typ.Namespace, loc)
	}

	c.addFailure(
		fmt.Sprintf(
			"namespace is impossible to infer for type `%s`",
			types.Inspect(typ),
		),
		loc,
	)
	return "", nil
}

func (c *Checker) checkConstantLookupNode(node *ast.ConstantLookupNode, inferredType types.Type) *ast.PublicConstantNode {
	constant, name := c.resolveConstantLookup(node, inferredType, node.Location())

	var typ types.Type
	if constant == nil {
		typ = types.Untyped{}
	} else {
		normalisedType, name := c.normaliseConstantType(constant.Type, name)
		typ = normalisedType
		if typ == nil {
			typ = types.Untyped{}
		} else {
			c.addToConstantCache(symbol.ToSymbol(name))
		}
		constant.AddUseFile(node.Right.Location().FilePath)
		if c.LSPData != nil {
			c.LSPData.AddUse(name, node.Right.Location())
			c.addIdentifierInstance(constant, node.Right.Location())
		}
	}

	newNode := ast.NewPublicConstantNode(
		node.Location(),
		name,
	)
	newNode.SetType(typ)
	return newNode
}

func (c *Checker) checkPublicConstantNode(node *ast.PublicConstantNode) *ast.PublicConstantNode {
	constant, name := c.resolvePublicConstant(node.Value, node.Location())
	if constant == nil {
		node.Value = name
		node.SetType(types.Untyped{})
		return node
	}

	typ, name := c.normaliseConstantType(constant.Type, name)
	if typ == nil {
		typ = types.Untyped{}
	} else {
		c.addToConstantCache(symbol.ToSymbol(name))
	}
	constant.AddUseFile(node.Location().FilePath)
	if c.LSPData != nil {
		c.LSPData.AddUse(name, node.Location())
		c.addIdentifierInstance(constant, node.Location())
	}

	node.Value = name
	node.SetType(typ)
	return node
}

func (c *Checker) checkPrivateConstantNode(node *ast.PrivateConstantNode) *ast.PrivateConstantNode {
	constant, name := c.resolvePrivateConstant(node.Value, node.Location())
	if constant == nil {
		node.Value = name
		node.SetType(types.Untyped{})
		return node
	}

	typ, name := c.normaliseConstantType(constant.Type, name)
	if typ == nil {
		typ = types.Untyped{}
	} else {
		c.addToConstantCache(symbol.ToSymbol(name))
	}
	constant.AddUseFile(node.Location().FilePath)
	if c.LSPData != nil {
		c.LSPData.AddUse(name, node.Location())
		c.addIdentifierInstance(constant, node.Location())
	}

	node.Value = name
	node.SetType(typ)
	return node
}
