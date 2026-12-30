package compiler

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/bytecode"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/env"
	"github.com/elk-language/elk/ext"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/position/diagnostic"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
	"github.com/elk-language/elk/value/symbol"
	"github.com/elk-language/elk/vm"

	"github.com/elk-language/elk/token"
)

const MainName = "<main>"

func CreateBytecodeCompiler(parent *BytecodeCompiler, checker types.Checker, loc *position.Location, errors *diagnostic.SyncDiagnosticList, isREPL bool) *BytecodeCompiler {
	compiler := NewBytecodeCompiler(loc.FilePath, topLevelBytecodeCompilerMode, loc, checker, NewGlobalData())
	compiler.isREPL = isREPL
	compiler.Errors = errors
	compiler.parent = parent
	return compiler
}

func CreateBreakpointCompiler(checker types.Checker, context *BytecodeBreakpointContext, errors *diagnostic.SyncDiagnosticList) *BytecodeCompiler {
	compiler := NewBytecodeCompiler(context.Location.FilePath, breakpointBytecodeCompilerMode, context.Location, checker, NewGlobalData())
	compiler.Errors = errors
	compiler.lastLocalIndex = context.lastLocalIndex
	compiler.maxLocalIndex = context.maxLocalIndex
	compiler.predefinedLocals = context.maxLocalIndex + 1
	compiler.patternNesting = context.patternNesting
	compiler.upvalues = context.upvalues.deepClone()
	compiler.scopes = context.scopes.deepClone()
	return compiler
}

func (c *BytecodeCompiler) CreateMainCompiler(checker types.Checker, loc *position.Location, errors *diagnostic.SyncDiagnosticList, output io.Writer, isREPL, measureTime bool) Compiler {
	compiler := NewBytecodeCompiler(loc.FilePath, topLevelBytecodeCompilerMode, loc, checker, NewGlobalData())
	compiler.isREPL = isREPL
	compiler.predefinedLocals = c.maxLocalIndex + 1
	compiler.scopes = c.scopes
	compiler.lastLocalIndex = c.lastLocalIndex
	compiler.maxLocalIndex = c.maxLocalIndex
	compiler.Errors = errors
	return compiler
}

func (c *BytecodeCompiler) InitGlobalEnv() Compiler {
	envCompiler := NewBytecodeCompiler("<namespaceDefinitions>", topLevelBytecodeCompilerMode, c.bytecode.Location, c.checker, c.globalData)
	envCompiler.isREPL = c.isREPL
	envCompiler.parent = c
	envCompiler.Errors = c.Errors
	envCompiler.compileGlobalEnv()
	return envCompiler
}

func (c *BytecodeCompiler) InitMainCompiler(extensions []*ext.Extension) {}

func (c *BytecodeCompiler) FinishGlobalEnvCompiler() {
	if len(c.bytecode.Instructions) > 0 {
		c.emitReturnNil()
		c.emitExecInParent()
	}
}

func (c *BytecodeCompiler) emitExecInParent() {
	parent := c.parent
	location := parent.bytecode.Location
	parent.emitValue(value.Ref(c.bytecode), location)
	parent.emit(location.StartPos.Line, bytecode.EXEC)
	parent.emit(location.StartPos.Line, bytecode.POP)
}

// Compiler bytecodeCompilerMode
type bytecodeCompilerMode uint8

const (
	topLevelBytecodeCompilerMode bytecodeCompilerMode = iota
	breakpointBytecodeCompilerMode
	namespaceBytecodeCompilerMode
	methodBytecodeCompilerMode
	macroBytecodeCompilerMode
	setterMethodBytecodeCompilerMode
	initMethodBytecodeCompilerMode
	valuePatternDeclarationBytecodeCompilerMode
)

// represents a bytecodeLocal variable or value
type bytecodeLocal struct {
	index      uint16
	hasUpvalue bool
}

func (l *bytecodeLocal) clone() *bytecodeLocal {
	return &bytecodeLocal{
		index:      l.index,
		hasUpvalue: l.hasUpvalue,
	}
}

type bytecodeLocalTable map[string]*bytecodeLocal

type bytecodeScopeType uint8

const (
	defaultBytecodeScopeType       bytecodeScopeType = iota
	loopBytecodeScopeType                            // this scope is a loop
	doFinallyBytecodeScopeType                       // this scope is inside do with a finally block
	macroBoundaryBytecodeScopeType                   // this scope is a macro boundary, locals from the outer scopes should be ignored
)

// set of local variables
type bytecodeScope struct {
	localTable bytecodeLocalTable
	label      string
	typ        bytecodeScopeType
}

func (s *bytecodeScope) deepClone() *bytecodeScope {
	newLocalTable := make(bytecodeLocalTable, len(s.localTable))
	for key, val := range s.localTable {
		newLocalTable[key] = val.clone()
	}
	return &bytecodeScope{
		localTable: newLocalTable,
		label:      s.label,
		typ:        s.typ,
	}
}

func newBytecodeScope(label string, typ bytecodeScopeType) *bytecodeScope {
	return &bytecodeScope{
		localTable: bytecodeLocalTable{},
		label:      label,
		typ:        typ,
	}
}

// indices represent scope depths
// and elements are sets of local variable names in a particular scope
type bytecodeScopes []*bytecodeScope

// Get the last local variable scope.
func (s bytecodeScopes) last() *bytecodeScope {
	return s[len(s)-1]
}

func (s bytecodeScopes) deepClone() bytecodeScopes {
	result := make(bytecodeScopes, len(s))
	for i, scope := range s {
		result[i] = scope.deepClone()
	}
	return result
}

type bytecodeLoopJumpInfoType uint8

const (
	bytecodeBreakLoopJump           bytecodeLoopJumpInfoType = iota // break
	bytecodeBreakFinallyLoopJump                                    // break inside of finally
	bytecodeContinueLoopJump                                        // continue
	bytecodeContinueFinallyLoopJump                                 // continue inside of finally
)

type bytecodeLoopJumpInfo struct {
	typ      bytecodeLoopJumpInfoType
	offset   int
	location *position.Location
}

type bytecodeLoopJumpSet struct {
	label                         string
	returnsValueFromLastIteration bool
	loopJumps                     []*bytecodeLoopJumpInfo
}

type bytecodeUpvalueKind uint8

const (
	upvalueParentLocal bytecodeUpvalueKind = iota
	upvalueParentUpvalue
	upvalueOwnLocal
)

// Represents an bytecodeUpvalue, a captured variable from an outer context
type bytecodeUpvalue struct {
	name  string
	index uint16 // index of the upvalue
	// index of the captured local if `isLocal` is true,
	// otherwise the index of the captured upvalue from the outer context
	upIndex uint16
	kind    bytecodeUpvalueKind // whether the captured variable is a local or an upvalue
	local   *bytecodeLocal      // the local that is captured through this upvalue
}

func (u *bytecodeUpvalue) deepClone() *bytecodeUpvalue {
	return &bytecodeUpvalue{
		name:    u.name,
		index:   u.index,
		upIndex: u.upIndex,
		kind:    u.kind,
		local:   u.local.clone(),
	}
}

type bytecodeUpvalues []*bytecodeUpvalue

func (u bytecodeUpvalues) deepClone() bytecodeUpvalues {
	result := make(bytecodeUpvalues, len(u))
	for i, upvalue := range u {
		result[i] = upvalue.deepClone()
	}

	return result
}

type bytecodeCall struct {
	methodName        value.Symbol
	bytecode          *vm.BytecodeFunction
	bytecodeOffset    int
	receiverType      types.Namespace
	argCount          int
	callSiteInfoIndex int
	tailCall          bool
}

func newBytecodeCall(methodName value.Symbol, bytecode *vm.BytecodeFunction, offset int, typ types.Namespace, argCount int, callSiteIndex int, tailCall bool) *bytecodeCall {
	return &bytecodeCall{
		methodName:        methodName,
		bytecode:          bytecode,
		bytecodeOffset:    offset,
		receiverType:      typ,
		argCount:          argCount,
		callSiteInfoIndex: callSiteIndex,
		tailCall:          tailCall,
	}
}

type bytecodeGlobalData struct {
	callsToOptimise *concurrent.Slice[*bytecodeCall]
}

func newBytecodeGlobalData() *bytecodeGlobalData {
	return &bytecodeGlobalData{
		callsToOptimise: concurrent.NewSlice[*bytecodeCall](),
	}
}

// Holds the state of the BytecodeCompiler.
type BytecodeCompiler struct {
	Name               string
	bytecode           *vm.BytecodeFunction
	Errors             *diagnostic.SyncDiagnosticList
	scopes             bytecodeScopes
	loopJumpSets       []*bytecodeLoopJumpSet
	offsetValueIds     []int // ids of integers in the value pool that represent bytecode offsets
	secondToLastOpCode bytecode.OpCode
	lastOpCode         bytecode.OpCode
	parent             *BytecodeCompiler
	upvalues           bytecodeUpvalues
	checker            types.Checker
	globalData         *GlobalData
	lastLocalIndex     int // index of the last local variable
	maxLocalIndex      int // max index of a local variable
	predefinedLocals   int
	breakpointContexts []*BytecodeBreakpointContext
	patternNesting     int
	isGenerator        bool
	isAsync            bool
	unhygienic         bool
	isREPL             bool
	hasDefer           bool
	mode               bytecodeCompilerMode
}

// Instantiate a NewBytecodeCompiler Compiler instance.
func NewBytecodeCompiler(name string, mode bytecodeCompilerMode, loc *position.Location, checker types.Checker, globalData *GlobalData) *BytecodeCompiler {
	c := &BytecodeCompiler{
		bytecode: vm.NewBytecodeFunctionSimple(
			nil,
			value.ToSymbol(name),
			[]byte{},
			loc,
		),
		scopes:         bytecodeScopes{newBytecodeScope("", defaultBytecodeScopeType)}, // start with an empty set for the 0th scope
		lastLocalIndex: -1,
		maxLocalIndex:  -1,
		Name:           name,
		mode:           mode,
		checker:        checker,
		globalData:     globalData,
		Errors:         diagnostic.NewSyncDiagnosticList(),
	}
	// reserve the first slot on the stack for `self`
	c.defineLocal("$self", position.DefaultLocation)
	switch mode {
	case topLevelBytecodeCompilerMode, namespaceBytecodeCompilerMode,
		methodBytecodeCompilerMode, setterMethodBytecodeCompilerMode, initMethodBytecodeCompilerMode, macroBytecodeCompilerMode:
		c.predefinedLocals = 1
	}
	return c
}

func (c *BytecodeCompiler) createBreakpointContext(typecheckerContext value.Reference, loc *position.Location) *BytecodeBreakpointContext {
	context := &BytecodeBreakpointContext{
		lastLocalIndex:     c.lastLocalIndex,
		maxLocalIndex:      c.maxLocalIndex,
		patternNesting:     c.patternNesting,
		upvalues:           c.upvalues.deepClone(),
		scopes:             c.scopes.deepClone(),
		Location:           loc,
		TypecheckerContext: typecheckerContext,
	}
	c.breakpointContexts = append(c.breakpointContexts, context)
	return context
}

// Copy the finished upvalue list into every breakpoint context created while
// compiling this function. Upvalues referenced after a breakpoint do not exist
// yet when the context is first created.
func (c *BytecodeCompiler) sealBreakpointContexts() {
	if len(c.breakpointContexts) == 0 {
		return
	}

	upvalues := c.upvalues.deepClone()
	for _, context := range c.breakpointContexts {
		context.upvalues = upvalues
	}
}

func (c *BytecodeCompiler) ResetBreakpoint() {
	c.bytecode = vm.NewBytecodeFunctionSimple(
		nil,
		c.bytecode.Name(),
		[]byte{},
		c.bytecode.Location,
	)
}

func (c *BytecodeCompiler) Parent() Compiler {
	if c.parent == nil {
		return nil
	}
	return c.parent
}

func (c *BytecodeCompiler) SetParent(parent Compiler) {
	if parent == nil {
		c.parent = nil
		return
	}
	c.parent = parent.(*BytecodeCompiler)
}

func (c *BytecodeCompiler) Bytecode() *vm.BytecodeFunction {
	return c.bytecode
}

func (c *BytecodeCompiler) Method() value.Method {
	return c.bytecode
}

func (c *BytecodeCompiler) Flush() {}

func (c *BytecodeCompiler) emitReturnNil() {
	location := c.bytecode.Location
	c.emit(location.EndPos.Line, bytecode.NIL)
	c.emit(location.EndPos.Line, bytecode.RETURN)
}

func (c *BytecodeCompiler) EmitReturn() {
	location := c.bytecode.Location
	if c.lastOpCode != bytecode.RETURN {
		c.emit(location.EndPos.Line, bytecode.RETURN)
	}
	c.prepLocals()
}

func (c *BytecodeCompiler) typeOf(node ast.Node) types.Type {
	return types.Normalise(node.Type(c.checker.Env()))
}

func (c *BytecodeCompiler) compileGlobalEnv() {
	location := c.bytecode.Location
	env := c.checker.Env()
	c.compileModuleDefinition(env.Root, env.Root, value.ToSymbol("Root"), location)
}

func (c *BytecodeCompiler) compileNamespaceDefinition(parentNamespace, namespace types.Namespace, namespaceType byte, constName value.Symbol, location *position.Location) {
	if !namespace.IsDefined() && !namespace.IsNative() {
		switch p := parentNamespace.(type) {
		case *types.SingletonClass:
			c.emitGetConst(value.ToSymbol(p.AttachedObject.Name()), location)
			c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)
		default:
			c.emitGetConst(value.ToSymbol(p.Name()), location)
		}
		c.emitValue(constName.ToValue(), location)
		c.emit(location.StartPos.Line, bytecode.DEF_NAMESPACE, namespaceType)
		namespace.SetDefined(true)
	}

	for name, subtype := range types.SortedSubtypes(namespace) {
		if subtype.Type == namespace {
			continue
		}
		c.compileSubtypeDefinition(namespace, subtype.Type, value.S(name), location)
	}
}

func (c *BytecodeCompiler) compileModuleDefinition(parentNamespace types.Namespace, module *types.Module, constName value.Symbol, location *position.Location) {
	c.compileNamespaceDefinition(parentNamespace, module, bytecode.DEF_MODULE_FLAG, constName, location)
}

func (c *BytecodeCompiler) compileClassDefinition(parentNamespace types.Namespace, class *types.Class, constName value.Symbol, location *position.Location) {
	c.compileNamespaceDefinition(parentNamespace, class, bytecode.DEF_CLASS_FLAG, constName, location)
}

func (c *BytecodeCompiler) compileMixinDefinition(parentNamespace types.Namespace, mixin *types.Mixin, constName value.Symbol, location *position.Location) {
	c.compileNamespaceDefinition(parentNamespace, mixin, bytecode.DEF_MIXIN_FLAG, constName, location)
}

func (c *BytecodeCompiler) compileInterfaceDefinition(parentNamespace types.Namespace, iface *types.Interface, constName value.Symbol, location *position.Location) {
	c.compileNamespaceDefinition(parentNamespace, iface, bytecode.DEF_INTERFACE_FLAG, constName, location)
}

func (c *BytecodeCompiler) compileSubtypeDefinition(parentNamespace types.Namespace, typ types.Type, constName value.Symbol, location *position.Location) {
	switch t := typ.(type) {
	case *types.Module:
		c.compileModuleDefinition(parentNamespace, t, constName, location)
	case *types.Class:
		c.compileClassDefinition(parentNamespace, t, constName, location)
	case *types.Mixin:
		c.compileMixinDefinition(parentNamespace, t, constName, location)
	case *types.Interface:
		c.compileInterfaceDefinition(parentNamespace, t, constName, location)
	}
}

func (c *BytecodeCompiler) CompileClassInheritance(class *types.Class, location *position.Location) {
	if class.IsCompiled() {
		return
	}
	superclass := class.Superclass()
	if superclass == nil {
		return
	}

	class.SetCompiled(true)
	name := value.ToSymbol(class.Name())
	// get the class
	c.emitGetConst(name, location)

	superclassName := value.ToSymbol(superclass.Name())
	c.emitGetConst(superclassName, location)

	c.emit(location.StartPos.Line, bytecode.SET_SUPERCLASS)
}

func (c *BytecodeCompiler) CompileIvarIndices(target types.NamespaceWithIvarIndices, location *position.Location) {
	switch target := target.(type) {
	case *types.SingletonClass:
		c.emitGetConst(value.ToSymbol(target.AttachedObject.Name()), location)
		c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)
	case *types.Module:
		c.emitGetConst(value.ToSymbol(target.Name()), location)
		c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)
	default:
		c.emitGetConst(value.ToSymbol(target.Name()), location)
	}

	c.emitValue(value.Ref((*value.IvarIndices)(target.IvarIndices())), location)
	c.emit(location.StartPos.Line, bytecode.DEF_IVARS)
}

func (c *BytecodeCompiler) CompileInclude(target types.Namespace, mixin *types.Mixin, location *position.Location) {
	switch t := target.(type) {
	case *types.SingletonClass:
		targetName := value.ToSymbol(t.AttachedObject.Name())
		c.emitGetConst(targetName, location)
		c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)
	default:
		targetName := value.ToSymbol(t.Name())
		c.emitGetConst(targetName, location)
	}

	mixinName := value.ToSymbol(mixin.Name())
	c.emitGetConst(mixinName, location)

	c.emit(location.StartPos.Line, bytecode.INCLUDE)
}

func (c *BytecodeCompiler) InitExpressionCompiler(location *position.Location) Compiler {
	exprCompiler := NewBytecodeCompiler("<file>", topLevelBytecodeCompilerMode, location, c.checker, c.globalData)
	exprCompiler.Errors = c.Errors

	c.emitValue(value.Ref(exprCompiler.bytecode), location)
	c.emit(location.StartPos.Line, bytecode.EXEC)
	c.emit(location.StartPos.Line, bytecode.POP)

	return exprCompiler
}

func (c *BytecodeCompiler) CompileExpressionsInFile(node *ast.ProgramNode) {
	c.hasDefer = node.HasDefer
	if c.isREPL {
		// `_` is pushed by the REPL VM, so it must not be allocated again.
		localsBefore := c.maxLocalIndex
		c.defineLocal("_", nil)
		if c.maxLocalIndex != localsBefore {
			c.predefinedLocals++
		}
	}
	c.compileProgram(node)
}

func (c *BytecodeCompiler) CompileExpression(node ast.ExpressionNode) {
	c.compileProgram(node)
}

// Entry point to the compilation process
func (c *BytecodeCompiler) compileProgram(node ast.Node) {
	defer c.sealBreakpointContexts()

	c.compileWithDefer(
		func() {
			c.compileNode(node, false)
		},
		node.Location(),
	)
	c.emitReturn(node.Location(), nil)
	c.prepLocals()
}

func identifierToName(node ast.IdentifierNode) string {
	switch node := node.(type) {
	case *ast.PrivateIdentifierNode:
		return node.Value
	case *ast.PublicIdentifierNode:
		return node.Value
	case *ast.MacroArgumentNode:
		return identifierToName(node.Expression.(ast.IdentifierNode))
	default:
		return ""
	}
}

var deferStackVarName = symbol.ReservedIdentifierName("defer_stack")

func (c *BytecodeCompiler) compileWithDefer(body func(), loc *position.Location) {
	if !c.hasDefer {
		body()
		return
	}

	local, ok := c.resolveLocal(deferStackVarName)
	if !ok {
		local = c.defineLocal(deferStackVarName, loc)
	}
	c.emitValue(value.NewNativeArrayList[*vm.BytecodeClosure](5).ToValue(), loc)
	c.emitSetLocalPop(loc.StartPos.Line, local.index)

	c.compileDo(
		body,
		nil,
		func(valueIsIgnored bool) {
			c.emitValue(value.SmallInt(local.index).ToValue(), loc)
			c.emit(loc.StartPos.Line, bytecode.EXEC_DEFER)
			if !valueIsIgnored {
				c.emit(loc.StartPos.Line, bytecode.NIL)
			}
		},
		loc,
	)
}

// Entry point for compiling the body of a function.
func (c *BytecodeCompiler) compileFunctionStatements(location *position.Location, parameters []ast.ParameterNode, body []ast.StatementNode) {
	c.compileFunction(
		location,
		parameters,
		func() {
			c.compileStatements(body, location, false)
		},
	)
}

func (c *BytecodeCompiler) compileFunction(location *position.Location, parameters []ast.ParameterNode, body func()) {
	defer c.sealBreakpointContexts()

	c.bytecode.SetParameterCount(len(parameters))

	for _, param := range parameters {
		p := param.(*ast.FormalParameterNode)
		pSpan := p.Location()

		pName := identifierToName(p.Name)
		local := c.defineLocal(pName, pSpan)
		if local == nil {
			return
		}
		c.predefinedLocals++

		if p.Initialiser != nil {
			c.bytecode.IncrementOptionalParameterCount()

			c.emitGetLocal(location.StartPos.Line, local.index)
			jump := c.emitJump(pSpan.StartPos.Line, bytecode.JUMP_UNLESS_UNDEF)

			c.compileNode(p.Initialiser, false)
			c.emitSetLocalPop(pSpan.StartPos.Line, local.index)

			c.patchJump(jump, pSpan)
		}
	}

	c.compileWithDefer(
		body,
		location,
	)

	c.emitReturn(location, nil)
	c.prepLocals()
}

func (c *BytecodeCompiler) InitMethodCompiler(location *position.Location) (Compiler, int) {
	methodCompiler := NewBytecodeCompiler("<methodDefinitions>", topLevelBytecodeCompilerMode, c.bytecode.Location, c.checker, c.globalData)
	methodCompiler.Errors = c.Errors
	methodCompiler.parent = c

	offset := c.nextInstructionOffset()
	c.emitValue(value.Ref(methodCompiler.bytecode), location)
	c.emit(location.StartPos.Line, bytecode.EXEC)
	c.emit(location.StartPos.Line, bytecode.POP)

	return methodCompiler, offset
}

var ivarIndicesSymbol = value.ToSymbol("<ivarIndices>")

func (c *BytecodeCompiler) InitIvarIndicesCompiler(location *position.Location) (Compiler, int) {
	ivarCompiler := NewBytecodeCompiler(ivarIndicesSymbol.String(), topLevelBytecodeCompilerMode, c.bytecode.Location, c.checker, c.globalData)
	ivarCompiler.Errors = c.Errors
	ivarCompiler.parent = c

	offset := c.nextInstructionOffset()
	c.emitValue(value.Ref(ivarCompiler.bytecode), location)
	c.emit(location.StartPos.Line, bytecode.EXEC)
	c.emit(location.StartPos.Line, bytecode.POP)

	return ivarCompiler, offset
}

func (c *BytecodeCompiler) FinishIvarIndicesCompiler(location *position.Location, execOffset int) Compiler {
	if len(c.bytecode.Instructions) > 0 {
		c.emit(location.EndPos.Line, bytecode.NIL)
		c.emit(location.EndPos.Line, bytecode.RETURN)
		return c.parent
	}

	// If no instructions were emitted, remove the EXEC instruction block
	c.parent.removeLastBytes(execOffset)
	c.parent.removeBytecodeFunction(ivarIndicesSymbol)
	return c.parent
}

func (c *BytecodeCompiler) CompileMethods(location *position.Location, execOffset int) {
	c.optimiseCalls()
	c.compileMethodsWithinModule(c.checker.Env().Root, location)
	if len(c.bytecode.Instructions) > 0 {
		c.emit(location.EndPos.Line, bytecode.NIL)
		c.emit(location.EndPos.Line, bytecode.RETURN)
		return
	}

	// If no instructions were emitted, remove the EXEC instruction block
	c.parent.removeLastBytes(execOffset)
	c.parent.removeBytecodeFunction(methodDefinitionsSymbol)
}

func (c *BytecodeCompiler) optimiseCalls() {
	for _, call := range c.globalData.bytecode.callsToOptimise.Slice {
		name := call.methodName
		namespaceName := call.receiverType.Name()
		namespaceName, isSingleton := c.singletonName(namespaceName)

		if namespace := value.GetConstant(value.ToSymbol(namespaceName)); namespace.IsNotUndefined() {
			var method value.Method
			switch n := namespace.AsReference().(type) {
			case *value.Class:
				if isSingleton {
					method = n.SingletonClass().LookupMethod(name)
				} else {
					method = n.LookupMethod(name)
				}
			case *value.Module:
				method = n.SingletonClass().LookupMethod(name)
			default:
				panic(fmt.Sprintf("invalid namespace for method lookup %T", n))
			}

			if method != nil {
				c.patchOptimisedCall(call, method)
				return
			}
		}

		method := c.checker.GetMethod(call.receiverType, name.Id, nil)
		if method == nil {
			return
		}

		c.patchOptimisedCall(call, method.Body)
	}
}

func (c *BytecodeCompiler) patchOptimisedCall(call *bytecodeCall, method types.MethodBody) {
	opcode := bytecode.OpCode(call.bytecode.Instructions[call.bytecodeOffset])
	switch body := method.(type) {
	case *vm.BytecodeFunction:
		switch opcode {
		case bytecode.CALL_METHOD8, bytecode.CALL_METHOD_TCO8:
			call.bytecode.Instructions[call.bytecodeOffset] = byte(bytecode.CALL_METHOD_BC8)
		case bytecode.CALL_METHOD16, bytecode.CALL_METHOD_TCO16:
			call.bytecode.Instructions[call.bytecodeOffset] = byte(bytecode.CALL_METHOD_BC16)
		}
		call.bytecode.Values[call.callSiteInfoIndex] = vm.NewBytecodeCallSiteInfo(
			body,
			call.argCount,
			call.tailCall,
		).ToValue()
	case *vm.NativeMethod:
		switch opcode {
		case bytecode.CALL_METHOD8, bytecode.CALL_METHOD_TCO8:
			call.bytecode.Instructions[call.bytecodeOffset] = byte(bytecode.CALL_METHOD_NT8)
		case bytecode.CALL_METHOD16, bytecode.CALL_METHOD_TCO16:
			call.bytecode.Instructions[call.bytecodeOffset] = byte(bytecode.CALL_METHOD_NT16)
		}
		call.bytecode.Values[call.callSiteInfoIndex] = vm.NewNativeCallSiteInfo(
			body,
			call.argCount,
		).ToValue()
	}
}

func (c *BytecodeCompiler) removeLastBytes(offset int) {
	c.removeBytes(offset, c.nextInstructionOffset()-offset)
}

func (c *BytecodeCompiler) removeBytes(offset int, count int) {
	c.bytecode.Instructions = slices.Concat(c.bytecode.Instructions[:offset], c.bytecode.Instructions[offset+count:])
	lineInfo := c.bytecode.LineInfoList.GetLineInfo(offset)
	lineInfo.InstructionCount -= count
}

var methodDefinitionsSymbol = value.ToSymbol("<methodDefinitions>")

func (c *BytecodeCompiler) removeBytecodeFunction(name value.Symbol) {
	for i, val := range c.bytecode.Values {
		val, ok := val.SafeAsReference().(*vm.BytecodeFunction)
		if !ok {
			continue
		}

		if val.Name() == name {
			c.bytecode.Values[i] = value.Undefined
			if i == len(c.bytecode.Values)-1 {
				c.bytecode.Values = c.bytecode.Values[:len(c.bytecode.Values)-1]
			}
			break
		}
	}
}

func (c *BytecodeCompiler) compileMethodsWithinModule(module *types.Module, location *position.Location) {
	if types.NamespaceHasAnyDefinableMethods(module) {
		c.emitGetConst(value.ToSymbol(module.Name()), location)
		c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)

		for methodName, method := range types.SortedOwnMethods(module) {
			c.compileMethodDefinition(value.S(methodName), method, location)

			for i, overload := range method.Overloads {
				overloadName := value.ToSymbol(
					fmt.Sprintf("%s@%d", methodName.String(), i+1),
				)
				c.compileMethodDefinition(overloadName, overload, location)
			}
		}

		c.emit(location.StartPos.Line, bytecode.POP)
	}

	for _, subtype := range types.SortedSubtypes(module) {
		if subtype.Type == module {
			continue
		}
		c.compileMethodsWithinType(subtype.Type, location)
	}
}

func (c *BytecodeCompiler) compileMethodDefinition(name value.Symbol, method *types.Method, location *position.Location) {
	if !method.IsDefinable() {
		return
	}

	origMethod := method
	if method.Base != nil {
		// handle aliases
		method = method.Base

		if method.IsNative() {
			namespace := value.RootModule.Constants().GetString(method.DefinedUnder.Name()).AsReference()
			var class *value.Class
			switch n := namespace.(type) {
			case *value.Class:
				class = n
			case *value.Module:
				class = n.SingletonClass()
			default:
				panic(fmt.Sprintf("invalid namespace %T", namespace))
			}
			nativeMethod, ok := class.Methods()[value.S(method.Name)]
			if !ok {
				panic(fmt.Sprintf("undefined native method %s under %s", method.Name.String(), namespace.Inspect()))
			}

			c.emitValue(value.Ref(nativeMethod), location)
			c.emitValue(name.ToValue(), location)
			c.emit(location.StartPos.Line, bytecode.DEF_METHOD)
			origMethod.SetCompiled(true)
			return
		}
	}

	if method.IsAttribute() {
		if method.IsSetter() {
			nameStr := name.String()
			ivarName := value.ToSymbol(nameStr[:len(nameStr)-1])
			c.emitValue(ivarName.ToValue(), location)
			namespace := method.DefinedUnder

			var index int
			var ok bool

			switch n := namespace.(type) {
			case *types.Class:
				index, ok = n.IvarIndices().GetIndexOk(ivarName.Id)
			case *types.SingletonClass:
				index, ok = n.IvarIndices().GetIndexOk(ivarName.Id)
			case *types.Module:
				index, ok = n.IvarIndices().GetIndexOk(ivarName.Id)
			default:
				index = -1
				ok = true
			}

			if !ok {
				panic(fmt.Sprintf("cannot get index of ivar `%s` in `%s`", ivarName.String(), namespace.Name()))
			}
			c.emitSmallInt(value.SmallInt(index), location)
			c.emit(location.StartPos.Line, bytecode.DEF_SETTER)
			origMethod.SetCompiled(true)
			return
		}

		c.emitValue(name.ToValue(), location)
		namespace := method.DefinedUnder

		var index int
		var ok bool

		switch n := namespace.(type) {
		case *types.Class:
			index, ok = n.IvarIndices().GetIndexOk(name.Id)
		case *types.SingletonClass:
			index, ok = n.IvarIndices().GetIndexOk(name.Id)
		case *types.Module:
			index, ok = n.IvarIndices().GetIndexOk(name.Id)
		default:
			index = -1
			ok = true
		}

		if !ok {
			panic(fmt.Sprintf("cannot get index of ivar `%s` in `%s`", name.String(), namespace.Name()))
		}
		c.emitSmallInt(value.SmallInt(index), location)
		c.emit(location.StartPos.Line, bytecode.DEF_GETTER)
		origMethod.SetCompiled(true)
		return
	}

	c.emitValue(method.Body.(value.Method).ToValue(), location)
	c.emitValue(name.ToValue(), location)
	c.emit(location.StartPos.Line, bytecode.DEF_METHOD)
	origMethod.SetCompiled(true)
}

func (c *BytecodeCompiler) compileMethodsWithinNamespace(namespace types.Namespace, location *position.Location) {
	namespaceHasCompiledMethods := types.NamespaceHasAnyDefinableMethods(namespace)

	singleton := namespace.Singleton()
	singletonHasCompiledMethods := types.NamespaceHasAnyDefinableMethods(singleton)

	if namespaceHasCompiledMethods || singletonHasCompiledMethods {
		c.emitGetConst(value.ToSymbol(namespace.Name()), location)

		for methodName, method := range types.SortedOwnMethods(namespace) {
			c.compileMethodDefinition(value.S(methodName), method, location)
		}

		if singletonHasCompiledMethods {
			c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)

			for methodName, method := range types.SortedOwnMethods(singleton) {
				c.compileMethodDefinition(value.S(methodName), method, location)
			}
		}

		c.emit(location.StartPos.Line, bytecode.POP)
	}

	for _, subtype := range types.SortedSubtypes(namespace) {
		if subtype.Type == namespace {
			continue
		}
		c.compileMethodsWithinType(subtype.Type, location)
	}
}

func (c *BytecodeCompiler) compileMethodsWithinType(typ types.Type, location *position.Location) {
	switch t := typ.(type) {
	case *types.Module:
		c.compileMethodsWithinModule(t, location)
	case *types.Class:
		c.compileMethodsWithinNamespace(t, location)
	case *types.Mixin:
		c.compileMethodsWithinNamespace(t, location)
	case *types.Interface:
		c.compileMethodsWithinNamespace(t, location)
	}
}

func (c *BytecodeCompiler) CompileMethodBody(node *ast.MethodDefinitionNode, name value.Symbol) Compiler {
	var mode bytecodeCompilerMode
	if node.IsSetter() {
		mode = setterMethodBytecodeCompilerMode
	} else if identifierToName(node.Name) == symbol.ReservedIdentifierName("init") {
		mode = initMethodBytecodeCompilerMode
	} else {
		mode = methodBytecodeCompilerMode
	}

	methodCompiler := NewBytecodeCompiler(name.String(), mode, node.Location(), c.checker, c.globalData)
	methodCompiler.isGenerator = node.IsGenerator()
	methodCompiler.isAsync = node.IsAsync()
	methodCompiler.Errors = c.Errors
	methodType := c.typeOf(node).(*types.Method)
	methodCompiler.hasDefer = methodType.HasDefer()
	methodCompiler.compileMethodBody(node.Location(), node.Parameters, node.Body)

	return methodCompiler
}

