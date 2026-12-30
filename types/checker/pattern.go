package checker

import (
	"fmt"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/token"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value/symbol"
)

func (c *Checker) checkPattern(node ast.PatternNode, matchedType types.Type) (result ast.PatternNode, fullyCapturedType types.Type) {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node, types.Untyped{}
	}

	switch n := node.(type) {
	case *ast.AsPatternNode:
		return c.checkAsPatternNode(n, matchedType)
	case *ast.PublicIdentifierNode:
		node.SetType(c.checkIdentifierPattern(n.Value, matchedType, matchedType, n.Location()))
		return node, types.Any{}
	case *ast.PrivateIdentifierNode:
		node.SetType(c.checkIdentifierPattern(n.Value, matchedType, matchedType, n.Location()))
		return node, types.Any{}
	case *ast.NilablePatternNode:
		return c.checkNilablePatternNode(n, matchedType)
	case *ast.MustPatternNode:
		return c.checkMustPatternNode(n, matchedType)
	case *ast.IntLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.Int64LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.Int32LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.Int16LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.Int8LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.UInt64LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.UInt32LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.UInt16LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.UInt8LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.FloatLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.Float64LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.Float32LiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.BigFloatLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.SimpleSymbolLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.InterpolatedSymbolLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.InterpolatedRegexLiteralNode:
		return c.checkRegexLiteralPattern(n, matchedType)
	case *ast.UninterpolatedRegexLiteralNode:
		return c.checkRegexLiteralPattern(n, matchedType)
	case *ast.DoubleQuotedStringLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.RawStringLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.InterpolatedStringLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.CharLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.RawCharLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.NilLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.TrueLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.FalseLiteralNode:
		return c.checkSimpleLiteralPattern(n, matchedType)
	case *ast.BinArrayListLiteralNode:
		return c.checkListPattern(
			ast.NewListPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.IntCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.HexArrayListLiteralNode:
		return c.checkListPattern(
			ast.NewListPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.IntCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.SymbolArrayListLiteralNode:
		return c.checkListPattern(
			ast.NewListPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.SymbolCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.WordArrayListLiteralNode:
		return c.checkListPattern(
			ast.NewListPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.WordCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.BinArrayTupleLiteralNode:
		return c.checkTuplePattern(
			ast.NewTuplePatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.IntCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.HexArrayTupleLiteralNode:
		return c.checkTuplePattern(
			ast.NewTuplePatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.IntCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.SymbolArrayTupleLiteralNode:
		return c.checkTuplePattern(
			ast.NewTuplePatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.SymbolCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.WordArrayTupleLiteralNode:
		return c.checkTuplePattern(
			ast.NewTuplePatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.WordCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.BinHashSetLiteralNode:
		return c.checkSetPattern(
			ast.NewSetPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.IntCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.HexHashSetLiteralNode:
		return c.checkSetPattern(
			ast.NewSetPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.IntCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.SymbolHashSetLiteralNode:
		return c.checkSetPattern(
			ast.NewSetPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.SymbolCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.WordHashSetLiteralNode:
		return c.checkSetPattern(
			ast.NewSetPatternNode(
				n.Location(),
				ds.MapSlice(
					n.Elements,
					func(element ast.WordCollectionContentNode) ast.PatternNode {
						return element.(ast.PatternNode)
					},
				),
			),
			matchedType,
		)
	case *ast.RangeLiteralNode:
		return c.checkRangePattern(n, matchedType)
	case *ast.MapPatternNode:
		return c.checkMapPattern(n, matchedType)
	case *ast.RecordPatternNode:
		return c.checkRecordPattern(n, matchedType)
	case *ast.RestPatternNode:
		if n.Identifier == nil {
			return n, types.Any{}
		}

		_, typ := c.checkPattern(n.Identifier, types.NewGenericWithTypeArgs(c.StdArrayList(), matchedType))
		return n, typ
	case *ast.ListPatternNode:
		return c.checkListPattern(n, matchedType)
	case *ast.TuplePatternNode:
		return c.checkTuplePattern(n, matchedType)
	case *ast.SetPatternNode:
		return c.checkSetPattern(n, matchedType)
	case *ast.ObjectPatternNode:
		return c.checkObjectPattern(n, matchedType)
	case *ast.InferredObjectPatternNode:
		return c.checkInferredObjectPattern(n, matchedType)
	case *ast.PublicConstantNode:
		return c.checkPublicConstantPattern(n, matchedType)
	case *ast.PrivateConstantNode:
		return c.checkPrivateConstantPattern(n, matchedType)
	case *ast.ConstantLookupNode:
		return c.checkConstantLookupPattern(n, matchedType)
	case *ast.UnaryExpressionNode:
		return c.checkUnaryPattern(n, matchedType)
	case *ast.BinaryPatternNode:
		return c.checkBinaryPattern(n, matchedType)
	case *ast.MacroBoundaryNode:
		stmt := n.Body[0].(*ast.PatternStatementNode)
		pattern, fullyCapturedType := c.checkPattern(stmt.Pattern, matchedType)
		stmt.Pattern = pattern
		n.SetType(c.TypeOf(pattern))

		return n, fullyCapturedType
	case *ast.ReceiverlessMacroCallNode:
		return c.checkReceiverlessMacroCallNodeForPattern(n, matchedType)
	case *ast.MacroCallNode:
		return c.checkMacroCallNodeForPattern(n, matchedType)
	case *ast.ScopedMacroCallNode:
		return c.checkScopedMacroCallNodeForPattern(n, matchedType)
	case *ast.UnhygienicNode:
		return c.checkPatternUnhygienicNode(n, matchedType)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.checkPattern(n.Expression.(ast.PatternNode), matchedType)
	default:
		if c.HasLSPData() {
			return node, nil
		}
		panic(fmt.Sprintf("invalid pattern node %T", node))
	}
}

func (c *Checker) checkBinaryPattern(node *ast.BinaryPatternNode, matchedType types.Type) (*ast.BinaryPatternNode, types.Type) {
	switch node.Op.Type {
	case token.OR_OR:
		var leftCatchType, rightCatchType types.Type

		prevMode := c.mode
		switch c.mode {
		case valuePatternMode, nilableValuePatternMode:
			c.mode = nilableValuePatternMode
		default:
			c.mode = nilablePatternMode
		}

		node.Left, leftCatchType = c.checkPattern(node.Left, matchedType)
		leftType := c.TypeOf(node.Left)

		node.Right, rightCatchType = c.checkPattern(node.Right, matchedType)
		rightType := c.TypeOf(node.Right)

		c.mode = prevMode
		node.SetType(c.NewNormalisedUnion(leftType, rightType))
		return node, c.NewNormalisedUnion(leftCatchType, rightCatchType)
	case token.AND_AND:
		var leftCatchType, rightCatchType types.Type
		node.Left, leftCatchType = c.checkPattern(node.Left, matchedType)
		leftType := c.TypeOf(node.Left)

		node.Right, rightCatchType = c.checkPattern(node.Right, leftType)
		rightType := c.TypeOf(node.Right)

		intersection := c.NewNormalisedIntersection(leftType, rightType)
		if types.IsNever(intersection) {
			c.addWarning(
				"this pattern is impossible to satisfy",
				node.Location(),
			)
		}
		node.SetType(intersection)
		return node, c.NewNormalisedIntersection(leftCatchType, rightCatchType)
	default:
		if c.HasLSPData() {
			return node, nil
		}
		panic(fmt.Sprintf("invalid binary pattern operator: %s", node.Op.Type.Name()))
	}
}

func (c *Checker) checkUnaryPattern(node *ast.UnaryExpressionNode, matchedType types.Type) (ast.PatternNode, types.Type) {
	switch node.Op.Type {
	case token.STRICT_EQUAL:
		node.Right = c.checkExpressionWithType(node.Right, matchedType, false)
		rightType := c.TypeOf(node.Right)
		c.checkCanMatch(matchedType, rightType, node.Right.Location())
		node.SetType(rightType)
		return node, types.Never{}
	case token.EQUAL_EQUAL:
		node.Right = c.checkExpressionWithType(node.Right, matchedType, false)
		rightType := c.TypeOf(node.Right)
		c.checkCanMatch(matchedType, rightType, node.Right.Location())
		node.SetType(rightType)
		if rightType.IsLiteral() {
			return node, rightType
		}
		return node, types.Never{}
	case token.NOT_EQUAL, token.STRICT_NOT_EQUAL:
		node.Right = c.checkExpressionWithType(node.Right, matchedType, false)
		rightType := c.TypeOf(node.Right)
		c.checkCanMatch(matchedType, rightType, node.Right.Location())
		node.SetType(matchedType)
		if c.IsNil(rightType) {
			nonNilable := c.ToNonNilable(matchedType)
			node.SetType(nonNilable)
			return node, nonNilable
		}
		if c.IsTrue(rightType) {
			nonTrue := c.differenceType(matchedType, types.True{})
			node.SetType(nonTrue)
			return node, nonTrue
		}
		if c.IsFalse(rightType) {
			nonFalse := c.differenceType(matchedType, types.False{})
			node.SetType(nonFalse)
			return node, nonFalse
		}
		node.SetType(matchedType)
		return node, types.Never{}
	case token.LAX_EQUAL, token.LAX_NOT_EQUAL:
		node.Right = c.checkExpressionWithType(node.Right, matchedType, false)
		node.SetType(matchedType)
		return node, types.Never{}
	case token.LESS:
		return c.checkRelationalPattern(node, matchedType, symbol.OpLessThan)
	case token.LESS_EQUAL:
		return c.checkRelationalPattern(node, matchedType, symbol.OpLessThanEqual)
	case token.GREATER:
		return c.checkRelationalPattern(node, matchedType, symbol.OpGreaterThan)
	case token.GREATER_EQUAL:
		return c.checkRelationalPattern(node, matchedType, symbol.OpGreaterThanEqual)
	case token.MINUS:
		return c.checkSimpleLiteralPattern(node, matchedType)
	case token.PLUS:
		return c.checkSimpleLiteralPattern(node, matchedType)
	default:
		if c.HasLSPData() {
			return node, nil
		}
		panic(fmt.Sprintf("invalid unary pattern operator: %s", node.Op.Type.Name()))
	}
}

func (c *Checker) checkNilablePatternNode(node *ast.NilablePatternNode, matchedType types.Type) (ast.PatternNode, types.Type) {
	prevMode := c.mode
	switch c.mode {
	case valuePatternMode, nilableValuePatternMode:
		c.mode = nilableValuePatternMode
	default:
		c.mode = nilablePatternMode
	}
	var catchType types.Type
	node.Pattern, catchType = c.checkPattern(node.Pattern, matchedType)
	patternType := c.TypeOf(node.Pattern)
	c.checkCanMatch(matchedType, types.Nil{}, node.Location())
	c.mode = prevMode

	node.SetType(c.ToNilable(patternType))
	return node, c.ToNilable(catchType)
}

func (c *Checker) checkMustPatternNode(node *ast.MustPatternNode, matchedType types.Type) (ast.PatternNode, types.Type) {
	if c.IsNotNilable(matchedType) {
		c.addWarning(
			fmt.Sprintf(
				"redundant must pattern, type `%s` will never be nil",
				types.Inspect(matchedType),
			),
			node.Location(),
		)
	}

	nonNilable := c.ToNonNilable(matchedType)
	node.SetType(nonNilable)
	return node, nonNilable
}

func (c *Checker) checkRelationalPattern(node *ast.UnaryExpressionNode, matchedType types.Type, operator symbol.Symbol) (*ast.UnaryExpressionNode, types.Type) {
	node.Right = c.checkExpressionWithType(node.Right, matchedType, false)
	rightType := c.ToNonLiteral(c.TypeOf(node.Right), false)
	if !c.checkCanMatch(matchedType, rightType, node.Right.Location()) {
		node.SetType(types.Untyped{})
		return node, types.Never{}
	}

	intersection := c.NewNormalisedIntersection(rightType, matchedType)
	node.SetType(intersection)
	c.GetMethod(intersection, operator, node.Op.Location())
	return node, types.Never{}
}

func (c *Checker) checkAsPatternNode(node *ast.AsPatternNode, typ types.Type) (ast.PatternNode, types.Type) {
	result, fullyCapturedType := c.checkPattern(node.Pattern, typ)
	node.Pattern = result
	patternType := c.TypeOf(node.Pattern)

	nameNode := node.Name

nameSwitch:
	switch name := nameNode.(type) {
	case *ast.PublicIdentifierNode:
		node.SetType(c.checkIdentifierPattern(name.Value, typ, patternType, name.Location()))
	case *ast.PrivateIdentifierNode:
		node.SetType(c.checkIdentifierPattern(name.Value, typ, patternType, name.Location()))
	case *ast.MacroArgumentNode:
		nameNode = name.Expression.(ast.IdentifierNode)
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		goto nameSwitch
	default:
		if c.HasLSPData() {
			return node, nil
		}
		panic(fmt.Sprintf("invalid identifier node in pattern: %T", node.Name))
	}
	return node, fullyCapturedType
}

func (c *Checker) checkConstantLookupPattern(node *ast.ConstantLookupNode, typ types.Type) (ast.PatternNode, types.Type) {
	n := c.checkConstantLookupNode(node, typ)
	constType := c.typeOfGuardVoid(n)

	c.checkCanMatch(typ, constType, node.Location())
	return n, types.Never{}
}

func (c *Checker) checkPrivateConstantPattern(node *ast.PrivateConstantNode, typ types.Type) (*ast.PrivateConstantNode, types.Type) {
	node = c.checkPrivateConstantNode(node)
	constType := c.typeOfGuardVoid(node)

	c.checkCanMatch(typ, constType, node.Location())
	return node, types.Never{}
}

func (c *Checker) checkPublicConstantPattern(node *ast.PublicConstantNode, typ types.Type) (*ast.PublicConstantNode, types.Type) {
	node = c.checkPublicConstantNode(node)
	constType := c.typeOfGuardVoid(node)

	c.checkCanMatch(typ, constType, node.Location())
	return node, types.Never{}
}

func (c *Checker) checkObjectPattern(node *ast.ObjectPatternNode, typ types.Type) (resultNode *ast.ObjectPatternNode, fullyCapturedType types.Type) {
	constType, fullName := c.resolveConstantType(node.ObjectType)
	if constType == nil {
		constType = types.Untyped{}
	}

	node.ObjectType = ast.NewPublicConstantNode(
		node.ObjectType.Location(),
		fullName,
	)
	node.ObjectType.SetType(constType)

	var classOrMixin types.Namespace
	switch t := constType.(type) {
	case *types.Class:
		classOrMixin = t
	case *types.Mixin:
		classOrMixin = t
	case types.Untyped:
		node.SetType(types.Untyped{})
		return node, types.Never{}
	default:
		c.addFailure(
			fmt.Sprintf(
				"type `%s` cannot be used in object patterns, only classes and mixins are allowed",
				types.InspectWithColor(constType),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return node, types.Never{}
	}

	nonLiteralType := c.ToNonLiteral(typ, true)
	var ofAny *types.Generic
	if classOrMixin.IsGeneric() {
		ofAny = types.NewGenericWithUpperBoundTypeArgsAndVariance(classOrMixin, types.COVARIANT)
		extractedNamespace, typeArgs := c.extractTypeArgumentsFromType(classOrMixin, ofAny, nonLiteralType)
		if typeArgs == nil {
			typeParams := classOrMixin.TypeParameters()
			typeArgMap := make(types.TypeArgumentMap, len(typeParams))
			if c.checkCanMatchWithTypeArgs(typ, classOrMixin, node.Location(), typeArgMap) && typeArgMap.HasAllTypeParams(typeParams) {
				newClassOrMixin := types.NewGeneric(
					classOrMixin,
					types.NewTypeArguments(
						typeArgMap,
						types.CreateTypeArgumentOrderFromTypeParams(typeParams),
					),
				)
				classOrMixin = newClassOrMixin
				node.SetType(classOrMixin)
			} else {
				node.SetType(ofAny)
				classOrMixin = ofAny
			}
		} else {
			classOrMixin = types.NewGeneric(
				classOrMixin,
				typeArgs,
			)
			node.SetType(extractedNamespace)
			c.checkCanMatch(typ, classOrMixin, node.Location())
		}
	} else {
		node.SetType(classOrMixin)
		c.checkCanMatch(typ, classOrMixin, node.Location())
	}

	ofAny.FixVariance()

	allAttributesFullyCaptured := true
	var unsetInMacroArgumentCallback func()

	for _, attribute := range node.Attributes {
	attrSwitch:
		switch attr := attribute.(type) {
		case *ast.SymbolKeyValuePatternNode:
			attrType, fullyCaptured := c.checkObjectKeyValuePattern(classOrMixin, attr)
			attr.SetType(attrType)
			if !fullyCaptured {
				allAttributesFullyCaptured = false
			}
		case *ast.PublicIdentifierNode:
			attrType, fullyCaptured := c.checkObjectIdentifierPattern(classOrMixin, attr.Value, attr.Location())
			attr.SetType(attrType)
			if !fullyCaptured {
				allAttributesFullyCaptured = false
			}
		case *ast.PrivateIdentifierNode:
			attrType, fullyCaptured := c.checkObjectIdentifierPattern(classOrMixin, attr.Value, attr.Location())
			attr.SetType(attrType)
			if !fullyCaptured {
				allAttributesFullyCaptured = false
			}
		case *ast.MacroArgumentNode:
			attribute = attr.Expression.(ast.PatternNode)
			prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
			c.flags.SetFlag(inMacroArgumentFlag)
			unsetInMacroArgumentCallback = func() {
				c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)
			}

			goto attrSwitch
		default:
			if c.HasLSPData() {
				if unsetInMacroArgumentCallback != nil {
					unsetInMacroArgumentCallback()
					unsetInMacroArgumentCallback = nil
				}
				return node, nil
			}
			panic(fmt.Sprintf("invalid object pattern attribute: %T", attr))
		}

		if unsetInMacroArgumentCallback != nil {
			unsetInMacroArgumentCallback()
			unsetInMacroArgumentCallback = nil
		}
	}

	if allAttributesFullyCaptured {
		return node, c.TypeOf(node)
	}

	return node, types.Never{}
}

func (c *Checker) checkInferredObjectPattern(node *ast.InferredObjectPatternNode, matchedType types.Type) (resultNode *ast.InferredObjectPatternNode, fullyCapturedType types.Type) {
	allAttributesFullyCaptured := true
	var unsetInMacroArgumentCallback func()

	for _, attribute := range node.Attributes {
	attrSwitch:
		switch attr := attribute.(type) {
		case *ast.SymbolKeyValuePatternNode:
			attrType, fullyCaptured := c.checkObjectKeyValuePattern(matchedType, attr)
			attr.SetType(attrType)
			if !fullyCaptured {
				allAttributesFullyCaptured = false
			}
		case *ast.PublicIdentifierNode:
			attrType, fullyCaptured := c.checkObjectIdentifierPattern(matchedType, attr.Value, attr.Location())
			attr.SetType(attrType)
			if !fullyCaptured {
				allAttributesFullyCaptured = false
			}
		case *ast.PrivateIdentifierNode:
			attrType, fullyCaptured := c.checkObjectIdentifierPattern(matchedType, attr.Value, attr.Location())
			attr.SetType(attrType)
			if !fullyCaptured {
				allAttributesFullyCaptured = false
			}
		case *ast.MacroArgumentNode:
			attribute = attr.Expression.(ast.PatternNode)
			prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
			c.flags.SetFlag(inMacroArgumentFlag)
			unsetInMacroArgumentCallback = func() {
				c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)
			}

			goto attrSwitch
		default:
			if c.HasLSPData() {
				if unsetInMacroArgumentCallback != nil {
					unsetInMacroArgumentCallback()
					unsetInMacroArgumentCallback = nil
				}
				return node, nil
			}
			panic(fmt.Sprintf("invalid inferred object pattern attribute: %T", attr))
		}

		if unsetInMacroArgumentCallback != nil {
			unsetInMacroArgumentCallback()
			unsetInMacroArgumentCallback = nil
		}
	}

	if allAttributesFullyCaptured {
		node.SetType(matchedType)
		return node, c.TypeOf(node)
	}

	node.SetType(types.Never{})
	return node, types.Never{}
}

func (c *Checker) checkObjectKeyValuePattern(typ types.Type, node *ast.SymbolKeyValuePatternNode) (attrType types.Type, fullyCaptured bool) {
	keyStr := ast.IdentifierToString(node.Key)
	getter := c.GetMethod(typ, symbol.ToSymbol(keyStr), node.Location())
	if getter == nil {
		c.checkPattern(node.Value, types.Untyped{})
		return types.Untyped{}, false
	}

	c.addUseLocationToMethod(getter, node.Key.Location())
	getter, _ = c.checkMethodArguments(getter, nil, nil, nil, node.Location())
	if getter == nil {
		c.checkPattern(node.Value, types.Untyped{})
		return types.Untyped{}, false
	}
	returnType := c.typeGuardVoid(getter.ReturnType, node.Location())

	var fullyCapturedType types.Type
	node.Value, fullyCapturedType = c.checkPattern(node.Value, returnType)
	return returnType, c.isSubtype(returnType, fullyCapturedType, nil)
}

func (c *Checker) checkObjectIdentifierPattern(typ types.Type, name string, location *position.Location) (attrType types.Type, fullyCaptured bool) {
	getter := c.GetMethod(typ, symbol.ToSymbol(name), location)
	if getter == nil {
		c.checkIdentifierPattern(name, types.Untyped{}, types.Untyped{}, location)
		return types.Untyped{}, false
	}

	c.addUseLocationToMethod(getter, location)
	getter, _ = c.checkMethodArguments(getter, nil, nil, nil, location)
	if getter == nil {
		c.checkIdentifierPattern(name, types.Untyped{}, types.Untyped{}, location)
		return types.Untyped{}, false
	}

	returnType := c.typeGuardVoid(getter.ReturnType, location)
	return c.checkIdentifierPattern(name, returnType, returnType, location), true
}

func (c *Checker) checkMapPattern(node *ast.MapPatternNode, typ types.Type) (*ast.MapPatternNode, types.Type) {
	mapMixin := c.Std(symbol.C_Map).(*types.Mixin)
	mapOfAny := types.NewGenericWithVariance(mapMixin, types.COVARIANT, types.Any{}, types.Any{})

	var keyType types.Type
	var valueType types.Type

	if c.checkCanMatch(typ, mapOfAny, node.Location()) {
		var extractedRecord types.Type
		extractedRecord, keyType, valueType = c.extractRecordElementFromType(mapMixin, mapOfAny, typ)
		node.SetType(extractedRecord)
	} else {
		keyType = types.Any{}
		valueType = types.Any{}
		node.SetType(types.Any{})
	}

	mapOfAny.FixVariance()

	var unsetInMacroArgumentCallback func()

	for i, element := range node.Elements {
	elementSwitch:
		switch e := element.(type) {
		case *ast.PublicIdentifierNode:
			c.checkCanMatch(keyType, c.Std(symbol.C_Symbol), e.Location())
			newE, _ := c.checkPattern(e, valueType)
			node.Elements[i] = newE
		case *ast.PrivateIdentifierNode:
			c.checkCanMatch(keyType, c.Std(symbol.C_Symbol), e.Location())
			newE, _ := c.checkPattern(e, valueType)
			node.Elements[i] = newE
		case *ast.KeyValuePatternNode:
			e.Key = c.checkExpression(e.Key).(ast.LiteralPatternNode)
			patternKeyType := c.TypeOf(e.Key)
			c.checkCanMatch(keyType, patternKeyType, e.Location())
			e.Value, _ = c.checkPattern(e.Value, valueType)
			e.SetType(valueType)
		case *ast.SymbolKeyValuePatternNode:
			c.checkCanMatch(keyType, c.Std(symbol.C_Symbol), e.Location())
			e.Value, _ = c.checkPattern(e.Value, valueType)
			e.SetType(valueType)
		case *ast.MacroArgumentNode:
			element = e.Expression.(ast.PatternNode)
			prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
			c.flags.SetFlag(inMacroArgumentFlag)
			unsetInMacroArgumentCallback = func() {
				c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)
			}

			goto elementSwitch
		default:
			if c.HasLSPData() {
				if unsetInMacroArgumentCallback != nil {
					unsetInMacroArgumentCallback()
					unsetInMacroArgumentCallback = nil
				}
				return node, nil
			}
			panic(fmt.Sprintf("invalid map pattern element: %T", element))
		}

		if unsetInMacroArgumentCallback != nil {
			unsetInMacroArgumentCallback()
			unsetInMacroArgumentCallback = nil
		}
	}
	return node, types.Never{}
}

func (c *Checker) checkRecordPattern(node *ast.RecordPatternNode, typ types.Type) (*ast.RecordPatternNode, types.Type) {
	recordMixin := c.Std(symbol.C_Record).(*types.Mixin)
	recordOfAny := types.NewGenericWithVariance(recordMixin, types.COVARIANT, types.Any{}, types.Any{})

	var keyType types.Type
	var valueType types.Type

	if c.checkCanMatch(typ, recordOfAny, node.Location()) {
		var extractedRecord types.Type
		extractedRecord, keyType, valueType = c.extractRecordElementFromType(recordMixin, recordOfAny, typ)
		node.SetType(extractedRecord)
	} else {
		keyType = types.Any{}
		valueType = types.Any{}
		node.SetType(types.Any{})
	}

	recordOfAny.FixVariance()
	var unsetInMacroArgumentCallback func()

	for i, element := range node.Elements {
	elementSwitch:
		switch e := element.(type) {
		case *ast.PublicIdentifierNode:
			c.checkCanMatch(keyType, c.Std(symbol.C_Symbol), e.Location())
			node.Elements[i], _ = c.checkPattern(e, valueType)
		case *ast.PrivateIdentifierNode:
			c.checkCanMatch(keyType, c.Std(symbol.C_Symbol), e.Location())
			node.Elements[i], _ = c.checkPattern(e, valueType)
		case *ast.KeyValuePatternNode:
			e.Key = c.checkExpression(e.Key).(ast.LiteralPatternNode)
			patternKeyType := c.TypeOf(e.Key)
			c.checkCanMatch(keyType, patternKeyType, e.Location())
			e.Value, _ = c.checkPattern(e.Value, valueType)
			e.SetType(valueType)
		case *ast.SymbolKeyValuePatternNode:
			c.checkCanMatch(keyType, c.Std(symbol.C_Symbol), e.Location())
			e.Value, _ = c.checkPattern(e.Value, valueType)
			e.SetType(valueType)
		case *ast.MacroArgumentNode:
			element = e.Expression.(ast.PatternNode)
			prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
			c.flags.SetFlag(inMacroArgumentFlag)
			unsetInMacroArgumentCallback = func() {
				c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)
			}

			goto elementSwitch
		default:
			if c.HasLSPData() {
				if unsetInMacroArgumentCallback != nil {
					unsetInMacroArgumentCallback()
					unsetInMacroArgumentCallback = nil
				}
				return node, nil
			}
			panic(fmt.Sprintf("invalid record pattern element: %T", element))
		}

		if unsetInMacroArgumentCallback != nil {
			unsetInMacroArgumentCallback()
			unsetInMacroArgumentCallback = nil
		}
	}

	return node, types.Never{}
}

func (c *Checker) checkRangePattern(node *ast.RangeLiteralNode, typ types.Type) (*ast.RangeLiteralNode, types.Type) {
	var startType, endType types.Type
	if node.Start != nil {
		node.Start = c.checkExpression(node.Start)
		startType = c.ToNonLiteral(c.TypeOf(node.Start), false)
		if _, ok := startType.(*types.Class); !ok {
			c.addFailure(
				fmt.Sprintf(
					"type `%s` cannot be used in a range pattern, only class instance types are permitted",
					types.InspectWithColor(startType),
				),
				node.Start.Location(),
			)
		}
	}
	if node.End != nil {
		node.End = c.checkExpression(node.End)
		endType = c.ToNonLiteral(c.TypeOf(node.End), false)
		if _, ok := endType.(*types.Class); !ok {
			c.addFailure(
				fmt.Sprintf(
					"type `%s` cannot be used in a range pattern, only class instance types are permitted",
					types.InspectWithColor(endType),
				),
				node.End.Location(),
			)
		}
	}

	if startType != nil && endType != nil && !c.isTheSameType(startType, endType, nil) {
		c.addFailure(
			fmt.Sprintf(
				"range pattern start and end must be of the same type, got `%s` and `%s`",
				types.InspectWithColor(startType),
				types.InspectWithColor(endType),
			),
			node.Location(),
		)
	}

	c.checkCanMatch(typ, startType, node.Location())
	node.SetType(startType)
	return node, types.Never{}
}

func (c *Checker) checkRegexLiteralPattern(node ast.RegexLiteralNode, typ types.Type) (ast.PatternNode, types.Type) {
	c.checkExpression(node)
	nodeType := c.StdString()
	node.SetType(nodeType)
	c.checkCanMatch(typ, nodeType, node.Location())
	return node, types.Never{}
}

func (c *Checker) checkSimpleLiteralPattern(node ast.LiteralPatternNode, typ types.Type) (ast.PatternNode, types.Type) {
	n := c.checkExpression(node)
	nodeType := c.TypeOf(n)
	c.checkCanMatch(typ, nodeType, n.Location())
	return n.(ast.PatternNode), nodeType
}

func (c *Checker) addCannotMatchError(assignedType types.Type, targetType types.Type, location *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"type `%s` cannot ever match type `%s`",
			types.InspectWithColor(assignedType),
			types.InspectWithColor(targetType),
		),
		location,
	)
}

func (c *Checker) checkCanMatch(assignedType types.Type, targetType types.Type, location *position.Location) bool {
	if !c.TypesIntersect(assignedType, targetType) {
		c.addCannotMatchError(assignedType, targetType, location)
		return false
	}

	return true
}

func (c *Checker) checkCanMatchWithTypeArgs(assignedType types.Type, targetType types.Type, location *position.Location, typeArgs types.TypeArgumentMap) bool {
	if !c.typesIntersectWithTypeArgs(assignedType, targetType, typeArgs) {
		c.addCannotMatchError(assignedType, targetType, location)
		return false
	}

	return true
}

func (c *Checker) checkTuplePattern(node *ast.TuplePatternNode, typ types.Type) (*ast.TuplePatternNode, types.Type) {
	tupleMixin := c.Std(symbol.C_Tuple).(*types.Mixin)
	tupleOfAny := types.NewGenericWithTypeArgs(tupleMixin, types.Any{})

	var elementType types.Type

	if c.checkCanMatch(typ, tupleOfAny, node.Location()) {
		var extractedCollection types.Type
		extractedCollection, elementType = c.extractCollectionElementFromType(tupleMixin, tupleOfAny, typ)
		node.SetType(extractedCollection)
	} else {
		elementType = types.Any{}
		node.SetType(types.Any{})
	}

	for i, element := range node.Elements {
		node.Elements[i], _ = c.checkPattern(element, elementType)
	}

	node.ElementType = elementType
	return node, types.Never{}
}

func (c *Checker) checkSetPattern(node *ast.SetPatternNode, typ types.Type) (*ast.SetPatternNode, types.Type) {
	setMixin := c.Std(symbol.C_Set).(*types.Mixin)
	setOfAny := types.NewGenericWithVariance(setMixin, types.BIVARIANT, types.Any{})

	var elementType types.Type

	if c.checkCanMatch(typ, setOfAny, node.Location()) {
		var extractedCollection types.Type
		extractedCollection, elementType = c.extractCollectionElementFromType(setMixin, setOfAny, typ)
		node.SetType(extractedCollection)
	} else {
		elementType = types.Any{}
		node.SetType(types.Any{})
	}

	for i, element := range node.Elements {
		node.Elements[i], _ = c.checkPattern(element, elementType)
	}

	return node, types.Never{}
}

func (c *Checker) checkListPattern(node *ast.ListPatternNode, typ types.Type) (*ast.ListPatternNode, types.Type) {
	listMixin := c.Std(symbol.C_List).(*types.Mixin)
	listOfAny := types.NewGenericWithVariance(listMixin, types.COVARIANT, types.Any{})

	var elementType types.Type

	if c.checkCanMatch(typ, listOfAny, node.Location()) {
		var extractedCollection types.Type
		extractedCollection, elementType = c.extractCollectionElementFromType(listMixin, listOfAny, typ)
		node.SetType(extractedCollection)
	} else {
		elementType = types.Any{}
		node.SetType(types.Any{})
	}
	listOfAny.FixVariance()

	for i, element := range node.Elements {
		node.Elements[i], _ = c.checkPattern(element, elementType)
	}
	node.ElementType = elementType
	return node, types.Never{}
}

func (c *Checker) checkIdentifierPattern(name string, valueType, patternType types.Type, location *position.Location) types.Type {
	variable := c.getLocal(name)
	nameSym := symbol.ToSymbol(name)
	if variable == nil {
		var local *Local
		switch c.mode {
		case valuePatternMode:
			varType := c.ToNonLiteral(patternType, false)
			local = newLocal("", nameSym, varType, true, true, location)
		case nilableValuePatternMode:
			varType := c.ToNilable(c.ToNonLiteral(patternType, false))
			local = newLocal("", nameSym, varType, true, true, location)
		case nilablePatternMode:
			varType := c.ToNilable(c.ToNonLiteral(patternType, false))
			local = newLocal("", nameSym, varType, true, false, location)
		default:
			varType := c.ToNonLiteral(patternType, false)
			local = newLocal("", nameSym, varType, true, false, location)
		}
		local.AppendUse(location)
		c.addIdentifierInstance(local, location)
		c.addLocal(nameSym, local)
		return patternType
	}

	variable.initialised = true
	variable.AppendUse(location)
	c.addIdentifierInstance(variable, location)
	if variable.singleAssignment {
		c.addValueReassignedError(name, location)
		return variable.typ
	}
	c.checkCanAssign(valueType, variable.typ, location)
	return variable.typ
}
