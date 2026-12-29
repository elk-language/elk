package checker

import (
	"fmt"
	"strings"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/compiler"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lexer"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/position/diagnostic"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
	"github.com/elk-language/elk/value/macros"
	"github.com/elk-language/elk/value/symbol"
	"github.com/elk-language/elk/vm"
)

type macroAppendExpression struct {
	key        string
	kind       types.MacroAppendExpressionKind
	expression ast.ExpressionNode
	loc        *position.Location
	used       bool
}

func newMacroAppendExpression(loc *position.Location, key string, kind types.MacroAppendExpressionKind, expr ast.ExpressionNode) *macroAppendExpression {
	return &macroAppendExpression{
		loc:        loc,
		key:        key,
		kind:       kind,
		expression: expr,
	}
}

func (c *Checker) RegisterMacroAppendExpression(loc *position.Location, key string, kind types.MacroAppendExpressionKind, expr types.AstNode) {
	entry := newMacroAppendExpression(loc, key, kind, expr.(ast.ExpressionNode))
	if key == "" {
		c.macroAppendExpressionSlice = append(c.macroAppendExpressionSlice, entry)
		return
	}

	_, present := c.macroAppendExpressionMap[key]
	if !present {
		c.macroAppendExpressionMap[key] = entry
		c.macroAppendExpressionSlice = append(c.macroAppendExpressionSlice, entry)
	}
}

// Expand top level macros
func (c *Checker) expandTopLevelMacrosInFile(filename string, node *ast.ProgramNode) {
	if c.ctxDone() {
		return
	}

	node.State = ast.EXPANDING_TOP_LEVEL_MACROS
	if !c.IsLSPRecheck() {
		for _, importPath := range node.ImportPaths {
			importedAst := c.ASTCache.GetAST(importPath)
			if importedAst == nil {
				continue
			}
			switch importedAst.State {
			case ast.EXPANDED_TOP_LEVEL_MACROS, ast.EXPANDING_TOP_LEVEL_MACROS:
				continue
			}
			c.expandTopLevelMacrosInFile(importPath, importedAst)
		}
	}

	prevFilename := c.Filename
	prevDiagnostics := c.currentDiagnostics
	prevIsHeader := c.IsHeader()
	prevLSPData := c.LSPData
	c.resetRuntimeScopes()

	c.Filename = filename
	c.currentDiagnostics = node.Diagnostics
	c.setIsHeaderForPath(filename)
	if node.LSPData != nil {
		c.LSPData = node.LSPData.(*LSPData)
	}

	c.expandTopLevelMacros(node.Body)

	node.Body = c.expandTopLevelMacroAppendExpressions(node.Body, node.Location().NewLocationFromEnd())

	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.SetHeader(prevIsHeader)
	c.LSPData = prevLSPData

	node.State = ast.EXPANDED_TOP_LEVEL_MACROS
}

func (c *Checker) expandTopLevelMacroAppendExpressions(body []ast.StatementNode, loc *position.Location) []ast.StatementNode {
	for _, macroAppend := range c.macroAppendExpressionSlice {
		if macroAppend.used {
			continue
		}

		macroAppend.used = true
		exprLoc := position.SpliceLocation(loc, macroAppend.loc, bitfield.BitField8{})
		expr := ast.Splice(macroAppend.expression, exprLoc, nil).(ast.ExpressionNode)
		statement := ast.NewExpressionStatementNode(
			expr.Location(),
			expr,
		)
		c.expandTopLevelMacrosInStatement(statement)
		body = append(body, statement)
	}

	return body
}

func (c *Checker) checkUsingExpressionForMacros(node *ast.UsingExpressionNode) {
	for _, entry := range node.Entries {
		c.resolveUsingEntry(entry, false)
		switch e := entry.(type) {
		case *ast.MethodLookupNode:
			if !e.IsMacro() {
				continue
			}
			namespace := c.checkUsingMethodLookupEntryNode(
				e.Receiver,
				c.identifierToName(e.Name),
				"",
				e.Location(),
			)
			entry.SetType(namespace)
		case *ast.MethodLookupAsNode:
			if !e.IsMacro() {
				continue
			}
			namespace := c.checkUsingMethodLookupEntryNode(
				e.MethodLookup.Receiver,
				c.identifierToName(e.MethodLookup.Name),
				c.identifierToName(e.AsName),
				e.Location(),
			)
			entry.SetType(namespace)
		case *ast.UsingEntryWithSubentriesNode:
			c.checkUsingEntryWithSubentriesForMacros(e)
		}
	}
}

func (c *Checker) checkUsingEntryWithSubentriesForMacros(node *ast.UsingEntryWithSubentriesNode) {
	for _, subentry := range node.Subentries {
		switch s := subentry.(type) {
		case *ast.MacroNameNode:
			c.checkUsingMethodLookupEntryNode(node.Namespace, c.identifierToName(s), "", s.Location())
		case *ast.UsingSubentryAsNode:
			if !s.IsMacro() {
				continue
			}
			value := c.identifierToName(s.Target)
			asName := c.identifierToName(s.AsName)
			c.checkUsingMethodLookupEntryNode(node.Namespace, value, asName, s.Location())
		case *ast.PublicConstantNode, *ast.PublicConstantAsNode, *ast.PublicIdentifierNode:
		default:
			if c.HasLSPData() {
				return
			}
			panic(fmt.Sprintf("invalid using subentry node: %T", subentry))
		}
	}
}