func (c *BytecodeCompiler) CompileMacroBody(node *ast.MacroDefinitionNode, name value.Symbol) *vm.BytecodeFunction {
	methodCompiler := NewBytecodeCompiler(name.String(), macroBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	methodCompiler.Errors = c.Errors
	methodType := c.typeOf(node).(*types.Method)
	methodCompiler.hasDefer = methodType.HasDefer()
	methodCompiler.compileMacroBody(node.Location(), node.Parameters, node.Body)

	return methodCompiler.bytecode
}

// Entry point for compiling the body of a macro.
func (c *BytecodeCompiler) compileMacroBody(location *position.Location, parameters []ast.ParameterNode, body []ast.StatementNode) {
	c.compileWithDefer(
		func() {
			paramCount := len(parameters)
			c.defineLocal("context", location)
			paramCount++
			c.predefinedLocals++

			for _, param := range parameters {
				p := param.(*ast.FormalParameterNode)
				pSpan := p.Location()

				pName := identifierToName(p.Name)
				local := c.defineLocal(pName, pSpan)
				if local == nil {
					return
				}
				c.predefinedLocals++

				if p.Initialiser != nil {
					c.bytecode.IncrementOptionalParameterCount()

					c.emitGetLocal(location.StartPos.Line, local.index)
					jump := c.emitJump(pSpan.StartPos.Line, bytecode.JUMP_UNLESS_UNDEF)

					c.compileNode(p.Initialiser, false)
					c.emitSetLocalPop(pSpan.StartPos.Line, local.index)

					c.patchJump(jump, pSpan)
				}
			}

			c.bytecode.SetParameterCount(paramCount)

			c.compileStatements(body, location, false)
		},
		location,
	)

	c.emitReturn(location, nil)
	c.emitFinalReturn(location, nil)
	c.prepLocals()
}

// Entry point for compiling the body of a method.
func (c *BytecodeCompiler) compileMethodBody(location *position.Location, parameters []ast.ParameterNode, body []ast.StatementNode) {
	c.compileWithDefer(
		func() {
			for _, param := range parameters {
				p := param.(*ast.MethodParameterNode)
				pSpan := p.Location()

				pName := identifierToName(p.Name)
				local := c.defineLocal(pName, pSpan)
				if local == nil {
					return
				}
				c.predefinedLocals++

				if p.Initialiser != nil {
					c.bytecode.IncrementOptionalParameterCount()

					c.emitGetLocal(location.StartPos.Line, local.index)
					jump := c.emitJump(pSpan.StartPos.Line, bytecode.JUMP_UNLESS_UNDEF)

					c.compileNode(p.Initialiser, false)
					c.emitSetLocalPop(pSpan.StartPos.Line, local.index)

					c.patchJump(jump, pSpan)
				}

				if p.SetInstanceVariable {
					c.emitGetLocal(location.StartPos.Line, local.index)
					c.emitSetInstanceVariableNoPop(value.ToSymbol(pName), pSpan)
					// pop the value after setting it
					c.emit(pSpan.StartPos.Line, bytecode.POP)
				}
			}

			paramCount := len(parameters)
			if c.isGenerator {
				c.emit(location.StartPos.Line, bytecode.GENERATOR)
				c.emit(location.EndPos.Line, bytecode.RETURN)
				c.registerCatch(-1, -1, c.nextInstructionOffset(), false)
			} else if c.isAsync {
				poolVar := c.defineLocal("_pool", location)
				paramCount++
				c.predefinedLocals++
				c.bytecode.IncrementOptionalParameterCount()

				c.emitGetLocal(location.StartPos.Line, poolVar.index)
				c.emit(location.StartPos.Line, bytecode.PROMISE)
				c.emit(location.EndPos.Line, bytecode.RETURN)
			}
			c.bytecode.SetParameterCount(paramCount)

			c.compileStatements(body, location, false)
		},
		location,
	)

	c.emitReturn(location, nil)
	c.emitFinalReturn(location, nil)
	c.prepLocals()
}

// Entry point for compiling the body of a namespace eg. Module, Class, Mixin, Struct, Interface.
func (c *BytecodeCompiler) compileNamespace(node ast.Node) bool {
	location := node.Location()
	result := true

	c.compileWithDefer(
		func() {
			switch n := node.(type) {
			case *ast.ClassDeclarationNode:
				if !c.compileStatementsOk(n.Body) {
					result = false
				}
			case *ast.InterfaceDeclarationNode:
				if !c.compileStatementsOk(n.Body) {
					result = false
				}
			case *ast.ModuleDeclarationNode:
				if !c.compileStatementsOk(n.Body) {
					result = false
				}
			case *ast.MixinDeclarationNode:
				if !c.compileStatementsOk(n.Body) {
					result = false
				}
			case *ast.SingletonBlockExpressionNode:
				if !c.compileStatementsOk(n.Body) {
					result = false
				}
			default:
				c.addFailure(
					fmt.Sprintf("incorrect namespace type %#v", n),
					location,
				)
				result = false
			}
		},
		node.Location(),
	)
	if result == false {
		return false
	}

	c.emitReturn(location, nil)
	c.prepLocals()
	return true
}

func (c *BytecodeCompiler) prepLocals() {
	localCount := c.maxLocalIndex + 1 - c.predefinedLocals
	if localCount == 0 {
		return
	}

	var newInstructions []byte
	var newBytes int
	if c.maxLocalIndex >= math.MaxUint8 {
		newBytes = 3
		newInstructions = make([]byte, 0, len(c.bytecode.Instructions)+newBytes)
		newInstructions = append(newInstructions, byte(bytecode.PREP_LOCALS16))
		newInstructions = binary.BigEndian.AppendUint16(newInstructions, uint16(localCount))
	} else {
		newBytes = 2
		newInstructions = make([]byte, 0, len(c.bytecode.Instructions)+newBytes)
		newInstructions = append(newInstructions, byte(bytecode.PREP_LOCALS8), byte(localCount))
	}

	c.bytecode.Instructions = append(
		newInstructions,
		c.bytecode.Instructions...,
	)
	lineInfo := c.bytecode.LineInfoList.First()
	if lineInfo != nil {
		lineInfo.InstructionCount += newBytes
	}
	for _, catchEntry := range c.bytecode.CatchEntries {
		catchEntry.From += len(newInstructions)
		catchEntry.To += len(newInstructions)
		catchEntry.JumpAddress += len(newInstructions)
	}

	for _, id := range c.offsetValueIds {
		currentValue := c.bytecode.Values[id].MustSmallInt()
		c.bytecode.Values[id] = (currentValue + value.SmallInt(len(newInstructions))).ToValue()
	}
}

func (c *BytecodeCompiler) initLoopJumpSet(label string, returnsValFromLastIteration bool) {
	c.loopJumpSets = append(
		c.loopJumpSets,
		&bytecodeLoopJumpSet{
			label:                         label,
			returnsValueFromLastIteration: returnsValFromLastIteration,
		},
	)
}

func (c *BytecodeCompiler) findLoopJumpSet(label string, location *position.Location) *bytecodeLoopJumpSet {
	if len(c.loopJumpSets) < 1 {
		c.addFailure(
			"cannot jump with `break` or `continue` outside of a loop",
			location,
		)
		return nil
	}

	if label == "" {
		// if there is no label, choose the closest enclosing loop
		return c.loopJumpSets[len(c.loopJumpSets)-1]
	}

	for _, currentJumpSet := range c.loopJumpSets {
		if currentJumpSet.label == label {
			return currentJumpSet
		}
	}

	c.addFailure(
		fmt.Sprintf("label $%s does not exist or is not attached to an enclosing loop", label),
		location,
	)
	return nil
}

func (c *BytecodeCompiler) addLoopJumpTo(jumpSet *bytecodeLoopJumpSet, typ bytecodeLoopJumpInfoType, offset int) {
	jumpSet.loopJumps = append(
		jumpSet.loopJumps,
		&bytecodeLoopJumpInfo{
			typ:    typ,
			offset: offset,
		},
	)
}

func (c *BytecodeCompiler) addLoopJump(label string, typ bytecodeLoopJumpInfoType, offset int, location *position.Location) {
	jumpSet := c.findLoopJumpSet(label, location)
	if jumpSet == nil {
		return
	}

	c.addLoopJumpTo(jumpSet, typ, offset)
}

func (c *BytecodeCompiler) compilePublicConstantNode(node *ast.PublicConstantNode) {
	c.emitGetConst(value.ToSymbol(node.Value), node.Location())
}

func (c *BytecodeCompiler) compilePrivateConstantNode(node *ast.PrivateConstantNode) {
	c.emitGetConst(value.ToSymbol(node.Value), node.Location())
}

func (c *BytecodeCompiler) nodeIsCompilable(node ast.Node) bool {
	switch node := node.(type) {
	case nil, *ast.AliasDeclarationNode, *ast.IncludeExpressionNode,
		*ast.EmptyStatementNode, *ast.MethodDefinitionNode, *ast.UsingExpressionNode,
		*ast.ConstantDeclarationNode, *ast.TypeDefinitionNode, *ast.GenericTypeDefinitionNode,
		*ast.MethodSignatureDefinitionNode, *ast.ImplementExpressionNode,
		*ast.StructDeclarationNode, *ast.GenericReceiverlessMethodCallNode,
		*ast.ReceiverlessMethodCallNode, *ast.AttrDeclarationNode,
		*ast.SetterDeclarationNode, *ast.GetterDeclarationNode, *ast.InitDefinitionNode,
		*ast.InstanceVariableDeclarationNode, *ast.InstanceValueDeclarationNode, *ast.MacroDefinitionNode,
		*ast.ReceiverlessMacroCallNode, *ast.MacroCallNode, *ast.ScopedMacroCallNode,
		*ast.ImportStatementNode:
		return false
	case *ast.ExpressionStatementNode:
		return c.nodeIsCompilable(node.Expression)
	case *ast.InterfaceDeclarationNode:
		return c.interfaceIsCompilable(node)
	case *ast.ClassDeclarationNode:
		return c.classIsCompilable(node)
	case *ast.ModuleDeclarationNode:
		return c.moduleIsCompilable(node)
	case *ast.MixinDeclarationNode:
		return c.mixinIsCompilable(node)
	case *ast.SingletonBlockExpressionNode:
		return c.singletonBlockIsCompilable(node)
	default:
		return true
	}
}

type expressionResult uint8

const (
	expressionCompiled              expressionResult = iota // expression has been compiled and can be popped
	expressionIgnored                                       // expression was ignored
	expressionCompiledWithoutResult                         // expression has been successfully compiled but should not be popped
)

func (c *BytecodeCompiler) compileNodeWithoutResult(node ast.Node) {
	if c.compileNode(node, true) == expressionCompiled {
		c.emit(node.Location().EndPos.Line, bytecode.POP)
	}
}

func (c *BytecodeCompiler) compileNodeWithResult(node ast.Node) {
	switch c.compileNode(node, false) {
	case expressionCompiledWithoutResult, expressionIgnored:
		c.emit(node.Location().EndPos.Line, bytecode.NIL)
	}
}

func (c *BytecodeCompiler) mustCompileNode(node ast.Node, valueIsIgnored bool) {
	if valueIsIgnored {
		c.compileNodeWithoutResult(node)
	} else {
		c.compileNodeWithResult(node)
	}
}

func (c *BytecodeCompiler) compileNode(node ast.Node, valueIsIgnored bool) expressionResult {
	switch node := node.(type) {
	case nil, *ast.AliasDeclarationNode, *ast.IncludeExpressionNode,
		*ast.EmptyStatementNode, *ast.MethodDefinitionNode, *ast.UsingExpressionNode,
		*ast.ConstantDeclarationNode, *ast.TypeDefinitionNode, *ast.GenericTypeDefinitionNode,
		*ast.MethodSignatureDefinitionNode, *ast.ImplementExpressionNode,
		*ast.StructDeclarationNode, *ast.GenericReceiverlessMethodCallNode,
		*ast.ReceiverlessMethodCallNode, *ast.AttrDeclarationNode,
		*ast.SetterDeclarationNode, *ast.GetterDeclarationNode, *ast.InitDefinitionNode,
		*ast.InstanceVariableDeclarationNode, *ast.InstanceValueDeclarationNode, *ast.MacroDefinitionNode,
		*ast.ReceiverlessMacroCallNode, *ast.MacroCallNode, *ast.ScopedMacroCallNode,
		*ast.ImportStatementNode:
		return expressionIgnored
	case *ast.ProgramNode:
		return c.compileStatements(node.Body, node.Location(), valueIsIgnored)
	case *ast.ExtendWhereBlockExpressionNode:
		c.compileStatements(node.Body, node.Location(), false)
	case *ast.ExpressionStatementNode:
		return c.compileNode(node.Expression, valueIsIgnored)
	case *ast.LabeledExpressionNode:
		return c.compileLabeledExpressionNode(node, valueIsIgnored)
	case *ast.UndefinedLiteralNode:
		c.emit(node.Location().StartPos.Line, bytecode.UNDEFINED)
	case *ast.TypeExpressionNode, *ast.PatternExpressionNode:
		c.emit(node.Location().StartPos.Line, bytecode.NIL)
	case *ast.PublicConstantNode:
		c.compilePublicConstantNode(node)
	case *ast.PrivateConstantNode:
		c.compilePrivateConstantNode(node)
	case *ast.GenericConstantNode:
		return c.compileNode(node.Constant, valueIsIgnored)
	case *ast.SelfLiteralNode:
		c.emit(node.Location().StartPos.Line, bytecode.SELF)
	case *ast.AssignmentExpressionNode:
		return c.compileAssignmentExpressionNode(node, valueIsIgnored)
	case *ast.InterfaceDeclarationNode:
		return c.compileInterfaceDeclarationNode(node)
	case *ast.ClassDeclarationNode:
		return c.compileClassDeclarationNode(node)
	case *ast.ModuleDeclarationNode:
		return c.compileModuleDeclarationNode(node)
	case *ast.MixinDeclarationNode:
		return c.compileMixinDeclarationNode(node)
	case *ast.SingletonBlockExpressionNode:
		return c.compileSingletonBlockExpressionNode(node)
	case *ast.GoExpressionNode:
		c.compileGoExpressionNode(node)
	case *ast.ClosureLiteralNode:
		c.compileClosureLiteralNode(node)
	case *ast.MatchExpressionNode:
		c.compileMatchExpressionNode(node)
	case *ast.SwitchExpressionNode:
		return c.compileSwitchExpressionNode(node, valueIsIgnored)
	case *ast.SelectExpressionNode:
		return c.compileSelectExpressionNode(node, valueIsIgnored)
	case *ast.SubscriptExpressionNode:
		c.compileSubscriptExpressionNode(node)
	case *ast.NilSafeSubscriptExpressionNode:
		return c.compileNilSafeSubscriptExpressionNode(node)
	case *ast.AttributeAccessNode:
		c.compileAttributeAccessNode(node)
	case *ast.ConstructorCallNode:
		c.compileConstructorCallNode(node)
	case *ast.GenericConstructorCallNode:
		c.compileGenericConstructorCallNode(node)
	case *ast.MethodCallNode:
		c.compileMethodCallNode(node)
	case *ast.GenericMethodCallNode:
		c.compileGenericMethodCallNode(node)
	case *ast.CallNode:
		c.compileCallNode(node)
	case *ast.ReturnExpressionNode:
		c.compileReturnExpressionNode(node)
		return expressionCompiledWithoutResult
	case *ast.AwaitExpressionNode:
		c.compileAwaitExpressionNode(node)
	case *ast.YieldExpressionNode:
		c.compileYieldExpressionNode(node)
		return expressionCompiledWithoutResult
	case *ast.VariablePatternDeclarationNode:
		c.compileVariablePatternDeclarationNode(node)
	case *ast.VariableDeclarationNode:
		return c.compileVariableDeclarationNode(node, valueIsIgnored)
	case *ast.ValuePatternDeclarationNode:
		c.compileValuePatternDeclarationNode(node)
	case *ast.ValueDeclarationNode:
		return c.compileValueDeclarationNode(node, valueIsIgnored)
	case *ast.PublicIdentifierNode:
		c.compileLocalVariableAccess(node.Value, node.Location())
	case *ast.PrivateIdentifierNode:
		c.compileLocalVariableAccess(node.Value, node.Location())
	case *ast.PublicInstanceVariableNode:
		c.compileInstanceVariableAccess(node.Value, node.Location())
	case *ast.BinaryExpressionNode:
		c.compileBinaryExpressionNode(node)
	case *ast.LogicalExpressionNode:
		return c.compileLogicalExpressionNode(node, valueIsIgnored)
	case *ast.UnaryExpressionNode:
		c.compileUnaryExpressionNode(node)
	case *ast.BoxOfExpressionNode:
		c.compileBoxOfExpressionNode(node)
	case *ast.RangeLiteralNode:
		c.compileRangeLiteralNode(node)
	case *ast.HashSetLiteralNode:
		c.compileHashSetLiteralNode(node)
	case *ast.HashMapLiteralNode:
		c.compileHashMapLiteralNode(node)
	case *ast.HashRecordLiteralNode:
		c.compileHashRecordLiteralNode(node)
	case *ast.ArrayTupleLiteralNode:
		c.compileArrayTupleLiteralNode(node)
	case *ast.WordArrayTupleLiteralNode:
		c.compileWordArrayTupleLiteralNode(node)
	case *ast.SymbolArrayTupleLiteralNode:
		c.compileSymbolArrayTupleLiteralNode(node)
	case *ast.BinArrayTupleLiteralNode:
		c.compileBinArrayTupleLiteralNode(node)
	case *ast.HexArrayTupleLiteralNode:
		c.compileHexArrayTupleLiteralNode(node)
	case *ast.ArrayListLiteralNode:
		c.compileArrayListLiteralNode(node)
	case *ast.WordArrayListLiteralNode:
		c.compileWordArrayListLiteralNode(node)
	case *ast.SymbolArrayListLiteralNode:
		c.compileSymbolArrayListLiteralNode(node)
	case *ast.BinArrayListLiteralNode:
		c.compileBinArrayListLiteralNode(node)
	case *ast.HexArrayListLiteralNode:
		c.compileHexArrayListLiteralNode(node)
	case *ast.WordHashSetLiteralNode:
		c.compileWordHashSetLiteralNode(node)
	case *ast.SymbolHashSetLiteralNode:
		c.compileSymbolHashSetLiteralNode(node)
	case *ast.BinHashSetLiteralNode:
		c.compileBinHashSetLiteralNode(node)
	case *ast.HexHashSetLiteralNode:
		c.compileHexHashSetLiteralNode(node)
	case *ast.UninterpolatedRegexLiteralNode:
		c.compileUninterpolatedRegexLiteralNode(node)
	case *ast.InterpolatedRegexLiteralNode:
		c.compileInterpolatedRegexLiteralNode(node)
	case *ast.RawStringLiteralNode:
		c.emitValue(value.Ref(value.String(node.Value)), node.Location())
	case *ast.DoubleQuotedStringLiteralNode:
		c.emitValue(value.Ref(value.String(node.Value)), node.Location())
	case *ast.InterpolatedStringLiteralNode:
		c.compileInterpolatedStringLiteralNode(node)
	case *ast.InterpolatedSymbolLiteralNode:
		c.compileInterpolatedSymbolLiteralNode(node)
	case *ast.CharLiteralNode:
		c.emitValue(value.Char(node.Value).ToValue(), node.Location())
	case *ast.RawCharLiteralNode:
		c.emitValue(value.Char(node.Value).ToValue(), node.Location())
	case *ast.FalseLiteralNode:
		c.emit(node.Location().StartPos.Line, bytecode.FALSE)
	case *ast.TrueLiteralNode:
		c.emit(node.Location().StartPos.Line, bytecode.TRUE)
	case *ast.NilLiteralNode:
		c.emit(node.Location().StartPos.Line, bytecode.NIL)
	case *ast.BreakpointNode:
		c.compileBreakpointNode(node)
	case *ast.ThrowExpressionNode:
		c.compileThrowExpressionNode(node)
	case *ast.MustExpressionNode:
		c.compileMustExpressionNode(node)
	case *ast.DeferExpressionNode:
		return c.compileDeferExpressionNode(node, valueIsIgnored)
	case *ast.TryExpressionNode:
		return c.compileTryExpressionNode(node, valueIsIgnored)
	case *ast.AsExpressionNode:
		c.compileAsExpressionNode(node)
	case *ast.TypeofExpressionNode:
		return c.compileTypeofExpressionNode(node, valueIsIgnored)
	case *ast.DoExpressionNode:
		c.compileDoExpressionNode(node)
	case *ast.MacroBoundaryNode:
		c.compileMacroBoundaryNode(node)
	case *ast.MacroArgumentNode:
		c.compileNode(node.Expression, valueIsIgnored)
	case *ast.UnhygienicNode:
		c.compileUnhygienicExpressionNode(node, valueIsIgnored)
	case *ast.IfExpressionNode:
		return c.compileIfExpression(
			false,
			node.Condition,
			node.ThenBody,
			node.ElseBody,
			node.Location(),
			valueIsIgnored,
		)
	case *ast.UnlessExpressionNode:
		return c.compileIfExpression(
			true,
			node.Condition,
			node.ThenBody,
			node.ElseBody,
			node.Location(),
			valueIsIgnored,
		)
	case *ast.ModifierIfElseNode:
		return c.compileModifierIfExpression(
			false,
			node.Condition,
			node.ThenExpression,
			node.ElseExpression,
			node.Location(),
			valueIsIgnored,
		)
	case *ast.ModifierNode:
		return c.compileModifierExpressionNode("", node, valueIsIgnored)
	case *ast.BreakExpressionNode:
		c.compileBreakExpressionNode(node)
	case *ast.ContinueExpressionNode:
		c.compileContinueExpressionNode(node)
	case *ast.LoopExpressionNode:
		c.compileLoopExpressionNode("", node.ThenBody, node.Location())
	case *ast.WhileExpressionNode:
		c.compileWhileExpressionNode("", node)
	case *ast.UntilExpressionNode:
		c.compileUntilExpressionNode("", node)
	case *ast.NumericForExpressionNode:
		c.compileNumericForExpressionNode("", node)
	case *ast.ForInExpressionNode:
		c.compileForInExpressionNode("", node)
	case *ast.ModifierForInNode:
		c.compileModifierForInNode("", node)
	case *ast.PostfixExpressionNode:
		return c.compilePostfixExpressionNode(node, valueIsIgnored)
	case *ast.SimpleSymbolLiteralNode:
		c.emitValue(value.ToSymbol(node.Content).ToValue(), node.Location())
	case *ast.IntLiteralNode:
		c.compileIntLiteralNode(node)
	case *ast.Int8LiteralNode:
		i, err := value.StrictParseInt(node.Value, 0, 8)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Int8(i).ToValue(), node.Location())
	case *ast.Int16LiteralNode:
		i, err := value.StrictParseInt(node.Value, 0, 16)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Int16(i).ToValue(), node.Location())
	case *ast.Int32LiteralNode:
		i, err := value.StrictParseInt(node.Value, 0, 32)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Int32(i).ToValue(), node.Location())
	case *ast.Int64LiteralNode:
		i, err := value.StrictParseInt(node.Value, 0, 64)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Int64(i).ToValue(), node.Location())
	case *ast.UInt8LiteralNode:
		i, err := value.StrictParseUint(node.Value, 0, 8)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.UInt8(i).ToValue(), node.Location())
	case *ast.UInt16LiteralNode:
		i, err := value.StrictParseUint(node.Value, 0, 16)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.UInt16(i).ToValue(), node.Location())
	case *ast.UInt32LiteralNode:
		i, err := value.StrictParseUint(node.Value, 0, 32)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.UInt32(i).ToValue(), node.Location())
	case *ast.UIntLiteralNode:
		i, err := value.StrictParseUint(node.Value, 0, value.SmallIntBits)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.UInt(i).ToValue(), node.Location())
	case *ast.UInt64LiteralNode:
		i, err := value.StrictParseUint(node.Value, 0, 64)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.UInt64(i).ToValue(), node.Location())
	case *ast.FloatLiteralNode:
		f, err := strconv.ParseFloat(node.Value, value.SmallIntBits)
		if err != nil {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Float(f).ToValue(), node.Location())
	case *ast.BigFloatLiteralNode:
		f, err := value.ParseBigFloat(node.Value)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Ref(f), node.Location())
	case *ast.Float64LiteralNode:
		f, err := strconv.ParseFloat(node.Value, 64)
		if err != nil {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Float64(f).ToValue(), node.Location())
	case *ast.Float32LiteralNode:
		f, err := strconv.ParseFloat(node.Value, 32)
		if err != nil {
			c.addFailure(err.Error(), node.Location())
			return expressionCompiled
		}
		c.emitValue(value.Float32(f).ToValue(), node.Location())
	case *ast.QuoteExpressionNode:
		c.compileQuoteExpressionNode(node)
	case *ast.UnquoteNode:
		c.compileUnquoteNode(node)
	default:
		c.addFailure(
			fmt.Sprintf("compilation of this node has not been implemented: %T", node),
			node.Location(),
		)
	}

	return expressionCompiled
}

func (c *BytecodeCompiler) compileBreakpointNode(node *ast.BreakpointNode) {
	context := c.createBreakpointContext(node.TypecheckerContext, node.Location())

	c.emitValue(context.ToValue(), node.Location())
	c.emit(node.Location().StartPos.Line, bytecode.BREAKPOINT)
}

func (c *BytecodeCompiler) compileUnquoteNode(node *ast.UnquoteNode) {
	exprType := c.typeOf(node.Expression)
	c.compileNodeWithResult(node.Expression)
	var methodName value.Symbol

	switch node.Kind {
	case ast.UNQUOTE_EXPRESSION_KIND:
		methodName = value.S(symbol.L_to_ast_expr_node)
	case ast.UNQUOTE_CONSTANT_KIND:
		methodName = value.S(symbol.L_to_ast_const_node)
	case ast.UNQUOTE_COMPLEX_CONSTANT_KIND:
		methodName = value.S(symbol.L_to_ast_complex_const_node)
	case ast.UNQUOTE_PATTERN_KIND:
		methodName = value.S(symbol.L_to_ast_pattern_node)
	case ast.UNQUOTE_PATTERN_EXPRESSION_KIND:
		methodName = value.S(symbol.L_to_ast_pattern_expr_node)
	case ast.UNQUOTE_TYPE_KIND:
		methodName = value.S(symbol.L_to_ast_type_node)
	case ast.UNQUOTE_IDENTIFIER_KIND:
		methodName = value.S(symbol.L_to_ast_ident_node)
	case ast.UNQUOTE_INSTANCE_VARIABLE_KIND:
		methodName = value.S(symbol.L_to_ast_ivar_node)
	default:
		panic(fmt.Sprintf("invalid unquote kind %d", node.Kind))
	}

	c.compileCallMethod(
		exprType,
		methodName,
		0,
		node.Location(),
		false,
	)
}

func (c *BytecodeCompiler) compileQuoteExpressionNode(node *ast.QuoteExpressionNode) {
	location := node.Location()

	var newNode ast.ExpressionNode
	if expr := node.SingleExpression(); expr != nil {
		newNode = expr
	} else {
		newNode = ast.NewDoExpressionNode(location, node.Body, nil, nil)
	}

	c.emitGetConst(value.ToSymbol("Std::Kernel"), location)
	c.emitValue(value.Ref(newNode), location)

	// ArrayTuple base
	c.emit(location.StartPos.Line, bytecode.UNDEFINED)

	var unquoteCount int
	ast.Traverse(
		node,
		func(node, parent ast.Node) ast.TraverseOption {
			switch node := node.(type) {
			case *ast.UnquoteNode:
				unquoteCount++
				c.compileNodeWithResult(node)

				return ast.TraverseSkip
			}

			return ast.TraverseContinue
		},
		nil,
	)

	if unquoteCount != 0 {
		c.emitNewArrayTuple(unquoteCount, location)
	}

	c.compileCallMethod(
		c.checker.Std(symbol.C_Kernel),
		value.S(symbol.S_splice),
		2,
		node.Location(),
		false,
	)
}

func (c *BytecodeCompiler) compileTypeofExpressionNode(node *ast.TypeofExpressionNode, valueIsIgnored bool) expressionResult {
	return c.compileNode(node.Value, valueIsIgnored)
}

func (c *BytecodeCompiler) compileTryExpressionNode(node *ast.TryExpressionNode, valueIsIgnored bool) expressionResult {
	return c.compileNode(node.Value, valueIsIgnored)
}

func (c *BytecodeCompiler) compileMustExpressionNode(node *ast.MustExpressionNode) {
	location := node.Location()
	c.compileNodeWithResult(node.Value)
	c.emit(location.StartPos.Line, bytecode.MUST)
}

func (c *BytecodeCompiler) compileDeferExpressionNode(node *ast.DeferExpressionNode, valueIsIgnored bool) expressionResult {
	loc := node.Location()
	c.compileLocalVariableAccess(deferStackVarName, loc)

	closureCompiler := NewBytecodeCompiler("<defer>", methodBytecodeCompilerMode, loc, c.checker, c.globalData)
	closureCompiler.parent = c
	closureCompiler.Errors = c.Errors
	closureCompiler.hasDefer = node.HasDefer
	closureCompiler.compileFunction(
		loc,
		nil,
		func() {
			closureCompiler.compileNode(node.Expression, true)
		},
	)

	result := closureCompiler.bytecode
	c.emitValue(value.Ref(result), loc)
	c.emitClosure(false, closureCompiler.upvalues, loc)

	c.emit(loc.StartPos.Line, bytecode.APPEND)
	c.emit(loc.StartPos.Line, bytecode.POP)
	if valueIsIgnored {
		return expressionCompiledWithoutResult
	}

	c.emit(loc.StartPos.Line, bytecode.NIL)
	return expressionCompiled
}

func (c *BytecodeCompiler) compileAsExpressionNode(node *ast.AsExpressionNode) {
	location := node.Location()
	c.compileNode(node.Value, false)
	c.compileNode(node.RuntimeType, false)
	c.emit(location.StartPos.Line, bytecode.AS)
}

func (c *BytecodeCompiler) compileThrowExpressionNode(node *ast.ThrowExpressionNode) {
	location := node.Location()
	if node.Value != nil {
		c.compileNode(node.Value, false)
	} else {
		c.emitValue(value.Ref(value.NewError(value.ErrorClass, "error")), location)
	}

	c.emit(location.StartPos.Line, bytecode.THROW)
}

func (c *BytecodeCompiler) isNestedInFinally() bool {
	for _, scope := range c.scopes {
		if scope.typ == doFinallyBytecodeScopeType {
			return true
		}
	}

	return false
}

func (c *BytecodeCompiler) registerCatch(from, to, jumpAddress int, finally bool) {
	doCatchEntry := vm.NewCatchEntry(
		from,
		to,
		jumpAddress,
		finally,
	)
	c.bytecode.CatchEntries = append(
		c.bytecode.CatchEntries,
		doCatchEntry,
	)
}

func (c *BytecodeCompiler) CompileConstantDeclaration(node *ast.ConstantDeclarationNode, namespace types.Namespace, constName symbol.Symbol) {
	location := node.Location()
	switch n := namespace.(type) {
	case *types.SingletonClass:
		namespaceName := value.ToSymbol(n.AttachedObject.Name())
		c.emitGetConst(namespaceName, node.Constant.Location())
		c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)
	default:
		namespaceName := value.ToSymbol(n.Name())
		c.emitGetConst(namespaceName, node.Constant.Location())
	}
	c.emitValue(value.S(constName).ToValue(), location)
	c.compileNode(node.Initialiser, false)
	c.emit(location.StartPos.Line, bytecode.DEF_CONST)
}

func (c *BytecodeCompiler) compileDoExpressionNode(node *ast.DoExpressionNode) {
	c.compileDoStatements(
		node.Body,
		node.Catches,
		node.Finally,
		node.Location(),
	)
}

func (c *BytecodeCompiler) compileDoStatements(body []ast.StatementNode, catches []*ast.CatchNode, finally []ast.StatementNode, location *position.Location) {
	var finallyFn func(bool)
	if len(finally) > 0 {
		finallyFn = func(valueIsIgnored bool) {
			c.compileStatements(finally, location, valueIsIgnored)
		}
	}
	c.compileDo(
		func() {
			c.compileStatementsWithResult(body, location)
		},
		catches,
		finallyFn,
		location,
	)
}

func (c *BytecodeCompiler) compileDo(body func(), catches []*ast.CatchNode, finally func(valueIsIgnored bool), location *position.Location) {
	doStartOffset := c.nextInstructionOffset()

	var scopeType bytecodeScopeType
	if finally != nil {
		scopeType = doFinallyBytecodeScopeType
	} else {
		scopeType = defaultBytecodeScopeType
	}

	c.enterScope("", scopeType)
	body()
	c.leaveScope(location.EndPos.Line)

	doEndOffset := c.nextInstructionOffset()

	if finally != nil {
		c.enterScope("", defaultBytecodeScopeType)
		// pop the return value of finally leaving the return value of do
		finally(true)
		c.leaveScope(location.EndPos.Line)
	}

	if len(catches) <= 0 && finally == nil {
		return
	}

	jumpOverCatchOffset := c.emitJump(location.StartPos.Line, bytecode.JUMP)

	var jumpsToEndOfCatch []int
	catchStartOffset := c.nextInstructionOffset()

	c.registerCatch(doStartOffset, doEndOffset, catchStartOffset, false)

	for _, catchNode := range catches {
		c.enterScope("", defaultBytecodeScopeType)

		location := catchNode.Location()

		if catchNode.StackTraceVar != nil {
			c.emit(location.EndPos.Line, bytecode.DUP_SECOND)
			stackTraceVarName := identifierToName(catchNode.StackTraceVar)
			stackTraceVar := c.defineLocal(stackTraceVarName, location)
			if stackTraceVar != nil {
				c.emitSetLocalPop(location.StartPos.Line, stackTraceVar.index)
			}
		}

		c.pattern(catchNode.Pattern, types.Any{})
		jumpOverCatchBody := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS)

		c.compileStatementsWithResult(catchNode.Body, catchNode.Location())

		if finally == nil {
			// pop the thrown value and the stack trace, leaving the return value of the catch
			c.emit(location.EndPos.Line, bytecode.POP_2_SKIP_ONE)
		}
		jump := c.emitJump(location.EndPos.Line, bytecode.JUMP)
		jumpsToEndOfCatch = append(jumpsToEndOfCatch, jump)

		c.leaveScope(location.EndPos.Line)

		c.patchJump(jumpOverCatchBody, location)
	}

	if finally != nil {
		c.emit(location.EndPos.Line, bytecode.TRUE)
	} else {
		c.emit(location.EndPos.Line, bytecode.RETHROW)
	}

	var jumpOverFalseOffset int
	if finally != nil {
		jumpOverFalseOffset = c.emitJump(location.EndPos.Line, bytecode.JUMP)
	}
	for _, jump := range jumpsToEndOfCatch {
		c.patchJump(jump, location)
	}
	if finally != nil {
		c.enterScope("", defaultBytecodeScopeType)

		c.emit(location.EndPos.Line, bytecode.FALSE) // entry point for executing finally after catch
		c.patchJump(jumpOverFalseOffset, location)

		jumpOverReturnBreakOrContinueEntryOffset := c.emitJump(location.EndPos.Line, bytecode.JUMP)
		finallyEntryOffset := c.nextInstructionOffset()
		c.registerCatch(doStartOffset, doEndOffset, finallyEntryOffset, true)
		// entry point for return when executing finally
		c.emit(location.EndPos.Line, bytecode.NIL)

		jumpOverBreakOrContinueEntryOffset := c.emitJump(location.EndPos.Line, bytecode.JUMP)
		// entry point for break or continue when executing finally
		c.emit(location.EndPos.Line, bytecode.UNDEFINED)

		c.patchJump(jumpOverBreakOrContinueEntryOffset, location)
		c.patchJump(jumpOverReturnBreakOrContinueEntryOffset, location)

		finally(false)

		c.emit(location.EndPos.Line, bytecode.SWAP)
		jumpOverFinallyBreakOrContinueOffset := c.emitJump(location.EndPos.Line, bytecode.JUMP_UNLESS_UNP)
		c.emit(location.EndPos.Line, bytecode.POP_2)
		c.emit(location.EndPos.Line, bytecode.JUMP_TO_FINALLY)
		c.patchJump(jumpOverFinallyBreakOrContinueOffset, location)

		jumpToRethrowOffset := c.emitJump(location.EndPos.Line, bytecode.JUMP_IF_NP)
		jumpToFinallyReturnOffset := c.emitJump(location.EndPos.Line, bytecode.JUMP_IF_NIL_NP)
		// FALSE
		c.emit(location.EndPos.Line, bytecode.POP_2)          // pop the flag and return value of finally
		c.emit(location.EndPos.Line, bytecode.POP_2_SKIP_ONE) // pop the thrown value and the stack trace leaving the return value of catch
		jumpToEndOffset := c.emitJump(location.EndPos.Line, bytecode.JUMP)

		c.patchJump(jumpToFinallyReturnOffset, location)
		// return with finally
		c.emit(location.EndPos.Line, bytecode.POP_2) // pop the flag and return value of finally
		c.emit(location.EndPos.Line, bytecode.RETURN_FINALLY)

		c.patchJump(jumpToRethrowOffset, location)
		// pop the flag and the return value of finally
		c.emit(location.EndPos.Line, bytecode.POP_2)
		c.emit(location.EndPos.Line, bytecode.RETHROW)

		c.patchJump(jumpToEndOffset, location)

		c.leaveScope(location.EndPos.Line)
	}

	c.patchJump(jumpOverCatchOffset, location)
}

