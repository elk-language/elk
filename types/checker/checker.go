// Package checker implements the Elk type checker
package checker

import (
	"context"
	"fmt"
	"io"
	"iter"
	"maps"
	"math"
	"math/big"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/compiler"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/env"
	"github.com/elk-language/elk/ext"
	"github.com/elk-language/elk/lexer"
	"github.com/elk-language/elk/parser"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/position/diagnostic"
	"github.com/elk-language/elk/token"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
	"github.com/elk-language/elk/value/ivar"
	"github.com/elk-language/elk/value/symbol"
	"github.com/elk-language/elk/vm"
	"github.com/rivo/uniseg"
)

// Check the types of Elk source code ang generate bytecode
func CheckSource(sourceName string, source string, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, threadPool *vm.ThreadPool) (*vm.BytecodeFunction, diagnostic.DiagnosticList) {
	ast := parser.Parse(sourceName, source)
	err := ast.Diagnostics.DiagnosticList
	if len(err) > 0 {
		return nil, err
	}

	return CheckAST(sourceName, ast, globalEnv, flags, threadPool)
}

// Check the types of Elk source code and generate Go source
func CheckSourceNative(sourceName string, source string, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, output io.Writer, threadPool *vm.ThreadPool) (*compiler.GoCompiler, diagnostic.DiagnosticList) {
	ast := parser.Parse(sourceName, source)
	err := ast.Diagnostics.DiagnosticList
	if len(err) > 0 {
		return nil, err
	}

	return CheckASTNative(sourceName, ast, globalEnv, flags, output, threadPool)
}

// Check the types of an Elk AST and generate bytecode
func CheckAST(sourceName string, ast *ast.ProgramNode, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, threadPool *vm.ThreadPool) (*vm.BytecodeFunction, diagnostic.DiagnosticList) {
	checker := newChecker(sourceName, globalEnv, flags, nil, threadPool, false)
	cmp := checker.CheckProgram(ast)
	if cmp == nil {
		return nil, checker.AllDiagnostics()
	}
	return cmp.Bytecode(), checker.AllDiagnostics()
}

// Check the types of an Elk AST and generate Go source
func CheckASTNative(sourceName string, ast *ast.ProgramNode, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, output io.Writer, threadPool *vm.ThreadPool) (*compiler.GoCompiler, diagnostic.DiagnosticList) {
	checker := newChecker(sourceName, globalEnv, bitfield.BitField32FromBitFlag(flags.ToBitFlag()|GoCompilerFlag), output, threadPool, false)
	cmp := checker.CheckProgram(ast)
	if cmp == nil {
		return nil, checker.AllDiagnostics()
	}

	return cmp.(*compiler.GoCompiler), checker.AllDiagnostics()
}

// Check the types of an Elk file and generate bytecode
func CheckFile(fileName string, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, threadPool *vm.ThreadPool) (*vm.BytecodeFunction, diagnostic.DiagnosticList) {
	checker := newChecker(fileName, globalEnv, flags, nil, threadPool, false)
	cmp := checker.CheckFile(fileName)
	if cmp == nil {
		return nil, checker.AllDiagnostics()
	}
	return cmp.Bytecode(), checker.AllDiagnostics()
}

// Check the types of an Elk file and generate Go source
func CheckFileNative(fileName string, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, output io.Writer, threadPool *vm.ThreadPool) (*compiler.GoCompiler, diagnostic.DiagnosticList) {
	checker := newChecker(fileName, globalEnv, bitfield.BitField32FromBitFlag(GoCompilerFlag|flags.ToBitFlag()), output, threadPool, false)
	cmp := checker.CheckFile(fileName)
	if cmp == nil {
		return nil, checker.AllDiagnostics()
	}
	return cmp.(*compiler.GoCompiler), checker.AllDiagnostics()
}

func I(typ types.Type) string {
	return types.I(typ)
}

type mode uint8

const (
	topLevelMode mode = iota
	moduleMode
	classMode
	mixinMode
	interfaceMode
	singletonMode
	extendWhereMode
	methodMode
	macroMode
	initMode
	implicitInterfaceSubtypeMode
	namedGenericTypeDefinitionMode
	outputPositionTypeMode
	inputPositionTypeMode
	instanceVariableMode
	inheritanceMode // active when typechecking an included mixin, implemented interface, or superclass
	inferTypeArgumentMode
	methodCompatibilityInAlgebraicTypeMode
	valuePatternMode
	nilableValuePatternMode
	nilablePatternMode
	mutateLocalsInNarrowing // mutate local variables when doing narrowing, instead of creating shadow locals
	tryMode
	validTryMode
)

const (
	HeaderFlag    bitfield.BitFlag32 = 1 << iota // whether the currently checked file is an Elk header file `.elh`
	TestSuiteFlag                                // the checked code is part of a test suite
	TestFileFlag                                 // the checked code is a test file
	LSPFlag                                      // the typechecker is used by an LSP
	LSPDataFlag                                  // gather additional data for the LSP
	GoCompilerFlag
	BuiltinImportsProcessedFlag // indicates that builtin imports do not need to be processed
	MeasureTimeFlag
	inferClosureReturnTypeFlag
	inferClosureThrowTypeFlag
	generatorFlag
	unhygienicFlag
	inExpandedMacroFlag      // the checker is checking nodes inside an expanded macro
	inMacroArgumentFlag      // the checker is checking nodes inside a macro argument
	conditionFlag            // checked expression is a part of an if/unless condition
	definedMacrosFlag        // indicates that the typechecker has defined some macros
	replFlag                 // indicates the typechecker should check and compiler code incrementally (REPL)
	replAutocompleteFlag     // indicates the typechecker is used for autocomplete in the REPL
	hasDeferFlag             // indicates that defer is used in the current context eg. a function
	readonlyTypecheckingFlag // indicates that no state of the typechecker should be modified during typechecking
	ignoreFailureFlag        // dont change the state of the typechecker to failure on fail diagnostics
	LSPRecheckFlag           // LSP rechecks the file after a change
)

type phase uint8

const (
	initPhase phase = iota
	methodSignatureCheckPhase
	constantCheckPhase
	methodCheckPhase
	expressionPhase
)

// Holds the state of the type checking process
type Checker struct {
	*GlobalData
	Filename                   string // name of the current source file
	LSPData                    *LSPData
	Ctx                        context.Context
	globalDiagnostics          *diagnostic.SyncDiagnosticList // initial, global typechecking error list
	currentDiagnostics         *diagnostic.SyncDiagnosticList // list of typechecking errors for the current file
	runtimeEnv                 *types.GlobalEnvironment
	macroEnv                   *types.GlobalEnvironment
	returnType                 types.Type
	throwType                  types.Type
	selfType                   types.Type // the type of self
	macroAppendExpressionSlice []*macroAppendExpression
	macroAppendExpressionMap   map[string]*macroAppendExpression
	constantScopes             []*constantScope
	constantScopesCopyCache    []*constantScope
	methodScopes               []*methodScope
	methodScopesCopyCache      []*methodScope
	catchScopes                []catchScope
	localEnvs                  []*localEnvironment                            // stack of local environments containing variable and value declarations
	loops                      []*loop                                        // list of loops the current expression falls under
	namespacePlaceholders      []*types.NamespacePlaceholder                  // list of namespace placeholders, used when declaring a new namespace under another non-existent namespace, we keep track of these namespaces to make sure they get defined, otherwise we report errors
	constantPlaceholders       []*types.ConstantPlaceholder                   // list of constant/subtype placeholders, used in using statements
	methodPlaceholders         []*types.Method                                // list of method placeholders, used in using statements
	macroChecks                []macroCheckEntry                              // list of macros whose bodies have to be checked
	methodBodyChecks           []methodBodyCheckEntry                         // list of methods whose bodies have to be checked
	signatureChecks            *ds.OrderedMap[string, *[]signatureCheckEntry] // map of namespaces and their methods whose signatures have to be checked
	constantChecks             *constantDefinitionChecks
	typeDefinitionChecks       *typeDefinitionChecks
	methodCache                *concurrent.Slice[*types.Method] // used in constant definition checks, the list of methods used in the current constant declaration
	extensions                 *concurrent.Slice[*ext.Extension]
	method                     *types.Method
	namespacesWithIvars        *ds.OrderedMap[string, *namespaceWithIvarsData] // namespaces that declare instance variables
	macroCompiler              *compiler.BytecodeCompiler
	compiler                   compiler.Compiler
	output                     io.Writer
	threadPool                 *vm.ThreadPool
	flags                      bitfield.BitField32
	phase                      phase
	mode                       mode
}

// Instantiate a new Checker instance.
func newChecker(filename string, globalEnv *types.GlobalEnvironment, flags bitfield.BitField32, output io.Writer, threadPool *vm.ThreadPool, macro bool) *Checker {
	diagnostics := diagnostic.NewSyncDiagnosticList()
	globalData := NewGlobalData(NewDefaultASTCache())
	c := &Checker{
		Filename:           filename,
		returnType:         types.Void{},
		throwType:          types.Never{},
		mode:               topLevelMode,
		globalDiagnostics:  diagnostics,
		currentDiagnostics: diagnostics,
		localEnvs: []*localEnvironment{
			newLocalEnvironment(nil, defaultLocalEnvType, nil),
		},
		typeDefinitionChecks: newTypeDefinitionChecks(),
		constantChecks:       newConstantDefinitionChecks(),
		GlobalData:           globalData,
		signatureChecks:      ds.NewOrderedMap[string, *[]signatureCheckEntry](),
		methodCache:          concurrent.NewSlice[*types.Method](),
		extensions:           concurrent.NewSlice[*ext.Extension](),
		output:               output,
		threadPool:           threadPool,
		flags:                flags,
		Ctx:                  context.Background(),
	}
	if threadPool == nil {
		c.threadPool = vm.DefaultThreadPool
	}
	if globalEnv == nil {
		globalEnv = NewGlobalEnvironment()
	}

	if strings.HasSuffix(filename, ".test") {
		c.flags.SetFlag(TestFileFlag)
	}

	if macro {
		c.setMacroGlobalEnv(globalEnv)
	} else {
		c.setRuntimeGlobalEnv(globalEnv)
		c.macroEnv = types.NewGlobalEnvironment()
	}
	return c
}

// Instantiate a new Checker instance.
func New() *Checker {
	return newChecker("", nil, bitfield.BitField32{}, nil, vm.DefaultThreadPool, false)
}

func NewWithFlags(flags bitfield.BitField32) *Checker {
	return newChecker("", nil, flags, nil, vm.DefaultThreadPool, false)
}

func NewMacroChecker() *Checker {
	return newChecker("", nil, bitfield.BitField32{}, nil, vm.DefaultThreadPool, true)
}

// Checks whether any failures have been reported
func (c *Checker) IsFailure() bool {
	return c.state.Get() == FailureState
}

// Creates a list of diagnostics from all analysed files
func (c *Checker) AllDiagnostics() diagnostic.DiagnosticList {
	var list diagnostic.DiagnosticList

	for _, diagnostic := range c.globalDiagnostics.DiagnosticList {
		list = append(list, diagnostic)
	}

	for _, node := range c.ASTCache.AllASTs() {
		if node.Diagnostics == nil {
			continue
		}

		for _, diagnostic := range node.Diagnostics.DiagnosticList {
			list = append(list, diagnostic)
		}
	}

	return list
}

func (c *Checker) SelfType() types.Type {
	return c.selfType
}

func (c *Checker) IsREPLAutocomplete() bool {
	return c.flags.HasFlag(replAutocompleteFlag)
}

func (c *Checker) SetREPLAutocomplete(val bool) {
	if val {
		c.flags.SetFlag(replAutocompleteFlag)
	} else {
		c.flags.UnsetFlag(replAutocompleteFlag)
	}
}

func (c *Checker) IsHeader() bool {
	return c.flags.HasFlag(HeaderFlag)
}

func (c *Checker) SetHeader(val bool) {
	if val {
		c.flags.SetFlag(HeaderFlag)
	} else {
		c.flags.UnsetFlag(HeaderFlag)
	}
}

func (c *Checker) HasNativeGoCompiler() bool {
	return c.flags.HasFlag(GoCompilerFlag)
}

func (c *Checker) IsREPL() bool {
	return c.flags.HasFlag(replFlag)
}

func (c *Checker) SetREPL(val bool) {
	if val {
		c.flags.SetFlag(replFlag)
	} else {
		c.flags.UnsetFlag(replFlag)
	}
}

func (c *Checker) IsLSPRecheck() bool {
	return c.flags.HasFlag(LSPRecheckFlag)
}

func (c *Checker) SetLSPRecheck(val bool) {
	if val {
		c.flags.SetFlag(LSPRecheckFlag)
	} else {
		c.flags.UnsetFlag(LSPRecheckFlag)
	}
}

func (c *Checker) IsLSP() bool {
	return c.flags.HasFlag(LSPFlag)
}

func (c *Checker) SetLSP(val bool) {
	if val {
		c.flags.SetFlag(LSPFlag)
	} else {
		c.flags.UnsetFlag(LSPFlag)
	}
}

func (c *Checker) HasLSPData() bool {
	return c.flags.HasFlag(LSPDataFlag)
}

func (c *Checker) SetHasLSPData(val bool) {
	if val {
		c.flags.SetFlag(LSPDataFlag)
	} else {
		c.flags.UnsetFlag(LSPDataFlag)
	}
}

func (c *Checker) hasDefer() bool {
	return c.flags.HasFlag(hasDeferFlag)
}

func (c *Checker) setHasDefer(val bool) {
	if val {
		c.flags.SetFlag(hasDeferFlag)
	} else {
		c.flags.UnsetFlag(hasDeferFlag)
	}
}

func (c *Checker) AreBuiltinImportsProcessed() bool {
	return c.flags.HasFlag(BuiltinImportsProcessedFlag)
}

func (c *Checker) SetBuiltinImportsProcessed(val bool) {
	if val {
		c.flags.SetFlag(BuiltinImportsProcessedFlag)
	} else {
		c.flags.UnsetFlag(BuiltinImportsProcessedFlag)
	}
}

func (c *Checker) ignoresFailure() bool {
	return c.flags.HasFlag(ignoreFailureFlag)
}

func (c *Checker) setIgnoresFailure(val bool) {
	if val {
		c.flags.SetFlag(ignoreFailureFlag)
	} else {
		c.flags.UnsetFlag(ignoreFailureFlag)
	}
}

func (c *Checker) isReadonly() bool {
	return c.flags.HasFlag(readonlyTypecheckingFlag)
}

func (c *Checker) setReadonly(val bool) {
	if val {
		c.flags.SetFlag(readonlyTypecheckingFlag)
	} else {
		c.flags.UnsetFlag(readonlyTypecheckingFlag)
	}
}

func (c *Checker) HasMeasureTime() bool {
	return c.flags.HasFlag(MeasureTimeFlag)
}

func (c *Checker) InTestSuite() bool {
	return c.flags.HasFlag(TestSuiteFlag)
}

func (c *Checker) InTestFile() bool {
	return c.flags.HasFlag(TestFileFlag)
}

func (c *Checker) SetMeasureTime(val bool) {
	if val {
		c.flags.SetFlag(MeasureTimeFlag)
	} else {
		c.flags.UnsetFlag(MeasureTimeFlag)
	}
}

func (c *Checker) isGenerator() bool {
	return c.flags.HasFlag(generatorFlag)
}

func (c *Checker) setGenerator(val bool) {
	if val {
		c.flags.SetFlag(generatorFlag)
	} else {
		c.flags.UnsetFlag(generatorFlag)
	}
}

func (c *Checker) isUnhygienic() bool {
	return c.flags.HasFlag(unhygienicFlag)
}

func (c *Checker) setUnhygienic(val bool) {
	if val {
		c.flags.SetFlag(unhygienicFlag)
	} else {
		c.flags.UnsetFlag(unhygienicFlag)
	}
}

func (c *Checker) DefinedMacros() bool {
	return c.flags.HasFlag(definedMacrosFlag)
}

func (c *Checker) setDefinedMacros(val bool) {
	if val {
		c.flags.SetFlag(definedMacrosFlag)
	} else {
		c.flags.UnsetFlag(definedMacrosFlag)
	}
}

func (c *Checker) shouldInferClosureReturnType() bool {
	return c.flags.HasFlag(inferClosureReturnTypeFlag)
}

func (c *Checker) setInferClosureReturnType(val bool) {
	if val {
		c.flags.SetFlag(inferClosureReturnTypeFlag)
	} else {
		c.flags.UnsetFlag(inferClosureReturnTypeFlag)
	}
}

func (c *Checker) shouldInferClosureThrowType() bool {
	return c.flags.HasFlag(inferClosureThrowTypeFlag)
}

func (c *Checker) setInferClosureThrowType(val bool) {
	if val {
		c.flags.SetFlag(inferClosureThrowTypeFlag)
	} else {
		c.flags.UnsetFlag(inferClosureThrowTypeFlag)
	}
}

// Used in the REPL to typecheck and compile the input
func (c *Checker) CheckSourceREPL(sourceName string, source string, prepend []ast.StatementNode) (compiler.Compiler, diagnostic.DiagnosticList) {
	ast := parser.Parse(sourceName, source)
	err := ast.Diagnostics.DiagnosticList
	if len(err) > 0 {
		return nil, err
	}
	if len(prepend) > 0 {
		ast.Body = append(prepend, ast.Body...)
	}

	return c.CheckProgramREPL(sourceName, ast)
}

// Used in the REPL to typecheck the input for autocomplete
func (c *Checker) CheckSourceREPLAutocomplete(sourceName string, source string, prepend []ast.StatementNode) (*ast.ProgramNode, *ast.ProgramNode) {
	parsedNode := parser.Parse(sourceName, source)

	checkedNode := ast.DeepCopyGeneric(parsedNode)
	if len(prepend) > 0 {
		checkedNode.Body = append(prepend, checkedNode.Body...)
	}

	c.CheckProgramREPLAutocomplete(sourceName, checkedNode)
	return parsedNode, checkedNode
}

func (c *Checker) AddAST(sourceName string, node *ast.ProgramNode) {
	if node.Diagnostics.IsFailure() {
		c.state.Set(FailureState)
	}

	c.ASTCache.SetAST(sourceName, node)
}

// Used in the REPL to typecheck and compile the input
func (c *Checker) CheckProgramREPL(sourceName string, node *ast.ProgramNode) (compiler.Compiler, diagnostic.DiagnosticList) {
	node.LSPData = NewLSPData()
	c.AddAST(sourceName, node)

	// copy the global environment (classes, modules, mixins, methods, constants etc)
	// to restore it in case of errors
	envCopy := c.runtimeEnv.DeepCopyEnv()
	localEnvsCopy := c.deepCopyLocalEnvs(c.runtimeEnv, envCopy)
	constantScopesCopy := c.deepCopyConstantScopes(c.runtimeEnv, envCopy)
	methodScopesCopy := c.deepCopyMethodScopes(c.runtimeEnv, envCopy)
	c.methodScopesCopyCache = nil
	c.constantScopesCopyCache = nil
	prevDiagnostics := c.currentDiagnostics

	c.Filename = sourceName
	c.currentDiagnostics = node.Diagnostics
	c.methodBodyChecks = nil
	c.macroChecks = nil
	c.signatureChecks = ds.NewOrderedMap[string, *[]signatureCheckEntry]()
	c.setDefinedMacros(false)
	compiler := c.CheckProgram(node)
	c.currentDiagnostics = prevDiagnostics

	if c.IsFailure() {
		// restore the previous global environment if the code
		// did not compile
		c.setRuntimeGlobalEnv(envCopy)
		c.localEnvs = localEnvsCopy
		c.constantScopes = constantScopesCopy
		c.methodScopes = methodScopesCopy
	}

	if compiler == nil {
		return nil, c.AllDiagnostics()
	}
	return compiler, c.AllDiagnostics()
}

// Used in the REPL to typecheck the input for autocomplete
func (c *Checker) CheckProgramREPLAutocomplete(sourceName string, node *ast.ProgramNode) diagnostic.DiagnosticList {
	c.SetREPLAutocomplete(true)
	node.LSPData = NewLSPData()
	c.AddAST(sourceName, node)

	origEnv := c.runtimeEnv
	origLocalEnv := c.localEnvs
	origConstantScopes := c.constantScopes
	origMethodScopes := c.methodScopes
	origDiagnostics := c.currentDiagnostics

	// copy the global environment (classes, modules, mixins, methods, constants etc)
	// to restore it in case of errors
	envCopy := c.runtimeEnv.DeepCopyEnv()
	localEnvsCopy := c.deepCopyLocalEnvs(c.runtimeEnv, envCopy)
	constantScopesCopy := c.deepCopyConstantScopes(c.runtimeEnv, envCopy)
	methodScopesCopy := c.deepCopyMethodScopes(c.runtimeEnv, envCopy)
	c.methodScopesCopyCache = nil
	c.constantScopesCopyCache = nil

	c.setRuntimeGlobalEnv(envCopy)
	c.localEnvs = localEnvsCopy
	c.constantScopes = constantScopesCopy
	c.methodScopes = methodScopesCopy

	c.Filename = sourceName
	c.currentDiagnostics = node.Diagnostics
	c.methodBodyChecks = nil
	c.macroChecks = nil
	c.signatureChecks = ds.NewOrderedMap[string, *[]signatureCheckEntry]()
	c.setDefinedMacros(false)
	c.CheckProgram(node)

	// restore the previous global environment
	c.setRuntimeGlobalEnv(origEnv)
	c.localEnvs = origLocalEnv
	c.constantScopes = origConstantScopes
	c.methodScopes = origMethodScopes
	c.currentDiagnostics = origDiagnostics
	c.methodScopesCopyCache = nil
	c.constantScopesCopyCache = nil

	c.SetREPLAutocomplete(false)

	return c.AllDiagnostics()
}

// Used in the REPL to typecheck and compile the input to bytecode
func (c *Checker) CheckSourceREPLBytecode(sourceName string, source string, prepend []ast.StatementNode) (*vm.BytecodeFunction, diagnostic.DiagnosticList) {
	cmp, err := c.CheckSourceREPL(sourceName, source, prepend)
	if cmp == nil {
		return nil, err
	}

	return cmp.Bytecode(), err
}

// Used in the REPL to typecheck and compile the input to Go source code
func (c *Checker) CheckSourceREPLNative(sourceName string, source string, output io.Writer, prepend []ast.StatementNode) (*compiler.GoCompiler, diagnostic.DiagnosticList) {
	c.output = output
	cmp, err := c.CheckSourceREPL(sourceName, source, prepend)
	if cmp == nil {
		return nil, err
	}

	return cmp.(*compiler.GoCompiler), err
}

// Used to typecheck and compile breakpoint code
func (c *Checker) CheckBreakpointSource(sourceName string, source string, prepend []ast.StatementNode) (*vm.BytecodeFunction, diagnostic.DiagnosticList) {
	ast := parser.Parse(sourceName, source)
	err := ast.Diagnostics.DiagnosticList
	if err != nil {
		return nil, err
	}
	if len(prepend) > 0 {
		ast.Body = append(prepend, ast.Body...)
	}

	return c.CheckBreakpointNode(sourceName, ast)
}

func (c *Checker) CheckBreakpointNode(sourceName string, node *ast.ProgramNode) (*vm.BytecodeFunction, diagnostic.DiagnosticList) {
	c.AddAST(sourceName, node)

	// to restore it in case of errors
	localEnvsCopy := deepCloneLocalEnvsForBreakpoint(c.localEnvs)
	prevDiagnostics := c.currentDiagnostics

	c.Filename = sourceName
	c.currentDiagnostics = node.Diagnostics
	c.checkBreakpointProgram(node)

	if c.IsFailure() {
		// restore the previous local environment if the code
		// did not compile
		c.localEnvs = localEnvsCopy
	}

	c.currentDiagnostics = prevDiagnostics
	comp := c.compiler.(*compiler.BytecodeCompiler)
	fn := comp.Bytecode()
	comp.ResetBreakpoint()
	return fn, c.AllDiagnostics()
}

func (c *Checker) setRuntimeGlobalEnv(newEnv *types.GlobalEnvironment) {
	c.runtimeEnv = newEnv
	c.selfType = newEnv.StdSubtype(symbol.C_Object)
	c.resetRuntimeScopes()
}

func (c *Checker) resetRuntimeScopes() {
	c.constantScopes = []*constantScope{
		newConstantScope(c.runtimeEnv.Std(), nil),
		newLocalConstantScope(c.runtimeEnv.Root, nil),
	}
	c.constantScopesCopyCache = nil
	c.methodScopes = []*methodScope{
		newLocalMethodScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Kernel), nil),
		newUsingMethodScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Kernel), nil),
	}
	c.methodScopesCopyCache = nil
}

func (c *Checker) setMacroGlobalEnv(newEnv *types.GlobalEnvironment) {
	c.runtimeEnv = newEnv
	c.selfType = newEnv.StdSubtype(symbol.C_Macro)
	c.resetMacroScopes()
}

func (c *Checker) resetMacroScopes() {
	c.constantScopes = []*constantScope{
		newConstantScope(c.runtimeEnv.Std(), nil),
		newLocalConstantScope(c.runtimeEnv.Root, nil),
		newUsingConstantScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Elk).MustSubtype(symbol.C_AST).(*types.Module), nil),
	}
	c.constantScopesCopyCache = nil

	c.methodScopes = []*methodScope{
		newLocalMethodScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Kernel), nil),
		newUsingMethodScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Kernel), nil),
	}
	c.methodScopesCopyCache = nil
}

func (c *Checker) doWithMacroScopes(fn func()) {
	prevConstScopes := c.constantScopes
	prevMethodScopes := c.methodScopes

	c.constantScopes = []*constantScope{
		newConstantScope(c.runtimeEnv.Std(), nil),
		newLocalConstantScope(c.runtimeEnv.Root, nil),
		newUsingConstantScope(c.StdAST(), nil),
	}
	c.constantScopesCopyCache = nil

	c.methodScopes = []*methodScope{
		newLocalMethodScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Kernel), nil),
		newUsingMethodScope(c.runtimeEnv.StdSubtypeModule(symbol.C_Kernel), nil),
	}
	c.methodScopesCopyCache = nil

	fn()

	c.constantScopes = prevConstScopes
	c.constantScopesCopyCache = nil
	c.methodScopes = prevMethodScopes
	c.methodScopesCopyCache = nil
}

func (c *Checker) checkNamespacePlaceholders() {
	for _, placeholder := range c.namespacePlaceholders {
		replacement := placeholder.Namespace
		if _, ok := replacement.(*types.ModulePlaceholder); !ok {
			continue
		}

		for _, location := range placeholder.Locations.Slice {
			c.addFailureWithLocation(
				fmt.Sprintf("undefined namespace `%s`", lexer.Colorize(placeholder.Name())),
				location,
			)
		}
		placeholder.Locations.Slice = nil
	}

	c.namespacePlaceholders = nil
}

func (c *Checker) resetLocalEnvs() {
	c.localEnvs = []*localEnvironment{newLocalEnvironment(nil, defaultLocalEnvType, nil)}
}

func (c *Checker) initExtensions() {
	if c.extensions == nil {
		return
	}

	c.runtimeEnv.Init = true
	for _, extension := range c.extensions.Slice {
		extension.Init(c)
	}
	c.runtimeEnv.Init = false
}

func (c *Checker) resetExtensions() {
	c.extensions = concurrent.NewSlice[*ext.Extension]()
}

func (c *Checker) checkBuiltinImports(node *ast.ProgramNode, wg *sync.WaitGroup) {
	if c.IsHeader() || c.AreBuiltinImportsProcessed() {
		return
	}

	builtinPaths := c.resolveImportPath("builtin/**/*.elk", "", node.Location())
	node.ImportPaths = append(node.ImportPaths, builtinPaths...)
	c.checkImportPaths(builtinPaths, wg, node.Location(), true)
	if c.InTestSuite() {
		testPaths := c.resolveImportPath("std/test", "", node.Location())
		node.ImportPaths = append(node.ImportPaths, testPaths...)
		c.checkImportPaths(testPaths, wg, node.Location(), true)
	}
	c.SetBuiltinImportsProcessed(true)
}

func (c *Checker) populateLSPData(node *ast.ProgramNode) {
	if node.LSPData == nil && c.IsLSP() {
		node.LSPData = NewLSPData()
	}

	if node.LSPData != nil {
		c.LSPData = node.LSPData.(*LSPData)
		for _, localEnv := range c.localEnvs {
			c.LSPData.localEnvs.Push(localEnv)
		}
		for _, constScope := range c.constantScopes {
			c.LSPData.constantScopes.Push(constScope)
		}
		for _, methodScope := range c.methodScopes {
			c.LSPData.methodScopes.Push(methodScope)
		}
	}
}

func (c *Checker) ctxDone() bool {
	select {
	case <-c.Ctx.Done():
		return true
	default:
		return false
	}
}

func (c *Checker) RecheckFileForLSP(node *ast.ProgramNode) {
	c.state.Set(SuccessState)
	c.LSPData = NewLSPData()
	c.methodBodyChecks = nil
	c.macroChecks = nil
	c.resetLocalEnvs()
	c.signatureChecks = ds.NewOrderedMap[string, *[]signatureCheckEntry]()

	c.phase = initPhase
	c.populateLSPData(node)

	c.LSPData.ResetHashInput()

	c.recheckImportsForFile(c.Filename, node)
	c.hoistNamespaceDefinitionsAndMacrosInFile(c.Filename, node)
	if c.ctxDone() {
		return
	}

	c.checkMacros()
	c.checkTypeDefinitionsForMacros()
	if c.ctxDone() {
		return
	}

	c.expandTopLevelMacrosInFile(c.Filename, node)

	c.checkNamespacePlaceholders()
	c.checkTypeDefinitions()
	if c.ctxDone() {
		return
	}

	c.namespacesWithIvars = ds.NewOrderedMap[string, *namespaceWithIvarsData]()
	c.hoistMethodDefinitionsInFile(c.Filename, node)
	if c.ctxDone() {
		return
	}

	c.phase = methodSignatureCheckPhase
	c.checkAllSignatures()

	c.checkConstantPlaceholders()
	c.checkMethodPlaceholders()
	if c.ctxDone() {
		return
	}

	c.checkConstants()
	c.checkMethodBodies()

	c.checkClassesWithIvars(node.Location())

	c.checkMethodsInConstants()
	if c.ctxDone() {
		return
	}

	c.phase = expressionPhase
	c.checkExpressionsInFile(c.Filename, node)

	if c.IsFailure() {
		node.State = ast.FAILED_CHECK
	}
}

func (c *Checker) CheckProgram(node *ast.ProgramNode) compiler.Compiler {
	var wg sync.WaitGroup

	c.phase = initPhase
	c.populateLSPData(node)
	c.checkBuiltinImports(node, &wg)
	if c.ctxDone() {
		return nil
	}

	// parse all files of the project concurrently
	c.checkImportsForFile(c.Filename, node, &wg)
	wg.Wait()
	if c.ctxDone() {
		return nil
	}

	c.initExtensions()
	if c.ctxDone() {
		return nil
	}

	c.initMacroCompiler(node.Location())
	c.hoistNamespaceDefinitionsAndMacrosInFile(c.Filename, node)
	if c.ctxDone() {
		return nil
	}

	c.checkMacros()
	c.checkTypeDefinitionsForMacros()
	if c.ctxDone() {
		return nil
	}

	// expand top-level macros
	c.expandTopLevelMacrosInFile(c.Filename, node)
	if c.ctxDone() {
		return nil
	}

	c.checkNamespacePlaceholders()
	c.initGlobalEnvCompiler(node.Location())
	c.checkTypeDefinitions()
	if c.ctxDone() {
		return nil
	}

	c.switchToMainCompiler()
	c.namespacesWithIvars = ds.NewOrderedMap[string, *namespaceWithIvarsData]()
	c.hoistMethodDefinitionsInFile(c.Filename, node)
	if c.ctxDone() {
		return nil
	}

	c.phase = methodSignatureCheckPhase
	c.checkAllSignatures()

	c.assignIvarIndices(node.Location())
	methodCompiler, offset := c.initMethodCompiler(node.Location())
	c.checkConstantPlaceholders()
	c.checkMethodPlaceholders()
	if c.ctxDone() {
		return nil
	}

	c.checkConstants()
	c.checkMethodBodies()
	if c.ctxDone() {
		return nil
	}

	c.compileMethods(methodCompiler, offset, node.Location())
	if c.ctxDone() {
		return nil
	}

	c.checkClassesWithIvars(node.Location())

	c.checkMethodsInConstants()
	if c.ctxDone() {
		return nil
	}

	c.phase = expressionPhase
	c.checkExpressionsInFile(c.Filename, node)

	if c.IsFailure() {
		node.State = ast.FAILED_CHECK
	}
	if !c.shouldCompile() {
		return nil
	}
	return c.compiler
}

func (c *Checker) checkBreakpointProgram(node *ast.ProgramNode) compiler.Compiler {
	// expand top-level macros
	c.expandTopLevelMacrosInFile(c.Filename, node)

	c.phase = expressionPhase
	c.checkExpressionsInFile(c.Filename, node)

	return c.compiler
}

func (c *Checker) CheckMacroExpression(node ast.ExpressionNode) *compiler.BytecodeCompiler {
	compiler := compiler.CreateBytecodeCompiler(nil, c, node.Location(), c.currentDiagnostics, c.IsREPL())
	c.compiler = compiler

	node = c.checkExpression(node)
	compiler.CompileExpression(node)
	return compiler
}

// Compile method definitions
func (c *Checker) compileMethods(methodCompiler compiler.Compiler, offset int, location *position.Location) {
	if methodCompiler == nil {
		return
	}
	methodCompiler.CompileMethods(location, offset)
}

// Whether the typechecker should compile the checked code
func (c *Checker) shouldCompile() bool {
	return !c.IsHeader() && !c.IsREPLAutocomplete() && !c.IsLSP() && c.compiler != nil && !c.IsFailure()
}

func (c *Checker) shouldCompileMacro() bool {
	return !c.IsHeader() && c.macroCompiler != nil && !c.IsFailure()
}

// Create a new compiler that will define all methods
func (c *Checker) initMethodCompiler(location *position.Location) (compiler.Compiler, int) {
	if c.IsLSP() || c.IsHeader() || c.IsREPLAutocomplete() || c.IsFailure() {
		return nil, 0
	}
	return c.compiler.InitMethodCompiler(location)
}

func (c *Checker) switchToMainCompiler() {
	if !c.shouldCompile() {
		return
	}

	c.compiler.FinishGlobalEnvCompiler()
	c.compiler = c.compiler.Parent()
}

// Create a new macro compiler
func (c *Checker) initMacroCompiler(location *position.Location) {
	if c.IsHeader() {
		return
	}

	c.macroCompiler = compiler.CreateBytecodeCompiler(nil, c, location, c.currentDiagnostics, c.IsREPL())
}

// Create a new compiler and emit bytecode
// that creates all classes/mixins/modules/interfaces
func (c *Checker) initGlobalEnvCompiler(location *position.Location) {
	if c.IsHeader() || c.IsREPLAutocomplete() || c.IsLSP() {
		return
	}

	parent := c.compiler
	var mainCompiler compiler.Compiler
	if parent != nil {
		mainCompiler = parent.CreateMainCompiler(c, location, c.currentDiagnostics, c.output, c.IsREPL(), c.HasMeasureTime())
	} else if c.flags.HasFlag(GoCompilerFlag) {
		mainCompiler = compiler.CreateGoCompiler(nil, c, location, c.currentDiagnostics, c.output, c.HasMeasureTime(), c.InTestSuite())
	} else {
		mainCompiler = compiler.CreateBytecodeCompiler(nil, c, location, c.currentDiagnostics, c.IsREPL())
	}
	mainCompiler.InitMainCompiler(c.extensions.Slice)
	c.compiler = mainCompiler.InitGlobalEnv()

	c.resetExtensions()
}

// Assign instance variable indices to classes and modules
func (c *Checker) assignIvarIndices(loc *position.Location) {
	var offset int
	if c.shouldCompile() {
		var ivarCompiler compiler.Compiler
		ivarCompiler, offset = c.compiler.InitIvarIndicesCompiler(loc)
		c.compiler = ivarCompiler
	}

	for _, namespaceData := range c.namespacesWithIvars.All() {
		switch namespace := namespaceData.namespace.(type) {
		case *types.Class:
			c.assignIvarIndicesForNamespace(namespace)
		case *types.SingletonClass:
			c.assignIvarIndicesForNamespace(namespace)
		case *types.Module:
			c.assignIvarIndicesForNamespace(namespace)
		}
	}

	if c.shouldCompile() {
		c.compiler = c.compiler.FinishIvarIndicesCompiler(loc, offset)
	}
}

// Check if instance variable definitions in classes are valid
func (c *Checker) checkClassesWithIvars(loc *position.Location) {
	for _, namespaceData := range c.namespacesWithIvars.All() {
		switch namespace := namespaceData.namespace.(type) {
		case *types.Class:
			c.checkNonNilableInstanceVariableForClass(namespace, namespaceData.locations)
		}
	}

	c.namespacesWithIvars = nil
}

func (c *Checker) CheckFile(filename string) compiler.Compiler {
	c.state.Set(SuccessState)
	c.Filename = filename
	node, new, err := c.ASTCache.GetASTParse(filename)
	if err != nil {
		c.addFailure(
			fmt.Sprintf(
				"cannot read file: %s",
				filename,
			),
			c.newLocation(position.NewSpan(position.New(0, 1, 1), position.New(0, 1, 1))),
		)
	}

	if c.HasLSPData() && new {
		node.LSPData = NewLSPData()
	}

	return c.CheckProgram(node)
}

func (c *Checker) setIsHeaderForPath(filePath string) {
	if path.Ext(filePath) == ".elh" {
		c.SetHeader(true)
		c.runtimeEnv.Init = true
	} else {
		c.SetHeader(false)
		c.runtimeEnv.Init = false
	}
}

// Scans the AST of the project registering all namespaces, types and macro definitions.
// Type definitions that require other types (like classes with superclasses or mixins)
// are collected to a buffer and will be typechecked in a separate stage once all
// types of the project have been registered.
func (c *Checker) hoistNamespaceDefinitionsAndMacrosInFile(filename string, node *ast.ProgramNode) {
	if c.ctxDone() {
		return
	}

	node.State = ast.CHECKING_NAMESPACES

	if !c.IsLSPRecheck() {
		for _, importPath := range node.ImportPaths {
			importedAst := c.ASTCache.GetAST(importPath)
			if importedAst == nil {
				continue
			}
			switch importedAst.State {
			case ast.CHECKING_NAMESPACES, ast.CHECKED_NAMESPACES:
				continue
			}
			c.hoistNamespaceDefinitionsAndMacrosInFile(importPath, importedAst)
		}
	}

	prevFilename := c.Filename
	prevIsHeader := c.IsHeader()
	prevLSPData := c.LSPData
	prevDiagnostics := c.currentDiagnostics

	c.Filename = filename
	c.currentDiagnostics = node.Diagnostics
	c.setIsHeaderForPath(filename)
	if node.LSPData != nil {
		c.LSPData = node.LSPData.(*LSPData)
	}

	c.hoistNamespaceDefinitionsAndMacros(node.Body)

	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.SetHeader(prevIsHeader)
	c.LSPData = prevLSPData
	c.runtimeEnv.Init = false
	c.resetRuntimeScopes()

	node.State = ast.CHECKED_NAMESPACES
}

// Traverse the AST of the project registering all methods and constructors.
// Method definitions are collected in a buffer and their bodies
// will be checked in a later stage once all methods have been registered.
func (c *Checker) hoistMethodDefinitionsInFile(filename string, node *ast.ProgramNode) {
	if c.ctxDone() {
		return
	}

	node.State = ast.CHECKING_METHODS

	if !c.IsLSPRecheck() {
		for _, importPath := range node.ImportPaths {
			importedAst := c.ASTCache.GetAST(importPath)
			if importedAst == nil {
				continue
			}
			switch importedAst.State {
			case ast.CHECKING_METHODS, ast.CHECKED_METHODS:
				continue
			}
			c.hoistMethodDefinitionsInFile(importPath, importedAst)
		}
	}

	c.resetRuntimeScopes()
	prevFilename := c.Filename
	prevDiagnostics := c.currentDiagnostics
	prevIsHeader := c.IsHeader()
	prevLSPData := c.LSPData

	c.Filename = filename
	c.currentDiagnostics = node.Diagnostics
	c.setIsHeaderForPath(filename)
	if node.LSPData != nil {
		c.LSPData = node.LSPData.(*LSPData)
	}

	c.hoistMethodDefinitions(node.Body)

	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.SetHeader(prevIsHeader)
	c.LSPData = prevLSPData
	c.runtimeEnv.Init = false

	node.State = ast.CHECKED_METHODS
}

// Check top level code in a file
func (c *Checker) checkExpressionsInFile(filename string, node *ast.ProgramNode) {
	if c.ctxDone() {
		return
	}

	node.State = ast.CHECKING_EXPRESSIONS

	if !c.IsLSPRecheck() {
		for _, importPath := range node.ImportPaths {
			importedAst := c.ASTCache.GetAST(importPath)
			if importedAst == nil {
				continue
			}
			switch importedAst.State {
			case ast.CHECKING_EXPRESSIONS, ast.CHECKED_EXPRESSIONS:
				continue
			}
			prevCompiler := c.compiler
			prevIsHeader := c.IsHeader()
			c.setIsHeaderForPath(importPath)

			if c.shouldCompile() {
				c.compiler = c.compiler.InitExpressionCompiler(importedAst.Location())
			}
			c.pushIsolatedLocalEnv(importedAst.Span())
			c.declareSpecialLocals()
			c.checkExpressionsInFile(importPath, importedAst)
			c.popLocalEnv()

			c.compiler = prevCompiler
			c.SetHeader(prevIsHeader)
			c.runtimeEnv.Init = false
		}
	}

	c.resetRuntimeScopes()

	prevFilename := c.Filename
	c.Filename = filename

	prevDiagnostics := c.currentDiagnostics
	c.currentDiagnostics = node.Diagnostics

	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	prevLSPData := c.LSPData
	if node.LSPData != nil {
		c.LSPData = node.LSPData.(*LSPData)
	}

	returnType, _ := c.checkStatementsWithAppendMacros(
		&node.Body,
		false,
		node.Location().NewLocationFromEnd(),
		types.MacroAppendExpressionEndOfFileKind,
	)
	node.SetType(returnType)
	if c.LSPData != nil {
		c.LSPData.finalise()
	}

	node.State = ast.CHECKED_EXPRESSIONS
	node.HasDefer = c.hasDefer()

	if c.shouldCompile() {
		c.compiler.CompileExpressionsInFile(node)
	}
	c.Filename = prevFilename
	c.currentDiagnostics = prevDiagnostics
	c.setHasDefer(prevHasDefer)
	c.LSPData = prevLSPData
}

func (c *Checker) prependTestImports(fileName string, program *ast.ProgramNode) {
	// Add using Std::Test::* and using Std::Test::Assertions::*
	if strings.HasSuffix(fileName, ".test") {
		loc := program.Location().NewLocationFromStart()
		usingStmt := ast.NewExpressionStatementNode(
			loc,
			ast.NewUsingExpressionNode(
				loc,
				[]ast.UsingEntryNode{
					ast.NewUsingAllEntryNode(
						loc,
						ast.NewConstantLookupNode(
							loc,
							ast.NewPublicConstantNode(
								loc,
								"Std",
							),
							ast.NewPublicConstantNode(
								loc,
								"Test",
							),
						),
					),
					ast.NewUsingAllEntryNode(
						loc,
						ast.NewConstantLookupNode(
							loc,
							ast.NewConstantLookupNode(
								loc,
								ast.NewPublicConstantNode(
									loc,
									"Std",
								),
								ast.NewPublicConstantNode(
									loc,
									"Test",
								),
							),
							ast.NewPublicConstantNode(
								loc,
								"Assertions",
							),
						),
					),
				},
			),
		)
		usingStmt.SetPrepended(true)

		program.Body = append(
			[]ast.StatementNode{
				usingStmt,
			},
			program.Body...,
		)
	}
}

func (c *Checker) checkImportsForFile(fileName string, program *ast.ProgramNode, wg *sync.WaitGroup) {
	if c.ctxDone() {
		return
	}

	c.AddAST(fileName, program)
	c.prependTestImports(fileName, program)

	imports := c.hoistImports(program.Body, fileName)
	for _, importStmt := range imports {
		program.ImportPaths = append(program.ImportPaths, importStmt.FsPaths...)
		for _, importPath := range importStmt.FsPaths {
			c.checkImportPath(importPath, wg, importStmt.Location(), false)
		}
	}

}

func (c *Checker) recheckImportsForFile(fileName string, program *ast.ProgramNode) {
	if c.ctxDone() {
		return
	}

	c.AddAST(fileName, program)
	c.prependTestImports(fileName, program)

	for _, statement := range program.Body {
		switch stmt := statement.(type) {
		case *ast.ImportStatementNode:
			var path string

			switch pathNode := stmt.Path.(type) {
			case *ast.DoubleQuotedStringLiteralNode:
				path = pathNode.Value
			case *ast.RawStringLiteralNode:
				path = pathNode.Value
			}

			c.LSPData.AddHashInput("import %s", path)
		}
	}

}

func (c *Checker) checkImportPaths(importPaths []string, wg *sync.WaitGroup, loc *position.Location, builtin bool) {
	for _, path := range importPaths {
		c.checkImportPath(path, wg, loc, builtin)
	}
}

func (c *Checker) checkImportPath(importPath string, wg *sync.WaitGroup, loc *position.Location, builtin bool) {
	wg.Go(func() {
		node, new, err := c.ASTCache.GetASTParse(importPath)
		if err != nil {
			c.addFailure(
				err.Error(),
				loc,
			)
			return
		}
		if !new {
			return
		}

		node.IsBuiltin = builtin
		if c.HasLSPData() {
			node.LSPData = NewLSPData()
		}
		c.checkImportsForFile(importPath, node, wg)
	})
}

func (c *Checker) resolveImportPath(importPath string, checkedFileName string, loc *position.Location) []string {
	if IsLibPath(importPath) {
		shortPath := importPath
		// library
		importPath = filepath.Join(env.ELKPATH, "lib", importPath)
		if filepath.Ext(importPath) == "" {
			importPath = filepath.Join(importPath, "init.{elk,elh}")
		}
		extension, ok := ext.Map[shortPath]
		if ok {
			c.extensions.Push(extension)
		}
	} else if !filepath.IsAbs(importPath) {
		dirPath := filepath.Dir(checkedFileName)
		importPath = filepath.Join(dirPath, importPath)
	}

	baseDir, pattern := doublestar.SplitPattern(importPath)
	fsys := os.DirFS(baseDir)
	filePaths, err := doublestar.Glob(fsys, pattern)
	if err != nil {
		c.addFailure(
			fmt.Sprintf(
				"invalid glob pattern: %s (%s)",
				importPath,
				err,
			),
			loc,
		)
		return nil
	}

	if len(filePaths) == 0 {
		c.addFailure(
			fmt.Sprintf(
				"no matched files for import: %s",
				importPath,
			),
			loc,
		)
		return nil
	}

	fsPaths := make([]string, 0, len(filePaths))
	for _, filename := range filePaths {
		filename := filepath.Join(baseDir, filename)
		info, err := os.Stat(filename)
		if os.IsNotExist(err) {
			c.addFailure(
				fmt.Sprintf(
					"tried to import a file that does not exist: %s",
					filename,
				),
				loc,
			)
			continue
		}
		if info.IsDir() {
			c.addFailure(
				fmt.Sprintf(
					"tried to import a directory: %s",
					filename,
				),
				loc,
			)
			continue
		}
		fsPaths = append(fsPaths, filename)
	}
	return fsPaths
}

func (c *Checker) setMode(mode mode) {
	c.mode = mode
}

func (c *Checker) ClearErrors() {
	c.globalDiagnostics = diagnostic.NewSyncDiagnosticList()
	c.currentDiagnostics = c.globalDiagnostics
	c.state.Set(SuccessState)

	for _, node := range c.ASTCache.AllASTs() {
		node.Diagnostics.Clear()
	}
}

// Create a new location struct with the given position.
func (c *Checker) newLocation(span *position.Span) *position.Location {
	return position.NewLocation(c.Filename, span)
}

func (c *Checker) checkStatements(stmts *[]ast.StatementNode, tailPosition bool) (types.Type, *position.Location) {
	return c.checkStatementsWithAppendMacros(stmts, tailPosition, nil, types.MacroAppendExpressionZeroKind)
}

func (c *Checker) checkStatementsWithAppendMacros(stmts *[]ast.StatementNode, tailPosition bool, loc *position.Location, appendMacroKind types.MacroAppendExpressionKind) (types.Type, *position.Location) {
	var lastType types.Type
	var lastTypeSpan *position.Location
	var seenNever bool
	var unreachableCodeErrorReported bool
	var appended bool

	stmtNodes := *stmts

stmtsLoop:
	for i, statement := range stmtNodes {
		var t types.Type
		t, location := c.checkStatement(statement, tailPosition && i == len(stmtNodes)-1)
		if t == nil {
			continue
		}

		if seenNever {
			if !unreachableCodeErrorReported {
				unreachableCodeErrorReported = true
				c.addUnreachableCodeError(location)
			}
			continue
		}
		lastTypeSpan = location
		lastType = t

		if types.IsNever(t) {
			seenNever = true
		}
	}

	if !appended {
		originalLen := len(stmtNodes)
		var appendedMacros int
		for _, macroAppend := range c.macroAppendExpressionSlice {
			if macroAppend.used {
				continue
			}

			switch macroAppend.kind {
			case types.MacroAppendExpressionEndOfNamespaceKind:
				if appendMacroKind != macroAppend.kind {
					continue
				}
			case types.MacroAppendExpressionEndOfFileKind:
			}

			macroAppend.used = true
			exprLoc := position.SpliceLocation(loc, macroAppend.loc, bitfield.BitField8{})
			expr := ast.Splice(macroAppend.expression, exprLoc, nil).(ast.ExpressionNode)
			statement := ast.NewExpressionStatementNode(
				expr.Location(),
				expr,
			)
			*stmts = append(*stmts, statement)
			appendedMacros++
		}
		appended = true

		if appendedMacros > 0 {
			stmtNodes = (*stmts)[originalLen:]
			goto stmtsLoop
		}
	}

	if lastType == nil {
		return types.Nil{}, nil
	} else {
		return lastType, lastTypeSpan
	}
}

func (c *Checker) checkStatement(node ast.StatementNode, tailPosition bool) (types.Type, *position.Location) {
	switch node := node.(type) {
	case *ast.EmptyStatementNode:
		return nil, nil
	case *ast.ExpressionStatementNode:
		node.Expression = c.checkExpressionWithTailPosition(node.Expression, tailPosition)
		return c.TypeOf(node.Expression), node.Expression.Location()
	case *ast.ImportStatementNode:
		return nil, nil
	default:
		c.addFailure(
			fmt.Sprintf("incorrect statement type %#v", node),
			node.Location(),
		)
		return nil, nil
	}
}

func (c *Checker) checkExpressions(exprs []ast.ExpressionNode) {
	for i, expr := range exprs {
		exprs[i] = c.checkExpression(expr)
	}
}

func (c *Checker) checkExpressionsWithinModule(node *ast.ModuleDeclarationNode) {
	if c.isReadonly() {
		return
	}

	module, ok := c.TypeOf(node).(*types.Module)
	previousSelf := c.selfType
	if ok {
		bodySpan := position.JoinSpanOfCollection(node.Body)
		c.pushConstScope(newLocalConstantScope(module, bodySpan))
		c.pushMethodScope(newLocalMethodScope(module, bodySpan))
		c.pushIsolatedLocalEnv(bodySpan)
		c.selfType = module
		c.declareSpecialLocals()
	} else {
		c.selfType = types.Untyped{}
		c.addFailure(
			"module definitions cannot appear in this context",
			node.Location(),
		)
	}

	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	c.checkStatementsWithAppendMacros(
		&node.Body,
		false,
		node.Location().NewLocationFromEnd(),
		types.MacroAppendExpressionEndOfNamespaceKind,
	)
	node.HasDefer = c.hasDefer()

	c.setHasDefer(prevHasDefer)
	c.selfType = previousSelf

	if ok {
		c.popLocalConstScope(node.Span().EndPos)
		c.popLocalMethodScope(node.Span().EndPos)
		c.popLocalEnv()
	}
}

func (c *Checker) checkExpressionsWithinClass(node *ast.ClassDeclarationNode) {
	if c.isReadonly() {
		return
	}

	class, ok := c.TypeOf(node).(*types.Class)
	previousSelf := c.selfType
	if ok {
		c.checkAbstractMethods(class, node.Constant.Location())
		bodySpan := position.JoinSpanOfCollection(node.Body)
		c.pushConstScope(newLocalConstantScope(class, bodySpan))
		c.pushMethodScope(newLocalMethodScope(class, bodySpan))
		c.pushIsolatedLocalEnv(bodySpan)
		c.selfType = class.Singleton()
		c.declareSpecialLocals()
	} else {
		c.selfType = types.Untyped{}
		c.addFailure(
			"class definitions cannot appear in this context",
			node.Location(),
		)
	}

	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	c.checkStatementsWithAppendMacros(
		&node.Body,
		false,
		node.Location().NewLocationFromEnd(),
		types.MacroAppendExpressionEndOfNamespaceKind,
	)
	node.HasDefer = c.hasDefer()

	c.setHasDefer(prevHasDefer)
	c.selfType = previousSelf

	if ok {
		c.popLocalConstScope(node.Span().EndPos)
		c.popLocalMethodScope(node.Span().EndPos)
		c.popLocalEnv()
	}
}

func (c *Checker) checkExpressionsWithinMixin(node *ast.MixinDeclarationNode) {
	if c.isReadonly() {
		return
	}

	mixin, ok := c.TypeOf(node).(*types.Mixin)
	previousSelf := c.selfType
	if ok {
		c.checkAbstractMethods(mixin, node.Constant.Location())
		bodySpan := position.JoinSpanOfCollection(node.Body)
		c.pushConstScope(newLocalConstantScope(mixin, bodySpan))
		c.pushMethodScope(newLocalMethodScope(mixin, bodySpan))
		c.pushIsolatedLocalEnv(bodySpan)
		c.selfType = mixin.Singleton()
		c.declareSpecialLocals()
	} else {
		c.selfType = types.Untyped{}
		c.addFailure(
			"mixin definitions cannot appear in this context",
			node.Location(),
		)
	}

	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	c.checkStatementsWithAppendMacros(
		&node.Body,
		false,
		node.Location().NewLocationFromEnd(),
		types.MacroAppendExpressionEndOfNamespaceKind,
	)
	node.HasDefer = c.hasDefer()

	c.setHasDefer(prevHasDefer)
	c.selfType = previousSelf

	if ok {
		c.popLocalConstScope(node.Span().EndPos)
		c.popLocalMethodScope(node.Span().EndPos)
		c.popLocalEnv()
	}
}

func (c *Checker) checkExpressionsWithinInterface(node *ast.InterfaceDeclarationNode) {
	if c.isReadonly() {
		return
	}

	iface, ok := c.TypeOf(node).(*types.Interface)
	previousSelf := c.selfType
	if ok {
		bodySpan := position.JoinSpanOfCollection(node.Body)
		c.pushConstScope(newLocalConstantScope(iface, bodySpan))
		c.pushMethodScope(newLocalMethodScope(iface, bodySpan))
		c.pushIsolatedLocalEnv(bodySpan)
		c.selfType = iface.Singleton()
		c.declareSpecialLocals()
	} else {
		c.selfType = types.Untyped{}
		c.addFailure(
			"interface definitions cannot appear in this context",
			node.Location(),
		)
	}

	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	c.checkStatementsWithAppendMacros(
		&node.Body,
		false,
		node.Location().NewLocationFromEnd(),
		types.MacroAppendExpressionEndOfNamespaceKind,
	)
	node.HasDefer = c.hasDefer()

	c.setHasDefer(prevHasDefer)
	c.selfType = previousSelf

	if ok {
		c.popLocalConstScope(node.Span().EndPos)
		c.popLocalMethodScope(node.Span().EndPos)
		c.popLocalEnv()
	}
}

func (c *Checker) checkExpressionsWithinSingleton(node *ast.SingletonBlockExpressionNode) {
	if c.isReadonly() {
		return
	}

	class, ok := c.TypeOf(node).(*types.SingletonClass)
	previousSelf := c.selfType
	if ok {
		bodySpan := position.JoinSpanOfCollection(node.Body)
		c.pushConstScope(newLocalConstantScope(class, bodySpan))
		c.pushMethodScope(newLocalMethodScope(class, bodySpan))
		c.pushIsolatedLocalEnv(bodySpan)
		c.selfType = c.runtimeEnv.StdSubtype(symbol.C_Class)
		c.declareSpecialLocals()
	} else {
		c.selfType = types.Untyped{}
		c.addFailure(
			"singleton definitions cannot appear in this context",
			node.Location(),
		)
	}

	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	c.checkStatementsWithAppendMacros(
		&node.Body,
		false,
		node.Location().NewLocationFromEnd(),
		types.MacroAppendExpressionEndOfNamespaceKind,
	)
	node.HasDefer = c.hasDefer()

	c.setHasDefer(prevHasDefer)
	c.selfType = previousSelf

	if ok {
		c.popLocalConstScope(node.Span().EndPos)
		c.popLocalMethodScope(node.Span().EndPos)
		c.popLocalEnv()
	}
}

func (c *Checker) checkExpressionWithTypeArgs(node ast.ExpressionNode, typ types.Type, typeArgsMap types.TypeArgumentMap) ast.ExpressionNode {
	switch n := node.(type) {
	case *ast.ClosureLiteralNode:
		switch t := typ.(type) {
		case *types.NamedType:
			return c.checkExpressionWithType(node, t.Type, false)
		case *types.Callable:
			return c.checkClosureLiteralNodeWithType(n, t, typeArgsMap)
		}
	}

	return c.checkExpressionWithType(node, typ, false)
}

func (c *Checker) checkExpressionWithType(node ast.ExpressionNode, typ types.Type, tailPosition bool) ast.ExpressionNode {
	if node.SkipTypechecking() {
		return node
	}

	switch n := node.(type) {
	case *ast.NewExpressionNode:
		return c.checkNewExpressionNode(n, typ)
	case *ast.ConstantLookupNode:
		return c.checkConstantLookupNode(n, typ)
	case *ast.AttributeAccessNode:
		return c.checkAttributeAccessNode(n, typ, tailPosition)
	case *ast.MethodCallNode:
		return c.checkMethodCallNode(n, typ, tailPosition)
	case *ast.GenericMethodCallNode:
		return c.checkGenericMethodCallNode(n, typ, tailPosition)
	case *ast.ClosureLiteralNode:
		switch t := typ.(type) {
		case *types.NamedType:
			return c.checkExpressionWithType(node, t.Type, tailPosition)
		case *types.Callable:
			return c.checkClosureLiteralNodeWithType(n, t, nil)
		}
	case *ast.ArrayListLiteralNode:
		generic, ok := typ.(*types.Generic)
		if !ok || generic.TypeArguments.Len() != 1 || !c.isSubtype(c.StdArrayList(), generic.Namespace, nil) {
			break
		}
		return c.checkArrayListLiteralNodeWithType(n, generic)
	case *ast.ArrayTupleLiteralNode:
		generic, ok := typ.(*types.Generic)
		if !ok || generic.TypeArguments.Len() != 1 || !c.isSubtype(c.StdArrayTuple(), generic.Namespace, nil) {
			break
		}
		return c.checkArrayTupleLiteralNodeWithType(n, generic)
	case *ast.HashSetLiteralNode:
		generic, ok := typ.(*types.Generic)
		if !ok || generic.TypeArguments.Len() != 1 || !c.isSubtype(c.StdHashSet(), generic.Namespace, nil) {
			break
		}
		return c.checkHashSetLiteralNodeWithType(n, generic)
	case *ast.HashMapLiteralNode:
		generic, ok := typ.(*types.Generic)
		if !ok || generic.TypeArguments.Len() != 2 || !c.isSubtype(c.StdHashMap(), generic.Namespace, nil) {
			break
		}
		return c.checkHashMapLiteralNodeWithType(n, generic)
	case *ast.HashRecordLiteralNode:
		generic, ok := typ.(*types.Generic)
		if !ok || generic.TypeArguments.Len() != 2 || !c.isSubtype(c.StdHashRecord(), generic.Namespace, nil) {
			break
		}
		return c.checkHashRecordLiteralNodeWithType(n, generic)
	case *ast.RangeLiteralNode:
		generic, ok := typ.(*types.Generic)
		if !ok || generic.TypeArguments.Len() != 1 {
			break
		}
		return c.checkRangeLiteralNodeWithType(n, generic)
	}

	return c.checkExpression(node)
}

func (c *Checker) checkExpression(node ast.ExpressionNode) ast.ExpressionNode {
	return c.checkExpressionWithTailPosition(node, false)
}

func (c *Checker) checkExpressionWithTailPosition(node ast.ExpressionNode, tailPosition bool) ast.ExpressionNode {
	if node == nil {
		return nil
	}
	if node.SkipTypechecking() {
		return node
	}

	switch n := node.(type) {
	case *ast.FalseLiteralNode, *ast.TrueLiteralNode, *ast.NilLiteralNode,
		*ast.ConstantDeclarationNode, *ast.UninterpolatedRegexLiteralNode:
		return n
	case *ast.ExtendWhereBlockExpressionNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"cannot declare extend blocks in this context",
				node.Location(),
			)
			n.SetType(types.Untyped{})
		}
		return n
	case *ast.ImplementExpressionNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"cannot implement interfaces in this context",
				node.Location(),
			)
			n.SetType(types.Untyped{})
		}
		return n
	case *ast.InstanceVariableDeclarationNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"instance variable definitions cannot appear in this context",
				n.Location(),
			)
			n.SetType(types.Untyped{})
		}
		return n
	case *ast.InstanceValueDeclarationNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"instance value definitions cannot appear in this context",
				n.Location(),
			)
			n.SetType(types.Untyped{})
		}
		return n
	case *ast.UsingExpressionNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"using declarations cannot appear in this context",
				n.Location(),
			)
			n.SetType(types.Untyped{})
			return n
		}
		c.resolveUsingExpression(n)
		return n
	case *ast.TypeDefinitionNode, *ast.GenericTypeDefinitionNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"type definitions cannot appear in this context",
				n.Location(),
			)
			n.SetType(types.Untyped{})
		}
		return n
	case *ast.StructDeclarationNode:
		c.addFailure(
			"struct definitions cannot appear in this context",
			n.Constant.Location(),
		)
		n.SetType(types.Untyped{})
		return n
	case *ast.MethodDefinitionNode, *ast.InitDefinitionNode,
		*ast.MethodSignatureDefinitionNode, *ast.SetterDeclarationNode,
		*ast.GetterDeclarationNode, *ast.AttrDeclarationNode, *ast.AliasDeclarationNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"method definitions cannot appear in this context",
				node.Location(),
			)
			node.SetType(types.Untyped{})
		}
		return n
	case *ast.MacroDefinitionNode:
		if c.TypeOf(node) == nil {
			c.addFailure(
				"macro definitions cannot appear in this context",
				node.Location(),
			)
			node.SetType(types.Untyped{})
		}
		return n
	case *ast.QuoteExpressionNode:
		return c.checkQuoteExpressionNode(n)
	case *ast.UnquoteNode:
		c.addFailure(
			"unquote expressions cannot appear in this context",
			n.Location(),
		)
		node.SetType(types.Untyped{})
		return n
	case *ast.SelfLiteralNode:
		return c.checkSelfLiteralNode(n)
	case *ast.IncludeExpressionNode:
		c.checkIncludeExpressionNode(n)
		return n
	case *ast.MatchExpressionNode:
		c.checkMatchExpressionNode(n)
		return n
	case *ast.TypeExpressionNode, *ast.PatternExpressionNode:
		return n
	case *ast.IntLiteralNode:
		n.SetType(types.NewIntLiteral(n.Value))
		return n
	case *ast.Int64LiteralNode:
		n.SetType(types.NewInt64Literal(n.Value))
		return n
	case *ast.Int32LiteralNode:
		n.SetType(types.NewInt32Literal(n.Value))
		return n
	case *ast.Int16LiteralNode:
		n.SetType(types.NewInt16Literal(n.Value))
		return n
	case *ast.Int8LiteralNode:
		n.SetType(types.NewInt8Literal(n.Value))
		return n
	case *ast.UIntLiteralNode:
		n.SetType(types.NewUIntLiteral(n.Value))
		return n
	case *ast.UInt64LiteralNode:
		n.SetType(types.NewUInt64Literal(n.Value))
		return n
	case *ast.UInt32LiteralNode:
		n.SetType(types.NewUInt32Literal(n.Value))
		return n
	case *ast.UInt16LiteralNode:
		n.SetType(types.NewUInt16Literal(n.Value))
		return n
	case *ast.UInt8LiteralNode:
		n.SetType(types.NewUInt8Literal(n.Value))
		return n
	case *ast.FloatLiteralNode:
		n.SetType(types.NewFloatLiteral(n.Value))
		return n
	case *ast.Float64LiteralNode:
		n.SetType(types.NewFloat64Literal(n.Value))
		return n
	case *ast.Float32LiteralNode:
		n.SetType(types.NewFloat32Literal(n.Value))
		return n
	case *ast.BigFloatLiteralNode:
		n.SetType(types.NewBigFloatLiteral(n.Value))
		return n
	case *ast.DoubleQuotedStringLiteralNode:
		n.SetType(types.NewStringLiteral(n.Value))
		return n
	case *ast.RawStringLiteralNode:
		n.SetType(types.NewStringLiteral(n.Value))
		return n
	case *ast.RawCharLiteralNode:
		n.SetType(types.NewCharLiteral(n.Value))
		return n
	case *ast.CharLiteralNode:
		n.SetType(types.NewCharLiteral(n.Value))
		return n
	case *ast.InterpolatedStringLiteralNode:
		c.checkInterpolatedStringLiteralNode(n)
		return n
	case *ast.InterpolatedSymbolLiteralNode:
		return c.checkInterpolatedSymbolLiteralNode(n)
	case *ast.InterpolatedRegexLiteralNode:
		c.checkInterpolatedRegexLiteralNode(n)
		return n
	case *ast.SimpleSymbolLiteralNode:
		n.SetType(types.NewSymbolLiteral(n.Content))
		return n
	case *ast.VariableDeclarationNode:
		c.checkVariableDeclarationNode(n)
		return n
	case *ast.VariablePatternDeclarationNode:
		return c.checkVariablePatternDeclarationNode(n)
	case *ast.ValueDeclarationNode:
		c.checkValueDeclarationNode(n)
		return n
	case *ast.ValuePatternDeclarationNode:
		return c.checkValuePatternDeclarationNode(n)
	case *ast.SwitchExpressionNode:
		return c.checkSwitchExpressionNode(n, tailPosition)
	case *ast.SelectExpressionNode:
		return c.checkSelectExpressionNode(n, tailPosition)
	case *ast.BreakpointNode:
		if c.isReadonly() {
			node.SetType(types.Untyped{})
			return n
		}
		n.TypecheckerContext = c.createBreakpointContext()
		return n
	case *ast.PublicIdentifierNode:
		c.checkPublicIdentifierNode(n)
		return n
	case *ast.PrivateIdentifierNode:
		c.checkPrivateIdentifierNode(n)
		return n
	case *ast.PublicInstanceVariableNode:
		c.checkInstanceVariableNode(n)
		return n
	case *ast.PublicConstantNode:
		c.checkPublicConstantNode(n)
		return n
	case *ast.PrivateConstantNode:
		c.checkPrivateConstantNode(n)
		return n
	case *ast.ConstantLookupNode:
		return c.checkConstantLookupNode(n, nil)
	case *ast.ModuleDeclarationNode:
		c.checkExpressionsWithinModule(n)
		return n
	case *ast.ClassDeclarationNode:
		c.checkExpressionsWithinClass(n)
		return n
	case *ast.MixinDeclarationNode:
		c.checkExpressionsWithinMixin(n)
		return n
	case *ast.InterfaceDeclarationNode:
		c.checkExpressionsWithinInterface(n)
		return n
	case *ast.SingletonBlockExpressionNode:
		c.checkExpressionsWithinSingleton(n)
		return n
	case *ast.AssignmentExpressionNode:
		return c.checkAssignmentExpressionNode(n)
	case *ast.ReceiverlessMethodCallNode:
		return c.checkReceiverlessMethodCallNode(n, tailPosition)
	case *ast.GenericReceiverlessMethodCallNode:
		return c.checkGenericReceiverlessMethodCallNode(n, tailPosition)
	case *ast.MethodCallNode:
		return c.checkMethodCallNode(n, nil, tailPosition)
	case *ast.GenericMethodCallNode:
		return c.checkGenericMethodCallNode(n, nil, tailPosition)
	case *ast.CallNode:
		return c.checkCallNode(n)
	case *ast.ClosureLiteralNode:
		return c.checkClosureLiteralNode(n)
	case *ast.GoExpressionNode:
		return c.checkGoExpressionNode(n)
	case *ast.NewExpressionNode:
		return c.checkNewExpressionNode(n, nil)
	case *ast.ConstructorCallNode:
		return c.checkConstructorCallNode(n)
	case *ast.GenericConstructorCallNode:
		return c.checkGenericConstructorCallNode(n)
	case *ast.AttributeAccessNode:
		return c.checkAttributeAccessNode(n, nil, tailPosition)
	case *ast.NilSafeSubscriptExpressionNode:
		return c.checkNilSafeSubscriptExpressionNode(n)
	case *ast.SubscriptExpressionNode:
		return c.checkSubscriptExpressionNode(n)
	case *ast.LogicalExpressionNode:
		return c.checkLogicalExpression(n)
	case *ast.BinaryExpressionNode:
		return c.checkBinaryExpression(n)
	case *ast.UnaryExpressionNode:
		return c.checkUnaryExpression(n)
	case *ast.BoxOfExpressionNode:
		return c.checkBoxOfExpression(n)
	case *ast.PostfixExpressionNode:
		return c.checkPostfixExpressionNode(n)
	case *ast.DoExpressionNode:
		return c.checkDoExpressionNode(n)
	case *ast.MacroBoundaryNode:
		return c.checkMacroBoundaryNode(n)
	case *ast.MacroArgumentNode:
		return c.checkMacroArgumentNode(n)
	case *ast.UnhygienicNode:
		return c.checkExpressionUnhygienicNode(n)
	case *ast.TypeofExpressionNode:
		return c.checkTypeofExpressionNode(n)
	case *ast.IfExpressionNode:
		return c.checkIfExpressionNode(n, tailPosition)
	case *ast.ModifierIfElseNode:
		return c.checkModifierIfElseNode(n, tailPosition)
	case *ast.ModifierNode:
		return c.checkModifierNode(n, tailPosition)
	case *ast.UnlessExpressionNode:
		return c.checkUnlessExpressionNode(n, tailPosition)
	case *ast.WhileExpressionNode:
		return c.checkWhileExpressionNode("", n)
	case *ast.UntilExpressionNode:
		return c.checkUntilExpressionNode("", n)
	case *ast.LoopExpressionNode:
		return c.checkLoopExpressionNode("", n)
	case *ast.NumericForExpressionNode:
		return c.checkNumericForExpressionNode("", n)
	case *ast.ForInExpressionNode:
		return c.checkForInExpressionNode("", n)
	case *ast.ModifierForInNode:
		return c.checkModifierForInExpressionNode("", n)
	case *ast.LabeledExpressionNode:
		return c.checkLabeledExpressionNode(n)
	case *ast.AwaitExpressionNode:
		return c.checkAwaitExpressionNode(n)
	case *ast.ReturnExpressionNode:
		return c.checkReturnExpressionNode(n)
	case *ast.YieldExpressionNode:
		return c.checkYieldExpressionNode(n)
	case *ast.BreakExpressionNode:
		return c.checkBreakExpressionNode(n)
	case *ast.ContinueExpressionNode:
		return c.checkContinueExpressionNode(n)
	case *ast.ArrayListLiteralNode:
		return c.checkArrayListLiteralNode(n)
	case *ast.WordArrayListLiteralNode:
		return c.checkWordArrayListLiteralNode(n)
	case *ast.SymbolArrayListLiteralNode:
		return c.checkSymbolArrayListLiteralNode(n)
	case *ast.HexArrayListLiteralNode:
		return c.checkHexArrayListLiteralNode(n)
	case *ast.BinArrayListLiteralNode:
		return c.checkBinArrayListLiteralNode(n)
	case *ast.ArrayTupleLiteralNode:
		return c.checkArrayTupleLiteralNode(n)
	case *ast.WordArrayTupleLiteralNode:
		return c.checkWordArrayTupleLiteralNode(n)
	case *ast.SymbolArrayTupleLiteralNode:
		return c.checkSymbolArrayTupleLiteralNode(n)
	case *ast.HexArrayTupleLiteralNode:
		return c.checkHexArrayTupleLiteralNode(n)
	case *ast.BinArrayTupleLiteralNode:
		return c.checkBinArrayTupleLiteralNode(n)
	case *ast.HashSetLiteralNode:
		return c.checkHashSetLiteralNode(n)
	case *ast.WordHashSetLiteralNode:
		return c.checkWordHashSetLiteralNode(n)
	case *ast.SymbolHashSetLiteralNode:
		return c.checkSymbolHashSetLiteralNode(n)
	case *ast.HexHashSetLiteralNode:
		return c.checkHexHashSetLiteralNode(n)
	case *ast.BinHashSetLiteralNode:
		return c.checkBinHashSetLiteralNode(n)
	case *ast.HashMapLiteralNode:
		return c.checkHashMapLiteralNode(n)
	case *ast.HashRecordLiteralNode:
		return c.checkHashRecordLiteralNode(n)
	case *ast.KeyValueExpressionNode:
		return c.checkKeyValueExpressionNode(n)
	case *ast.RangeLiteralNode:
		return c.checkRangeLiteralNode(n)
	case *ast.ThrowExpressionNode:
		return c.checkThrowExpressionNode(n)
	case *ast.MustExpressionNode:
		return c.checkMustExpressionNode(n)
	case *ast.DeferExpressionNode:
		return c.checkDeferExpressionNode(n)
	case *ast.TryExpressionNode:
		return c.checkTryExpressionNode(n)
	case *ast.AsExpressionNode:
		return c.checkAsExpressionNode(n)
	case *ast.SplatExpressionNode:
		c.addFailure(
			"splat arguments must appear after required arguments and before post arguments",
			node.Location(),
		)
		n.SetType(types.Untyped{})
		return n
	case *ast.MacroCallNode:
		return c.checkMacroCallNodeForExpression(n)
	case *ast.ReceiverlessMacroCallNode:
		return c.checkReceiverlessMacroCallNodeForExpression(n)
	case *ast.ScopedMacroCallNode:
		return c.checkScopedMacroCallNodeForExpression(n)
	default:
		c.addFailure(
			fmt.Sprintf("invalid expression type %T", node),
			node.Location(),
		)
		return n
	}
}

func (c *Checker) Env() *types.GlobalEnvironment {
	return c.runtimeEnv
}

func (c *Checker) StdValue() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_Value)
}

func (c *Checker) StdInt() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_Int)
}

func (c *Checker) StdFloat() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_Float)
}

func (c *Checker) StdBigFloat() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_BigFloat)
}

func (c *Checker) StdClass() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_Class)
}

func (c *Checker) Std(name symbol.Symbol) types.Type {
	return c.runtimeEnv.StdSubtype(name)
}

func (c *Checker) StdPrimitiveIterable() *types.Interface {
	return c.runtimeEnv.StdSubtype(symbol.C_PrimitiveIterable).(*types.Interface)
}

func (c *Checker) StdElk() *types.Module {
	return c.runtimeEnv.StdSubtype(symbol.C_Elk).(*types.Module)
}

func (c *Checker) StdAST() *types.Module {
	constant, _ := c.StdElk().Subtype(symbol.C_AST)
	return constant.Type.(*types.Module)
}

func (c *Checker) StdNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_Node)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdMacro() *types.Module {
	return c.runtimeEnv.StdSubtype(symbol.C_Macro).(*types.Module)
}

func (c *Checker) StdExpressionNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_ExpressionNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdConstantNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_ConstantNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdComplexConstantNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_ComplexConstantNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdPatternNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_PatternNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdLiteralPatternNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_LiteralPatternNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdTypeNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_TypeNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdIdentifierNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_IdentifierNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdInstanceVariableNode() *types.Mixin {
	constant, _ := c.StdAST().Subtype(symbol.C_InstanceVariableNode)
	return constant.Type.(*types.Mixin)
}

func (c *Checker) StdNodeConvertible() *types.Interface {
	constant, _ := c.StdNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdExpressionNodeConvertible() *types.Interface {
	constant, _ := c.StdExpressionNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdConstantNodeConvertible() *types.Interface {
	constant, _ := c.StdConstantNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdComplexConstantNodeConvertible() *types.Interface {
	constant, _ := c.StdComplexConstantNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdPatternNodeConvertible() *types.Interface {
	constant, _ := c.StdPatternNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdLiteralPatternNodeConvertible() *types.Interface {
	constant, _ := c.StdLiteralPatternNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdTypeNodeConvertible() *types.Interface {
	constant, _ := c.StdTypeNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdIdentifierNodeConvertible() *types.Interface {
	constant, _ := c.StdIdentifierNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdInstanceVariableNodeConvertible() *types.Interface {
	constant, _ := c.StdInstanceVariableNode().Subtype(symbol.C_Convertible)
	return constant.Type.(*types.Interface)
}

func (c *Checker) StdString() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_String)
}

func (c *Checker) StdStringConvertible() types.Type {
	constant, _ := c.StdString().Subtype(symbol.C_Convertible)
	return constant.Type
}

func (c *Checker) StdInspectable() types.Type {
	return c.runtimeEnv.StdSubtype(symbol.C_Inspectable)
}

func (c *Checker) StdAnyInt() types.Type {
	return c.runtimeEnv.StdSubtype(symbol.C_AnyInt)
}

func (c *Checker) StdBool() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_Bool)
}

func (c *Checker) StdArrayList() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_ArrayList)
}

func (c *Checker) StdList() *types.Mixin {
	return c.runtimeEnv.StdSubtype(symbol.C_List).(*types.Mixin)
}

func (c *Checker) StdArrayTuple() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_ArrayTuple)
}

func (c *Checker) StdTuple() *types.Mixin {
	return c.runtimeEnv.StdSubtype(symbol.C_Tuple).(*types.Mixin)
}

func (c *Checker) StdHashSet() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_HashSet)
}

func (c *Checker) StdSet() *types.Mixin {
	return c.runtimeEnv.StdSubtype(symbol.C_Set).(*types.Mixin)
}

func (c *Checker) StdHashMap() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_HashMap)
}

func (c *Checker) StdMap() *types.Mixin {
	return c.runtimeEnv.StdSubtype(symbol.C_Map).(*types.Mixin)
}

func (c *Checker) StdHashRecord() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_HashRecord)
}

func (c *Checker) StdRange() *types.Mixin {
	return c.runtimeEnv.StdSubtype(symbol.C_Range).(*types.Mixin)
}

func (c *Checker) StdRecord() *types.Mixin {
	return c.runtimeEnv.StdSubtype(symbol.C_Record).(*types.Mixin)
}

func (c *Checker) StdNil() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_Nil)
}

func (c *Checker) StdTrue() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_True)
}

func (c *Checker) StdFalse() *types.Class {
	return c.runtimeEnv.StdSubtypeClass(symbol.C_False)
}

func (c *Checker) checkAsExpressionNode(node *ast.AsExpressionNode) *ast.AsExpressionNode {
	node.Value = c.checkExpression(node.Value)
	staticType := c.TypeOf(node.Value)

	node.RuntimeType = c.checkComplexConstantType(node.RuntimeType)
	runtimeType := c.TypeOf(node.RuntimeType)

	switch runtimeType.(type) {
	case *types.Class, *types.Mixin:
	default:
		c.addFailure(
			fmt.Sprintf(
				"only classes and mixins are allowed in `%s` type casts",
				lexer.Colorize("as"),
			),
			node.RuntimeType.Location(),
		)
	}

	if !c.TypesIntersect(runtimeType, staticType) {
		c.addFailure(
			fmt.Sprintf(
				"cannot cast type `%s` to type `%s`",
				types.InspectWithColor(staticType),
				types.InspectWithColor(runtimeType),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}

	node.SetType(runtimeType)
	return node
}

func (c *Checker) checkTryExpressionNode(node *ast.TryExpressionNode) *ast.TryExpressionNode {
	prevMode := c.mode
	c.mode = tryMode
	node.Value = c.checkExpression(node.Value)

	if c.mode != validTryMode {
		c.addWarning(
			fmt.Sprintf(
				"unnecessary `%s`, the expression does not throw a checked error",
				lexer.Colorize("try"),
			),
			node.Location(),
		)
	}
	c.mode = prevMode

	tryType := c.TypeOf(node.Value)
	node.SetType(tryType)
	return node
}

func (c *Checker) checkMustExpressionNode(node *ast.MustExpressionNode) *ast.MustExpressionNode {
	node.Value = c.checkExpression(node.Value)
	mustType := c.TypeOf(node.Value)
	if !c.IsNilable(mustType) {
		c.addWarning(
			fmt.Sprintf(
				"unnecessary `%s`, type `%s` is not nilable",
				lexer.Colorize("must"),
				types.InspectWithColor(mustType),
			),
			node.Location(),
		)
		node.SetType(mustType)
		return node
	}

	node.SetType(c.ToNonNilable(mustType))
	return node
}

func (c *Checker) checkDeferExpressionNode(node *ast.DeferExpressionNode) *ast.DeferExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.setHasDefer(false)
	node.Expression = c.checkExpression(node.Expression)
	node.HasDefer = c.hasDefer()

	c.setHasDefer(true)
	return node
}

func (c *Checker) checkBinaryOperator(
	node *ast.BinaryExpressionNode,
	methodName symbol.Symbol,
) ast.ExpressionNode {
	node.Left = c.checkExpression(node.Left)
	leftType := c.ToNonLiteral(c.TypeOf(node.Left), true)
	node.Right = c.checkExpressionWithType(node.Right, leftType, false)

	return c.checkBinaryOpMethodCall(
		node,
		methodName,
	)
}

func (c *Checker) checkArithmeticBinaryOperator(
	node *ast.BinaryExpressionNode,
	methodName symbol.Symbol,
) ast.ExpressionNode {
	node.Left = c.checkExpression(node.Left)
	leftType := c.ToNonLiteral(c.TypeOf(node.Left), true)

	node.Right = c.checkExpressionWithType(node.Right, leftType, false)
	leftClassType, leftIsClass := leftType.(*types.Class)

	rightType := c.ToNonLiteral(c.TypeOf(node.Right), true)
	rightClassType, rightIsClass := rightType.(*types.Class)
	if !leftIsClass || !rightIsClass {
		return c.checkBinaryOpMethodCall(
			node,
			methodName,
		)
	}

	switch leftClassType.Name() {
	case "Std::Int":
		switch rightClassType.Name() {
		case "Std::Int":
			node.SetType(c.StdInt())
			return node
		case "Std::Float":
			node.SetType(c.StdFloat())
			return node
		case "Std::BigFloat":
			node.SetType(c.StdBigFloat())
			return node
		}
	case "Std::Float":
		switch rightClassType.Name() {
		case "Std::Int":
			node.SetType(c.StdFloat())
			return node
		case "Std::Float":
			node.SetType(c.StdFloat())
			return node
		case "Std::BigFloat":
			node.SetType(c.StdBigFloat())
			return node
		}
	case "Std::BigFloat":
		switch rightClassType.Name() {
		case "Std::Int":
			node.SetType(c.StdBigFloat())
			return node
		case "Std::Float":
			node.SetType(c.StdBigFloat())
			return node
		case "Std::BigFloat":
			node.SetType(c.StdBigFloat())
			return node
		}
	}

	return c.checkBinaryOpMethodCall(
		node,
		methodName,
	)
}

func (c *Checker) checkBoxOfLocal(node *ast.BoxOfExpressionNode, name string) ast.ExpressionNode {
	local, typ := c.checkIdentifier(name, node.Expression.Location())
	node.Expression.SetType(typ)

	if types.IsUntyped(typ) {
		node.SetType(types.Untyped{})
		return node
	}

	var box *types.Generic
	if local.singleAssignment {
		box = types.NewGenericWithTypeArgs(c.Std(symbol.C_ImmutableBox).(*types.Class), typ)
	} else {
		box = types.NewGenericWithTypeArgs(c.Std(symbol.C_Box).(*types.Class), typ)
	}
	node.SetType(box)
	return node
}

func (c *Checker) checkBoxOfExpression(node *ast.BoxOfExpressionNode) ast.ExpressionNode {
	return c.checkBoxOfExpressionArgument(node, node.Expression)
}

func (c *Checker) checkBoxOfExpressionArgument(node *ast.BoxOfExpressionNode, expression ast.ExpressionNode) ast.ExpressionNode {
	switch expr := expression.(type) {
	case *ast.MacroArgumentNode:
		return c.checkBoxOfExpressionArgument(node, expr.Expression)
	case *ast.PublicIdentifierNode:
		return c.checkBoxOfLocal(node, expr.Value)
	case *ast.PrivateIdentifierNode:
		return c.checkBoxOfLocal(node, expr.Value)
	case *ast.PublicInstanceVariableNode:
		c.checkNonNilableInstanceVariablesForSelf(expr.Location())
		ivar := c.checkInstanceVariable(expr.Value, expr.Location())
		if ivar == nil {
			node.SetType(types.Untyped{})
			return node
		}
		var box types.Type
		if ivar.SingleAssignment {
			box = types.NewGenericWithTypeArgs(c.Std(symbol.C_ImmutableBox).(*types.Class), ivar.Type)
		} else {
			box = types.NewGenericWithTypeArgs(c.Std(symbol.C_Box).(*types.Class), ivar.Type)
		}
		node.SetType(box)
		return node
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot create a box of %s",
				lexer.Colorize(expr.Inspect()),
			),
			expr.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}
}

func (c *Checker) checkUnaryExpression(node *ast.UnaryExpressionNode) ast.ExpressionNode {
	switch node.Op.Type {
	case token.PLUS:
		node.Right = c.checkExpression(node.Right)
		rightType := c.TypeOf(node.Right)
		switch rightType.(type) {
		case types.NumericLiteral:
			node.SetType(rightType)
			return node
		}
		methodName, receiver, _, typ := c.checkSimpleMethodCall(
			node.Right,
			token.DOT,
			symbol.OpUnaryPlus,
			nil,
			nil,
			nil,
			node.Op.Location(),
		)
		if methodName != symbol.OpUnaryPlus {
			newNode := ast.NewMethodCallNode(
				node.Location(),
				receiver,
				token.New(node.Location(), token.DOT),
				ast.NewPublicIdentifierNode(node.Op.Location(), methodName.String()),
				nil,
				nil,
			)
			newNode.SetType(typ)
			return node
		}

		node.Right = receiver
		node.SetType(typ)
		return node
	case token.MINUS:
		node.Right = c.checkExpression(node.Right)
		rightType := c.TypeOf(node.Right)
		switch r := rightType.(type) {
		case types.NumericLiteral:
			copy := r.CopyNumeric()
			copy.SetNegative(!copy.IsNegative())
			node.SetType(copy)
			return node
		}
		methodName, receiver, _, typ := c.checkSimpleMethodCall(
			node.Right,
			token.DOT,
			symbol.OpNegate,
			nil,
			nil,
			nil,
			node.Op.Location(),
		)
		if methodName != symbol.OpNegate {
			newNode := ast.NewMethodCallNode(
				node.Location(),
				receiver,
				token.New(node.Location(), token.DOT),
				ast.NewPublicIdentifierNode(node.Op.Location(), methodName.String()),
				nil,
				nil,
			)
			newNode.SetType(typ)
			return node
		}

		node.Right = receiver
		node.SetType(typ)
		return node
	case token.LBITSHIFT:
		node.Right = c.checkExpression(node.Right)
		methodName, receiver, _, typ := c.checkSimpleMethodCall(
			node.Right,
			token.DOT,
			symbol.OpPop,
			nil,
			nil,
			nil,
			node.Op.Location(),
		)
		if methodName != symbol.OpPop {
			newNode := ast.NewMethodCallNode(
				node.Location(),
				receiver,
				token.New(node.Location(), token.DOT),
				ast.NewPublicIdentifierNode(node.Op.Location(), methodName.String()),
				nil,
				nil,
			)
			newNode.SetType(typ)
			return node
		}

		node.Right = receiver
		node.SetType(typ)
		return node
	case token.TILDE:
		methodName, receiver, _, typ := c.checkSimpleMethodCall(
			node.Right,
			token.DOT,
			symbol.ToSymbol(node.Op.FetchValue()),
			nil,
			nil,
			nil,
			node.Op.Location(),
		)
		if methodName != symbol.OpBitwiseNot {
			newNode := ast.NewMethodCallNode(
				node.Location(),
				receiver,
				token.New(node.Location(), token.DOT),
				ast.NewPublicIdentifierNode(node.Op.Location(), methodName.String()),
				nil,
				nil,
			)
			newNode.SetType(typ)
			return node
		}

		node.Right = receiver
		node.SetType(typ)
		return node
	case token.BANG:
		return c.checkNotOperator(node)
	default:
		c.addFailure(
			fmt.Sprintf("invalid unary operator %s", node.Op.String()),
			node.Location(),
		)
		return node
	}
}

func (c *Checker) checkPostfixExpression(node *ast.PostfixExpressionNode, methodName string) ast.ExpressionNode {
	expr := c.checkExpression(
		ast.NewAssignmentExpressionNode(
			node.Location(),
			token.New(node.Op.Location(), token.EQUAL_OP),
			node.Expression,
			ast.NewMethodCallNode(
				node.Location(),
				node.Expression,
				token.New(node.Op.Location(), token.DOT),
				ast.NewPublicIdentifierNode(node.Op.Location(), methodName),
				nil,
				nil,
			),
		),
	)
	node.SetType(c.TypeOf(expr))
	return node
}

func (c *Checker) checkModifierInRecord(node *ast.ModifierNode) (keyType, valueType types.Type) {
	switch node.Modifier.Type {
	case token.IF:
		return c.checkRecordIfModifier(node)
	case token.UNLESS:
		return c.checkRecordUnlessModifier(node)
	default:
		if c.HasLSPData() {
			return nil, nil
		}
		panic(fmt.Sprintf("invalid collection modifier: %#v", node.Modifier))
	}
}

func (c *Checker) checkRecordIfElseModifier(node *ast.ModifierIfElseNode) (keyType, valueType types.Type) {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Condition = c.checkExpression(node.Condition)
	conditionType := c.typeOfGuardVoid(node.Condition)

	c.pushConditionalLocalEnv(true, node.ThenExpression.Location().Span)
	c.narrowCondition(node.Condition, assumptionTruthy)
	var thenKeyType, thenValueType types.Type
	switch l := node.ThenExpression.(type) {
	case *ast.KeyValueExpressionNode:
		l.Key = c.checkExpression(l.Key)
		thenKeyType = c.TypeOf(l.Key)

		l.Value = c.checkExpression(l.Value)
		thenValueType = c.TypeOf(l.Value)
	case *ast.SymbolKeyValueExpressionNode:
		thenKeyType = c.Std(symbol.C_Symbol)

		l.Value = c.checkExpression(l.Value)
		thenValueType = c.TypeOf(l.Value)
	default:
		if c.HasLSPData() {
			return nil, nil
		}
		panic(fmt.Sprintf("invalid record element node: %#v", node.ThenExpression))
	}
	c.popLocalEnv()

	c.pushConditionalLocalEnv(true, node.ElseExpression.Location().Span)
	c.narrowCondition(node.Condition, assumptionFalsy)
	var elseKeyType, elseValueType types.Type
	switch l := node.ElseExpression.(type) {
	case *ast.KeyValueExpressionNode:
		l.Key = c.checkExpression(l.Key)
		elseKeyType = c.TypeOf(l.Key)

		l.Value = c.checkExpression(l.Value)
		elseValueType = c.TypeOf(l.Value)
	case *ast.SymbolKeyValueExpressionNode:
		elseKeyType = c.Std(symbol.C_Symbol)

		l.Value = c.checkExpression(l.Value)
		elseValueType = c.TypeOf(l.Value)
	default:
		if c.HasLSPData() {
			return nil, nil
		}
		panic(fmt.Sprintf("invalid record element node: %#v", node.ThenExpression))
	}
	c.popLocalEnv()

	c.popLocalEnv()

	c.initialiseConditionalLocals()

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		c.addUnreachableCodeError(node.ElseExpression.Location())
		return thenKeyType, thenValueType
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		c.addUnreachableCodeError(node.ThenExpression.Location())
		return elseKeyType, elseValueType
	}

	return c.NewNormalisedUnion(thenKeyType, elseKeyType), c.NewNormalisedUnion(thenValueType, elseValueType)
}

func (c *Checker) checkRecordPairs(pairs []ast.ExpressionNode) (keyTypes []types.Type, valueTypes []types.Type) {
	for i, pairNode := range pairs {
		node, keyType, valueType := c.checkRecordPair(pairNode)
		pairs[i] = node
		keyTypes = append(keyTypes, keyType)
		valueTypes = append(valueTypes, valueType)
	}

	return keyTypes, valueTypes
}

func (c *Checker) checkRecordPair(node ast.ExpressionNode) (n ast.ExpressionNode, keyType, valueType types.Type) {
	switch p := node.(type) {
	case *ast.KeyValueExpressionNode:
		p.Key = c.checkExpression(p.Key)
		keyType = c.ToNonLiteral(c.typeOfGuardVoid(p.Key), false)

		p.Value = c.checkExpression(p.Value)
		valueType = c.ToNonLiteral(c.typeOfGuardVoid(p.Value), false)

		return p, keyType, valueType
	case *ast.SymbolKeyValueExpressionNode:
		keyType = c.Std(symbol.C_Symbol)

		p.Value = c.checkExpression(p.Value)
		valueType = c.ToNonLiteral(c.typeOfGuardVoid(p.Value), false)

		return p, keyType, valueType
	case *ast.PublicIdentifierNode:
		keyType = c.Std(symbol.C_Symbol)

		c.checkExpression(p)
		valueType = c.ToNonLiteral(c.typeOfGuardVoid(p), false)

		return p, keyType, valueType
	case *ast.PrivateIdentifierNode:
		keyType = c.Std(symbol.C_Symbol)

		c.checkExpression(p)
		valueType = c.ToNonLiteral(c.typeOfGuardVoid(p), false)

		return p, keyType, valueType
	case *ast.ModifierNode:
		keyType, valueType := c.checkModifierInRecord(p)
		keyType = c.ToNonLiteral(keyType, false)

		valueType = c.ToNonLiteral(valueType, false)

		return p, keyType, valueType
	case *ast.ModifierIfElseNode:
		keyType, valueType := c.checkRecordIfElseModifier(p)

		keyType = c.ToNonLiteral(keyType, false)
		valueType = c.ToNonLiteral(valueType, false)

		return p, keyType, valueType
	case *ast.ModifierForInNode:
		keyType, valueType := c.checkRecordForInModifier(p)

		keyType = c.ToNonLiteral(keyType, false)
		valueType = c.ToNonLiteral(valueType, false)

		return p, keyType, valueType
	case *ast.DoubleSplatExpressionNode:
		return c.checkRecordDoubleSplatExpression(p)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.checkRecordPair(p.Expression)
	default:
		if c.HasLSPData() {
			return node, nil, nil
		}
		panic(fmt.Sprintf("invalid map element node: %#v", node))
	}
}

func (c *Checker) checkRecordDoubleSplatExpression(node *ast.DoubleSplatExpressionNode) (n ast.ExpressionNode, keyType, valueType types.Type) {
	// transform `{ baz: 1, **foo, bar: 2 }` into `{ baz: 1, #__key => #__val for Pair(key: #__key, value: #__val) in foo, bar: 2 }`
	keyIdentNode := ast.NewPublicIdentifierNode(node.Location(), symbol.ReservedIdentifierName("key"))
	valIdentNode := ast.NewPublicIdentifierNode(node.Location(), symbol.ReservedIdentifierName("val"))

	// #__key => #__val
	thenNode := ast.NewKeyValueExpressionNode(
		node.Location(),
		keyIdentNode,
		valIdentNode,
	)

	// Pair(key: #__key, value: #__val)
	patternNode := ast.NewObjectPatternNode(
		node.Location(),
		ast.NewPublicConstantNode(node.Location(), "Pair"),
		[]ast.PatternNode{
			ast.NewSymbolKeyValuePatternNode(
				node.Location(),
				ast.NewPublicIdentifierNode(node.Location(), "key"),
				keyIdentNode,
			),
			ast.NewSymbolKeyValuePatternNode(
				node.Location(),
				ast.NewPublicIdentifierNode(node.Location(), "value"),
				valIdentNode,
			),
		},
	)

	// #__key => #__val for Pair(key: #__key, value: #__val) in foo
	newNode := ast.NewModifierForInNode(
		node.Location(),
		thenNode,
		patternNode,
		node.Value,
	)
	return c.checkRecordPair(newNode)
}

func (c *Checker) checkHashMapLiteralNode(node *ast.HashMapLiteralNode) ast.ExpressionNode {
	return c.checkHashMapLiteralNodeWithType(node, nil)
}

func (c *Checker) checkHashMapLiteralNodeWithType(node *ast.HashMapLiteralNode, typ *types.Generic) ast.ExpressionNode {
	keyTypes, valueTypes := c.checkRecordPairs(node.Elements)
	keyType := c.NewNormalisedUnion(keyTypes...)
	valueType := c.NewNormalisedUnion(valueTypes...)

	if typ != nil &&
		c.isSubtype(keyType, typ.TypeArguments.Get(0).Type, nil) &&
		c.isSubtype(valueType, typ.TypeArguments.Get(1).Type, nil) {
		node.SetType(typ)
	} else if len(keyTypes) == 0 {
		generic := types.NewGenericWithTypeArgs(c.StdHashMap(), types.Any{}, types.Any{})
		node.SetType(generic)
	} else {
		generic := types.NewGenericWithTypeArgs(c.StdHashMap(), keyType, valueType)
		node.SetType(generic)
	}

	if node.Capacity != nil {
		node.Capacity = c.checkExpression(node.Capacity)
		capacityType := c.TypeOf(node.Capacity)
		if !c.isSubtype(capacityType, c.StdAnyInt(), nil) {
			c.addFailure(
				fmt.Sprintf(
					"capacity must be an integer, got `%s`",
					types.InspectWithColor(capacityType),
				),
				node.Location(),
			)
		}
	}

	return node
}

func (c *Checker) checkKeyValueExpressionNode(node *ast.KeyValueExpressionNode) ast.ExpressionNode {
	newNode := ast.NewConstructorCallNode(
		node.Location(),
		ast.NewConstantLookupNode(
			node.Location(),
			ast.NewPublicConstantNode(
				node.Location(),
				"Std",
			),
			ast.NewPublicConstantNode(
				node.Location(),
				"Pair",
			),
		),
		[]ast.ExpressionNode{
			node.Key,
			node.Value,
		},
		nil,
	)

	return c.checkExpression(newNode)
}

func (c *Checker) checkRangeLiteralNode(node *ast.RangeLiteralNode) ast.ExpressionNode {
	return c.checkRangeLiteralNodeWithType(node, nil)
}

func (c *Checker) checkRangeLiteralNodeWithType(node *ast.RangeLiteralNode, typ *types.Generic) ast.ExpressionNode {
	var valueTypes []types.Type
	if node.Start != nil {
		node.Start = c.checkExpression(node.Start)
		valueTypes = append(valueTypes, c.ToNonLiteral(c.TypeOf(node.Start), false))
	}
	if node.End != nil {
		node.End = c.checkExpression(node.End)
		valueTypes = append(valueTypes, c.ToNonLiteral(c.TypeOf(node.End), false))
	}

	var rangeClassName symbol.Symbol
	switch node.Op.Type {
	case token.CLOSED_RANGE_OP:
		if node.Start == nil {
			rangeClassName = symbol.C_BeginlessClosedRange
		} else if node.End == nil {
			rangeClassName = symbol.C_EndlessClosedRange
		} else {
			rangeClassName = symbol.C_ClosedRange
		}
	case token.OPEN_RANGE_OP:
		if node.Start == nil {
			rangeClassName = symbol.C_BeginlessOpenRange
		} else if node.End == nil {
			rangeClassName = symbol.C_EndlessOpenRange
		} else {
			rangeClassName = symbol.C_OpenRange
		}
	case token.LEFT_OPEN_RANGE_OP:
		if node.Start == nil {
			rangeClassName = symbol.C_BeginlessClosedRange
		} else if node.End == nil {
			rangeClassName = symbol.C_EndlessOpenRange
		} else {
			rangeClassName = symbol.C_LeftOpenRange
		}
	case token.RIGHT_OPEN_RANGE_OP:
		if node.Start == nil {
			rangeClassName = symbol.C_BeginlessOpenRange
		} else if node.End == nil {
			rangeClassName = symbol.C_EndlessClosedRange
		} else {
			rangeClassName = symbol.C_RightOpenRange
		}
	}

	rangeClass := c.Std(rangeClassName).(*types.Class)
	if typ != nil && !c.IsTheSameNamespace(typ.Namespace, rangeClass) && !c.isSubtype(c.StdRange(), typ.Namespace, nil) {
		typ = nil
	}
	comp := c.Std(symbol.C_Comparable).(*types.Interface)
	valueType := c.NewNormalisedUnion(valueTypes...)
	comparableValueType := types.NewGenericWithTypeArgs(comp, valueType)

	if typ != nil && c.isSubtype(valueType, typ.TypeArguments.Get(0).Type, nil) {
		node.SetType(typ)
	} else if len(valueTypes) == 0 {
		c.addFailure(
			"cannot infer the type argument in a range literal",
			node.Location(),
		)
		generic := types.NewGenericWithTypeArgs(rangeClass, types.Untyped{})
		node.SetType(generic)
	} else if !c.isSubtype(valueType, comparableValueType, node.Location()) {
		c.addFailure(
			fmt.Sprintf(
				"type %s is not comparable and cannot be used in range literals",
				types.InspectWithColor(valueType),
			),
			node.Location(),
		)
		generic := types.NewGenericWithTypeArgs(rangeClass, types.Untyped{})
		node.SetType(generic)
	} else {
		generic := types.NewGenericWithTypeArgs(rangeClass, valueType)
		node.SetType(generic)
	}

	return node
}

func (c *Checker) checkHashRecordLiteralNode(node *ast.HashRecordLiteralNode) ast.ExpressionNode {
	return c.checkHashRecordLiteralNodeWithType(node, nil)
}

func (c *Checker) checkHashRecordLiteralNodeWithType(node *ast.HashRecordLiteralNode, typ *types.Generic) ast.ExpressionNode {
	keyTypes, valueTypes := c.checkRecordPairs(node.Elements)
	keyType := c.NewNormalisedUnion(keyTypes...)
	valueType := c.NewNormalisedUnion(valueTypes...)

	if typ != nil &&
		c.isSubtype(keyType, typ.TypeArguments.Get(0).Type, nil) &&
		c.isSubtype(valueType, typ.TypeArguments.Get(1).Type, nil) {
		node.SetType(typ)
	} else if len(keyTypes) == 0 {
		generic := types.NewGenericWithTypeArgs(c.StdHashRecord(), types.Any{}, types.Any{})
		node.SetType(generic)
	} else {
		generic := types.NewGenericWithTypeArgs(c.StdHashRecord(), keyType, valueType)
		node.SetType(generic)
	}

	return node
}

type CheckExpressionFunc func(ast.ExpressionNode) ast.ExpressionNode

func (c *Checker) checkModifierInCollection(node *ast.ModifierNode, fn CheckExpressionFunc) ast.ExpressionNode {
	switch node.Modifier.Type {
	case token.IF:
		return c.checkCollectionIfModifier(node, fn)
	case token.UNLESS:
		return c.checkCollectionUnlessModifier(node, fn)
	default:
		if c.HasLSPData() {
			return node
		}
		panic(fmt.Sprintf("invalid collection modifier: %#v", node.Modifier))
	}
}

func (c *Checker) checkTupleElements(elements []ast.ExpressionNode) []types.Type {
	var elementTypes []types.Type
	for i, elementNode := range elements {
		elementNode = c.checkTupleElement(elementNode)
		elements[i] = elementNode
		elementTypes = append(elementTypes, c.ToNonLiteral(c.typeOfGuardVoid(elementNode), false))
	}

	return elementTypes
}

func (c *Checker) checkTupleElement(node ast.ExpressionNode) ast.ExpressionNode {
	switch e := node.(type) {
	case *ast.ModifierNode:
		return c.checkModifierInCollection(e, c.checkTupleElement)
	case *ast.ModifierIfElseNode:
		return c.checkCollectionIfElseModifier(e, c.checkTupleElement)
	case *ast.ModifierForInNode:
		return c.checkCollectionForInModifier(e, c.checkTupleElement)
	case *ast.KeyValueExpressionNode:
		return c.checkArrayListKeyValueExpression(e)
	case *ast.SplatExpressionNode:
		return c.checkCollectionSplatExpression(e)
	default:
		return c.checkExpression(node)
	}
}

func (c *Checker) checkCollectionSplatExpression(node *ast.SplatExpressionNode) ast.ExpressionNode {
	// transform `[1, *foo, 2]` into `[1, #__e for #__e in foo, 2]`
	elementIdentNode := ast.NewPublicIdentifierNode(node.Location(), symbol.ReservedIdentifierName("e"))
	newNode := ast.NewModifierForInNode(
		node.Location(),
		elementIdentNode,
		elementIdentNode,
		node.Value,
	)
	return c.checkTupleElement(newNode)
}

func (c *Checker) checkArrayListKeyValueExpression(node *ast.KeyValueExpressionNode) *ast.KeyValueExpressionNode {
	node.Key = c.checkExpression(node.Key)
	keyType := c.typeOfGuardVoid(node.Key)
	if !c.isSubtype(keyType, c.StdAnyInt(), node.Key.Location()) {
		c.addFailure(
			fmt.Sprintf(
				"index must be an integer, got type `%s`",
				types.InspectWithColor(keyType),
			),
			node.Key.Location(),
		)
	}

	node.Value = c.checkExpression(node.Value)
	node.SetType(
		types.NewNilable(c.ToNonLiteral(c.TypeOf(node.Value), false)),
	)
	return node
}

func (c *Checker) checkHashSetElements(elements []ast.ExpressionNode) []types.Type {
	var elementTypes []types.Type
	for i, elementNode := range elements {
		elementNode = c.checkHashSetElement(elementNode)
		elements[i] = elementNode
		elementTypes = append(elementTypes, c.ToNonLiteral(c.typeOfGuardVoid(elementNode), false))
	}

	return elementTypes
}

func (c *Checker) checkHashSetElement(node ast.ExpressionNode) ast.ExpressionNode {
	switch e := node.(type) {
	case *ast.ModifierNode:
		return c.checkModifierInCollection(e, c.checkHashSetElement)
	case *ast.ModifierIfElseNode:
		return c.checkCollectionIfElseModifier(e, c.checkHashSetElement)
	case *ast.ModifierForInNode:
		return c.checkCollectionForInModifier(e, c.checkHashSetElement)
	case *ast.SplatExpressionNode:
		return c.checkCollectionSplatExpression(e)
	default:
		return c.checkExpression(node)
	}
}

func (c *Checker) checkArrayListLiteralNode(node *ast.ArrayListLiteralNode) ast.ExpressionNode {
	return c.checkArrayListLiteralNodeWithType(node, nil)
}

func (c *Checker) checkArrayListLiteralNodeWithType(node *ast.ArrayListLiteralNode, typ *types.Generic) ast.ExpressionNode {
	elementTypes := c.checkTupleElements(node.Elements)
	elementType := c.NewNormalisedUnion(elementTypes...)

	if typ != nil && c.isSubtype(elementType, typ.TypeArguments.Get(0).Type, nil) {
		node.SetType(typ)
	} else if len(elementTypes) == 0 {
		node.SetType(types.NewGenericWithTypeArgs(c.StdArrayList(), types.Any{}))
	} else {
		node.SetType(types.NewGenericWithTypeArgs(c.StdArrayList(), elementType))
	}

	if node.Capacity != nil {
		node.Capacity = c.checkExpression(node.Capacity)
		capacityType := c.TypeOf(node.Capacity)
		if !c.isSubtype(capacityType, c.StdAnyInt(), nil) {
			c.addFailure(
				fmt.Sprintf(
					"capacity must be an integer, got `%s`",
					types.InspectWithColor(capacityType),
				),
				node.Location(),
			)
		}
	}

	return node
}

func checkSpecialCollectionLiteralNode[E ast.ExpressionNode](c *Checker, collectionType types.Namespace, elementType types.Type, elements []E, capacity ast.ExpressionNode) types.Type {
	for _, elementNode := range elements {
		c.checkExpression(elementNode)
	}

	generic := types.NewGenericWithTypeArgs(collectionType, elementType)

	if capacity != nil {
		capacity = c.checkExpression(capacity)
		capacityType := c.TypeOf(capacity)
		if !c.isSubtype(capacityType, c.StdAnyInt(), nil) {
			c.addFailure(
				fmt.Sprintf(
					"capacity must be an integer, got `%s`",
					types.InspectWithColor(capacityType),
				),
				capacity.Location(),
			)
		}
	}

	return generic
}

func checkIntCollectionLiteralNode(c *Checker, collectionType types.Namespace, elements []ast.IntCollectionContentNode, capacity ast.ExpressionNode) types.Type {
	for _, elementNode := range elements {
		c.checkExpression(elementNode)
	}

	if capacity != nil {
		capacity = c.checkExpression(capacity)
		capacityType := c.TypeOf(capacity)
		if !c.isSubtype(capacityType, c.StdAnyInt(), nil) {
			c.addFailure(
				fmt.Sprintf(
					"capacity must be an integer, got `%s`",
					types.InspectWithColor(capacityType),
				),
				capacity.Location(),
			)
		}
	}

	var largestElement *value.BigInt
	for _, elementNode := range elements {
		n, ok := elementNode.(*ast.IntLiteralNode)
		if !ok {
			continue
		}

		val, err := value.ParseBigInt(n.Value, 0)
		if err.IsNotUndefined() {
			c.addFailure(err.Error(), elementNode.Location())
		}
		if largestElement == nil || val.GreaterThanBigInt(largestElement) {
			largestElement = val
		}
	}
	if c.IsFailure() {
		return types.Untyped{}
	}

	maxUInt64 := value.ToElkBigInt(big.NewInt(0).SetUint64(math.MaxUint64))
	maxUInt32 := value.ToElkBigInt(big.NewInt(0).SetUint64(math.MaxUint32))
	maxUInt16 := value.SmallInt(math.MaxUint16)
	maxUInt8 := value.SmallInt(math.MaxUint8)

	var elementType types.Type
	if largestElement == nil {
		elementType = c.Std(symbol.C_UInt8)
	} else if largestElement.GreaterThanBigInt(maxUInt64) {
		elementType = c.Std(symbol.C_Int)
	} else if largestElement.GreaterThanBigInt(maxUInt32) {
		elementType = c.Std(symbol.C_UInt64)
	} else if largestElement.GreaterThanSmallInt(maxUInt16) {
		elementType = c.Std(symbol.C_UInt32)
	} else if largestElement.GreaterThanSmallInt(maxUInt8) {
		elementType = c.Std(symbol.C_UInt16)
	} else {
		elementType = c.Std(symbol.C_UInt8)
	}

	generic := types.NewGenericWithTypeArgs(collectionType, elementType)
	return generic
}

func (c *Checker) checkBinArrayListLiteralNode(node *ast.BinArrayListLiteralNode) ast.ExpressionNode {
	typ := checkIntCollectionLiteralNode(
		c,
		c.StdArrayList(),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkHexArrayListLiteralNode(node *ast.HexArrayListLiteralNode) ast.ExpressionNode {
	typ := checkIntCollectionLiteralNode(
		c,
		c.StdArrayList(),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkSymbolArrayListLiteralNode(node *ast.SymbolArrayListLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdArrayList(),
		c.Std(symbol.C_Symbol),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkWordArrayListLiteralNode(node *ast.WordArrayListLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdArrayList(),
		c.Std(symbol.C_String),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkBinArrayTupleLiteralNode(node *ast.BinArrayTupleLiteralNode) ast.ExpressionNode {
	typ := checkIntCollectionLiteralNode(
		c,
		c.StdArrayTuple(),
		node.Elements,
		nil,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkHexArrayTupleLiteralNode(node *ast.HexArrayTupleLiteralNode) ast.ExpressionNode {
	typ := checkIntCollectionLiteralNode(
		c,
		c.StdArrayTuple(),
		node.Elements,
		nil,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkSymbolArrayTupleLiteralNode(node *ast.SymbolArrayTupleLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdArrayTuple(),
		c.Std(symbol.C_Symbol),
		node.Elements,
		nil,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkWordArrayTupleLiteralNode(node *ast.WordArrayTupleLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdArrayTuple(),
		c.Std(symbol.C_String),
		node.Elements,
		nil,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkBinHashSetLiteralNode(node *ast.BinHashSetLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdHashSet(),
		c.Std(symbol.C_Int),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkHexHashSetLiteralNode(node *ast.HexHashSetLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdHashSet(),
		c.Std(symbol.C_Int),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkSymbolHashSetLiteralNode(node *ast.SymbolHashSetLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdHashSet(),
		c.Std(symbol.C_Symbol),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkWordHashSetLiteralNode(node *ast.WordHashSetLiteralNode) ast.ExpressionNode {
	typ := checkSpecialCollectionLiteralNode(
		c,
		c.StdHashSet(),
		c.Std(symbol.C_String),
		node.Elements,
		node.Capacity,
	)
	node.SetType(typ)

	return node
}

func (c *Checker) checkHashSetLiteralNode(node *ast.HashSetLiteralNode) ast.ExpressionNode {
	return c.checkHashSetLiteralNodeWithType(node, nil)
}

func (c *Checker) checkHashSetLiteralNodeWithType(node *ast.HashSetLiteralNode, typ *types.Generic) ast.ExpressionNode {
	elementTypes := c.checkHashSetElements(node.Elements)
	elementType := c.NewNormalisedUnion(elementTypes...)

	if typ != nil && c.isSubtype(elementType, typ.TypeArguments.Get(0).Type, nil) {
		node.SetType(typ)
	} else if len(elementTypes) == 0 {
		node.SetType(types.NewGenericWithTypeArgs(c.StdHashSet(), types.Any{}))
	} else {
		node.SetType(types.NewGenericWithTypeArgs(c.StdHashSet(), elementType))
	}

	if node.Capacity != nil {
		node.Capacity = c.checkExpression(node.Capacity)
		capacityType := c.TypeOf(node.Capacity)
		if !c.isSubtype(capacityType, c.StdAnyInt(), nil) {
			c.addFailure(
				fmt.Sprintf(
					"capacity must be an integer, got `%s`",
					types.InspectWithColor(capacityType),
				),
				node.Location(),
			)
		}
	}

	return node
}

func (c *Checker) checkArrayTupleLiteralNode(node *ast.ArrayTupleLiteralNode) ast.ExpressionNode {
	return c.checkArrayTupleLiteralNodeWithType(node, nil)
}

func (c *Checker) checkArrayTupleLiteralNodeWithType(node *ast.ArrayTupleLiteralNode, typ *types.Generic) ast.ExpressionNode {
	elementTypes := c.checkTupleElements(node.Elements)
	elementType := c.NewNormalisedUnion(elementTypes...)

	if typ != nil && c.isSubtype(elementType, typ.TypeArguments.Get(0).Type, nil) {
		node.SetType(typ)
	} else if len(elementTypes) == 0 {
		node.SetType(types.NewGenericWithTypeArgs(c.StdArrayTuple(), types.Any{}))
	} else {
		node.SetType(types.NewGenericWithTypeArgs(c.StdArrayTuple(), elementType))
	}

	return node
}

func (c *Checker) checkContinueExpressionNode(node *ast.ContinueExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	var typ types.Type
	if node.Value == nil {
		typ = types.Nil{}
	} else {
		node.Value = c.checkExpression(node.Value)
		typ = c.typeOfGuardVoid(node.Value)
	}

	loop := c.findLoop(c.identifierToName(node.Label), node.Location())
	if loop != nil && !loop.returnsValueFromLastIteration {
		if loop.returnType == nil {
			loop.returnType = typ
		} else {
			loop.returnType = c.NewNormalisedUnion(loop.returnType, typ)
		}
	}

	return node
}

func (c *Checker) checkBreakExpressionNode(node *ast.BreakExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	var typ types.Type
	if node.Value == nil {
		typ = types.Nil{}
	} else {
		node.Value = c.checkExpression(node.Value)
		typ = c.typeOfGuardVoid(node.Value)
	}

	loop := c.findLoop(c.identifierToName(node.Label), node.Location())
	if loop != nil {
		if loop.returnType == nil {
			loop.returnType = typ
		} else {
			loop.returnType = c.NewNormalisedUnion(loop.returnType, typ)
		}
	}

	return node
}

func (c *Checker) checkReturnExpressionNode(node *ast.ReturnExpressionNode) ast.ExpressionNode {
	var typ types.Type
	if node.Value == nil {
		typ = types.Nil{}
	} else {
		node.Value = c.checkExpressionWithTailPosition(node.Value, true)
		typ = c.typeOfGuardVoid(node.Value)
	}

	if c.shouldInferClosureReturnType() && !c.isReadonly() {
		c.addToReturnType(typ)
		return node
	}

	if node.Value != nil && types.IsVoid(c.returnType) {
		c.addWarning(
			"values returned in void context will be ignored",
			node.Value.Location(),
		)
	}
	c.checkCanAssign(typ, c.returnType, node.Location())

	return node
}

func (c *Checker) checkAwaitExpressionNode(node *ast.AwaitExpressionNode) ast.ExpressionNode {
	var typ types.Type

	node.Value = c.checkExpression(node.Value)
	typ = c.typeOfGuardVoid(node.Value)

	if !c.IsSubtype(typ, c.Std(symbol.C_Promise)) {
		c.addFailure(
			"only promises can be awaited",
			node.Value.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}

	promiseType, ok := typ.(*types.Generic)
	if !ok {
		node.SetType(types.Untyped{})
		return node
	}
	returnType := promiseType.Get(0).Type
	throwType := promiseType.Get(1).Type

	c.checkThrowType(throwType, node.Location())
	node.SetType(returnType)
	return node
}

func (c *Checker) checkYieldExpressionNode(node *ast.YieldExpressionNode) ast.ExpressionNode {
	if !c.isGenerator() {
		c.addFailure(
			"yield cannot be used outside of generators",
			node.Location(),
		)
	}

	var typ types.Type
	if node.Value == nil {
		typ = types.Nil{}
	} else {
		node.Value = c.checkExpressionWithTailPosition(node.Value, true)
		typ = c.typeOfGuardVoid(node.Value)
	}

	if node.Forward {
		var throwType types.Type
		typ, throwType = c.checkIsIterable(typ, node.Value.Location())
		c.checkThrowType(throwType, node.Location())
	}

	if c.shouldInferClosureReturnType() && !c.isReadonly() {
		c.addToReturnType(typ)
		return node
	}

	if node.Value != nil && types.IsVoid(c.returnType) {
		c.addWarning(
			"values yielded in void context will be ignored",
			node.Value.Location(),
		)
	}
	c.checkCanAssign(typ, c.returnType, node.Location())

	return node
}

func (c *Checker) checkLabeledExpressionNode(node *ast.LabeledExpressionNode) ast.ExpressionNode {
	switch expr := node.Expression.(type) {
	case *ast.LoopExpressionNode:
		node.Expression = c.checkLoopExpressionNode(node.Label, expr)
	case *ast.WhileExpressionNode:
		node.Expression = c.checkWhileExpressionNode(node.Label, expr)
	case *ast.UntilExpressionNode:
		node.Expression = c.checkUntilExpressionNode(node.Label, expr)
	case *ast.NumericForExpressionNode:
		node.Expression = c.checkNumericForExpressionNode(node.Label, expr)
	case *ast.ForInExpressionNode:
		node.Expression = c.checkForInExpressionNode(node.Label, expr)
	case *ast.ModifierNode:
		switch expr.Modifier.Type {
		case token.WHILE:
			node.Expression = c.checkWhileModifierNode(node.Label, expr)
		case token.UNTIL:
			node.Expression = c.checkUntilModifierNode(node.Label, expr)
		default:
			node.Expression = c.checkExpression(node.Expression)
		}
	case *ast.ModifierForInNode:
		node.Expression = c.checkModifierForInExpressionNode(node.Label, expr)
	default:
		node.Expression = c.checkExpression(node.Expression)
	}
	return node
}

func (c *Checker) checkNumericForExpressionNode(label string, node *ast.NumericForExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Initialiser = c.checkExpression(node.Initialiser)

	node.Condition = c.checkExpression(node.Condition)
	conditionType := c.typeOfGuardVoid(node.Condition)

	var typ types.Type
	var endless bool
	var noop bool
	if node.Condition == nil {
		endless = true
		typ = types.Never{}
	}
	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		endless = true
		typ = types.Never{}
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this loop will never execute since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ThenBody) > 0 {
			c.addUnreachableCodeError(node.ThenBody[0].Location())
		}
		noop = true
		typ = types.Nil{}
	}
	loop := c.registerLoop(label, endless)

	c.pushConditionalLocalEnv(false, position.JoinSpanOfCollection(node.ThenBody))
	c.narrowCondition(node.Condition, assumptionTruthy)

	thenType, _ := c.checkStatements(&node.ThenBody, false)

	node.Increment = c.checkExpression(node.Increment)
	c.popLocalEnv()

	c.popLocalEnv()

	if noop {
		node.SetType(typ)
		return node
	}
	if typ == nil {
		typ = c.ToNilable(thenType)
	}
	if loop.returnType != nil {
		typ = c.NewNormalisedUnion(typ, loop.returnType)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) addUseLocationToInstanceVariable(ivar *types.InstanceVariable, namespace types.Namespace, loc *position.Location) {
	if c.LSPData == nil || loc == nil {
		return
	}

	c.addIdentifierInstance(ivar, loc)
	ivar.AddUseFile(loc.FilePath)

	ivarKey := ivar.Identifier(namespace)
	c.LSPData.AddUse(ivarKey, loc)
}

func (c *Checker) checkModifierForInExpressionNode(label string, node *ast.ModifierForInNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	loop := c.registerLoop(label, true)

	node.InExpression = c.checkExpression(node.InExpression)
	inType := c.TypeOf(node.InExpression)
	returnType, throwType := c.checkIsIterable(inType, node.InExpression.Location())
	c.checkThrowType(throwType, node.Location())

	node.Pattern, _ = c.checkPattern(node.Pattern, returnType)

	c.pushConditionalLocalEnv(false, node.ThenExpression.Span())
	node.ThenExpression = c.checkExpression(node.ThenExpression)
	c.popLocalEnv()

	c.popLoop()
	c.popLocalEnv()
	typ := loop.returnType
	if typ == nil {
		typ = types.Nil{}
	} else {
		typ = c.ToNilable(typ)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) checkRecordForInModifier(node *ast.ModifierForInNode) (keyType, valueType types.Type) {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())

	node.InExpression = c.checkExpression(node.InExpression)
	inType := c.TypeOf(node.InExpression)
	returnType, throwType := c.checkIsIterable(inType, node.InExpression.Location())
	c.checkThrowType(throwType, node.Location())

	node.Pattern, _ = c.checkPattern(node.Pattern, returnType)

	c.pushConditionalLocalEnv(false, node.ThenExpression.Span())
	switch then := node.ThenExpression.(type) {
	case *ast.KeyValueExpressionNode:
		then.Key = c.checkExpression(then.Key)
		keyType = c.typeOfGuardVoid(then.Key)

		then.Value = c.checkExpression(then.Value)
		valueType = c.typeOfGuardVoid(then.Value)
	case *ast.SymbolKeyValueExpressionNode:
		keyType = types.NewSymbolLiteral(c.identifierToName(then.Key))

		then.Value = c.checkExpression(then.Value)
		valueType = c.typeOfGuardVoid(then.Value)
	default:
		if c.HasLSPData() {
			return nil, nil
		}
		panic(fmt.Sprintf("invalid record element: %#v", then))
	}
	c.popLocalEnv()

	c.popLocalEnv()

	return keyType, valueType
}

func (c *Checker) checkCollectionForInModifier(node *ast.ModifierForInNode, fn CheckExpressionFunc) ast.ExpressionNode {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.InExpression = c.checkExpression(node.InExpression)
	inType := c.TypeOf(node.InExpression)
	returnType, throwType := c.checkIsIterable(inType, node.InExpression.Location())
	c.checkThrowType(throwType, node.Location())

	node.Pattern, _ = c.checkPattern(node.Pattern, returnType)

	c.pushConditionalLocalEnv(false, node.ThenExpression.Span())
	node.ThenExpression = fn(node.ThenExpression)
	thenType := c.TypeOf(node.ThenExpression)
	c.popLocalEnv()

	c.popLocalEnv()
	node.SetType(thenType)
	return node
}

func (c *Checker) checkForInExpressionNode(label string, node *ast.ForInExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	loop := c.registerLoop(label, true)

	node.InExpression = c.checkExpression(node.InExpression)
	inType := c.TypeOf(node.InExpression)
	returnType, throwType := c.checkIsIterable(inType, node.InExpression.Location())
	c.checkThrowType(throwType, node.Location())

	prevMode := c.mode
	c.mode = valuePatternMode

	node.Pattern, _ = c.checkPattern(node.Pattern, returnType)

	c.mode = prevMode

	c.pushConditionalLocalEnv(false, position.JoinSpanOfCollection(node.ThenBody))
	c.checkStatements(&node.ThenBody, false)
	c.popLocalEnv()

	c.popLoop()
	c.popLocalEnv()
	typ := loop.returnType
	if typ == nil {
		typ = types.Nil{}
	} else {
		typ = c.ToNilable(typ)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) checkIsIterable(typ types.Type, location *position.Location) (types.Type, types.Type) {
	iterable := c.StdPrimitiveIterable()
	iterableOfAny := types.NewGenericWithUpperBoundTypeArgs(iterable)

	if c.isSubtype(typ, iterableOfAny, location) {
		return c.getIteratorElementType(typ, location)
	}

	c.addFailure(
		fmt.Sprintf(
			"type `%s` cannot be iterated over, it does not implement `%s`",
			types.InspectWithColor(typ),
			types.InspectWithColor(iterableOfAny),
		),
		location,
	)
	return types.Untyped{}, types.Untyped{}
}

func (c *Checker) GetIteratorElementType(typ types.Type) (types.Type, types.Type) {
	return c.getIteratorElementType(typ, nil)
}

func (c *Checker) GetIteratorType(typ types.Type) types.Type {
	return c.getIteratorType(typ, nil)
}

func (c *Checker) getIteratorType(typ types.Type, location *position.Location) types.Type {
	iterMethod := c.GetMethod(typ, symbol.L_iter, location)
	if iterMethod == nil {
		return types.Untyped{}
	}

	return iterMethod.ReturnType
}

func (c *Checker) getIteratorElementType(typ types.Type, location *position.Location) (types.Type, types.Type) {
	iterMethod := c.GetMethod(typ, symbol.L_iter, location)
	if iterMethod == nil {
		return types.Untyped{}, types.Untyped{}
	}

	nextMethod := c.GetMethod(iterMethod.ReturnType, symbol.L_next, location)
	if nextMethod == nil {
		return types.Untyped{}, types.Untyped{}
	}

	throwType := c.differenceType(nextMethod.ThrowType, types.NewSymbolLiteral("stop_iteration"))
	return nextMethod.ReturnType, throwType
}

func (c *Checker) checkLoopExpressionNode(label string, node *ast.LoopExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	loop := c.registerLoop(label, true)
	c.pushConditionalLocalEnv(false, node.Span())
	c.checkStatements(&node.ThenBody, false)
	c.popLocalEnv()
	c.popLoop()

	if loop.returnType == nil {
		node.SetType(types.Never{})
	} else {
		node.SetType(loop.returnType)
	}
	return node
}

func (c *Checker) checkUntilExpressionNode(label string, node *ast.UntilExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Condition = c.checkExpression(node.Condition)
	conditionType := c.typeOfGuardVoid(node.Condition)

	var typ types.Type
	var endless bool
	var noop bool
	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this loop will never execute since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ThenBody) > 0 {
			c.addUnreachableCodeError(node.ThenBody[0].Location())
		}
		noop = true
		typ = types.Nil{}
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		endless = true
		typ = types.Never{}
	}
	loop := c.registerLoop(label, endless)

	c.pushConditionalLocalEnv(false, position.JoinSpanOfCollection(node.ThenBody))
	c.narrowCondition(node.Condition, assumptionFalsy)
	thenType, _ := c.checkStatements(&node.ThenBody, false)
	c.popLocalEnv()

	c.popLocalEnv()

	if noop {
		node.SetType(typ)
		return node
	}
	if typ == nil {
		typ = c.ToNilable(thenType)
	}
	if loop.returnType != nil {
		typ = c.NewNormalisedUnion(typ, loop.returnType)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) checkUntilModifierNode(label string, node *ast.ModifierNode) ast.ExpressionNode {
	c.pushConditionalLocalEnv(false, node.Span())
	node.Right = c.checkExpression(node.Right)
	conditionType := c.typeOfGuardVoid(node.Right)

	var typ types.Type
	var endless bool
	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		endless = true
		typ = types.Never{}
	}
	c.popLocalEnv()

	c.pushConditionalLocalEnv(false, node.Left.Span())
	loop := c.registerLoop(label, endless)
	node.Left = c.checkExpression(node.Left)
	thenType := c.TypeOf(node.Left)

	c.popLocalEnv()

	if typ == nil {
		typ = c.ToNilable(thenType)
	}
	if loop.returnType != nil {
		typ = c.NewNormalisedUnion(typ, loop.returnType)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) checkWhileExpressionNode(label string, node *ast.WhileExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Condition = c.checkExpression(node.Condition)
	conditionType := c.typeOfGuardVoid(node.Condition)

	var typ types.Type
	var endless bool
	var noop bool
	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		endless = true
		typ = types.Never{}
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this loop will never execute since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ThenBody) > 0 {
			c.addUnreachableCodeError(node.ThenBody[0].Location())
		}
		noop = true
		typ = types.Nil{}
	}
	loop := c.registerLoop(label, endless)

	c.pushConditionalLocalEnv(false, position.JoinSpanOfCollection(node.ThenBody))
	c.narrowCondition(node.Condition, assumptionTruthy)
	thenType, _ := c.checkStatements(&node.ThenBody, false)
	c.popLocalEnv()

	c.popLocalEnv()

	if noop {
		node.SetType(typ)
		return node
	}
	if typ == nil {
		typ = c.ToNilable(thenType)
	}
	if loop.returnType != nil {
		typ = c.NewNormalisedUnion(typ, loop.returnType)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) checkWhileModifierNode(label string, node *ast.ModifierNode) ast.ExpressionNode {
	c.pushConditionalLocalEnv(false, node.Span())
	node.Right = c.checkExpression(node.Right)
	conditionType := c.typeOfGuardVoid(node.Right)

	var typ types.Type
	var endless bool
	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		endless = true
		typ = types.Never{}
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
	}
	c.popLocalEnv()

	c.pushConditionalLocalEnv(false, node.Left.Span())
	loop := c.registerLoop(label, endless)
	node.Left = c.checkExpression(node.Left)
	thenType := c.TypeOf(node.Left)

	c.popLocalEnv()

	if typ == nil {
		typ = c.ToNilable(thenType)
	}
	if loop.returnType != nil {
		typ = c.NewNormalisedUnion(typ, loop.returnType)
	}
	node.SetType(typ)
	return node
}

func (c *Checker) checkTypeofExpressionNode(node *ast.TypeofExpressionNode) ast.ExpressionNode {
	node.Value = c.checkExpression(node.Value)
	typ := c.TypeOf(node.Value)
	fmt.Printf("typeof: %s\n", types.InspectWithColor(typ))
	node.SetType(typ)
	return node
}

func (c *Checker) checkUnlessExpressionNode(node *ast.UnlessExpressionNode, tailPosition bool) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Condition = c.checkExpression(node.Condition)
	conditionType := c.typeOfGuardVoid(node.Condition)

	hasElse := len(node.ElseBody) > 0

	c.pushConditionalLocalEnv(hasElse, position.JoinSpanOfCollection(node.ThenBody))
	c.narrowCondition(node.Condition, assumptionFalsy)
	thenType, _ := c.checkStatements(&node.ThenBody, tailPosition)
	c.popLocalEnv()

	c.pushConditionalLocalEnv(hasElse, position.JoinSpanOfCollection(node.ElseBody))
	prevMode := c.mode
	if types.IsNever(thenType) {
		c.mode = mutateLocalsInNarrowing
	}
	c.narrowCondition(node.Condition, assumptionTruthy)
	if types.IsNever(thenType) {
		c.mode = prevMode
	}

	elseType, _ := c.checkStatements(&node.ElseBody, tailPosition)
	c.popLocalEnv()

	c.popLocalEnv()

	if hasElse {
		c.initialiseConditionalLocals()
	}

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ThenBody) > 0 {
			c.addUnreachableCodeError(node.ThenBody[0].Location())
		}
		node.SetType(elseType)
		return node
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ElseBody) > 0 {
			c.addUnreachableCodeError(node.ElseBody[0].Location())
		}
		node.SetType(thenType)
		return node
	}

	node.SetType(c.NewNormalisedUnion(thenType, elseType))
	return node
}

func (c *Checker) checkModifierNode(node *ast.ModifierNode, tailPosition bool) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	switch node.Modifier.Type {
	case token.IF:
		return c.checkIfExpressionNode(
			ast.NewIfExpressionNode(
				node.Location(),
				node.Right,
				ast.ExpressionToStatements(node.Left),
				nil,
			),
			tailPosition,
		)
	case token.UNLESS:
		return c.checkUnlessExpressionNode(
			ast.NewUnlessExpressionNode(
				node.Location(),
				node.Right,
				ast.ExpressionToStatements(node.Left),
				nil,
			),
			tailPosition,
		)
	case token.WHILE:
		return c.checkWhileModifierNode("", node)
	case token.UNTIL:
		return c.checkUntilModifierNode("", node)
	default:
		c.addFailure(
			fmt.Sprintf("illegal modifier: %s", node.Modifier.FetchValue()),
			node.Location(),
		)
		return node
	}
}

func (c *Checker) checkModifierIfElseNode(node *ast.ModifierIfElseNode, tailPosition bool) ast.ExpressionNode {
	return c.checkIfExpressionNode(
		ast.NewIfExpressionNode(
			node.Location(),
			node.Condition,
			ast.ExpressionToStatements(node.ThenExpression),
			ast.ExpressionToStatements(node.ElseExpression),
		),
		tailPosition,
	)
}

func (c *Checker) checkIfExpressionNode(node *ast.IfExpressionNode, tailPosition bool) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())

	prevConditionFlagValue := c.flags.HasFlag(conditionFlag)
	c.flags.SetFlag(conditionFlag)
	node.Condition = c.checkExpression(node.Condition)
	c.flags.SetFlagValue(conditionFlag, prevConditionFlagValue)

	conditionType := c.typeOfGuardVoid(node.Condition)

	hasElse := len(node.ElseBody) > 0

	c.pushConditionalLocalEnv(hasElse, position.JoinSpanOfCollection(node.ThenBody))
	c.narrowCondition(node.Condition, assumptionTruthy)
	thenType, _ := c.checkStatements(&node.ThenBody, tailPosition)
	c.popLocalEnv()

	c.pushConditionalLocalEnv(hasElse, position.JoinSpanOfCollection(node.ElseBody))

	prevMode := c.mode
	if types.IsNever(thenType) {
		c.mode = mutateLocalsInNarrowing
	}
	c.narrowCondition(node.Condition, assumptionFalsy)
	if types.IsNever(thenType) {
		c.mode = prevMode
	}

	elseType, _ := c.checkStatements(&node.ElseBody, tailPosition)
	c.popLocalEnv()

	c.popLocalEnv()

	if hasElse {
		c.initialiseConditionalLocals()
	}

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ElseBody) > 0 {
			c.addUnreachableCodeError(node.ElseBody[0].Location())
		}
		node.SetType(thenType)
		return node
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		if len(node.ThenBody) > 0 {
			c.addUnreachableCodeError(node.ThenBody[0].Location())
		}
		node.SetType(elseType)
		return node
	}

	node.SetType(c.NewNormalisedUnion(thenType, elseType))
	return node
}

func (c *Checker) checkCollectionIfElseModifier(node *ast.ModifierIfElseNode, fn CheckExpressionFunc) ast.ExpressionNode {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Condition = c.checkExpression(node.Condition)
	conditionType := c.typeOfGuardVoid(node.Condition)

	c.pushConditionalLocalEnv(true, node.ThenExpression.Span())
	c.narrowCondition(node.Condition, assumptionTruthy)
	node.ThenExpression = fn(node.ThenExpression)
	thenType := c.TypeOf(node.ThenExpression)
	c.popLocalEnv()

	c.pushConditionalLocalEnv(true, node.ElseExpression.Span())
	c.narrowCondition(node.Condition, assumptionFalsy)
	node.ElseExpression = fn(node.ElseExpression)
	elseType := c.TypeOf(node.ElseExpression)
	c.popLocalEnv()

	c.popLocalEnv()

	c.initialiseConditionalLocals()

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		c.addUnreachableCodeError(node.ElseExpression.Location())
		node.SetType(thenType)
		return node
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Condition.Location(),
		)
		c.addUnreachableCodeError(node.ThenExpression.Location())
		node.SetType(elseType)
		return node
	}

	node.SetType(c.NewNormalisedUnion(thenType, elseType))
	return node
}

func (c *Checker) checkCollectionIfModifier(node *ast.ModifierNode, fn CheckExpressionFunc) ast.ExpressionNode {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Right = c.checkExpression(node.Right)
	conditionType := c.typeOfGuardVoid(node.Right)

	c.pushConditionalLocalEnv(false, node.Left.Span())
	c.narrowCondition(node.Right, assumptionTruthy)
	node.Left = fn(node.Left)
	thenType := c.typeOfGuardVoid(node.Left)
	c.popLocalEnv()

	c.popLocalEnv()

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		node.SetType(thenType)
		return node
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		c.addUnreachableCodeError(node.Left.Location())
		node.SetType(types.Never{})
		return node
	}

	node.SetType(thenType)
	return node
}

func (c *Checker) checkCollectionUnlessModifier(node *ast.ModifierNode, fn CheckExpressionFunc) ast.ExpressionNode {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Right = c.checkExpression(node.Right)
	conditionType := c.typeOfGuardVoid(node.Right)

	c.pushConditionalLocalEnv(false, node.Left.Span())
	c.narrowCondition(node.Right, assumptionFalsy)
	node.Left = c.checkExpression(node.Left)
	thenType := c.typeOfGuardVoid(node.Left)
	c.popLocalEnv()

	c.popLocalEnv()

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		c.addUnreachableCodeError(node.Left.Location())
		node.SetType(types.Never{})
		return node
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		node.SetType(thenType)
		return node
	}

	node.SetType(thenType)
	return node
}

func (c *Checker) checkRecordIfModifier(node *ast.ModifierNode) (keyType, valueType types.Type) {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Right = c.checkExpression(node.Right)
	conditionType := c.typeOfGuardVoid(node.Right)

	c.pushConditionalLocalEnv(false, node.Left.Span())
	c.narrowCondition(node.Right, assumptionTruthy)
	switch l := node.Left.(type) {
	case *ast.KeyValueExpressionNode:
		l.Key = c.checkExpression(l.Key)
		keyType = c.TypeOf(l.Key)

		l.Value = c.checkExpression(l.Value)
		valueType = c.TypeOf(l.Value)
	case *ast.SymbolKeyValueExpressionNode:
		keyType = c.Std(symbol.C_Symbol)

		l.Value = c.checkExpression(l.Value)
		valueType = c.TypeOf(l.Value)
	default:
		if c.HasLSPData() {
			return nil, nil
		}
		panic(fmt.Sprintf("invalid record element node: %#v", node.Left))
	}
	c.popLocalEnv()

	c.popLocalEnv()

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		return keyType, valueType
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		c.addUnreachableCodeError(node.Left.Location())
		return types.Never{}, types.Never{}
	}

	return keyType, valueType
}

func (c *Checker) checkRecordUnlessModifier(node *ast.ModifierNode) (keyType, valueType types.Type) {
	c.pushNestedLocalEnv(defaultLocalEnvType, node.Span())
	node.Right = c.checkExpression(node.Right)
	conditionType := c.typeOfGuardVoid(node.Right)

	c.pushConditionalLocalEnv(false, node.Left.Span())
	c.narrowCondition(node.Right, assumptionFalsy)
	switch l := node.Left.(type) {
	case *ast.KeyValueExpressionNode:
		l.Key = c.checkExpression(l.Key)
		keyType = c.TypeOf(l.Key)

		l.Value = c.checkExpression(l.Value)
		valueType = c.TypeOf(l.Value)
	case *ast.SymbolKeyValueExpressionNode:
		keyType = c.Std(symbol.C_Symbol)

		l.Value = c.checkExpression(l.Value)
		valueType = c.TypeOf(l.Value)
	default:
		if c.HasLSPData() {
			return nil, nil
		}
		panic(fmt.Sprintf("invalid record element node: %#v", node.Left))
	}
	c.popLocalEnv()

	c.popLocalEnv()

	if c.IsTruthy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		c.addUnreachableCodeError(node.Left.Location())
		return types.Never{}, types.Never{}
	}
	if c.IsFalsy(conditionType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(conditionType),
			),
			node.Right.Location(),
		)
		return keyType, valueType
	}

	return keyType, valueType
}

func (c *Checker) checkDoExpressionNode(node *ast.DoExpressionNode) ast.ExpressionNode {
	var resultType types.Type

	hasFinally := len(node.Finally) > 0
	hasCatches := len(node.Catches) > 0
	if (hasFinally || hasCatches) && c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	if hasCatches {
		fullyCaughtTypes := make([]types.Type, 0, len(node.Catches))
		catchResultTypes := make([]types.Type, 0, len(node.Catches))

		for _, catchNode := range node.Catches {
			c.pushConditionalLocalEnv(false, catchNode.Span())
			if catchNode.StackTraceVar != nil {
				stackTraceVarName := c.identifierToName(catchNode.StackTraceVar)
				stackTraceType := c.Std(symbol.C_StackTrace)
				catchNode.StackTraceVar.SetType(stackTraceType)
				stackTraceVarNameSym := symbol.ToSymbol(stackTraceVarName)
				c.addLocal(
					stackTraceVarNameSym,
					newLocal(
						"Stack trace of the caught error.",
						stackTraceVarNameSym,
						stackTraceType,
						true,
						true,
						catchNode.StackTraceVar.Location(),
					),
				)
			}
			var fullyCaughtType types.Type
			catchNode.Pattern, fullyCaughtType = c.checkPattern(catchNode.Pattern, types.Any{})
			fullyCaughtTypes = append(fullyCaughtTypes, fullyCaughtType)

			catchResultType, _ := c.checkStatements(&catchNode.Body, false)
			catchResultTypes = append(catchResultTypes, catchResultType)

			c.popLocalEnv()
		}
		resultType = c.NewNormalisedUnion(catchResultTypes...)
		fullyCaughtType := c.NewNormalisedUnion(fullyCaughtTypes...)
		c.pushCatchScope(makeCatchScope(fullyCaughtType, hasFinally))
		defer c.popCatchScope()
	} else if hasFinally {
		c.pushCatchScope(makeCatchScope(types.Never{}, true))
		defer c.popCatchScope()
	}

	if hasFinally {
		c.pushNestedLocalEnv(defaultLocalEnvType, position.JoinSpanOfCollection(node.Finally))
		c.checkStatements(&node.Finally, false)
		c.popLocalEnv()
	}

	if len(node.Catches) > 0 {
		c.pushConditionalLocalEnv(false, position.JoinSpanOfCollection(node.Catches))
	} else {
		c.pushNestedLocalEnv(defaultLocalEnvType, position.JoinSpanOfCollection(node.Catches))
	}
	bodyResultType, _ := c.checkStatements(&node.Body, false)
	c.popLocalEnv()

	if resultType == nil {
		resultType = bodyResultType
	} else {
		resultType = c.NewNormalisedUnion(resultType, bodyResultType)
	}
	node.SetType(resultType)
	return node
}

func (c *Checker) checkMacroBoundaryNode(node *ast.MacroBoundaryNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	c.pushMacroBoundaryLocalEnv(node.Span())

	prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
	c.flags.SetFlag(inExpandedMacroFlag)
	resultType, _ := c.checkStatements(&node.Body, false)
	c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)

	c.popLocalEnv()

	node.SetType(resultType)
	return node
}

func (c *Checker) checkMacroArgumentNode(node *ast.MacroArgumentNode) ast.ExpressionNode {
	prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
	c.flags.SetFlag(inMacroArgumentFlag)
	result := c.checkExpression(node.Expression)
	c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

	node.SetType(c.TypeOf(result))
	return result
}

func (c *Checker) checkExpressionUnhygienicNode(node *ast.UnhygienicNode) *ast.UnhygienicNode {
	prevUnhygienic := c.isUnhygienic()
	c.setUnhygienic(true)

	node.Node = c.checkExpression(node.Node.(ast.ExpressionNode))

	c.setUnhygienic(prevUnhygienic)
	node.SetType(c.TypeOf(node.Node))
	return node
}

func (c *Checker) checkTypeUnhygienicNode(node *ast.UnhygienicNode) *ast.UnhygienicNode {
	prevUnhygienic := c.isUnhygienic()
	c.setUnhygienic(true)

	node.Node = c.checkTypeNode(node.Node.(ast.TypeNode))

	c.setUnhygienic(prevUnhygienic)
	node.SetType(c.TypeOf(node.Node))
	return node
}

func (c *Checker) checkPatternUnhygienicNode(node *ast.UnhygienicNode, matchedType types.Type) (result ast.PatternNode, fullyCapturedType types.Type) {
	prevUnhygienic := c.isUnhygienic()
	c.setUnhygienic(true)

	patternNode, fullyCapturedType := c.checkPattern(node.Node.(ast.PatternNode), matchedType)
	node.Node = patternNode

	c.setUnhygienic(prevUnhygienic)
	node.SetType(c.TypeOf(node.Node))
	return node, fullyCapturedType
}

func (c *Checker) checkPostfixExpressionNode(node *ast.PostfixExpressionNode) ast.ExpressionNode {
	switch node.Op.Type {
	case token.PLUS_PLUS:
		return c.checkPostfixExpression(node, "++")
	case token.MINUS_MINUS:
		return c.checkPostfixExpression(node, "--")
	default:
		c.addFailure(
			fmt.Sprintf("invalid unary operator %s", node.Op.String()),
			node.Location(),
		)
		return node
	}
}

func (c *Checker) checkNotOperator(node *ast.UnaryExpressionNode) ast.ExpressionNode {
	node.Right = c.checkExpression(node.Right)
	node.SetType(c.StdBool())
	return node
}

func (c *Checker) checkNilSafeSubscriptExpressionNode(node *ast.NilSafeSubscriptExpressionNode) ast.ExpressionNode {
	methodName, receiver, args, typ := c.checkSimpleMethodCall(
		node.Receiver,
		token.QUESTION_DOT,
		symbol.OpSubscript,
		nil,
		[]ast.ExpressionNode{node.Key},
		nil,
		node.Location(),
	)
	if methodName != symbol.OpSubscript {
		newNode := ast.NewMethodCallNode(
			node.Location(),
			receiver,
			token.New(node.Location(), token.QUESTION_DOT),
			ast.NewPublicIdentifierNode(node.Location(), methodName.String()),
			args,
			nil,
		)
		newNode.SetType(typ)
		return newNode
	}

	node.Receiver = receiver
	node.Key = args[0]
	node.SetType(typ)
	return node
}

func (c *Checker) checkSubscriptExpressionNode(node *ast.SubscriptExpressionNode) ast.ExpressionNode {
	methodName, receiver, args, typ := c.checkSimpleMethodCall(
		node.Receiver,
		token.DOT,
		symbol.OpSubscript,
		nil,
		[]ast.ExpressionNode{node.Key},
		nil,
		node.Location(),
	)
	if methodName != symbol.OpSubscript {
		newNode := ast.NewMethodCallNode(
			node.Location(),
			receiver,
			token.New(node.Location(), token.DOT),
			ast.NewPublicIdentifierNode(node.Location(), methodName.String()),
			args,
			nil,
		)
		newNode.SetType(typ)
		return newNode
	}

	node.Receiver = receiver
	node.Key = args[0]
	node.SetType(typ)
	return node
}

func (c *Checker) checkLogicalExpression(node *ast.LogicalExpressionNode) ast.ExpressionNode {
	switch node.Op.Type {
	case token.AND_AND:
		return c.checkLogicalAnd(node)
	case token.OR_OR:
		return c.checkLogicalOr(node)
	case token.QUESTION_QUESTION:
		return c.checkNilCoalescingOperator(node)
	default:
		node.SetType(types.Untyped{})
		c.addFailure(
			fmt.Sprintf(
				"invalid logical operator: `%s`",
				node.Op.String(),
			),
			node.Op.Location(),
		)
		return node
	}
}

func (c *Checker) checkNilCoalescingOperator(node *ast.LogicalExpressionNode) ast.ExpressionNode {
	node.Left = c.checkExpression(node.Left)
	c.pushConditionalLocalEnv(false, node.Right.Span())
	c.narrowCondition(node.Left, assumptionNil)

	node.Right = c.checkExpression(node.Right)
	c.popLocalEnv()

	leftType := c.typeOfGuardVoid(node.Left)
	rightType := c.TypeOf(node.Right)

	if c.IsNil(leftType) {
		c.addWarning(
			"this condition will always have the same result",
			node.Left.Location(),
		)
		node.SetType(rightType)
		return node
	}
	if c.IsNotNilable(leftType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` can never be nil",
				types.InspectWithColor(leftType),
			),
			node.Left.Location(),
		)
		c.addUnreachableCodeError(node.Right.Location())
		node.SetType(leftType)
		return node
	}
	node.SetType(c.NewNormalisedUnion(c.ToNonNilable(leftType), rightType))

	return node
}

func (c *Checker) checkLogicalOr(node *ast.LogicalExpressionNode) ast.ExpressionNode {
	node.Left = c.checkExpression(node.Left)
	c.pushConditionalLocalEnv(false, node.Right.Span())
	c.narrowCondition(node.Left, assumptionFalsy)

	node.Right = c.checkExpression(node.Right)
	c.popLocalEnv()

	leftType := c.typeOfGuardVoid(node.Left)
	rightType := c.TypeOf(node.Right)

	if c.IsTruthy(leftType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(leftType),
			),
			node.Left.Location(),
		)
		c.addUnreachableCodeError(node.Right.Location())
		node.SetType(leftType)
		return node
	}
	if c.IsFalsy(leftType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(leftType),
			),
			node.Left.Location(),
		)
		node.SetType(rightType)
		return node
	}
	union := c.NewNormalisedUnion(c.ToNonFalsy(leftType), rightType)
	node.SetType(union)

	return node
}

func (c *Checker) checkLogicalAnd(node *ast.LogicalExpressionNode) ast.ExpressionNode {
	node.Left = c.checkExpression(node.Left)
	c.pushConditionalLocalEnv(false, node.Right.Span())
	c.narrowCondition(node.Left, assumptionTruthy)

	node.Right = c.checkExpression(node.Right)
	c.popLocalEnv()

	leftType := c.typeOfGuardVoid(node.Left)
	rightType := c.TypeOf(node.Right)

	if c.IsTruthy(leftType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is truthy",
				types.InspectWithColor(leftType),
			),
			node.Left.Location(),
		)
		node.SetType(rightType)
		return node
	}
	if c.IsFalsy(leftType) {
		c.addWarning(
			fmt.Sprintf(
				"this condition will always have the same result since type `%s` is falsy",
				types.InspectWithColor(leftType),
			),
			node.Left.Location(),
		)
		c.addUnreachableCodeError(node.Right.Location())
		node.SetType(leftType)
		return node
	}

	node.SetType(c.NewNormalisedUnion(c.ToNonTruthy(leftType), rightType))

	return node
}

func (c *Checker) checkBinaryExpression(node *ast.BinaryExpressionNode) ast.ExpressionNode {
	switch node.Op.Type {
	case token.PLUS:
		return c.checkArithmeticBinaryOperator(node, symbol.OpAdd)
	case token.MINUS:
		return c.checkArithmeticBinaryOperator(node, symbol.OpSubtract)
	case token.STAR:
		return c.checkArithmeticBinaryOperator(node, symbol.OpMultiply)
	case token.SLASH:
		return c.checkArithmeticBinaryOperator(node, symbol.OpDivide)
	case token.STAR_STAR:
		return c.checkArithmeticBinaryOperator(node, symbol.OpExponentiate)
	case token.PERCENT:
		return c.checkArithmeticBinaryOperator(node, symbol.OpModulo)
	case token.PIPE_OP:
		return c.checkPipeExpression(node)
	case token.INSTANCE_OF_OP:
		c.checkInstanceOf(node, false)
	case token.REVERSE_INSTANCE_OF_OP:
		c.checkInstanceOf(node, true)
	case token.ISA_OP:
		c.checkIsA(node, false)
	case token.REVERSE_ISA_OP:
		c.checkIsA(node, true)
	case token.STRICT_EQUAL, token.STRICT_NOT_EQUAL:
		c.checkStrictEqual(node)
	case token.LAX_EQUAL, token.LAX_NOT_EQUAL:
		c.checkLaxEqual(node)
	case token.EQUAL_EQUAL, token.NOT_EQUAL:
		c.checkEqual(node)
	case token.LBITSHIFT, token.LTRIPLE_BITSHIFT,
		token.RBITSHIFT, token.RTRIPLE_BITSHIFT, token.AND,
		token.AND_TILDE, token.OR, token.XOR,
		token.GREATER, token.GREATER_EQUAL,
		token.LESS, token.LESS_EQUAL, token.SPACESHIP_OP:
		return c.checkBinaryOperator(node, symbol.ToSymbol(node.Op.FetchValue()))
	default:
		node.Left = c.checkExpression(node.Left)
		node.Right = c.checkExpression(node.Right)
		node.SetType(types.Untyped{})
		c.addFailure(
			fmt.Sprintf(
				"invalid binary operator: `%s`",
				node.Op.String(),
			),
			node.Op.Location(),
		)
	}

	return node
}

func (c *Checker) checkPipeExpression(node *ast.BinaryExpressionNode) ast.ExpressionNode {
	switch r := node.Right.(type) {
	case *ast.MethodCallNode:
		r.PositionalArguments = slices.Insert(r.PositionalArguments, 0, node.Left)
		return c.checkExpression(r)
	case *ast.CallNode:
		r.PositionalArguments = slices.Insert(r.PositionalArguments, 0, node.Left)
		return c.checkExpression(r)
	case *ast.ConstructorCallNode:
		r.PositionalArguments = slices.Insert(r.PositionalArguments, 0, node.Left)
		return c.checkExpression(r)
	case *ast.ReceiverlessMethodCallNode:
		r.PositionalArguments = slices.Insert(r.PositionalArguments, 0, node.Left)
		return c.checkExpression(r)
	case *ast.AttributeAccessNode:
		return c.checkExpression(
			ast.NewMethodCallNode(
				node.Location(),
				r.Receiver,
				token.New(r.Location(), token.DOT),
				r.AttributeName,
				[]ast.ExpressionNode{node.Left},
				nil,
			),
		)
	default:
		c.addFailure(
			fmt.Sprintf(
				"invalid right hand side of a pipe expression: `%T`",
				node.Right,
			),
			node.Right.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}
}

func (c *Checker) checkStrictEqual(node *ast.BinaryExpressionNode) {
	node.SetType(c.StdBool())
	node.Left = c.checkExpression(node.Left)
	leftType := c.typeOfGuardVoid(node.Left)

	node.Right = c.checkExpressionWithType(node.Right, c.ToNonLiteral(leftType, true), false)
	rightType := c.typeOfGuardVoid(node.Right)

	if !c.TypesIntersect(leftType, rightType) {
		c.addWarning(
			fmt.Sprintf(
				"this strict equality check is impossible, `%s` cannot ever be equal to `%s`",
				types.InspectWithColor(leftType),
				types.InspectWithColor(rightType),
			),
			node.Left.Location(),
		)
		return
	}
}

func (c *Checker) checkEqual(node *ast.BinaryExpressionNode) {
	node.SetType(c.StdBool())

	node.Left = c.checkExpression(node.Left)
	leftType := c.typeOfGuardVoid(node.Left)

	node.Right = c.checkExpressionWithType(node.Right, c.ToNonLiteral(leftType, true), false)
	rightType := c.typeOfGuardVoid(node.Right)

	if !c.TypesIntersect(leftType, rightType) {
		c.addWarning(
			fmt.Sprintf(
				"this equality check is impossible, `%s` cannot ever be equal to `%s`",
				types.InspectWithColor(leftType),
				types.InspectWithColor(rightType),
			),
			node.Left.Location(),
		)
		return
	}
}

func (c *Checker) checkLaxEqual(node *ast.BinaryExpressionNode) {
	node.SetType(c.StdBool())
	node.Left = c.checkExpression(node.Left)
	leftType := c.typeOfGuardVoid(node.Left)

	node.Right = c.checkExpressionWithType(node.Right, c.ToNonLiteral(leftType, true), false)
	c.typeOfGuardVoid(node.Right)
}

func (c *Checker) checkInstanceOf(node *ast.BinaryExpressionNode, reverse bool) {
	node.SetType(c.StdBool())
	node.Left = c.checkExpression(node.Left)
	node.Right = c.checkExpression(node.Right)
	var left ast.ExpressionNode
	var right ast.ExpressionNode
	if reverse {
		left = node.Right
		right = node.Left
	} else {
		left = node.Left
		right = node.Right
	}
	leftType := c.typeOfGuardVoid(left)
	rightType := c.TypeOf(right)
	if r, ok := rightType.(*types.Exact); ok {
		rightType = r.Type
	}
	rightSingleton, ok := rightType.(*types.SingletonClass)
	if !ok {
		c.addFailure(
			"only classes are allowed as the right operand of the instance of operator `<<:`",
			right.Location(),
		)
		return
	}

	class, ok := rightSingleton.AttachedObject.(*types.Class)
	if !ok {
		c.addFailure(
			"only classes are allowed as the right operand of the instance of operator `<<:`",
			right.Location(),
		)
		return
	}

	if c.isSubtype(leftType, class, nil) {
		c.addWarning(
			fmt.Sprintf(
				"this \"instance of\" check is always true, `%s` will always be an instance of `%s`",
				types.InspectWithColor(leftType),
				types.InspectWithColor(class),
			),
			left.Location(),
		)
		return
	}

	if !c.isSubtype(class, leftType, nil) {
		c.addWarning(
			fmt.Sprintf(
				"impossible \"instance of\" check, `%s` cannot ever be an instance of `%s`",
				types.InspectWithColor(leftType),
				types.InspectWithColor(class),
			),
			left.Location(),
		)
	}
}

func (c *Checker) checkIsA(node *ast.BinaryExpressionNode, reverse bool) {
	node.SetType(c.StdBool())
	node.Left = c.checkExpression(node.Left)
	node.Right = c.checkExpression(node.Right)
	var left ast.ExpressionNode
	var right ast.ExpressionNode
	if reverse {
		left = node.Right
		right = node.Left
	} else {
		left = node.Left
		right = node.Right
	}
	leftType := c.typeOfGuardVoid(left)
	rightType := c.TypeOf(right)
	if r, ok := rightType.(*types.Exact); ok {
		rightType = r.Type
	}
	rightSingleton, ok := rightType.(*types.SingletonClass)
	if !ok {
		c.addFailure(
			"only classes and mixins are allowed as the right operand of the is a operator `<:`",
			right.Location(),
		)
		return
	}

	switch rightSingleton.AttachedObject.(type) {
	case *types.Class, *types.Mixin:
	default:
		c.addFailure(
			"only classes and mixins are allowed as the right operand of the is a operator `<:`",
			right.Location(),
		)
		return
	}

	if c.isSubtype(leftType, rightSingleton.AttachedObject, nil) {
		c.addWarning(
			fmt.Sprintf(
				"this \"is a\" check is always true, `%s` will always be an instance of `%s`",
				types.InspectWithColor(leftType),
				types.InspectWithColor(rightSingleton.AttachedObject),
			),
			left.Location(),
		)
		return
	}

	if !c.canBeIsA(leftType, rightSingleton.AttachedObject) {
		c.addWarning(
			fmt.Sprintf(
				"impossible \"is a\" check, `%s` cannot ever be an instance of a descendant of `%s`",
				types.InspectWithColor(leftType),
				types.InspectWithColor(rightSingleton.AttachedObject),
			),
			left.Location(),
		)
	}
}

func (c *Checker) checkAbstractMethods(namespace types.Namespace, location *position.Location) {
	if namespace.IsAbstract() {
		return
	}

	errDetailsBuff := new(strings.Builder)
	for _, parentMethod := range c.abstractMethodsInNamespace(namespace.Parent()) {
		method := c.resolveNonAbstractMethodInNamespace(namespace, parentMethod.Name)
		if method == nil || method.IsAbstract() {
			fmt.Fprintf(
				errDetailsBuff,
				"\n  - method `%s`:\n      `%s`\n",
				types.InspectWithColor(parentMethod),
				parentMethod.InspectSignatureWithColor(false),
			)
		}
	}

	if errDetailsBuff.Len() > 0 {
		c.addFailure(
			fmt.Sprintf(
				"missing abstract method implementations in `%s`:\n%s",
				types.InspectWithColor(namespace),
				errDetailsBuff.String(),
			),
			location,
		)
	}
}

// Search through the ancestor chain of the current namespace
// looking for the direct parent of the proxy representing the given mixin.
func (c *Checker) findParentOfMixinProxy(mixin types.Namespace) types.Namespace {
	currentNamespace := c.currentConstScope().container
	currentParent := currentNamespace.Parent()

	for ; currentParent != nil; currentParent = currentParent.Parent() {
		if types.NamespacesAreEqual(currentParent, mixin) {
			return currentParent.Parent()
		}
	}

	return nil
}

func (c *Checker) checkQuoteExpressionNode(node *ast.QuoteExpressionNode) *ast.QuoteExpressionNode {
	exprConvertible := c.StdExpressionNodeConvertible()
	constConvertible := c.StdConstantNodeConvertible()
	complexConstConvertible := c.StdComplexConstantNodeConvertible()
	patternConvertible := c.StdPatternNodeConvertible()
	patternExprConvertible := c.StdLiteralPatternNodeConvertible()
	typeConvertible := c.StdTypeNodeConvertible()
	identConvertible := c.StdIdentifierNodeConvertible()
	ivarConvertible := c.StdInstanceVariableNodeConvertible()

	ast.Traverse(
		node,
		func(node, parent ast.Node) ast.TraverseOption {
			switch node := node.(type) {
			case *ast.UnquoteNode:
				node.Expression = c.checkExpression(node.Expression)
				unquoteType := c.typeOfGuardVoid(node.Expression)

				var iface *types.Interface
				switch node.Kind {
				case ast.UNQUOTE_EXPRESSION_KIND:
					iface = exprConvertible
				case ast.UNQUOTE_CONSTANT_KIND:
					iface = constConvertible
				case ast.UNQUOTE_COMPLEX_CONSTANT_KIND:
					iface = complexConstConvertible
				case ast.UNQUOTE_PATTERN_KIND:
					iface = patternConvertible
				case ast.UNQUOTE_PATTERN_EXPRESSION_KIND:
					iface = patternExprConvertible
				case ast.UNQUOTE_TYPE_KIND:
					iface = typeConvertible
				case ast.UNQUOTE_IDENTIFIER_KIND:
					iface = identConvertible
				case ast.UNQUOTE_INSTANCE_VARIABLE_KIND:
					iface = ivarConvertible
				default:
					if c.HasLSPData() {
						return ast.TraverseContinue
					}
					panic(fmt.Sprintf("invalid unquote kind: %d", node.Kind))
				}

				c.checkCanAssign(unquoteType, iface, node.Location())
				return ast.TraverseSkip
			}

			return ast.TraverseContinue
		},
		nil,
	)

	node.SetType(c.StdExpressionNode())

	return node
}

func (c *Checker) checkSelfLiteralNode(node *ast.SelfLiteralNode) *ast.SelfLiteralNode {
	switch c.mode {
	case methodMode:
		node.SetType(types.Self{})
	case initMode:
		c.checkNonNilableInstanceVariablesForSelf(node.Location())
		node.SetType(types.Self{})
	default:
		node.SetType(c.selfType)
	}
	return node
}

// Check that all non-nilable instance variables are initialised.
// Used in constructors.
func (c *Checker) checkNonNilableInstanceVariablesForSelf(location *position.Location) {
	if c.method == nil || c.method.Name != symbol.S_init {
		return
	}
	initialisedIvars := c.method.InitialisedInstanceVariables
	if initialisedIvars == nil || c.method.AreInstanceVariablesChecked() {
		return
	}

	self := c.selfType.(types.Namespace)
	for ivar := range types.SortedInstanceVariables(self) {
		if initialisedIvars.Contains(ivar.Name()) {
			continue
		}
		if ivar.SingleAssignment {
			c.addFailure(
				fmt.Sprintf(
					"instance value `%s` must be initialised before `%s` can be used",
					types.InspectInstanceValueDeclarationWithColor(ivar.Name().String(), ivar.Type),
					lexer.Colorize("self"),
				),
				location,
			)
			continue
		}
		if c.IsNotNilable(ivar.Type) {
			c.addFailure(
				fmt.Sprintf(
					"instance variable `%s` must be initialised before `%s` can be used, since it is non-nilable",
					types.InspectInstanceVariableDeclarationWithColor(ivar.Name().String(), ivar.Type),
					lexer.Colorize("self"),
				),
				location,
			)
		}

	}

	c.method.SetInstanceVariablesChecked(true)
}

func (c *Checker) assignIvarIndicesForNamespace(namespace types.NamespaceWithIvarIndices) {
	if !c.IsREPL() && namespace.IvarIndices() != nil {
		return
	}

	var parents []types.Namespace
	var i int
	firstParentWithIvars := -1

	for parent := range types.Parents(namespace) {
		parents = append(parents, parent)

		switch parent := parent.(type) {
		case types.NamespaceWithIvarIndices:
			if len(parent.InstanceVariables()) > 0 {
				firstParentWithIvars = i
			}
			if !c.IsREPL() && parent.IvarIndices() != nil {
				break
			}
		case *types.MixinProxy:
			if len(parent.InstanceVariables()) > 0 {
				firstParentWithIvars = i
			}
		}
		i++
	}
	if firstParentWithIvars == -1 {
		firstParentWithIvars = 0
	} else {
		firstParentWithIvars = len(parents) - 1 - firstParentWithIvars
	}

	currentIvarIndices := make(ivar.IvarIndices)

	for i := firstParentWithIvars; i >= 0; i-- {
		parent := parents[i]
		switch parent := parent.(type) {
		case types.NamespaceWithIvarIndices:
			if !c.IsREPL() && parent.IvarIndices() != nil {
				currentIvarIndices = maps.Clone(*parent.IvarIndices())
				continue
			}

			for ivar := range types.SortedOwnInstanceVariables(parent) {
				currentIvarIndices[ivar.Name()] = len(currentIvarIndices)
			}

			parent.SetIvarIndices(&currentIvarIndices)
			if c.shouldCompile() && !parent.IsNative() && len(currentIvarIndices) != 0 {
				c.compiler.CompileIvarIndices(parent, position.DefaultLocation)
			}

			currentIvarIndices = maps.Clone(currentIvarIndices)
		case *types.MixinProxy:
			for ivar := range types.SortedOwnInstanceVariables(parent) {
				currentIvarIndices[ivar.Name()] = len(currentIvarIndices)
			}
		}
	}
}

func (c *Checker) checkNonNilableInstanceVariableForClass(class *types.Class, locations []*position.Location) {
	init := c.GetMethod(class, symbol.S_init, nil)

	if init == nil {
		for ivar := range types.SortedInstanceVariables(class) {
			if !c.IsNilable(ivar.Type) {
				for _, loc := range locations {
					prevDiagnostics := c.currentDiagnostics
					programNode := c.ASTCache.GetAST(loc.FilePath)
					c.currentDiagnostics = programNode.Diagnostics

					c.addFailure(
						fmt.Sprintf(
							"instance variable `%s` must be initialised in the constructor, since it is not nilable",
							types.InspectInstanceVariableDeclarationWithColor(ivar.Name().String(), ivar.Type),
						),
						loc,
					)
					c.currentDiagnostics = prevDiagnostics
				}
			}
			if ivar.SingleAssignment {
				for _, loc := range locations {
					prevDiagnostics := c.currentDiagnostics
					programNode := c.ASTCache.GetAST(loc.FilePath)
					c.currentDiagnostics = programNode.Diagnostics

					c.addFailure(
						fmt.Sprintf(
							"instance value `%s` must be initialised in the constructor",
							types.InspectInstanceValueDeclarationWithColor(ivar.Name().String(), ivar.Type),
						),
						loc,
					)
					c.currentDiagnostics = prevDiagnostics
				}
			}

		}
		return
	}

	// inherited init
	initialisedIvars := init.InitialisedInstanceVariables
	if initialisedIvars == nil {
		return
	}

	for ivar := range types.SortedInstanceVariables(class) {
		if initialisedIvars.Contains(ivar.Name()) {
			continue
		}

		if ivar.SingleAssignment {
			for _, loc := range locations {
				prevDiagnostics := c.currentDiagnostics
				programNode := c.ASTCache.GetAST(loc.FilePath)
				c.currentDiagnostics = programNode.Diagnostics

				c.addFailure(
					fmt.Sprintf(
						"instance value `%s` must be initialised in the constructor",
						types.InspectInstanceValueDeclarationWithColor(ivar.Name().String(), ivar.Type),
					),
					loc,
				)
				c.currentDiagnostics = prevDiagnostics
			}
			continue
		}

		if !c.IsNilable(ivar.Type) {
			for _, loc := range locations {
				prevDiagnostics := c.currentDiagnostics
				programNode := c.ASTCache.GetAST(loc.FilePath)
				c.currentDiagnostics = programNode.Diagnostics

				c.addFailure(
					fmt.Sprintf(
						"instance variable `%s` must be initialised in the constructor, since it is non-nilable",
						types.InspectInstanceVariableDeclarationWithColor(ivar.Name().String(), ivar.Type),
					),
					loc,
				)
				c.currentDiagnostics = prevDiagnostics
			}
		}

	}
}

func (c *Checker) checkMatchExpressionNode(node *ast.MatchExpressionNode) {
	node.Expression = c.checkExpression(node.Expression)
	exprType := c.TypeOf(node.Expression)
	node.Pattern, _ = c.checkPattern(node.Pattern, exprType)
	if !c.flags.HasFlag(conditionFlag) && ast.PatternDeclaresVariables(node.Pattern) {
		c.addFailure(
			"patterns in match expressions outside conditions cannot declare variables",
			node.Pattern.Location(),
		)
	}
	node.SetType(types.Bool{})
}

type instanceVariableOverride struct {
	name symbol.Symbol

	super          types.Type
	superNamespace types.Namespace

	override          types.Type
	overrideNamespace types.Namespace
}

func (c *Checker) checkIncludeExpressionNode(node *ast.IncludeExpressionNode) {
	if c.isReadonly() {
		return
	}

	if c.TypeOf(node) == nil {
		c.addFailure(
			"cannot include mixins in this context",
			node.Location(),
		)
		return
	}
	targetNamespace := c.currentMethodScope().container

	for _, constantNode := range node.Constants {
		constantType := c.TypeOf(constantNode)
		var includedMixin types.Namespace
		switch t := constantType.(type) {
		case *types.Mixin:
			includedMixin = t
		case *types.Generic:
			includedMixin = t
		default:
			continue
		}

		parentOfMixin := c.findParentOfMixinProxy(includedMixin)
		if parentOfMixin == nil {
			continue
		}

		var incompatibleMethods []methodOverride
		for name, includedMethod := range c.MethodsInNamespace(includedMixin) {
			superMethod := c.resolveMethodInNamespace(parentOfMixin, name)
			if !c.checkMethodCompatibility(superMethod, includedMethod, nil, true, false, true) {
				incompatibleMethods = append(incompatibleMethods, methodOverride{
					superMethod: superMethod,
					override:    includedMethod,
				})
			}
		}

		var incompatibleIvars []instanceVariableOverride
		for includedIvar, includedNamespace := range c.instanceVariablesInNamespace(includedMixin) {
			if includedIvar == nil {
				continue
			}
			superIvar, superNamespace := types.GetInstanceVariableInNamespace(parentOfMixin, includedIvar.Name())
			if superIvar == nil {
				continue
			}
			if !c.isTheSameType(superIvar.Type, includedIvar.Type, nil) {
				incompatibleIvars = append(incompatibleIvars, instanceVariableOverride{
					name:              includedIvar.Name(),
					super:             superIvar.Type,
					superNamespace:    superNamespace,
					override:          includedIvar.Type,
					overrideNamespace: includedNamespace,
				})
			}
		}

		if len(incompatibleMethods) == 0 && len(incompatibleIvars) == 0 {
			continue
		}

		detailsBuff := new(strings.Builder)
		for _, incompatibleMethod := range incompatibleMethods {
			override := incompatibleMethod.override
			superMethod := incompatibleMethod.superMethod

			overrideNamespaceName := types.InspectWithColor(override.DefinedUnder)
			superNamespaceName := types.InspectWithColor(superMethod.DefinedUnder)
			overrideNamespaceWidth := uniseg.StringWidth(types.Inspect(override.DefinedUnder))
			superNamespaceWidth := uniseg.StringWidth(types.Inspect(superMethod.DefinedUnder))
			var overrideWidthDiff int
			var superWidthDiff int
			if overrideNamespaceWidth < superNamespaceWidth {
				overrideWidthDiff = overrideWidthDiff - superNamespaceWidth
			} else {
				superWidthDiff = superNamespaceWidth - overrideNamespaceWidth
			}

			fmt.Fprintf(
				detailsBuff,
				"\n  - incompatible definitions of method `%s`\n      `%s`% *s has: `%s`\n      `%s`% *s has: `%s`\n",
				override.Name.String(),
				overrideNamespaceName,
				overrideWidthDiff,
				"",
				override.InspectSignatureWithColor(false),
				superNamespaceName,
				superWidthDiff,
				"",
				superMethod.InspectSignatureWithColor(false),
			)
		}
		for _, incompatibleIvar := range incompatibleIvars {
			override := incompatibleIvar.override
			overrideNamespace := incompatibleIvar.overrideNamespace
			super := incompatibleIvar.super
			superNamespace := incompatibleIvar.superNamespace
			name := incompatibleIvar.name

			overrideNamespaceName := types.InspectWithColor(overrideNamespace)
			superNamespaceName := types.InspectWithColor(superNamespace)
			overrideNamespaceWidth := uniseg.StringWidth(types.Inspect(overrideNamespace))
			superNamespaceWidth := uniseg.StringWidth(types.Inspect(superNamespace))
			var overrideWidthDiff int
			var superWidthDiff int
			if overrideNamespaceWidth < superNamespaceWidth {
				overrideWidthDiff = overrideWidthDiff - superNamespaceWidth
			} else {
				superWidthDiff = superNamespaceWidth - overrideNamespaceWidth
			}

			fmt.Fprintf(
				detailsBuff,
				"\n  - incompatible definitions of instance variable `%s`\n      `%s`% *s has: `%s`\n      `%s`% *s has: `%s`\n",
				types.InspectInstanceVariableWithColor(name.String()),
				overrideNamespaceName,
				overrideWidthDiff,
				"",
				types.InspectInstanceVariableDeclarationWithColor(name.String(), override),
				superNamespaceName,
				superWidthDiff,
				"",
				types.InspectInstanceVariableDeclarationWithColor(name.String(), super),
			)
		}

		c.addFailure(
			fmt.Sprintf(
				"cannot include `%s` in `%s`:\n%s",
				types.InspectWithColor(includedMixin),
				types.InspectWithColor(targetNamespace),
				detailsBuff.String(),
			),
			constantNode.Location(),
		)

	}
}

// Returns the type of the value represented by the AST node
func (c *Checker) TypeOf(node ast.Node) types.Type {
	if node == nil {
		return types.Void{}
	}
	return node.Type(c.runtimeEnv)
}

// Returns the type of the AST node, for use in macros
func (c *Checker) MacroTypeOf(node ast.Node) types.Type {
	if node == nil {
		return types.Void{}
	}
	return node.MacroType(c.runtimeEnv)
}

func (c *Checker) typeGuardVoid(typ types.Type, location *position.Location) types.Type {
	if types.IsVoid(typ) {
		c.addFailure(
			fmt.Sprintf(
				"cannot use type `%s` as a value in this context",
				types.InspectWithColor(types.Void{}),
			),
			location,
		)
		return types.Untyped{}
	}
	return typ
}

func (c *Checker) typeOfGuardVoid(node ast.Node) types.Type {
	typ := c.TypeOf(node)
	if node != nil {
		return c.typeGuardVoid(typ, node.Location())
	}
	return typ
}

func (c *Checker) identifierToName(node ast.IdentifierNode) string {
	switch node := node.(type) {
	case *ast.PrivateIdentifierNode:
		return node.Value
	case *ast.PublicIdentifierNode:
		return node.Value
	case *ast.MacroNameNode:
		return node.Value + "!"
	case *ast.MacroArgumentNode:
		return c.identifierToName(node.Expression.(ast.IdentifierNode))
	case nil:
		return ""
	default:
		c.addFailure(
			"invalid identifier",
			node.Location(),
		)
		return ""
	}
}

func (c *Checker) instanceVariableToName(node ast.InstanceVariableNode) string {
	switch node := node.(type) {
	case *ast.PublicInstanceVariableNode:
		return node.Value
	case *ast.MacroArgumentNode:
		return c.instanceVariableToName(node.Expression.(ast.InstanceVariableNode))
	default:
		c.addFailure(
			"invalid instance variable",
			node.Location(),
		)
		return ""
	}
}

func (c *Checker) getReceiverlessMethodReceiver(methodName string, method *types.Method, methodNamespace types.Namespace, fromLocal bool, loc *position.Location) ast.ExpressionNode {
	var receiver ast.ExpressionNode
	if fromLocal {
		ident := ast.NewPublicIdentifierNode(loc, methodName)
		_, typ := c.checkIdentifier(ident.Value, nil)
		ident.SetType(typ)
		receiver = ident
	} else {
		switch under := methodNamespace.(type) {
		case *types.Module:
			// from using
			receiver = ast.NewPublicConstantNode(loc, under.Name())
			receiver.SetType(under)
		case *types.SingletonClass:
			// from using
			receiver = ast.NewPublicConstantNode(loc, under.AttachedObject.Name())
			receiver.SetType(under)
		case *types.UsingBufferNamespace:
			return c.getReceiverlessMethodReceiver(methodName, method, method.DefinedUnder, false, loc)
		case *types.NamespacePlaceholder:
			receiver = ast.NewPublicConstantNode(loc, under.Name())
			if under.IsResolved() {
				singleton := under.Namespace.Singleton()
				if singleton != nil {
					receiver.SetType(singleton)
				} else {
					receiver.SetType(under.Namespace)
				}
				return receiver
			}

			receiver.SetType(under)
		case nil:
			// from self
			receiver = ast.NewSelfLiteralNode(loc)
			receiver.SetType(types.Self{})
			c.checkNonNilableInstanceVariablesForSelf(loc)
		default:
			if c.HasLSPData() {
				return nil
			}
			panic(fmt.Sprintf("unexpected method namespace returned from getReceiverlessMethod: %T", under))
		}
	}

	return receiver
}

func (c *Checker) checkGenericReceiverlessMethodCallNode(node *ast.GenericReceiverlessMethodCallNode, tailPosition bool) ast.ExpressionNode {
	name := c.identifierToName(node.MethodName)
	method, methodNamespace, fromLocal := c.getReceiverlessMethod(symbol.ToSymbol(name), node.MethodName.Location())
	if method == nil {
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}

	c.addUseLocationToMethod(method, node.MethodName.Location())
	c.addToMethodCache(method)

	typeArgs, ok := c.checkTypeArguments(
		method,
		node.TypeArguments,
		method.TypeParameters,
		node.MethodName.Location(),
	)
	if !ok {
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}

	method = c.replaceTypeParametersInMethodCopy(method, typeArgs.ArgumentMap, true)

	receiver := c.getReceiverlessMethodReceiver(name, method, methodNamespace, fromLocal, node.MethodName.Location())

	method, typedPositionalArguments := c.checkNonGenericMethodArguments(
		method,
		node.PositionalArguments,
		node.NamedArguments,
		node.MethodName.Location(),
	)
	newNode := ast.NewMethodCallNode(
		node.Location(),
		receiver,
		token.New(node.Location(), token.DOT),
		ast.NewPublicIdentifierNode(node.MethodName.Location(), method.Name.String()),
		typedPositionalArguments,
		nil,
	)
	if len(c.catchScopes) < 1 {
		newNode.TailCall = tailPosition
	}
	c.checkCalledMethodThrowType(method, node.Location())

	newNode.SetType(method.ReturnType)
	return newNode
}

func (c *Checker) checkReceiverlessMethodCallNode(node *ast.ReceiverlessMethodCallNode, tailPosition bool) ast.ExpressionNode {
	methodName := c.identifierToName(node.MethodName)
	methodNameSymbol := symbol.ToSymbol(methodName)
	method, methodNamespace, fromLocal := c.getReceiverlessMethod(methodNameSymbol, node.MethodName.Location())
	if method == nil || method.IsPlaceholder() {
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}

	c.addUseLocationToMethod(method, node.MethodName.Location())
	c.addToMethodCache(method)

	var typedPositionalArguments []ast.ExpressionNode
	if len(method.TypeParameters) > 0 {
		var typeArgMap types.TypeArgumentMap
		method = c.deepCopyMethod(method)
		method, typedPositionalArguments, typeArgMap = c.checkMethodArgumentsAndInferTypeArguments(
			method,
			node.PositionalArguments,
			node.NamedArguments,
			method.TypeParameters,
			node.MethodName.Location(),
		)
		if typedPositionalArguments == nil {
			node.SetType(types.Untyped{})
			return node
		}
		if len(typeArgMap) != len(method.TypeParameters) {
			node.SetType(types.Untyped{})
			return node
		}
		method.ReturnType = c.replaceTypeParameters(method.ReturnType, typeArgMap, true)
		method.ThrowType = c.replaceTypeParameters(method.ThrowType, typeArgMap, true)
	} else {
		method, typedPositionalArguments = c.checkNonGenericMethodArguments(
			method,
			node.PositionalArguments,
			node.NamedArguments,
			node.MethodName.Location(),
		)
	}

	if method == nil {
		return node
	}

	receiver := c.getReceiverlessMethodReceiver(methodName, method, methodNamespace, fromLocal, node.MethodName.Location())

	newNode := ast.NewMethodCallNode(
		node.Location(),
		receiver,
		token.New(node.Location(), token.DOT),
		ast.NewPublicIdentifierNode(node.MethodName.Location(), method.Name.String()),
		typedPositionalArguments,
		nil,
	)

	if len(c.catchScopes) < 1 {
		newNode.TailCall = tailPosition
	}

	if !method.IsPure() {
		c.addImpureErrorIfInPureContext(node.MethodName.Location())
	}
	c.checkCalledMethodThrowType(method, node.MethodName.Location())

	newNode.SetType(method.ReturnType)
	return newNode
}

func (c *Checker) checkNamedArguments(args []ast.NamedArgumentNode) {
	for _, arg := range args {
		switch arg := arg.(type) {
		case *ast.NamedCallArgumentNode:
			c.checkExpression(arg.Value)
		case *ast.DoubleSplatExpressionNode:
			c.checkExpression(arg.Value)
		default:
			continue
		}
	}
}

func (c *Checker) addTypeParamBoundError(arg, boundType types.Type, boundName string, location *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"type `%s` does not satisfy the %s bound `%s`",
			types.InspectWithColor(arg),
			boundName,
			types.InspectWithColor(boundType),
		),
		location,
	)
}

func (c *Checker) addUpperBoundError(arg, bound types.Type, location *position.Location) {
	c.addTypeParamBoundError(arg, bound, "upper", location)
}

func (c *Checker) addLowerBoundError(arg, bound types.Type, location *position.Location) {
	c.addTypeParamBoundError(arg, bound, "lower", location)
}

func (c *Checker) checkTypeArguments(typ types.Type, typeArgs []ast.TypeNode, typeParams []*types.TypeParameter, location *position.Location) (*types.TypeArguments, bool) {
	reqParamCount := types.RequiredTypeParameters(typeParams)
	if len(typeArgs) < reqParamCount || len(typeArgs) > len(typeParams) {
		c.addTypeArgumentCountError(types.InspectWithColor(typ), reqParamCount, len(typeParams), len(typeArgs), location)
		return nil, false
	}

	typeArgumentMap := make(types.TypeArgumentMap, len(typeParams))
	typeArgumentOrder := make([]symbol.Symbol, 0, len(typeParams))
	var fail bool
	for i := range len(typeArgs) {
		typeParameter := typeParams[i]

		typeArgs[i] = c.checkTypeNode(typeArgs[i])
		typeArgumentNode := typeArgs[i]
		typeArgument := c.TypeOf(typeArgumentNode)
		typeArgumentMap[typeParameter.Name] = types.NewTypeArgument(
			typeArgument,
			typeParameter.Variance,
		)
		typeArgumentOrder = append(typeArgumentOrder, typeParameter.Name)
	}

	// Fill missing type args with defaults
	for i := len(typeArgs); i < len(typeParams); i++ {
		typeParameter := typeParams[i]

		typeArgumentMap[typeParameter.Name] = types.NewTypeArgument(
			typeParameter.Default,
			typeParameter.Variance,
		)
		typeArgumentOrder = append(typeArgumentOrder, typeParameter.Name)
	}

	for i := len(typeArgs); i < len(typeParams); i++ {
		typeParameter := typeParams[i]
		typeArgument := typeArgumentMap[typeParameter.Name]
		typeArgument.Type = c.replaceTypeParameters(typeArgument.Type, typeArgumentMap, true)
	}

	for i := range len(typeArgs) {
		typeParameter := typeParams[i]
		typeArgumentNode := typeArgs[i]
		typeArgument := c.TypeOf(typeArgumentNode)

		upperBound := c.replaceTypeParameters(typeParameter.UpperBound, typeArgumentMap, true)
		if !c.isSubtype(typeArgument, upperBound, typeArgumentNode.Location()) {
			c.addUpperBoundError(typeArgument, upperBound, typeArgumentNode.Location())
			fail = true
		}
		lowerBound := c.replaceTypeParameters(typeParameter.LowerBound, typeArgumentMap, true)
		if !c.isSubtype(lowerBound, typeArgument, typeArgumentNode.Location()) {
			c.addLowerBoundError(typeArgument, lowerBound, typeArgumentNode.Location())
			fail = true
		}
		switch t := typeArgument.(type) {
		case *types.TypeParameter:
			if t.Variance != types.INVARIANT && t.Variance != typeParameter.Variance {
				c.addFailure(
					fmt.Sprintf(
						"%s type `%s` cannot appear in %s position",
						t.Variance.Name(),
						types.InspectWithColor(typeArgument),
						typeParameter.Variance.Name(),
					),
					typeArgumentNode.Location(),
				)
			}
		}
	}

	if fail {
		return nil, false
	}

	return types.NewTypeArguments(typeArgumentMap, typeArgumentOrder), true
}

func (c *Checker) checkNewExpressionNode(node *ast.NewExpressionNode, inferredType types.Type) ast.ExpressionNode {
	if newNode := c.inferNew(node, inferredType); newNode != nil {
		return c.checkConstructorCallNode(newNode)
	}

	var class *types.Class
	var isSingleton bool

	switch t := c.selfType.(type) {
	case *types.Class:
		class = t
	case *types.SingletonClass:
		if attached, ok := t.AttachedObject.(*types.Class); ok {
			class = attached
		}
		isSingleton = true
	}

	if class == nil {
		c.addFailure(
			fmt.Sprintf("`%s` cannot be instantiated", types.InspectWithColor(c.selfType)),
			node.Location(),
		)
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}

	var typeArgs *types.TypeArguments
	var method *types.Method
	if len(class.TypeParameters()) > 0 {
		typeArgumentMap := make(types.TypeArgumentMap, len(class.TypeParameters()))
		typeArgumentOrder := make([]symbol.Symbol, len(class.TypeParameters()))
		for i, param := range class.TypeParameters() {
			typeArgumentMap[param.Name] = types.NewTypeArgument(
				param,
				param.Variance,
			)
			typeArgumentOrder[i] = param.Name
		}
		typeArgs = types.NewTypeArguments(
			typeArgumentMap,
			typeArgumentOrder,
		)
		generic := types.NewGeneric(
			class,
			typeArgs,
		)
		method = c.GetMethod(generic, symbol.S_init, nil)
	} else {
		method = c.GetMethod(class, symbol.S_init, nil)
	}

	origMethod := method
	if method == nil {
		method = types.NewMethod(
			"",
			types.METHOD_NATIVE_FLAG|types.METHOD_PURE_FLAG,
			symbol.S_init,
			nil,
			nil,
			nil,
			nil,
			class,
		)
	} else {
		c.addUseLocationToMethod(method, node.Location())
	}

	method, typedPositionalArguments := c.checkNonGenericMethodArguments(
		method,
		node.PositionalArguments,
		node.NamedArguments,
		node.Location(),
	)

	classNode := ast.NewPublicConstantNode(node.Location(), class.Name())
	classNode.SetType(class.Singleton())
	newNode := ast.NewConstructorCallNode(
		node.Location(),
		classNode,
		typedPositionalArguments,
		nil,
	)
	newNode.Method = origMethod
	if isSingleton {
		newNode.SetType(types.NewInstanceOf(types.Self{}))
	} else {
		newNode.SetType(types.Self{})
	}
	if !method.IsPure() {
		c.addImpureErrorIfInPureContext(newNode.Location())
	}
	return newNode
}

func (c *Checker) checkGenericConstructorCallNode(node *ast.GenericConstructorCallNode) ast.ExpressionNode {
	classType, className := c.resolveConstantType(node.ClassNode)
	node.ClassNode = ast.NewPublicConstantNode(
		node.ClassNode.Location(),
		className,
	)
	if classType == nil {
		classType = types.Untyped{}
	}

	if types.IsUntyped(classType) {
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}
	class, isClass := classType.(*types.Class)
	if !isClass {
		c.addFailure(
			fmt.Sprintf("`%s` cannot be instantiated", types.InspectWithColor(classType)),
			node.Location(),
		)
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}
	node.ClassNode.SetType(class.Singleton())

	if class.IsAbstract() {
		c.addFailure(
			fmt.Sprintf("cannot instantiate abstract class `%s`", types.InspectWithColor(class)),
			node.Location(),
		)
	}
	if class.IsNoInit() {
		c.addNoInitInstantiationError(class, node.Location())
	}

	typeArgs, ok := c.checkTypeArguments(
		class,
		node.TypeArguments,
		class.TypeParameters(),
		node.ClassNode.Location(),
	)
	if !ok {
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}

	generic := types.NewGeneric(class, typeArgs)
	method := c.GetMethod(generic, symbol.S_init, nil)
	node.Method = method
	if method == nil {
		method = types.NewMethod(
			"",
			types.METHOD_NATIVE_FLAG|types.METHOD_PURE_FLAG,
			symbol.S_init,
			nil,
			nil,
			nil,
			types.Never{},
			class,
		)
	} else {
		c.addUseLocationToMethod(method, node.ClassNode.Location())
	}

	method, typedPositionalArguments := c.checkNonGenericMethodArguments(
		method,
		node.PositionalArguments,
		node.NamedArguments,
		node.ClassNode.Location(),
	)

	node.PositionalArguments = typedPositionalArguments
	node.NamedArguments = nil
	node.SetType(generic)
	c.checkCalledMethodThrowType(method, node.Location())
	if !method.IsPure() {
		c.addImpureErrorIfInPureContext(node.Location())
	}
	return node
}

func (c *Checker) addToMethodCache(method *types.Method) {
	switch c.phase {
	case constantCheckPhase, methodCheckPhase:
		c.methodCache.PushUnsafe(method)
	}
}

func (c *Checker) checkConstructorCallNode(node *ast.ConstructorCallNode) ast.ExpressionNode {
	classType, fullName := c.resolveConstantType(node.ClassNode)
	if classType == nil {
		classType = types.Untyped{}
	}

	if types.IsUntyped(classType) {
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}

	node.ClassNode = ast.NewPublicConstantNode(
		node.ClassNode.Location(),
		fullName,
	)

	class, isClass := classType.(*types.Class)
	if !isClass {
		c.addFailure(
			fmt.Sprintf("`%s` cannot be instantiated", types.InspectWithColor(classType)),
			node.Location(),
		)
		c.checkExpressions(node.PositionalArguments)
		c.checkNamedArguments(node.NamedArguments)
		node.SetType(types.Untyped{})
		return node
	}
	node.ClassNode.SetType(class.Singleton())

	if class.IsAbstract() {
		c.addFailure(
			fmt.Sprintf("cannot instantiate abstract class `%s`", types.InspectWithColor(class)),
			node.Location(),
		)
	}
	if class.IsNoInit() {
		c.addNoInitInstantiationError(class, node.Location())
	}

	if !class.IsGeneric() {
		method := c.GetMethod(class, symbol.S_init, nil)
		node.Method = method

		if method == nil {
			method = types.NewMethod(
				"",
				types.METHOD_NATIVE_FLAG|types.METHOD_PURE_FLAG,
				symbol.S_init,
				nil,
				nil,
				nil,
				types.Never{},
				class,
			)
		} else {
			c.addToMethodCache(method)
			c.addUseLocationToMethod(method, node.ClassNode.Location())
		}

		method, typedPositionalArguments := c.checkNonGenericMethodArguments(
			method,
			node.PositionalArguments,
			node.NamedArguments,
			node.ClassNode.Location(),
		)

		node.PositionalArguments = typedPositionalArguments
		node.NamedArguments = nil
		node.SetType(types.NewExact(class))
		c.checkCalledMethodThrowType(method, node.Location())
		if !method.IsPure() {
			c.addImpureErrorIfInPureContext(node.Location())
		}
		return node
	}

	method := c._getMethodInNamespace(class, class, symbol.S_init, nil, false)
	node.Method = method

	if method == nil {
		method = types.NewMethod(
			"",
			types.METHOD_NATIVE_FLAG|types.METHOD_PURE_FLAG,
			symbol.S_init,
			nil,
			nil,
			nil,
			types.Never{},
			class,
		)
	} else {
		method = c.deepCopyMethod(method)
		c.addToMethodCache(method)
		c.addUseLocationToMethod(method, node.ClassNode.Location())
	}

	method, typedPositionalArguments, typeArgMap := c.checkMethodArgumentsAndInferTypeArguments(
		method,
		node.PositionalArguments,
		node.NamedArguments,
		class.TypeParameters(),
		node.Location(),
	)
	if len(typeArgMap) != len(class.TypeParameters()) {
		node.SetType(types.Untyped{})
		return node
	}
	method.ReturnType = c.replaceTypeParameters(method.ReturnType, typeArgMap, true)
	method.ThrowType = c.replaceTypeParameters(method.ThrowType, typeArgMap, true)
	typeArgOrder := make([]symbol.Symbol, len(class.TypeParameters()))
	for i, param := range class.TypeParameters() {
		typeArgOrder[i] = param.Name
	}
	generic := types.NewGeneric(
		class,
		types.NewTypeArguments(
			typeArgMap,
			typeArgOrder,
		),
	)
	node.PositionalArguments = typedPositionalArguments
	node.NamedArguments = nil
	node.SetType(types.NewExact(generic))
	c.checkCalledMethodThrowType(method, node.Location())
	if !method.IsPure() {
		c.addImpureErrorIfInPureContext(node.Location())
	}
	return node
}

func (c *Checker) addNoInitInstantiationError(class *types.Class, location *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"cannot instantiate class `%s` marked as `%s`",
			types.InspectWithColor(class),
			lexer.Colorize("noinit"),
		),
		location,
	)
}

func (c *Checker) checkCallNode(node *ast.CallNode) ast.ExpressionNode {
	var typ types.Type
	var op token.Type
	if node.NilSafe {
		op = token.QUESTION_DOT
	} else {
		op = token.DOT
	}
	var methodName symbol.Symbol
	methodName, node.Receiver, node.PositionalArguments, typ = c.checkSimpleMethodCall(
		node.Receiver,
		op,
		symbol.ToSymbol("call"),
		nil,
		node.PositionalArguments,
		node.NamedArguments,
		node.Location(),
	)

	newNode := ast.NewMethodCallNode(
		node.Location(),
		node.Receiver,
		token.New(node.Location(), op),
		ast.NewPublicIdentifierNode(node.Location(), methodName.String()),
		node.PositionalArguments,
		nil,
	)
	newNode.SetType(typ)
	return newNode
}

func (c *Checker) inferReceiver(currentReceiver ast.ExpressionNode, typ types.Type, loc *position.Location) ast.ExpressionNode {
	if !ast.IsInferredExpressionNode(currentReceiver) {
		return nil
	}

	if typ == nil {
		c.addFailure("receiver is impossible to infer", loc)
		return nil
	}

	switch typ := typ.(type) {
	case *types.Module:
		newReceiver := ast.NewPublicConstantNode(loc, typ.Name())
		newReceiver.SetType(typ)
		return newReceiver
	case *types.Class:
		newReceiver := ast.NewPublicConstantNode(loc, typ.Name())
		newReceiver.SetType(typ.Singleton())
		return newReceiver
	case *types.Mixin:
		newReceiver := ast.NewPublicConstantNode(loc, typ.Name())
		newReceiver.SetType(typ.Singleton())
		return newReceiver
	case *types.Interface:
		newReceiver := ast.NewPublicConstantNode(loc, typ.Name())
		newReceiver.SetType(typ.Singleton())
		return newReceiver
	case *types.NamespacePlaceholder:
		if typ.IsResolved() {
			return c.inferReceiver(currentReceiver, typ.Namespace, loc)
		}
	case *types.Generic:
		return c.inferReceiver(currentReceiver, typ.Namespace, loc)
	}

	c.addFailure(
		fmt.Sprintf(
			"receiver is impossible to infer for type `%s`",
			types.Inspect(typ),
		),
		loc,
	)
	return nil
}

func (c *Checker) inferNew(node *ast.NewExpressionNode, typ types.Type) *ast.ConstructorCallNode {
	if typ == nil {
		return nil
	}

	loc := node.Location()
	switch typ := typ.(type) {
	case *types.Class:
		classNode := ast.NewPublicConstantNode(loc, typ.Name())
		classNode.SetType(typ)
		return ast.NewConstructorCallNode(
			loc,
			classNode,
			node.PositionalArguments,
			node.NamedArguments,
		)
	case *types.NamespacePlaceholder:
		if typ.IsResolved() {
			return c.inferNew(node, typ.Namespace)
		}
	case *types.Generic:
		return c.inferNew(node, typ.Namespace)
	}

	c.addFailure(
		fmt.Sprintf(
			"class is impossible to infer for type `%s`",
			types.Inspect(typ),
		),
		loc,
	)
	return nil
}

func (c *Checker) checkMethodCallNode(node *ast.MethodCallNode, typ types.Type, tailPosition bool) ast.ExpressionNode {
	if receiver := c.inferReceiver(node.Receiver, typ, node.Location()); receiver != nil {
		node.Receiver = receiver
	}

	var returnType types.Type
	var methodName symbol.Symbol
	methodName, node.Receiver, node.PositionalArguments, returnType = c.checkSimpleMethodCall(
		node.Receiver,
		node.Op.Type,
		symbol.ToSymbol(c.identifierToName(node.MethodName)),
		nil,
		node.PositionalArguments,
		node.NamedArguments,
		node.MethodName.Location(),
	)
	node.MethodName = ast.NewPublicIdentifierNode(
		node.MethodName.Location(),
		methodName.String(),
	)
	if len(c.catchScopes) < 1 {
		node.TailCall = tailPosition
	}
	node.SetType(returnType)
	return node
}

func (c *Checker) checkGenericMethodCallNode(node *ast.GenericMethodCallNode, typ types.Type, tailPosition bool) ast.ExpressionNode {
	if receiver := c.inferReceiver(node.Receiver, typ, node.Location()); receiver != nil {
		node.Receiver = receiver
	}

	var returnType types.Type
	var methodName symbol.Symbol
	methodName, node.Receiver, node.PositionalArguments, returnType = c.checkSimpleMethodCall(
		node.Receiver,
		node.Op.Type,
		symbol.ToSymbol(c.identifierToName(node.MethodName)),
		node.TypeArguments,
		node.PositionalArguments,
		node.NamedArguments,
		node.MethodName.Location(),
	)
	node.MethodName = ast.NewPublicIdentifierNode(
		node.MethodName.Location(),
		methodName.String(),
	)
	if len(c.catchScopes) < 1 {
		node.TailCall = tailPosition
	}
	node.SetType(returnType)
	return node
}

func (c *Checker) checkClosureLiteralNodeInVariableDeclaration(docComment string, node *ast.ClosureLiteralNode, name string, identLocation *position.Location) ast.ExpressionNode {
	closure := types.NewCallable(nil, true)
	method, mod := c.declareMethod(
		closure,
		"",
		false,
		false,
		true,
		false,
		false,
		false,
		false,
		symbol.L_call,
		nil,
		node.Parameters,
		node.ReturnType,
		node.ThrowType,
		node.Location(),
	)
	closure.Body = method

	nameSym := symbol.ToSymbol(name)
	local := newLocal(docComment, nameSym, closure, true, false, identLocation)
	c.addLocal(nameSym, local)
	c.addIdentifierInstance(local, identLocation)

	returnTypeNode, throwTypeNode := c.checkMethod(
		closure,
		method,
		node.Parameters,
		node.ReturnType,
		node.ThrowType,
		&node.Body,
		node.Location(),
	)
	node.ReturnType = returnTypeNode
	node.ThrowType = throwTypeNode
	node.SetType(closure)
	if mod != nil {
		c.popConstScope(node.Span().EndPos)
	}
	return node
}

func (c *Checker) checkClosureLiteralNodeWithBase(node *ast.ClosureLiteralNode, baseMethod *types.Method, typeArgMap types.TypeArgumentMap) ast.ExpressionNode {
	closure := types.NewCallable(nil, true)
	method, mod := c.declareMethodWithBase(
		baseMethod,
		typeArgMap,
		closure,
		"",
		false,
		false,
		true,
		false,
		false,
		false,
		node.Pure,
		symbol.L_call,
		nil,
		node.Parameters,
		node.ReturnType,
		node.ThrowType,
		node.Location(),
	)
	returnTypeNode, throwTypeNode := c.checkMethod(
		closure,
		method,
		node.Parameters,
		node.ReturnType,
		node.ThrowType,
		&node.Body,
		node.Location(),
	)
	closure.Body = method
	node.ReturnType = returnTypeNode
	node.ThrowType = throwTypeNode
	node.SetType(closure)
	if mod != nil {
		c.popConstScope(node.Span().EndPos)
	}
	return node
}

func (c *Checker) checkClosureLiteralNodeWithType(node *ast.ClosureLiteralNode, closureType *types.Callable, typeArgMap types.TypeArgumentMap) ast.ExpressionNode {
	baseMethod := closureType.Body
	return c.checkClosureLiteralNodeWithBase(node, baseMethod, typeArgMap)
}

func (c *Checker) checkClosureLiteralNode(node *ast.ClosureLiteralNode) ast.ExpressionNode {
	return c.checkClosureLiteralNodeWithBase(node, nil, nil)
}

func (c *Checker) addImpureErrorIfInPureContext(loc *position.Location) {
	if c.method == nil || !c.method.IsPure() {
		return
	}

	c.addFailure(
		"cannot perform an impure operation in a pure context",
		loc,
	)
}

func (c *Checker) checkGoExpressionNode(node *ast.GoExpressionNode) ast.ExpressionNode {
	prevHasDefer := c.hasDefer()
	c.setHasDefer(false)

	c.addImpureErrorIfInPureContext(node.Location())
	c.pushNestedLocalEnv(defaultLocalEnvType, position.JoinSpanOfCollection(node.Body))
	c.checkStatements(&node.Body, false)
	c.popLocalEnv()

	node.SetType(c.Std(symbol.C_Thread))

	node.HasDefer = c.hasDefer()
	c.setHasDefer(prevHasDefer)

	return node
}

func (c *Checker) checkAttributeAccessNode(node *ast.AttributeAccessNode, typ types.Type, tailPosition bool) ast.ExpressionNode {
	var newNode ast.ExpressionNode = ast.NewMethodCallNode(
		node.Location(),
		node.Receiver,
		token.New(node.Location(), token.DOT),
		node.AttributeName,
		nil,
		nil,
	)
	return c.checkExpressionWithType(newNode, typ, tailPosition)
}

func (c *Checker) checkLogicalOperatorAssignmentExpression(node *ast.AssignmentExpressionNode, operator token.Type) ast.ExpressionNode {
	return c.checkExpression(
		ast.NewAssignmentExpressionNode(
			node.Location(),
			token.New(node.Op.Location(), token.EQUAL_OP),
			node.Left,
			ast.NewLogicalExpressionNode(
				node.Right.Location(),
				token.New(node.Op.Location(), operator),
				node.Left,
				node.Right,
			),
		),
	)
}

func (c *Checker) checkBinaryOperatorAssignmentExpression(node *ast.AssignmentExpressionNode, operator token.Type) ast.ExpressionNode {
	return c.checkExpression(
		ast.NewAssignmentExpressionNode(
			node.Location(),
			token.New(node.Op.Location(), token.EQUAL_OP),
			node.Left,
			ast.NewBinaryExpressionNode(
				node.Right.Location(),
				token.New(node.Op.Location(), operator),
				node.Left,
				node.Right,
			),
		),
	)
}

func (c *Checker) checkAssignmentExpressionNode(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	location := node.Location()
	switch node.Op.Type {
	case token.EQUAL_OP:
		return c.checkAssignment(node)
	case token.QUESTION_QUESTION_EQUAL:
		return c.checkLogicalOperatorAssignmentExpression(node, token.QUESTION_QUESTION)
	case token.OR_OR_EQUAL:
		return c.checkLogicalOperatorAssignmentExpression(node, token.OR_OR)
	case token.AND_AND_EQUAL:
		return c.checkLogicalOperatorAssignmentExpression(node, token.AND_AND)
	case token.PLUS_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.PLUS)
	case token.MINUS_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.MINUS)
	case token.STAR_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.STAR)
	case token.SLASH_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.SLASH)
	case token.STAR_STAR_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.STAR_STAR)
	case token.PERCENT_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.PERCENT)
	case token.AND_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.AND)
	case token.OR_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.OR)
	case token.XOR_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.XOR)
	case token.LBITSHIFT_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.LBITSHIFT)
	case token.LTRIPLE_BITSHIFT_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.LTRIPLE_BITSHIFT)
	case token.RBITSHIFT_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.RBITSHIFT)
	case token.RTRIPLE_BITSHIFT_EQUAL:
		return c.checkBinaryOperatorAssignmentExpression(node, token.RTRIPLE_BITSHIFT)
	case token.COLON_EQUAL:
		return c.checkShortVariableDeclaration(node)
	case token.COLON_COLON_EQUAL:
		return c.checkShortValueDeclaration(node)
	default:
		c.addFailure(
			fmt.Sprintf("assignment using this operator has not been implemented: %s", node.Op.Type.Name()),
			location,
		)
		return node
	}
}

func (c *Checker) checkShortVariableDeclaration(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	name := c.identifierToName(node.Left.(ast.IdentifierNode))

	if variable := c.getLocal(name); variable != nil {
		return c.checkAssignment(node)
	}

	init, _, typ := c.checkLocalDeclaration("", name, node.Right, nil, node.Left.Location(), node.Location(), false)
	node.Right = init
	node.SetType(typ)
	return node
}

func (c *Checker) checkShortValueDeclaration(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	name := c.identifierToName(node.Left.(ast.IdentifierNode))

	init, _, typ := c.checkLocalDeclaration("", name, node.Right, nil, node.Left.Location(), node.Location(), true)
	node.Right = init
	node.SetType(typ)
	return node
}

func (c *Checker) checkAssignment(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	return c.checkAssignmentLeftExpression(node, node.Left)
}

func (c *Checker) checkAssignmentLeftExpression(node *ast.AssignmentExpressionNode, left ast.ExpressionNode) ast.ExpressionNode {
	switch n := left.(type) {
	case *ast.PublicIdentifierNode:
		return c.checkLocalVariableAssignment(n.Value, node)
	case *ast.PrivateIdentifierNode:
		return c.checkLocalVariableAssignment(n.Value, node)
	case *ast.SubscriptExpressionNode:
		return c.checkSubscriptAssignment(n, node)
	case *ast.PublicInstanceVariableNode:
		return c.checkInstanceVariableAssignment(n.Value, node)
	case *ast.AttributeAccessNode:
		return c.checkAttributeAssignment(n, node)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.checkAssignmentLeftExpression(node, n.Expression)
	default:
		c.addFailure(
			fmt.Sprintf("cannot assign to: %T", left),
			node.Location(),
		)
		return node
	}
}

func (c *Checker) checkSubscriptAssignment(subscriptNode *ast.SubscriptExpressionNode, assignmentNode *ast.AssignmentExpressionNode) ast.ExpressionNode {
	methodName, receiver, args, _ := c.checkSimpleMethodCall(
		subscriptNode.Receiver,
		token.DOT,
		symbol.OpSubscriptSet,
		nil,
		[]ast.ExpressionNode{subscriptNode.Key, assignmentNode.Right},
		nil,
		assignmentNode.Op.Location(),
	)
	if methodName != symbol.OpSubscriptSet {
		newNode := ast.NewMethodCallNode(
			subscriptNode.Location(),
			receiver,
			token.New(subscriptNode.Location(), token.DOT),
			ast.NewPublicIdentifierNode(subscriptNode.Location(), methodName.String()),
			args,
			nil,
		)
		newNode.SetType(c.TypeOf(assignmentNode.Right))
		return newNode
	}

	subscriptNode.Receiver = receiver
	subscriptNode.Key = args[0]
	assignmentNode.Right = args[1]
	assignmentNode.SetType(c.TypeOf(assignmentNode.Right))
	return assignmentNode
}

func (c *Checker) checkAttributeAssignment(attributeNode *ast.AttributeAccessNode, assignmentNode *ast.AssignmentExpressionNode) ast.ExpressionNode {
	originalMethodName := symbol.ToSymbol(c.identifierToName(attributeNode.AttributeName) + "=")
	methodName, receiver, args, _ := c.checkSimpleMethodCall(
		attributeNode.Receiver,
		token.DOT,
		originalMethodName,
		nil,
		[]ast.ExpressionNode{assignmentNode.Right},
		nil,
		assignmentNode.Op.Location(),
	)
	if methodName != originalMethodName {
		newNode := ast.NewMethodCallNode(
			attributeNode.Location(),
			receiver,
			token.New(attributeNode.Location(), token.DOT),
			ast.NewPublicIdentifierNode(attributeNode.Location(), methodName.String()),
			args,
			nil,
		)
		newNode.SetType(c.TypeOf(assignmentNode.Right))
		return newNode
	}

	attributeNode.Receiver = receiver
	assignmentNode.Right = args[0]
	assignmentNode.SetType(c.TypeOf(assignmentNode.Right))
	return assignmentNode
}

func (c *Checker) checkInstanceVariableAssignment(name string, node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	ivar := c.checkInstanceVariable(name, node.Left.Location())
	if c.mode != initMode {
		c.addImpureErrorIfInPureContext(node.Location())
	}

	if ivar == nil {
		node.Right = c.checkExpression(node.Right)
		node.SetType(types.Untyped{})
		return node
	}

	node.Right = c.checkExpressionWithType(node.Right, ivar.Type, false)
	assignedType := c.typeOfGuardVoid(node.Right)
	c.checkCanAssignInstanceVariable(name, assignedType, ivar, node.Right.Location())
	c.registerInitialisedInstanceVariable(symbol.ToSymbol(name))
	node.SetType(assignedType)
	return node
}

func (c *Checker) registerInitialisedInstanceVariable(name symbol.Symbol) {
	if c.method == nil || c.method.InitialisedInstanceVariables == nil {
		return
	}

	c.method.InitialisedInstanceVariables.Add(name)
}

func (c *Checker) addValueReassignedError(name string, location *position.Location) {
	c.addFailure(
		fmt.Sprintf("local value `%s` cannot be reassigned", name),
		location,
	)
}

func (c *Checker) checkLocalVariableAssignment(name string, node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	variable, _ := c.resolveLocal(name, node.Left.Location())
	if variable == nil {
		node.Left.SetType(types.Untyped{})
		c.checkExpression(node.Right)
		node.SetType(types.Untyped{})
		return node
	}

	if variable.singleAssignment && variable.initialised {
		c.addValueReassignedError(name, node.Left.Location())
	}

	// if the value assigned is a closure literal
	// initialise the local earlier to allow recursive closures
	switch r := node.Right.(type) {
	case *ast.ClosureLiteralNode:
		if !r.Lambda {
			variable.setInitialised()
		}
	}

	node.Right = c.checkExpressionWithType(node.Right, variable.typ, false)
	assignedType := c.typeOfGuardVoid(node.Right)

	currentVar := variable
	var shadows []*Local
	var canAssign bool
	for ; currentVar != nil; currentVar = currentVar.shadowOf {
		if c.isSubtype(assignedType, currentVar.typ, nil) {
			for _, shadow := range shadows {
				shadow.typ = currentVar.typ
			}
			canAssign = true
			break
		}
		shadows = append(shadows, currentVar)
	}
	if !canAssign {
		// for interface implementation errors
		c.isSubtype(assignedType, variable.typ, node.Right.Location())
		c.addCannotBeAssignedError(assignedType, variable.typ, node.Right.Location())
	}

	variable.setInitialised()
	node.SetType(assignedType)
	return node
}

func (c *Checker) checkInterpolatedRegexLiteralNode(node *ast.InterpolatedRegexLiteralNode) {
	for _, contentSection := range node.Content {
		c.checkRegexContent(contentSection)
	}
}

func (c *Checker) checkRegexContent(node ast.RegexLiteralContentNode) {
	switch n := node.(type) {
	case *ast.RegexInterpolationNode:
		expr := c.checkExpression(n.Expression)
		n.Expression = expr
		c.isSubtype(c.TypeOf(n.Expression), c.StdStringConvertible(), expr.Location())
	case *ast.RegexLiteralContentSectionNode:
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		c.checkRegexContent(n)
	default:
		c.addFailure(
			fmt.Sprintf("invalid regex content %T", node),
			node.Location(),
		)
	}
}

func (c *Checker) checkInterpolatedSymbolLiteralNode(node *ast.InterpolatedSymbolLiteralNode) *ast.InterpolatedSymbolLiteralNode {
	c.checkExpression(node.Content)
	node.SetType(c.Std(symbol.C_Symbol))
	return node
}

func (c *Checker) checkInterpolatedStringLiteralNode(node *ast.InterpolatedStringLiteralNode) {
	for _, contentSection := range node.Content {
		c.checkStringContent(contentSection)
	}
}

func (c *Checker) checkStringContent(node ast.StringLiteralContentNode) {
	switch n := node.(type) {
	case *ast.StringInspectInterpolationNode:
		expr := c.checkExpression(n.Expression)
		n.Expression = expr
		c.isSubtype(c.TypeOf(n.Expression), c.StdInspectable(), expr.Location())
	case *ast.StringInterpolationNode:
		expr := c.checkExpression(n.Expression)
		n.Expression = expr
		c.isSubtype(c.TypeOf(n.Expression), c.StdStringConvertible(), expr.Location())
	case *ast.StringLiteralContentSectionNode:
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		c.checkStringContent(n)
	default:
		c.addFailure(
			fmt.Sprintf("invalid string content %T", node),
			node.Location(),
		)
	}
}

func (c *Checker) addFailureWithLocation(message string, loc *position.Location) {
	if c.isReadonly() {
		return
	}

	if !c.ignoresFailure() {
		c.state.Set(FailureState)
	}
	c.currentDiagnostics.AddFailure(
		message,
		loc,
	)
}

func (c *Checker) addFailure(message string, location *position.Location) {
	if c.isReadonly() || location == nil {
		return
	}

	if !c.ignoresFailure() {
		c.state.Set(FailureState)
	}
	c.currentDiagnostics.AddFailure(
		message,
		location,
	)
}

func (c *Checker) addWarning(message string, location *position.Location) {
	if !env.ELKWARN || c.isReadonly() || location == nil {
		return
	}
	c.currentDiagnostics.AddWarning(
		message,
		location,
	)
}

func (c *Checker) addUnreachableCodeError(location *position.Location) {
	c.addWarning(
		"unreachable code",
		location,
	)
}

// Get the type of the constant with the given name
func (c *Checker) resolveConstantInRoot(constantExpression ast.ExpressionNode) (_parentNamespace types.Namespace, _typ types.Type, _fullName, _constName string) {
	switch constant := constantExpression.(type) {
	case *ast.PublicConstantNode:
		return c.runtimeEnv.Root, c.resolveSimpleConstantInRoot(constant.Value, constant.Location()), constant.Value, constant.Value
	case *ast.PrivateConstantNode:
		return c.runtimeEnv.Root, c.resolveSimpleConstantInRoot(constant.Value, constant.Location()), constant.Value, constant.Value
	case *ast.ConstantLookupNode:
		return c.resolveTypeLookupInRoot(constant)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.resolveConstantInRoot(constant.Expression)
	default:
		if c.HasLSPData() {
			return
		}
		panic(fmt.Sprintf("invalid constant node: %T", constantExpression))
	}
}

// Get the type of the constant with the given name
func (c *Checker) resolveSimpleTypeInRoot(name string) types.Type {
	root := c.runtimeEnv.Root
	constant, ok := root.SubtypeString(name)
	if ok {
		return constant.Type
	}
	return nil
}

func (c *Checker) addIdentifierInstance(identifier types.Identifier, loc *position.Location) {
	if loc == nil {
		return
	}
	if c.LSPData == nil {
		return
	}
	if c.flags.HasFlag(inExpandedMacroFlag) && !c.flags.HasFlag(inMacroArgumentFlag) {
		return
	}

	root := loc.Root()
	if root.FilePath != loc.FilePath {
		return
	}

	c.LSPData.AddIdentifierInstance(identifier, root)
}

// Get the type of the constant with the given name
func (c *Checker) resolveSimpleConstantInRoot(name string, loc *position.Location) types.Type {
	root := c.runtimeEnv.Root
	constant, ok := root.ConstantString(name)
	if ok {
		c.addIdentifierInstance(constant, loc)
		return constant.Type
	}
	return nil
}

func (c *Checker) resolveTypeLookupInRoot(node *ast.ConstantLookupNode) (_parentNamespace types.Namespace, _typ types.Type, _fullName, _constName string) {
	return c._resolveConstantLookupTypeInRoot(node, true)
}

func (c *Checker) _resolveConstantLookupTypeInRoot(node *ast.ConstantLookupNode, firstCall bool) (_parentNamespace types.Namespace, _typ types.Type, _fullName, _constName string) {
	var leftContainerType types.Type
	var fullName, leftContainerName string

	switch l := node.Left.(type) {
	case *ast.PublicConstantNode:
		namespace := c.runtimeEnv.Root
		leftConstant, ok := namespace.ConstantString(l.Value)
		if leftConstant != nil {
			leftContainerType = leftConstant.Type
			c.addIdentifierInstance(leftConstant, l.Location())
		}
		leftContainerName = types.MakeFullConstantName(namespace.Name(), l.Value)
		if !ok {
			placeholder := types.NewNamespacePlaceholder(leftContainerName)
			placeholder.Locations.Push(l.Location())
			leftContainerType = placeholder
			c.registerPlaceholderNamespace(placeholder)
			namespace.DefineConstant("", symbol.ToSymbol(l.Value), types.NewSingletonClass(placeholder, nil), "")
		} else if placeholder, ok := leftContainerType.(*types.NamespacePlaceholder); ok {
			placeholder.Locations.Push(l.Location())
		}
	case *ast.PrivateConstantNode:
		namespace := c.runtimeEnv.Root
		leftConstant, ok := namespace.ConstantString(l.Value)
		if leftConstant != nil {
			leftContainerType = leftConstant.Type
			c.addIdentifierInstance(leftConstant, l.Location())
		}
		leftContainerName = types.MakeFullConstantName(namespace.Name(), l.Value)
		if !ok {
			placeholder := types.NewNamespacePlaceholder(leftContainerName)
			placeholder.Locations.Push(l.Location())
			leftContainerType = placeholder
			c.registerPlaceholderNamespace(placeholder)
			namespace.DefineConstant("", symbol.ToSymbol(l.Value), types.NewSingletonClass(placeholder, nil), "")
		} else if placeholder, ok := leftContainerType.(*types.NamespacePlaceholder); ok {
			placeholder.Locations.Push(l.Location())
		}
	case nil:
		leftContainerType = c.runtimeEnv.Root
	case *ast.ConstantLookupNode:
		_, leftContainerType, leftContainerName, _ = c._resolveConstantLookupTypeInRoot(l, false)
	default:
		c.addFailure(
			fmt.Sprintf("invalid constant node %T", node),
			node.Location(),
		)
		return nil, nil, "", ""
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
		return nil, nil, "", ""
	}

	fullName = types.MakeFullConstantName(leftContainerName, rightName)
	if leftContainerType == nil {
		return nil, nil, fullName, rightName
	}
	var leftContainer types.Namespace
	switch l := leftContainerType.(type) {
	case *types.Module:
		leftContainer = l
	case *types.Class:
		leftContainer = l
	case *types.Mixin:
		leftContainer = l
	case *types.Interface:
		leftContainer = l
	case *types.NamespacePlaceholder:
		leftContainer = l
	case *types.SingletonClass:
		leftContainer = l.AttachedObject
	default:
		c.addFailure(
			fmt.Sprintf("cannot read constants from `%s`, it is not a constant container", leftContainerName),
			node.Location(),
		)
		return nil, nil, fullName, rightName
	}

	rightSymbol := symbol.ToSymbol(rightName)
	constant, ok := leftContainer.Constant(rightSymbol)
	var constantType types.Type
	if constant != nil {
		if len(constant.FullName()) > 0 {
			fullName = constant.FullName()
		}
		constantType = constant.Type
		c.addIdentifierInstance(constant, node.Right.Location())
	}
	if !ok && !firstCall {
		placeholder := types.NewNamespacePlaceholder(fullName)
		placeholder.Locations.Push(node.Right.Location())
		constantType = placeholder
		c.registerPlaceholderNamespace(placeholder)
		leftContainer.DefineConstant("", rightSymbol, types.NewSingletonClass(placeholder, nil), "")
	} else if placeholder, ok := constantType.(*types.NamespacePlaceholder); ok {
		placeholder.Locations.Push(node.Right.Location())
	}

	return leftContainer, constantType, fullName, rightName
}

// Get the type of the constant with the given name
func (c *Checker) resolveConstantForNamespaceDeclaration(constantExpression ast.ExpressionNode) (types.Namespace, types.Type, string) {
	switch constant := constantExpression.(type) {
	case *ast.PublicConstantNode:
		return c.resolveSimpleConstantForSetter(constant.Value, constant.Location())
	case *ast.PrivateConstantNode:
		return c.resolveSimpleConstantForSetter(constant.Value, constant.Location())
	case *ast.ConstantLookupNode:
		return c.resolveConstantLookupForNamespaceDeclaration(constant)
	case *ast.InvalidNode:
		return nil, nil, ""
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.resolveConstantForNamespaceDeclaration(constant.Expression)
	default:
		if c.HasLSPData() {
			return nil, nil, ""
		}
		panic(fmt.Sprintf("invalid constant node: %T", constantExpression))
	}
}

// Get the type of the constant with the given name
func (c *Checker) resolveConstantForConstantDeclaration(constantExpression ast.ExpressionNode) (types.Namespace, types.Type, string) {
	switch constant := constantExpression.(type) {
	case *ast.PublicConstantNode:
		return c.resolveSimpleConstantForSetter(constant.Value, constant.Location())
	case *ast.PrivateConstantNode:
		return c.resolveSimpleConstantForSetter(constant.Value, constant.Location())
	case *ast.ConstantLookupNode:
		return c.resolveConstantLookupForConstantDeclaration(constant)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.resolveConstantForConstantDeclaration(constant.Expression)
	default:
		if c.HasLSPData() {
			return nil, nil, ""
		}
		panic(fmt.Sprintf("invalid constant node: %T", constantExpression))
	}
}

func (c *Checker) registerPlaceholderNamespace(placeholder *types.NamespacePlaceholder) {
	c.namespacePlaceholders = append(c.namespacePlaceholders, placeholder)
}

func (c *Checker) registerConstantPlaceholder(placeholder *types.ConstantPlaceholder) {
	c.constantPlaceholders = append(c.constantPlaceholders, placeholder)
}

func (c *Checker) registerMethodPlaceholder(placeholder *types.Method) {
	c.methodPlaceholders = append(c.methodPlaceholders, placeholder)
}

func (c *Checker) resolveConstantLookupForNamespaceDeclaration(node *ast.ConstantLookupNode) (types.Namespace, types.Type, string) {
	return c._resolveConstantLookupForNamespaceDeclaration(node, true)
}

func (c *Checker) resolveConstantLookupForConstantDeclaration(node *ast.ConstantLookupNode) (types.Namespace, types.Type, string) {
	return c._resolveConstantLookupForConstantDeclaration(node, true)
}

func (c *Checker) addUndefinedNamespaceError(name string, loc *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"undefined namespace `%s`",
			lexer.Colorize(name),
		),
		loc,
	)
}

func (c *Checker) _resolveConstantLookupForNamespaceDeclaration(node *ast.ConstantLookupNode, firstCall bool) (types.Namespace, types.Type, string) {
	var leftContainerType types.Type
	var leftContainerName string

	switch l := node.Left.(type) {
	case *ast.PublicConstantNode:
		namespace := c.currentConstScope().container
		leftConstant, ok := namespace.ConstantString(l.Value)
		if leftConstant != nil {
			c.addIdentifierInstance(leftConstant, l.Location())
			leftContainerType = leftConstant.Type
		}
		leftContainerName = types.MakeFullConstantName(namespace.Name(), l.Value)
		if !ok {
			placeholder := types.NewNamespacePlaceholder(leftContainerName)
			placeholder.Locations.Push(l.Location())
			leftContainerType = placeholder
			c.registerPlaceholderNamespace(placeholder)
			namespace.DefineConstant("", symbol.ToSymbol(l.Value), types.NewSingletonClass(placeholder, nil), "")
		} else if placeholder, ok := leftContainerType.(*types.NamespacePlaceholder); ok {
			placeholder.Locations.Push(l.Location())
		}
	case *ast.PrivateConstantNode:
		namespace := c.currentConstScope().container
		leftConstant, ok := namespace.ConstantString(l.Value)
		if leftConstant != nil {
			c.addIdentifierInstance(leftConstant, l.Location())
			leftContainerType = leftConstant.Type
		}
		leftContainerName = types.MakeFullConstantName(namespace.Name(), l.Value)
		if !ok {
			placeholder := types.NewNamespacePlaceholder(leftContainerName)
			placeholder.Locations.Push(l.Location())
			leftContainerType = placeholder
			c.registerPlaceholderNamespace(placeholder)
			namespace.DefineConstant("", symbol.ToSymbol(l.Value), types.NewSingletonClass(placeholder, nil), "")
		} else if placeholder, ok := leftContainerType.(*types.NamespacePlaceholder); ok {
			placeholder.Locations.Push(l.Location())
		}
	case nil:
		leftContainerType = c.runtimeEnv.Root
	case *ast.ConstantLookupNode:
		_, leftContainerType, leftContainerName = c._resolveConstantLookupForNamespaceDeclaration(l, false)
	default:
		c.addFailure(
			fmt.Sprintf("invalid constant node %T", node),
			node.Location(),
		)
		return nil, nil, ""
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
		return nil, nil, ""
	}

	constantName := types.MakeFullConstantName(leftContainerName, rightName)
	if leftContainerType == nil {
		return nil, nil, constantName
	}
	var leftContainer types.Namespace
	switch l := leftContainerType.(type) {
	case *types.Module:
		leftContainer = l
	case *types.Class:
		leftContainer = l
	case *types.Mixin:
		leftContainer = l
	case *types.Interface:
		leftContainer = l
	case *types.NamespacePlaceholder:
		leftContainer = l
	case *types.SingletonClass:
		leftContainer = l.AttachedObject
	default:
		c.addFailure(
			fmt.Sprintf("cannot read constants from `%s`, it is not a constant container", leftContainerName),
			node.Location(),
		)
		return nil, nil, constantName
	}

	rightSymbol := symbol.ToSymbol(rightName)
	constant, ok := leftContainer.Constant(rightSymbol)

	var constantType types.Type
	if ok {
		constantType = constant.Type
		c.addIdentifierInstance(constant, node.Right.Location())
	}
	if !ok && !firstCall {
		placeholder := types.NewNamespacePlaceholder(constantName)
		placeholder.Locations.Push(node.Right.Location())
		constantType = placeholder
		c.registerPlaceholderNamespace(placeholder)
		leftContainer.DefineConstant("", rightSymbol, types.NewSingletonClass(placeholder, nil), "")
	} else if placeholder, ok := constantType.(*types.NamespacePlaceholder); ok {
		placeholder.Locations.Push(node.Right.Location())

	}

	return leftContainer, constantType, constantName
}

func (c *Checker) _resolveConstantLookupForConstantDeclaration(node *ast.ConstantLookupNode, firstCall bool) (types.Namespace, types.Type, string) {
	var leftContainerType types.Type
	var leftContainerName string

	switch l := node.Left.(type) {
	case *ast.PublicConstantNode:
		namespace := c.currentConstScope().container
		leftConstant, ok := namespace.ConstantString(l.Value)
		leftContainerName = types.MakeFullConstantName(namespace.Name(), l.Value)
		if !ok {
			c.addUndefinedNamespaceError(leftContainerName, l.Location())
			node.SetType(types.Untyped{})
			return nil, nil, ""
		}
		c.addIdentifierInstance(leftConstant, l.Location())
		leftContainerType = leftConstant.Type
	case *ast.PrivateConstantNode:
		namespace := c.currentConstScope().container
		leftConstant, ok := namespace.ConstantString(l.Value)
		leftContainerName = types.MakeFullConstantName(namespace.Name(), l.Value)
		if !ok {
			c.addUndefinedNamespaceError(leftContainerName, l.Location())
			node.SetType(types.Untyped{})
			return nil, nil, ""
		}
		c.addIdentifierInstance(leftConstant, l.Location())
		leftContainerType = leftConstant.Type
	case nil:
		leftContainerType = c.runtimeEnv.Root
	case *ast.ConstantLookupNode:
		var container types.Namespace
		container, leftContainerType, leftContainerName = c._resolveConstantLookupForConstantDeclaration(l, false)
		if container == nil {
			node.SetType(types.Untyped{})
			return nil, nil, ""
		}
	default:
		c.addFailure(
			fmt.Sprintf("invalid constant node %T", node),
			node.Location(),
		)
		return nil, nil, ""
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
		return nil, nil, ""
	}

	constantName := types.MakeFullConstantName(leftContainerName, rightName)
	if leftContainerType == nil {
		return nil, nil, constantName
	}
	var leftContainer types.Namespace
	switch l := leftContainerType.(type) {
	case *types.Module:
		leftContainer = l
	case *types.Class:
		leftContainer = l
	case *types.Mixin:
		leftContainer = l
	case *types.Interface:
		leftContainer = l
	case *types.NamespacePlaceholder:
		leftContainer = l
	case *types.SingletonClass:
		leftContainer = l.AttachedObject
	default:
		c.addFailure(
			fmt.Sprintf("cannot read constants from `%s`, it is not a constant container", leftContainerName),
			node.Location(),
		)
		return nil, nil, constantName
	}

	rightSymbol := symbol.ToSymbol(rightName)
	constant, ok := leftContainer.Constant(rightSymbol)
	var constantType types.Type
	if ok {
		constantType = constant.Type
		c.addIdentifierInstance(constant, node.Right.Location())
	}
	if !ok && !firstCall {
		c.addUndefinedNamespaceError(rightName, node.Right.Location())
		node.SetType(types.Untyped{})
		return nil, nil, ""
	}

	return leftContainer, constantType, constantName
}

// Get the type of the constant with the given name
func (c *Checker) resolveSimpleConstantForSetter(name string, loc *position.Location) (types.Namespace, types.Type, string) {
	namespace := c.currentConstScope().container
	constant, ok := namespace.ConstantString(name)
	var fullName string
	if ok && len(constant.FullName()) > 0 {
		fullName = constant.FullName()
	} else {
		fullName = types.MakeFullConstantName(namespace.Name(), name)
	}

	if ok {
		c.addIdentifierInstance(constant, loc)
		return namespace, constant.Type, constant.FullName()
	}
	return namespace, nil, fullName
}

func (c *Checker) checkIfTypeParameterIsAllowed(typ types.Type, location *position.Location) bool {
	t, ok := typ.(*types.TypeParameter)
	if !ok {
		return true
	}

	switch c.mode {
	case inputPositionTypeMode:
		if t.Variance == types.COVARIANT {
			c.addFailure(
				fmt.Sprintf("covariant type parameter `%s` cannot appear in input positions", types.InspectWithColor(t)),
				location,
			)
			return false
		}
		enclosingScope := c.enclosingConstScope().container
		if e, ok := enclosingScope.(*types.TypeParamNamespace); ok {
			if _, ok := e.Subtype(t.Name); ok {
				break
			}
		}
		currentScope := c.currentConstScope().container
		if _, ok := currentScope.Subtype(t.Name); ok {
			break
		}

		c.addFailure(
			fmt.Sprintf("undefined type `%s`", types.InspectWithColor(t)),
			location,
		)
		return false
	case outputPositionTypeMode:
		if t.Variance == types.CONTRAVARIANT {
			c.addFailure(
				fmt.Sprintf("contravariant type parameter `%s` cannot appear in output positions", types.InspectWithColor(t)),
				location,
			)
			return false
		}
		enclosingScope := c.enclosingConstScope().container
		if e, ok := enclosingScope.(*types.TypeParamNamespace); ok {
			if _, ok := e.Subtype(t.Name); ok {
				break
			}
		}
		currentScope := c.currentConstScope().container
		if _, ok := currentScope.Subtype(t.Name); ok {
			break
		}

		c.addFailure(
			fmt.Sprintf("undefined type `%s`", types.InspectWithColor(t)),
			location,
		)
		return false
	case namedGenericTypeDefinitionMode, inheritanceMode, instanceVariableMode:
		enclosingScope := c.enclosingConstScope().container
		if _, ok := enclosingScope.Subtype(t.Name); !ok {
			c.addFailure(
				fmt.Sprintf("undefined type `%s`", types.InspectWithColor(t)),
				location,
			)
			return false
		}
	case methodMode, initMode:
		enclosingScope := c.enclosingConstScope().container
		if e, ok := enclosingScope.(*types.TypeParamNamespace); ok {
			if _, ok := e.Subtype(t.Name); ok {
				break
			}
		}
		currentScope := c.currentConstScope().container
		if _, ok := currentScope.Subtype(t.Name); ok {
			break
		}

		c.addFailure(
			fmt.Sprintf("undefined type `%s`", types.InspectWithColor(t)),
			location,
		)
		return false
	default:
		c.addFailure(
			fmt.Sprintf("type parameter `%s` cannot be used in this context", types.InspectWithColor(t)),
			location,
		)
		return false
	}
	return true
}

// Get the type with the given name
func (c *Checker) resolveType(name string, location *position.Location) (*types.Constant, string) {
	for _, constScope := range ds.ReverseSlice(c.constantScopes) {
		constant, ok := constScope.container.SubtypeString(name)
		if !ok {
			continue
		}

		var fullName string
		if len(constant.FullName()) > 0 {
			fullName = constant.FullName()
		} else {
			fullName = types.MakeFullConstantName(constScope.container.Name(), name)
		}
		if !c.checkTypeIfNecessary(fullName, location) {
			return nil, fullName
		}
		if types.IsNoValue(constant.Type) || types.IsConstantPlaceholder(constant.Type) {
			c.addFailure(
				fmt.Sprintf("undefined type `%s`", lexer.Colorize(fullName)),
				location,
			)
			return nil, fullName
		}

		if c.checkIfTypeParameterIsAllowed(constant.Type, location) {
			c.addIdentifierInstance(constant, location)
			return constant, fullName
		}
		return nil, fullName
	}

	c.addFailure(
		fmt.Sprintf("undefined type `%s`", name),
		location,
	)
	return nil, name
}

// Get the instance variable with the specified name
func (c *Checker) getInstanceVariableIn(name symbol.Symbol, typ types.Namespace) (*types.InstanceVariable, types.Namespace) {
	if typ == nil {
		return nil, typ
	}

	var generics []*types.Generic

	for parent := range types.Parents(typ) {
		if generic, ok := parent.(*types.Generic); ok {
			generics = append(generics, generic)
		}
		ivar := parent.InstanceVariable(name)
		if ivar == nil {
			continue
		}

		if len(generics) < 1 {
			return ivar, parent
		}

		for i := len(generics) - 1; i >= 0; i-- {
			generic := generics[i]
			ivar = c.replaceTypeParametersInInstanceVariable(ivar, generic.ArgumentMap, false)
		}
		return ivar, parent
	}

	return nil, typ
}

func (c *Checker) instanceVariablesInNamespace(namespace types.Namespace) iter.Seq2[*types.InstanceVariable, types.Namespace] {
	return func(yield func(ivar *types.InstanceVariable, namespace types.Namespace) bool) {
		var generics []*types.Generic
		seenIvars := make(ds.Set[symbol.Symbol])

		for parent := range types.Parents(namespace) {
			if generic, ok := parent.(*types.Generic); ok {
				generics = append(generics, generic)
			}
			for name, ivar := range parent.InstanceVariables() {
				if seenIvars.Contains(name) {
					continue
				}
				if len(generics) < 1 {
					if !yield(ivar, parent) {
						return
					}
					seenIvars.Add(name)
					continue
				}

				for i := len(generics) - 1; i >= 0; i-- {
					generic := generics[i]
					ivar = c.replaceTypeParametersInInstanceVariable(ivar, generic.ArgumentMap, false)
				}
				if !yield(ivar, parent) {
					return
				}
				seenIvars.Add(name)
			}
		}
	}
}

// Get the instance variable with the specified name
func (c *Checker) getInstanceVariable(name symbol.Symbol) (*types.InstanceVariable, types.Namespace) {
	container, ok := c.selfType.(types.Namespace)
	if !ok {
		return nil, nil
	}

	typ, _ := c.getInstanceVariableIn(name, container)
	return typ, container
}

func (c *Checker) resolveConstantLookupType(node *ast.ConstantLookupNode) (*types.Constant, string) {
	var leftContainerType types.Type
	var leftContainerName string

	left := node.Left
leftSwitch:
	switch l := left.(type) {
	case *ast.MacroArgumentNode:
		left = l.Expression
		goto leftSwitch
	case *ast.PublicConstantNode:
		if l.SkipTypechecking() {
			leftContainerType = c.TypeOf(l)
			leftContainerName = l.Value
		} else {
			constant, name := c.resolveType(l.Value, l.Location())
			if constant == nil {
				leftContainerName = name
			} else {
				leftContainerName = name
				leftContainerType = constant.Type
			}
		}
	case *ast.PrivateConstantNode:
		constant, name := c.resolveType(l.Value, l.Location())
		if constant == nil {
			leftContainerName = name
		} else {
			leftContainerName = name
			leftContainerType = constant.Type
		}
	case nil:
		leftContainerType = c.runtimeEnv.Root
	case *ast.ConstantLookupNode:
		constant, name := c.resolveConstantLookupType(l)
		if constant == nil {
			leftContainerName = name
		} else {
			leftContainerName = name
			leftContainerType = constant.Type
		}
	default:
		c.addFailure(
			fmt.Sprintf("invalid type node %T", node),
			node.Location(),
		)
		return nil, ""
	}

	var rightName string
	right := node.Right
rightSwitch:
	switch r := right.(type) {
	case *ast.MacroArgumentNode:
		right = r.Expression.(ast.ComplexConstantNode)
		goto rightSwitch
	case *ast.PublicConstantNode:
		rightName = r.Value
	case *ast.PrivateConstantNode:
		rightName = r.Value
		c.addFailure(
			fmt.Sprintf("cannot use private type `%s`", rightName),
			node.Location(),
		)
	default:
		c.addFailure(
			fmt.Sprintf("invalid type node %T", node),
			node.Location(),
		)
		return nil, ""
	}

	typeName := types.MakeFullConstantName(leftContainerName, rightName)
	if leftContainerType == nil {
		return nil, typeName
	}
	leftContainer, ok := leftContainerType.(types.Namespace)
	if !ok {
		c.addFailure(
			fmt.Sprintf("cannot read subtypes from `%s`, it is not a type container", leftContainerName),
			node.Location(),
		)
		return nil, typeName
	}

	subtype, ok := leftContainer.SubtypeString(rightName)
	if !ok {
		c.addFailure(
			fmt.Sprintf("undefined type `%s`", typeName),
			node.Right.Location(),
		)
		return nil, typeName
	}
	if len(subtype.FullName()) > 0 {
		typeName = subtype.FullName()
	}

	if types.IsNoValue(subtype.Type) || types.IsConstantPlaceholder(subtype.Type) {
		c.addFailure(
			fmt.Sprintf("undefined type `%s`", lexer.Colorize(typeName)),
			node.Right.Location(),
		)
		return nil, typeName
	}

	if !c.checkIfTypeParameterIsAllowed(subtype.Type, node.Right.Location()) {
		return nil, typeName
	}

	if !c.checkTypeIfNecessary(typeName, node.Right.Location()) {
		return nil, typeName
	}
	c.addIdentifierInstance(subtype, node.Right.Location())
	return subtype, typeName
}

func (c *Checker) getConstantLookupTypeForMacro(node *ast.ConstantLookupNode) types.Type {
	var leftContainerType types.Type

	left := node.Left
leftSwitch:
	switch l := left.(type) {
	case *ast.MacroArgumentNode:
		left = l.Expression
		goto leftSwitch
	case *ast.PublicConstantNode:
		leftContainerType = c.getSimpleConstantTypeForMacro(l.Value)
	case *ast.PrivateConstantNode:
		leftContainerType = c.getSimpleConstantTypeForMacro(l.Value)
	case nil:
		leftContainerType = c.runtimeEnv.Root
	case *ast.ConstantLookupNode:
		leftContainerType = c.getConstantLookupTypeForMacro(l)
	}

	var rightName string
	right := node.Right
rightSwitch:
	switch r := right.(type) {
	case *ast.MacroArgumentNode:
		right = r.Expression.(ast.ComplexConstantNode)
		goto rightSwitch
	case *ast.PublicConstantNode:
		rightName = r.Value
	case *ast.PrivateConstantNode:
		return nil
	}

	if leftContainerType == nil {
		return nil
	}
	leftContainer, ok := leftContainerType.(types.Namespace)
	if !ok {
		return nil
	}

	subtype, ok := leftContainer.SubtypeString(rightName)
	if !ok {
		return nil
	}

	if types.IsNoValue(subtype.Type) || types.IsConstantPlaceholder(subtype.Type) {
		return nil
	}

	return subtype.Type
}

func (c *Checker) checkComplexConstantType(node ast.ExpressionNode) ast.ComplexConstantNode {
	switch n := node.(type) {
	case *ast.PublicConstantNode:
		return c.checkPublicConstantType(n)
	case *ast.PrivateConstantNode:
		return c.checkPrivateConstantType(n)
	case *ast.ConstantLookupNode:
		return c.constantLookupType(n)
	case *ast.GenericConstantNode:
		c.checkGenericConstantType(n)
		return n
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.checkComplexConstantType(n.Expression)
	default:
		if c.HasLSPData() {
			return nil
		}
		panic(
			fmt.Sprintf("invalid constant type node %T", node),
		)
	}
}

func (c *Checker) getComplexConstantTypeForMacro(node ast.ExpressionNode) types.Type {
	switch n := node.(type) {
	case *ast.PublicConstantNode:
		return c.getSimpleConstantTypeForMacro(n.Value)
	case *ast.PrivateConstantNode:
		return c.getSimpleConstantTypeForMacro(n.Value)
	case *ast.ConstantLookupNode:
		return c.getConstantLookupTypeForMacro(n)
	case *ast.GenericConstantNode:
		return c.getComplexConstantTypeForMacro(n.Constant)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.getComplexConstantTypeForMacro(n.Expression)
	default:
		if c.HasLSPData() {
			return nil
		}
		panic(
			fmt.Sprintf("invalid constant type node %T", node),
		)
	}
}

func (c *Checker) getSimpleConstantTypeForMacro(name string) types.Type {
	for i := range len(c.constantScopes) {
		constScope := c.constantScopes[len(c.constantScopes)-i-1]
		constant, ok := constScope.container.SubtypeString(name)
		if !ok {
			continue
		}

		if types.IsNoValue(constant.Type) || types.IsConstantPlaceholder(constant.Type) {
			return nil
		}

		return constant.Type
	}

	return nil
}

func (c *Checker) addTypeArgumentCountError(name string, reqParamCount, paramCount, argCount int, location *position.Location) {
	if reqParamCount != paramCount {
		c.addFailure(
			fmt.Sprintf("`%s` requires %d...%d type argument(s), got: %d", name, reqParamCount, paramCount, argCount),
			location,
		)
	} else {
		c.addFailure(
			fmt.Sprintf("`%s` requires %d type argument(s), got: %d", name, paramCount, argCount),
			location,
		)
	}
}

func (c *Checker) checkGenericConstantType(node *ast.GenericConstantNode) (ast.TypeNode, string) {
	constantType, fullName := c.resolveConstantType(node.Constant)
	if constantType == nil {
		node.SetType(types.Untyped{})
		return node, fullName
	}

	switch t := constantType.(type) {
	case *types.GenericNamedType:
		typeArgumentMap, ok := c.checkTypeArguments(
			constantType,
			node.TypeArguments,
			t.TypeParameters,
			node.Constant.Location(),
		)
		if !ok {
			node.SetType(types.Untyped{})
			return node, fullName
		}

		node.SetType(c.replaceTypeParameters(t.Type, typeArgumentMap.ArgumentMap, false))
		return node, fullName
	case *types.Class:
		typeArgumentMap, ok := c.checkTypeArguments(
			constantType,
			node.TypeArguments,
			t.TypeParameters(),
			node.Constant.Location(),
		)
		if !ok {
			node.SetType(types.Untyped{})
			return node, fullName
		}

		generic := types.NewGeneric(t, typeArgumentMap)
		node.SetType(generic)
		return node, fullName
	case *types.Mixin:
		typeArgumentMap, ok := c.checkTypeArguments(
			constantType,
			node.TypeArguments,
			t.TypeParameters(),
			node.Constant.Location(),
		)
		if !ok {
			node.SetType(types.Untyped{})
			return node, fullName
		}

		generic := types.NewGeneric(t, typeArgumentMap)
		node.SetType(generic)
		return node, fullName
	case *types.Interface:
		typeArgumentMap, ok := c.checkTypeArguments(
			constantType,
			node.TypeArguments,
			t.TypeParameters(),
			node.Constant.Location(),
		)
		if !ok {
			node.SetType(types.Untyped{})
			return node, fullName
		}

		generic := types.NewGeneric(t, typeArgumentMap)
		node.SetType(generic)
		return node, fullName
	case types.Untyped:
		node.SetType(types.Untyped{})
		return node, fullName
	default:
		c.addFailure(
			fmt.Sprintf("type `%s` is not generic", types.InspectWithColor(constantType)),
			node.Constant.Location(),
		)
		node.SetType(types.Untyped{})
		return node, fullName
	}
}

func (c *Checker) resolveGenericType(typ types.Type, location *position.Location) types.Type {
	switch t := typ.(type) {
	case *types.GenericNamedType:
		typeArgumentMap, ok := c.checkTypeArguments(
			typ,
			nil,
			t.TypeParameters,
			location,
		)
		if !ok {
			return types.Untyped{}
		}

		return c.replaceTypeParameters(t.Type, typeArgumentMap.ArgumentMap, false)
	case *types.Class:
		if !t.IsGeneric() {
			return typ
		}
		typeArgumentMap, ok := c.checkTypeArguments(
			typ,
			nil,
			t.TypeParameters(),
			location,
		)
		if !ok {
			return types.Untyped{}
		}

		return types.NewGeneric(t, typeArgumentMap)
	case *types.Mixin:
		if !t.IsGeneric() {
			return typ
		}
		typeArgumentMap, ok := c.checkTypeArguments(
			typ,
			nil,
			t.TypeParameters(),
			location,
		)
		if !ok {
			return types.Untyped{}
		}

		return types.NewGeneric(t, typeArgumentMap)
	case *types.Interface:
		if !t.IsGeneric() {
			return typ
		}
		typeArgumentMap, ok := c.checkTypeArguments(
			typ,
			nil,
			t.TypeParameters(),
			location,
		)
		if !ok {
			return types.Untyped{}
		}

		return types.NewGeneric(t, typeArgumentMap)
	case nil:
		return types.Untyped{}
	default:
		return typ
	}
}

func (c *Checker) checkSimpleConstantType(name string, location *position.Location) types.Type {
	constant, _ := c.resolveType(name, location)
	if constant == nil {
		return types.Untyped{}
	}

	constant.AddUseFile(location.FilePath)
	if c.LSPData != nil {
		c.LSPData.AddUse(name, location)
		c.addIdentifierInstance(constant, location)
	}
	return c.resolveGenericType(constant.Type, location)
}

func (c *Checker) checkPublicConstantType(node *ast.PublicConstantNode) *ast.PublicConstantNode {
	typ := c.checkSimpleConstantType(node.Value, node.Location())
	node.SetType(typ)
	return node
}

func (c *Checker) checkPrivateConstantType(node *ast.PrivateConstantNode) *ast.PrivateConstantNode {
	typ := c.checkSimpleConstantType(node.Value, node.Location())
	node.SetType(typ)
	return node
}

func (c *Checker) checkTypeNode(node ast.TypeNode) ast.TypeNode {
	if node.SkipTypechecking() {
		return node
	}
	switch n := node.(type) {
	case *ast.PublicConstantNode:
		c.checkPublicConstantType(n)
		return n
	case *ast.PrivateConstantNode:
		c.checkPrivateConstantType(n)
		return n
	case *ast.UnaryTypeNode:
		return c.checkUnaryTypeNode(n)
	case *ast.ExactTypeNode:
		return c.checkExactTypeNode(n)
	case *ast.GenericConstantNode:
		typeNode, _ := c.checkGenericConstantType(n)
		return typeNode
	case *ast.ConstantLookupNode:
		return c.constantLookupType(n)
	case *ast.CallableTypeNode:
		return c.checkCallableTypeNode(n)
	case *ast.RawStringLiteralNode:
		n.SetType(types.NewStringLiteral(n.Value))
		return n
	case *ast.DoubleQuotedStringLiteralNode:
		n.SetType(types.NewStringLiteral(n.Value))
		return n
	case *ast.RawCharLiteralNode:
		n.SetType(types.NewCharLiteral(n.Value))
		return n
	case *ast.CharLiteralNode:
		n.SetType(types.NewCharLiteral(n.Value))
		return n
	case *ast.SimpleSymbolLiteralNode:
		n.SetType(types.NewSymbolLiteral(n.Content))
		return n
	case *ast.BinaryTypeNode:
		return c.checkBinaryTypeExpressionNode(n)
	case *ast.IntLiteralNode:
		n.SetType(types.NewIntLiteral(n.Value))
		return n
	case *ast.Int64LiteralNode:
		n.SetType(types.NewInt64Literal(n.Value))
		return n
	case *ast.Int32LiteralNode:
		n.SetType(types.NewInt32Literal(n.Value))
		return n
	case *ast.Int16LiteralNode:
		n.SetType(types.NewInt16Literal(n.Value))
		return n
	case *ast.Int8LiteralNode:
		n.SetType(types.NewInt8Literal(n.Value))
		return n
	case *ast.UInt64LiteralNode:
		n.SetType(types.NewUInt64Literal(n.Value))
		return n
	case *ast.UInt32LiteralNode:
		n.SetType(types.NewUInt32Literal(n.Value))
		return n
	case *ast.UInt16LiteralNode:
		n.SetType(types.NewUInt16Literal(n.Value))
		return n
	case *ast.UInt8LiteralNode:
		n.SetType(types.NewUInt8Literal(n.Value))
		return n
	case *ast.FloatLiteralNode:
		n.SetType(types.NewFloatLiteral(n.Value))
		return n
	case *ast.Float64LiteralNode:
		n.SetType(types.NewFloat64Literal(n.Value))
		return n
	case *ast.Float32LiteralNode:
		n.SetType(types.NewFloat32Literal(n.Value))
		return n
	case *ast.MacroBoundaryNode:
		stmt := n.Body[0].(*ast.TypeStatementNode)

		prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
		c.flags.SetFlag(inExpandedMacroFlag)
		typeNode := c.checkTypeNode(stmt.TypeNode)
		c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)

		stmt.TypeNode = typeNode
		n.SetType(c.TypeOf(typeNode))
		return n
	case *ast.ReceiverlessMacroCallNode:
		return c.checkReceiverlessMacroCallNodeForType(n)
	case *ast.MacroCallNode:
		return c.checkMacroCallNodeForType(n)
	case *ast.ScopedMacroCallNode:
		return c.checkScopedMacroCallNodeForType(n)
	case *ast.SelfLiteralNode:
		switch c.mode {
		case methodMode, initMode, outputPositionTypeMode, inheritanceMode:
			n.SetType(types.Self{})
		default:
			c.addFailure(
				fmt.Sprintf(
					"type `%s` can appear only in method throw types, method return types and method bodies",
					types.InspectWithColor(types.Self{}),
				),
				n.Location(),
			)
			n.SetType(types.Untyped{})
		}
		return n
	case *ast.TrueLiteralNode, *ast.FalseLiteralNode, *ast.VoidTypeNode,
		*ast.NeverTypeNode, *ast.AnyTypeNode, *ast.NilLiteralNode, *ast.BoolLiteralNode:
		return n
	case *ast.NilableTypeNode:
		n.TypeNode = c.checkTypeNode(n.TypeNode)
		typ := c.ToNilable(c.TypeOf(n.TypeNode))
		n.SetType(typ)
		return n
	case *ast.BoxTypeNode:
		n.TypeNode = c.checkTypeNode(n.TypeNode)

		var className symbol.Symbol
		if n.Immutable {
			className = symbol.C_ImmutableBox
		} else {
			className = symbol.C_Box
		}

		typ := types.NewGenericWithTypeArgs(c.Std(className).(*types.Class), c.TypeOf(n.TypeNode))
		n.SetType(typ)
		return n
	case *ast.NotTypeNode:
		n.TypeNode = c.checkTypeNode(n.TypeNode)
		typ := c.NormaliseType(types.NewNot(c.TypeOf(n.TypeNode)))
		n.SetType(typ)
		return n
	case *ast.SingletonTypeNode:
		return c.checkSingletonTypeNode(n)
	case *ast.InstanceOfTypeNode:
		return c.checkInstanceOfTypeNode(n)
	case *ast.UnhygienicNode:
		return c.checkTypeUnhygienicNode(n)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.checkTypeNode(n.Expression.(ast.TypeNode))
	default:
		c.addFailure(
			fmt.Sprintf("invalid type node %T", node),
			node.Location(),
		)
		return n
	}
}

func (c *Checker) checkUnaryTypeNode(node *ast.UnaryTypeNode) ast.TypeNode {
	node.TypeNode = c.checkTypeNode(node.TypeNode)
	var negate bool

	switch node.Op.Type {
	case token.MINUS:
		negate = true
	case token.PLUS:
	default:
		if c.HasLSPData() {
			return node
		}
		panic(fmt.Sprintf("invalid unary type operator: %s", node.Op.Type.Name()))
	}

	typ := c.TypeOf(node.TypeNode)
	switch t := typ.(type) {
	case types.NumericLiteral:
		if negate {
			copy := t.CopyNumeric()
			copy.SetNegative(!copy.IsNegative())
			node.SetType(copy)
		} else {
			node.SetType(typ)
		}
	default:
		c.addFailure(
			fmt.Sprintf(
				"unary operator `%s` cannot be used on type `%s`",
				node.Op.Type.Name(),
				types.InspectWithColor(typ),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
	}

	return node
}

func (c *Checker) checkExactTypeNode(node *ast.ExactTypeNode) ast.TypeNode {
	node.TypeNode = c.checkTypeNode(node.TypeNode)
	argType := c.TypeOf(node.TypeNode)

	var argNamespace types.Namespace
	switch argType := argType.(type) {
	case types.Namespace:
		argNamespace = argType
	default:
		c.addFailure(
			fmt.Sprintf(
				"exact types are only supported on namespaces, got: `%s`",
				types.InspectWithColor(argType),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}

	typ := types.NewExact(argNamespace)
	node.SetType(typ)
	return node
}

func (c *Checker) checkSingletonTypeNode(node *ast.SingletonTypeNode) ast.TypeNode {
	node.TypeNode = c.checkTypeNode(node.TypeNode)
	typ := c.TypeOf(node.TypeNode)
	var singleton *types.SingletonClass
	switch t := typ.(type) {
	case *types.Class:
		singleton = t.Singleton()
	case *types.Mixin:
		singleton = t.Singleton()
	case *types.Interface:
		singleton = t.Singleton()
	case *types.TypeParameter:
		switch t.UpperBound.(type) {
		case *types.Class, *types.Interface, *types.Mixin:
		default:
			c.addFailure(
				fmt.Sprintf("type parameter `%s` must have an upper bound that is a class, mixin or interface to be used with the singleton type", types.InspectWithColor(typ)),
				node.Location(),
			)
			node.SetType(types.Untyped{})
			return node
		}
		singletonOf := types.NewSingletonOf(t)
		node.SetType(singletonOf)
		return node
	case types.Self:
		switch c.selfType.(type) {
		case *types.Class, *types.Mixin:
		default:
			c.addFailure(
				fmt.Sprintf("type `%s` must be a class or mixin to be used with the singleton type", types.InspectWithColor(c.selfType)),
				node.Location(),
			)
			node.SetType(types.Untyped{})
			return node
		}
		singletonOf := types.NewSingletonOf(t)
		node.SetType(singletonOf)
		return node
	case types.Untyped:
		node.SetType(types.Untyped{})
		return node
	}

	if singleton == nil {
		c.addFailure(
			fmt.Sprintf("cannot get singleton class of `%s`", types.InspectWithColor(typ)),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}

	node.SetType(singleton)
	return node
}

func (c *Checker) checkInstanceOfTypeNode(node *ast.InstanceOfTypeNode) ast.TypeNode {
	node.TypeNode = c.checkTypeNode(node.TypeNode)
	typ := c.TypeOf(node.TypeNode)
	var namespace types.Namespace

	switch t := typ.(type) {
	case *types.SingletonClass:
		namespace = t.AttachedObject
	case *types.TypeParameter:
		switch upper := t.UpperBound.(type) {
		case *types.SingletonClass:
		case *types.Class:
			switch upper.Name() {
			case "Std::Class", "Std::Mixin", "Std::Interface":
			default:
				c.addFailure(
					fmt.Sprintf("type parameter `%s` must have an upper bound that is a singleton class to be used with the instance of type", types.InspectWithColor(typ)),
					node.Location(),
				)
				node.SetType(types.Untyped{})
				return node
			}
		default:
			c.addFailure(
				fmt.Sprintf("type parameter `%s` must have an upper bound that is a singleton class to be used with the instance of type", types.InspectWithColor(typ)),
				node.Location(),
			)
			node.SetType(types.Untyped{})
			return node
		}
		instanceOf := types.NewInstanceOf(t)
		node.SetType(instanceOf)
		return node
	case types.Self:
		switch c.selfType.(type) {
		case *types.SingletonClass:
		default:
			c.addFailure(
				fmt.Sprintf("type `%s` must be a singleton class to be used with the instance of type", types.InspectWithColor(c.selfType)),
				node.Location(),
			)
			node.SetType(types.Untyped{})
			return node
		}
		instanceOf := types.NewInstanceOf(t)
		node.SetType(instanceOf)
		return node
	case types.Untyped:
		node.SetType(types.Untyped{})
		return node
	}

	if namespace == nil {
		c.addFailure(
			fmt.Sprintf("cannot get instance of `%s`", types.InspectWithColor(typ)),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return node
	}

	node.SetType(namespace)
	return node
}

func (c *Checker) checkBinaryTypeExpressionNode(node *ast.BinaryTypeNode) ast.TypeNode {
	switch node.Op.Type {
	case token.OR:
		return c.constructUnionType(node)
	case token.AND:
		return c.constructIntersectionType(node)
	case token.SLASH:
		node.Left = c.checkTypeNode(node.Left)
		node.Right = c.checkTypeNode(node.Right)
		typ := c.differenceType(c.TypeOf(node.Left), c.TypeOf(node.Right))
		node.SetType(typ)
		return node
	default:
		if c.HasLSPData() {
			return node
		}
		panic("invalid binary type expression operator")
	}
}

func (c *Checker) checkCallableTypeNode(node *ast.CallableTypeNode) ast.TypeNode {
	callable := types.NewCallable(nil, node.IsClosure)
	method, mod := c.declareMethod(
		callable,
		"",
		false,
		false,
		false,
		false,
		false,
		false,
		node.IsPure,
		symbol.L_call,
		nil,
		node.Parameters,
		node.ReturnType,
		node.ThrowType,
		node.Location(),
	)
	if mod != nil {
		c.popConstScope(node.Span().EndPos)
	}
	callable.Body = method
	node.SetType(callable)
	return node
}

func (c *Checker) addUninitialisedLocalError(name string, loc *position.Location) {
	c.addFailure(
		fmt.Sprintf("cannot access uninitialised local `%s`", name),
		loc,
	)
}

func (c *Checker) checkIdentifier(value string, loc *position.Location) (*Local, types.Type) {
	local, _ := c.resolveLocal(value, loc)
	if local == nil {
		return nil, types.Untyped{}
	}

	local.AppendUse(loc)
	c.addIdentifierInstance(local, loc)
	if !local.initialised {
		c.addUninitialisedLocalError(value, loc)
	}
	return local, local.typ
}

func (c *Checker) checkPublicIdentifierNode(node *ast.PublicIdentifierNode) *ast.PublicIdentifierNode {
	_, typ := c.checkIdentifier(node.Value, node.Location())
	node.SetType(typ)
	return node
}

func (c *Checker) checkPrivateIdentifierNode(node *ast.PrivateIdentifierNode) *ast.PrivateIdentifierNode {
	_, typ := c.checkIdentifier(node.Value, node.Location())
	node.SetType(typ)
	return node
}

func (c *Checker) checkInstanceVariable(name string, location *position.Location) *types.InstanceVariable {
	ivar, container := c.getInstanceVariable(symbol.ToSymbol(name))
	self, ok := c.selfType.(types.Namespace)
	if !ok || self.IsPrimitive() {
		c.addFailure(
			"cannot use instance variables in this context",
			location,
		)
	}

	if ivar == nil {
		c.addFailure(
			fmt.Sprintf(
				"undefined instance variable `%s` in type `%s`",
				types.InspectInstanceVariableWithColor(name),
				types.InspectWithColor(container),
			),
			location,
		)
		return nil
	}

	c.addUseLocationToInstanceVariable(ivar, container, location)
	return ivar
}

func (c *Checker) checkInstanceVariableNode(node *ast.PublicInstanceVariableNode) {
	c.checkNonNilableInstanceVariablesForSelf(node.Location())
	ivar := c.checkInstanceVariable(node.Value, node.Location())
	if ivar == nil {
		node.SetType(types.Untyped{})
	} else {
		node.SetType(ivar.Type)
	}
}

func (c *Checker) declareInstanceVariableForAttribute(name symbol.Symbol, typ types.Type, onlyGetter bool, location *position.Location) {
	methodNamespace := c.currentMethodScope().container
	currentIvar, ivarNamespace := c.getInstanceVariableIn(name, methodNamespace)

	switch c.mode {
	case mixinMode, classMode, moduleMode, singletonMode:
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot declare instance variable `%s` in this context",
				types.InspectInstanceVariableWithColor(name.String()),
			),
			location,
		)
		return
	}

	var isImmutable bool
	if class, ok := methodNamespace.(*types.Class); ok && class.IsImmutable() {
		isImmutable = true
	}

	if isImmutable && !onlyGetter {
		c.addInstanceVariableInImmutableClassError(name.String(), ivarNamespace, location)
	}

	if currentIvar != nil {
		if !c.isTheSameType(typ, currentIvar.Type, location) {
			c.addFailure(
				fmt.Sprintf(
					"cannot redeclare instance variable `%s` with a different type, is `%s`, should be `%s`, previous definition found in `%s`",
					types.InspectInstanceVariableWithColor(name.String()),
					types.InspectWithColor(typ),
					types.InspectWithColor(currentIvar.Type),
					types.InspectWithColor(ivarNamespace),
				),
				location,
			)
		}
	} else {
		c.declareInstanceVariable(name, typ, "", isImmutable, location, location)
	}
}

func (c *Checker) hoistGetterDeclaration(node *ast.GetterDeclarationNode) {
	c.registerSignatureCheck(node)
}

func (c *Checker) checkSignatureOfGetterDeclaration(node *ast.GetterDeclarationNode) {
	node.SetType(types.Untyped{})
	for _, entry := range node.Entries {
		attribute, ok := entry.(*ast.AttributeParameterNode)
		if !ok {
			continue
		}

		c.declareMethodForGetter(attribute, node.DocComment(), node.IsPure())
		c.declareInstanceVariableForAttribute(symbol.ToSymbol(c.identifierToName(attribute.Name)), c.TypeOf(attribute.TypeNode), true, attribute.Location())
	}
}

func (c *Checker) hoistSetterDeclaration(node *ast.SetterDeclarationNode) {
	c.registerSignatureCheck(node)
}

func (c *Checker) checkSignatureOfSetterDeclaration(node *ast.SetterDeclarationNode) {
	node.SetType(types.Untyped{})
	for _, entry := range node.Entries {
		attribute, ok := entry.(*ast.AttributeParameterNode)
		if !ok {
			continue
		}

		c.declareMethodForSetter(attribute, node.DocComment())
		c.declareInstanceVariableForAttribute(symbol.ToSymbol(c.identifierToName(attribute.Name)), c.TypeOf(attribute.TypeNode), false, attribute.Location())
	}
}

func (c *Checker) hoistAttrDeclaration(node *ast.AttrDeclarationNode) {
	c.registerSignatureCheck(node)
}

func (c *Checker) checkSignatureOfAttrDeclaration(node *ast.AttrDeclarationNode) {
	node.SetType(types.Untyped{})
	for _, entry := range node.Entries {
		attribute, ok := entry.(*ast.AttributeParameterNode)
		if !ok {
			continue
		}

		c.declareMethodForSetter(attribute, node.DocComment())
		c.declareMethodForGetter(attribute, node.DocComment(), node.IsPure())
		c.declareInstanceVariableForAttribute(symbol.ToSymbol(c.identifierToName(attribute.Name)), c.TypeOf(attribute.TypeNode), false, attribute.Location())
	}
}

func (c *Checker) hoistInstanceVariableDeclaration(node *ast.InstanceVariableDeclarationNode) {
	c.registerSignatureCheck(node)
}

func (c *Checker) hoistInstanceValueDeclaration(node *ast.InstanceValueDeclarationNode) {
	c.registerSignatureCheck(node)
}

func (c *Checker) addRedeclareInstanceVariableAsValueError(name string, namespace types.Namespace, loc *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"cannot redeclare instance variable `%s` as an instance value, previous definition found in `%s`",
			types.InspectInstanceVariableWithColor(name),
			types.InspectWithColor(namespace),
		),
		loc,
	)
}

func (c *Checker) addRedeclareInstanceValueAsVariableError(name string, namespace types.Namespace, loc *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"cannot redeclare instance value `%s` as an instance variable, previous definition found in `%s`",
			types.InspectInstanceVariableWithColor(name),
			types.InspectWithColor(namespace),
		),
		loc,
	)
}

func (c *Checker) checkSignatureOfInstanceVariableDeclaration(node *ast.InstanceVariableDeclarationNode) {
	methodNamespace := c.currentMethodScope().container
	name := c.instanceVariableToName(node.Name)
	ivar, ivarNamespace := c.getInstanceVariableIn(symbol.ToSymbol(name), methodNamespace)
	var declaredType types.Type

	if node.TypeNode == nil {
		c.addFailure(
			fmt.Sprintf(
				"cannot declare instance variable `%s` without a type",
				types.InspectInstanceVariableWithColor(name),
			),
			node.Location(),
		)

		declaredType = types.Untyped{}
	} else {
		prevMode := c.mode
		c.mode = instanceVariableMode

		declaredTypeNode := c.checkTypeNode(node.TypeNode)

		c.mode = prevMode

		declaredType = c.TypeOf(declaredTypeNode)
		node.TypeNode = declaredTypeNode
		if ivar != nil {
			c.addIdentifierInstance(ivar, node.Name.Location())

			if ivar.SingleAssignment != false {
				c.addRedeclareInstanceValueAsVariableError(name, ivarNamespace, node.Location())
				node.SetType(types.Untyped{})
				return
			}

			if !c.isTheSameType(ivar.Type, declaredType, nil) {
				c.addFailure(
					fmt.Sprintf(
						"cannot redeclare instance variable `%s` with a different type, is `%s`, should be `%s`, previous definition found in `%s`",
						types.InspectInstanceVariableWithColor(name),
						types.InspectWithColor(declaredType),
						types.InspectWithColor(ivar.Type),
						types.InspectWithColor(ivarNamespace),
					),
					node.Location(),
				)
				node.SetType(types.Untyped{})
				return
			}
		}
	}

	switch c.mode {
	case mixinMode, classMode:
	case moduleMode, singletonMode:
		if !c.IsNilable(declaredType) {
			c.addFailure(
				fmt.Sprintf(
					"instance variable `%s` must be declared as nilable",
					types.InspectInstanceVariableWithColor(name),
				),
				node.Location(),
			)
		}
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot declare instance variable `%s` in this context",
				types.InspectInstanceVariableWithColor(name),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return
	}
	node.SetType(declaredType)
	ivar = c.declareInstanceVariable(symbol.ToSymbol(name), declaredType, node.DocComment(), false, node.Location(), node.Location())
	c.addIdentifierInstance(ivar, node.Name.Location())
}

func (c *Checker) checkSignatureOfInstanceValueDeclaration(node *ast.InstanceValueDeclarationNode) {
	methodNamespace := c.currentMethodScope().container
	name := c.instanceVariableToName(node.Name)
	ivar, ivarNamespace := c.getInstanceVariableIn(symbol.ToSymbol(name), methodNamespace)
	var declaredType types.Type

	if node.TypeNode == nil {
		c.addFailure(
			fmt.Sprintf(
				"cannot declare instance value `%s` without a type",
				types.InspectInstanceVariableWithColor(name),
			),
			node.Location(),
		)

		declaredType = types.Untyped{}
	} else {
		prevMode := c.mode
		c.mode = instanceVariableMode

		declaredTypeNode := c.checkTypeNode(node.TypeNode)

		c.mode = prevMode

		declaredType = c.TypeOf(declaredTypeNode)
		node.TypeNode = declaredTypeNode
		if ivar != nil {
			c.addIdentifierInstance(ivar, node.Name.Location())

			if ivar.SingleAssignment != true {
				c.addRedeclareInstanceVariableAsValueError(name, ivarNamespace, node.Location())
				node.SetType(types.Untyped{})
				return
			}

			if !c.isTheSameType(ivar.Type, declaredType, nil) {
				c.addFailure(
					fmt.Sprintf(
						"cannot redeclare instance variable `%s` with a different type, is `%s`, should be `%s`, previous definition found in `%s`",
						types.InspectInstanceVariableWithColor(name),
						types.InspectWithColor(declaredType),
						types.InspectWithColor(ivar.Type),
						types.InspectWithColor(ivarNamespace),
					),
					node.Location(),
				)
				node.SetType(types.Untyped{})
				return
			}
		}
	}

	switch c.mode {
	case mixinMode, classMode:
	case moduleMode, singletonMode:
		if !c.IsNilable(declaredType) {
			c.addFailure(
				fmt.Sprintf(
					"instance value `%s` must be declared as nilable",
					types.InspectInstanceVariableWithColor(name),
				),
				node.Location(),
			)
		}
	default:
		c.addFailure(
			fmt.Sprintf(
				"cannot declare instance value `%s` in this context",
				types.InspectInstanceVariableWithColor(name),
			),
			node.Location(),
		)
		node.SetType(types.Untyped{})
		return
	}

	node.SetType(declaredType)
	ivar = c.declareInstanceVariable(symbol.ToSymbol(name), declaredType, node.DocComment(), true, node.Location(), node.Location())
	c.addIdentifierInstance(ivar, node.Name.Location())
}

func (c *Checker) checkLocalDeclaration(
	docComment string,
	name string,
	initialiser ast.ExpressionNode,
	typeNode ast.TypeNode,
	identLocation *position.Location,
	location *position.Location,
	singleAssignment bool,
) (
	_init ast.ExpressionNode,
	_typeNode ast.TypeNode,
	typ types.Type,
) {
	nameSym := symbol.ToSymbol(name)
	if variable := c.getLocal(name); variable != nil {
		variable.AppendUse(identLocation)
		c.addIdentifierInstance(variable, identLocation)
		c.addFailure(
			fmt.Sprintf("cannot redeclare local `%s`", name),
			location,
		)
	}
	if initialiser == nil {
		if singleAssignment {
			c.addFailure(
				fmt.Sprintf("a value must be initialised on declaration `%s`", name),
				location,
			)
		}
		if typeNode == nil {
			c.addFailure(
				fmt.Sprintf("cannot declare a local without a type `%s`", name),
				location,
			)
			local := newLocal(
				docComment,
				nameSym,
				types.Untyped{},
				false,
				singleAssignment,
				identLocation,
			)
			c.addLocal(
				nameSym,
				local,
			)
			c.addIdentifierInstance(local, identLocation)
			return initialiser, typeNode, types.Untyped{}
		}

		// without an initialiser but with a type
		declaredTypeNode := c.checkTypeNode(typeNode)
		declaredType := c.TypeOf(declaredTypeNode)
		local := newLocal(
			docComment,
			nameSym,
			declaredType,
			false,
			singleAssignment,
			identLocation,
		)
		c.addLocal(
			nameSym,
			local,
		)
		c.addIdentifierInstance(local, identLocation)
		return initialiser, declaredTypeNode, types.Void{}
	}

	// with an initialiser
	if typeNode == nil {
		// without a type, inference

		initClosure, initIsClosure := initialiser.(*ast.ClosureLiteralNode)
		if initIsClosure && !initClosure.Lambda {
			init := c.checkClosureLiteralNodeInVariableDeclaration(
				docComment,
				initClosure,
				name,
				identLocation,
			)
			actualType := c.typeOfGuardVoid(init)
			if !singleAssignment {
				actualType = c.ToNonLiteral(actualType, false)
			}
			return init, nil, actualType
		}

		init := c.checkExpression(initialiser)
		actualType := c.typeOfGuardVoid(init)
		if !singleAssignment {
			actualType = c.ToNonLiteral(actualType, false)
		}
		local := newLocal(
			docComment,
			nameSym,
			actualType,
			true,
			singleAssignment,
			identLocation,
		)
		c.addLocal(nameSym, local)
		c.addIdentifierInstance(local, identLocation)
		return init, nil, actualType
	}

	// with a type and an initializer

	declaredTypeNode := c.checkTypeNode(typeNode)
	declaredType := c.TypeOf(declaredTypeNode)

	local := newLocal(
		docComment,
		nameSym,
		declaredType,
		true,
		singleAssignment,
		identLocation,
	)
	c.addIdentifierInstance(local, identLocation)

	var earlierInitialisation bool
	// if the value assigned is a closure literal
	// initialise the local earlier to allow recursive closures
	switch init := initialiser.(type) {
	case *ast.ClosureLiteralNode:
		if !init.Lambda {
			earlierInitialisation = true
			c.addLocal(nameSym, local)
		}
	}

	init := c.checkExpressionWithType(initialiser, declaredType, false)
	actualType := c.typeOfGuardVoid(init)
	if !earlierInitialisation {
		c.addLocal(nameSym, local)
	}
	c.checkCanAssign(actualType, declaredType, init.Location())

	return init, declaredTypeNode, actualType
}

func (c *Checker) checkVariablePatternDeclarationNode(node *ast.VariablePatternDeclarationNode) *ast.VariablePatternDeclarationNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	node.Initialiser = c.checkExpression(node.Initialiser)
	initType := c.typeOfGuardVoid(node.Initialiser)

	node.Pattern, _ = c.checkPattern(node.Pattern, initType)
	return node
}

func (c *Checker) checkValuePatternDeclarationNode(node *ast.ValuePatternDeclarationNode) *ast.ValuePatternDeclarationNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	node.Initialiser = c.checkExpression(node.Initialiser)
	initType := c.typeOfGuardVoid(node.Initialiser)

	prevMode := c.mode
	c.mode = valuePatternMode
	node.Pattern, _ = c.checkPattern(node.Pattern, initType)
	c.mode = prevMode
	return node
}

func (c *Checker) checkSwitchExpressionNode(node *ast.SwitchExpressionNode, tailPosition bool) *ast.SwitchExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	node.Value = c.checkExpression(node.Value)
	valueType := c.typeOfGuardVoid(node.Value)

	hasElse := len(node.ElseBody) > 0

	var returnTypes []types.Type
	for _, caseNode := range node.Cases {
		c.pushConditionalLocalEnv(true, caseNode.Span())
		caseNode.Pattern, _ = c.checkPattern(caseNode.Pattern, valueType)
		patternType := c.TypeOf(caseNode.Pattern)
		narrowType := c.narrowToType(node.Value, patternType)
		caseNode.SetType(narrowType)

		caseType, _ := c.checkStatements(&caseNode.Body, tailPosition)
		returnTypes = append(returnTypes, caseType)
		c.popLocalEnv()
	}

	if hasElse {
		c.pushConditionalLocalEnv(true, position.JoinSpanOfCollection(node.ElseBody))
		c.narrowToType(node.Value, types.Any{})
		elseType, _ := c.checkStatements(&node.ElseBody, tailPosition)
		returnTypes = append(returnTypes, elseType)
		c.popLocalEnv()
	} else {
		returnTypes = append(returnTypes, types.Nil{})
	}

	c.initialiseConditionalLocals()

	returnType := c.NewNormalisedUnion(returnTypes...)
	node.SetType(returnType)
	return node
}

func (c *Checker) checkSelectExpressionNode(node *ast.SelectExpressionNode, tailPosition bool) *ast.SelectExpressionNode {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return node
	}

	hasElse := len(node.ElseBody) > 0

	var returnTypes []types.Type
	for _, caseNode := range node.Cases {
		c.pushConditionalLocalEnv(true, caseNode.Span())
		caseNode.Expression = c.checkSelectCaseExpressionNode(caseNode.Expression)
		caseType, _ := c.checkStatements(&caseNode.Body, tailPosition)
		returnTypes = append(returnTypes, caseType)
		c.popLocalEnv()
	}

	if hasElse {
		c.pushConditionalLocalEnv(true, position.JoinSpanOfCollection(node.ElseBody))
		elseType, _ := c.checkStatements(&node.ElseBody, tailPosition)
		returnTypes = append(returnTypes, elseType)
		c.popLocalEnv()
	}

	c.initialiseConditionalLocals()

	returnType := c.NewNormalisedUnion(returnTypes...)
	node.SetType(returnType)
	return node
}

func (c *Checker) checkSelectCaseExpressionNode(node ast.ExpressionNode) ast.ExpressionNode {
	switch node := node.(type) {
	case *ast.UnaryExpressionNode:
		return c.checkSelectUnaryExpressionNode(node)
	case *ast.AssignmentExpressionNode:
		return c.checkSelectAssignmentExpressionNode(node)
	case *ast.VariableDeclarationNode:
		return c.checkSelectVariableDeclarationNode(node)
	case *ast.ValueDeclarationNode:
		return c.checkSelectValueDeclarationNode(node)
	case *ast.ValuePatternDeclarationNode:
		return c.checkSelectValuePatternDeclarationNode(node)
	case *ast.VariablePatternDeclarationNode:
		return c.checkSelectVariablePatternDeclarationNode(node)
	case *ast.BinaryExpressionNode:
		return c.checkSelectBinaryExpressionNode(node)
	case *ast.MacroArgumentNode:
		return c.checkSelectCaseExpressionNode(node.Expression)
	default:
		c.addFailure(
			fmt.Sprintf(
				"invalid expression in select case, expected a channel push or channel pop, got: %T",
				node,
			),
			node.Location(),
		)
		return c.checkExpression(node)
	}
}

func (c *Checker) checkSelectVariablePatternDeclarationNode(node *ast.VariablePatternDeclarationNode) ast.ExpressionNode {
	if node.Initialiser == nil {
		c.addFailure(
			"variable pattern declaration in select case must be initialised to a channel pop eg. `<<ch`",
			node.Location(),
		)
		return c.checkVariablePatternDeclarationNode(node)
	}

	node.Initialiser = c.checkSelectAssignmentRightNode(node.Initialiser)
	return c.checkVariablePatternDeclarationNode(node)
}

func (c *Checker) checkSelectValuePatternDeclarationNode(node *ast.ValuePatternDeclarationNode) ast.ExpressionNode {
	if node.Initialiser == nil {
		c.addFailure(
			"value pattern declaration in select case must be initialised to a channel pop eg. `<<ch`",
			node.Location(),
		)
		return c.checkValuePatternDeclarationNode(node)
	}

	node.Initialiser = c.checkSelectAssignmentRightNode(node.Initialiser)
	return c.checkValuePatternDeclarationNode(node)
}

func (c *Checker) checkSelectVariableDeclarationNode(node *ast.VariableDeclarationNode) ast.ExpressionNode {
	if node.Initialiser == nil {
		c.addFailure(
			"variable declaration in select case must be initialised to a channel pop eg. `<<ch`",
			node.Location(),
		)
		c.checkVariableDeclarationNode(node)
		return node
	}

	node.Initialiser = c.checkSelectAssignmentRightNode(node.Initialiser)
	c.checkVariableDeclarationNode(node)
	return node
}

func (c *Checker) checkSelectValueDeclarationNode(node *ast.ValueDeclarationNode) ast.ExpressionNode {
	if node.Initialiser == nil {
		c.addFailure(
			"value declaration in select case must be initialised to a channel pop eg. `<<ch`",
			node.Location(),
		)
		c.checkValueDeclarationNode(node)
		return node
	}

	node.Initialiser = c.checkSelectAssignmentRightNode(node.Initialiser)
	c.checkValueDeclarationNode(node)
	return node
}

func (c *Checker) checkSelectAssignmentExpressionNode(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	switch node.Op.Type {
	case token.EQUAL_OP:
		return c.checkSelectLocalAssignment(node)
	case token.COLON_EQUAL:
		return c.checkSelectShortVariableDeclaration(node)
	default:
		c.addFailure(
			fmt.Sprintf(
				"invalid assignment operator in select case, expected `=` or `:=`, got: %s",
				node.Op.String(),
			),
			node.Location(),
		)
		return c.checkAssignmentExpressionNode(node)
	}
}

func (c *Checker) checkSelectLocalAssignment(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	node.Right = c.checkSelectAssignmentRightNode(node.Right)
	left := node.Left

leftSwitch:
	switch l := left.(type) {
	case *ast.PublicIdentifierNode, *ast.PrivateIdentifierNode:
	case *ast.MacroArgumentNode:
		left = l.Expression
		goto leftSwitch
	default:
		c.addFailure(
			fmt.Sprintf(
				"invalid assignment target in select case, expected a local variable/value, got: %T",
				left,
			),
			left.Location(),
		)
	}

	return c.checkAssignment(node)
}

func (c *Checker) checkSelectShortVariableDeclaration(node *ast.AssignmentExpressionNode) ast.ExpressionNode {
	node.Right = c.checkSelectAssignmentRightNode(node.Right)
	left := node.Left

leftSwitch:
	switch l := left.(type) {
	case *ast.PublicIdentifierNode, *ast.PrivateIdentifierNode:
	case *ast.MacroArgumentNode:
		left = l.Expression
		goto leftSwitch
	default:
		c.addFailure(
			fmt.Sprintf(
				"invalid assignment target in select case, expected a local variable/value, got: %T",
				left,
			),
			left.Location(),
		)
	}

	return c.checkShortVariableDeclaration(node)
}

func (c *Checker) checkSelectAssignmentRightNode(node ast.ExpressionNode) ast.ExpressionNode {
	switch node := node.(type) {
	case *ast.UnaryExpressionNode:
		return c.checkSelectUnaryExpressionNode(node)
	default:
		c.addFailure(
			fmt.Sprintf(
				"invalid expression in select case assignment, expected a channel pop eg. `<<ch`, got: %T",
				node,
			),
			node.Location(),
		)
		return c.checkExpression(node)
	}
}

func (c *Checker) checkSelectUnaryExpressionNode(node *ast.UnaryExpressionNode) ast.ExpressionNode {
	if node.Op.Type != token.LBITSHIFT {
		c.addFailure(
			fmt.Sprintf(
				"invalid unary expression in select case, expected a channel pop `<<`, got: %s",
				node.Op.String(),
			),
			node.Location(),
		)
		return c.checkUnaryExpression(node)
	}

	node.Right = c.checkExpression(node.Right)
	rightType := c.TypeOf(node.Right)

	channelType := c.NewNormalisedUnion(
		c.Std(symbol.C_Channel),
		c.Std(symbol.C_ReadChannel),
	)
	if !c.isSubtype(rightType, channelType, node.Right.Location()) {
		c.addFailure(
			fmt.Sprintf(
				"invalid pop target in select case, expected a readable channel, got: `%s`",
				types.Inspect(rightType),
			),
			node.Location(),
		)
	}

	resultClass := c.runtimeEnv.NamesToNamespace(symbol.C_Std, symbol.C_Result)
	closedErrorClass := c.runtimeEnv.NamesToNamespace(symbol.C_Std, symbol.C_Channel, symbol.ToSymbol("ClosedError"))
	channelVal := rightType.(*types.Generic).Get(0).Type

	typ := types.NewGenericWithTypeArgs(resultClass, channelVal, closedErrorClass)
	node.SetType(typ)

	return node
}

func (c *Checker) checkSelectBinaryExpressionNode(node *ast.BinaryExpressionNode) ast.ExpressionNode {
	if node.Op.Type != token.LBITSHIFT {
		c.addFailure(
			fmt.Sprintf(
				"invalid binary expression in select case, expected a channel push `<<`, got: %s",
				node.Op.String(),
			),
			node.Location(),
		)
		return c.checkBinaryExpression(node)
	}

	originalMethodName := symbol.ToSymbol(node.Op.FetchValue())
	_, left, args, typ := c.checkSimpleMethodCall(
		node.Left,
		token.DOT,
		originalMethodName,
		nil,
		[]ast.ExpressionNode{node.Right},
		nil,
		node.Op.Location(),
	)
	leftType := c.TypeOf(left)

	channelType := c.NewNormalisedUnion(
		c.Std(symbol.C_Channel),
		c.Std(symbol.C_WriteChannel),
	)
	if !c.isSubtype(leftType, channelType, left.Location()) {
		c.addFailure(
			fmt.Sprintf(
				"invalid push target in select case, expected a writable channel, got: `%s`",
				types.Inspect(leftType),
			),
			node.Location(),
		)
	}

	node.Left = left
	node.Right = args[0]
	node.SetType(typ)
	return node
}

func (c *Checker) findGenericNamespaceParent(namespace types.Namespace, targetParent types.Namespace) *types.Generic {
	for parent := range types.Parents(namespace) {
		switch p := parent.(type) {
		case *types.Generic:
			if c.IsTheSameNamespace(p.Namespace, targetParent) {
				return p
			}
		case *types.Class:
			if p == targetParent {
				return nil
			}
		case *types.Mixin:
			if p == targetParent {
				return nil
			}
		}
	}

	return nil
}

// Combine two TypeArguments by creating union types of their elements.
// Mutates `base` and its type arguments.
func (c *Checker) combineTypeArguments(base, other *types.TypeArguments) {
	for key, baseVal := range base.ArgumentMap {
		otherVal := other.ArgumentMap[key]
		baseVal.Type = c.NewNormalisedUnion(baseVal.Type, otherVal.Type)
	}
}

func (c *Checker) _extractTypeArguments(extractedNamespace types.Type, namespace types.Namespace) *types.TypeArguments {
	switch l := extractedNamespace.(type) {
	case *types.Generic:
		genericParent := c.findGenericNamespaceParent(l, namespace)
		if genericParent == nil {
			return nil
		}
		return genericParent.TypeArguments
	case *types.Class:
		genericParent := c.findGenericNamespaceParent(l, namespace)
		if genericParent == nil {
			return nil
		}
		return genericParent.TypeArguments
	case *types.Mixin:
		genericParent := c.findGenericNamespaceParent(l, namespace)
		if genericParent == nil {
			return nil
		}
		return genericParent.TypeArguments
	case *types.Union:
		var result *types.TypeArguments
		for _, element := range l.Elements {
			typeArgs := c._extractTypeArguments(element, namespace)
			if typeArgs == nil {
				continue
			}

			if result == nil {
				result = typeArgs.DeepCopy()
				continue
			}

			c.combineTypeArguments(result, typeArgs)
		}
		return result
	}

	return nil
}

func (c *Checker) extractTypeArgumentsFromType(namespace types.Namespace, ofAny *types.Generic, typ types.Type) (extractedNamespace types.Type, typeArgs *types.TypeArguments) {
	extractedNamespace = c.NewNormalisedIntersection(typ, ofAny)
	typeArgs = c._extractTypeArguments(extractedNamespace, namespace)
	return extractedNamespace, typeArgs
}

func (c *Checker) _extractRecordElement(extractedRecord types.Type, recordMixin *types.Mixin, recordOfAny *types.Generic) (key types.Type, value types.Type) {
	switch l := extractedRecord.(type) {
	case *types.Generic:
		if l.TypeArguments.Len() != 2 {
			break
		}

		patternKeyType := l.Get(0).Type
		patternValueType := l.Get(1).Type
		recordOfPatternElement := types.NewGenericWithTypeArgs(recordMixin, patternKeyType, patternValueType)
		if c.isSubtype(l, recordOfPatternElement, nil) {
			return patternKeyType, patternValueType
		}
	case *types.Union:
		newKeys := make([]types.Type, len(l.Elements))
		newValues := make([]types.Type, len(l.Elements))
		for i, element := range l.Elements {
			newKeys[i], newValues[i] = c._extractRecordElement(element, recordMixin, recordOfAny)
		}
		return c.NewNormalisedUnion(newKeys...), c.NewNormalisedUnion(newValues...)
	}

	return types.Any{}, types.Any{}
}

func (c *Checker) extractRecordElementFromType(recordMixin *types.Mixin, recordOfAny *types.Generic, typ types.Type) (extractedRecord, keyType, valueType types.Type) {
	extractedRecord = c.NewNormalisedIntersection(typ, recordOfAny)
	keyType, valueType = c._extractRecordElement(extractedRecord, recordMixin, recordOfAny)
	return extractedRecord, keyType, valueType
}

func (c *Checker) _extractCollectionElement(extractedCollection types.Type, collectionMixin *types.Mixin, collectionOfAny *types.Generic) types.Type {
	switch l := extractedCollection.(type) {
	case *types.Generic:
		if l.TypeArguments.Len() != 1 {
			break
		}

		patternElementType := l.Get(0).Type
		collectionOfPatternElement := types.NewGenericWithTypeArgs(collectionMixin, patternElementType)
		if c.isSubtype(l, collectionOfPatternElement, nil) {
			return patternElementType
		}
	case *types.Union:
		newElements := make([]types.Type, len(l.Elements))
		for i, element := range l.Elements {
			newElements[i] = c._extractCollectionElement(element, collectionMixin, collectionOfAny)
		}
		return c.NewNormalisedUnion(newElements...)
	}

	return types.Any{}
}

func (c *Checker) extractCollectionElementFromType(collectionMixin *types.Mixin, collectionOfAny *types.Generic, typ types.Type) (extractedCollection, elementType types.Type) {
	extractedCollection = c.NewNormalisedIntersection(typ, collectionOfAny)
	return extractedCollection, c._extractCollectionElement(extractedCollection, collectionMixin, collectionOfAny)
}

func (c *Checker) checkVariableDeclarationNode(node *ast.VariableDeclarationNode) {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return
	}

	init, typeNode, typ := c.checkLocalDeclaration(
		node.DocComment(),
		c.identifierToName(node.Name),
		node.Initialiser,
		node.TypeNode,
		node.Name.Location(),
		node.Location(),
		false,
	)
	node.Initialiser = init
	node.TypeNode = typeNode
	node.SetType(typ)
}

func (c *Checker) checkValueDeclarationNode(node *ast.ValueDeclarationNode) {
	if c.isReadonly() {
		node.SetType(types.Untyped{})
		return
	}

	init, typeNode, typ := c.checkLocalDeclaration(
		node.DocComment(),
		c.identifierToName(node.Name),
		node.Initialiser,
		node.TypeNode,
		node.Name.Location(),
		node.Location(),
		true,
	)
	node.Initialiser = init
	node.TypeNode = typeNode
	node.SetType(typ)
}

func extractConstantName(node ast.ExpressionNode) string {
	switch n := node.(type) {
	case *ast.PublicConstantNode:
		return n.Value
	case *ast.PrivateConstantNode:
		return n.Value
	case *ast.ConstantLookupNode:
		return extractConstantName(n.Right)
	case *ast.MacroArgumentNode:
		return extractConstantName(n.Expression)
	default:
		return ""
	}
}

func (c *Checker) declareModule(docComment string, namespace types.Namespace, constantType types.Type, fullConstantName string, constantName symbol.Symbol, location *position.Location) *types.Module {
	if constantType != nil {
		ct, ok := constantType.(*types.SingletonClass)
		if ok {
			constantType = ct.AttachedObject
		}

		switch t := constantType.(type) {
		case *types.Module:
			t.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(t.Name(), docComment, location)
			}
			t.AppendDocComment(docComment)
			return t
		case *types.NamespacePlaceholder:
			module := types.NewModuleWithDetails(
				docComment,
				t.Name(),
				t.Constants(),
				t.Subtypes(),
				t.Methods(),
				c.runtimeEnv,
			)
			module.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(t.Name(), docComment, location)
			}
			t.Namespace = module
			namespace.DefineConstant(docComment, constantName, module, location.FilePath)
			namespace.DefineSubtype(constantName, module)
			return module
		case *types.ConstantPlaceholder:
			module := types.NewModule(
				docComment,
				fullConstantName,
				c.runtimeEnv,
			)
			module.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			c.replaceSimpleNamespacePlaceholder(t, module, module)
			namespace.DefineConstant(docComment, constantName, module, location.FilePath)
			namespace.DefineSubtype(constantName, module)
			return module
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			module := types.NewModule(docComment, fullConstantName, c.runtimeEnv)
			module.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return module
		}
	}

	if namespace == nil {
		module := types.NewModule(docComment, fullConstantName, c.runtimeEnv)
		module.AddDeclarationFile(location.FilePath)
		if c.LSPData != nil {
			c.LSPData.AddDeclaration(fullConstantName, docComment, location)
		}
		return module
	}

	module := namespace.DefineModule(docComment, constantName, c.runtimeEnv, location.FilePath)
	module.AddDeclarationFile(location.FilePath)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(fullConstantName, docComment, location)
	}
	return module
}

func (c *Checker) declareInstanceVariable(name symbol.Symbol, typ types.Type, docComment string, singleAssignment bool, errLoc, loc *position.Location) *types.InstanceVariable {
	container := c.currentConstScope().container

	if !singleAssignment {
		if class, ok := container.(*types.Class); ok && class.IsImmutable() {
			c.addInstanceVariableInImmutableClassError(name.String(), container, errLoc)
		}
	}

	if container.IsPrimitive() {
		c.addFailure(
			fmt.Sprintf(
				"cannot declare instance variable `%s` in a primitive `%s`",
				name.String(),
				types.InspectWithColor(container),
			),
			errLoc,
		)
	}
	ivar := types.NewInstanceVariable(name, typ, docComment, loc.FilePath, singleAssignment)
	container.DefineInstanceVariable(name, ivar)
	return ivar
}

func (c *Checker) addInstanceVariableInImmutableClassError(ivarName string, container types.Namespace, errSpan *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"cannot declare instance variable `%s` in an immutable class `%s`",
			ivarName,
			types.InspectWithColor(container),
		),
		errSpan,
	)
}

func (c *Checker) declareClass(docComment string, abstract, sealed, primitive, noinit, immutable bool, namespace types.Namespace, constantType types.Type, fullConstantName string, constantName symbol.Symbol, location *position.Location) *types.Class {
	if constantType != nil {
		switch ct := constantType.(type) {
		case *types.SingletonClass:
			constantType = ct.AttachedObject
		case *types.ConstantPlaceholder:
			class := types.NewClass(
				docComment,
				abstract,
				sealed,
				primitive,
				noinit,
				immutable,
				fullConstantName,
				nil,
				c.runtimeEnv,
			)
			class.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			classSingleton := class.Singleton()
			c.replaceSimpleNamespacePlaceholder(ct, class, classSingleton)
			namespace.DefineConstant(docComment, constantName, class.Singleton(), location.FilePath)
			namespace.DefineSubtype(constantName, class)
			return class
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			class := types.NewClass(
				docComment,
				abstract,
				sealed,
				primitive,
				noinit,
				immutable,
				fullConstantName,
				nil,
				c.runtimeEnv,
			)
			class.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return class
		}

		switch t := constantType.(type) {
		case *types.Class:
			if abstract != t.IsAbstract() || sealed != t.IsSealed() || primitive != t.IsPrimitive() || noinit != t.IsNoInit() || immutable != t.IsImmutable() {
				c.addFailure(
					fmt.Sprintf(
						"cannot redeclare class `%s` with a different modifier, is `%s`, should be `%s`",
						lexer.Colorize(fullConstantName),
						lexer.Colorize(types.InspectModifier(types.ModifierSet{Abstract: abstract, Sealed: sealed, Primitive: primitive, NoInit: noinit, Immutable: immutable})),
						lexer.Colorize(types.InspectModifier(types.ModifierSet{Abstract: t.IsAbstract(), Sealed: t.IsSealed(), Primitive: t.IsPrimitive(), NoInit: t.IsNoInit(), Immutable: t.IsImmutable()})),
					),
					location,
				)
			}
			t.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			t.AppendDocComment(docComment)
			return t
		case *types.NamespacePlaceholder:
			class := types.NewClassWithDetails(
				docComment,
				abstract,
				sealed,
				primitive,
				t.Name(),
				nil,
				t.Constants(),
				t.Subtypes(),
				t.Methods(),
				c.runtimeEnv,
			)
			class.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			t.Namespace = class
			namespace.DefineConstant(docComment, constantName, class.Singleton(), location.FilePath)
			namespace.DefineSubtype(constantName, class)
			return class
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			class := types.NewClass(
				docComment,
				abstract,
				sealed,
				primitive,
				noinit,
				immutable,
				fullConstantName,
				nil,
				c.runtimeEnv,
			)
			class.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return class
		}
	}

	if namespace == nil {
		class := types.NewClass(
			docComment,
			abstract,
			sealed,
			primitive,
			noinit,
			immutable,
			fullConstantName,
			nil,
			c.runtimeEnv,
		)
		class.AddDeclarationFile(location.FilePath)
		if c.LSPData != nil {
			c.LSPData.AddDeclaration(fullConstantName, docComment, location)
		}
		return class
	}

	class := namespace.DefineClass(
		docComment,
		abstract,
		sealed,
		primitive,
		noinit,
		immutable,
		constantName,
		nil,
		c.runtimeEnv,
		location.FilePath,
	)
	class.AddDeclarationFile(location.FilePath)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(fullConstantName, docComment, location)
	}
	return class
}

func (c *Checker) checkCanAssign(assignedType, targetType types.Type, location *position.Location) bool {
	if !c.isSubtype(assignedType, targetType, location) {
		c.addCannotBeAssignedError(assignedType, targetType, location)
		return false
	}

	return true
}

func (c *Checker) addCannotBeAssignedError(assignedType, targetType types.Type, location *position.Location) {
	c.addFailure(
		fmt.Sprintf(
			"type `%s` cannot be assigned to type `%s`",
			types.InspectWithColor(assignedType),
			types.InspectWithColor(targetType),
		),
		location,
	)
}

func (c *Checker) checkCanAssignInstanceVariable(name string, assignedType types.Type, ivar *types.InstanceVariable, location *position.Location) {
	if ivar.SingleAssignment && c.mode != initMode {
		c.addFailure(
			fmt.Sprintf(
				"instance value `%s` cannot be reassigned outside `%s`",
				types.InspectInstanceVariableWithColor(name),
				lexer.Colorize("init"),
			),
			location,
		)
		return
	}

	if !c.isSubtype(assignedType, ivar.Type, location) {
		c.addFailure(
			fmt.Sprintf(
				"type `%s` cannot be assigned to instance %s `%s` of type `%s`",
				types.InspectWithColor(assignedType),
				ivar.Kind(),
				types.InspectInstanceVariableWithColor(name),
				types.InspectWithColor(ivar.Type),
			),
			location,
		)
	}
}

func (c *Checker) hoistStructDeclaration(structNode *ast.StructDeclarationNode) ast.ExpressionNode {
	switch c.mode {
	case topLevelMode, classMode, interfaceMode,
		moduleMode, mixinMode:
	default:
		return structNode
	}

	_, ok := c.TypeOf(structNode).(*types.Class)
	if ok {
		return structNode
	}

	container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(structNode.Constant)
	constantName := symbol.ToSymbol(extractConstantName(structNode.Constant))
	class := c.declareClass(
		structNode.DocComment(),
		false,
		false,
		false,
		false,
		structNode.Immutable,
		container,
		constant,
		fullConstantName,
		constantName,
		structNode.Location(),
	)
	if c.LSPData != nil {
		c.LSPData.AddHashInput("class %s", class.Name())
		c.addIdentifierInstance(class, c.constantLocation(structNode.Constant))
	}

	if c.IsHeader() {
		class.SetNative(true)
	}
	structNode.SetType(class)
	structNode.Constant = ast.NewPublicConstantNode(structNode.Constant.Location(), fullConstantName)

	init := ast.NewInitDefinitionNode(
		structNode.Location(),
		"",
		ast.METHOD_PURE_FLAG,
		nil,
		nil,
		nil,
	)
	attrEntries := make([]ast.ParameterNode, 0, len(structNode.Body))

	var optionalParamSeen bool

	for _, stmt := range structNode.Body {
		switch s := stmt.(type) {
		case *ast.ParameterStatementNode:
			param := s.Parameter.(*ast.AttributeParameterNode)
			if optionalParamSeen && param.Initialiser == nil {
				c.addFailure(
					fmt.Sprintf(
						"required struct attribute `%s` cannot appear after optional attributes",
						param.Name,
					),
					param.Location(),
				)
			}
			if param.Initialiser != nil {
				optionalParamSeen = true
			}
			init.Parameters = append(
				init.Parameters,
				ast.NewMethodParameterNode(
					param.Location(),
					param.Name,
					true,
					param.TypeNode,
					param.Initialiser,
					ast.NormalParameterKind,
				),
			)
			attrEntries = append(
				attrEntries,
				ast.NewAttributeParameterNode(
					param.Location(),
					param.Name,
					param.TypeNode,
					nil,
				),
			)
		}
	}

	var attrDeclaration ast.ExpressionNode
	if structNode.Immutable {
		attrDeclaration = ast.NewGetterDeclarationNode(
			structNode.Location(),
			"",
			ast.METHOD_PURE_FLAG,
			attrEntries,
		)
	} else {
		attrDeclaration = ast.NewAttrDeclarationNode(
			structNode.Location(),
			"",
			ast.METHOD_PURE_FLAG,
			attrEntries,
		)
	}
	newStatements := []ast.StatementNode{
		ast.ExpressionToStatement(init),
		ast.ExpressionToStatement(attrDeclaration),
	}
	classNode := ast.NewClassDeclarationNode(
		structNode.Location(),
		structNode.DocComment(),
		false,
		false,
		false,
		false,
		structNode.Immutable,
		structNode.Constant,
		nil,
		nil,
		newStatements,
	)
	classNode.SetType(class)
	c.registerNamespaceDeclarationCheck(fullConstantName, classNode, class, c.IsHeader())
	return classNode
}

func (c *Checker) hoistModuleDeclaration(node *ast.ModuleDeclarationNode) {
	c.hoistModuleDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.hoistNamespaceDefinitionsAndMacros(body)
	})
}

func (c *Checker) hoistModuleDeclarationWithFunc(node *ast.ModuleDeclarationNode, fn func([]ast.StatementNode)) {
	switch c.mode {
	case topLevelMode, classMode, interfaceMode,
		moduleMode, mixinMode:
	default:
		return
	}

	module, ok := c.TypeOf(node).(*types.Module)
	if !ok {
		container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(node.Constant)
		constantName := symbol.ToSymbol(extractConstantName(node.Constant))
		module = c.declareModule(
			node.DocComment(),
			container,
			constant,
			fullConstantName,
			constantName,
			node.Location(),
		)
		if c.IsHeader() {
			module.SetNative(true)
		}
		if c.LSPData != nil {
			c.LSPData.HashInput.Add(module.InspectSignature())
			c.addIdentifierInstance(module, c.constantLocation(node.Constant))
		}
		node.SetType(module)
		node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)
	}

	prevMode := c.mode
	c.mode = moduleMode
	bodySpan := position.JoinSpanOfCollection(node.Body)
	c.pushConstScope(newLocalConstantScope(module, bodySpan))
	c.pushMethodScope(newLocalMethodScope(module, bodySpan))

	fn(node.Body)

	c.popLocalConstScope(node.Span().EndPos)
	c.popLocalMethodScope(node.Span().EndPos)
	c.mode = prevMode
}

func (c *Checker) hoistClassDeclaration(node *ast.ClassDeclarationNode) {
	c.hoistClassDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.hoistNamespaceDefinitionsAndMacros(body)
	})
}

func (c *Checker) hoistClassDeclarationWithFunc(node *ast.ClassDeclarationNode, fn func([]ast.StatementNode)) {
	switch c.mode {
	case topLevelMode, classMode, interfaceMode,
		moduleMode, mixinMode:
	default:
		return
	}

	class, ok := c.TypeOf(node).(*types.Class)
	if !ok {
		container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(node.Constant)
		constantName := symbol.ToSymbol(extractConstantName(node.Constant))
		class = c.declareClass(
			node.DocComment(),
			node.Abstract,
			node.Sealed,
			node.Primitive,
			node.NoInit,
			node.Immutable,
			container,
			constant,
			fullConstantName,
			constantName,
			node.Location(),
		)
		if c.IsHeader() {
			class.SetNative(true)
		}
		c.addIdentifierInstance(class, c.constantLocation(node.Constant))
		node.SetType(class)
		c.registerNamespaceDeclarationCheck(fullConstantName, node, class, c.IsHeader())
		node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)
	}

	prevMode := c.mode
	c.mode = classMode
	bodySpan := position.JoinSpanOfCollection(node.Body)
	c.pushConstScope(newLocalConstantScope(class, bodySpan))
	c.pushMethodScope(newLocalMethodScope(class, bodySpan))

	fn(node.Body)

	c.popLocalConstScope(node.Span().EndPos)
	c.popLocalMethodScope(node.Span().EndPos)
	c.mode = prevMode
}

func (c *Checker) hoistMixinDeclaration(node *ast.MixinDeclarationNode) {
	c.hoistMixinDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.hoistNamespaceDefinitionsAndMacros(body)
	})
}

func (c *Checker) hoistMixinDeclarationWithFunc(node *ast.MixinDeclarationNode, fn func([]ast.StatementNode)) {
	switch c.mode {
	case topLevelMode, classMode, interfaceMode,
		moduleMode, mixinMode:
	default:
		return
	}

	mixin, ok := c.TypeOf(node).(*types.Mixin)
	if !ok {
		container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(node.Constant)
		constantName := symbol.ToSymbol(extractConstantName(node.Constant))
		mixin = c.declareMixin(
			node.DocComment(),
			node.Abstract,
			container,
			constant,
			fullConstantName,
			constantName,
			node.Location(),
		)
		node.SetType(mixin)
		if c.IsHeader() {
			mixin.SetNative(true)
		}
		c.addIdentifierInstance(mixin, c.constantLocation(node.Constant))
		c.registerNamespaceDeclarationCheck(fullConstantName, node, mixin, c.IsHeader())
		node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)
	}

	prevMode := c.mode
	c.mode = mixinMode
	bodySpan := position.JoinSpanOfCollection(node.Body)
	c.pushConstScope(newLocalConstantScope(mixin, bodySpan))
	c.pushMethodScope(newLocalMethodScope(mixin, bodySpan))

	fn(node.Body)

	c.popLocalConstScope(node.Span().EndPos)
	c.popLocalMethodScope(node.Span().EndPos)
	c.mode = prevMode
}

func (c *Checker) hoistInterfaceDeclaration(node *ast.InterfaceDeclarationNode) {
	c.hoistInterfaceDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.hoistNamespaceDefinitionsAndMacros(body)
	})
}

func (c *Checker) hoistInterfaceDeclarationWithFunc(node *ast.InterfaceDeclarationNode, fn func([]ast.StatementNode)) {
	switch c.mode {
	case topLevelMode, classMode, interfaceMode,
		moduleMode, mixinMode:
	default:
		return
	}

	iface, ok := c.TypeOf(node).(*types.Interface)
	if !ok {
		container, constant, fullConstantName := c.resolveConstantForNamespaceDeclaration(node.Constant)
		constantName := symbol.ToSymbol(extractConstantName(node.Constant))
		iface = c.declareInterface(
			node.DocComment(),
			container,
			constant,
			fullConstantName,
			constantName,
			node.Location(),
		)
		node.SetType(iface)
		c.addIdentifierInstance(iface, c.constantLocation(node.Constant))
		c.registerNamespaceDeclarationCheck(fullConstantName, node, iface, c.IsHeader())
		node.Constant = ast.NewPublicConstantNode(node.Constant.Location(), fullConstantName)
	}

	prevMode := c.mode
	c.mode = interfaceMode
	bodySpan := position.JoinSpanOfCollection(node.Body)
	c.pushConstScope(newLocalConstantScope(iface, bodySpan))
	c.pushMethodScope(newLocalMethodScope(iface, bodySpan))

	fn(node.Body)

	c.popLocalConstScope(node.Span().EndPos)
	c.popLocalMethodScope(node.Span().EndPos)
	c.mode = prevMode
}

func (c *Checker) ExtractTopLevelUsingFromFile(fileName string) ([]*ast.UsingExpressionNode, bool) {
	node := c.ASTCache.GetAST(fileName)
	if node == nil {
		return nil, false
	}

	result := c.ExtractTopLevelUsing(node)
	return result, true
}

func (c *Checker) ExtractTopLevelUsing(node *ast.ProgramNode) []*ast.UsingExpressionNode {
	var result []*ast.UsingExpressionNode
	for _, statement := range node.Body {
		c.extractTopLevelUsingInStatement(statement, &result)
	}

	return result
}

func (c *Checker) extractTopLevelUsingInStatement(node ast.StatementNode, buff *[]*ast.UsingExpressionNode) {
	switch node := node.(type) {
	case *ast.ExpressionStatementNode:
		c.extractTopLevelUsingInExpression(node.Expression, buff)
	}
}

func (c *Checker) extractTopLevelUsingInExpression(node ast.ExpressionNode, buff *[]*ast.UsingExpressionNode) {
	switch node := node.(type) {
	case *ast.UsingExpressionNode:
		*buff = append(*buff, node)
	}
}

func (c *Checker) hoistExtendWhereDeclaration(node *ast.ExtendWhereBlockExpressionNode) {
	switch c.mode {
	case classMode, mixinMode:
	default:
		return
	}

	currentNamespace := c.currentConstScope().container
	c.registerNamespaceDeclarationCheck(currentNamespace.Name(), node, nil, c.IsHeader())

	prevMode := c.mode
	c.mode = extendWhereMode

	c.hoistNamespaceDefinitionsAndMacros(node.Body)

	c.mode = prevMode
}

func (c *Checker) hoistSingletonDeclaration(node *ast.SingletonBlockExpressionNode) {
	c.hoistSingletonDeclarationWithFunc(node, func(body []ast.StatementNode) {
		c.hoistNamespaceDefinitionsAndMacros(body)
	})
}

func (c *Checker) hoistSingletonDeclarationWithFunc(node *ast.SingletonBlockExpressionNode, fn func([]ast.StatementNode)) {
	switch c.mode {
	case classMode, mixinMode, interfaceMode:
	default:
		return
	}

	singleton, ok := c.TypeOf(node).(*types.SingletonClass)
	if !ok {
		currentNamespace := c.currentConstScope().container
		singleton = currentNamespace.Singleton()
		node.SetType(singleton)
	}

	prevMode := c.mode
	c.mode = singletonMode
	bodySpan := position.JoinSpanOfCollection(node.Body)
	c.pushConstScope(newLocalConstantScope(singleton, bodySpan))
	c.pushMethodScope(newLocalMethodScope(singleton, bodySpan))

	fn(node.Body)

	c.popLocalConstScope(node.Span().EndPos)
	c.popLocalMethodScope(node.Span().EndPos)
	c.mode = prevMode
}

func (c *Checker) hoistImports(statements []ast.StatementNode, fileName string) []*ast.ImportStatementNode {
	var imports []*ast.ImportStatementNode

	for _, statement := range statements {
		switch stmt := statement.(type) {
		case *ast.ImportStatementNode:
			imports = append(imports, stmt)
			c.checkImport(stmt, fileName)
		}
	}

	return imports
}

func (c *Checker) hoistNamespaceDefinitionsAndMacros(statements []ast.StatementNode) {
	for _, statement := range statements {
		c.hoistNamespaceDefinitionsAndMacrosInStatement(statement)
	}
}

func (c *Checker) hoistNamespaceDefinitionsAndMacrosInStatement(stmt ast.StatementNode) {
	switch stmt := stmt.(type) {
	case *ast.ExpressionStatementNode:
		stmt.Expression = c.hoistNamespaceDefinitionsAndMacrosInExpression(stmt.Expression)
	}
}

func (c *Checker) hoistNamespaceDefinitionsAndMacrosInExpression(expr ast.ExpressionNode) ast.ExpressionNode {
	switch expr := expr.(type) {
	case *ast.UsingExpressionNode:
		c.checkUsingExpressionForNamespaces(expr)
	case *ast.StructDeclarationNode:
		return c.hoistStructDeclaration(expr)
	case *ast.MacroBoundaryNode:
		prevInExpandedMacro := c.flags.HasFlag(inExpandedMacroFlag)
		c.flags.SetFlag(inExpandedMacroFlag)

		c.hoistNamespaceDefinitionsAndMacros(expr.Body)

		c.flags.SetFlagValue(inExpandedMacroFlag, prevInExpandedMacro)
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)

		c.hoistNamespaceDefinitionsAndMacrosInExpression(expr.Expression)

		c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)
	case *ast.DoExpressionNode:
		c.hoistNamespaceDefinitionsAndMacros(expr.Body)
	case *ast.MacroDefinitionNode:
		c.hoistMacroDefinition(expr)
	case *ast.ModuleDeclarationNode:
		c.hoistModuleDeclaration(expr)
	case *ast.ClassDeclarationNode:
		c.hoistClassDeclaration(expr)
	case *ast.MixinDeclarationNode:
		c.hoistMixinDeclaration(expr)
	case *ast.InterfaceDeclarationNode:
		c.hoistInterfaceDeclaration(expr)
	case *ast.SingletonBlockExpressionNode:
		c.hoistSingletonDeclaration(expr)
	case *ast.ExtendWhereBlockExpressionNode:
		c.hoistExtendWhereDeclaration(expr)
	case *ast.TypeDefinitionNode:
		c.registerNamedTypeCheck(expr)
	case *ast.GenericTypeDefinitionNode:
		c.registerGenericNamedTypeCheck(expr)
	case *ast.ImplementExpressionNode:
		c.registerImplementExpressionCheck(expr)
	case *ast.IncludeExpressionNode:
		c.registerIncludeExpressionCheck(expr)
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

func (c *Checker) registerImplementExpressionCheck(expr *ast.ImplementExpressionNode) {
	if c.TypeOf(expr) != nil {
		return
	}
	switch c.mode {
	case classMode, mixinMode, interfaceMode:
	default:
		return
	}
	namespace := c.currentMethodScope().container
	expr.SetType(types.Untyped{})
	c.registerNamespaceDeclarationCheck(namespace.Name(), expr, namespace, c.IsHeader())
}

func (c *Checker) registerIncludeExpressionCheck(expr *ast.IncludeExpressionNode) {
	if c.TypeOf(expr) != nil {
		return
	}
	switch c.mode {
	case classMode, mixinMode, singletonMode:
	default:
		return
	}
	namespace := c.currentMethodScope().container
	expr.SetType(types.Untyped{})
	c.registerNamespaceDeclarationCheck(namespace.Name(), expr, namespace, c.IsHeader())
}

func (c *Checker) checkUsingExpressionForNamespaces(node *ast.UsingExpressionNode) {
	if c.TypeOf(node) != nil {
		return
	}

	node.SetType(types.Untyped{})
	for i, entry := range node.Entries {
		node.Entries[i] = c.checkUsingEntryNodeForNamespaces(entry)
	}
}

func (c *Checker) checkUsingEntryNodeForNamespaces(node ast.UsingEntryNode) ast.UsingEntryNode {
	switch n := node.(type) {
	case *ast.UsingAllEntryNode:
		return c.checkUsingAllEntryNode(n)
	case *ast.PublicConstantNode, *ast.PrivateConstantNode:
		c.addFailure(
			"this using statement will have no effect",
			node.Location(),
		)
		return node
	case *ast.UsingEntryWithSubentriesNode:
		return c.checkUsingEntryWithSubentriesForNamespace(n)
	case *ast.ConstantAsNode:
		scopeSpan := position.NewSpan(node.Location().EndPos, node.Location().EndPos)
		usingNamespace := c.getUsingBufferNamespace(scopeSpan)
		n.Constant = c.checkUsingConstantLookupEntryNodeForNamespace(n.Constant, n.AsName)
		n.SetType(usingNamespace)
		return n
	case *ast.ConstantLookupNode:
		return c.checkUsingConstantLookupEntryNodeForNamespace(n, "")
	case *ast.MethodLookupNode, *ast.MethodLookupAsNode:
		return n
	case *ast.InvalidNode:
		return n
	case *ast.MacroArgumentNode:
		prevInMacroArgument := c.flags.HasFlag(inMacroArgumentFlag)
		c.flags.SetFlag(inMacroArgumentFlag)
		defer c.flags.SetFlagValue(inMacroArgumentFlag, prevInMacroArgument)

		return c.checkUsingEntryNodeForNamespaces(n)
	default:
		if c.HasLSPData() {
			return node
		}
		panic(fmt.Sprintf("invalid using entry node: %T", node))
	}
}

func (c *Checker) checkUsingEntryWithSubentriesForNamespace(node *ast.UsingEntryWithSubentriesNode) ast.UsingEntryNode {
	scopeSpan := position.NewSpan(node.Location().EndPos, node.Location().EndPos)
	usingNamespace := c.getUsingBufferNamespace(scopeSpan)
	node.SetType(usingNamespace)

	for _, subentry := range node.Subentries {
		switch s := subentry.(type) {
		case *ast.PublicConstantNode:
			newNode := ast.NewConstantLookupNode(
				s.Location(),
				node.Namespace,
				s,
			)
			c.checkUsingConstantLookupEntryNodeForNamespace(newNode, "")
			s.SetType(c.TypeOf(newNode))
		case *ast.PublicConstantAsNode:
			newNode := ast.NewConstantLookupNode(
				s.Location(),
				node.Namespace,
				s.Target,
			)
			c.checkUsingConstantLookupEntryNodeForNamespace(newNode, s.AsName)
			s.SetType(c.TypeOf(newNode))
		case *ast.PublicIdentifierNode, *ast.UsingSubentryAsNode, *ast.MacroNameNode:
		default:
			if c.HasLSPData() {
				return node
			}
			panic(fmt.Sprintf("invalid using subentry node: %T", subentry))
		}
	}

	return node
}

func (c *Checker) checkUsingConstantLookupEntryNodeForNamespace(node ast.ComplexConstantNode, asName string) ast.ComplexConstantNode {
	container, constantType, fullConstantName, constantName := c.resolveConstantInRoot(node)
	if container == nil {
		return node
	}

	originalConstantSymbol := symbol.ToSymbol(constantName)
	var newConstantSymbol symbol.Symbol
	if asName == "" {
		newConstantSymbol = originalConstantSymbol
	} else {
		newConstantSymbol = symbol.ToSymbol(asName)
	}
	scopeSpan := position.NewSpan(node.Location().EndPos, node.Location().EndPos)
	usingNamespace := c.getUsingBufferNamespace(scopeSpan)
	node.SetType(usingNamespace)

	switch n := constantType.(type) {
	case *types.SingletonClass:
		usingNamespace.DefineSubtypeWithFullName(newConstantSymbol, fullConstantName, n.AttachedObject)
		usingNamespace.DefineConstantWithFullName("", newConstantSymbol, fullConstantName, constantType, node.Location().FilePath)
		return node
	case *types.Module:
		usingNamespace.DefineSubtypeWithFullName(newConstantSymbol, fullConstantName, constantType)
		usingNamespace.DefineConstantWithFullName("", newConstantSymbol, fullConstantName, constantType, node.Location().FilePath)
		return node
	case types.Namespace:
		usingNamespace.DefineSubtypeWithFullName(newConstantSymbol, fullConstantName, constantType)
		usingNamespace.DefineConstantWithFullName("", newConstantSymbol, fullConstantName, n.Singleton(), node.Location().FilePath)
		return node
	default:
		usingNamespace.DefineSubtypeWithFullName(newConstantSymbol, fullConstantName, constantType)
		return node
	case nil: // continue
	}

	placeholderType := types.NewConstantPlaceholder(
		newConstantSymbol,
		fullConstantName,
		usingNamespace.Subtypes(),
		node.Location(),
	)
	c.registerConstantPlaceholder(placeholderType)

	placeholderConstant := types.NewConstantPlaceholder(
		newConstantSymbol,
		fullConstantName,
		usingNamespace.Constants(),
		node.Location(),
	)
	c.registerConstantPlaceholder(placeholderConstant)

	placeholderConstant.Sibling = placeholderType
	placeholderType.Sibling = placeholderConstant

	container.DefineSubtype(originalConstantSymbol, placeholderType)
	usingNamespace.DefineSubtypeWithFullName(newConstantSymbol, fullConstantName, placeholderType)

	container.DefineConstant("", originalConstantSymbol, placeholderConstant, node.Location().FilePath)
	usingNamespace.DefineConstantWithFullName("", newConstantSymbol, fullConstantName, placeholderConstant, node.Location().FilePath)

	return node
}

func (c *Checker) checkSimpleUsingEntry(typ types.Type, constName, fullName string, parentNamespace types.Namespace, location *position.Location) types.Namespace {
	if typ != nil {
		var namespace types.Namespace
		switch t := typ.(type) {
		case *types.SingletonClass:
			return c.checkSimpleUsingEntry(t.AttachedObject, constName, fullName, parentNamespace, location)
		case *types.Module:
			namespace = t
		case *types.Mixin:
			namespace = t
		case *types.Class:
			namespace = t
		case *types.Interface:
			namespace = t
		case *types.NamespacePlaceholder:
			namespace = t
			t.Locations.Push(location)
		default:
			c.addFailure(
				fmt.Sprintf("type `%s` is not a namespace", lexer.Colorize(fullName)),
				location,
			)
		}

		return namespace
	}

	placeholder := types.NewNamespacePlaceholder(fullName)
	placeholder.Locations.Push(location)
	c.registerPlaceholderNamespace(placeholder)
	parentNamespace.DefineSubtype(symbol.ToSymbol(constName), placeholder)
	parentNamespace.DefineConstant("", symbol.ToSymbol(constName), types.NewSingletonClass(placeholder, nil), location.FilePath)
	return placeholder
}

func (c *Checker) checkUsingAllEntryNode(node *ast.UsingAllEntryNode) *ast.UsingAllEntryNode {
	typ := c.TypeOf(node)

	var namespace types.Namespace
	if typ == nil {
		parentNamespace, typ, fullName, constName := c.resolveConstantInRoot(node.Namespace)
		node.Namespace = ast.NewPublicConstantNode(node.Namespace.Location(), fullName)
		namespace = c.checkSimpleUsingEntry(typ, constName, fullName, parentNamespace, node.Location())
		if namespace == nil {
			node.SetType(types.Untyped{})
			return node
		}
		node.SetType(namespace)
	} else {
		var ok bool
		namespace, ok = typ.(types.Namespace)
		if !ok {
			return node
		}
	}

	scopeSpan := position.NewSpan(node.Location().EndPos, node.Location().EndPos)
	c.pushConstScope(newUsingConstantScope(namespace, scopeSpan))
	singleton := namespace.Singleton()
	if singleton == nil {
		c.pushMethodScope(newUsingMethodScope(namespace, scopeSpan))
	} else {
		c.pushMethodScope(newUsingMethodScope(singleton, scopeSpan))
	}
	return node
}

func IsLibPath(path string) bool {
	return !strings.HasPrefix(path, ".") && !strings.HasPrefix(path, "/")
}

func PathHasGlob(pattern string) bool {
	escaped := false

	for _, r := range pattern {
		if escaped {
			escaped = false
			continue
		}

		if r == '\\' {
			escaped = true
			continue
		}

		switch r {
		case '*', '?', '[', '{':
			return true
		}
	}

	return false
}

func (c *Checker) checkImport(node *ast.ImportStatementNode, checkedFileName string) {
	var path string

	switch pathNode := node.Path.(type) {
	case *ast.DoubleQuotedStringLiteralNode:
		path = pathNode.Value
	case *ast.RawStringLiteralNode:
		path = pathNode.Value
	}

	node.FsPaths = c.resolveImportPath(path, checkedFileName, node.Location())
}

func (c *Checker) declareMixin(docComment string, abstract bool, namespace types.Namespace, constantType types.Type, fullConstantName string, constantName symbol.Symbol, location *position.Location) *types.Mixin {
	if constantType != nil {
		switch ct := constantType.(type) {
		case *types.SingletonClass:
			constantType = ct.AttachedObject
		case *types.ConstantPlaceholder:
			mixin := types.NewMixin(
				docComment,
				abstract,
				fullConstantName,
				c.runtimeEnv,
			)
			mixin.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			mixinSingleton := mixin.Singleton()
			c.replaceSimpleNamespacePlaceholder(ct, mixin, mixinSingleton)
			namespace.DefineConstant(docComment, constantName, mixinSingleton, location.FilePath)
			namespace.DefineSubtype(constantName, mixin)
			return mixin
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			mixin := types.NewMixin(docComment, abstract, fullConstantName, c.runtimeEnv)
			mixin.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return mixin
		}

		switch t := constantType.(type) {
		case *types.Mixin:
			if abstract != t.IsAbstract() {
				c.addFailure(
					fmt.Sprintf(
						"cannot redeclare mixin `%s` with a different modifier, is `%s`, should be `%s`",
						fullConstantName,
						types.InspectModifier(types.ModifierSet{Abstract: abstract}),
						types.InspectModifier(types.ModifierSet{Abstract: t.IsAbstract()}),
					),
					location,
				)
			}
			t.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			t.AppendDocComment(docComment)
			return t
		case *types.NamespacePlaceholder:
			mixin := types.NewMixinWithDetails(
				docComment,
				abstract,
				t.Name(),
				nil,
				t.Constants(),
				t.Subtypes(),
				t.Methods(),
				c.runtimeEnv,
			)
			mixin.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			t.Namespace = mixin
			namespace.DefineConstant(docComment, constantName, mixin.Singleton(), location.FilePath)
			namespace.DefineSubtype(constantName, mixin)
			return mixin
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			mixin := types.NewMixin(docComment, abstract, fullConstantName, c.runtimeEnv)
			mixin.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return mixin
		}
	}

	if namespace == nil {
		mixin := types.NewMixin(docComment, abstract, fullConstantName, c.runtimeEnv)
		mixin.AddDeclarationFile(location.FilePath)
		if c.LSPData != nil {
			c.LSPData.AddDeclaration(fullConstantName, docComment, location)
		}
		return mixin
	}

	mixin := namespace.DefineMixin(docComment, abstract, constantName, c.runtimeEnv, location.FilePath)
	mixin.AddDeclarationFile(location.FilePath)
	if c.LSPData != nil {
		c.LSPData.AddDeclaration(fullConstantName, docComment, location)
	}
	return mixin
}

func (c *Checker) declareInterface(docComment string, namespace types.Namespace, constantType types.Type, fullConstantName string, constantName symbol.Symbol, location *position.Location) *types.Interface {
	if constantType != nil {
		switch ct := constantType.(type) {
		case *types.SingletonClass:
			constantType = ct.AttachedObject
		case *types.ConstantPlaceholder:
			iface := types.NewInterface(
				docComment,
				fullConstantName,
				c.runtimeEnv,
			)
			iface.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			ifaceSingleton := iface.Singleton()
			c.replaceSimpleNamespacePlaceholder(ct, iface, ifaceSingleton)
			namespace.DefineConstant(docComment, constantName, ifaceSingleton, location.FilePath)
			namespace.DefineSubtype(constantName, iface)
			return iface
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			iface := types.NewInterface(docComment, fullConstantName, c.runtimeEnv)
			iface.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return iface
		}

		switch t := constantType.(type) {
		case *types.Interface:
			t.AppendDocComment(docComment)
			t.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return t
		case *types.NamespacePlaceholder:
			iface := types.NewInterfaceWithDetails(
				t.Name(),
				nil,
				t.Constants(),
				t.Subtypes(),
				t.Methods(),
				c.runtimeEnv,
			)
			iface.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			t.Namespace = iface
			namespace.DefineConstant(docComment, constantName, iface.Singleton(), location.FilePath)
			namespace.DefineSubtype(constantName, iface)
			return iface
		default:
			c.addRedeclaredConstantError(fullConstantName, location)
			iface := types.NewInterface(docComment, fullConstantName, c.runtimeEnv)
			iface.AddDeclarationFile(location.FilePath)
			if c.LSPData != nil {
				c.LSPData.AddDeclaration(fullConstantName, docComment, location)
			}
			return iface
		}
	} else if namespace == nil {
		iface := types.NewInterface(docComment, fullConstantName, c.runtimeEnv)
		iface.AddDeclarationFile(location.FilePath)
		if c.LSPData != nil {
			c.LSPData.AddDeclaration(fullConstantName, docComment, location)
		}
		return iface
	} else {
		mixin := namespace.DefineInterface(docComment, constantName, c.runtimeEnv, location.FilePath)
		mixin.AddDeclarationFile(location.FilePath)
		if c.LSPData != nil {
			c.LSPData.AddDeclaration(fullConstantName, docComment, location)
		}
		return mixin
	}
}