func (c *Checker) expandTopLevelMacros(statements []ast.StatementNode) {
	for _, statement := range statements {
		c.expandTopLevelMacrosInStatement(statement)
	}
}

func (c *Checker) expandTopLevelMacrosInStatement(node ast.StatementNode) {
	switch stmt := node.(type) {
	case *ast.ExpressionStatementNode:
		stmt.Expression = c.expandTopLevelMacrosInExpression(stmt.Expression)
	}
}

func (c *Checker) hoistSingletonDeclarationAndExpandMacros(node *ast.SingletonBlockExpressionNode) {
	c.hoistSingletonDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.expandTopLevelMacros(body)
	})
}

func (c *Checker) hoistInterfaceDeclarationAndExpandMacros(node *ast.InterfaceDeclarationNode) {
	c.hoistInterfaceDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.expandTopLevelMacros(body)
	})
}

func (c *Checker) hoistMixinDeclarationAndExpandMacros(node *ast.MixinDeclarationNode) {
	c.hoistMixinDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.expandTopLevelMacros(body)
	})
}

func (c *Checker) hoistModuleDeclarationAndExpandMacros(node *ast.ModuleDeclarationNode) {
	c.hoistModuleDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.expandTopLevelMacros(body)
	})
}

func (c *Checker) hoistClassDeclarationAndExpandMacros(node *ast.ClassDeclarationNode) {
	c.hoistClassDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.expandTopLevelMacros(body)
	})
}

func (c *Checker) expandTopLevelMacrosInExpression(expr ast.ExpressionNode) ast.ExpressionNode {
	switch expr := expr.(type) {
	case *ast.UsingExpressionNode:
		c.checkUsingExpressionForMacros(expr)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.expandTopLevelMacrosInExpression(expr.Expression)
	case *ast.MacroBoundaryNode:
		prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
		c.flags.SetFlag(inExpandedMacroFlag)

		c.expandTopLevelMacros(expr.Body)

		c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	case *ast.DoExpressionNode:
		c.expandTopLevelMacros(expr.Body)
	case *ast.ModuleDeclarationNode:
		c.hoistModuleDeclarationAndExpandMacros(expr)
	case *ast.ClassDeclarationNode:
		c.hoistClassDeclarationAndExpandMacros(expr)
	case *ast.MixinDeclarationNode:
		c.hoistMixinDeclarationAndExpandMacros(expr)
	case *ast.InterfaceDeclarationNode:
		c.hoistInterfaceDeclarationAndExpandMacros(expr)
	case *ast.SingletonBlockExpressionNode:
		c.hoistSingletonDeclarationAndExpandMacros(expr)
	case *ast.ExtendWhereBlockExpressionNode:
		c.expandTopLevelMacros(expr.Body)
	case *ast.StructDeclarationNode:
		c.hoistStructDeclaration(expr)
	case *ast.TypeDefinitionNode:
		c.registerNamedTypeCheck(expr)
	case *ast.GenericTypeDefinitionNode:
		c.registerGenericNamedTypeCheck(expr)
	case *ast.ImplementExpressionNode:
		c.registerImplementExpressionCheck(expr)
	case *ast.IncludeExpressionNode:
		c.registerIncludeExpressionCheck(expr)
	case *ast.ReceiverlessMacroCallNode:
		result := c.checkReceiverlessMacroCallNode(expr)
		if result == nil {
			return expr
		}
		prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
		c.flags.SetFlag(inExpandedMacroFlag)

		resultExpr := c.expandTopLevelMacrosInExpression(result.(ast.ExpressionNode))

		c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
		return resultExpr
	case *ast.ScopedMacroCallNode:
		result := c.checkScopedMacroCallNode(expr)
		expr.SetType(types.Untyped{})
		if result == nil {
			return expr
		}

		prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
		c.flags.SetFlag(inExpandedMacroFlag)

		resultExpr := c.expandTopLevelMacrosInExpression(result.(ast.ExpressionNode))

		c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
		return resultExpr
	case *ast.InstanceVariableDeclarationNode,
		*ast.SetterDeclarationNode, *ast.AttrDeclarationNode:
		namespace := c.currentMethodScope().container
		namespace.DefineInstanceVariable(symbol.S_empty, types.NewInstanceVariable(symbol.S_empty, nil, "", "", false)) // placeholder
	case *ast.InstanceValueDeclarationNode:
		namespace := c.currentMethodScope().container
		namespace.DefineInstanceVariable(symbol.S_empty, types.NewInstanceVariable(symbol.S_empty, nil, "", "", true)) // placeholder
	case *ast.GetterDeclarationNode:
		namespace := c.currentMethodScope().container
		namespace.DefineInstanceVariable(symbol.S_empty, types.NewInstanceVariable(symbol.S_empty, nil, "", "", namespace.IsImmutable())) // placeholder
	}

	return expr
}

func (c *Checker) resolveSingletonMacro(name symbol.Symbol) *types.Method {
	for _, methodScope := range ds.ReverseSlice(c.methodScopes) {
		macro := c.resolveSingletonMacroForNamespace(methodScope.container, name)
		if macro != nil {
			return macro
		}
	}

	return nil
}

func (c *Checker) resolveSingletonMacroForNamespace(namespace types.Namespace, name symbol.Symbol) *types.Method {
	namespace = types.SingletonMethodNamespace(namespace)
	if namespace == nil {
		return nil
	}

	for parent := range types.Parents(namespace) {
		macro := parent.Method(name)
		if macro != nil {
			return macro
		}
	}

	return nil
}