func (c *BytecodeCompiler) compileMacroBoundaryNode(node *ast.MacroBoundaryNode) {
	location := node.Location()

	c.enterScope("", macroBoundaryBytecodeScopeType)
	c.compileStatementsWithResult(node.Body, location)
	c.leaveScope(location.EndPos.Line)
}

func (c *BytecodeCompiler) compileUnhygienicExpressionNode(node *ast.UnhygienicNode, valueIsIgnored bool) {
	prevUnhygienic := c.unhygienic
	c.unhygienic = true

	c.compileNode(node.Node, valueIsIgnored)

	c.unhygienic = prevUnhygienic
}

func (c *BytecodeCompiler) compileUnhygienicPatternNode(node *ast.UnhygienicNode, valType types.Type) {
	prevUnhygienic := c.unhygienic
	c.unhygienic = true

	c.pattern(node.Node.(ast.PatternNode), valType)

	c.unhygienic = prevUnhygienic
}

// Count `finally` blocks we are currently nested in under
// the nearest enclosing loop or
// under the loop with the specified label.
func (c *BytecodeCompiler) countFinallyInLoop(label string) int {
	var finallyCount int
	for i := range c.scopes {
		scope := c.scopes[len(c.scopes)-i-1]
		if scope.typ == doFinallyBytecodeScopeType {
			finallyCount++
		}
		if label == "" {
			if scope.typ == loopBytecodeScopeType {
				break
			}
			continue
		}

		if scope.label == label {
			break
		}
	}

	return finallyCount
}

func (c *BytecodeCompiler) leaveScopeOnBreak(line int, label string) {
	for i := range c.scopes {
		scope := c.scopes[len(c.scopes)-i-1]
		c.closeUpvaluesInScope(line, scope)

		if label == "" {
			if scope.typ == loopBytecodeScopeType {
				break
			}
			continue
		}

		if scope.label == label {
			break
		}
	}
}

func (c *BytecodeCompiler) compileBreakExpressionNode(node *ast.BreakExpressionNode) {
	location := node.Location()
	if node.Value == nil {
		c.emit(location.StartPos.Line, bytecode.NIL)
	} else {
		c.compileNode(node.Value, false)
	}

	labelName := identifierToName(node.Label)
	finallyCount := c.countFinallyInLoop(labelName)
	if finallyCount <= 0 {
		c.leaveScopeOnBreak(location.StartPos.Line, labelName)

		breakJumpOffset := c.emitJump(location.StartPos.Line, bytecode.JUMP)
		c.addLoopJump(labelName, bytecodeBreakLoopJump, breakJumpOffset, location)
		return
	}

	jumpOffsetId := c.emitLoadValue(value.Undefined, location)
	c.offsetValueIds = append(c.offsetValueIds, jumpOffsetId)
	c.addLoopJump(labelName, bytecodeBreakFinallyLoopJump, jumpOffsetId, location)

	c.emitValue(value.SmallInt(finallyCount).ToValue(), location)
	c.emit(location.StartPos.Line, bytecode.JUMP_TO_FINALLY)
}

func (c *BytecodeCompiler) leaveScopeOnContinue(line int, label string) {
	if label == "" {
		for i := range c.scopes {
			scope := c.scopes[len(c.scopes)-i-1]
			if scope.typ == loopBytecodeScopeType {
				break
			}
			c.closeUpvaluesInScope(line, scope)
		}
		return
	}

	for i := range c.scopes {
		scope := c.scopes[len(c.scopes)-i-1]
		if scope.label == label {
			break
		}
		c.closeUpvaluesInScope(line, scope)
	}
}

func (c *BytecodeCompiler) compileContinueExpressionNode(node *ast.ContinueExpressionNode) {
	location := node.Location()

	labelName := identifierToName(node.Label)
	loop := c.findLoopJumpSet(labelName, location)
	if loop == nil {
		return
	}

	if !loop.returnsValueFromLastIteration {
		if node.Value != nil {
			c.compileNode(node.Value, false)
			c.emit(location.StartPos.Line, bytecode.POP)
		}
	} else {
		if node.Value == nil {
			c.emit(location.StartPos.Line, bytecode.NIL)
		} else {
			c.compileNode(node.Value, false)
		}
	}

	finallyCount := c.countFinallyInLoop(labelName)
	if finallyCount <= 0 {
		c.leaveScopeOnContinue(location.StartPos.Line, labelName)

		continueJumpOffset := c.emitJump(location.StartPos.Line, bytecode.LOOP)
		c.addLoopJumpTo(loop, bytecodeContinueLoopJump, continueJumpOffset)
		return
	}

	jumpOffsetId := c.emitLoadValue(value.Undefined, location)
	c.offsetValueIds = append(c.offsetValueIds, jumpOffsetId)
	c.addLoopJump(labelName, bytecodeContinueFinallyLoopJump, jumpOffsetId, location)

	c.emitValue(value.SmallInt(finallyCount).ToValue(), location)
	c.emit(location.StartPos.Line, bytecode.JUMP_TO_FINALLY)
}

// Patch loop jump addresses for `break` and `continue` expressions.
func (c *BytecodeCompiler) patchLoopJumps(continueOffset int) {
	lastLoopJumpSet := c.loopJumpSets[len(c.loopJumpSets)-1]
	for _, loopJump := range lastLoopJumpSet.loopJumps {
		switch loopJump.typ {
		case bytecodeBreakFinallyLoopJump:
			c.bytecode.Values[loopJump.offset] = value.SmallInt(c.nextInstructionOffset()).ToValue()
		case bytecodeContinueFinallyLoopJump:
			c.bytecode.Values[loopJump.offset] = value.SmallInt(continueOffset).ToValue()
		case bytecodeBreakLoopJump:
			c.patchJump(loopJump.offset, loopJump.location)
		case bytecodeContinueLoopJump:
			target := continueOffset - loopJump.offset
			if target >= 0 {
				// jump forward
				// override the opcode to JUMP
				c.bytecode.Instructions[loopJump.offset-1] = byte(bytecode.JUMP)
				c.patchJumpWithTarget(target-2, loopJump.offset, loopJump.location)
			} else {
				// jump backward
				// override the opcode to LOOP
				c.bytecode.Instructions[loopJump.offset-1] = byte(bytecode.LOOP)
				c.patchJumpWithTarget((-target)+2, loopJump.offset, loopJump.location)
			}
		default:
			panic(fmt.Sprintf("invalid loop jump info: %#v", loopJump))
		}
	}
	c.loopJumpSets = c.loopJumpSets[:len(c.loopJumpSets)-1]
}

func (c *BytecodeCompiler) compileLoopExpressionNode(label string, body []ast.StatementNode, location *position.Location) {
	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, false)

	start := c.nextInstructionOffset()
	c.enterScope("", defaultBytecodeScopeType)
	if c.compileStatementsOk(body) {
		c.emit(location.EndPos.Line, bytecode.POP)
	}
	c.leaveScope(location.EndPos.Line)
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	c.emitLoop(location, start)

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(start)
}

func (c *BytecodeCompiler) compileWhileExpressionNode(label string, node *ast.WhileExpressionNode) {
	location := node.Location()

	if result := c.resolve(node.Condition); !result.IsUndefined() {
		if value.Falsy(result) {
			// the loop won't run at all
			// it can be optimised into a simple NIL operation
			c.emit(location.StartPos.Line, bytecode.NIL)
			return
		}

		// the loop is endless
		c.compileLoopExpressionNode(label, node.ThenBody, location)
		return
	}

	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, true)

	c.emit(location.StartPos.Line, bytecode.NIL)
	// loop start
	start := c.nextInstructionOffset()
	var loopBodyOffset int

	if optimisedJumpOp, optimisedCond := c.optimiseCondition(bytecode.JUMP_UNLESS, node.Condition, location); optimisedCond != nil {
		optimisedCond()
		loopBodyOffset = c.emitJump(location.StartPos.Line, optimisedJumpOp)
	} else {
		// loop condition eg. `i < 5`
		c.compileNodeWithResult(node.Condition)
		// jump past the loop if the condition is falsy
		loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS)
	}
	// pop the return value of the last iteration
	c.emit(location.StartPos.Line, bytecode.POP)

	// loop body
	c.compileStatementsWithResult(node.ThenBody, location)

	c.closeUpvaluesInCurrentScope(location.EndPos.Line)
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	// jump to loop condition
	c.emitLoop(location, start)

	// after loop
	c.patchJump(loopBodyOffset, location)

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(start)
}

func (c *BytecodeCompiler) modifierWhileExpression(label string, node *ast.ModifierNode) {
	location := node.Location()

	body := node.Left
	condition := node.Right

	var conditionIsStaticFalsy bool

	if result := c.resolve(condition); !result.IsUndefined() {
		if value.Truthy(result) {
			// the loop is endless
			c.compileLoopExpressionNode(label, ast.ExpressionToStatements(body), location)
			return
		}

		// the loop will only iterate once
		conditionIsStaticFalsy = true
	}

	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, true)

	// loop start
	start := c.nextInstructionOffset()
	c.enterScope("", defaultBytecodeScopeType)
	var loopBodyOffset int

	// loop body
	c.compileNodeWithResult(body)
	// continue
	continueOffset := c.nextInstructionOffset()
	if conditionIsStaticFalsy {
		// the loop has a static falsy condition
		// it will only finish one iteration
		c.leaveScope(location.EndPos.Line)
		c.patchLoopJumps(continueOffset)
		return
	}

	if optimisedJumpOp, optimisedCond := c.optimiseCondition(bytecode.JUMP_UNLESS, condition, location); optimisedCond != nil {
		optimisedCond()
		loopBodyOffset = c.emitJump(location.StartPos.Line, optimisedJumpOp)
	} else {
		// loop condition eg. `i < 5`
		c.compileNodeWithResult(condition)
		// jump past the loop if the condition is falsy
		loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS)
	}
	// pop the return value of the last iteration
	c.emit(location.StartPos.Line, bytecode.POP)

	c.leaveScope(location.EndPos.Line)
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	// jump to loop start
	c.emitLoop(location, start)

	// after loop
	c.patchJump(loopBodyOffset, location)

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(continueOffset)
}

func (c *BytecodeCompiler) modifierUntilExpression(label string, node *ast.ModifierNode) {
	location := node.Location()

	body := node.Left
	condition := node.Right

	var conditionIsStaticTruthy bool

	if result := c.resolve(condition); !result.IsUndefined() {
		if value.Falsy(result) {
			// the loop is endless
			c.compileLoopExpressionNode(label, ast.ExpressionToStatements(body), location)
			return
		}

		// the loop will only iterate once
		conditionIsStaticTruthy = true
	}

	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, true)

	// loop start
	start := c.nextInstructionOffset()
	c.enterScope("", defaultBytecodeScopeType)
	var loopBodyOffset int

	// loop body
	c.compileNodeWithResult(body)
	// continue
	continueOffset := c.nextInstructionOffset()
	if conditionIsStaticTruthy {
		// the loop has a static truthy condition
		// it will only finish one iteration
		c.leaveScope(location.EndPos.Line)
		c.patchLoopJumps(continueOffset)
		return
	}

	if optimisedJumpOp, optimisedCond := c.optimiseCondition(bytecode.JUMP_IF, condition, location); optimisedCond != nil {
		optimisedCond()
		loopBodyOffset = c.emitJump(location.StartPos.Line, optimisedJumpOp)
	} else {
		// loop condition eg. `i > 5`
		c.compileNodeWithResult(condition)
		// jump past the loop if the condition is truthy
		loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.JUMP_IF)
	}
	// pop the return value of the last iteration
	c.emit(location.StartPos.Line, bytecode.POP)

	c.leaveScope(location.EndPos.Line)

	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	// jump to loop start
	c.emitLoop(location, start)

	// after loop
	c.patchJump(loopBodyOffset, location)

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(continueOffset)
}

func (c *BytecodeCompiler) compileUntilExpressionNode(label string, node *ast.UntilExpressionNode) {
	location := node.Location()

	if result := c.resolve(node.Condition); !result.IsUndefined() {
		if value.Falsy(result) {
			// the loop is endless
			c.compileLoopExpressionNode(label, node.ThenBody, location)
			return
		}

		// the loop won't run at all
		// it can be optimised into a simple NIL operation
		c.emit(location.StartPos.Line, bytecode.NIL)
		return
	}

	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, true)

	c.emit(location.StartPos.Line, bytecode.NIL)
	// loop start
	start := c.nextInstructionOffset()
	c.enterScope("", defaultBytecodeScopeType)
	var loopBodyOffset int

	if optimisedJumpOp, optimisedCond := c.optimiseCondition(bytecode.JUMP_IF, node.Condition, location); optimisedCond != nil {
		optimisedCond()
		loopBodyOffset = c.emitJump(location.StartPos.Line, optimisedJumpOp)
	} else {
		// loop condition eg. `i > 5`
		c.compileNodeWithResult(node.Condition)
		// jump past the loop if the condition is truthy
		loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.JUMP_IF)
	}
	// pop the return value of the last iteration
	c.emit(location.StartPos.Line, bytecode.POP)

	// loop body
	c.compileStatementsWithResult(node.ThenBody, location)

	c.leaveScope(location.EndPos.Line)
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	// jump to loop condition
	c.emitLoop(location, start)

	// after loop
	c.patchJump(loopBodyOffset, location)

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(start)
}

// Compile a labeled expression eg. `$foo: println("bar")`
func (c *BytecodeCompiler) compileLabeledExpressionNode(node *ast.LabeledExpressionNode, valueIsIgnored bool) expressionResult {
	switch expr := node.Expression.(type) {
	case *ast.WhileExpressionNode:
		c.compileWhileExpressionNode(node.Label, expr)
	case *ast.UntilExpressionNode:
		c.compileUntilExpressionNode(node.Label, expr)
	case *ast.LoopExpressionNode:
		c.compileLoopExpressionNode(node.Label, expr.ThenBody, expr.Location())
	case *ast.NumericForExpressionNode:
		c.compileNumericForExpressionNode(node.Label, expr)
	case *ast.ForInExpressionNode:
		c.compileForInExpressionNode(node.Label, expr)
	case *ast.ModifierForInNode:
		c.compileModifierForInNode(node.Label, expr)
	case *ast.ModifierNode:
		return c.compileModifierExpressionNode(node.Label, expr, valueIsIgnored)
	default:
		return c.compileNode(node.Expression, valueIsIgnored)
	}

	return expressionCompiled
}

// Compile a for in loop eg. `for i in [1, 2] then println(i)`
func (c *BytecodeCompiler) compileForInExpressionNode(label string, node *ast.ForInExpressionNode) {
	c.compileForIn(
		label,
		node.Pattern,
		node.InExpression,
		func() {
			c.compileStatements(node.ThenBody, node.Location(), false)
		},
		node.Location(),
		false,
	)
}

// Compile a for in loop eg. `println(i) for i in [1, 2]`
func (c *BytecodeCompiler) compileModifierForInNode(label string, node *ast.ModifierForInNode) {
	c.compileForIn(
		label,
		node.Pattern,
		node.InExpression,
		func() {
			result := c.compileNode(node.ThenExpression, false)
			switch result {
			case expressionIgnored, expressionCompiledWithoutResult:
				c.emit(node.ThenExpression.Location().StartPos.Line, bytecode.NIL)
			}
		},
		node.Location(),
		false,
	)
}

func (c *BytecodeCompiler) compileForInAsNumericFor(
	label string,
	param ast.PatternNode,
	inExpression ast.ExpressionNode,
	then func(),
	location *position.Location,
	collectionLiteral bool,
) bool {
	var paramExpr ast.ExpressionNode
	var paramName string

paramSwitch:
	switch p := param.(type) {
	case *ast.PublicIdentifierNode:
		paramExpr = p
		paramName = p.Value
	case *ast.PrivateIdentifierNode:
		paramExpr = p
		paramName = p.Value
	case *ast.MacroArgumentNode:
		param = p.Expression.(ast.PatternNode)
		goto paramSwitch
	default:
		return false
	}

	switch in := inExpression.(type) {
	case *ast.RangeLiteralNode:
		return c.compileForInRangeLiteralAsNumericFor(label, in, then, paramExpr, paramName, collectionLiteral, location)
	case *ast.IntLiteralNode:
		return c.compileForInIntLiteralAsNumericFor(label, in, then, paramExpr, paramName, collectionLiteral, location)
	}

	inExpressionType := c.typeOf(inExpression)
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_Range)) {
		return c.compileForInRangeAsNumericFor(label, inExpression, then, paramExpr, paramName, collectionLiteral, location)
	}
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_Int)) {
		return c.compileForInIntAsNumericFor(label, inExpression, then, paramExpr, paramName, collectionLiteral, location)
	}

	return false
}

func (c *BytecodeCompiler) compileForInIntAsNumericFor(label string, inExpression ast.ExpressionNode, then func(), paramExpr ast.ExpressionNode, paramName string, collectionLiteral bool, location *position.Location) bool {
	c.enterScope("", defaultBytecodeScopeType)

	intVarName := symbol.ReservedIdentifierName(fmt.Sprintf("forInt%d", len(c.scopes)))

	c.compileNodeWithResult(inExpression)
	intVar := c.defineLocal(intVarName, location)

	c.emitSetLocalPop(location.StartPos.Line, intVar.index)

	init := ast.NewVariableDeclarationNode(
		paramExpr.Location(),
		"",
		ast.NewPublicIdentifierNode(paramExpr.Location(), paramName),
		nil,
		ast.NewIntLiteralNode(location, "0"),
	)
	increment := ast.NewPostfixExpressionNode(
		location,
		token.New(location, token.PLUS_PLUS),
		paramExpr,
	)

	cond := ast.NewBinaryExpressionNode(
		location,
		token.New(location, token.LESS),
		paramExpr,
		ast.NewPublicIdentifierNode(inExpression.Location(), intVarName),
	)

	c.compileNumericFor(
		label,
		init,
		cond,
		increment,
		then,
		collectionLiteral,
		location,
	)
	if !collectionLiteral {
		c.emit(location.EndPos.Line, bytecode.POP)
		c.emit(location.EndPos.Line, bytecode.NIL)
	}

	c.leaveScope(location.EndPos.Line)
	return true
}

func (c *BytecodeCompiler) compileForInRangeAsNumericFor(label string, inExpression ast.ExpressionNode, then func(), paramExpr ast.ExpressionNode, paramName string, collectionLiteral bool, location *position.Location) bool {
	inExpressionType := c.typeOf(inExpression).(*types.Generic)

	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_BeginlessClosedRange)) ||
		c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_BeginlessOpenRange)) {
		return false
	}

	c.enterScope("", defaultBytecodeScopeType)

	rangeVarName := symbol.ReservedIdentifierName(fmt.Sprintf("forRange%d", len(c.scopes)))
	rangeEndVarName := symbol.ReservedIdentifierName(fmt.Sprintf("forRangeEnd%d", len(c.scopes)))

	initVal := ast.NewMethodCallNode(
		location,
		ast.NewPublicIdentifierNode(inExpression.Location(), rangeVarName),
		token.New(location, token.DOT),
		ast.NewPublicIdentifierNode(inExpression.Location(), "start"),
		nil,
		nil,
	)
	rangeElementType := types.Normalise(inExpressionType.Get(0).Type)
	initVal.SetType(rangeElementType)

	var cmpOp token.Type
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_ClosedRange)) {
		cmpOp = token.LESS_EQUAL
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_EndlessClosedRange)) {
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_RightOpenRange)) {
		cmpOp = token.LESS
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_OpenRange)) {
		cmpOp = token.LESS
		initVal = ast.NewMethodCallNode(
			location,
			initVal,
			token.New(location, token.DOT),
			ast.NewPublicIdentifierNode(location, "++"),
			nil,
			nil,
		)
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_LeftOpenRange)) {
		cmpOp = token.LESS_EQUAL
		initVal = ast.NewMethodCallNode(
			location,
			initVal,
			token.New(location, token.DOT),
			ast.NewPublicIdentifierNode(location, "++"),
			nil,
			nil,
		)
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_EndlessOpenRange)) {
		initVal = ast.NewMethodCallNode(
			location,
			initVal,
			token.New(location, token.DOT),
			ast.NewPublicIdentifierNode(location, "++"),
			nil,
			nil,
		)
	}

	c.compileNodeWithResult(inExpression)
	rangeVar := c.defineLocal(rangeVarName, location)
	if cmpOp != token.ZERO_VALUE {
		c.emitSetLocalNoPop(location.StartPos.Line, rangeVar.index)

		c.compileCallMethod(
			c.typeOf(inExpression),
			value.ToSymbol("end"),
			0,
			location,
			false,
		)
		rangeEndVar := c.defineLocal(rangeEndVarName, location)
		c.emitSetLocalPop(location.StartPos.Line, rangeEndVar.index)
	} else {
		c.emitSetLocalPop(location.StartPos.Line, rangeVar.index)
	}

	init := ast.NewVariableDeclarationNode(
		paramExpr.Location(),
		"",
		ast.NewPublicIdentifierNode(paramExpr.Location(), paramName),
		nil,
		initVal,
	)
	increment := ast.NewPostfixExpressionNode(
		location,
		token.New(location, token.PLUS_PLUS),
		paramExpr,
	)
	var cond ast.ExpressionNode
	if cmpOp != token.ZERO_VALUE {
		cond = ast.NewBinaryExpressionNode(
			location,
			token.New(location, cmpOp),
			paramExpr,
			ast.NewPublicIdentifierNode(inExpression.Location(), rangeEndVarName),
		)
	}
	c.compileNumericFor(
		label,
		init,
		cond,
		increment,
		then,
		collectionLiteral,
		location,
	)
	if !collectionLiteral {
		c.emit(location.EndPos.Line, bytecode.POP)
		c.emit(location.EndPos.Line, bytecode.NIL)
	}

	c.leaveScope(location.EndPos.Line)
	return true
}

func (c *BytecodeCompiler) compileForInIntLiteralAsNumericFor(label string, inInt *ast.IntLiteralNode, then func(), paramExpr ast.ExpressionNode, paramName string, collectionLiteral bool, location *position.Location) bool {
	init := ast.NewVariableDeclarationNode(
		paramExpr.Location(),
		"",
		ast.NewPublicIdentifierNode(paramExpr.Location(), paramName),
		nil,
		ast.NewIntLiteralNode(paramExpr.Location(), "0"),
	)
	increment := ast.NewPostfixExpressionNode(
		paramExpr.Location(),
		token.New(paramExpr.Location(), token.PLUS_PLUS),
		paramExpr,
	)

	cond := ast.NewBinaryExpressionNode(
		inInt.Location(),
		token.New(inInt.Location(), token.LESS),
		paramExpr,
		inInt,
	)
	c.compileNumericFor(
		label,
		init,
		cond,
		increment,
		then,
		collectionLiteral,
		location,
	)
	if !collectionLiteral {
		c.emit(location.EndPos.Line, bytecode.POP)
		c.emit(location.EndPos.Line, bytecode.NIL)
	}

	return true
}

func (c *BytecodeCompiler) compileForInRangeLiteralAsNumericFor(label string, inRange *ast.RangeLiteralNode, then func(), paramExpr ast.ExpressionNode, paramName string, collectionLiteral bool, location *position.Location) bool {
	if inRange.Start == nil {
		return false
	}

	var op token.Type
	var initVal ast.ExpressionNode

	switch inRange.Op.Type {
	case token.CLOSED_RANGE_OP:
		op = token.LESS_EQUAL
		initVal = inRange.Start
	case token.RIGHT_OPEN_RANGE_OP:
		op = token.LESS
		initVal = inRange.Start
	case token.LEFT_OPEN_RANGE_OP:
		op = token.LESS_EQUAL
		initVal = ast.NewMethodCallNode(
			inRange.Location(),
			inRange.Start,
			token.New(inRange.Op.Location(), token.DOT),
			ast.NewPublicIdentifierNode(location, "++"),
			nil,
			nil,
		)
	case token.OPEN_RANGE_OP:
		op = token.LESS
		initVal = ast.NewMethodCallNode(
			inRange.Location(),
			inRange.Start,
			token.New(inRange.Op.Location(), token.DOT),
			ast.NewPublicIdentifierNode(location, "++"),
			nil,
			nil,
		)
	default:
		return false
	}

	init := ast.NewVariableDeclarationNode(
		paramExpr.Location(),
		"",
		ast.NewPublicIdentifierNode(paramExpr.Location(), paramName),
		nil,
		initVal,
	)
	increment := ast.NewPostfixExpressionNode(
		inRange.Op.Location(),
		token.New(inRange.Op.Location(), token.PLUS_PLUS),
		paramExpr,
	)

	var cond ast.ExpressionNode
	if inRange.End != nil {
		cond = ast.NewBinaryExpressionNode(
			inRange.End.Location(),
			token.New(inRange.Op.Location(), op),
			paramExpr,
			inRange.End,
		)
	}
	c.compileNumericFor(
		label,
		init,
		cond,
		increment,
		then,
		collectionLiteral,
		location,
	)
	if !collectionLiteral {
		c.emit(location.EndPos.Line, bytecode.POP)
		c.emit(location.EndPos.Line, bytecode.NIL)
	}

	return true
}

func (c *BytecodeCompiler) compileForIn(
	label string,
	param ast.PatternNode,
	inExpression ast.ExpressionNode,
	then func(),
	location *position.Location,
	collectionLiteral bool,
) {
	if c.compileForInAsNumericFor(label, param, inExpression, then, location, collectionLiteral) {
		return
	}

	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, false)

	c.compileNode(inExpression, false)
	inExpressionType := c.typeOf(inExpression)
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.S_BuiltinIterable)) {
		c.emit(location.StartPos.Line, bytecode.GET_ITERATOR)
	} else {
		c.compileCallMethod(
			c.typeOf(inExpression),
			value.S(symbol.L_iter),
			0,
			inExpression.Location(),
			false,
		)
	}

	iteratorVarName := symbol.ReservedIdentifierName(fmt.Sprintf("forIn%d", len(c.scopes)))
	iteratorVar := c.defineLocal(iteratorVarName, location)
	c.emitSetLocalPop(location.StartPos.Line, iteratorVar.index)

	// loop start
	start := c.nextInstructionOffset()
	continueOffset := start

	c.emitGetLocal(location.StartPos.Line, iteratorVar.index)

	var loopBodyOffset int

	iteratorType := types.Normalise(c.checker.GetIteratorType(inExpressionType))
	if c.checker.IsSubtype(iteratorType, c.checker.Std(symbol.S_BuiltinIterator)) {
		loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.FOR_IN_BUILTIN)
	} else {
		c.emitCallNext(vm.NewCallSiteInfo(value.S(symbol.L_next), 0), inExpression.Location())
		loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.FOR_IN)
	}

paramSwitch:
	switch p := param.(type) {
	case *ast.MacroArgumentNode:
		param = p.Expression.(ast.PatternNode)
		goto paramSwitch
	case *ast.PrivateIdentifierNode:
		paramVar := c.defineLocal(p.Value, param.Location())
		c.emitSetLocalPop(param.Location().StartPos.Line, paramVar.index)
	case *ast.PublicIdentifierNode:
		paramVar := c.defineLocal(p.Value, param.Location())
		c.emitSetLocalPop(param.Location().StartPos.Line, paramVar.index)
	default:
		c.pattern(param, inExpressionType)
		jumpOverErrorOffset := c.emitJump(location.StartPos.Line, bytecode.JUMP_IF)

		c.emitValue(
			value.Ref(value.NewError(
				value.PatternNotMatchedErrorClass,
				"assigned value does not match the pattern defined in for in loop",
			)),
			location,
		)
		c.emit(location.EndPos.Line, bytecode.THROW)

		c.patchJump(jumpOverErrorOffset, location)
		c.emit(param.Location().EndPos.Line, bytecode.POP)
	}

	// loop body
	then()

	// pop the return value of the block
	if !collectionLiteral {
		c.emit(location.EndPos.Line, bytecode.POP)
	}
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	// jump to loop condition
	c.emitLoop(location, start)

	// after loop
	c.patchJump(loopBodyOffset, location)
	if !collectionLiteral {
		c.emit(location.EndPos.Line, bytecode.NIL)
	}

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(continueOffset)
}

// Compile a numeric for loop eg. `for i := 0; i < 5; i += 1 then println(i)`
func (c *BytecodeCompiler) compileNumericForExpressionNode(label string, node *ast.NumericForExpressionNode) {
	location := node.Location()

	if node.Initialiser == nil && node.Condition == nil && node.Increment == nil {
		// the loop is endless
		c.compileLoopExpressionNode(label, node.ThenBody, location)
		return
	}

	c.compileNumericFor(
		label,
		node.Initialiser,
		node.Condition,
		node.Increment,
		func() {
			c.compileStatementsWithResult(node.ThenBody, location)
		},
		false,
		location,
	)
}

func (c *BytecodeCompiler) compileNumericFor(label string, init, cond, increment ast.ExpressionNode, then func(), collectionLiteral bool, location *position.Location) {
	c.enterScope(label, loopBytecodeScopeType)
	c.initLoopJumpSet(label, true)

	// loop initialiser eg. `i := 0`
	if init != nil {
		c.compileNodeWithoutResult(init)
	}

	if !collectionLiteral {
		c.emit(location.StartPos.Line, bytecode.NIL)
	}
	// loop start
	start := c.nextInstructionOffset()
	continueOffset := start

	var loopBodyOffset int
	// loop condition eg. `i < 5`
	if cond != nil {
		// jump past the loop if the condition is falsy
		if optimisedJumpOp, optimisedCond := c.optimiseCondition(bytecode.JUMP_UNLESS, cond, location); optimisedCond != nil {
			optimisedCond()
			loopBodyOffset = c.emitJump(location.StartPos.Line, optimisedJumpOp)
		} else {
			c.compileNodeWithResult(cond)
			loopBodyOffset = c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS)
		}
	}
	if !collectionLiteral {
		// pop the return value of the last iteration
		c.emit(location.EndPos.Line, bytecode.POP)
	}

	// loop body
	then()

	c.closeUpvaluesInCurrentScope(location.EndPos.Line)
	if increment != nil {
		continueOffset = c.nextInstructionOffset()
		// increment step eg. `i += 1`
		c.compileNodeWithoutResult(increment)
	}

	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}
	// jump to loop condition
	c.emitLoop(location, start)

	// after loop
	if cond != nil {
		c.patchJump(loopBodyOffset, location)
	}

	c.leaveScope(location.EndPos.Line)
	c.patchLoopJumps(continueOffset)
}

func (c *BytecodeCompiler) emitSetterCall(name string, typ types.Type, location *position.Location) {
	nameSymbol := value.ToSymbol(name + "=")

	c.compileCallMethod(
		typ,
		nameSymbol,
		1,
		location,
		false,
	)
}

func (c *BytecodeCompiler) emitGetterCall(name string, typ types.Type, location *position.Location) {
	nameSymbol := value.ToSymbol(name)

	c.compileCallMethod(
		typ,
		nameSymbol,
		0,
		location,
		false,
	)
}

func (c *BytecodeCompiler) compileIncrement(typ types.Type, location *position.Location) {
	typ = types.Normalise(typ)
	if c.checker.IsSubtype(typ, c.checker.StdInt()) {
		c.emit(location.EndPos.Line, bytecode.INCREMENT_INT)
		return
	}
	if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinIncrementable)) {
		c.emit(location.EndPos.Line, bytecode.INCREMENT)
		return
	}

	c.compileCallMethod(
		typ,
		value.S(symbol.OpIncrement),
		0,
		location,
		false,
	)
}

func (c *BytecodeCompiler) compileDecrement(typ types.Type, location *position.Location) {
	typ = types.Normalise(typ)
	if c.checker.IsSubtype(typ, c.checker.StdInt()) {
		c.emit(location.EndPos.Line, bytecode.DECREMENT_INT)
		return
	}
	if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinIncrementable)) {
		c.emit(location.EndPos.Line, bytecode.DECREMENT)
		return
	}

	c.compileCallMethod(
		typ,
		value.S(symbol.OpDecrement),
		0,
		location,
		false,
	)
}

func (c *BytecodeCompiler) compileSubscript(typ types.Type, location *position.Location) {
	typ = types.Normalise(typ)
	if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinSubscriptable)) {
		c.emit(location.EndPos.Line, bytecode.SUBSCRIPT)
		return
	}

	c.compileCallMethod(
		typ,
		value.S(symbol.OpSubscript),
		1,
		location,
		false,
	)
}

func (c *BytecodeCompiler) compileSubscriptSet(typ types.Type, location *position.Location) {
	typ = types.Normalise(typ)
	if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinSubscriptable)) {
		c.emit(location.EndPos.Line, bytecode.SUBSCRIPT_SET)
		return
	}

	c.compileCallMethod(
		typ,
		value.S(symbol.OpSubscriptSet),
		2,
		location,
		false,
	)
}

func (c *BytecodeCompiler) compilePostfixExpressionNode(node *ast.PostfixExpressionNode, valueIsIgnored bool) expressionResult {
	expression := node.Expression

exprSwitch:
	switch n := expression.(type) {
	case *ast.MacroArgumentNode:
		expression = n.Expression
		goto exprSwitch
	case *ast.PublicIdentifierNode:
		// get variable value
		c.compileLocalVariableAccess(n.Value, n.Location())

		switch node.Op.Type {
		case token.PLUS_PLUS:
			c.compileIncrement(c.typeOf(n), node.Location())
		case token.MINUS_MINUS:
			c.compileDecrement(c.typeOf(n), node.Location())
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set variable
		return c.setLocalWithoutValue(n.Value, n.Location(), valueIsIgnored)
	case *ast.PrivateIdentifierNode:
		// get variable value
		c.compileLocalVariableAccess(n.Value, n.Location())

		switch node.Op.Type {
		case token.PLUS_PLUS:
			c.compileIncrement(c.typeOf(n), node.Location())
		case token.MINUS_MINUS:
			c.compileDecrement(c.typeOf(n), node.Location())
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set variable
		return c.setLocalWithoutValue(n.Value, n.Location(), valueIsIgnored)
	case *ast.SubscriptExpressionNode:
		// get value
		c.compileNodeWithResult(n.Receiver)
		c.compileNodeWithResult(n.Key)
		c.emit(node.Location().EndPos.Line, bytecode.DUP_2)

		receiverType := c.typeOf(n.Receiver)
		c.compileSubscript(receiverType, node.Location())

		switch node.Op.Type {
		case token.PLUS_PLUS:
			c.compileIncrement(c.typeOf(n), node.Location())
		case token.MINUS_MINUS:
			c.compileDecrement(c.typeOf(n), node.Location())
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set value
		c.compileSubscriptSet(receiverType, node.Location())
	case *ast.PublicInstanceVariableNode:
		switch c.mode {
		case topLevelBytecodeCompilerMode:
			c.addFailure(
				"instance variables cannot be set in the top level",
				node.Location(),
			)
		}
		// get value
		ivarSymbol := value.ToSymbol(n.Value)
		c.emitGetInstanceVariableByName(ivarSymbol, n.Location())

		switch node.Op.Type {
		case token.PLUS_PLUS:
			c.compileIncrement(c.typeOf(n), node.Location())
		case token.MINUS_MINUS:
			c.compileDecrement(c.typeOf(n), node.Location())
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set instance variable
		c.emitSetInstanceVariable(ivarSymbol, node.Location(), valueIsIgnored)
		return valueIgnoredToResult(valueIsIgnored)
	case *ast.AttributeAccessNode:
		// get value
		c.compileNodeWithResult(n.Receiver)
		name := identifierToName(n.AttributeName)
		nameSymbol := value.ToSymbol(name)
		c.compileCallMethod(
			c.typeOf(n.Receiver),
			nameSymbol,
			0,
			node.Location(),
			false,
		)

		switch node.Op.Type {
		case token.PLUS_PLUS:
			c.compileIncrement(c.typeOf(n), node.Location())
		case token.MINUS_MINUS:
			c.compileDecrement(c.typeOf(n), node.Location())
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set attribute
		c.emitSetterCall(name, c.typeOf(n.Receiver), node.Location())
	default:
		c.addFailure(
			fmt.Sprintf("cannot assign to: %T", node.Expression),
			node.Location(),
		)
	}

	return expressionCompiled
}

func (c *BytecodeCompiler) attributeAssignment(node *ast.AssignmentExpressionNode, attr *ast.AttributeAccessNode) {
	// compile the argument
	switch node.Op.Type {
	case token.EQUAL_OP:
		c.compileNodeWithResult(attr.Receiver)
		c.compileNodeWithResult(node.Right)
		c.emitSetterCall(identifierToName(attr.AttributeName), c.typeOf(attr.Receiver), node.Location())
	default:
		c.addFailure(fmt.Sprintf("unknown binary operator: %s", node.Op.String()), node.Location())
	}
}

func (c *BytecodeCompiler) instanceVariableAssignment(node *ast.AssignmentExpressionNode, ivar *ast.PublicInstanceVariableNode, valueIsIgnored bool) expressionResult {
	switch c.mode {
	case topLevelBytecodeCompilerMode:
		c.addFailure(
			"instance variables cannot be set in the top level",
			node.Location(),
		)
	}

	ivarSymbol := value.ToSymbol(ivar.Value)
	switch node.Op.Type {
	case token.EQUAL_OP:
		c.compileNodeWithResult(node.Right)
		c.emitSetInstanceVariable(ivarSymbol, ivar.Location(), valueIsIgnored)
		return valueIgnoredToResult(valueIsIgnored)
	default:
		c.addFailure(fmt.Sprintf("unknown binary operator: %s", node.Op.String()), node.Location())
	}

	return expressionCompiled
}

func (c *BytecodeCompiler) subscriptAssignment(node *ast.AssignmentExpressionNode, subscript *ast.SubscriptExpressionNode, valueIsIgnored bool) expressionResult {
	receiverType := c.typeOf(subscript.Receiver)

	switch node.Op.Type {
	case token.EQUAL_OP:
		c.compileNodeWithResult(subscript.Receiver)
		c.compileNodeWithResult(subscript.Key)
		c.compileNodeWithResult(node.Right)

		c.compileSubscriptSet(receiverType, node.Location())
	default:
		c.addFailure(fmt.Sprintf("unknown binary operator: %s", node.Op.String()), node.Location())
	}

	return expressionCompiled
}

func (c *BytecodeCompiler) compileAssignmentExpressionNode(node *ast.AssignmentExpressionNode, valueIsIgnored bool) expressionResult {
	left := node.Left

leftSwitch:
	switch n := left.(type) {
	case *ast.PublicIdentifierNode:
		return c.localVariableAssignment(n.Value, node.Op, node.Right, node.Location(), valueIsIgnored)
	case *ast.PrivateIdentifierNode:
		return c.localVariableAssignment(n.Value, node.Op, node.Right, node.Location(), valueIsIgnored)
	case *ast.SubscriptExpressionNode:
		return c.subscriptAssignment(node, n, valueIsIgnored)
	case *ast.PublicInstanceVariableNode:
		return c.instanceVariableAssignment(node, n, valueIsIgnored)
	case *ast.AttributeAccessNode:
		c.attributeAssignment(node, n)
	case *ast.MacroArgumentNode:
		left = n.Expression
		goto leftSwitch
	default:
		c.addFailure(
			fmt.Sprintf("cannot assign to: %T", node.Left),
			node.Location(),
		)
	}

	return expressionCompiled
}

// Return the offset of the next instruction.
func (c *BytecodeCompiler) nextInstructionOffset() int {
	return len(c.bytecode.Instructions)
}

func (c *BytecodeCompiler) setLocalWithoutValue(name string, location *position.Location, valueIsIgnored bool) expressionResult {
	if local, ok := c.resolveLocal(name); ok {
		return c.emitSetLocal(location.StartPos.Line, local.index, valueIsIgnored)
	} else if upvalue, ok := c.resolveUpvalue(name, location); ok {
		return c.emitSetUpvalue(location.StartPos.Line, upvalue.index, valueIsIgnored)
	}

	return valueIgnoredToResult(valueIsIgnored)
}

func (c *BytecodeCompiler) setLocal(name string, valueNode ast.ExpressionNode, location *position.Location, valueIsIgnored bool) expressionResult {
	c.compileNodeWithResult(valueNode)
	return c.setLocalWithoutValue(name, location, valueIsIgnored)
}

func (c *BytecodeCompiler) localVariableAssignment(name string, operator *token.Token, right ast.ExpressionNode, location *position.Location, valueIsIgnored bool) expressionResult {
	switch operator.Type {
	case token.EQUAL_OP:
		return c.setLocal(name, right, location, valueIsIgnored)
	case token.COLON_EQUAL:
		local := c.defineLocal(name, nil)
		c.compileNodeWithResult(right)
		if local == nil {
			return valueIgnoredToResult(valueIsIgnored)
		}
		return c.emitSetLocal(location.StartPos.Line, local.index, valueIsIgnored)
	case token.COLON_COLON_EQUAL:
		local := c.defineLocal(name, location)
		c.compileNodeWithResult(right)
		if local == nil {
			return valueIgnoredToResult(valueIsIgnored)
		}
		return c.emitSetLocal(location.StartPos.Line, local.index, valueIsIgnored)
	default:
		c.addFailure(
			fmt.Sprintf("assignment using this operator has not been implemented: %s", operator.Type.Name()),
			location,
		)
	}

	return expressionCompiled
}

func (c *BytecodeCompiler) compileInstanceVariableAccess(name string, location *position.Location) {
	c.emitGetInstanceVariable(value.ToSymbol(name), location)
}

func (c *BytecodeCompiler) compileLocalVariableAccess(name string, location *position.Location) {
	if local, ok := c.resolveLocal(name); ok {
		c.emitGetLocal(location.StartPos.Line, local.index)
		return
	}

	if upvalue, ok := c.resolveUpvalue(name, location); ok {
		c.emitGetUpvalue(location.StartPos.Line, upvalue.index)
		return
	}
}

// Resolve an upvalue from an outer context and get its index.
func (c *BytecodeCompiler) resolveUpvalue(name string, location *position.Location) (*bytecodeUpvalue, bool) {
	// Breakpoint code is compiled after the enclosing function is finished.
	// It has no parent compiler, so captured variables are resolved from the
	// upvalue list copied out of that function.
	if c.mode == breakpointBytecodeCompilerMode {
		for _, upvalue := range c.upvalues {
			if upvalue.name == name {
				return upvalue, true
			}
		}
		return nil, false
	}

	parent := c.parent
	if parent == nil {
		return nil, false
	}
	local, ok := parent.resolveLocal(name)
	if ok {
		return c.addUpvalue(name, local, local.index, upvalueParentLocal, location), true
	}

	upvalue, ok := parent.resolveUpvalue(name, location)
	if ok {
		return c.addUpvalue(name, upvalue.local, upvalue.index, upvalueParentUpvalue, location), true
	}

	return nil, false
}

func (c *BytecodeCompiler) addUpvalue(name string, local *bytecodeLocal, upIndex uint16, kind bytecodeUpvalueKind, location *position.Location) *bytecodeUpvalue {
	for _, upvalue := range c.upvalues {
		if upvalue.upIndex == upIndex && upvalue.kind == kind {
			if upvalue.name == "" {
				upvalue.name = name
			}
			return upvalue
		}
	}

	if len(c.upvalues) > math.MaxUint16 {
		c.addFailure(
			fmt.Sprintf("upvalue limit reached: %d", math.MaxUint16),
			location,
		)
	}

	upvalue := &bytecodeUpvalue{
		name:    name,
		index:   uint16(len(c.upvalues)),
		upIndex: upIndex,
		local:   local,
		kind:    kind,
	}
	c.upvalues = append(c.upvalues, upvalue)
	c.bytecode.UpvalueCount++
	local.hasUpvalue = true
	return upvalue
}

func (c *BytecodeCompiler) compileModifierExpressionNode(label string, node *ast.ModifierNode, valueIsIgnored bool) expressionResult {
	switch node.Modifier.Type {
	case token.IF:
		return c.compileModifierIfExpression(false, node.Right, node.Left, nil, node.Location(), valueIsIgnored)
	case token.UNLESS:
		return c.compileModifierIfExpression(true, node.Right, node.Left, nil, node.Location(), valueIsIgnored)
	case token.WHILE:
		c.modifierWhileExpression(label, node)
	case token.UNTIL:
		c.modifierUntilExpression(label, node)
	default:
		c.addFailure(
			fmt.Sprintf("illegal modifier: %s", node.Modifier.FetchValue()),
			node.Location(),
		)
	}

	return expressionCompiled
}

func (c *BytecodeCompiler) compileModifierIfExpression(unless bool, condition, then, els ast.ExpressionNode, location *position.Location, valueIsIgnored bool) expressionResult {
	var elsFunc func()
	if els != nil {
		elsFunc = func() {
			c.mustCompileNode(els, valueIsIgnored)
		}
	}
	var jumpOp bytecode.OpCode
	if unless {
		jumpOp = bytecode.JUMP_IF
	} else {
		jumpOp = bytecode.JUMP_UNLESS
	}
	return c.compileIfWithConditionExpression(
		jumpOp,
		condition,
		func() {
			c.mustCompileNode(then, valueIsIgnored)
		},
		elsFunc,
		location,
		valueIsIgnored,
	)
}

func (c *BytecodeCompiler) compileIfExpression(unless bool, condition ast.ExpressionNode, then, els []ast.StatementNode, location *position.Location, valueIsIgnored bool) expressionResult {
	var elsFunc func()
	if els != nil {
		elsFunc = func() {
			c.compileStatements(els, location, valueIsIgnored)
		}
	}

	var jumpOp bytecode.OpCode
	if unless {
		jumpOp = bytecode.JUMP_IF
	} else {
		jumpOp = bytecode.JUMP_UNLESS
	}

	return c.compileIfWithConditionExpression(
		jumpOp,
		condition,
		func() {
			c.compileStatements(then, location, valueIsIgnored)
		},
		elsFunc,
		location,
		valueIsIgnored,
	)
}

func (c *BytecodeCompiler) compileIf(jumpOp bytecode.OpCode, condition, then, els func(), location *position.Location, valueIsIgnored bool) expressionResult {
	c.enterScope("", defaultBytecodeScopeType)
	condition()

	thenJumpOffset := c.emitJump(location.StartPos.Line, jumpOp)

	then()
	c.leaveScope(location.StartPos.Line)

	compileElse := !valueIsIgnored || els != nil
	var elseJumpOffset int
	if compileElse {
		elseJumpOffset = c.emitJump(location.StartPos.Line, bytecode.JUMP)
	}

	c.patchJump(thenJumpOffset, location)

	if compileElse {
		if els != nil {
			c.enterScope("", defaultBytecodeScopeType)
			els()
			c.leaveScope(location.StartPos.Line)
		} else if !valueIsIgnored {
			c.emit(location.StartPos.Line, bytecode.NIL)
		}
		c.patchJump(elseJumpOffset, location)
	}

	return valueIgnoredToResult(valueIsIgnored)
}

func valueIgnoredToResult(valueIsIgnored bool) expressionResult {
	if valueIsIgnored {
		return expressionCompiledWithoutResult
	}
	return expressionCompiled
}

func (c *BytecodeCompiler) compileIfWithConditionExpression(jumpOp bytecode.OpCode, condition ast.ExpressionNode, then, els func(), location *position.Location, valueIsIgnored bool) expressionResult {
	if result := c.resolve(condition); !result.IsUndefined() {
		// if gets optimised away
		c.enterScope("", defaultBytecodeScopeType)
		defer c.leaveScope(location.StartPos.Line)

		var checkFunc func(value.Value) bool
		switch jumpOp {
		case bytecode.JUMP_UNLESS:
			checkFunc = value.Truthy
		case bytecode.JUMP_IF:
			checkFunc = value.Falsy
		case bytecode.JUMP_IF_NIL:
			checkFunc = value.IsNil
		}

		if checkFunc(result) {
			if then == nil {
				if valueIsIgnored {
					return expressionCompiledWithoutResult
				}
				c.emit(location.StartPos.Line, bytecode.NIL)
				return expressionCompiled
			}
			then()
			return valueIgnoredToResult(valueIsIgnored)
		}

		if els == nil {
			if valueIsIgnored {
				return expressionCompiledWithoutResult
			}
			c.emit(location.StartPos.Line, bytecode.NIL)
			return expressionCompiled
		}
		els()
		return valueIgnoredToResult(valueIsIgnored)
	}

	cond := func() {
		c.compileNodeWithResult(condition)
	}
	if optimisedJumpOp, optimisedCond := c.optimiseCondition(jumpOp, condition, location); optimisedCond != nil {
		jumpOp = optimisedJumpOp
		cond = optimisedCond
	}

	return c.compileIf(
		jumpOp,
		cond,
		then,
		els,
		location,
		valueIsIgnored,
	)
}

func (c *BytecodeCompiler) optimiseCondition(jumpOp bytecode.OpCode, condition ast.ExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	cond, ok := condition.(*ast.BinaryExpressionNode)
	if !ok {
		return 0, nil
	}

	switch cond.Op.Type {
	case token.LESS_EQUAL:
		return c.optimiseIfLessEqual(jumpOp, cond, location)
	case token.LESS:
		return c.optimiseIfLess(jumpOp, cond, location)
	case token.GREATER_EQUAL:
		return c.optimiseIfGreaterEqual(jumpOp, cond, location)
	case token.GREATER:
		return c.optimiseIfGreater(jumpOp, cond, location)
	case token.EQUAL_EQUAL:
		return c.optimiseIfEqual(jumpOp, cond, location)
	case token.NOT_EQUAL:
		return c.optimiseIfNotEqual(jumpOp, cond, location)
	}

	return 0, nil
}

func (c *BytecodeCompiler) optimiseIfNotEqual(jumpOp bytecode.OpCode, condition *ast.BinaryExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	leftType := c.typeOf(condition.Left)
	rightType := c.typeOf(condition.Right)

	if jumpOp == bytecode.JUMP_UNLESS {
		if c.checker.IsSubtype(leftType, c.checker.StdNil()) {
			return bytecode.JUMP_IF_NIL, func() { c.compileNodeWithResult(condition.Right) }
		}
		if c.checker.IsSubtype(rightType, c.checker.StdNil()) {
			return bytecode.JUMP_IF_NIL, func() { c.compileNodeWithResult(condition.Left) }
		}
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_IF_IEQ, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_IF_IEQ, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}

	if jumpOp == bytecode.JUMP_IF {
		if c.checker.IsSubtype(leftType, c.checker.StdNil()) {
			return bytecode.JUMP_UNLESS_NIL, func() { c.compileNodeWithResult(condition.Right) }
		}
		if c.checker.IsSubtype(rightType, c.checker.StdNil()) {
			return bytecode.JUMP_UNLESS_NIL, func() { c.compileNodeWithResult(condition.Left) }
		}
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IEQ, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IEQ, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}

	return 0, nil
}

func (c *BytecodeCompiler) optimiseIfEqual(jumpOp bytecode.OpCode, condition *ast.BinaryExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	leftType := c.typeOf(condition.Left)
	rightType := c.typeOf(condition.Right)

	if jumpOp == bytecode.JUMP_UNLESS {
		if c.checker.IsSubtype(leftType, c.checker.StdNil()) {
			return bytecode.JUMP_UNLESS_NIL, func() { c.compileNodeWithResult(condition.Right) }
		}
		if c.checker.IsSubtype(rightType, c.checker.StdNil()) {
			return bytecode.JUMP_UNLESS_NIL, func() { c.compileNodeWithResult(condition.Left) }
		}
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IEQ, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IEQ, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}
	if jumpOp == bytecode.JUMP_IF {
		if c.checker.IsSubtype(leftType, c.checker.StdNil()) {
			return bytecode.JUMP_IF_NIL, func() { c.compileNodeWithResult(condition.Right) }
		}
		if c.checker.IsSubtype(rightType, c.checker.StdNil()) {
			return bytecode.JUMP_IF_NIL, func() { c.compileNodeWithResult(condition.Left) }
		}
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_IF_IEQ, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_IF_IEQ, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}

	return 0, nil
}

func (c *BytecodeCompiler) optimiseIfGreater(jumpOp bytecode.OpCode, condition *ast.BinaryExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	leftType := c.typeOf(condition.Left)
	rightType := c.typeOf(condition.Right)

	if jumpOp == bytecode.JUMP_UNLESS {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IGT, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_ILT, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}
	if jumpOp == bytecode.JUMP_IF {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_ILE, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
	}

	return 0, nil
}

func (c *BytecodeCompiler) optimiseIfGreaterEqual(jumpOp bytecode.OpCode, condition *ast.BinaryExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	leftType := c.typeOf(condition.Left)
	rightType := c.typeOf(condition.Right)

	if jumpOp == bytecode.JUMP_UNLESS {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IGE, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		// Reverse only when leftType is subtype of BuiltinComparable
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_ILE, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}
	if jumpOp == bytecode.JUMP_IF {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_ILT, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
	}

	return 0, nil
}

func (c *BytecodeCompiler) optimiseIfLess(jumpOp bytecode.OpCode, condition *ast.BinaryExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	leftType := c.typeOf(condition.Left)
	rightType := c.typeOf(condition.Right)

	if jumpOp == bytecode.JUMP_UNLESS {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_ILT, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IGT, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}
	if jumpOp == bytecode.JUMP_IF {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IGE, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
	}

	return 0, nil
}

func (c *BytecodeCompiler) optimiseIfLessEqual(jumpOp bytecode.OpCode, condition *ast.BinaryExpressionNode, location *position.Location) (bytecode.OpCode, func()) {
	leftType := c.typeOf(condition.Left)
	rightType := c.typeOf(condition.Right)

	if jumpOp == bytecode.JUMP_UNLESS {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_ILE, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IGE, func() {
				c.compileNodeWithResult(condition.Right)
				c.compileNodeWithResult(condition.Left)
			}
		}
	}
	if jumpOp == bytecode.JUMP_IF {
		if c.checker.IsSubtype(leftType, c.checker.StdInt()) {
			return bytecode.JUMP_UNLESS_IGT, func() {
				c.compileNodeWithResult(condition.Left)
				c.compileNodeWithResult(condition.Right)
			}
		}
	}

	return 0, nil
}

func (c *BytecodeCompiler) compileValueDeclarationNode(node *ast.ValueDeclarationNode, valueIsIgnored bool) expressionResult {
	initialised := node.Initialiser != nil

	local := c.defineLocal(identifierToName(node.Name), node.Location())
	if local == nil {
		return valueIgnoredToResult(valueIsIgnored)
	}
	if initialised {
		c.compileNodeWithResult(node.Initialiser)
	}

	if initialised {
		return c.emitSetLocal(node.Location().StartPos.Line, local.index, valueIsIgnored)
	}

	if !valueIsIgnored {
		c.emit(node.Location().StartPos.Line, bytecode.NIL)
		return expressionCompiled
	}

	return expressionCompiledWithoutResult
}

func (c *BytecodeCompiler) compileAwaitExpressionNode(node *ast.AwaitExpressionNode) {
	location := node.Location()
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}

	c.compileNodeWithResult(node.Value)
	if !c.isAsync || node.Sync {
		c.emit(location.StartPos.Line, bytecode.AWAIT_SYNC)
		return
	}

	c.emit(location.StartPos.Line, bytecode.AWAIT)
	c.emit(location.StartPos.Line, bytecode.AWAIT_RESULT)
}

func (c *BytecodeCompiler) compileReturnExpressionNode(node *ast.ReturnExpressionNode) {
	location := node.Location()
	if node.Value != nil {
		c.emitReturn(location, node.Value)
	} else {
		c.emit(location.StartPos.Line, bytecode.NIL)
		c.emitReturn(location, nil)
	}
}

func (c *BytecodeCompiler) compileYieldExpressionNode(node *ast.YieldExpressionNode) {
	location := node.Location()
	if node.Value != nil {
		c.emitYield(location, node.Value)
	} else {
		c.emit(location.StartPos.Line, bytecode.NIL)
		c.emitYield(location, nil)
	}
}

func (c *BytecodeCompiler) compileNilSafeSubscriptExpressionNode(node *ast.NilSafeSubscriptExpressionNode) expressionResult {
	if c.resolveAndEmit(node) {
		return expressionCompiled
	}

	return c.compileIfWithConditionExpression(
		bytecode.JUMP_IF_NIL,
		node.Receiver,
		func() {
			c.compileNodeWithResult(node.Receiver)
			c.compileNodeWithResult(node.Key)

			receiverType := c.typeOf(node.Receiver)
			c.compileSubscript(receiverType, node.Location())
		},
		func() {},
		node.Location(),
		false,
	)
}

func (c *BytecodeCompiler) relationalPattern(pattern ast.Node, opcode bytecode.OpCode) {
	location := pattern.Location()

	c.compileIf(
		bytecode.JUMP_UNLESS,
		func() {
			c.emit(location.StartPos.Line, bytecode.DUP)
			c.compileNodeWithResult(pattern)
			c.emit(location.StartPos.Line, bytecode.DUP_2)
			c.emit(location.StartPos.Line, bytecode.SWAP)
			c.emit(location.StartPos.Line, bytecode.GET_CLASS)
			c.emit(location.StartPos.Line, bytecode.IS_A)
		},
		func() {
			c.emit(location.StartPos.Line, opcode)
		},
		func() {
			c.emit(location.StartPos.Line, bytecode.POP_2)
			c.emit(location.StartPos.Line, bytecode.FALSE)
		},
		location,
		false,
	)
}

func (c *BytecodeCompiler) literalPatternNode(pattern ast.Node, opcode bytecode.OpCode) {
	c.literalPattern(
		func() {
			c.compileNodeWithResult(pattern)
		},
		opcode,
		pattern.Location(),
	)
}

func (c *BytecodeCompiler) literalPattern(pattern func(), opcode bytecode.OpCode, loc *position.Location) {
	c.emit(loc.StartPos.Line, bytecode.DUP)
	pattern()
	c.emit(loc.StartPos.Line, opcode)
}

func (c *BytecodeCompiler) pattern(pattern ast.PatternNode, valType types.Type) {
	location := pattern.Location()
	switch pat := pattern.(type) {
	case *ast.TrueLiteralNode, *ast.FalseLiteralNode, *ast.NilLiteralNode,
		*ast.CharLiteralNode, *ast.RawCharLiteralNode, *ast.DoubleQuotedStringLiteralNode,
		*ast.InterpolatedStringLiteralNode, *ast.RawStringLiteralNode,
		*ast.SimpleSymbolLiteralNode, *ast.InterpolatedSymbolLiteralNode,
		*ast.IntLiteralNode, *ast.Int64LiteralNode, *ast.UIntLiteralNode, *ast.UInt64LiteralNode,
		*ast.Int32LiteralNode, *ast.UInt32LiteralNode, *ast.Int16LiteralNode, *ast.UInt16LiteralNode,
		*ast.Int8LiteralNode, *ast.UInt8LiteralNode, *ast.FloatLiteralNode,
		*ast.Float64LiteralNode, *ast.Float32LiteralNode, *ast.BigFloatLiteralNode,
		*ast.PublicConstantNode, *ast.PrivateConstantNode, *ast.ConstantLookupNode:
		c.literalPatternNode(
			pat,
			bytecode.EQUAL,
		)
	case *ast.NilablePatternNode:
		c.nilablePattern(pat, valType)
	case *ast.MustPatternNode:
		c.mustPattern(pat)
	case *ast.RangeLiteralNode:
		c.emit(location.StartPos.Line, bytecode.DUP)
		c.compileRangeLiteralNode(pat)
		c.emit(location.StartPos.Line, bytecode.SWAP)

		c.compileCallMethod(
			valType,
			value.S(symbol.S_contains),
			1,
			location,
			false,
		)
	case *ast.PublicIdentifierNode:
		switch c.mode {
		case valuePatternDeclarationBytecodeCompilerMode:
			c.defineLocal(pat.Value, location)
		default:
			c.defineLocalOverrideCurrentScope(pat.Value, location)
		}
		c.setLocalWithoutValue(pat.Value, location, false)
		c.emit(location.StartPos.Line, bytecode.TRUE)
	case *ast.PrivateIdentifierNode:
		switch c.mode {
		case valuePatternDeclarationBytecodeCompilerMode:
			c.defineLocal(pat.Value, location)
		default:
			c.defineLocalOverrideCurrentScope(pat.Value, location)
		}
		c.setLocalWithoutValue(pat.Value, location, false)
		c.emit(location.StartPos.Line, bytecode.TRUE)
	case *ast.ObjectPatternNode:
		c.objectPatternNode(pat, valType)
	case *ast.InferredObjectPatternNode:
		c.inferredObjectPattern(pat, valType)
	case *ast.AsPatternNode:
		c.asPattern(pat, valType)
	case *ast.UninterpolatedRegexLiteralNode, *ast.InterpolatedRegexLiteralNode:
		c.emit(location.StartPos.Line, bytecode.DUP)
		c.compileNode(pat, false)
		c.emit(location.StartPos.Line, bytecode.SWAP)

		c.compileCallMethod(
			valType,
			value.S(symbol.L_matches),
			1,
			location,
			false,
		)
	case *ast.UnaryExpressionNode:
		c.unaryPattern(pat)
	case *ast.BinaryPatternNode:
		c.binaryPatternNode(pat, valType)
	case *ast.MapPatternNode:
		c.mapOrRecordPattern(c.typeOf(pat), pat.Location(), pat.Elements, true)
	case *ast.RecordPatternNode:
		c.mapOrRecordPattern(c.typeOf(pat), pat.Location(), pat.Elements, false)
	case *ast.SetPatternNode:
		c.setPattern(pat.Location(), pat.Elements, valType)
	case *ast.ListPatternNode:
		c.listOrTuplePattern(c.typeOf(pat), pat.Location(), pat.Elements, true)
	case *ast.TuplePatternNode:
		c.listOrTuplePattern(c.typeOf(pat), pat.Location(), pat.Elements, false)
	case *ast.MacroBoundaryNode:
		stmt := pat.Body[0].(*ast.PatternStatementNode)
		c.pattern(stmt.Pattern, valType)
	case *ast.MacroArgumentNode:
		c.pattern(pat.Expression.(ast.PatternNode), valType)
	case *ast.UnhygienicNode:
		c.compileUnhygienicPatternNode(pat, valType)
	default:
		c.addFailure(
			fmt.Sprintf("compilation of this pattern has not been implemented: %T", pattern),
			location,
		)
	}
}

func (c *BytecodeCompiler) unaryPattern(pat *ast.UnaryExpressionNode) {
	switch pat.Op.Type {
	case token.EQUAL_EQUAL:
		c.literalPatternNode(
			pat.Right,
			bytecode.EQUAL,
		)
	case token.NOT_EQUAL:
		c.literalPatternNode(
			pat.Right,
			bytecode.NOT_EQUAL,
		)
	case token.LAX_EQUAL:
		c.literalPatternNode(
			pat.Right,
			bytecode.LAX_EQUAL,
		)
	case token.LAX_NOT_EQUAL:
		c.literalPatternNode(
			pat.Right,
			bytecode.LAX_NOT_EQUAL,
		)
	case token.STRICT_EQUAL:
		c.literalPatternNode(
			pat.Right,
			bytecode.STRICT_EQUAL,
		)
	case token.STRICT_NOT_EQUAL:
		c.literalPatternNode(
			pat.Right,
			bytecode.STRICT_NOT_EQUAL,
		)
	case token.LESS:
		c.relationalPattern(
			pat.Right,
			bytecode.LESS,
		)
	case token.LESS_EQUAL:
		c.relationalPattern(
			pat.Right,
			bytecode.LESS_EQUAL,
		)
	case token.GREATER:
		c.relationalPattern(
			pat.Right,
			bytecode.GREATER,
		)
	case token.GREATER_EQUAL:
		c.relationalPattern(
			pat.Right,
			bytecode.GREATER_EQUAL,
		)
	default:
		c.literalPatternNode(
			pat,
			bytecode.EQUAL,
		)
	}
}

func (c *BytecodeCompiler) binaryPatternNode(pat *ast.BinaryPatternNode, valType types.Type) {
	c.binaryPattern(
		pat.Op.Type,
		func() { c.pattern(pat.Left, valType) },
		func() { c.pattern(pat.Right, valType) },
		pat.Location(),
	)
}

func (c *BytecodeCompiler) binaryPattern(opTok token.Type, left func(), right func(), loc *position.Location) {
	var op bytecode.OpCode
	switch opTok {
	case token.OR_OR:
		op = bytecode.JUMP_IF_NP
	case token.AND_AND:
		op = bytecode.JUMP_UNLESS_NP
	default:
		panic(fmt.Sprintf("invalid binary pattern operator: %s", opTok.Name()))
	}

	left()
	jump := c.emitJump(loc.StartPos.Line, op)

	// branch one
	c.emit(loc.StartPos.Line, bytecode.POP)
	right()

	// branch two
	c.patchJump(jump, loc)
}

func (c *BytecodeCompiler) nilablePattern(node *ast.NilablePatternNode, valType types.Type) {
	location := node.Location()
	c.binaryPattern(
		token.OR_OR,
		func() {
			c.pattern(node.Pattern, valType)
		},
		func() {
			c.literalPattern(
				func() {
					c.emit(location.StartPos.Line, bytecode.NIL)
				},
				bytecode.EQUAL,
				location,
			)
		},
		location,
	)
}

func (c *BytecodeCompiler) mustPattern(node *ast.MustPatternNode) {
	location := node.Location()
	c.literalPattern(
		func() {
			c.emit(location.StartPos.Line, bytecode.NIL)
		},
		bytecode.NOT_EQUAL,
		location,
	)
}

func (c *BytecodeCompiler) asPattern(node *ast.AsPatternNode, valType types.Type) {
	location := node.Location()
	varName := identifierToName(node.Name)

	switch c.mode {
	case valuePatternDeclarationBytecodeCompilerMode:
		c.defineLocal(varName, location)
	default:
		c.defineLocalOverrideCurrentScope(varName, location)
	}
	c.setLocalWithoutValue(varName, location, false)
	c.pattern(node.Pattern, valType)
}

func (c *BytecodeCompiler) identifierObjectPatternAttribute(name string, valType types.Type, location *position.Location) {
	c.emit(location.StartPos.Line, bytecode.DUP)
	c.compileCallMethod(
		valType,
		value.ToSymbol(name),
		0,
		location,
		false,
	)

	var identVar *bytecodeLocal
	switch c.mode {
	case valuePatternDeclarationBytecodeCompilerMode:
		identVar = c.defineLocal(name, location)
	default:
		identVar = c.defineLocalOverrideCurrentScope(name, location)
	}
	c.emitSetLocalPop(location.StartPos.Line, identVar.index)
}

func (c *BytecodeCompiler) objectPatternNode(node *ast.ObjectPatternNode, valType types.Type) {
	c.objectPattern(node.ObjectType, node.Attributes, valType, node.Location())
}

func (c *BytecodeCompiler) inferredObjectPattern(node *ast.InferredObjectPatternNode, valType types.Type) {
	c.objectPattern(nil, node.Attributes, valType, node.Location())
}

func (c *BytecodeCompiler) objectPattern(objectTypeNode ast.ComplexConstantNode, attributes []ast.PatternNode, valType types.Type, loc *position.Location) {
	var jumpsToPatch []int
	c.enterPattern()

	if objectTypeNode != nil {
		c.emit(objectTypeNode.Location().StartPos.Line, bytecode.DUP)
		c.compileNodeWithResult(objectTypeNode)
		c.emit(objectTypeNode.Location().StartPos.Line, bytecode.IS_A)

		jmp := c.emitJump(loc.StartPos.Line, bytecode.JUMP_UNLESS_NP)
		jumpsToPatch = append(jumpsToPatch, jmp)
		c.emit(loc.StartPos.Line, bytecode.POP)
	}

	for _, attr := range attributes {
		location := attr.Location()

	attrSwitch:
		switch e := attr.(type) {
		case *ast.MacroArgumentNode:
			attr = e.Expression.(ast.PatternNode)
			goto attrSwitch
		case *ast.SymbolKeyValuePatternNode:
			c.emit(location.StartPos.Line, bytecode.DUP)
			c.compileCallMethod(
				valType,
				value.ToSymbol(identifierToName(e.Key)),
				0,
				location,
				false,
			)

			c.pattern(e.Value, valType)
			c.emit(location.StartPos.Line, bytecode.POP_SKIP_ONE)
			jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
			jumpsToPatch = append(jumpsToPatch, jmp)
			c.emit(location.StartPos.Line, bytecode.POP)
		case *ast.PublicIdentifierNode:
			c.identifierObjectPatternAttribute(e.Value, valType, location)
		case *ast.PrivateIdentifierNode:
			c.identifierObjectPatternAttribute(e.Value, valType, location)
		default:
			c.addFailure(
				fmt.Sprintf("invalid object pattern attribute: %T", attr),
				location,
			)
		}
	}

	// leave true as the result of the happy path
	c.emit(loc.StartPos.Line, bytecode.TRUE)

	// leave false on the stack from the falsy if that jumped here
	for _, jmp := range jumpsToPatch {
		c.patchJump(jmp, loc)
	}
	c.leavePattern()
}

func (c *BytecodeCompiler) identifierMapPatternElement(name string, collectionType types.Type, location *position.Location) {
	c.emit(location.StartPos.Line, bytecode.DUP)
	c.emitValue(value.ToSymbol(name).ToValue(), location)
	c.compileSubscript(collectionType, location)

	var identVar *bytecodeLocal
	switch c.mode {
	case valuePatternDeclarationBytecodeCompilerMode:
		identVar = c.defineLocal(name, location)
	default:
		identVar = c.defineLocalOverrideCurrentScope(name, location)
	}
	if identVar == nil {
		return
	}
	c.emitSetLocalNoPop(location.StartPos.Line, identVar.index)
	c.emit(location.StartPos.Line, bytecode.POP)
}

func (c *BytecodeCompiler) mapOrRecordPattern(typ types.Type, location *position.Location, elements []ast.PatternNode, isMap bool) {
	var jumpsToPatch []int
	c.enterPattern()

	c.emit(location.StartPos.Line, bytecode.DUP)
	if isMap {
		c.emitValue(value.Ref(value.MapMixin), location)
	} else {
		c.emitValue(value.Ref(value.RecordMixin), location)
	}
	c.emit(location.StartPos.Line, bytecode.IS_A)

	jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
	jumpsToPatch = append(jumpsToPatch, jmp)
	c.emit(location.StartPos.Line, bytecode.POP)

	for _, element := range elements {
		location := element.Location()

	elementSwitch:
		switch e := element.(type) {
		case *ast.MacroArgumentNode:
			element = e.Expression.(ast.PatternNode)
			goto elementSwitch
		case *ast.SymbolKeyValuePatternNode:
			c.emit(location.StartPos.Line, bytecode.DUP)
			c.emitValue(value.ToSymbol(identifierToName(e.Key)).ToValue(), location)
			c.compileSubscript(typ, location)

			c.pattern(e.Value, typ)
			c.emit(location.StartPos.Line, bytecode.POP_SKIP_ONE)
			jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
			jumpsToPatch = append(jumpsToPatch, jmp)
			c.emit(location.StartPos.Line, bytecode.POP)
		case *ast.KeyValuePatternNode:
			c.emit(location.StartPos.Line, bytecode.DUP)
			c.compileNodeWithResult(e.Key)
			c.compileSubscript(typ, location)

			c.pattern(e.Value, typ)
			c.emit(location.StartPos.Line, bytecode.POP_SKIP_ONE)
			jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
			jumpsToPatch = append(jumpsToPatch, jmp)
			c.emit(location.StartPos.Line, bytecode.POP)
		case *ast.PublicIdentifierNode:
			c.identifierMapPatternElement(e.Value, typ, location)
		case *ast.PrivateIdentifierNode:
			c.identifierMapPatternElement(e.Value, typ, location)
		default:
			c.addFailure(
				fmt.Sprintf("invalid map pattern element: %T", element),
				location,
			)
		}
	}

	// leave true as the result of the happy path
	c.emit(location.StartPos.Line, bytecode.TRUE)

	// leave false on the stack from the falsy if that jumped here
	for _, jmp := range jumpsToPatch {
		c.patchJump(jmp, location)
	}
	c.leavePattern()
}

func (c *BytecodeCompiler) setPattern(location *position.Location, elements []ast.PatternNode, valType types.Type) {
	var jumpsToPatch []int
	var subPatternElements []ast.PatternNode

	var restElementIsPresent bool
	for _, element := range elements {
		switch e := element.(type) {
		case *ast.RestPatternNode:
			if restElementIsPresent {
				c.addFailure(
					"there should be only a single rest element",
					element.Location(),
				)
			}
			restElementIsPresent = true
		default:
			subPatternElements = append(subPatternElements, e)
		}
	}
	c.enterPattern()

	c.emit(location.StartPos.Line, bytecode.DUP)
	c.emitValue(value.Ref(value.SetMixin), location)
	c.emit(location.StartPos.Line, bytecode.IS_A)

	jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
	jumpsToPatch = append(jumpsToPatch, jmp)
	c.emit(location.StartPos.Line, bytecode.POP)

	c.emit(location.StartPos.Line, bytecode.DUP)
	c.compileCallMethod(
		valType,
		value.S(symbol.L_length),
		0,
		location,
		false,
	)

	if !restElementIsPresent {
		c.emitValue(value.SmallInt(len(subPatternElements)).ToValue(), location)
		c.emit(location.StartPos.Line, bytecode.EQUAL)
	} else {
		c.emitValue(value.SmallInt(len(subPatternElements)).ToValue(), location)
		c.emit(location.StartPos.Line, bytecode.GREATER_EQUAL)
	}

	jmp = c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
	jumpsToPatch = append(jumpsToPatch, jmp)
	c.emit(location.StartPos.Line, bytecode.POP)

subPatternLoop:
	for _, element := range subPatternElements {
		switch element.(type) {
		case *ast.PrivateIdentifierNode:
			continue subPatternLoop
		}

		location := element.Location()
		c.emit(location.StartPos.Line, bytecode.DUP)
		c.compileNodeWithResult(element)
		c.compileCallMethod(
			valType,
			value.S(symbol.L_contains),
			1,
			location,
			false,
		)

		jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
		jumpsToPatch = append(jumpsToPatch, jmp)
		c.emit(location.StartPos.Line, bytecode.POP)
	}

	// leave true as the result of the happy path
	c.emit(location.StartPos.Line, bytecode.TRUE)

	// leave false on the stack from the falsy if that jumped here
	for _, jmp := range jumpsToPatch {
		c.patchJump(jmp, location)
	}
	c.leavePattern()
}

func (c *BytecodeCompiler) listOrTuplePattern(typ types.Type, location *position.Location, elements []ast.PatternNode, isList bool) {
	var jumpsToPatch []int

	var restVariableName string
	elementBeforeRestCount := -1
	for i, element := range elements {
		switch e := element.(type) {
		case *ast.RestPatternNode:
			if elementBeforeRestCount != -1 {
				c.addFailure(
					"there should be only a single rest element",
					element.Location(),
				)
			}
			restVariableName = identifierToName(e.Identifier)
			elementBeforeRestCount = i
		}
	}
	elementAfterRestCount := len(elements) - 1 - elementBeforeRestCount
	var restListVar *bytecodeLocal
	if restVariableName != "" {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
		c.emitNewArrayList(0, location)
		restListVar = c.defineLocal(restVariableName, location)
		c.emitSetLocalNoPop(location.StartPos.Line, restListVar.index)
		c.emit(location.StartPos.Line, bytecode.POP)
	}
	c.enterPattern()

	c.emit(location.StartPos.Line, bytecode.DUP)
	if isList {
		c.emitValue(value.Ref(value.ListMixin), location)
	} else {
		c.emitValue(value.Ref(value.TupleMixin), location)
	}
	c.emit(location.StartPos.Line, bytecode.IS_A)

	jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
	jumpsToPatch = append(jumpsToPatch, jmp)
	c.emit(location.StartPos.Line, bytecode.POP)

	c.emit(location.StartPos.Line, bytecode.DUP)
	c.compileCallMethod(
		typ,
		value.S(symbol.L_length),
		0,
		location,
		false,
	)

	var lengthVar *bytecodeLocal
	if elementBeforeRestCount != -1 {
		lengthVar = c.defineLocal(symbol.ReservedIdentifierName(fmt.Sprintf("listPatternLength%d", c.patternNesting)), location)
		c.emitSetLocalNoPop(location.StartPos.Line, lengthVar.index)
	}

	if elementBeforeRestCount == -1 {
		c.emitValue(value.SmallInt(len(elements)).ToValue(), location)
		c.emit(location.StartPos.Line, bytecode.EQUAL_INT)
	} else {
		staticElementCount := elementBeforeRestCount + elementAfterRestCount
		c.emitValue(value.SmallInt(staticElementCount).ToValue(), location)
		c.emit(location.StartPos.Line, bytecode.GREATER_EQUAL_I)
	}

	jmp = c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
	jumpsToPatch = append(jumpsToPatch, jmp)
	c.emit(location.StartPos.Line, bytecode.POP)

	elementsBeforeRest := elements
	if elementBeforeRestCount != -1 {
		elementsBeforeRest = elements[:elementBeforeRestCount]
	}
	for i, element := range elementsBeforeRest {
		location := element.Location()
		c.emit(location.StartPos.Line, bytecode.DUP)
		c.emitValue(value.SmallInt(i).ToValue(), element.Location())
		c.compileSubscript(typ, location)

		c.pattern(element, typ)
		c.emit(location.StartPos.Line, bytecode.POP_SKIP_ONE)
		jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
		jumpsToPatch = append(jumpsToPatch, jmp)
		c.emit(location.StartPos.Line, bytecode.POP)
	}

	if elementBeforeRestCount != -1 {
		iteratorVar := c.defineLocal(symbol.ReservedIdentifierName(fmt.Sprintf("listPatternIterator%d", c.patternNesting)), location)

		if restVariableName != "" {
			// adjust the length variable
			// length -= element_after_rest_count
			if elementAfterRestCount != 0 {
				c.emitGetLocal(location.StartPos.Line, lengthVar.index)
				c.emitValue(value.SmallInt(elementAfterRestCount).ToValue(), location)
				c.emit(location.StartPos.Line, bytecode.SUBTRACT_INT)
				c.emitSetLocalNoPop(location.StartPos.Line, lengthVar.index)
				c.emit(location.StartPos.Line, bytecode.POP)
			}

			// create the iterator variable
			// i := element_before_rest_count
			c.emitValue(value.SmallInt(elementBeforeRestCount).ToValue(), location)
			c.emitSetLocalNoPop(location.StartPos.Line, iteratorVar.index)
			c.emit(location.StartPos.Line, bytecode.POP)

			// loop header
			// i < length
			loopStartOffset := c.nextInstructionOffset()
			c.emitGetLocal(location.StartPos.Line, iteratorVar.index)
			c.emitGetLocal(location.StartPos.Line, lengthVar.index)
			loopEndJump := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_ILT)

			// loop body
			c.emit(location.StartPos.Line, bytecode.DUP)
			c.emitGetLocal(location.StartPos.Line, iteratorVar.index)
			c.compileSubscript(typ, location)
			c.emitGetLocal(location.StartPos.Line, restListVar.index)
			c.emit(location.StartPos.Line, bytecode.SWAP)
			c.emit(location.StartPos.Line, bytecode.APPEND) // append to the list
			c.emit(location.StartPos.Line, bytecode.POP)
			// i++
			c.emitGetLocal(location.StartPos.Line, iteratorVar.index)
			c.compileIncrement(c.checker.StdInt(), location)
			c.emitSetLocalNoPop(location.StartPos.Line, iteratorVar.index)
			c.emit(location.StartPos.Line, bytecode.POP)

			c.emitLoop(location, loopStartOffset)
			// loop end
			c.patchJump(loopEndJump, location)
		} else {
			// create the iterator variable
			// i := length - element_after_rest_count
			if elementAfterRestCount == 0 {
				c.emitGetLocal(location.StartPos.Line, lengthVar.index)
				c.emitSetLocalNoPop(location.StartPos.Line, iteratorVar.index)
				c.emit(location.StartPos.Line, bytecode.POP)
			} else {
				c.emitGetLocal(location.StartPos.Line, lengthVar.index)
				c.emitValue(value.SmallInt(elementAfterRestCount).ToValue(), location)
				c.emit(location.StartPos.Line, bytecode.SUBTRACT_INT)
				c.emitSetLocalNoPop(location.StartPos.Line, iteratorVar.index)
				c.emit(location.StartPos.Line, bytecode.POP)
			}
		}

		elementsAfterRest := elements[elementBeforeRestCount+1:]
		for _, element := range elementsAfterRest {
			location := element.Location()
			c.emit(location.StartPos.Line, bytecode.DUP)
			c.emitGetLocal(location.StartPos.Line, iteratorVar.index)
			c.compileSubscript(typ, location)

			c.pattern(element, typ)
			c.emit(location.StartPos.Line, bytecode.POP_SKIP_ONE)
			jmp := c.emitJump(location.StartPos.Line, bytecode.JUMP_UNLESS_NP)
			jumpsToPatch = append(jumpsToPatch, jmp)
			c.emit(location.StartPos.Line, bytecode.POP)

			// i++
			c.emitGetLocal(location.StartPos.Line, iteratorVar.index)
			c.compileIncrement(c.checker.StdInt(), location)
			c.emitSetLocalPop(location.StartPos.Line, iteratorVar.index)
		}
	}

	// leave true as the result of the happy path
	c.emit(location.StartPos.Line, bytecode.TRUE)

	// leave false on the stack from the falsy if that jumped here
	for _, jmp := range jumpsToPatch {
		c.patchJump(jmp, location)
	}
	c.leavePattern()
}

func (c *BytecodeCompiler) enterPattern() {
	c.patternNesting++
}

func (c *BytecodeCompiler) leavePattern() {
	c.patternNesting--
}

func (c *BytecodeCompiler) compileMatchExpressionNode(node *ast.MatchExpressionNode) {
	c.compileNodeWithResult(node.Expression)
	c.pattern(node.Pattern, c.typeOf(node.Expression))
	c.emit(node.Location().StartPos.Line, bytecode.POP_SKIP_ONE)
}

func (c *BytecodeCompiler) compileSwitchExpressionNode(node *ast.SwitchExpressionNode, valueIsIgnored bool) expressionResult {
	location := node.Location()

	c.enterScope("", defaultBytecodeScopeType)
	c.compileNodeWithResult(node.Value)

	var jumpToEndOffsets []int

	for _, caseNode := range node.Cases {
		c.enterScope("", defaultBytecodeScopeType)

		caseSpan := caseNode.Location()
		c.pattern(caseNode.Pattern, c.typeOf(node.Value))

		jumpOverBodyOffset := c.emitJump(caseSpan.StartPos.Line, bytecode.JUMP_UNLESS)

		c.emit(caseSpan.StartPos.Line, bytecode.POP)

		c.compileStatements(caseNode.Body, caseSpan, valueIsIgnored)

		c.leaveScopeWithoutMutating(caseSpan.EndPos.Line)

		jumpToEndOffset := c.emitJump(caseSpan.EndPos.Line, bytecode.JUMP)
		jumpToEndOffsets = append(jumpToEndOffsets, jumpToEndOffset)

		c.patchJump(jumpOverBodyOffset, caseSpan)
		c.leaveScope(caseSpan.EndPos.Line)
	}

	c.emit(location.StartPos.Line, bytecode.POP)
	c.compileStatements(node.ElseBody, location, valueIsIgnored)

	for _, offset := range jumpToEndOffsets {
		c.patchJump(offset, location)
	}

	c.leaveScope(location.EndPos.Line)
	return valueIgnoredToResult(valueIsIgnored)
}

func (c *BytecodeCompiler) compileSelectExpressionNode(node *ast.SelectExpressionNode, valueIsIgnored bool) expressionResult {
	caseLength := len(node.Cases)
	if len(node.ElseBody) > 0 {
		caseLength++
	}
	selectCases := make([]vm.SelectCase, caseLength)

	for i, caseNode := range node.Cases {
		c.compileSelectChannel(caseNode.Expression, &selectCases[i])
	}

	if len(node.ElseBody) > 0 {
		selectCases[len(selectCases)-1] = vm.SelectCase{
			Direction: reflect.SelectDefault,
		}
	}

	selectData := vm.NewSelect(selectCases)
	c.emitValue(selectData.ToValue(), node.Location())
	c.emit(node.Location().StartPos.Line, bytecode.SELECT)

	var jumpToEndOffsets []int

	prevCaseJumpOffset := -1
	for i, caseNode := range node.Cases {
		caseLoc := caseNode.Location()

		if prevCaseJumpOffset != -1 {
			c.patchJump(prevCaseJumpOffset, caseLoc)
		}
		c.emit(caseLoc.StartPos.Line, bytecode.DUP)                                      // duplicate the chosen case index
		c.emitSmallInt(value.SmallInt(i), caseLoc)                                       // index of the checked case
		prevCaseJumpOffset = c.emitJump(caseLoc.StartPos.Line, bytecode.JUMP_UNLESS_IEQ) // jump to next case if no index match

		c.emit(caseLoc.StartPos.Line, bytecode.POP) // pop the chosen case index

		c.enterScope("", defaultBytecodeScopeType)
		c.compileSelectCaseExpression(caseNode.Expression)

		c.compileStatements(caseNode.Body, caseLoc, valueIsIgnored)

		if i < len(node.Cases)-1 || i == len(node.Cases)-1 && len(node.ElseBody) != 0 {
			c.leaveScopeWithoutMutating(caseLoc.EndPos.Line)

			jumpToEndOffset := c.emitJump(caseLoc.EndPos.Line, bytecode.JUMP)
			jumpToEndOffsets = append(jumpToEndOffsets, jumpToEndOffset)

		}

		c.leaveScope(caseLoc.EndPos.Line)
	}

	if len(node.ElseBody) > 0 {
		c.emit(node.Location().StartPos.Line, bytecode.POP) // pop the chosen case index
		c.emit(node.Location().StartPos.Line, bytecode.POP) // pop ok

		if prevCaseJumpOffset != -1 {
			c.patchJump(prevCaseJumpOffset, node.Location())
		}

		c.enterScope("", defaultBytecodeScopeType)
		c.compileStatements(node.ElseBody, node.Location(), valueIsIgnored)
		c.leaveScope(node.Location().EndPos.Line)
	} else if prevCaseJumpOffset != -1 {
		c.patchJump(prevCaseJumpOffset, node.Location())
	}

	selectData.Cases = selectCases

	for _, offset := range jumpToEndOffsets {
		c.patchJump(offset, node.Location())
	}

	return valueIgnoredToResult(valueIsIgnored)
}

func (c *BytecodeCompiler) compileSelectChannel(node ast.ExpressionNode, vmCase *vm.SelectCase) {
	switch node := node.(type) {
	case *ast.MacroArgumentNode:
		c.compileSelectChannel(node.Expression, vmCase)
	case *ast.UnaryExpressionNode:
		if node.Op.Type != token.LBITSHIFT {
			panic(fmt.Sprintf("invalid unary op in select case: %s", node.Op.String()))
		}
		vmCase.Direction = reflect.SelectRecv
		c.compileNodeWithResult(node.Right)
	case *ast.AssignmentExpressionNode:
		switch node.Op.Type {
		case token.EQUAL_OP, token.COLON_EQUAL, token.COLON_COLON_EQUAL:
		default:
			panic(fmt.Sprintf("invalid select case assignment operator: %s", node.Op.Type.String()))
		}
		c.compileSelectChannel(node.Right, vmCase)
	case *ast.VariableDeclarationNode:
		if node.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		c.compileSelectChannel(node.Initialiser, vmCase)
	case *ast.ValueDeclarationNode:
		if node.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		c.compileSelectChannel(node.Initialiser, vmCase)
	case *ast.VariablePatternDeclarationNode:
		if node.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		c.compileSelectChannel(node.Initialiser, vmCase)
	case *ast.ValuePatternDeclarationNode:
		if node.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		c.compileSelectChannel(node.Initialiser, vmCase)
	case *ast.BinaryExpressionNode:
		if node.Op.Type != token.LBITSHIFT {
			panic(fmt.Sprintf("invalid binary op in select case: %s", node.Op.String()))
		}
		vmCase.Direction = reflect.SelectSend
		c.compileNodeWithResult(node.Left)
		c.compileNodeWithResult(node.Right)
	default:
		panic(fmt.Sprintf("invalid select case expression: %T", node))
	}
}

func (c *BytecodeCompiler) compileSelectCaseExpression(node ast.ExpressionNode) {
	switch node := node.(type) {
	case *ast.MacroArgumentNode:
		c.compileSelectCaseExpression(node.Expression)
	case *ast.UnaryExpressionNode, *ast.BinaryExpressionNode:
		c.emit(node.Location().StartPos.Line, bytecode.POP)
	case *ast.AssignmentExpressionNode:
		name := identifierToName(node.Left.(ast.IdentifierNode))
		switch node.Op.Type {
		case token.EQUAL_OP:
			c.setLocalWithoutValue(
				name,
				node.Location(),
				true,
			)
		case token.COLON_EQUAL:
			local := c.defineLocal(name, nil)
			c.emitSetLocal(node.Location().StartPos.Line, local.index, true)
		case token.COLON_COLON_EQUAL:
			local := c.defineLocal(name, node.Location())
			c.emitSetLocal(node.Location().StartPos.Line, local.index, true)
		default:
			panic(fmt.Sprintf("invalid select case assignment operator: %s", node.Op.Type.String()))
		}
	case *ast.VariableDeclarationNode:
		local := c.defineLocal(identifierToName(node.Name), node.Location())
		if local != nil {
			c.emitSetLocal(node.Location().StartPos.Line, local.index, true)
		}
	case *ast.ValueDeclarationNode:
		local := c.defineLocal(identifierToName(node.Name), node.Location())
		if local != nil {
			c.emitSetLocal(node.Location().StartPos.Line, local.index, true)
		}
	case *ast.VariablePatternDeclarationNode:
		c.compileVariablePatternDeclarationWithoutValue(node.Pattern, c.typeOf(node.Initialiser), node.Location())
	case *ast.ValuePatternDeclarationNode:
		c.compileValuePatternDeclarationWithoutValue(node.Pattern, c.typeOf(node.Initialiser), node.Location())
	default:
		panic(fmt.Sprintf("invalid select case expression: %T", node))
	}
}

func (c *BytecodeCompiler) compileSubscriptExpressionNode(node *ast.SubscriptExpressionNode) {
	if c.resolveAndEmit(node) {
		return
	}

	c.compileNodeWithResult(node.Receiver)
	c.compileNodeWithResult(node.Key)

	receiverType := c.typeOf(node.Receiver)
	c.compileSubscript(receiverType, node.Location())
}

func (c *BytecodeCompiler) compileAttributeAccessNode(node *ast.AttributeAccessNode) {
	c.compileNodeWithResult(node.Receiver)

	name := identifierToName(node.AttributeName)
	nameSymbol := value.ToSymbol(name)
	if name == "call" {
		callInfo := vm.NewCallSiteInfo(nameSymbol, 0)
		c.emitCall(callInfo, node.Location())
	} else {
		c.compileCallMethod(
			c.typeOf(node.Receiver),
			nameSymbol,
			0,
			node.Location(),
			false,
		)
	}
}

func (c *BytecodeCompiler) compileConstructorCallNode(node *ast.ConstructorCallNode) {
	c.compileConstructorCall(
		func() {
			c.compileNodeWithResult(node.ClassNode)
		},
		node.PositionalArguments,
		node.Location(),
	)
}

func (c *BytecodeCompiler) compileGenericConstructorCallNode(node *ast.GenericConstructorCallNode) {
	c.compileConstructorCall(
		func() {
			c.compileNodeWithResult(node.ClassNode)
		},
		node.PositionalArguments,
		node.Location(),
	)
}

func (c *BytecodeCompiler) compileConstructorCall(class func(), args []ast.ExpressionNode, location *position.Location) {
	class()
	for _, posArg := range args {
		c.compileNodeWithResult(posArg)
	}

	c.emitInstantiate(len(args), location)
}

func (c *BytecodeCompiler) compileMethodCallNode(node *ast.MethodCallNode) {
	c.compileMethodCall(
		node.Receiver,
		node.Op,
		node.MethodName,
		node.PositionalArguments,
		node.TailCall,
		node.Location(),
	)
}

func (c *BytecodeCompiler) compileGenericMethodCallNode(node *ast.GenericMethodCallNode) {
	c.compileMethodCall(
		node.Receiver,
		node.Op,
		node.MethodName,
		node.PositionalArguments,
		node.TailCall,
		node.Location(),
	)
}

func (c *BytecodeCompiler) compileMethodCall(receiver ast.ExpressionNode, op *token.Token, nameNode ast.IdentifierNode, args []ast.ExpressionNode, tailCall bool, location *position.Location) {
	name := identifierToName(nameNode)

	switch op.Type {
	case token.QUESTION_DOT:
		c.compileNodeWithResult(receiver)
		nilJump := c.emitJump(location.StartPos.Line, bytecode.JUMP_IF_NIL_NP)

		// if not nil
		// call the method
		c.compileInnerMethodCall(receiver, name, op, args, tailCall, location)

		// if nil
		// leave nil on the stack
		c.patchJump(nilJump, location)
	case token.QUESTION_DOT_DOT:
		c.compileNodeWithResult(receiver)
		c.emit(location.EndPos.Line, bytecode.DUP)
		nilJump := c.emitJump(location.StartPos.Line, bytecode.JUMP_IF_NIL_NP)

		// if not nil
		// call the method
		c.compileInnerMethodCall(receiver, name, op, args, tailCall, location)

		// if nil
		// leave nil on the stack
		c.patchJump(nilJump, location)
	case token.DOT_DOT:
		c.compileNodeWithResult(receiver)
		c.emit(location.EndPos.Line, bytecode.DUP)
		c.compileInnerMethodCall(receiver, name, op, args, tailCall, location)
	case token.DOT:
		c.compileNodeWithResult(receiver)
		c.compileInnerMethodCall(receiver, name, op, args, tailCall, location)
	default:
		panic(fmt.Sprintf("invalid method call operator: %#v", op))
	}
}

func (c *BytecodeCompiler) compileInnerMethodCall(receiver ast.ExpressionNode, name string, op *token.Token, args []ast.ExpressionNode, tailCall bool, location *position.Location) {
	for _, posArg := range args {
		c.compileNodeWithResult(posArg)
	}

	receiverType := c.typeOf(receiver)
	nameSym := value.ToSymbol(name)
	switch name {
	case "call":
		callInfo := vm.NewCallSiteInfo(nameSym, len(args))
		c.emitCall(callInfo, location)
	case "++":
		c.compileIncrement(receiverType, location)
	case "--":
		c.compileDecrement(receiverType, location)
	default:
		c.compileCallMethod(
			receiverType,
			nameSym,
			len(args),
			location,
			tailCall,
		)
	}

	switch op.Type {
	case token.DOT_DOT, token.QUESTION_DOT_DOT:
		c.emit(location.EndPos.Line, bytecode.POP)
	case token.DOT, token.QUESTION_DOT:
	default:
		panic(fmt.Sprintf("invalid method call operator: %#v", op))
	}
}

func (c *BytecodeCompiler) compileCallNode(node *ast.CallNode) {
	c.compileNodeWithResult(node.Receiver)

	if node.NilSafe {
		nilJump := c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_IF_NIL_NP)

		// if not nil
		// call the method
		c.compileInnerCall(node)

		// if nil
		// leave nil on the stack
		c.patchJump(nilJump, node.Location())
		return
	}

	c.compileInnerCall(node)
}

func (c *BytecodeCompiler) compileInnerCall(node *ast.CallNode) {
	for _, posArg := range node.PositionalArguments {
		c.compileNodeWithResult(posArg)
	}

	name := value.ToSymbol("call")
	callInfo := vm.NewCallSiteInfo(name, len(node.PositionalArguments))
	c.emitCall(callInfo, node.Location())
}

func (c *BytecodeCompiler) singletonBlockIsCompilable(node *ast.SingletonBlockExpressionNode) bool {
	if len(node.Body) <= 0 {
		return false
	}

	location := node.Location()
	singletonType := c.typeOf(node).(*types.SingletonClass)
	singletonName := singletonType.Name()

	singletonCompiler := NewBytecodeCompiler(fmt.Sprintf("<singleton_class: %s>", singletonName), namespaceBytecodeCompilerMode, location, c.checker, c.globalData)
	singletonCompiler.Errors = c.Errors
	singletonCompiler.hasDefer = node.HasDefer
	if !singletonCompiler.compileNamespace(node) {
		return false
	}

	node.Bytecode = singletonCompiler.bytecode
	return true
}

func (c *BytecodeCompiler) compileSingletonBlockExpressionNode(node *ast.SingletonBlockExpressionNode) expressionResult {
	if node.Bytecode == nil {
		return expressionIgnored
	}

	location := node.Location()
	c.emit(location.StartPos.Line, bytecode.SELF)
	c.emit(location.StartPos.Line, bytecode.GET_SINGLETON)

	c.emitValue(value.Ref(node.Bytecode), location)
	c.emit(location.StartPos.Line, bytecode.INIT_NAMESPACE)
	return expressionCompiled
}

func (c *BytecodeCompiler) compileGoExpressionNode(node *ast.GoExpressionNode) {
	closureCompiler := NewBytecodeCompiler("<closure>", methodBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	closureCompiler.parent = c
	closureCompiler.Errors = c.Errors
	closureCompiler.hasDefer = node.HasDefer
	closureCompiler.compileFunctionStatements(node.Location(), nil, node.Body)

	line := node.Location().StartPos.Line
	result := closureCompiler.bytecode
	c.emitValue(value.Ref(result), node.Location())

	c.emit(line, bytecode.CLOSED_CLOSURE)

	for _, upvalue := range closureCompiler.upvalues {
		if upvalue.kind == upvalueOwnLocal {
			continue
		}

		var flags bitfield.BitField8
		if upvalue.kind == upvalueParentLocal {
			flags.SetFlag(vm.UpvalueLocalFlag)
		}
		if upvalue.upIndex > math.MaxUint8 {
			flags.SetFlag(vm.UpvalueLongIndexFlag)
		}
		c.emitByte(flags.Byte())

		if flags.HasFlag(vm.UpvalueLongIndexFlag) {
			c.emitUint16(upvalue.upIndex)
		} else {
			c.emitByte(byte(upvalue.upIndex))
		}
	}

	c.emitByte(vm.ClosureTerminatorFlag)

	c.emit(line, bytecode.GO)
}

func (c *BytecodeCompiler) compileClosureLiteralNode(node *ast.ClosureLiteralNode) {
	closureCompiler := NewBytecodeCompiler("<closure>", methodBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	closureCompiler.parent = c
	closureCompiler.Errors = c.Errors
	closureType := c.typeOf(node).(*types.Callable)
	closureCompiler.hasDefer = closureType.Body.HasDefer()
	closureCompiler.compileFunctionStatements(node.Location(), node.Parameters, node.Body)

	result := closureCompiler.bytecode
	c.emitValue(value.Ref(result), node.Location())
	c.emitClosure(node.Lambda, closureCompiler.upvalues, node.Location())
}

func (c *BytecodeCompiler) emitClosure(lambda bool, upvalues bytecodeUpvalues, loc *position.Location) {
	if lambda {
		c.emit(loc.StartPos.Line, bytecode.CLOSED_CLOSURE)
	} else {
		c.emit(loc.StartPos.Line, bytecode.CLOSURE)
	}

	for _, upvalue := range upvalues {
		if upvalue.kind == upvalueOwnLocal {
			continue
		}

		var flags bitfield.BitField8
		if upvalue.kind == upvalueParentLocal {
			flags.SetFlag(vm.UpvalueLocalFlag)
		}
		if upvalue.upIndex > math.MaxUint8 {
			flags.SetFlag(vm.UpvalueLongIndexFlag)
		}
		c.emitByte(flags.Byte())

		if flags.HasFlag(vm.UpvalueLongIndexFlag) {
			c.emitUint16(upvalue.upIndex)
		} else {
			c.emitByte(byte(upvalue.upIndex))
		}
	}

	c.emitByte(vm.ClosureTerminatorFlag)
}

func (c *BytecodeCompiler) mixinIsCompilable(node *ast.MixinDeclarationNode) bool {
	if len(node.Body) <= 0 {
		return false
	}

	mixinType := c.typeOf(node).(*types.Mixin)

	mixinCompiler := NewBytecodeCompiler(fmt.Sprintf("<mixin: %s>", mixinType.Name()), namespaceBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	mixinCompiler.Errors = c.Errors
	mixinCompiler.hasDefer = node.HasDefer
	if !mixinCompiler.compileNamespace(node) {
		return false
	}

	node.Bytecode = mixinCompiler.bytecode
	return true
}

func (c *BytecodeCompiler) compileMixinDeclarationNode(node *ast.MixinDeclarationNode) expressionResult {
	if node.Bytecode == nil {
		return expressionIgnored
	}

	location := node.Location()
	mixinType := c.typeOf(node).(*types.Mixin)
	mixinName := value.ToSymbol(mixinType.Name())

	c.emitGetConst(mixinName, node.Constant.Location())
	c.emitValue(value.Ref(node.Bytecode), location)
	c.emit(location.StartPos.Line, bytecode.INIT_NAMESPACE)
	return expressionCompiled
}

func (c *BytecodeCompiler) moduleIsCompilable(node *ast.ModuleDeclarationNode) bool {
	if len(node.Body) <= 0 {
		return false
	}

	modType := c.typeOf(node).(*types.Module)
	modCompiler := NewBytecodeCompiler(fmt.Sprintf("<module: %s>", modType.Name()), namespaceBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	modCompiler.Errors = c.Errors
	modCompiler.hasDefer = node.HasDefer
	if !modCompiler.compileNamespace(node) {
		return false
	}
	node.Bytecode = modCompiler.bytecode
	return true
}

func (c *BytecodeCompiler) compileModuleDeclarationNode(node *ast.ModuleDeclarationNode) expressionResult {
	if node.Bytecode == nil {
		return expressionIgnored
	}

	location := node.Location()
	modType := c.typeOf(node).(*types.Module)
	modName := value.ToSymbol(modType.Name())

	c.emitGetConst(modName, node.Constant.Location())
	c.emitValue(value.Ref(node.Bytecode), location)
	c.emit(location.StartPos.Line, bytecode.INIT_NAMESPACE)
	return expressionCompiled
}

func (c *BytecodeCompiler) interfaceIsCompilable(node *ast.InterfaceDeclarationNode) bool {
	if len(node.Body) <= 0 {
		return false
	}

	ifaceType := c.typeOf(node).(*types.Interface)

	ifaceCompiler := NewBytecodeCompiler(fmt.Sprintf("<interface: %s>", ifaceType.Name()), namespaceBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	ifaceCompiler.Errors = c.Errors
	ifaceCompiler.hasDefer = node.HasDefer
	if !ifaceCompiler.compileNamespace(node) {
		return false
	}
	node.Bytecode = ifaceCompiler.bytecode
	return true
}

func (c *BytecodeCompiler) compileInterfaceDeclarationNode(node *ast.InterfaceDeclarationNode) expressionResult {
	if node.Bytecode == nil {
		return expressionIgnored
	}

	location := node.Location()
	ifaceType := c.typeOf(node).(*types.Interface)
	className := value.ToSymbol(ifaceType.Name())

	c.emitGetConst(className, node.Constant.Location())
	c.emitValue(value.Ref(node.Bytecode), location)
	c.emit(location.StartPos.Line, bytecode.INIT_NAMESPACE)
	return expressionCompiled
}

func (c *BytecodeCompiler) classIsCompilable(node *ast.ClassDeclarationNode) bool {
	if len(node.Body) <= 0 {
		return false
	}

	classType := c.typeOf(node).(*types.Class)

	classCompiler := NewBytecodeCompiler(fmt.Sprintf("<class: %s>", classType.Name()), namespaceBytecodeCompilerMode, node.Location(), c.checker, c.globalData)
	classCompiler.Errors = c.Errors
	classCompiler.hasDefer = node.HasDefer
	if !classCompiler.compileNamespace(node) {
		return false
	}
	node.Bytecode = classCompiler.bytecode
	return true
}

func (c *BytecodeCompiler) compileClassDeclarationNode(node *ast.ClassDeclarationNode) expressionResult {
	if node.Bytecode == nil {
		return expressionIgnored
	}

	location := node.Location()
	classType := c.typeOf(node).(*types.Class)
	className := value.ToSymbol(classType.Name())

	c.emitGetConst(className, node.Constant.Location())
	c.emitValue(value.Ref(node.Bytecode), location)
	c.emit(location.StartPos.Line, bytecode.INIT_NAMESPACE)
	return expressionCompiled
}

func (c *BytecodeCompiler) compileValuePatternDeclarationNode(node *ast.ValuePatternDeclarationNode) {
	c.compileNodeWithResult(node.Initialiser)
	c.compileValuePatternDeclarationWithoutValue(node.Pattern, c.typeOf(node.Initialiser), node.Location())
}

func (c *BytecodeCompiler) compileValuePatternDeclarationWithoutValue(pattern ast.PatternNode, typ types.Type, loc *position.Location) {
	previousMode := c.mode
	c.mode = valuePatternDeclarationBytecodeCompilerMode
	defer func() {
		c.mode = previousMode
	}()

	c.pattern(pattern, typ)

	jumpOverErrorOffset := c.emitJump(loc.StartPos.Line, bytecode.JUMP_IF)

	c.emitValue(
		value.NewPatternNotMatchedInValueDeclarationError().ToValue(),
		loc,
	)
	c.emit(loc.EndPos.Line, bytecode.THROW)

	c.patchJump(jumpOverErrorOffset, loc)
}

func (c *BytecodeCompiler) compileVariablePatternDeclarationNode(node *ast.VariablePatternDeclarationNode) {
	c.compileNodeWithResult(node.Initialiser)
	c.compileVariablePatternDeclarationWithoutValue(node.Pattern, c.typeOf(node.Initialiser), node.Location())
}

func (c *BytecodeCompiler) compileVariablePatternDeclarationWithoutValue(pattern ast.PatternNode, typ types.Type, loc *position.Location) {
	c.pattern(pattern, typ)

	jumpOverErrorOffset := c.emitJump(loc.StartPos.Line, bytecode.JUMP_IF)

	c.emitValue(
		value.NewPatternNotMatchedInVariableDeclarationError().ToValue(),
		loc,
	)
	c.emit(loc.EndPos.Line, bytecode.THROW)

	c.patchJump(jumpOverErrorOffset, loc)
}

func (c *BytecodeCompiler) compileVariableDeclarationNode(node *ast.VariableDeclarationNode, valueIsIgnored bool) expressionResult {
	initialised := node.Initialiser != nil

	local := c.defineLocal(identifierToName(node.Name), node.Location())
	if local == nil {
		return valueIgnoredToResult(valueIsIgnored)
	}
	if initialised {
		c.compileNodeWithResult(node.Initialiser)
		return c.emitSetLocal(node.Location().StartPos.Line, local.index, valueIsIgnored)
	}

	if !valueIsIgnored {
		c.emit(node.Location().StartPos.Line, bytecode.NIL)
		return expressionCompiled
	}

	return expressionCompiledWithoutResult
}

// Compile each element of a collection of statements.
func (c *BytecodeCompiler) compileStatements(collection []ast.StatementNode, location *position.Location, valueIsIgnored bool) expressionResult {
	if valueIsIgnored {
		c.compileStatementsWithoutResult(collection)
		return expressionCompiledWithoutResult
	}

	c.compileStatementsWithResult(collection, location)
	return expressionCompiled
}

// Compiles a list of statements leaving no value on the stack
func (c *BytecodeCompiler) compileStatementsWithoutResult(collection []ast.StatementNode) {
	for _, s := range collection {
		result := c.compileNode(s, true)
		switch result {
		case expressionCompiled:
			c.emit(s.Location().EndPos.Line, bytecode.POP)
		}
	}
}

// Compiles a list of statements leaving the value produced by the last statement on the stack
func (c *BytecodeCompiler) compileStatementsWithResult(collection []ast.StatementNode, location *position.Location) {
	if !c.compileStatementsOk(collection) {
		c.emit(location.EndPos.Line, bytecode.NIL)
		return
	}
}

func (c *BytecodeCompiler) RegisterMethod(node *ast.MethodDefinitionNode) {}

// Compiles a list of statements leaving the value produced by the last statement on the stack
func (c *BytecodeCompiler) compileStatementsOk(collection []ast.StatementNode) bool {
	lastCompilableIndex := -1
	for i, s := range collection {
		if c.nodeIsCompilable(s) {
			lastCompilableIndex = i
		}
	}

	if lastCompilableIndex == -1 {
		return false
	}

	for i, s := range collection {
		isLast := lastCompilableIndex == i
		result := c.compileNode(s, !isLast)
		switch result {
		case expressionCompiled:
			if !isLast {
				c.emit(s.Location().EndPos.Line, bytecode.POP)
			}
		}
	}

	return true
}

func (c *BytecodeCompiler) removeOpcode() {
	c.lastOpCode = c.secondToLastOpCode
	c.secondToLastOpCode = bytecode.NOOP
	c.bytecode.RemoveByte()
}

func (c *BytecodeCompiler) compileRangeLiteralNode(node *ast.RangeLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	location := node.Location()

	if node.Start == nil {
		c.compileNodeWithResult(node.End)

		switch node.Op.Type {
		case token.CLOSED_RANGE_OP, token.LEFT_OPEN_RANGE_OP:
			c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.BEGINLESS_CLOSED_RANGE_FLAG)
		case token.RIGHT_OPEN_RANGE_OP, token.OPEN_RANGE_OP:
			c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.BEGINLESS_OPEN_RANGE_FLAG)
		default:
			panic(fmt.Sprintf("invalid range operator: %#v", node.Op))
		}

		return
	}
	if node.End == nil {
		c.compileNodeWithResult(node.Start)

		switch node.Op.Type {
		case token.CLOSED_RANGE_OP, token.RIGHT_OPEN_RANGE_OP:
			c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.ENDLESS_CLOSED_RANGE_FLAG)
		case token.LEFT_OPEN_RANGE_OP, token.OPEN_RANGE_OP:
			c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.ENDLESS_OPEN_RANGE_FLAG)
		default:
			panic(fmt.Sprintf("invalid range operator: %#v", node.Op))
		}

		return
	}

	c.compileNodeWithResult(node.Start)
	c.compileNodeWithResult(node.End)
	switch node.Op.Type {
	case token.CLOSED_RANGE_OP:
		c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.CLOSED_RANGE_FLAG)
	case token.OPEN_RANGE_OP:
		c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.OPEN_RANGE_FLAG)
	case token.LEFT_OPEN_RANGE_OP:
		c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.LEFT_OPEN_RANGE_FLAG)
	case token.RIGHT_OPEN_RANGE_OP:
		c.emit(location.StartPos.Line, bytecode.NEW_RANGE, bytecode.RIGHT_OPEN_RANGE_FLAG)
	default:
		panic(fmt.Sprintf("invalid range operator: %#v", node.Op))
	}
}