func (c *Checker) resolveInstanceMacroForNamespace(namespace types.Namespace, name symbol.Symbol) *types.Method {
	switch n := namespace.(type) {
	case *types.Class, *types.Mixin, *types.Module, *types.SingletonClass:
		namespace = n
	default:
		return nil
	}

	for parent := range types.Parents(namespace) {
		macro := parent.Method(name)
		if macro != nil {
			return macro
		}
	}

	return nil
}

func macroName(namespace types.Namespace, name string) string {
	var namespaceName string
	switch n := namespace.(type) {
	case *types.SingletonClass:
		namespaceName = n.AttachedObject.Name()
	default:
		namespaceName = namespace.Name()
	}
	return fmt.Sprintf("%s::%s", namespaceName, name)
}

func (c *Checker) getMacroForNamespace(namespace types.Namespace, name symbol.Symbol, loc *position.Location) *types.Method {
	macro := c.resolveSingletonMacroForNamespace(namespace, name)
	if macro == nil {
		c.addUndefinedMacroError(macroName(namespace, name.String()), loc)
	}

	return macro
}

func (c *Checker) addUndefinedMacroError(name string, loc *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"undefined macro `%s`",
			lexer.Colorize(name),
		),
		loc,
	)
}

func (c *Checker) addUndefinedInstanceMacroError(name string, typ types.Type, loc *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"macro `%s` is not defined on type `%s`",
			name,
			types.InspectWithColor(typ),
		),
		loc,
	)
}

func (c *Checker) getMacro(name symbol.Symbol, loc *position.Location) *types.Method {
	macro := c.resolveSingletonMacro(name)
	if macro == nil {
		c.addUndefinedMacroError(name.String(), loc)
	}

	return macro
}

func (c *Checker) getInstanceMacro(name symbol.Symbol, typ types.Type, loc *position.Location) *types.Method {
	typ = c.ToNonLiteral(typ, false)

	var namespace types.Namespace
	switch t := typ.(type) {
	case types.Namespace:
		namespace = t
	case types.Self:
		typ = c.selfType
		namespace = c.selfType.(types.Namespace)
	default:
		c.addUndefinedInstanceMacroError(name.String(), typ, loc)
		return nil
	}

	macro := c.resolveInstanceMacroForNamespace(namespace, name)
	if macro == nil {
		c.addUndefinedInstanceMacroError(name.String(), typ, loc)
		return nil
	}

	return macro
}

func (c *Checker) macroMethodName(macroName string) symbol.Symbol {
	return symbol.ToSymbol(macroName + "!")
}

func (c *Checker) expandMacroByName(name string, kind ast.MacroKind, posArgs []ast.ExpressionNode, namedArgs []ast.NamedArgumentNode, loc *position.Location) ast.Node {
	macroName := c.macroMethodName(name)
	macro := c.getMacro(macroName, loc)
	if macro == nil {
		return nil
	}
	if macro.IsPlaceholder() {
		return nil
	}

	return c.expandMacro(macro, kind, posArgs, namedArgs, loc)
}

func (c *Checker) expandInstanceMacro(typ types.Type, name string, kind ast.MacroKind, posArgs []ast.ExpressionNode, namedArgs []ast.NamedArgumentNode, loc *position.Location) ast.Node {
	macroName := c.macroMethodName(name)
	macro := c.getInstanceMacro(macroName, typ, loc)
	if macro == nil {
		return nil
	}
	if macro.IsPlaceholder() {
		return nil
	}

	return c.expandMacro(macro, kind, posArgs, namedArgs, loc)
}