func (c *BytecodeCompiler) compileHashSetOfValueBase(node *ast.HashSetLiteralNode) (baseHashSet vm.HashSet, firstDynamicIndex int) {
	baseSet := vm.NewHashSetOfValue(len(node.Elements))
	firstDynamicIndex = -1

	for i, elementNode := range node.Elements {
		element := c.resolve(elementNode)
		if element.IsUndefined() || vm.IsMutableCollection(element) {
			firstDynamicIndex = i
			break
		}

		vm.HashSetOfValueAppendWithMaxLoad(nil, baseSet, element, 1)
	}

	return baseSet, firstDynamicIndex
}

func compileNativeHashSetBase[T value.ComparableValueInterface](c *BytecodeCompiler, node *ast.HashSetLiteralNode) (baseHashSet vm.HashSet, firstDynamicIndex int) {
	baseSet := vm.NewNativeHashSet[T](len(node.Elements))
	firstDynamicIndex = -1

	for i, elementNode := range node.Elements {
		element := c.resolve(elementNode)
		if element.IsUndefined() || vm.IsMutableCollection(element) {
			firstDynamicIndex = i
			break
		}

		e, ok := value.Downcast[T](element)
		if !ok {
			firstDynamicIndex = i
			break
		}

		baseSet.Append(e)
	}

	return baseSet, firstDynamicIndex
}