func (c *Checker) expandMacro(macro *types.Method, kind ast.MacroKind, posArgs []ast.ExpressionNode, namedArgs []ast.NamedArgumentNode, loc *position.Location) ast.Node {
	exprNodeType := c.StdExpressionNode()
	patternNodeType := c.StdPatternNode()
	typeNodeType := c.StdTypeNode()

	prevState := c.state
	c.state = ds.NewMutexBox(SuccessState)

	if c.LSPData != nil {
		c.addIdentifierInstance(macro, loc)
		macro.AddUseFile(loc.FilePath)
		c.LSPData.AddUse(macro.IdentifierName(), loc)
	}

	checkedArgs := c.checkMacroArguments(macro, posArgs, namedArgs, loc)

	var expectedReturnType types.Type
	switch kind {
	case ast.MACRO_EXPRESSION_KIND:
		expectedReturnType = exprNodeType
	case ast.MACRO_PATTERN_KIND:
		expectedReturnType = patternNodeType
	case ast.MACRO_TYPE_KIND:
		expectedReturnType = typeNodeType
	}
	c.checkCanAssign(macro.ReturnType, expectedReturnType, loc)

	if c.IsFailure() {
		c.state = prevState
		c.state.Set(FailureState)
		return nil
	}

	c.state = prevState

	constScope := c.currentConstScope()
	runtimeArgs := make([]value.Value, 0, len(checkedArgs)+2)
	runtimeArgs = append(
		runtimeArgs,
		value.Ref(value.MacroModule),
		macros.NewContext(
			c,
			loc,
			constScope.container,
		).ToValue(),
	)

	for _, arg := range checkedArgs {
		switch arg := arg.(type) {
		case *ast.UndefinedLiteralNode:
			runtimeArgs = append(runtimeArgs, value.Undefined)
		default:
			c.setMacroArgumentFlagInNodeLocation(arg)
			runtimeArgs = append(runtimeArgs, value.Ref(arg))
		}
	}

	var promise *vm.Promise
	switch body := macro.Body.(type) {
	case *vm.NativeMethod:
		promise = vm.NewNativePromise(
			c.threadPool,
			body.Function,
			runtimeArgs...,
		)
	case *vm.BytecodeFunction:
		promise = vm.NewBytecodePromise(
			c.threadPool,
			body,
			runtimeArgs...,
		)
	default:
		if c.HasLSPData() {
			return nil
		}
		panic(fmt.Sprintf("invalid compiled macro body %T for: %s", body, macro.InspectSignatureWithModifiers(false)))
	}

	result, stackTrace, err := promise.AwaitSync()
	if !err.IsUndefined() {
		var buff strings.Builder
		fmt.Fprintf(&buff, "error while executing macro `%s`:\n", types.InspectWithColor(macro))
		vm.PrintError(&buff, stackTrace, err)
		c.addFailure(buff.String(), loc)
		return nil
	}

	resultNode := result.AsReference().(ast.Node)

	switch macro.ReturnType {
	case exprNodeType:
		switch r := resultNode.(type) {
		case *ast.DoExpressionNode:
			if r.HasSingleScope() {
				resultNode = ast.NewMacroBoundaryNode(
					resultNode.Location(),
					r.Body,
					types.Inspect(macro),
				)
			} else {
				resultNode = ast.NewMacroBoundaryNode(
					resultNode.Location(),
					ast.ExpressionToStatements(r),
					types.Inspect(macro),
				)
			}
		case ast.ExpressionNode:
			resultNode = ast.NewMacroBoundaryNode(
				resultNode.Location(),
				ast.ExpressionToStatements(r),
				types.Inspect(macro),
			)
		default:
			if c.HasLSPData() {
				return nil
			}
			panic(fmt.Sprintf("invalid expression macro result type: %T", resultNode))
		}
	case patternNodeType:
		r := resultNode.(ast.PatternNode)
		resultNode = ast.NewMacroBoundaryNode(
			resultNode.Location(),
			ast.PatternToStatements(r),
			types.Inspect(macro),
		)
	case typeNodeType:
		r := resultNode.(ast.TypeNode)
		resultNode = ast.NewMacroBoundaryNode(
			resultNode.Location(),
			ast.TypeToStatements(r),
			types.Inspect(macro),
		)
	}

	// update location
	resultNode = ast.Splice(resultNode, loc, nil)

	return resultNode
}

func (c *Checker) setMacroArgumentFlagInNodeLocation(node ast.ExpressionNode) {
	if c.flags.HasFlag(inExpandedMacroFlag) {
		return
	}

	ast.Traverse(
		node,
		func(node, parent ast.Node) ast.TraverseOption {
			node.Location().Flags.SetFlag(position.LocationMacroArgumentFlag)

			return ast.TraverseContinue
		},
		nil,
	)
}