func (c *BytecodeCompiler) compileHashSetLiteralNode(node *ast.HashSetLiteralNode) {
	location := node.Location()
	if c.resolveAndEmit(node) {
		return
	}

	elementType, _ := c.checker.GetIteratorElementType(c.typeOf(node))
	elementType = types.Normalise(elementType)

	var baseSet vm.HashSet
	var firstDynamicIndex int
	isNative := true

	if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_String)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.String](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Symbol)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Symbol](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.UInt](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt64)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.UInt64](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int64)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Int64](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt32)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.UInt32](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int32)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Int32](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt16)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.UInt16](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int16)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Int16](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt8)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.UInt8](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int8)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Int8](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Float](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float64)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Float64](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float32)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Float32](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Char)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Char](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Date)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Date](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Time)) {
		baseSet, firstDynamicIndex = compileNativeHashSetBase[value.Time](c, node)
	} else {
		isNative = false
		baseSet, firstDynamicIndex = c.compileHashSetOfValueBase(node)
	}

	if node.Capacity == nil {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.compileNodeWithResult(node.Capacity)
	}

	if baseSet.Length() == 0 && !isNative {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.emitLoadValue(baseSet.ToValue(), location)
	}

	firstModifierElementIndex := -1
	var dynamicElementNodes []ast.ExpressionNode

	if firstDynamicIndex != -1 {
		dynamicElementNodes = node.Elements[firstDynamicIndex:]
	dynamicElementsLoop:
		for i, elementNode := range dynamicElementNodes {
			switch elementNode.(type) {
			case *ast.ModifierNode, *ast.ModifierForInNode, *ast.ModifierIfElseNode:
				if node.Capacity != nil {
					c.addFailure(
						invalidCapacityErrMessage,
						node.Capacity.Location(),
					)
					return
				}
				c.emitNewHashSet(i, location)
				firstModifierElementIndex = i
				break dynamicElementsLoop
			default:
				c.compileNodeWithResult(elementNode)
			}
		}
	}

	if firstModifierElementIndex != -1 {
		modifierElementNodes := dynamicElementNodes[firstModifierElementIndex:]
		for _, elementNode := range modifierElementNodes {
			switch e := elementNode.(type) {
			case *ast.ModifierNode:
				var jumpOp bytecode.OpCode
				switch e.Modifier.Type {
				case token.IF:
					jumpOp = bytecode.JUMP_UNLESS
				case token.UNLESS:
					jumpOp = bytecode.JUMP_IF
				default:
					panic(fmt.Sprintf("invalid collection modifier: %#v", e.Modifier))
				}

				c.compileIfWithConditionExpression(
					jumpOp,
					e.Right,
					func() {
						c.compileNodeWithResult(e.Left)
						c.emit(e.Location().StartPos.Line, bytecode.APPEND)
					},
					func() {},
					e.Location(),
					false,
				)
			case *ast.ModifierIfElseNode:
				c.compileIfWithConditionExpression(
					bytecode.JUMP_UNLESS,
					e.Condition,
					func() {
						c.compileNodeWithResult(e.ThenExpression)
						c.emit(e.Location().StartPos.Line, bytecode.APPEND)
					},
					func() {
						c.compileNodeWithResult(e.ElseExpression)
						c.emit(e.Location().StartPos.Line, bytecode.APPEND)
					},
					e.Location(),
					false,
				)
			case *ast.ModifierForInNode:
				c.compileForIn(
					"",
					e.Pattern,
					e.InExpression,
					func() {
						c.compileNodeWithResult(e.ThenExpression)
						c.emit(e.ThenExpression.Location().EndPos.Line, bytecode.APPEND)
					},
					e.Location(),
					true,
				)
			default:
				c.compileNodeWithResult(elementNode)
				c.emit(e.Location().StartPos.Line, bytecode.APPEND)
			}
		}

		return
	}

	c.emitNewHashSet(len(dynamicElementNodes), location)
}

func (c *BytecodeCompiler) compileHashMapOfValueBase(node *ast.HashMapLiteralNode) (baseMap vm.HashMap, firstDynamicIndex int) {
	base := vm.NewHashMapOfValue(len(node.Elements))
	firstDynamicIndex = -1

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			if vm.IsMutableCollection(key) || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			vm.HashMapOfValueSetWithMaxLoad(nil, base, key, val, 1)
			continue elementLoop
		case *ast.SymbolKeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := value.ToSymbol(identifierToName(e.Key))
			val := c.resolve(e.Value)
			if val.IsUndefined() || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			vm.HashMapOfValueSetWithMaxLoad(nil, base, key.ToValue(), val, 1)
			continue elementLoop
		}

		firstDynamicIndex = i
		break elementLoop
	}

	return base, firstDynamicIndex
}

func compileNativeHashMapBase[K value.ComparableValueInterface, V value.ValueInterface](c *BytecodeCompiler, node *ast.HashMapLiteralNode) (baseMap vm.HashMap, firstDynamicIndex int) {
	base := vm.NewNativeHashMap[K, V](len(node.Elements))
	firstDynamicIndex = -1

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			if vm.IsMutableCollection(key) || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				break elementSwitch
			}
			v, ok := value.Downcast[V](val)
			if !ok {
				break elementSwitch
			}

			base.Set(k, v)
			continue elementLoop
		case *ast.SymbolKeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := value.ToSymbol(identifierToName(e.Key)).ToValue()
			val := c.resolve(e.Value)
			if val.IsUndefined() || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				break elementSwitch
			}
			v, ok := value.Downcast[V](val)
			if !ok {
				break elementSwitch
			}

			base.Set(k, v)
			continue elementLoop
		}

		firstDynamicIndex = i
		break elementLoop
	}

	return base, firstDynamicIndex
}

func compileNativeKeyHashMapBase[K value.ComparableValueInterface](c *BytecodeCompiler, node *ast.HashMapLiteralNode) (baseMap vm.HashMap, firstDynamicIndex int) {
	base := vm.NewNativeKeyHashMap[K](len(node.Elements))
	firstDynamicIndex = -1

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			if vm.IsMutableCollection(key) || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				break elementSwitch
			}

			base.Set(k, val)
			continue elementLoop
		case *ast.SymbolKeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := value.ToSymbol(identifierToName(e.Key)).ToValue()
			val := c.resolve(e.Value)
			if val.IsUndefined() || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				break elementSwitch
			}

			base.Set(k, val)
			continue elementLoop
		}

		firstDynamicIndex = i
		break elementLoop
	}

	return base, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashMapOfStringBase(node *ast.HashMapLiteralNode, valType types.Type) (baseMap vm.HashMap, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.String, value.Time](c, node)
	} else {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.String](c, node)
	}

	return baseMap, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashMapOfSymbolBase(node *ast.HashMapLiteralNode, valType types.Type) (baseMap vm.HashMap, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Symbol, value.Time](c, node)
	} else {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Symbol](c, node)
	}

	return baseMap, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashMapOfCharBase(node *ast.HashMapLiteralNode, valType types.Type) (baseMap vm.HashMap, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Char, value.Time](c, node)
	} else {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Char](c, node)
	}

	return baseMap, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashMapOfFloatBase(node *ast.HashMapLiteralNode, valType types.Type) (baseMap vm.HashMap, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseMap, firstDynamicIndex = compileNativeHashMapBase[value.Float, value.Time](c, node)
	} else {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Float](c, node)
	}

	return baseMap, firstDynamicIndex
}

func (c *BytecodeCompiler) compileHashMapLiteralNode(node *ast.HashMapLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	location := node.Location()

	var keyType, valType types.Type

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if g, ok := elementType.(*types.Generic); ok {
		if c.checker.IsTheSameNamespace(g.Namespace, c.checker.Std(symbol.C_Pair).(*types.Class)) {
			keyType = types.Normalise(g.Get(0).Type)
			valType = types.Normalise(g.Get(1).Type)
		}
	}

	var baseMap vm.HashMap
	var firstDynamicIndex int
	isNative := true

	if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_String)) {
		baseMap, firstDynamicIndex = c.compileNativeHashMapOfStringBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Symbol)) {
		baseMap, firstDynamicIndex = c.compileNativeHashMapOfSymbolBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Char)) {
		baseMap, firstDynamicIndex = c.compileNativeHashMapOfCharBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Float)) {
		baseMap, firstDynamicIndex = c.compileNativeHashMapOfFloatBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Float64)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Float64](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Float32)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Float32](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.UInt](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt64)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.UInt64](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int64)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Int64](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt32)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.UInt32](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int32)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Int32](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt16)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.UInt16](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int16)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Int16](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt8)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.UInt8](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int8)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Int8](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Date)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Date](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Time)) {
		baseMap, firstDynamicIndex = compileNativeKeyHashMapBase[value.Time](c, node)
	} else {
		isNative = false
		baseMap, firstDynamicIndex = c.compileHashMapOfValueBase(node)
	}

	if node.Capacity == nil {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.compileNodeWithResult(node.Capacity)
	}

	if baseMap.Length() == 0 && !isNative {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.emitLoadValue(baseMap.ToValue(), location)
	}

	firstModifierElementIndex := -1
	var dynamicElementNodes []ast.ExpressionNode

	if firstDynamicIndex != -1 {
		dynamicElementNodes = node.Elements[firstDynamicIndex:]
	dynamicElementsLoop:
		for i, elementNode := range dynamicElementNodes {
		dynamicElementSwitch:
			switch element := elementNode.(type) {
			case *ast.MacroArgumentNode:
				elementNode = element.Expression
				goto dynamicElementSwitch
			case *ast.ModifierNode, *ast.ModifierForInNode, *ast.ModifierIfElseNode:
				if node.Capacity != nil {
					c.addFailure(
						invalidCapacityErrMessage,
						node.Capacity.Location(),
					)
					return
				}
				c.emitNewHashMap(i, location)
				firstModifierElementIndex = i
				break dynamicElementsLoop
			case *ast.KeyValueExpressionNode:
				c.compileNodeWithResult(element.Key)
				c.compileNodeWithResult(element.Value)
			case *ast.SymbolKeyValueExpressionNode:
				c.emitValue(value.ToSymbol(identifierToName(element.Key)).ToValue(), element.Location())
				c.compileNodeWithResult(element.Value)
			case *ast.PublicIdentifierNode:
				c.emitValue(value.ToSymbol(element.Value).ToValue(), element.Location())
				c.compileLocalVariableAccess(element.Value, element.Location())
			case *ast.PrivateIdentifierNode:
				c.emitValue(value.ToSymbol(element.Value).ToValue(), element.Location())
				c.compileLocalVariableAccess(element.Value, element.Location())
			default:
				panic(fmt.Sprintf("invalid element in hashmap literal: %#v", elementNode))
			}
		}
	}

	if firstModifierElementIndex != -1 {
		modifierElementNodes := dynamicElementNodes[firstModifierElementIndex:]
		for _, elementNode := range modifierElementNodes {
		modifierElementSwitch:
			switch e := elementNode.(type) {
			case *ast.MacroArgumentNode:
				elementNode = e.Expression
				goto modifierElementSwitch
			case *ast.KeyValueExpressionNode:
				c.compileNodeWithResult(e.Key)
				c.compileNodeWithResult(e.Value)
				c.emit(e.Location().StartPos.Line, bytecode.MAP_SET)
			case *ast.SymbolKeyValueExpressionNode:
				c.emitValue(value.ToSymbol(identifierToName(e.Key)).ToValue(), e.Location())
				c.compileNodeWithResult(e.Value)
				c.emit(e.Location().StartPos.Line, bytecode.MAP_SET)
			case *ast.ModifierNode:
				var jumpOp bytecode.OpCode
				switch e.Modifier.Type {
				case token.IF:
					jumpOp = bytecode.JUMP_UNLESS
				case token.UNLESS:
					jumpOp = bytecode.JUMP_IF
				default:
					panic(fmt.Sprintf("invalid collection modifier: %#v", e.Modifier))
				}

				c.compileIfWithConditionExpression(
					jumpOp,
					e.Right,
					func() {
						left := e.Left
					leftSwitch:
						switch then := left.(type) {
						case *ast.MacroArgumentNode:
							left = then.Expression
							goto leftSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(then.Key)).ToValue(), then.Location())
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					func() {},
					e.Location(),
					false,
				)
			case *ast.ModifierIfElseNode:
				c.compileIfWithConditionExpression(
					bytecode.JUMP_UNLESS,
					e.Condition,
					func() {
						thenExpression := e.ThenExpression
					thenSwitch:
						switch then := thenExpression.(type) {
						case *ast.MacroArgumentNode:
							thenExpression = then.Expression
							goto thenSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(then.Key)).ToValue(), then.Location())
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					func() {
						elseExpression := e.ElseExpression
					elseSwitch:
						switch els := elseExpression.(type) {
						case *ast.MacroArgumentNode:
							elseExpression = els.Expression
							goto elseSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(els.Key)
							c.compileNodeWithResult(els.Value)
							c.emit(els.Location().EndPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(els.Key)).ToValue(), els.Location())
							c.compileNodeWithResult(els.Value)
							c.emit(els.Location().EndPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					e.Location(),
					false,
				)
			case *ast.ModifierForInNode:
				c.compileForIn(
					"",
					e.Pattern,
					e.InExpression,
					func() {
						thenExpression := e.ThenExpression
					thenSwitch:
						switch then := thenExpression.(type) {
						case *ast.MacroArgumentNode:
							thenExpression = then.Expression
							goto thenSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(then.Key)).ToValue(), then.Location())
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					e.Location(),
					true,
				)
			default:
				panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
			}
		}

		return
	}

	c.emitNewHashMap(len(dynamicElementNodes), location)
}

func (c *BytecodeCompiler) resolve(node ast.Node) value.Value {
	return resolve(node, c.checker)
}

func (c *BytecodeCompiler) compileHashRecordOfValueBase(node *ast.HashRecordLiteralNode) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	base := vm.NewHashRecordOfValue(len(node.Elements))
	firstDynamicIndex = -1

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			if vm.IsMutableCollection(key) || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			vm.HashRecordOfValueSetWithMaxLoad(nil, base, key, val, 1)
			continue elementLoop
		case *ast.SymbolKeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := value.ToSymbol(identifierToName(e.Key))
			val := c.resolve(e.Value)
			if val.IsUndefined() || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			vm.HashRecordOfValueSetWithMaxLoad(nil, base, key.ToValue(), val, 1)
			continue elementLoop
		}

		firstDynamicIndex = i
		break elementLoop
	}

	return base, firstDynamicIndex
}

func compileNativeHashRecordBase[K value.ComparableValueInterface, V value.ValueInterface](c *BytecodeCompiler, node *ast.HashRecordLiteralNode) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	base := vm.MakeNativeHashRecord[K, V](len(node.Elements))
	firstDynamicIndex = -1

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			if vm.IsMutableCollection(key) || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				break elementSwitch
			}
			v, ok := value.Downcast[V](val)
			if !ok {
				break elementSwitch
			}

			base[k] = v
			continue elementLoop
		case *ast.SymbolKeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := value.ToSymbol(identifierToName(e.Key)).ToValue()
			val := c.resolve(e.Value)
			if val.IsUndefined() || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				break elementSwitch
			}
			v, ok := value.Downcast[V](val)
			if !ok {
				break elementSwitch
			}

			base[k] = v
			continue elementLoop
		}

		firstDynamicIndex = i
		break elementLoop
	}

	return base, firstDynamicIndex
}

func compileNativeKeyHashRecordBase[K value.ComparableValueInterface](c *BytecodeCompiler, node *ast.HashRecordLiteralNode) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	base := vm.MakeNativeKeyHashRecord[K](len(node.Elements))
	firstDynamicIndex = -1

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			if vm.IsMutableCollection(key) || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				firstDynamicIndex = i
				break elementLoop
			}

			base[k] = val
			continue elementLoop
		case *ast.SymbolKeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := value.ToSymbol(identifierToName(e.Key)).ToValue()
			val := c.resolve(e.Value)
			if val.IsUndefined() || vm.IsMutableCollection(val) {
				break elementSwitch
			}

			k, ok := value.Downcast[K](key)
			if !ok {
				firstDynamicIndex = i
				break elementLoop
			}

			base[k] = val
			continue elementLoop
		}

		firstDynamicIndex = i
		break elementLoop
	}

	return base, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashRecordOfStringBase(node *ast.HashRecordLiteralNode, valType types.Type) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.String, value.Time](c, node)
	} else {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.String](c, node)
	}

	return baseRecord, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashRecordOfSymbolBase(node *ast.HashRecordLiteralNode, valType types.Type) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Symbol, value.Time](c, node)
	} else {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Symbol](c, node)
	}

	return baseRecord, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashRecordOfCharBase(node *ast.HashRecordLiteralNode, valType types.Type) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Char, value.Time](c, node)
	} else {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Char](c, node)
	}

	return baseRecord, firstDynamicIndex
}

func (c *BytecodeCompiler) compileNativeHashRecordOfFloatBase(node *ast.HashRecordLiteralNode, valType types.Type) (baseRecord vm.HashRecord, firstDynamicIndex int) {
	if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_String)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.String](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Symbol)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Symbol](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.UInt](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.UInt64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Int64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.UInt32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Int32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.UInt16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int16)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Int16](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_UInt8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.UInt8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Int8)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Int8](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Float](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float64)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Float64](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Float32)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Float32](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Char)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Char](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Bool)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Bool](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Date)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Date](c, node)
	} else if c.checker.IsSubtype(valType, c.checker.Std(symbol.C_Time)) {
		baseRecord, firstDynamicIndex = compileNativeHashRecordBase[value.Float, value.Time](c, node)
	} else {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Float](c, node)
	}

	return baseRecord, firstDynamicIndex
}

func (c *BytecodeCompiler) compileHashRecordLiteralNode(node *ast.HashRecordLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	location := node.Location()

	var keyType, valType types.Type

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if g, ok := elementType.(*types.Generic); ok {
		if c.checker.IsTheSameNamespace(g.Namespace, c.checker.Std(symbol.C_Pair).(*types.Class)) {
			keyType = types.Normalise(g.Get(0).Type)
			valType = types.Normalise(g.Get(1).Type)
		}
	}

	var baseRecord vm.HashRecord
	var firstDynamicIndex int
	isNative := true

	if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_String)) {
		baseRecord, firstDynamicIndex = c.compileNativeHashRecordOfStringBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Symbol)) {
		baseRecord, firstDynamicIndex = c.compileNativeHashRecordOfSymbolBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Char)) {
		baseRecord, firstDynamicIndex = c.compileNativeHashRecordOfCharBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Float)) {
		baseRecord, firstDynamicIndex = c.compileNativeHashRecordOfFloatBase(node, valType)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Float64)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Float64](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Float32)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Float32](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.UInt](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt64)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.UInt64](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int64)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Int64](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt32)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.UInt32](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int32)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Int32](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt16)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.UInt16](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int16)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Int16](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_UInt8)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.UInt8](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Int8)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Int8](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Date)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Date](c, node)
	} else if c.checker.IsSubtype(keyType, c.checker.Std(symbol.C_Time)) {
		baseRecord, firstDynamicIndex = compileNativeKeyHashRecordBase[value.Time](c, node)
	} else {
		isNative = false
		baseRecord, firstDynamicIndex = c.compileHashRecordOfValueBase(node)
	}

	if baseRecord.Length() == 0 && !isNative {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.emitLoadValue(baseRecord.ToValue(), location)
	}

	firstModifierElementIndex := -1
	var dynamicElementNodes []ast.ExpressionNode

	if firstDynamicIndex != -1 {
		dynamicElementNodes = node.Elements[firstDynamicIndex:]
	dynamicElementsLoop:
		for i, elementNode := range dynamicElementNodes {
		dynamicElementSwitch:
			switch element := elementNode.(type) {
			case *ast.MacroArgumentNode:
				elementNode = element.Expression
				goto dynamicElementSwitch
			case *ast.ModifierNode, *ast.ModifierForInNode, *ast.ModifierIfElseNode:
				c.emitNewHashRecord(i, location)
				firstModifierElementIndex = i
				break dynamicElementsLoop
			case *ast.KeyValueExpressionNode:
				c.compileNodeWithResult(element.Key)
				c.compileNodeWithResult(element.Value)
			case *ast.SymbolKeyValueExpressionNode:
				c.emitValue(value.ToSymbol(identifierToName(element.Key)).ToValue(), element.Location())
				c.compileNodeWithResult(element.Value)
			case *ast.PublicIdentifierNode:
				c.emitValue(value.ToSymbol(element.Value).ToValue(), element.Location())
				c.compileLocalVariableAccess(element.Value, element.Location())
			case *ast.PrivateIdentifierNode:
				c.emitValue(value.ToSymbol(element.Value).ToValue(), element.Location())
				c.compileLocalVariableAccess(element.Value, element.Location())
			default:
				panic(fmt.Sprintf("invalid element in hashmap literal: %#v", elementNode))
			}
		}
	}

	if firstModifierElementIndex != -1 {
		modifierElementNodes := dynamicElementNodes[firstModifierElementIndex:]
		for _, elementNode := range modifierElementNodes {
		modifierElementSwitch:
			switch e := elementNode.(type) {
			case *ast.MacroArgumentNode:
				elementNode = e.Expression
				goto modifierElementSwitch
			case *ast.KeyValueExpressionNode:
				c.compileNodeWithResult(e.Key)
				c.compileNodeWithResult(e.Value)
				c.emit(e.Location().StartPos.Line, bytecode.MAP_SET)
			case *ast.SymbolKeyValueExpressionNode:
				c.emitValue(value.ToSymbol(identifierToName(e.Key)).ToValue(), e.Location())
				c.compileNodeWithResult(e.Value)
				c.emit(e.Location().StartPos.Line, bytecode.MAP_SET)
			case *ast.ModifierNode:
				var jumpOp bytecode.OpCode
				switch e.Modifier.Type {
				case token.IF:
					jumpOp = bytecode.JUMP_UNLESS
				case token.UNLESS:
					jumpOp = bytecode.JUMP_IF
				default:
					panic(fmt.Sprintf("invalid collection modifier: %#v", e.Modifier))
				}

				c.compileIfWithConditionExpression(
					jumpOp,
					e.Right,
					func() {
						left := e.Left
					leftSwitch:
						switch then := left.(type) {
						case *ast.MacroArgumentNode:
							left = then.Expression
							goto leftSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(then.Key)).ToValue(), then.Location())
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					func() {},
					e.Location(),
					false,
				)
			case *ast.ModifierIfElseNode:
				c.compileIfWithConditionExpression(
					bytecode.JUMP_UNLESS,
					e.Condition,
					func() {
						thenExpression := e.ThenExpression
					thenSwitch:
						switch then := thenExpression.(type) {
						case *ast.MacroArgumentNode:
							thenExpression = then.Expression
							goto thenSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(then.Key)).ToValue(), then.Location())
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					func() {
						elseExpression := e.ElseExpression
					elseSwitch:
						switch els := elseExpression.(type) {
						case *ast.MacroArgumentNode:
							elseExpression = els.Expression
							goto elseSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(els.Key)
							c.compileNodeWithResult(els.Value)
							c.emit(els.Location().EndPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(els.Key)).ToValue(), els.Location())
							c.compileNodeWithResult(els.Value)
							c.emit(els.Location().EndPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					e.Location(),
					false,
				)
			case *ast.ModifierForInNode:
				c.compileForIn(
					"",
					e.Pattern,
					e.InExpression,
					func() {
						thenExpression := e.ThenExpression
					thenSwitch:
						switch then := thenExpression.(type) {
						case *ast.MacroArgumentNode:
							thenExpression = then.Expression
							goto thenSwitch
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.MAP_SET)
						case *ast.SymbolKeyValueExpressionNode:
							c.emitValue(value.ToSymbol(identifierToName(then.Key)).ToValue(), then.Location())
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.MAP_SET)
						default:
							panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
						}
					},
					e.Location(),
					true,
				)
			default:
				panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
			}
		}

		return
	}

	if firstModifierElementIndex != -1 || len(dynamicElementNodes) > 0 {
		c.emitNewHashRecord(len(dynamicElementNodes), location)
	}
}

func (c *BytecodeCompiler) compileArrayListOfValueBase(node *ast.ArrayListLiteralNode, keyValueCount int) (baseArrayList value.ArrayList, firstDynamicIndex int) {
	firstDynamicIndex = -1
	base := make(value.ArrayListOfValue, 0, len(node.Elements)-keyValueCount)

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			index, ok := value.ToGoInt(key)
			if !ok {
				break elementSwitch
			}

			base.Expand((index + 1) - len(base))
			base[index] = val
			continue elementLoop
		}

		element := c.resolve(elementNode)
		if element.IsUndefined() || vm.IsMutableCollection(element) {
			firstDynamicIndex = i
			break
		}

		base = append(base, element)
	}

	return &base, firstDynamicIndex
}

func compileNativeArrayListBase[T value.ValueInterface](c *BytecodeCompiler, node *ast.ArrayListLiteralNode, keyValueCount int) (baseArrayList value.ArrayList, firstDynamicIndex int) {
	firstDynamicIndex = -1
	base := value.NewNativeArrayList[T](len(node.Elements) - keyValueCount)

	for i, elementNode := range node.Elements {
		element := c.resolve(elementNode)
		if element.IsUndefined() || vm.IsMutableCollection(element) {
			firstDynamicIndex = i
			break
		}

		e, ok := value.Downcast[T](element)
		if !ok {
			firstDynamicIndex = i
			break
		}

		base.Append(e)
	}

	return base, firstDynamicIndex
}