func (c *Checker) checkMacroArguments(
	method *types.Method,
	positionalArguments []ast.ExpressionNode,
	namedArguments []ast.NamedArgumentNode,
	location *position.Location,
) (
	_posArgs []ast.ExpressionNode,
) {
	reqParamCount := method.RequiredParamCount()
	requiredPosParamCount := len(method.Params) - method.OptionalParamCount
	if method.PostParamCount != -1 {
		requiredPosParamCount -= method.PostParamCount + 1
	}
	if method.HasNamedRestParam() {
		requiredPosParamCount--
	}
	argCount := len(positionalArguments) + len(namedArguments)
	positionalRestParamIndex := method.PositionalRestParamIndex()
	var checkedPositionalArguments []ast.ExpressionNode

	// push `undefined` for every missing optional positional argument
	// before the rest parameter
	for range positionalRestParamIndex - len(positionalArguments) {
		checkedPositionalArguments = append(
			checkedPositionalArguments,
			ast.NewUndefinedLiteralNode(location),
		)
	}

	var currentParamIndex int
	// check all positional arguments before the rest parameter
	for ; currentParamIndex < len(positionalArguments); currentParamIndex++ {
		posArg := positionalArguments[currentParamIndex]
		switch parg := posArg.(type) {
		case *ast.MacroArgumentNode:
			posArg = parg.Expression
		}

		if currentParamIndex == positionalRestParamIndex {
			break
		}
		if currentParamIndex >= len(method.Params) {
			c.addWrongArgumentCountError(
				len(positionalArguments)+len(namedArguments),
				method,
				location,
			)
			break
		}
		param := method.Params[currentParamIndex]

		posArgType := c.MacroTypeOf(posArg)
		checkedPositionalArguments = append(checkedPositionalArguments, posArg)

		if !c.isSubtype(posArgType, param.Type, posArg.Location()) {
			c.addFailure(
				fmt.Sprintf(
					"expected type `%s` for parameter `%s` in call to `%s`, got type `%s`",
					types.InspectWithColor(param.Type),
					param.Name.String(),
					types.InspectWithColor(method),
					types.InspectWithColor(posArgType),
				),
				posArg.Location(),
			)
		}
	}

	if method.HasPositionalRestParam() {
		if len(positionalArguments) < requiredPosParamCount {
			c.addFailure(
				fmt.Sprintf(
					"expected %d... positional arguments in call to `%s`, got %d",
					requiredPosParamCount,
					types.InspectWithColor(method),
					len(positionalArguments),
				),
				location,
			)
			return nil
		}
		restPositionalArguments := ast.NewArrayTupleLiteralNode(
			location,
			nil,
		)
		posRestParam := method.Params[positionalRestParamIndex]

		currentArgIndex := currentParamIndex
		// check rest arguments
		for ; currentArgIndex < min(argCount-method.PostParamCount, len(positionalArguments)); currentArgIndex++ {
			posArg := positionalArguments[currentArgIndex]
			switch parg := posArg.(type) {
			case *ast.MacroArgumentNode:
				posArg = parg.Expression
			}
			posArgType := c.MacroTypeOf(posArg)
			restPositionalArguments.Elements = append(restPositionalArguments.Elements, posArg)
			if !c.isSubtype(posArgType, posRestParam.Type, posArg.Location()) {
				c.addFailure(
					fmt.Sprintf(
						"expected type `%s` for rest parameter `*%s` in call to `%s`, got type `%s`",
						types.InspectWithColor(posRestParam.Type),
						posRestParam.Name.String(),
						types.InspectWithColor(method),
						types.InspectWithColor(posArgType),
					),
					posArg.Location(),
				)
			}
		}
		checkedPositionalArguments = append(checkedPositionalArguments, restPositionalArguments)

		currentParamIndex = positionalRestParamIndex
		// check post arguments
		for ; currentArgIndex < len(positionalArguments); currentArgIndex++ {
			posArg := positionalArguments[currentArgIndex]
			switch parg := posArg.(type) {
			case *ast.MacroArgumentNode:
				posArg = parg.Expression
			}
			currentParamIndex++
			param := method.Params[currentParamIndex]

			posArgType := c.MacroTypeOf(posArg)
			checkedPositionalArguments = append(checkedPositionalArguments, posArg)
			if !c.isSubtype(posArgType, param.Type, posArg.Location()) {
				c.addFailure(
					fmt.Sprintf(
						"expected type `%s` for parameter `%s` in call to `%s`, got type `%s`",
						types.InspectWithColor(param.Type),
						param.Name.String(),
						types.InspectWithColor(method),
						types.InspectWithColor(posArgType),
					),
					posArg.Location(),
				)
			}
		}
		currentParamIndex++

		if method.PostParamCount > 0 {
			reqParamCount++
		}
	}

	firstNamedParamIndex := currentParamIndex
	definedNamedArgumentsSlice := make([]bool, len(namedArguments))

	for i := range method.Params {
		param := method.Params[i]
		switch param.Kind {
		case types.PositionalRestParameterKind, types.NamedRestParameterKind:
			continue
		}
		paramName := param.Name.String()
		var found bool

		for namedArgIndex, namedArgI := range namedArguments {
			var namedArg *ast.NamedCallArgumentNode
			switch n := namedArgI.(type) {
			case *ast.NamedCallArgumentNode:
				namedArg = n
			case *ast.DoubleSplatExpressionNode:
				continue
			default:
				if c.HasLSPData() {
					return
				}
				panic(fmt.Sprintf("invalid named argument node: %T", namedArgI))
			}

			if c.identifierToName(namedArg.Name) != paramName {
				continue
			}
			if found || i < firstNamedParamIndex {
				c.addFailure(
					fmt.Sprintf(
						"duplicated argument `%s` in call to `%s`",
						paramName,
						types.InspectWithColor(method),
					),
					namedArg.Location(),
				)
			}
			found = true
			definedNamedArgumentsSlice[namedArgIndex] = true

			var namedArgValue ast.ExpressionNode
			switch val := namedArg.Value.(type) {
			case *ast.MacroArgumentNode:
				namedArgValue = val.Expression
			default:
				namedArgValue = val
			}
			namedArgType := c.MacroTypeOf(namedArgValue)
			checkedPositionalArguments = append(checkedPositionalArguments, namedArgValue)
			if !c.isSubtype(namedArgType, param.Type, namedArg.Location()) {
				c.addFailure(
					fmt.Sprintf(
						"expected type `%s` for parameter `%s` in call to `%s`, got type `%s`",
						types.InspectWithColor(param.Type),
						param.Name.String(),
						types.InspectWithColor(method),
						types.InspectWithColor(namedArgType),
					),
					namedArg.Location(),
				)
			}
		}

		if i < firstNamedParamIndex {
			continue
		}
		if found {
			continue
		}

		if i < reqParamCount {
			// the parameter is required
			// but is not present in the call
			c.addFailure(
				fmt.Sprintf(
					"argument `%s` is missing in call to `%s`",
					paramName,
					types.InspectWithColor(method),
				),
				location,
			)
		} else {
			// the parameter is missing and is optional
			// we push undefined as its value
			checkedPositionalArguments = append(
				checkedPositionalArguments,
				ast.NewUndefinedLiteralNode(location),
			)
		}
	}

	if method.HasNamedRestParam() {
		namedRestArgs := ast.NewHashRecordLiteralNode(
			location,
			nil,
		)
		namedRestParam := method.Params[len(method.Params)-1]
		for i, defined := range definedNamedArgumentsSlice {
			if defined {
				continue
			}

			namedArgI := namedArguments[i]
			switch namedArg := namedArgI.(type) {
			case *ast.NamedCallArgumentNode:
				var namedArgValue ast.ExpressionNode
				switch val := namedArg.Value.(type) {
				case *ast.MacroArgumentNode:
					namedArgValue = val.Expression
				default:
					namedArgValue = val
				}

				namedRestArgs.Elements = append(
					namedRestArgs.Elements,
					ast.NewSymbolKeyValueExpressionNode(
						namedArg.Location(),
						namedArg.Name,
						namedArgValue,
					),
				)
				namedArgType := c.MacroTypeOf(namedArgValue)
				c.checkNamedRestArgumentType(
					method.Name.String(),
					namedArgType,
					namedRestParam,
					namedArg.Location(),
				)
			case *ast.DoubleSplatExpressionNode:
				c.addFailure(
					fmt.Sprintf(
						"double splat arguments cannot be used in macro call `%s`",
						types.InspectWithColor(method),
					),
					namedArg.Location(),
				)
			default:
				if c.HasLSPData() {
					return
				}
				panic(fmt.Sprintf("invalid named argument node: %T", namedArgI))
			}
		}

		checkedPositionalArguments = append(checkedPositionalArguments, namedRestArgs)
	} else {
		for i, defined := range definedNamedArgumentsSlice {
			if defined {
				continue
			}

			namedArgI := namedArguments[i]
			switch namedArg := namedArgI.(type) {
			case *ast.NamedCallArgumentNode:
				c.addFailure(
					fmt.Sprintf(
						"nonexistent parameter `%s` given in call to `%s`",
						namedArg.Name.String(),
						types.InspectWithColor(method),
					),
					namedArg.Location(),
				)
			case *ast.DoubleSplatExpressionNode:
				c.addFailure(
					fmt.Sprintf(
						"double splat arguments cannot be used in macro call `%s`",
						types.InspectWithColor(method),
					),
					namedArg.Location(),
				)
			}
		}
	}

	return checkedPositionalArguments
}