func (c *BytecodeCompiler) compileArrayListLiteralNode(node *ast.ArrayListLiteralNode) {
	location := node.Location()
	if c.resolveAndEmitList(node) {
		return
	}

	var keyValueCount int
	for _, elementNode := range node.Elements {
		switch elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			keyValueCount++
		}
	}

	var baseList value.ArrayList
	var firstDynamicIndex int
	isNative := true

	elementType, _ := c.checker.GetIteratorElementType(c.typeOf(node))
	elementType = types.Normalise(elementType)

	if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_String)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.String](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Symbol)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Symbol](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.UInt](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt64)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.UInt64](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int64)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Int64](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt32)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.UInt32](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int32)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Int32](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt16)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.UInt16](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int16)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Int16](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt8)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.UInt8](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int8)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Int8](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Float](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float64)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Float64](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float32)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Float32](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Char)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Char](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Date)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Date](c, node, keyValueCount)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Time)) {
		baseList, firstDynamicIndex = compileNativeArrayListBase[value.Time](c, node, keyValueCount)
	} else {
		isNative = false
		baseList, firstDynamicIndex = c.compileArrayListOfValueBase(node, keyValueCount)
	}

	if node.Capacity == nil {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.compileNodeWithResult(node.Capacity)
	}

	if baseList.Length() == 0 && (keyValueCount == 0 || baseList.Capacity() == 0) && !isNative {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.emitLoadValue(baseList.ToValue(), location)
	}

	firstModifierElementIndex := -1
	var dynamicElementNodes []ast.ExpressionNode

	if firstDynamicIndex != -1 {
		dynamicElementNodes = node.Elements[firstDynamicIndex:]
	dynamicElementsLoop:
		for i, elementNode := range dynamicElementNodes {
			switch elementNode.(type) {
			case *ast.ModifierNode, *ast.ModifierForInNode, *ast.ModifierIfElseNode:
				if node.Capacity != nil {
					c.addFailure(
						invalidCapacityErrMessage,
						node.Capacity.Location(),
					)
					return
				}
				c.emitNewArrayList(i, location)
				firstModifierElementIndex = i
				break dynamicElementsLoop
			case *ast.KeyValueExpressionNode:
				c.emitNewArrayList(i, location)
				firstModifierElementIndex = i
				break dynamicElementsLoop
			default:
				c.compileNodeWithResult(elementNode)
			}
		}
	}

	if firstModifierElementIndex != -1 {
		modifierElementNodes := dynamicElementNodes[firstModifierElementIndex:]
		for _, elementNode := range modifierElementNodes {
			switch e := elementNode.(type) {
			case *ast.KeyValueExpressionNode:
				c.compileNodeWithResult(e.Key)
				c.compileNodeWithResult(e.Value)
				c.emit(e.Location().StartPos.Line, bytecode.APPEND_AT)
			case *ast.ModifierNode:
				var jumpOp bytecode.OpCode
				switch e.Modifier.Type {
				case token.IF:
					jumpOp = bytecode.JUMP_UNLESS
				case token.UNLESS:
					jumpOp = bytecode.JUMP_IF
				default:
					panic(fmt.Sprintf("invalid collection modifier: %#v", e.Modifier))
				}

				c.compileIfWithConditionExpression(
					jumpOp,
					e.Right,
					func() {
						switch then := e.Left.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.Left)
							c.emit(e.Location().StartPos.Line, bytecode.APPEND)
						}
					},
					func() {},
					e.Location(),
					false,
				)
			case *ast.ModifierIfElseNode:
				c.compileIfWithConditionExpression(
					bytecode.JUMP_UNLESS,
					e.Condition,
					func() {
						switch then := e.ThenExpression.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.ThenExpression)
							c.emit(e.Location().StartPos.Line, bytecode.APPEND)
						}
					},
					func() {
						switch els := e.ElseExpression.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(els.Key)
							c.compileNodeWithResult(els.Value)
							c.emit(els.Location().StartPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.ElseExpression)
							c.emit(e.Location().StartPos.Line, bytecode.APPEND)
						}
					},
					e.Location(),
					false,
				)
			case *ast.ModifierForInNode:
				c.compileForIn(
					"",
					e.Pattern,
					e.InExpression,
					func() {
						switch then := e.ThenExpression.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.ThenExpression)
							c.emit(then.Location().EndPos.Line, bytecode.APPEND)
						}
					},
					e.Location(),
					true,
				)
			default:
				c.compileNodeWithResult(elementNode)
				c.emit(e.Location().StartPos.Line, bytecode.APPEND)
			}
		}

		return
	}

	c.emitNewArrayList(len(dynamicElementNodes), location)
}

func (c *BytecodeCompiler) compileArrayTupleOfValueBase(node *ast.ArrayTupleLiteralNode) (baseArrayTuple value.ArrayTuple, firstDynamicIndex int) {
	firstDynamicIndex = -1
	var base value.ArrayTupleOfValue

elementLoop:
	for i, elementNode := range node.Elements {
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if !e.IsStatic() {
				break elementSwitch
			}
			key := c.resolve(e.Key)
			val := c.resolve(e.Value)
			index, ok := value.ToGoInt(key)
			if !ok {
				break elementSwitch
			}

			base.Expand((index + 1) - len(base))
			base[index] = val
			continue elementLoop
		}

		element := c.resolve(elementNode)
		if element.IsUndefined() {
			firstDynamicIndex = i
			break elementLoop
		}

		base = append(base, element)
	}

	return &base, firstDynamicIndex
}

func compileNativeArrayTupleBase[T value.ValueInterface](c *BytecodeCompiler, node *ast.ArrayTupleLiteralNode) (baseArrayTuple value.ArrayTuple, firstDynamicIndex int) {
	firstDynamicIndex = -1
	base := value.NewNativeArrayTuple[T](5)

elementLoop:
	for i, elementNode := range node.Elements {
		element := c.resolve(elementNode)
		if element.IsUndefined() {
			firstDynamicIndex = i
			break elementLoop
		}

		e, ok := value.Downcast[T](element)
		if !ok {
			firstDynamicIndex = i
			break elementLoop
		}
		base.Append(e)
	}

	return base, firstDynamicIndex
}

func (c *BytecodeCompiler) compileArrayTupleLiteralNode(node *ast.ArrayTupleLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	location := node.Location()

	elementType, _ := c.checker.GetIteratorElementType(c.typeOf(node))
	elementType = types.Normalise(elementType)

	var baseArrayTuple value.ArrayTuple
	var firstDynamicIndex int
	isNative := true

	if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_String)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.String](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Symbol)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Symbol](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.UInt](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt64)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.UInt64](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int64)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Int64](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt32)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.UInt32](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int32)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Int32](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt16)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.UInt16](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int16)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Int16](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_UInt8)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.UInt8](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Int8)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Int8](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Float](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float64)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Float64](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Float32)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Float32](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Char)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Char](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Date)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Date](c, node)
	} else if c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Time)) {
		baseArrayTuple, firstDynamicIndex = compileNativeArrayTupleBase[value.Time](c, node)
	} else {
		isNative = false
		baseArrayTuple, firstDynamicIndex = c.compileArrayTupleOfValueBase(node)
	}

	if baseArrayTuple.Length() == 0 && !isNative {
		c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	} else {
		c.emitLoadValue(baseArrayTuple.ToValue(), location)
	}

	firstModifierElementIndex := -1
	var dynamicElementNodes []ast.ExpressionNode

	if firstDynamicIndex != -1 {
		dynamicElementNodes = node.Elements[firstDynamicIndex:]
	dynamicElementsLoop:
		for i, elementNode := range dynamicElementNodes {
			switch e := elementNode.(type) {
			case *ast.ModifierNode, *ast.ModifierForInNode, *ast.ModifierIfElseNode, *ast.KeyValueExpressionNode:
				if i == 0 && firstDynamicIndex != 0 {
					c.emit(e.Location().StartPos.Line, bytecode.COPY)
				} else {
					c.emitNewArrayTuple(i, location)
				}
				firstModifierElementIndex = i
				break dynamicElementsLoop
			default:
				c.compileNodeWithResult(elementNode)
			}
		}
	}

	if firstModifierElementIndex != -1 {
		modifierElementNodes := dynamicElementNodes[firstModifierElementIndex:]
		for _, elementNode := range modifierElementNodes {
			switch e := elementNode.(type) {
			case *ast.KeyValueExpressionNode:
				c.compileNodeWithResult(e.Key)
				c.compileNodeWithResult(e.Value)
				c.emit(e.Location().StartPos.Line, bytecode.APPEND_AT)
			case *ast.ModifierNode:
				var jumpOp bytecode.OpCode
				switch e.Modifier.Type {
				case token.IF:
					jumpOp = bytecode.JUMP_UNLESS
				case token.UNLESS:
					jumpOp = bytecode.JUMP_IF
				default:
					panic(fmt.Sprintf("invalid collection modifier: %#v", e.Modifier))
				}

				c.compileIfWithConditionExpression(
					jumpOp,
					e.Right,
					func() {
						switch then := e.Left.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().StartPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.Left)
							c.emit(e.Location().StartPos.Line, bytecode.APPEND)
						}
					},
					func() {},
					e.Location(),
					false,
				)
			case *ast.ModifierIfElseNode:
				c.compileIfWithConditionExpression(
					bytecode.JUMP_UNLESS,
					e.Condition,
					func() {
						switch then := e.ThenExpression.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.ThenExpression)
							c.emit(e.Location().EndPos.Line, bytecode.APPEND)
						}
					},
					func() {
						switch els := e.ElseExpression.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(els.Key)
							c.compileNodeWithResult(els.Value)
							c.emit(els.Location().EndPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.ElseExpression)
							c.emit(e.Location().EndPos.Line, bytecode.APPEND)
						}
					},
					e.Location(),
					false,
				)
			case *ast.ModifierForInNode:
				c.compileForIn(
					"",
					e.Pattern,
					e.InExpression,
					func() {
						switch then := e.ThenExpression.(type) {
						case *ast.KeyValueExpressionNode:
							c.compileNodeWithResult(then.Key)
							c.compileNodeWithResult(then.Value)
							c.emit(then.Location().EndPos.Line, bytecode.APPEND_AT)
						default:
							c.compileNodeWithResult(e.ThenExpression)
							c.emit(then.Location().EndPos.Line, bytecode.APPEND)
						}
					},
					e.Location(),
					true,
				)
			default:
				c.compileNodeWithResult(elementNode)
				c.emit(e.Location().StartPos.Line, bytecode.APPEND)
			}
		}

		return
	}

	if firstModifierElementIndex != -1 || len(dynamicElementNodes) > 0 {
		c.emitNewArrayTuple(len(dynamicElementNodes), location)
	}
}

func (c *BytecodeCompiler) compileWordArrayTupleLiteralNode(node *ast.WordArrayTupleLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	c.addFailure("invalid word arrayTuple literal", node.Location())
}

func (c *BytecodeCompiler) compileBinArrayTupleLiteralNode(node *ast.BinArrayTupleLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	c.addFailure("invalid binary arrayTuple literal", node.Location())
}

func (c *BytecodeCompiler) compileSymbolArrayTupleLiteralNode(node *ast.SymbolArrayTupleLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	c.addFailure("invalid symbol arrayTuple literal", node.Location())
}

func (c *BytecodeCompiler) compileHexArrayTupleLiteralNode(node *ast.HexArrayTupleLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	c.addFailure("invalid hex arrayTuple literal", node.Location())
}

func (c *BytecodeCompiler) compileWordArrayListLiteralNode(node *ast.WordArrayListLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid word arrayList literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewArrayList(0, location)
	}
}

func (c *BytecodeCompiler) compileBinArrayListLiteralNode(node *ast.BinArrayListLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid bin arrayList literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewArrayList(0, location)
	}
}

func (c *BytecodeCompiler) compileSymbolArrayListLiteralNode(node *ast.SymbolArrayListLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid symbol arrayList literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewArrayList(0, location)
	}
}

func (c *BytecodeCompiler) compileHexArrayListLiteralNode(node *ast.HexArrayListLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid hex arrayList literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewArrayList(0, location)
	}
}

func (c *BytecodeCompiler) compileWordHashSetLiteralNode(node *ast.WordHashSetLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid word hashSet literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewHashSet(0, location)
	}
}

func (c *BytecodeCompiler) compileBinHashSetLiteralNode(node *ast.BinHashSetLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid bin hashSet literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewHashSet(0, location)
	}
}

func (c *BytecodeCompiler) compileSymbolHashSetLiteralNode(node *ast.SymbolHashSetLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid symbol hashSet literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewHashSet(0, location)
	}
}

func (c *BytecodeCompiler) compileHexHashSetLiteralNode(node *ast.HexHashSetLiteralNode) {
	list := c.resolve(node)
	location := node.Location()
	if list.IsUndefined() {
		c.addFailure("invalid hex hashSet literal", location)
		return
	}

	if node.Capacity == nil {
		c.emitLoadValue(list, location)
		c.emit(location.EndPos.Line, bytecode.COPY)
	} else {
		c.compileNodeWithResult(node.Capacity)
		c.emitLoadValue(list, location)
		c.emitNewHashSet(0, location)
	}
}

func (c *BytecodeCompiler) emitNewHashSet(size int, location *position.Location) {
	c.emitNewCollection(bytecode.NEW_HASH_SET8, bytecode.NEW_HASH_SET16, size, location)
}

func (c *BytecodeCompiler) emitNewArrayTuple(size int, location *position.Location) {
	c.emitNewCollection(bytecode.NEW_ARRAY_TUPLE8, bytecode.NEW_ARRAY_TUPLE16, size, location)
}

func (c *BytecodeCompiler) emitNewArrayList(size int, location *position.Location) {
	c.emitNewCollection(bytecode.NEW_ARRAY_LIST8, bytecode.NEW_ARRAY_LIST16, size, location)
}

func (c *BytecodeCompiler) emitNewHashMap(size int, location *position.Location) {
	c.emitNewCollection(bytecode.NEW_HASH_MAP8, bytecode.NEW_HASH_MAP16, size, location)
}

func (c *BytecodeCompiler) emitNewHashRecord(size int, location *position.Location) {
	c.emitNewCollection(bytecode.NEW_HASH_RECORD8, bytecode.NEW_HASH_RECORD16, size, location)
}

func (c *BytecodeCompiler) emitNewRegex(flags bitfield.BitField8, size int, location *position.Location) {
	if size <= math.MaxUint8 {
		c.emit(location.EndPos.Line, bytecode.NEW_REGEX8, flags.Byte(), byte(size))
		return
	}

	if size <= math.MaxUint16 {
		c.emit(location.EndPos.Line, bytecode.NEW_REGEX16)
		c.emitByte(flags.Byte())
		c.emitUint16(uint16(size))
		return
	}

	c.addFailure(
		fmt.Sprintf("max number of regex literal elements reached: %d", math.MaxUint16),
		location,
	)
}

func (c *BytecodeCompiler) emitNewCollection(opcode8, opcode16 bytecode.OpCode, size int, location *position.Location) {
	if size <= math.MaxUint8 {
		c.emit(location.EndPos.Line, opcode8, byte(size))
		return
	}

	if size <= math.MaxUint16 {
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(size))
		c.emit(location.EndPos.Line, opcode16, bytes...)
		return
	}

	c.addFailure(
		fmt.Sprintf("max number of collection literal elements reached: %d", math.MaxUint16),
		location,
	)
}

func (c *BytecodeCompiler) compileUninterpolatedRegexLiteralNode(node *ast.UninterpolatedRegexLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	re, err := value.CompileRegex(node.Content, node.Flags)
	if mergeRegexDiagnostics(c.Errors, err, node.Location()) {
		return
	}

	c.emitValue(value.Ref(re), node.Location())
}

func (c *BytecodeCompiler) compileInterpolatedRegexLiteralNode(node *ast.InterpolatedRegexLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	for _, elementNode := range node.Content {
	elementSwitch:
		switch element := elementNode.(type) {
		case *ast.MacroArgumentNode:
			elementNode = element.Expression.(ast.RegexLiteralContentNode)
			goto elementSwitch
		case *ast.RegexLiteralContentSectionNode:
			c.emitValue(value.Ref(value.String(element.Value)), element.Location())
		case *ast.RegexInterpolationNode:
			c.compileNodeWithResult(element.Expression)
		}
	}
	c.emitNewRegex(node.Flags, len(node.Content), node.Location())
}

func (c *BytecodeCompiler) compileInterpolatedStringLiteralNode(node *ast.InterpolatedStringLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	for _, elementNode := range node.Content {
	elementSwitch:
		switch element := elementNode.(type) {
		case *ast.MacroArgumentNode:
			elementNode = element.Expression.(ast.StringLiteralContentNode)
			goto elementSwitch
		case *ast.StringLiteralContentSectionNode:
			c.emitValue(value.Ref(value.String(element.Value)), element.Location())
		case *ast.StringInterpolationNode:
			c.compileNodeWithResult(element.Expression)
		case *ast.StringInspectInterpolationNode:
			c.compileNodeWithResult(element.Expression)

			c.compileCallMethod(
				c.typeOf(element.Expression),
				value.S(symbol.L_inspect),
				0,
				element.Location(),
				false,
			)
		}
	}

	c.emitNewCollection(bytecode.NEW_STRING8, bytecode.NEW_STRING16, len(node.Content), node.Location())
}

func (c *BytecodeCompiler) compileInterpolatedSymbolLiteralNode(node *ast.InterpolatedSymbolLiteralNode) {
	if c.resolveAndEmit(node) {
		return
	}

	for _, elementNode := range node.Content.Content {
	elementSwitch:
		switch element := elementNode.(type) {
		case *ast.MacroArgumentNode:
			elementNode = element.Expression.(ast.StringLiteralContentNode)
			goto elementSwitch
		case *ast.StringLiteralContentSectionNode:
			c.emitValue(value.Ref(value.String(element.Value)), element.Location())
		case *ast.StringInterpolationNode:
			c.compileNodeWithResult(element.Expression)
		}
	}

	c.emitNewCollection(bytecode.NEW_SYMBOL8, bytecode.NEW_SYMBOL16, len(node.Content.Content), node.Location())
}

func (c *BytecodeCompiler) compileIntLiteralNode(node *ast.IntLiteralNode) {
	i, err := value.ParseBigInt(node.Value, 0)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return
	}

	if i.IsSmallInt() {
		c.emitValue(i.ToSmallInt().ToValue(), node.Location())
		return
	}
	c.emitValue(value.Ref(i), node.Location())
}

// Compiles boolean binary operators
func (c *BytecodeCompiler) compileLogicalExpressionNode(node *ast.LogicalExpressionNode, valueIsIgnored bool) expressionResult {
	if r := c.resolve(node); !r.IsUndefined() {
		if valueIsIgnored {
			return expressionCompiledWithoutResult
		}
		c.emitValue(r, node.Location())
		return expressionCompiled
	}

	switch node.Op.Type {
	case token.AND_AND:
		return c.logicalAnd(node, valueIsIgnored)
	case token.OR_OR:
		return c.logicalOr(node, valueIsIgnored)
	case token.QUESTION_QUESTION:
		return c.nilCoalescing(node, valueIsIgnored)
	default:
		c.addFailure(fmt.Sprintf("unknown logical operator: %s", node.Op.String()), node.Location())
	}

	return expressionCompiled
}

// Compiles the `??` operator
func (c *BytecodeCompiler) nilCoalescing(node *ast.LogicalExpressionNode, valueIsIgnored bool) expressionResult {
	c.compileNodeWithResult(node.Left)
	var jump int
	if valueIsIgnored {
		jump = c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_UNLESS_NIL)
	} else {
		jump = c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_UNLESS_NNP)
	}

	// if nil
	if !valueIsIgnored {
		c.emit(node.Location().StartPos.Line, bytecode.POP)
	}
	c.mustCompileNode(node.Right, valueIsIgnored)

	// if not nil
	c.patchJump(jump, node.Location())
	return valueIgnoredToResult(valueIsIgnored)
}

// Compiles the `||` operator
func (c *BytecodeCompiler) logicalOr(node *ast.LogicalExpressionNode, valueIsIgnored bool) expressionResult {
	c.compileNodeWithResult(node.Left)
	var jump int
	if valueIsIgnored {
		jump = c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_IF)
	} else {
		jump = c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_IF_NP)
	}

	// if falsy
	if !valueIsIgnored {
		c.emit(node.Location().StartPos.Line, bytecode.POP)
	}
	c.mustCompileNode(node.Right, valueIsIgnored)

	// if truthy
	c.patchJump(jump, node.Location())
	return valueIgnoredToResult(valueIsIgnored)
}

// Compiles the `&&` operator
func (c *BytecodeCompiler) logicalAnd(node *ast.LogicalExpressionNode, valueIsIgnored bool) expressionResult {
	c.compileNodeWithResult(node.Left)
	var jump int
	if valueIsIgnored {
		jump = c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_UNLESS)
	} else {
		jump = c.emitJump(node.Location().StartPos.Line, bytecode.JUMP_UNLESS_NP)
	}

	// if truthy
	if !valueIsIgnored {
		c.emit(node.Location().StartPos.Line, bytecode.POP)
	}
	c.compileNode(node.Right, valueIsIgnored)

	// if falsy
	c.patchJump(jump, node.Location())
	return valueIgnoredToResult(valueIsIgnored)
}

func (c *BytecodeCompiler) compileBinaryExpressionNode(node *ast.BinaryExpressionNode) {
	if c.resolveAndEmit(node) {
		return
	}
	c.compileNodeWithResult(node.Left)
	c.compileNodeWithResult(node.Right)
	c.emitBinaryOperation(c.typeOf(node.Left), node.Op, node.Location())
}

func (c *BytecodeCompiler) emitBinaryOperation(typ types.Type, opToken *token.Token, location *position.Location) {
	line := location.StartPos.Line
	typ = types.Normalise(typ)

	switch opToken.Type {
	case token.PLUS:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.ADD_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.ADD_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinAddable)) {
			c.emit(line, bytecode.ADD)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpAdd),
			1,
			location,
			false,
		)
	case token.MINUS:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.SUBTRACT_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.SUBTRACT_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinSubtractable)) {
			c.emit(line, bytecode.SUBTRACT)
			return
		}

		c.compileCallMethod(
			typ,
			value.S(symbol.OpSubtract),
			1,
			location,
			false,
		)
	case token.STAR:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.MULTIPLY_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.MULTIPLY_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinMultipliable)) {
			c.emit(line, bytecode.MULTIPLY)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpMultiply),
			1,
			location,
			false,
		)
	case token.SLASH:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.DIVIDE_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.DIVIDE_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinMultipliable)) {
			c.emit(line, bytecode.DIVIDE)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpDivide),
			1,
			location,
			false,
		)
	case token.STAR_STAR:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.EXPONENTIATE_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(line, bytecode.EXPONENTIATE)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpExponentiate),
			1,
			location,
			false,
		)
	case token.LBITSHIFT:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.LBITSHIFT_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinInt)) {
			c.emit(line, bytecode.LBITSHIFT)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLeftBitshift),
			1,
			location,
			false,
		)
	case token.LTRIPLE_BITSHIFT:
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinLogicBitshiftable)) {
			c.emit(line, bytecode.LOGIC_LBITSHIFT)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLogicalLeftBitshift),
			1,
			location,
			false,
		)
	case token.RBITSHIFT:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.RBITSHIFT_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinInt)) {
			c.emit(line, bytecode.RBITSHIFT)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpRightBitshift),
			1,
			location,
			false,
		)
	case token.RTRIPLE_BITSHIFT:
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinLogicBitshiftable)) {
			c.emit(line, bytecode.LOGIC_RBITSHIFT)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLogicalRightBitshift),
			1,
			location,
			false,
		)
	case token.AND:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.BITWISE_AND_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinInt)) {
			c.emit(line, bytecode.BITWISE_AND)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpAnd),
			1,
			location,
			false,
		)
	case token.AND_TILDE:
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinInt)) {
			c.emit(line, bytecode.BITWISE_AND_NOT)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpAndNot),
			1,
			location,
			false,
		)
	case token.OR:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.BITWISE_OR_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinInt)) {
			c.emit(line, bytecode.BITWISE_OR)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpOr),
			1,
			location,
			false,
		)
	case token.XOR:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.BITWISE_XOR_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinInt)) {
			c.emit(line, bytecode.BITWISE_XOR)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpXor),
			1,
			location,
			false,
		)
	case token.PERCENT:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.MODULO_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.MODULO_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(line, bytecode.MODULO)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpModulo),
			1,
			location,
			false,
		)
	case token.LAX_EQUAL:
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinEquatable)) {
			c.emit(line, bytecode.LAX_EQUAL)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLaxEqual),
			1,
			location,
			false,
		)
	case token.LAX_NOT_EQUAL:
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinEquatable)) {
			c.emit(line, bytecode.LAX_NOT_EQUAL)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLaxEqual),
			1,
			location,
			false,
		)
		c.emit(line, bytecode.NOT)
	case token.EQUAL_EQUAL:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.EQUAL_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.EQUAL_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinEquatable)) {
			c.emit(line, bytecode.EQUAL)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpEqual),
			1,
			location,
			false,
		)
	case token.NOT_EQUAL:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.NOT_EQUAL_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.NOT_EQUAL_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinEquatable)) {
			c.emit(line, bytecode.NOT_EQUAL)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpEqual),
			1,
			location,
			false,
		)
		c.emit(line, bytecode.NOT)
	case token.STRICT_EQUAL:
		c.emit(line, bytecode.STRICT_EQUAL)
	case token.STRICT_NOT_EQUAL:
		c.emit(line, bytecode.STRICT_NOT_EQUAL)
	case token.GREATER:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.GREATER_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.GREATER_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(line, bytecode.GREATER)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpGreaterThan),
			1,
			location,
			false,
		)
	case token.GREATER_EQUAL:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.GREATER_EQUAL_I)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.GREATER_EQUAL_F)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(line, bytecode.GREATER_EQUAL)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpGreaterThanEqual),
			1,
			location,
			false,
		)
	case token.LESS:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.LESS_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.LESS_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(line, bytecode.LESS)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLessThan),
			1,
			location,
			false,
		)
	case token.LESS_EQUAL:
		if c.checker.IsSubtype(typ, c.checker.StdInt()) {
			c.emit(line, bytecode.LESS_EQUAL_INT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.StdFloat()) {
			c.emit(line, bytecode.LESS_EQUAL_FLOAT)
			return
		}
		if c.checker.IsSubtype(typ, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(line, bytecode.LESS_EQUAL)
			return
		}
		c.compileCallMethod(
			typ,
			value.S(symbol.OpLessThanEqual),
			1,
			location,
			false,
		)
	case token.SPACESHIP_OP:
		c.emit(line, bytecode.COMPARE)
	case token.INSTANCE_OF_OP:
		c.emit(line, bytecode.INSTANCE_OF)
	case token.REVERSE_INSTANCE_OF_OP:
		c.emit(line, bytecode.SWAP)
		c.emit(line, bytecode.INSTANCE_OF)
	case token.ISA_OP:
		c.emit(line, bytecode.IS_A)
	case token.REVERSE_ISA_OP:
		c.emit(line, bytecode.SWAP)
		c.emit(line, bytecode.IS_A)
	default:
		c.addFailure(fmt.Sprintf("unknown binary operator: %s", opToken.String()), location)
	}
}

// Resolves static AST expressions to Elk values
// and emits Bytecode that loads them.
// Returns false when the node cannot be optimised at compile-time
// and no Bytecode has been generated.
func (c *BytecodeCompiler) resolveAndEmit(node ast.ExpressionNode) bool {
	result := c.resolve(node)
	if result.IsUndefined() {
		return false
	}

	c.emitValue(result, node.Location())
	return true
}

func (c *BytecodeCompiler) resolveAndEmitList(node *ast.ArrayListLiteralNode) bool {
	result := resolveArrayListLiteral(node, c.checker)
	if result.IsUndefined() {
		return false
	}

	c.emitValue(result, node.Location())
	return true
}

func (c *BytecodeCompiler) emitValue(val value.Value, location *position.Location) {
	if val.IsReference() {
		switch v := val.AsReference().(type) {
		case value.ArrayList:
			c.emitArrayList(v, location)
		case *value.ArrayTupleOfValue:
			c.emitArrayTupleOfValue(v, location)
		case vm.HashSet:
			c.emitHashSet(v, location)
		case vm.HashMap:
			c.emitHashMap(v, location)
		case vm.HashRecord:
			c.emitHashRecord(v, location)
		case value.Int64:
			emitSignedInt(c, val, val.AsInlineInt64(), bytecode.LOAD_INT64_8, location)
		case value.UInt64:
			emitUnsignedInt(c, val, val.AsInlineUInt64(), bytecode.LOAD_UINT64_8, location)
		default:
			c.emitLoadValue(val, location)
		}
		return
	}

	switch val.ValueFlag() {
	case value.BOOL_FLAG:
		if val.AsBool() {
			c.emit(location.StartPos.Line, bytecode.TRUE)
		} else {
			c.emit(location.StartPos.Line, bytecode.FALSE)
		}
	case value.NIL_FLAG:
		c.emit(location.StartPos.Line, bytecode.NIL)
	case value.SMALL_INT_FLAG:
		c.emitSmallInt(val.AsSmallInt(), location)
	case value.INT64_FLAG:
		emitSignedInt(c, val, val.AsInlineInt64(), bytecode.LOAD_INT64_8, location)
	case value.UINT64_FLAG:
		emitUnsignedInt(c, val, val.AsInlineUInt64(), bytecode.LOAD_UINT64_8, location)
	case value.INT32_FLAG:
		emitSignedInt(c, val, val.AsInt32(), bytecode.LOAD_INT32_8, location)
	case value.UINT32_FLAG:
		emitUnsignedInt(c, val, val.AsUInt32(), bytecode.LOAD_UINT32_8, location)
	case value.INT16_FLAG:
		emitSignedInt(c, val, val.AsInt16(), bytecode.LOAD_INT16_8, location)
	case value.UINT16_FLAG:
		emitUnsignedInt(c, val, val.AsUInt16(), bytecode.LOAD_UINT16_8, location)
	case value.INT8_FLAG:
		emitSignedInt(c, val, val.AsInt8(), bytecode.LOAD_INT8, location)
	case value.UINT8_FLAG:
		emitUnsignedInt(c, val, val.AsUInt8(), bytecode.LOAD_UINT8, location)
	case value.CHAR_FLAG:
		c.emitChar(val.AsChar(), location)
	case value.FLOAT_FLAG:
		c.emitFloat(val.AsFloat(), location)
	default:
		c.emitLoadValue(val, location)
	}
}

func emitSignedInt[I value.SingedInt](c *BytecodeCompiler, iVal value.Value, i I, opcodeLoad bytecode.OpCode, location *position.Location) {
	line := location.StartPos.Line
	if i >= math.MinInt8 && i <= math.MaxInt8 {
		c.emit(line, opcodeLoad, byte(i))
		return
	}

	c.emitLoadValue(iVal, location)
}

func emitUnsignedInt[I value.UnsignedInt](c *BytecodeCompiler, iVal value.Value, i I, opcodeLoad bytecode.OpCode, location *position.Location) {
	line := location.StartPos.Line
	if i <= math.MaxUint8 {
		c.emit(line, opcodeLoad, byte(i))
		return
	}

	c.emitLoadValue(iVal, location)
}

func (c *BytecodeCompiler) emitSmallInt(i value.SmallInt, location *position.Location) {
	line := location.StartPos.Line
	switch i {
	case -1:
		c.emit(line, bytecode.INT_M1)
		return
	case 0:
		c.emit(line, bytecode.INT_0)
		return
	case 1:
		c.emit(line, bytecode.INT_1)
		return
	case 2:
		c.emit(line, bytecode.INT_2)
		return
	case 3:
		c.emit(line, bytecode.INT_3)
		return
	case 4:
		c.emit(line, bytecode.INT_4)
		return
	case 5:
		c.emit(line, bytecode.INT_5)
		return
	}

	if i >= math.MinInt8 && i <= math.MaxInt8 {
		c.emit(line, bytecode.LOAD_INT_8, byte(i))
		return
	}
	if i >= math.MinInt16 && i <= math.MaxInt16 {
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(i))
		c.emit(line, bytecode.LOAD_INT_16, bytes...)
		return
	}

	c.emitLoadValue(i.ToValue(), location)
}

func (c *BytecodeCompiler) emitChar(char value.Char, location *position.Location) {
	line := location.StartPos.Line

	if char >= math.MinInt8 && char <= math.MaxInt8 {
		c.emit(line, bytecode.LOAD_CHAR_8, byte(char))
		return
	}

	c.emitLoadValue(char.ToValue(), location)
}

func (c *BytecodeCompiler) emitFloat(f value.Float, location *position.Location) {
	line := location.StartPos.Line
	switch f {
	case 0:
		c.emit(line, bytecode.FLOAT_0)
		return
	case 1:
		c.emit(line, bytecode.FLOAT_1)
		return
	case 2:
		c.emit(line, bytecode.FLOAT_2)
		return
	}

	c.emitLoadValue(f.ToValue(), location)
}

func (c *BytecodeCompiler) emitHashSet(set vm.HashSet, location *position.Location) {
	baseSet := set.NewHashSet(set.Length())
	var mutableElements []value.Value

listLoop:
	for element := range set.All() {
		if vm.IsMutableCollection(element) {
			mutableElements = append(mutableElements, element)
			continue listLoop
		}

		baseSet.AppendVal(nil, element)
	}

	if len(mutableElements) == 0 {
		c.emitLoadValue(baseSet.ToValue(), location)
		c.emit(location.EndPos.Line, bytecode.COPY)
		return
	}

	// capacity
	c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	c.emitLoadValue(baseSet.ToValue(), location)

	for _, element := range mutableElements {
		c.emitValue(element, location)
	}

	c.emitNewHashSet(len(mutableElements), location)
}

func (c *BytecodeCompiler) emitHashMap(hmap vm.HashMap, location *position.Location) {
	baseMap := hmap.NewHashMap(hmap.Length())

	var mutablePairs []value.PairOfValue

listLoop:
	for element := range hmap.All() {
		if vm.IsMutableCollection(element.Key()) || vm.IsMutableCollection(element.Value()) {
			mutablePairs = append(mutablePairs, element)
			continue listLoop
		}

		baseMap.SetVal(nil, element.Key(), element.Value())
	}

	if len(mutablePairs) == 0 {
		c.emitLoadValue(baseMap.ToValue(), location)
		c.emit(location.EndPos.Line, bytecode.COPY)
		return
	}

	// capacity
	c.emit(location.StartPos.Line, bytecode.UNDEFINED)
	c.emitLoadValue(baseMap.ToValue(), location)

	for _, element := range mutablePairs {
		c.emitValue(element.Key(), location)
		c.emitValue(element.Value(), location)
	}

	c.emitNewHashMap(len(mutablePairs), location)
}

func (c *BytecodeCompiler) emitHashRecord(hrec vm.HashRecord, location *position.Location) {
	baseRecord := hrec.NewHashRecord(hrec.Length())
	var mutablePairs []value.PairOfValue

listLoop:
	for element := range hrec.All() {
		if vm.IsMutableCollection(element.Key()) || vm.IsMutableCollection(element.Value()) {
			mutablePairs = append(mutablePairs, element)
			continue listLoop
		}

		baseRecord.SetVal(nil, element.Key(), element.Value())
	}

	if len(mutablePairs) == 0 {
		c.emitLoadValue(baseRecord.ToValue(), location)
		return
	}

	c.emitLoadValue(baseRecord.ToValue(), location)

	for _, element := range mutablePairs {
		c.emitValue(element.Key(), location)
		c.emitValue(element.Value(), location)
	}

	c.emitNewHashRecord(len(mutablePairs), location)
}

func (c *BytecodeCompiler) emitArrayList(list value.ArrayList, location *position.Location) {
	firstMutableElementIndex := -1

listLoop:
	for i, element := range list.Elements() {
		if vm.IsMutableCollection(element) {
			firstMutableElementIndex = i
			break listLoop
		}
	}

	if firstMutableElementIndex == -1 {
		c.emitLoadValue(list.ToValue(), location)
		c.emit(location.EndPos.Line, bytecode.COPY)
		return
	}

	// capacity
	c.emit(location.StartPos.Line, bytecode.UNDEFINED)

	baseList := list.SliceArrayList(0, firstMutableElementIndex)
	c.emitLoadValue(baseList.ToValue(), location)

	rest := list.SliceArrayList(firstMutableElementIndex, list.Length())
	for _, element := range rest.Elements() {
		c.emitValue(element, location)
	}

	c.emitNewArrayList(rest.Length(), location)
}

func (c *BytecodeCompiler) emitArrayTupleOfValue(tuple *value.ArrayTupleOfValue, location *position.Location) {
	firstMutableElementIndex := -1
	t := *tuple

listLoop:
	for i, element := range t {
		if vm.IsMutableCollection(element) {
			firstMutableElementIndex = i
			break listLoop
		}
	}

	if firstMutableElementIndex == -1 {
		c.emitLoadValue(value.Ref(tuple), location)
		return
	}

	baseTuple := t[:firstMutableElementIndex]
	c.emitLoadValue(value.Ref(&baseTuple), location)

	rest := t[firstMutableElementIndex:]
	for _, element := range rest {
		c.emitValue(element, location)
	}

	c.emitNewArrayTuple(len(rest), location)
}

func (c *BytecodeCompiler) compileBoxOfLocal(name string, typ types.Type, loc *position.Location) {
	local, ok := c.resolveLocal(name)
	if !ok {
		return
	}

	if !local.hasUpvalue {
		upvalue := &bytecodeUpvalue{
			name:    name,
			index:   uint16(len(c.upvalues)),
			upIndex: local.index,
			local:   local,
			kind:    upvalueOwnLocal,
		}
		c.upvalues = append(c.upvalues, upvalue)
		local.hasUpvalue = true
	}

	generic := typ.(*types.Generic)
	var immutable bool
	if generic.Namespace.Name() == "Std::ImmutableBox" {
		immutable = true
	}

	c.emitBoxLocal(loc.StartPos.Line, local.index, immutable)
}

func (c *BytecodeCompiler) compileBoxOfExpressionNode(node *ast.BoxOfExpressionNode) {
	expression := node.Expression
exprSwitch:
	switch n := expression.(type) {
	case *ast.MacroArgumentNode:
		expression = n.Expression
		goto exprSwitch
	case *ast.PublicIdentifierNode:
		c.compileBoxOfLocal(n.Value, c.typeOf(node), node.Location())
	case *ast.PrivateIdentifierNode:
		c.compileBoxOfLocal(n.Value, c.typeOf(node), node.Location())
	case *ast.PublicInstanceVariableNode:
		c.compileBoxOfInstanceVariable(node, n)
	default:
		c.addFailure(fmt.Sprintf("cannot take the address of: `%s`", node.Expression.Inspect()), node.Location())
	}
}

func (c *BytecodeCompiler) compileBoxOfInstanceVariable(node *ast.BoxOfExpressionNode, ivarNode *ast.PublicInstanceVariableNode) {
	location := ivarNode.Location()
	ivarName := value.ToSymbol(ivarNode.Value)
	typ := c.typeOf(node)
	self := c.checker.SelfType()

	generic := typ.(*types.Generic)
	var immutable bool
	if generic.Namespace.Name() == "Std::ImmutableBox" {
		immutable = true
	}

	switch self := self.(type) {
	case types.NamespaceWithIvarIndices:
		ivarIndices := self.IvarIndices()
		index := ivarIndices.GetIndex(ivarName.Id)
		c.emitSmallInt(value.SmallInt(index), location)

		var callInfo *vm.CallSiteInfo
		if immutable {
			callInfo = vm.NewCallSiteInfo(
				value.ToSymbol(symbol.ReservedIdentifierName("immutable_box_of_ivar_index")),
				1,
			)
		} else {
			callInfo = vm.NewCallSiteInfo(
				value.ToSymbol(symbol.ReservedIdentifierName("box_of_ivar_index")),
				1,
			)
		}
		c.emitCallMethod(callInfo, location, false)
	default:
		c.emitValue(ivarName.ToValue(), location)

		var callInfo *vm.CallSiteInfo
		if immutable {
			callInfo = vm.NewCallSiteInfo(
				value.ToSymbol(symbol.ReservedIdentifierName("immutable_box_of_ivar_name")),
				1,
			)
		} else {
			callInfo = vm.NewCallSiteInfo(
				value.ToSymbol(symbol.ReservedIdentifierName("box_of_ivar_name")),
				1,
			)
		}
		c.emitCallMethod(callInfo, location, false)
	}
}

func (c *BytecodeCompiler) compileUnaryExpressionNode(node *ast.UnaryExpressionNode) {
	if c.resolveAndEmit(node) {
		return
	}
	c.compileNodeWithResult(node.Right)
	rightType := c.typeOf(node.Right)

	switch node.Op.Type {
	case token.PLUS:
		if c.checker.IsSubtype(rightType, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(node.Location().StartPos.Line, bytecode.UNARY_PLUS)
			return
		}

		c.compileCallMethod(
			c.typeOf(node.Right),
			value.S(symbol.OpUnaryPlus),
			0,
			node.Location(),
			false,
		)
	case token.LBITSHIFT:
		c.compileCallMethod(
			c.typeOf(node.Right),
			value.S(symbol.OpPop),
			0,
			node.Location(),
			false,
		)
	case token.MINUS:
		if c.checker.IsSubtype(rightType, c.checker.StdInt()) {
			c.emit(node.Location().StartPos.Line, bytecode.NEGATE_INT)
			return
		}
		if c.checker.IsSubtype(rightType, c.checker.StdFloat()) {
			c.emit(node.Location().StartPos.Line, bytecode.NEGATE_FLOAT)
			return
		}
		if c.checker.IsSubtype(rightType, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(node.Location().StartPos.Line, bytecode.NEGATE)
			return
		}

		c.compileCallMethod(
			c.typeOf(node.Right),
			value.S(symbol.OpNegate),
			0,
			node.Location(),
			false,
		)
	case token.BANG:
		// logical not
		c.emit(node.Location().StartPos.Line, bytecode.NOT)
	case token.TILDE:
		// binary negation
		if c.checker.IsSubtype(rightType, c.checker.Std(symbol.S_BuiltinNumeric)) {
			c.emit(node.Location().StartPos.Line, bytecode.BITWISE_NOT)
			return
		}

		c.compileCallMethod(
			c.typeOf(node.Right),
			value.S(symbol.OpBitwiseNot),
			0,
			node.Location(),
			false,
		)
	case token.AND:
		// get singleton class
		c.emit(node.Location().StartPos.Line, bytecode.GET_SINGLETON)
	default:
		c.addFailure(fmt.Sprintf("unknown unary operator: %s", node.Op.String()), node.Location())
	}
}

// Emit an instruction that jumps forward with a placeholder offset.
// Returns the offset of placeholder value that has to be patched.
func (c *BytecodeCompiler) emitJump(line int, op bytecode.OpCode) int {
	c.emit(line, op, 0xff, 0xff)
	return c.nextInstructionOffset() - 2
}

// Emit an instruction that yields a value.
// Provide `nil` as the value when the yielded value is already
// on the stack.
func (c *BytecodeCompiler) emitYield(location *position.Location, value ast.Node) {
	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}

	if value != nil {
		c.compileNodeWithResult(value)
	}

	c.emit(location.EndPos.Line, bytecode.YIELD)
}

// Emit an instruction that returns a value.
// Provide `nil` as the value when the returned value is already
// on the stack.
func (c *BytecodeCompiler) emitReturn(location *position.Location, value ast.Node) {
	if c.mode == breakpointBytecodeCompilerMode {
		switch c.lastOpCode {
		case bytecode.RETURN_FINALLY, bytecode.YIELD:
			return
		}

		if value != nil {
			c.compileNodeWithResult(value)
		}
		if c.isNestedInFinally() {
			c.emit(location.EndPos.Line, bytecode.RETURN_FINALLY)
		} else {
			c.emit(location.EndPos.Line, bytecode.YIELD)
		}
	}

	switch c.lastOpCode {
	case bytecode.RETURN, bytecode.RETURN_FIRST_ARG,
		bytecode.RETURN_SELF, bytecode.RETURN_FINALLY:
		return
	}

	if c.isGenerator {
		c.emitYield(location, value)
		c.emit(location.EndPos.Line, bytecode.STOP_ITERATION)
		return
	}

	if c.isREPL {
		c.emit(location.EndPos.Line, bytecode.CHECK_ABORT)
	}

	switch c.mode {
	case setterMethodBytecodeCompilerMode:
		if value != nil {
			c.compileNodeWithResult(value)
		}
		c.emit(location.EndPos.Line, bytecode.POP)
		if c.isNestedInFinally() {
			c.emit(location.EndPos.Line, bytecode.GET_LOCAL8, 1)
			c.emit(location.EndPos.Line, bytecode.RETURN_FINALLY)
		} else {
			c.emit(location.EndPos.Line, bytecode.RETURN_FIRST_ARG)
		}
	case initMethodBytecodeCompilerMode:
		if value != nil {
			c.compileNodeWithResult(value)
		}
		c.emit(location.EndPos.Line, bytecode.POP)
		if c.isNestedInFinally() {
			c.emit(location.EndPos.Line, bytecode.SELF)
			c.emit(location.EndPos.Line, bytecode.RETURN_FINALLY)
		} else {
			c.emit(location.EndPos.Line, bytecode.RETURN_SELF)
		}
	case namespaceBytecodeCompilerMode:
		if value != nil {
			c.compileNodeWithResult(value)
		}
		if c.lastOpCode != bytecode.NIL {
			c.emit(location.EndPos.Line, bytecode.POP)
			c.emit(location.EndPos.Line, bytecode.NIL)
		}
		if c.isNestedInFinally() {
			c.emit(location.EndPos.Line, bytecode.RETURN_FINALLY)
		} else {
			c.emit(location.EndPos.Line, bytecode.RETURN)
		}
	default:
		if value != nil {
			c.compileNodeWithResult(value)
		}
		if c.isNestedInFinally() {
			c.emit(location.EndPos.Line, bytecode.RETURN_FINALLY)
		} else {
			c.emit(location.EndPos.Line, bytecode.RETURN)
		}
	}
}

func (c *BytecodeCompiler) emitFinalReturn(location *position.Location, value ast.Node) {
	if !c.isGenerator {
		c.emitReturn(location, value)
		return
	}

	if c.lastOpCode == bytecode.STOP_ITERATION {
		c.emit(location.StartPos.Line, bytecode.LOOP, 0, 4) // 3 bytes for LOOP + 1 byte for STOP_ITERATION
		return
	}

	c.emitYield(location, value)
	start := c.nextInstructionOffset()
	c.emit(location.EndPos.Line, bytecode.STOP_ITERATION)
	c.emitLoop(location, start)
}

// Emit an instruction that jumps back to the given Bytecode offset.
func (c *BytecodeCompiler) emitLoop(location *position.Location, startOffset int) {
	c.emit(location.EndPos.Line, bytecode.LOOP)

	offset := c.nextInstructionOffset() - startOffset + 2
	if offset > math.MaxUint16 {
		c.addFailure(
			fmt.Sprintf("too many bytes to jump backward: %d", math.MaxUint16),
			location,
		)
	}

	c.emitUint16(uint16(offset))
}

// Overwrite the placeholder operand of a jump instruction
func (c *BytecodeCompiler) patchJumpWithTarget(target int, offset int, location *position.Location) {
	if target > math.MaxUint16 {
		c.addFailure(
			fmt.Sprintf("too many bytes to jump over: %d", target),
			location,
		)
		return
	}

	c.bytecode.Instructions[offset] = byte((target >> 8) & 0xff)
	c.bytecode.Instructions[offset+1] = byte(target & 0xff)
}

// Overwrite the placeholder operand of a jump instruction
func (c *BytecodeCompiler) patchJump(offset int, location *position.Location) {
	target := c.nextInstructionOffset() - offset - 2
	c.patchJumpWithTarget(target, offset, location)
}

// Emit an instruction that sets a local variable or value
func (c *BytecodeCompiler) emitSetLocal(line int, index uint16, valueIsIgnored bool) expressionResult {
	if valueIsIgnored {
		c.emitSetLocalPop(line, index)
		return expressionCompiledWithoutResult
	} else {
		c.emitSetLocalNoPop(line, index)
		return expressionCompiled
	}
}

// Emit an instruction that sets a local variable or value without popping it
func (c *BytecodeCompiler) emitSetLocalNoPop(line int, index uint16) {
	c.emit(line, bytecode.DUP)
	c.emitSetLocalPop(line, index)
}

// Emit an instruction that sets a local variable or value.
func (c *BytecodeCompiler) emitSetLocalPop(line int, index uint16) {
	switch index {
	case 1:
		c.emit(line, bytecode.SET_LOCAL_1)
		return
	case 2:
		c.emit(line, bytecode.SET_LOCAL_2)
		return
	case 3:
		c.emit(line, bytecode.SET_LOCAL_3)
		return
	case 4:
		c.emit(line, bytecode.SET_LOCAL_4)
		return
	}

	if index > math.MaxUint8 {
		c.emit(line, bytecode.SET_LOCAL16)
		c.emitUint16(index)
		return
	}

	c.emit(line, bytecode.SET_LOCAL8, byte(index))
}

// Emit an instruction that creates a box for a local variable/value.
func (c *BytecodeCompiler) emitBoxLocal(line int, index uint16, immutable bool) {
	if index > math.MaxUint8 {
		c.emit(line, bytecode.BOX_LOCAL16)
		c.emitUint16(index)
		if immutable {
			c.emitByte(1)
		} else {
			c.emitByte(0)
		}
		return
	}

	c.emit(line, bytecode.BOX_LOCAL8, byte(index))
	if immutable {
		c.emitByte(1)
	} else {
		c.emitByte(0)
	}
}

// Emit an instruction that gets the value of a local.
func (c *BytecodeCompiler) emitGetLocal(line int, index uint16) {
	switch index {
	case 1:
		c.emit(line, bytecode.GET_LOCAL_1)
		return
	case 2:
		c.emit(line, bytecode.GET_LOCAL_2)
		return
	case 3:
		c.emit(line, bytecode.GET_LOCAL_3)
		return
	case 4:
		c.emit(line, bytecode.GET_LOCAL_4)
		return
	}

	if index > math.MaxUint8 {
		c.emit(line, bytecode.GET_LOCAL16)
		c.emitUint16(index)
		return
	}

	c.emit(line, bytecode.GET_LOCAL8, byte(index))
}

// Emit an instruction that sets an upvalue.
func (c *BytecodeCompiler) emitSetUpvalue(line int, index uint16, valueIsIgnored bool) expressionResult {
	if valueIsIgnored {
		c.emitSetUpvaluePop(line, index)
		return expressionCompiledWithoutResult
	} else {
		c.emitSetUpvalueNoPop(line, index)
		return expressionCompiled
	}
}

// Emit an instruction that sets an upvalue.
func (c *BytecodeCompiler) emitSetUpvaluePop(line int, index uint16) {
	switch index {
	case 0:
		c.emit(line, bytecode.SET_UPVALUE_0)
		return
	case 1:
		c.emit(line, bytecode.SET_UPVALUE_1)
		return
	}

	if index > math.MaxUint8 {
		c.emit(line, bytecode.SET_UPVALUE16)
		c.emitUint16(index)
		return
	}

	c.emit(line, bytecode.SET_UPVALUE8, byte(index))
}

// Emit an instruction that sets an upvalue without popping it.
func (c *BytecodeCompiler) emitSetUpvalueNoPop(line int, index uint16) {
	c.emit(line, bytecode.DUP)
	c.emitSetUpvaluePop(line, index)
}

// Emit an instruction that gets the value of an upvalue.
func (c *BytecodeCompiler) emitGetUpvalue(line int, index uint16) {
	switch index {
	case 0:
		c.emit(line, bytecode.GET_UPVALUE_0)
		return
	case 1:
		c.emit(line, bytecode.GET_UPVALUE_1)
		return
	}

	if index > math.MaxUint8 {
		c.emit(line, bytecode.GET_UPVALUE16)
		c.emitUint16(index)
		return
	}

	c.emit(line, bytecode.GET_UPVALUE8, byte(index))
}

// Emit an instruction that closes upvalues.
func (c *BytecodeCompiler) emitCloseUpvalues(line int, index uint16) {
	switch index {
	case 1:
		c.emit(line, bytecode.CLOSE_UPVALUES_TO_1)
		return
	case 2:
		c.emit(line, bytecode.CLOSE_UPVALUES_TO_2)
		return
	case 3:
		c.emit(line, bytecode.CLOSE_UPVALUES_TO_3)
		return
	}

	if index > math.MaxUint8 {
		c.emit(line, bytecode.CLOSE_UPVALUES_TO16)
		c.emitUint16(index)
		return
	}

	c.emit(line, bytecode.CLOSE_UPVALUES_TO8, byte(index))
}

// Emit an instruction that loads a value from the pool
func (c *BytecodeCompiler) emitAddValue(val value.Value, location *position.Location, opCode8, opCode16 bytecode.OpCode) int {
	id, size := c.bytecode.AddValue(val)
	switch size {
	case bytecode.UINT8_SIZE:
		c.bytecode.AddInstruction(location.StartPos.Line, opCode8, byte(id))
	case bytecode.UINT16_SIZE:
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(id))
		c.bytecode.AddInstruction(location.StartPos.Line, opCode16, bytes...)
	default:
		c.addFailure(
			fmt.Sprintf("value pool limit reached: %d", math.MaxUint16),
			location,
		)
		return -1
	}

	return id
}

// Emit an instruction that retrieves a constant
func (c *BytecodeCompiler) emitGetConst(val value.Symbol, location *position.Location) int {
	return c.emitAddValue(
		val.ToValue(),
		location,
		bytecode.GET_CONST8,
		bytecode.GET_CONST16,
	)
}

// Add a value to the value pool and emit appropriate bytecode.
func (c *BytecodeCompiler) emitLoadValue(val value.Value, location *position.Location) int {
	id, size := c.bytecode.AddValue(val)

	switch id {
	case 0:
		c.emit(location.StartPos.Line, bytecode.LOAD_VALUE_0)
		return id
	case 1:
		c.emit(location.StartPos.Line, bytecode.LOAD_VALUE_1)
		return id
	case 2:
		c.emit(location.StartPos.Line, bytecode.LOAD_VALUE_2)
		return id
	case 3:
		c.emit(location.StartPos.Line, bytecode.LOAD_VALUE_3)
		return id
	}

	switch size {
	case bytecode.UINT8_SIZE:
		c.bytecode.AddInstruction(location.StartPos.Line, bytecode.LOAD_VALUE8, byte(id))
	case bytecode.UINT16_SIZE:
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(id))
		c.bytecode.AddInstruction(location.StartPos.Line, bytecode.LOAD_VALUE16, bytes...)
	default:
		c.addFailure(
			fmt.Sprintf("value pool limit reached: %d", math.MaxUint16),
			location,
		)
		return -1
	}

	return id
}

// Emit an instruction that instantiates an object
func (c *BytecodeCompiler) emitInstantiate(args int, location *position.Location) {
	if args <= math.MaxUint8 {
		c.bytecode.AddInstruction(location.StartPos.Line, bytecode.INSTANTIATE8, byte(args))
		return
	}

	if args <= math.MaxUint16 {
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(args))
		c.bytecode.AddInstruction(location.StartPos.Line, bytecode.INSTANTIATE8, bytes...)
		return
	}

	c.addFailure(
		fmt.Sprintf("constructor argument limit reached: %d", math.MaxUint16),
		location,
	)
}

// Emit an instruction that sets the value of an instance variable
func (c *BytecodeCompiler) emitSetInstanceVariable(name value.Symbol, location *position.Location, valueIsIgnored bool) {
	if valueIsIgnored {
		c.emitSetInstanceVariablePop(name, location)
		return
	}

	c.emitSetInstanceVariableNoPop(name, location)
}

// Emit an instruction that sets the value of an instance variable and pops it
func (c *BytecodeCompiler) emitSetInstanceVariablePop(name value.Symbol, location *position.Location) {
	self := c.checker.SelfType()

	switch self := self.(type) {
	case types.NamespaceWithIvarIndices:
		index := self.IvarIndices().GetIndex(name.Id)
		c.emitSetInstanceVariableByIndex(index, location)
	default:
		c.emitSetInstanceVariableByName(name, location)
	}
}

// Emit an instruction that sets the value of an instance variable by its index
func (c *BytecodeCompiler) emitSetInstanceVariableByIndex(index int, location *position.Location) {
	line := location.StartPos.Line
	switch index {
	case 0:
		c.emit(line, bytecode.SET_IVAR_0)
		return
	case 1:
		c.emit(line, bytecode.SET_IVAR_1)
		return
	case 2:
		c.emit(line, bytecode.SET_IVAR_2)
		return
	}

	if index >= math.MinInt8 && index <= math.MaxInt8 {
		c.emit(line, bytecode.SET_IVAR8, byte(index))
		return
	}
	if index >= math.MinInt16 && index <= math.MaxInt16 {
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(index))
		c.emit(line, bytecode.SET_IVAR16, bytes...)
		return
	}

	c.addFailure(
		fmt.Sprintf("too big instance variable index: %d", index),
		location,
	)
}

// Emit an instruction that sets the value of an instance variable by name
func (c *BytecodeCompiler) emitSetInstanceVariableByName(name value.Symbol, location *position.Location) {
	id, size := c.bytecode.AddValue(name.ToValue())
	switch size {
	case bytecode.UINT8_SIZE, bytecode.UINT16_SIZE:
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(id))
		c.bytecode.AddInstruction(location.StartPos.Line, bytecode.SET_IVAR_NAME16, bytes...)
	default:
		c.addFailure(
			fmt.Sprintf("value pool limit reached: %d", math.MaxUint16),
			location,
		)
	}
}

// Emit an instruction that sets the value of an instance variable without popping
func (c *BytecodeCompiler) emitSetInstanceVariableNoPop(name value.Symbol, location *position.Location) {
	c.emit(location.StartPos.Line, bytecode.DUP)
	c.emitSetInstanceVariablePop(name, location)
}

func (c *BytecodeCompiler) emitGetInstanceVariable(name value.Symbol, location *position.Location) {
	self := c.checker.SelfType()
	switch self := self.(type) {
	case types.NamespaceWithIvarIndices:
		ivarIndices := self.IvarIndices()
		index := ivarIndices.GetIndex(name.Id)
		c.emitGetInstanceVariableByIndex(index, location)
	default:
		c.emitGetInstanceVariableByName(name, location)
	}
}

// Emit an instruction that reads the value of an instance variable by index.
func (c *BytecodeCompiler) emitGetInstanceVariableByIndex(index int, location *position.Location) {
	line := location.StartPos.Line
	switch index {
	case 0:
		c.emit(line, bytecode.GET_IVAR_0)
		return
	case 1:
		c.emit(line, bytecode.GET_IVAR_1)
		return
	case 2:
		c.emit(line, bytecode.GET_IVAR_2)
		return
	}

	if index >= math.MinInt8 && index <= math.MaxInt8 {
		c.emit(line, bytecode.GET_IVAR8, byte(index))
		return
	}
	if index >= math.MinInt16 && index <= math.MaxInt16 {
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(index))
		c.emit(line, bytecode.GET_IVAR16, bytes...)
		return
	}

	c.addFailure(
		fmt.Sprintf("too big instance variable index: %d", index),
		location,
	)
}

// Emit an instruction that reads the value of an instance variable by name.
func (c *BytecodeCompiler) emitGetInstanceVariableByName(name value.Symbol, location *position.Location) int {
	id, size := c.bytecode.AddValue(name.ToValue())
	switch size {
	case bytecode.UINT8_SIZE, bytecode.UINT16_SIZE:
		bytes := make([]byte, 2)
		binary.BigEndian.PutUint16(bytes, uint16(id))
		c.bytecode.AddInstruction(location.StartPos.Line, bytecode.GET_IVAR_NAME16, bytes...)
	default:
		c.addFailure(
			fmt.Sprintf("value pool limit reached: %d", math.MaxUint16),
			location,
		)
		return -1
	}

	return id
}

// Emit an instruction that calls the `call` method
func (c *BytecodeCompiler) emitCall(callInfo *vm.CallSiteInfo, location *position.Location) int {
	return c.emitAddValue(
		value.Ref(callInfo),
		location,
		bytecode.CALL8,
		bytecode.CALL16,
	)
}

func (c *BytecodeCompiler) compileCallMethod(receiverType types.Type, name value.Symbol, argCount int, loc *position.Location, tailCall bool) {
	var fallback bool
	var exact bool

	for {
		switch narrowReceiverType := receiverType.(type) {
		case *types.Exact:
			receiverType = narrowReceiverType.Type
			exact = true
			continue
		case types.Self:
			c.compileCallMethod(
				c.checker.SelfType(),
				name,
				argCount,
				loc,
				tailCall,
			)
			return
		case *types.SingletonClass:
			switch o := narrowReceiverType.AttachedObject.(type) {
			case *types.Class:
				if exact || o.Children.Len() == 0 {
					// singleton class has no children so method lookup can be static
					c.compileOptimisedCallMethod(
						receiverType,
						name,
						argCount,
						loc,
						tailCall,
					)
					return
				}
			default:
				// singleton classes of namespaces other that classes
				// cannot have children, therefore it is safe
				// to optimise method calls on them
				c.compileOptimisedCallMethod(
					receiverType,
					name,
					argCount,
					loc,
					tailCall,
				)
				return
			}

			c.emitCallMethod(
				vm.NewCallSiteInfo(name, argCount),
				loc,
				tailCall,
			)
			return
		case *types.Class:
			if exact || narrowReceiverType.Children.Len() == 0 {
				// class has no children so method lookup can be static
				c.compileOptimisedCallMethod(
					receiverType,
					name,
					argCount,
					loc,
					tailCall,
				)
				return
			}

			c.emitCallMethod(
				vm.NewCallSiteInfo(name, argCount),
				loc,
				tailCall,
			)
			return
		case *types.Module:
			c.compileOptimisedCallMethod(
				receiverType,
				name,
				argCount,
				loc,
				tailCall,
			)
			return
		case *types.Generic:
			switch n := narrowReceiverType.Namespace.(type) {
			case *types.Class:
				if exact || n.Children.Len() == 0 {
					c.compileOptimisedCallMethod(
						receiverType,
						name,
						argCount,
						loc,
						tailCall,
					)
					return
				}

			}

			c.emitCallMethod(
				vm.NewCallSiteInfo(name, argCount),
				loc,
				tailCall,
			)
			return
		default:
			if fallback {
				c.emitCallMethod(
					vm.NewCallSiteInfo(name, argCount),
					loc,
					tailCall,
				)
				return
			}

			fallback = true
			receiverType = receiverType.ToNonLiteral(c.checker.Env())
			continue
		}
	}
}

func (c *BytecodeCompiler) singletonName(namespaceName string) (string, bool) {
	if len(namespaceName) < 1 {
		return namespaceName, false
	}
	if namespaceName[0] != '&' {
		return namespaceName, false
	}

	return namespaceName[1:], true
}

func (c *BytecodeCompiler) compileOptimisedCallMethod(receiverType types.Type, name value.Symbol, argCount int, loc *position.Location, tailCall bool) {
	receiverNamespace, receiverIsNamespace := receiverType.(types.Namespace)
	if !receiverIsNamespace {
		c.emitCallMethod(
			vm.NewCallSiteInfo(name, argCount),
			loc,
			tailCall,
		)
		return
	}

	namespaceName := receiverNamespace.Name()
	namespaceName, isSingleton := c.singletonName(namespaceName)

	if namespace := value.GetConstant(value.ToSymbol(namespaceName)); namespace.IsNotUndefined() {
		var method value.Method
		switch n := namespace.AsReference().(type) {
		case *value.Class:
			if isSingleton {
				method = n.SingletonClass().LookupMethod(name)
			} else {
				method = n.LookupMethod(name)
			}
		case *value.Module:
			method = n.SingletonClass().LookupMethod(name)
		default:
			panic(fmt.Sprintf("invalid namespace for method lookup %T", n))
		}

		if method != nil {
			switch body := method.(type) {
			case *vm.BytecodeFunction:
				c.emitCallMethodBytecodePtr(
					vm.NewBytecodeCallSiteInfo(body, argCount, tailCall),
					loc,
				)
			case *vm.NativeMethod:
				c.emitCallMethodNativePtr(
					vm.NewNativeCallSiteInfo(body, argCount),
					loc,
				)
			default:
				c.emitCallMethod(
					vm.NewCallSiteInfo(name, argCount),
					loc,
					tailCall,
				)
			}
			return
		}
	}

	method := c.checker.GetMethod(receiverType, name.Id, nil)
	if method == nil {
		offset := c.nextInstructionOffset()
		callSiteIndex := c.emitCallMethod(
			vm.NewCallSiteInfo(name, argCount),
			loc,
			tailCall,
		)

		c.globalData.bytecode.callsToOptimise.Push(
			newBytecodeCall(
				name,
				c.bytecode,
				offset,
				receiverNamespace,
				argCount,
				callSiteIndex,
				tailCall,
			),
		)
		return
	}

	body := method.Body
	switch body := body.(type) {
	case *vm.BytecodeFunction:
		c.emitCallMethodBytecodePtr(
			vm.NewBytecodeCallSiteInfo(body, argCount, tailCall),
			loc,
		)
	case *vm.NativeMethod:
		c.emitCallMethodNativePtr(
			vm.NewNativeCallSiteInfo(body, argCount),
			loc,
		)
	case nil:
		offset := c.nextInstructionOffset()
		callSiteIndex := c.emitCallMethod(
			vm.NewCallSiteInfo(name, argCount),
			loc,
			tailCall,
		)

		c.globalData.bytecode.callsToOptimise.Push(
			newBytecodeCall(
				name,
				c.bytecode,
				offset,
				receiverNamespace,
				argCount,
				callSiteIndex,
				tailCall,
			),
		)
	default:
		c.emitCallMethod(
			vm.NewCallSiteInfo(name, argCount),
			loc,
			tailCall,
		)
	}
}

// Emit an instruction that calls a method
func (c *BytecodeCompiler) emitCallMethod(callInfo *vm.CallSiteInfo, location *position.Location, tailCall bool) int {
	if tailCall {
		return c.emitAddValue(
			value.Ref(callInfo),
			location,
			bytecode.CALL_METHOD_TCO8,
			bytecode.CALL_METHOD_TCO16,
		)
	}

	return c.emitAddValue(
		value.Ref(callInfo),
		location,
		bytecode.CALL_METHOD8,
		bytecode.CALL_METHOD16,
	)
}

// Emit an instruction that calls a native method
func (c *BytecodeCompiler) emitCallMethodNativePtr(callInfo *vm.NativeCallSiteInfo, location *position.Location) int {
	return c.emitAddValue(
		value.Ref(callInfo),
		location,
		bytecode.CALL_METHOD_NT8,
		bytecode.CALL_METHOD_NT16,
	)
}

// Emit an instruction that calls a bytecode method
func (c *BytecodeCompiler) emitCallMethodBytecodePtr(callInfo *vm.BytecodeCallSiteInfo, location *position.Location) int {
	return c.emitAddValue(
		value.Ref(callInfo),
		location,
		bytecode.CALL_METHOD_BC8,
		bytecode.CALL_METHOD_BC16,
	)
}

// Emit an instruction that calls the `next` method
func (c *BytecodeCompiler) emitCallNext(callInfo *vm.CallSiteInfo, location *position.Location) int {
	return c.emitAddValue(
		value.Ref(callInfo),
		location,
		bytecode.NEXT8,
		bytecode.NEXT16,
	)
}

// Emit an opcode with optional bytes.
func (c *BytecodeCompiler) emit(line int, op bytecode.OpCode, bytes ...byte) {
	c.secondToLastOpCode = c.lastOpCode
	c.lastOpCode = op
	c.bytecode.AddInstruction(line, op, bytes...)
}

func (c *BytecodeCompiler) emitByte(byt byte) {
	c.bytecode.AddBytes(byt)
}

func (c *BytecodeCompiler) emitUint16(n uint16) {
	c.bytecode.AppendUint16(n)
}

func (c *BytecodeCompiler) emitUint32(n uint32) {
	c.bytecode.AppendUint32(n)
}

func (c *BytecodeCompiler) enterScope(label string, typ bytecodeScopeType) {
	c.scopes = append(c.scopes, newBytecodeScope(label, typ))
}

// Close upvalues in the current scope
func (c *BytecodeCompiler) leaveScope(line int) {
	c.leaveScopeWithoutMutating(line)

	currentDepth := len(c.scopes) - 1
	varsToPop := len(c.scopes[currentDepth].localTable)
	c.lastLocalIndex -= varsToPop
	c.scopes[currentDepth] = nil
	c.scopes = c.scopes[:currentDepth]
}

// Close upvalues in the current scope.
// Allows you to emit the instructions to leave the same scope a few times,
// because it doesn't mutate the state of the compiler.
func (c *BytecodeCompiler) leaveScopeWithoutMutating(line int) {
	currentDepth := len(c.scopes) - 1
	c.closeUpvaluesInScope(line, c.scopes[currentDepth])
}

func (c *BytecodeCompiler) closeUpvaluesInCurrentScope(line int) {
	currentDepth := len(c.scopes) - 1
	c.closeUpvaluesInScope(line, c.scopes[currentDepth])
}

func (c *BytecodeCompiler) closeUpvaluesInScope(line int, scope *bytecodeScope) {
	lowestIndex := -1
	for _, local := range scope.localTable {
		if !local.hasUpvalue {
			continue
		}

		if lowestIndex == -1 || local.index < uint16(lowestIndex) {
			lowestIndex = int(local.index)
		}
	}

	if lowestIndex != -1 {
		c.emitCloseUpvalues(line, uint16(lowestIndex))
	}
}

func (c *BytecodeCompiler) getLocal(name string) *bytecodeLocal {
	varScope := c.scopes.last()
	return varScope.localTable[name]
}

// Register a local variable.
func (c *BytecodeCompiler) defineLocal(name string, location *position.Location) *bytecodeLocal {
	varScope := c.scopes.last()
	existingLocal, ok := varScope.localTable[name]
	if ok {
		if location == nil {
			return existingLocal
		}

		c.addFailure(
			fmt.Sprintf("a variable with this name has already been declared in this scope `%s`", name),
			location,
		)
		return nil
	}
	return c.defineVariableInScope(varScope, name, location)
}

func (c *BytecodeCompiler) addFailure(message string, loc *position.Location) {
	if loc == nil {
		return
	}

	c.Errors.AddFailure(
		message,
		loc,
	)
}

func (c *BytecodeCompiler) addWarning(message string, loc *position.Location) {
	if !env.ELKWARN || loc == nil {
		return
	}

	c.Errors.AddWarning(
		message,
		loc,
	)
}

// Register a local variable, reusing the variable with the same name that has already been defined in this scope.
func (c *BytecodeCompiler) defineLocalOverrideCurrentScope(name string, location *position.Location) *bytecodeLocal {
	varScope := c.scopes.last()
	if currentVar, ok := varScope.localTable[name]; ok {
		return currentVar
	}
	return c.defineVariableInScope(varScope, name, location)
}

func (c *BytecodeCompiler) defineVariableInScope(scope *bytecodeScope, name string, location *position.Location) *bytecodeLocal {
	if c.lastLocalIndex == math.MaxUint16 {
		c.addFailure(
			fmt.Sprintf("exceeded the maximum number of local variables (%d): %s", math.MaxUint16, name),
			location,
		)
		return nil
	}

	c.lastLocalIndex++
	if c.lastLocalIndex > c.maxLocalIndex {
		c.maxLocalIndex = c.lastLocalIndex
	}
	newVar := &bytecodeLocal{
		index: uint16(c.lastLocalIndex),
	}
	scope.localTable[name] = newVar
	return newVar
}

// Resolve a local variable and get its index.
func (c *BytecodeCompiler) resolveLocal(name string) (*bytecodeLocal, bool) {
	var localVal *bytecodeLocal
	var found bool
	for i := len(c.scopes) - 1; i >= 0; i-- {
		varScope := c.scopes[i]
		local, ok := varScope.localTable[name]
		if ok {
			localVal = local
			found = true
			break
		}
		if !c.unhygienic && varScope.typ == macroBoundaryBytecodeScopeType {
			break
		}
	}

	if !found {
		return localVal, false
	}

	return localVal, true
}