func (c *Checker) hoistMacroDefinition(node *ast.MacroDefinitionNode) {
	c.setDefinedMacros(true)
	definedUnder := c.currentMethodScope().container
	switch definedUnder.(type) {
	case *types.Module, *types.Class, *types.Mixin, *types.SingletonClass:
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot declare macro `%s` in this context",
				node.Name,
			),
			node.Location(),
		)
	}

	var macro *types.Method
	c.doWithMacroScopes(func() {
		macro = c.declareMacro(
			definedUnder,
			node.DocComment(),
			c.macroMethodName(c.identifierToName(node.Name)),
			node.Parameters,
			node.ReturnType,
			node.Location(),
		)
	})

	macro.Node = node
	node.SetType(macro)
	c.addIdentifierInstance(macro, node.Name.Location())
	c.registerMacroCheck(macro, node)
}

type macroCheckEntry struct {
	diagnostics *diagnostic.SyncDiagnosticList
	lspData     *LSPData
	macro       *types.Method
	node        *ast.MacroDefinitionNode
}

func (c *Checker) registerMacroCheck(macro *types.Method, node *ast.MacroDefinitionNode) {
	c.macroChecks = append(c.macroChecks, macroCheckEntry{
		lspData:     c.LSPData,
		diagnostics: c.currentDiagnostics,
		macro:       macro,
		node:        node,
	})
}

// Check macro definition bodies
func (c *Checker) checkMacros() {
	concurrent.Foreach(
		MethodCheckConcurrencyLimit,
		c.macroChecks,
		func(macroCheck macroCheckEntry) {
			macro := macroCheck.macro
			node := macroCheck.node
			macroChecker := c.newMacroChecker(
				macroCheck.lspData,
				macroCheck.diagnostics,
				node.Location().FilePath,
				c.StdMacro().Singleton(),
				macro.ReturnType,
				macro.ThrowType,
				macroMode,
				c.threadPool,
				node.Location(),
			)
			macroChecker.checkMacroDefinition(node, macro)
		},
	)

	c.macroChecks = nil
}

func (c *Checker) newMacroChecker(
	lspData *LSPData,
	diagnostics *diagnostic.SyncDiagnosticList,
	filename string,
	selfType,
	returnType,
	throwType types.Type,
	mode mode,
	threadPool *vm.ThreadPool,
	loc *position.Location,
) *Checker {
	checker := &Checker{
		GlobalData:         c.GlobalData,
		runtimeEnv:         c.runtimeEnv,
		Filename:           filename,
		mode:               mode,
		phase:              methodCheckPhase,
		selfType:           selfType,
		returnType:         returnType,
		throwType:          throwType,
		LSPData:            lspData,
		currentDiagnostics: diagnostics,
		flags:              c.flags,
		localEnvs: []*localEnvironment{
			newLocalEnvironment(nil, defaultLocalEnvType, loc.Span),
		},
		typeDefinitionChecks: newTypeDefinitionChecks(),
		methodCache:          concurrent.NewSlice[*types.Method](),
		threadPool:           threadPool,
	}
	checker.setMacroGlobalEnv(c.macroEnv)
	checker.macroCompiler = compiler.CreateBytecodeCompiler(nil, checker, loc, c.currentDiagnostics, c.IsREPL())

	return checker
}

func (c *Checker) checkMacroDefinition(node *ast.MacroDefinitionNode, macro *types.Method) {
	c.method = macro
	if c.LSPData != nil {
		c.LSPData.AddHashInput("%s then %s", macro.InspectIdentifierSignature(), node.BodyString())
	}

	c.checkMethod(
		c.currentMethodScope().container,
		macro,
		node.Parameters,
		nil,
		nil,
		&node.Body,
		node.Location(),
	)

	c.method = nil

	if c.shouldCompileMacro() && macro.IsCompilable() {
		macro.Body = c.macroCompiler.CompileMacroBody(node, value.S(macro.Name))
	}
}

func (c *Checker) declareMacro(
	macroNamespace types.Namespace,
	docComment string,
	name symbol.Symbol,
	paramNodes []ast.ParameterNode,
	returnTypeNode ast.TypeNode,
	location *position.Location,
) *types.Method {
	nodeType := c.StdNode()
	exprNodeType := c.StdExpressionNode()
	typeNodeType := c.StdTypeNode()
	patternNodeType := c.StdPatternNode()

	var params []*types.Parameter
	for _, paramNode := range paramNodes {
		switch p := paramNode.(type) {
		case *ast.FormalParameterNode:
			var declaredType types.Type
			if p.TypeNode != nil {
				p.TypeNode = c.checkTypeNode(p.TypeNode)
				declaredType = c.TypeOf(p.TypeNode)
			} else {
				c.addFailure(
					fmt.Sprintf("cannot declare parameter `%s` without a type", p.Name),
					paramNode.Location(),
				)
			}

			var kind types.ParameterKind
			switch p.Kind {
			case ast.NormalParameterKind:
				kind = types.NormalParameterKind
			case ast.PositionalRestParameterKind:
				kind = types.PositionalRestParameterKind
			case ast.NamedRestParameterKind:
				kind = types.NamedRestParameterKind
			}
			if p.Initialiser != nil {
				kind = types.DefaultValueParameterKind
			}

			if !c.isSubtype(declaredType, nodeType, p.Location()) {
				c.addFailure(
					fmt.Sprintf(
						"type `%s` does not inherit from `%s`, macro parameters must be nodes",
						types.InspectWithColor(declaredType),
						types.InspectWithColor(nodeType),
					),
					p.Location(),
				)
			}

			name := symbol.ToSymbol(c.identifierToName(p.Name))
			paramType := types.NewParameter(
				p.DocComment(),
				name,
				declaredType,
				kind,
				false,
			)
			c.addIdentifierInstance(paramType, p.Name.Location())
			p.SetType(paramType)
			params = append(params, paramType)
		default:
			c.addFailure(
				fmt.Sprintf("invalid param type %T", paramNode),
				paramNode.Location(),
			)
		}
	}

	prevMode := c.mode
	c.setOutputPositionTypeMode()

	var returnType types.Type
	var typedReturnTypeNode ast.TypeNode
	if returnTypeNode != nil {
		typedReturnTypeNode = c.checkTypeNode(returnTypeNode)
		returnType = c.TypeOf(typedReturnTypeNode)
		switch returnType {
		case exprNodeType, patternNodeType, typeNodeType:
		default:
			c.addFailure(
				fmt.Sprintf(
					"invalid macro return type, got %s, should be %s, %s or %s",
					types.InspectWithColor(returnType),
					types.InspectWithColor(exprNodeType),
					types.InspectWithColor(patternNodeType),
					types.InspectWithColor(typeNodeType),
				),
				returnTypeNode.Location(),
			)
		}
	} else {
		returnType = exprNodeType
	}

	switch macroNamespace.(type) {
	case *types.Class, *types.Mixin:
		if len(params) < 1 {
			c.addFailure(
				"instance macros have to define at least one parameter for self node",
				location,
			)
		}
	}

	newMacro := types.NewMethod(
		docComment,
		0,
		name,
		nil,
		params,
		returnType,
		types.Never{},
		macroNamespace,
	)
	newMacro.SetMacro(true)
	newMacro.SetLocation(location)
	macroNamespace.SetMethod(name, newMacro)

	c.mode = prevMode

	return newMacro
}

func (c *Checker) checkMacroCallNode(node *ast.MacroCallNode) ast.Node {
	node.SetType(types.Untyped{})

	if c.mode == macroMode {
		c.addMacroInMacroError(node.MacroName.Location())
		return nil
	}

	receiverType := c.TypeOf(c.checkReadonlyExpression(node.Receiver))

	posArgs := []ast.ExpressionNode{node.Receiver}
	result := c.expandInstanceMacro(
		receiverType,
		c.identifierToName(node.MacroName),
		node.Kind,
		append(posArgs, node.PositionalArguments...),
		node.NamedArguments,
		node.MacroName.Location(),
	)
	if result == nil {
		return nil
	}
	return result
}

func (c *Checker) checkReadonlyExpression(node ast.ExpressionNode) ast.ExpressionNode {
	c.setReadonly(true)
	defer c.setReadonly(false)

	nodeCopy := ast.DeepCopy(node).(ast.ExpressionNode)
	return c.checkExpression(nodeCopy)
}

func (c *Checker) checkMacroCallNodeForExpression(node *ast.MacroCallNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	result := c.checkMacroCallNode(node)
	if result == nil {
		return node
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultExpr := c.checkExpression(result.(ast.ExpressionNode))

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultExpr
}

func (c *Checker) checkMacroCallNodeForType(node *ast.MacroCallNode) ast.TypeNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	result := c.checkMacroCallNode(node)
	if result == nil {
		return node
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultExpr := c.checkTypeNode(result.(ast.TypeNode))

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultExpr
}

func (c *Checker) checkMacroCallNodeForPattern(node *ast.MacroCallNode, matchedType types.Type) (ast.PatternNode, types.Type) {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node, types.Untyped{}
	}

	result := c.checkMacroCallNode(node)
	if result == nil {
		return node, types.Never{}
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultPattern, capturedType := c.checkPattern(result.(ast.PatternNode), matchedType)

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultPattern, capturedType
}

func (c *Checker) addMacroInMacroError(loc *position.Location) {
	c.addFailure(
		"macros cannot be used in macro definitions",
		loc,
	)
}

func (c *Checker) getMacroScope(typ types.Type, loc *position.Location) types.Namespace {
	switch typ := typ.(type) {
	case *types.Exact:
		return c.getMacroScope(typ.Type, loc)
	case types.Namespace:
		return typ
	case types.Untyped:
		return nil
	default:
		c.addFailure(
			fmt.Sprintf("invalid macro scope %T", typ),
			loc,
		)
		return nil
	}
}

func (c *Checker) checkScopedMacroCallNode(node *ast.ScopedMacroCallNode) ast.Node {
	node.SetType(types.Untyped{})

	if c.mode == macroMode {
		c.addMacroInMacroError(node.MacroName.Location())
		return nil
	}

	node.Receiver = c.checkExpression(node.Receiver)
	receiverType := c.TypeOf(node.Receiver)

	receiverNamespace := c.getMacroScope(receiverType, node.Receiver.Location())
	if receiverNamespace == nil {
		return nil
	}

	macroName := c.macroMethodName(c.identifierToName(node.MacroName))
	macro := c.getMacroForNamespace(receiverNamespace, macroName, node.MacroName.Location())
	if macro == nil {
		return nil
	}

	result := c.expandMacro(
		macro,
		node.Kind,
		node.PositionalArguments,
		node.NamedArguments,
		node.MacroName.Location(),
	)
	if result == nil {
		return nil
	}
	return result
}

func (c *Checker) checkScopedMacroCallNodeForExpression(node *ast.ScopedMacroCallNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	result := c.checkScopedMacroCallNode(node)
	if result == nil {
		return node
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultExpr := c.checkExpression(result.(ast.ExpressionNode))

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultExpr
}

func (c *Checker) checkScopedMacroCallNodeForType(node *ast.ScopedMacroCallNode) ast.TypeNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	result := c.checkScopedMacroCallNode(node)
	if result == nil {
		return node
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultType := c.checkTypeNode(result.(ast.TypeNode))

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultType
}

func (c *Checker) checkScopedMacroCallNodeForPattern(node *ast.ScopedMacroCallNode, matchedType types.Type) (ast.PatternNode, types.Type) {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node, types.Untyped{}
	}

	result := c.checkScopedMacroCallNode(node)
	if result == nil {
		return node, types.Never{}
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultPattern, capturedType := c.checkPattern(result.(ast.PatternNode), matchedType)

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultPattern, capturedType
}

func (c *Checker) checkReceiverlessMacroCallNode(node *ast.ReceiverlessMacroCallNode) ast.Node {
	node.SetType(types.Untyped{})

	if c.mode == macroMode {
		c.addMacroInMacroError(node.MacroName.Location())
		return nil
	}

	result := c.expandMacroByName(
		c.identifierToName(node.MacroName),
		node.Kind,
		node.PositionalArguments,
		node.NamedArguments,
		node.MacroName.Location(),
	)
	if result == nil {
		return nil
	}
	return result
}

func (c *Checker) checkReceiverlessMacroCallNodeForExpression(node *ast.ReceiverlessMacroCallNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	result := c.checkReceiverlessMacroCallNode(node)

	if result == nil {
		return node
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultExpr := c.checkExpression(result.(ast.ExpressionNode))

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultExpr
}

func (c *Checker) checkReceiverlessMacroCallNodeForType(node *ast.ReceiverlessMacroCallNode) ast.TypeNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	result := c.checkReceiverlessMacroCallNode(node)
	if result == nil {
		return node
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultType := c.checkTypeNode(result.(ast.TypeNode))

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultType
}

func (c *Checker) checkReceiverlessMacroCallNodeForPattern(node *ast.ReceiverlessMacroCallNode, matchedType types.Type) (ast.PatternNode, types.Type) {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node, types.Untyped{}
	}

	result := c.checkReceiverlessMacroCallNode(node)
	if result == nil {
		return node, types.Never{}
	}

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)

	resultPattern, capturedType := c.checkPattern(result.(ast.PatternNode), matchedType)

	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	return resultPattern, capturedType
}

func CompileNode(node ast.ExpressionNode) (*vm.BytecodeFunction, value.Value) {
	typechecker := NewMacroChecker()
	compiler := typechecker.CheckMacroExpression(node)
	dl := &typechecker.currentDiagnostics.DiagnosticList
	if dl.IsFailure() {
		err := value.NewObject(
			value.ObjectWithClass(value.ElkTypeCheckerErrorClass),
			value.ObjectWithInstanceVariablesByName(value.SymbolMap{
				value.S(symbol.L_message):     value.String("macro eval checker error").ToValue(),
				value.S(symbol.L_diagnostics): (*value.DiagnosticList)(dl).ToValue(),
			}),
		).ToValue()
		return nil, err
	}

	return compiler.Bytecode(), value.Undefined
}

func EvalBytecode(thread *vm.Thread, bytecode *vm.BytecodeFunction) (value.Value, value.Value) {
	promise := vm.NewBytecodePromise(thread.ThreadPool(), bytecode, value.GlobalObject.ToValue())

	result, _, err := promise.AwaitSync()
	if err.IsNotUndefined() {
		return value.Undefined, err
	}

	return result, value.Undefined
}

func EvalNode(thread *vm.Thread, node ast.ExpressionNode) (value.Value, value.Value) {
	bytecode, err := CompileNode(node)
	if err.IsNotUndefined() {
		return value.Undefined, err
	}
	return EvalBytecode(thread, bytecode)
}
