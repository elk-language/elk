package compiler

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/elk-language/elk/bitfield"
	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/ext"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/position/diagnostic"
	reflag "github.com/elk-language/elk/regex/flag"
	"github.com/elk-language/elk/token"
	"github.com/elk-language/elk/types"
	"github.com/elk-language/elk/value"
	"github.com/elk-language/elk/value/ivar"
	"github.com/elk-language/elk/value/symbol"
	"github.com/elk-language/elk/vm"
)

type GoSourceMethod GoCompiler

var _ value.Method = &GoSourceMethod{}

func (c *GoSourceMethod) Namespace() *value.Class                   { return nil }
func (c *GoSourceMethod) SetNamespace(namespace *value.Class)       {}
func (c *GoSourceMethod) MethodBody()                               {}
func (c *GoSourceMethod) Name() value.Symbol                        { return value.ToSymbol(c.goName) }
func (*GoSourceMethod) Class() *value.Class                         { return nil }
func (*GoSourceMethod) CopyReference() value.Reference              { return nil }
func (*GoSourceMethod) DirectClass() *value.Class                   { return nil }
func (*GoSourceMethod) Error() string                               { return "" }
func (*GoSourceMethod) Inspect() string                             { return "" }
func (*GoSourceMethod) InstanceVariables() *value.InstanceVariables { return nil }
func (*GoSourceMethod) OptionalParameterCount() int                 { return 0 }
func (*GoSourceMethod) ParameterCount() int                         { return 0 }
func (*GoSourceMethod) SingletonClass() *value.Class                { return nil }
func (m *GoSourceMethod) ToValue() value.Value                      { return value.Ref(m) }

type nativeBigInt struct {
	id  int
	val string
}

func (n *nativeBigInt) goIdent() string {
	return fmt.Sprintf("bi%d", n.id)
}

type nativeBigFloat struct {
	id  int
	val string
}

func (n *nativeBigFloat) goIdent() string {
	return fmt.Sprintf("bf%d", n.id)
}

type nativeSymbol struct {
	id  int
	val string
}

func (s *nativeSymbol) goIdent() string {
	return fmt.Sprintf("sym%d", s.id)
}

type nativeMethodState uint8

const (
	nativeMethodNew nativeMethodState = iota
	nativeMethodChecking
	nativeMethodChecked
)

type nativeMethod struct {
	ident      string
	init       string
	mu         sync.Mutex
	compiler   *GoCompiler
	state      nativeMethodState
	withoutErr bool
	isBytecode bool
}

func (n *nativeMethod) optimiseNativeCalls() bool {
	if n.state == nativeMethodChecking {
		return false
	}

	n.state = nativeMethodChecking

	optimised := n.compiler.optimiseNativeCalls()
	n.withoutErr = optimised

	n.state = nativeMethodChecked
	return optimised
}

// Returns true if the method takes a slice of args,
// false if it takes individual arguments with narrower types
func (n *nativeMethod) hasArgsSlice() bool {
	return n.init != ""
}

func (m *nativeMethod) checked() bool {
	return m.state == nativeMethodChecked
}

func (m *nativeMethod) lock() {
	m.mu.Lock()
}

func (m *nativeMethod) unlock() {
	m.mu.Unlock()
}

func (m *nativeMethod) goIdent() string {
	return m.ident
}

type nativeConstant struct {
	fullName  string
	name      symbol.Symbol
	elkType   types.Type
	goLocal   *goLocal
	init      string
	node      *ast.ConstantDeclarationNode
	namespace types.Namespace
}

type nativeValue struct {
	ident   string
	val     value.Value
	goType  *value.GoType
	elkType types.Type
}

func (s *nativeValue) goIdent() string {
	return s.ident
}

// Compiler mode
type goMode uint8

const (
	topLevelGoCompilerMode goMode = iota
	methodGoCompilerMode
	initMethodGoCompilerMode
	setterMethodGoCompilerMode
	closureGoCompilerMode
	deferGoCompilerMode
	valuePatternDeclarationGoCompilerMode
)

// represents a nativeElkLocal variable or value
type nativeElkLocal struct {
	name    string
	elkType types.Type
	goLocal *goLocal
}

func (l *nativeElkLocal) toUpvalue() *nativeElkLocal {
	goLocal := l.goLocal.toUpvalue()
	return &nativeElkLocal{
		name:    l.name,
		elkType: l.elkType,
		goLocal: goLocal,
	}
}

func (n *nativeElkLocal) goIdent() string {
	return n.goLocal.name
}

type nativeElkLocalTable map[string]*nativeElkLocal

type nativeElkScopeType uint8

const (
	defaultNativeElkScopeType       nativeElkScopeType = iota
	loopNativeElkScopeType                             // this scope is a loop
	catchNativeElkScopeType                            // this scope is inside do catch or do finally
	macroBoundaryNativeElkScopeType                    // this scope is a macro boundary, locals from the outer scopes should be ignored
)

// set of local variables
type nativeElkScope struct {
	localTable nativeElkLocalTable
	typ        nativeElkScopeType
	loopInfo   *nativeLoopInfo
	catchInfo  *nativeCatchInfo
}

func newNativeElkScope(typ nativeElkScopeType) *nativeElkScope {
	return &nativeElkScope{
		localTable: nativeElkLocalTable{},
		typ:        typ,
	}
}

// indices represent scope depths
// and elements are sets of local variable names in a particular scope
type nativeElkScopes []*nativeElkScope

// Get the last local variable scope.
func (s nativeElkScopes) last() *nativeElkScope {
	return s[len(s)-1]
}

// Get the last local variable scope.
func (s nativeElkScopes) first() *nativeElkScope {
	return s[0]
}

type nativeLoopInfo struct {
	elkLabel                      string
	loopGoLabel                   *goLabel
	continueGoLabel               *goLabel
	resultVar                     *goLocal
	returnsValueFromLastIteration bool
}

func newNativeLoopInfo(elkLabel string, loopGoLabel *goLabel, continueGoLabel *goLabel, resultVar *goLocal, returnsValueFromLastIteration bool) *nativeLoopInfo {
	return &nativeLoopInfo{
		elkLabel:                      elkLabel,
		loopGoLabel:                   loopGoLabel,
		continueGoLabel:               continueGoLabel,
		resultVar:                     resultVar,
		returnsValueFromLastIteration: returnsValueFromLastIteration,
	}
}

func (l *nativeLoopInfo) markLoopLabelUsed() {
	l.loopGoLabel.used = true
}

func (l *nativeLoopInfo) markContinueLabelUsed() {
	l.continueGoLabel.used = true
}

type nativeFinallyData struct {
	body      nativeFinallyBody
	scopes    nativeElkScopes
	loopInfo  []*nativeLoopInfo
	catchInfo []*nativeCatchInfo
}

func newNativeFinallyData(body nativeFinallyBody, scopes nativeElkScopes, loopInfo []*nativeLoopInfo, catchInfo []*nativeCatchInfo) *nativeFinallyData {
	return &nativeFinallyData{
		body:      body,
		loopInfo:  loopInfo,
		catchInfo: catchInfo,
	}
}

type nativeFinallyBody struct {
	nodes    []ast.StatementNode
	goSource []byte
}

func (f nativeFinallyBody) isPresent() bool {
	return len(f.goSource) > 0 || len(f.nodes) > 0
}

func makeNativeFinallyNodes(nodes []ast.StatementNode) nativeFinallyBody {
	return nativeFinallyBody{
		nodes: nodes,
	}
}

func makeNativeFinallyGoSource(goSource []byte) nativeFinallyBody {
	return nativeFinallyBody{
		goSource: goSource,
	}
}

type nativeCatchInfo struct {
	goLabel     *goLabel
	finallyData *nativeFinallyData
}

func newNativeCatchInfo(goLabel *goLabel, finallyData *nativeFinallyData) *nativeCatchInfo {
	return &nativeCatchInfo{
		goLabel:     goLabel,
		finallyData: finallyData,
	}
}

var goValueType = value.FetchGoType("value.Value")

type goLocalTable = ds.OrderedMap[string, *goLocal]

type goScopes []*goLocalTable

// Get the first local variable scope.
func (s goScopes) first() *goLocalTable {
	return s[0]
}

// Get the last local variable scope.
func (s goScopes) last() *goLocalTable {
	return s[len(s)-1]
}

type goLocal struct {
	name       string
	goType     *value.GoType
	comment    string
	predefined bool
	upvalue    bool
	free       bool
	elkLocal   bool
}

func (l *goLocal) toUpvalue() *goLocal {
	return &goLocal{
		name:       l.name,
		goType:     l.goType,
		comment:    l.comment,
		elkLocal:   l.elkLocal,
		free:       l.free,
		predefined: true,
		upvalue:    true,
	}
}

func (l *goLocal) markFree() {
	if l.elkLocal {
		return
	}

	l.free = true
}

func (l *goLocal) markReserved() {
	l.free = false
}

func newGoLocal(name string, goType *value.GoType, comment string) *goLocal {
	return &goLocal{
		name:    name,
		goType:  goType,
		comment: comment,
	}
}

type goValuePair struct {
	key   *goValue
	value *goValue
}

func (p goValuePair) markFree() {
	p.key.markFree()
	p.value.markFree()
}

type goValue struct {
	value      string
	goType     *value.GoType
	elkType    types.Type
	locals     []*goLocal // temporary variables used in this expression
	narrow     *goValue   // pointer to a version of this value with a narrower type, only present if the value is of type `value.Value`
	wide       *goValue   // pointer to a version of this value that is wider with type `value.Value`, only available if the value was narrowed from `value.Value`
	manualFree bool
}

func (v *goValue) isLocal() bool {
	if len(v.locals) != 1 {
		return false
	}

	local := v.locals[0]
	return local.name == v.value
}

func (v *goValue) enableManualFree() {
	v.manualFree = true
}

func (v *goValue) disableManualFree() {
	v.manualFree = false
}

// Mark any temporary variables used in this expression as free
// so they can get used to hold other values
func (v *goValue) markFree() {
	for _, local := range v.locals {
		local.markFree()
	}
}

// Get the value and mark it as free.
// Should be used when emitting statements
// that use the value for the last time (it wont be used any longer).
//
// If the value will be used again or you're using it to create
// the expression of another `*goValue` use `value` property instead.
func (v *goValue) fetchValue() string {
	if !v.manualFree {
		v.markFree()
	}
	return v.value
}

// Create a new go value while inheriting locals of this one
func (v *goValue) newGoValue(value string, typ types.Type, goType *value.GoType) *goValue {
	return &goValue{
		value:   value,
		elkType: typ,
		goType:  goType,
		locals:  v.locals,
	}
}

// Create a new narrower go value while inheriting locals of this one
func (v *goValue) newNarrower(value string, typ types.Type, goType *value.GoType) *goValue {
	narrow := &goValue{
		wide:       v,
		value:      value,
		elkType:    typ,
		goType:     goType,
		locals:     v.locals,
		manualFree: v.manualFree,
	}
	v.narrow = narrow
	return narrow
}

// Create a new wider go value while inheriting locals of this one
func (v *goValue) newWider(value string, typ types.Type, goType *value.GoType) *goValue {
	wide := &goValue{
		narrow:     v,
		value:      value,
		elkType:    typ,
		goType:     goType,
		locals:     v.locals,
		manualFree: v.manualFree,
	}
	v.wide = wide
	return wide
}

func (v *goValue) isNever() bool {
	return v.elkType == types.Never{}
}

func newGoValue(v string, typ types.Type, goType *value.GoType) *goValue {
	return &goValue{
		value:   v,
		elkType: typ,
		goType:  goType,
	}
}

// Create a new go value that contains the given dependencies.
// Inherits locals (temporary variables) from dependencies.
func newGoValueWithDependencies(v string, typ types.Type, goType *value.GoType, dependencies ...*goValue) *goValue {
	var locals []*goLocal
	for _, dependency := range dependencies {
		locals = append(locals, dependency.locals...)
	}

	return newGoValueWithLocals(v, typ, goType, locals...)
}

// Create a new go value that contains the local temporary variables.
func newGoValueWithLocals(v string, typ types.Type, goType *value.GoType, locals ...*goLocal) *goValue {
	return &goValue{
		value:   v,
		elkType: typ,
		goType:  goType,
		locals:  locals,
	}
}

// Create a new go value based on a Go local.
func newGoValueWithLocal(local *goLocal, typ types.Type, manualFree bool) *goValue {
	return &goValue{
		value:      local.name,
		elkType:    typ,
		goType:     local.goType,
		locals:     []*goLocal{local},
		manualFree: manualFree,
	}
}

// Create a new go value based on a Go local but detached from it.
// If this value is marked as free, the local won't change its state.
func newGoValueWithDetachedLocal(local *goLocal, typ types.Type, manualFree bool) *goValue {
	return &goValue{
		value:      local.name,
		elkType:    typ,
		goType:     local.goType,
		manualFree: manualFree,
	}
}

var errGoValue = newGoValue("ERR", types.Untyped{}, goValueType)
var nilGoValue = newGoValue("value.Nil", types.Nil{}, goValueType)
var falseGoValue = newGoValue("value.False", types.Bool{}, value.FetchGoType("value.Bool"))
var trueGoValue = newGoValue("value.True", types.Bool{}, value.FetchGoType("value.Bool"))
var neverGoValue = newGoValue("value.Nil", types.Never{}, goValueType)

type goImportEntry struct {
	path string
	name string
}

func newGoImportEntry(path, name string) *goImportEntry {
	return &goImportEntry{
		path: path,
		name: name,
	}
}

func CreateGoCompiler(parent *GoCompiler, checker types.Checker, loc *position.Location, errors *diagnostic.SyncDiagnosticList, output io.Writer, measureTime bool, test bool) *GoCompiler {
	name := "main"
	compiler := NewGoCompiler(name, name, topLevelGoCompilerMode, loc, checker, NewGlobalData(), output)
	compiler.measureTime = measureTime
	compiler.test = test
	compiler.Errors = errors
	if parent != nil {
		compiler.SetParent(parent)
	}
	return compiler
}

func (c *GoCompiler) CreateMainCompiler(checker types.Checker, loc *position.Location, errors *diagnostic.SyncDiagnosticList, output io.Writer, additionalAbortChecks, measureTime bool) Compiler {
	name := "main"
	compiler := NewGoCompiler(name, name, topLevelGoCompilerMode, loc, checker, NewGlobalData(), output)
	compiler.measureTime = measureTime
	compiler.test = c.test
	compiler.Errors = errors
	return compiler
}

func (c *GoCompiler) InitMainCompiler(extensions []*ext.Extension) {
	c.registerGoPackageClause("main")

	c.registerGoImport("github.com/elk-language/elk/ini", "_")
	c.registerGoImport("github.com/elk-language/elk", "")
	c.registerGoImport("github.com/elk-language/elk/value", "")
	c.registerGoImport("github.com/elk-language/elk/vm", "")
	c.registerGoImport("github.com/elk-language/elk/value/symbol", "")

	if c.test {
		c.registerGoImport("github.com/elk-language/elk/ext/std/test", "test")
	}

	// noops to stop Go from complaining about unused imports
	c.emitPackage("var _ = symbol.C_Value\n")
	c.emitPackage("var _ = vm.New\n")
	c.emitPackage("var _ = value.Truthy\n\n")

	if len(extensions) == 0 {
		c.emitPackage("func init() { elk.InitNative() }\n\n")
	} else {
		c.emitPackage("func init() {\n")
		c.emitPackage("  elk.InitNative()\n")
		for i, extension := range extensions {
			imp := c.registerGoImport(extension.GoPackagePath, fmt.Sprintf("ext%d", i))
			c.emitPackage("  %s.%s()\n", imp.name, extension.RuntimeInitFuncName)
		}
		c.emitPackage("}\n\n")
	}
}

func (c *GoCompiler) InitGlobalEnv() Compiler {
	name := "initGlobalEnv"
	envCompiler := NewGoCompiler(name, name, topLevelGoCompilerMode, c.loc, c.checker, c.globalData, c.output)
	envCompiler.SetParent(c)
	envCompiler.Errors = c.Errors
	envCompiler.compileGlobalEnv()

	return envCompiler
}

func (c *GoCompiler) FinishGlobalEnvCompiler() {
	if c.buff.Len() == 0 {
		return
	}

	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "func initGlobalEnv() () {\n")
	c.compileAllLocalsTo(&funcBuffer)
	c.emitPrependBytes(funcBuffer.Bytes())
	c.emit("}")

	c.parent.emit("\ninitGlobalEnv()\n")
}

func (c *GoCompiler) InitMethodCompiler(location *position.Location) (Compiler, int) {
	name := "methodDefinitions"
	methodCompiler := NewGoCompiler(name, name, topLevelGoCompilerMode, c.loc, c.checker, c.globalData, c.output)
	methodCompiler.Errors = c.Errors
	methodCompiler.SetParent(c)

	return methodCompiler, 0
}

func (c *GoCompiler) CompileMethods(location *position.Location, execOffset int) {
	c.registerGoLocal("class", value.FetchGoType("*value.Class"))
	c.compileMethodsWithinModule(c.checker.Env().Root, location)

	if c.buff.Len() == 0 {
		return
	}

	c.parent.emit("\nmethodDefinitions()\n")

	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "func methodDefinitions() {\n")
	c.compileAllLocalsTo(&funcBuffer)
	c.emitPrependBytes(funcBuffer.Bytes())
	c.emit("}\n")
}

func (c *GoCompiler) InitIvarIndicesCompiler(location *position.Location) (Compiler, int) {
	name := "ivarIndices"
	ivarCompiler := NewGoCompiler(name, name, topLevelGoCompilerMode, c.loc, c.checker, c.globalData, c.output)
	ivarCompiler.Errors = c.Errors
	ivarCompiler.SetParent(c)

	return ivarCompiler, 0
}

func (c *GoCompiler) FinishIvarIndicesCompiler(location *position.Location, execOffset int) Compiler {
	if c.buff.Len() == 0 {
		return c.parent
	}

	if c.parent != nil {
		c.parent.emit("\nivarIndices(thread)\n")
	}

	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "func ivarIndices(thread *vm.Thread) {\n")
	c.compileAllLocalsTo(&funcBuffer)
	c.emitPrependBytes(funcBuffer.Bytes())
	c.emit("}\n")

	return c.parent
}

func (c *GoCompiler) CompileConstantDeclaration(node *ast.ConstantDeclarationNode, namespace types.Namespace, constName symbol.Symbol) {
	fullConstName := c.getFullConstName(namespace.Name(), constName.String())
	elkType := c.typeOf(node)
	goType := c.elkTypeToGoType(elkType, false)
	if node.Initialiser.IsStatic() {
		val := resolve(node.Initialiser, c.checker)
		if val.IsSmallInt() {
			goType = value.FetchGoType("value.SmallInt")
		}
	}
	goIdent := fmt.Sprintf("const%d", c.globalData.native.constantCache.Len())
	goLocal := newGoLocal(goIdent, goType, "")
	c.globalData.native.constantCache.SetUnsafe(
		fullConstName,
		&nativeConstant{
			fullName:  fullConstName,
			name:      constName,
			elkType:   elkType,
			goLocal:   goLocal,
			node:      node,
			namespace: namespace,
		},
	)
}

func (c *GoCompiler) compileConstantInit(nativeConst *nativeConstant) {
	namespace := nativeConst.namespace
	node := nativeConst.node
	constName := nativeConst.name
	goLocal := nativeConst.goLocal
	fullConstName := nativeConst.fullName

	c.registerGoLocal("namespace", goValueType)
	c.emit("\n")
	switch n := namespace.(type) {
	case *types.SingletonClass:
		attachedObjectConst := c.emitGetConst(value.ToSymbol(n.AttachedObject.Name()), types.Any{})
		c.emit("namespace = value.Ref((%s).SingletonClass())\n", attachedObjectConst.fetchValue())
	default:
		namespaceConst := c.emitGetConst(value.ToSymbol(n.Name()), types.Any{})
		c.emit("namespace = %s\n", c.convertValueToWiderType(namespaceConst).fetchValue())
	}

	c.emit("self = namespace\n")

	init := c.convertValueToNarrowerType(
		c.compileExpression(node.Initialiser, false),
	)

	constNameSymbol := c.emitSymbol(constName.String())
	c.emitPackage("var %s %s // const %s: %s, loc: %s\n", goLocal.name, goLocal.goType, fullConstName, types.Inspect(nativeConst.elkType), node.Location().String())
	c.emitAssignGoLocal(goLocal, init)

	c.emit(
		"value.AddConstant(namespace, %s, %s)\n",
		constNameSymbol,
		c.convertValueToWiderType(
			newGoValue(goLocal.name, init.elkType, init.goType),
		).fetchValue(),
	)
}

func (c *GoCompiler) getFullConstName(namespaceName, constName string) string {
	if namespaceName == "Root" {
		return constName
	}

	return fmt.Sprintf("%s::%s", namespaceName, constName)
}

func (c *GoCompiler) CompileMethodBody(node *ast.MethodDefinitionNode, name value.Symbol) Compiler {
	if node.IsGenerator() || node.IsAsync() {
		return c.CompileBytecodeMethodBody(node, name)
	}

	var mode goMode
	if node.IsSetter() {
		mode = setterMethodGoCompilerMode
	} else if identifierToName(node.Name) == symbol.ReservedIdentifierName("init") {
		mode = initMethodGoCompilerMode
	} else {
		mode = methodGoCompilerMode
	}

	method := c.typeOf(node).(*types.Method)

	elkName := method.NamespacedName()
	goMethod := c.registerElkMethodName(elkName, false)

	methodCompiler := NewGoCompiler(elkName, goMethod.ident, mode, node.Location(), c.checker, c.globalData, c.output)
	methodCompiler.isGenerator = node.IsGenerator()
	methodCompiler.isAsync = node.IsAsync()
	methodCompiler.Errors = c.Errors
	methodCompiler.method = method
	methodCompiler.goMethod = goMethod
	goMethod.compiler = methodCompiler
	methodType := c.typeOf(node).(*types.Method)
	methodCompiler.hasDefer = methodType.HasDefer()
	methodCompiler.compileMethodBody(node.Parameters, node.Body, method.ReturnType, node.Location())

	return methodCompiler
}

func (c *GoCompiler) CompileBytecodeMethodBody(node *ast.MethodDefinitionNode, name value.Symbol) Compiler {
	var mode bytecodeCompilerMode
	if node.IsSetter() {
		mode = setterMethodBytecodeCompilerMode
	} else if identifierToName(node.Name) == symbol.ReservedIdentifierName("init") {
		mode = initMethodBytecodeCompilerMode
	} else {
		mode = methodBytecodeCompilerMode
	}

	method := c.typeOf(node).(*types.Method)

	elkName := method.NamespacedName()
	c.registerElkMethodName(elkName, true)

	methodCompiler := NewBytecodeCompiler(name.String(), mode, node.Location(), c.checker, c.globalData)
	methodCompiler.isGenerator = node.IsGenerator()
	methodCompiler.isAsync = node.IsAsync()
	methodCompiler.Errors = c.Errors
	methodType := c.typeOf(node).(*types.Method)
	methodCompiler.hasDefer = methodType.HasDefer()
	methodCompiler.compileMethodBody(node.Location(), node.Parameters, node.Body)

	return methodCompiler
}

type nativeFile struct {
	fileName string
	goIdent  string
	compiled bool
}

func newNativeFile(fileName string, goIdent string) *nativeFile {
	return &nativeFile{
		fileName: fileName,
		goIdent:  goIdent,
	}
}

type nativeGlobalData struct {
	bigFloatCache        *concurrent.Map[string, *nativeBigFloat]
	bigIntCache          *concurrent.Map[string, *nativeBigInt]
	symbolCache          *concurrent.Map[string, *nativeSymbol]
	valueCache           *concurrent.Map[string, *nativeValue]
	methodCache          *concurrent.OrderedMap[string, *nativeMethod]
	constantCache        *concurrent.OrderedMap[string, *nativeConstant]
	goImports            *concurrent.OrderedMap[string, *goImportEntry]
	files                *concurrent.Map[string, *nativeFile]
	namespaceBodyCounter atomic.Int64 // Number of namespace bodies already compiled
	closureCounter       atomic.Int64 // Number of closures already compiled
}

func newNativeGlobalData() *nativeGlobalData {
	return &nativeGlobalData{
		bigFloatCache: concurrent.NewMap[string, *nativeBigFloat](),
		bigIntCache:   concurrent.NewMap[string, *nativeBigInt](),
		symbolCache:   concurrent.NewMap[string, *nativeSymbol](),
		valueCache:    concurrent.NewMap[string, *nativeValue](),
		methodCache:   concurrent.NewOrderedMap[string, *nativeMethod](),
		constantCache: concurrent.NewOrderedMap[string, *nativeConstant](),
		goImports:     concurrent.NewOrderedMap[string, *goImportEntry](),
		files:         concurrent.NewMap[string, *nativeFile](),
	}
}

type nativeCall struct {
	method *nativeMethod
}

func newNativeCall(method *nativeMethod) *nativeCall {
	return &nativeCall{
		method: method,
	}
}

// Compiles Elk source code to Go source code.
type GoCompiler struct {
	Errors                *diagnostic.SyncDiagnosticList
	elkName               string
	goName                string
	method                *types.Method
	goMethod              *nativeMethod
	scopes                nativeElkScopes
	output                io.Writer
	parent                *GoCompiler
	buff                  *bytes.Buffer // inner function code
	packageBuff           *bytes.Buffer // package level code
	checker               types.Checker
	loc                   *position.Location
	mode                  goMode
	children              concurrent.Slice[*GoCompiler]
	goScopes              goScopes
	loopInfo              []*nativeLoopInfo
	catchInfo             []*nativeCatchInfo
	nativeCallsToOptimise []*nativeCall
	globalData            *GlobalData
	file                  *nativeFile
	callFrameStartOffset  int // call frame definition start offset
	callFrameEndOffset    int // call frame definition end offset
	goLabelCounter        int
	loopCounter           int // increments when a loop is entered, does not decrement ever
	tmpLocalCounter       int
	lastElkLocalIndex     int
	callCacheCounter      int
	currentLineNumber     int
	closureLevel          int // nesting level of the closure
	measureTime           bool
	test                  bool
	isGenerator           bool
	isAsync               bool
	unhygienic            bool
	hasDefer              bool
	unoptimisableError    bool
	optimisedNativeCalls  bool
}

func NewGoCompiler(elkName string, goName string, mode goMode, loc *position.Location, checker types.Checker, globalData *GlobalData, output io.Writer) *GoCompiler {
	return &GoCompiler{
		elkName:           elkName,
		goName:            goName,
		mode:              mode,
		packageBuff:       &bytes.Buffer{},
		buff:              &bytes.Buffer{},
		Errors:            diagnostic.NewSyncDiagnosticList(),
		scopes:            nativeElkScopes{newNativeElkScope(defaultNativeElkScopeType)}, // start with an empty set for the 0th scope
		goScopes:          []*goLocalTable{ds.NewOrderedMap[string, *goLocal]()},
		lastElkLocalIndex: -1,
		globalData:        globalData,
		checker:           checker,
		output:            output,
		loc:               loc,
	}
}

func (c *GoCompiler) Parent() Compiler {
	if c.parent == nil {
		return nil
	}
	return c.parent
}

func (c *GoCompiler) Bytecode() *vm.BytecodeFunction {
	panic("cannot get bytecode from a GoCompiler")
}

func (c *GoCompiler) Method() value.Method {
	return (*GoSourceMethod)(c)
}

// Write the accumulated source code to the main buffer.
func (c *GoCompiler) Flush() {
	c.flushImport()
	c.output.Write([]byte("\n"))
	c.flushPackage()
	c.output.Write([]byte("\n"))
	c.flushInner()
}

func (c *GoCompiler) flushImport() {
	imports := c.globalData.native.goImports
	if imports.Len() == 0 {
		return
	}

	if packageEntry, ok := imports.GetUnsafe(""); ok {
		// special case, package name
		fmt.Fprintf(c.output, "package %s\n\n", packageEntry.name)
	}

	fmt.Fprint(c.output, "import (")
	for _, importEntry := range imports.Map.All() {
		if importEntry.path == "" {
			continue
		}

		if importEntry.name != "" {
			fmt.Fprintf(c.output, "%s ", importEntry.name)
		}
		fmt.Fprintf(c.output, "%q\n", importEntry.path)
	}
	fmt.Fprint(c.output, ")\n")

	imports.ClearUnsafe()
}

func (c *GoCompiler) flushPackage() {
	c.output.Write(c.packageBuff.Bytes())
	c.output.Write([]byte("\n"))
	c.packageBuff.Reset()

	for _, child := range c.children.Slice {
		child.flushPackage()
	}
}

func (c *GoCompiler) flushInner() {
	c.output.Write(c.buff.Bytes())
	c.output.Write([]byte("\n"))
	c.packageBuff.Reset()

	for _, child := range c.children.Slice {
		child.flushInner()
	}
}

func (c *GoCompiler) SetParent(parent Compiler) {
	if parent == nil {
		return
	}

	p := parent.(*GoCompiler)
	c.parent = p
	p.children.Append(c)
}

func (c *GoCompiler) addLoopInfo(elkLabel string, resultVar *goLocal, returnsValFromLastIteration bool, hasContinueLabel bool) *nativeLoopInfo {
	goLoopLabel := newGoLabel(fmt.Sprintf("loop%d", c.loopCounter), false)

	var continueGoLabel *goLabel
	if hasContinueLabel {
		continueGoLabel = newGoLabel(fmt.Sprintf("cnt%d", c.loopCounter), false)
	}
	info := newNativeLoopInfo(
		elkLabel,
		goLoopLabel,
		continueGoLabel,
		resultVar,
		returnsValFromLastIteration,
	)
	c.loopInfo = append(
		c.loopInfo,
		info,
	)

	return info
}

func (c *GoCompiler) findLoopInfo(label string, location *position.Location) *nativeLoopInfo {
	if len(c.loopInfo) < 1 {
		c.addFailure(
			"cannot jump with `break` or `continue` outside of a loop",
			location,
		)
		return nil
	}

	if label == "" {
		// if there is no label, choose the closest enclosing loop
		return c.loopInfo[len(c.loopInfo)-1]
	}

	for _, currentJumpSet := range c.loopInfo {
		if currentJumpSet.elkLabel == label {
			return currentJumpSet
		}
	}

	c.addFailure(
		fmt.Sprintf("label $%s does not exist or is not attached to an enclosing loop", label),
		location,
	)
	return nil
}

func (c *GoCompiler) findLoopInfoAndGatherCatchInfo(label string, location *position.Location) (*nativeLoopInfo, []*nativeCatchInfo) {
	if len(c.loopInfo) < 1 {
		c.addFailure(
			"cannot jump with `break` or `continue` outside of a loop",
			location,
		)
		return nil, nil
	}

	var catchInfoSlice []*nativeCatchInfo
	if label == "" {
		// if there is no label, choose the closest enclosing loop
		for _, scope := range slices.Backward(c.scopes) {
			switch scope.typ {
			case loopNativeElkScopeType:
				return scope.loopInfo, catchInfoSlice
			case catchNativeElkScopeType:
				catchInfoSlice = append(catchInfoSlice, scope.catchInfo)
			}
		}

		panic("no loop info")
	}

	for _, scope := range slices.Backward(c.scopes) {
		switch scope.typ {
		case loopNativeElkScopeType:
			if scope.loopInfo.elkLabel == label {
				return scope.loopInfo, catchInfoSlice
			}
		case catchNativeElkScopeType:
			catchInfoSlice = append(catchInfoSlice, scope.catchInfo)
		}
	}

	c.addFailure(
		fmt.Sprintf("label $%s does not exist or is not attached to an enclosing loop", label),
		location,
	)
	return nil, nil
}

func (c *GoCompiler) popLoopInfo() {
	c.loopInfo = c.loopInfo[:len(c.loopInfo)-1]
}

func (c *GoCompiler) addCatchInfo(goLabel *goLabel, finallyData *nativeFinallyData) *nativeCatchInfo {
	info := newNativeCatchInfo(
		goLabel,
		finallyData,
	)

	c.catchInfo = append(
		c.catchInfo,
		info,
	)

	return info
}

func (c *GoCompiler) popCatchInfo() {
	c.catchInfo = c.catchInfo[:len(c.catchInfo)-1]
}

func (c *GoCompiler) registerGoLocal(name string, goType *value.GoType) *goLocal {
	return c.registerGoLocalWithComment(name, goType, "")
}

func (c *GoCompiler) registerGoLocalWithComment(name string, goType *value.GoType, comment string) *goLocal {
	return c.registerGoLocalWithScope(c.goScopes.first(), name, goType, comment)
}

func (c *GoCompiler) registerCurrentGoLocal(name string, goType *value.GoType) *goLocal {
	return c.registerCurrentGoLocalWithComment(name, goType, "")
}

func (c *GoCompiler) registerCurrentGoLocalWithComment(name string, goType *value.GoType, comment string) *goLocal {
	return c.registerGoLocalWithScope(c.goScopes.last(), name, goType, comment)
}

func (c *GoCompiler) registerGoLocalWithScope(scope *goLocalTable, name string, goType *value.GoType, comment string) *goLocal {
	if local, exists := scope.GetOk(name); exists {
		return local
	}
	local := newGoLocal(name, goType, comment)
	scope.Set(name, local)
	return local
}

func (c *GoCompiler) compileGlobalEnv() {
	env := c.checker.Env()
	c.compileModuleDefinition(env.Root, env.Root, value.ToSymbol("Root"), "Root")

	c.registerGoLocal("parentNamespace", goValueType)
	c.registerGoLocal("namespace", goValueType)

	c.registerGoLocal("class", value.FetchGoType("*value.Class"))
	c.registerGoLocal("superclass", value.FetchGoType("*value.Class"))
	c.registerGoLocal("mixin", value.FetchGoType("*value.Mixin"))
}

// Entry point for compiling the body of a method.
func (c *GoCompiler) compileMethodBody(parameters []ast.ParameterNode, body []ast.StatementNode, returnType types.Type, loc *position.Location) {
	c.compileMethodFuncLiteralWithNativeArgsBody(parameters, body, returnType, loc)
	c.callFrameStartOffset += c.packageBuff.Len()
	c.callFrameEndOffset += c.packageBuff.Len()
	c.emitPackageBytes(c.buff.Bytes())
	c.buff.Reset()

	c.emit("func(thread *vm.Thread, args []value.Value) (value.Value, value.Value) {\n")
	c.emit("result, err := %s(thread, args[0]", c.goName)

	for i, param := range parameters {
		p := param.(*ast.MethodParameterNode)
		paramType := c.typeOf(p).(*types.Parameter)
		typ := paramType.Type

		argVal := newGoValue(
			fmt.Sprintf("args[%d]", i+1),
			typ,
			goValueType,
		)
		if p.Initialiser != nil {
			c.emit(", %s", argVal.value)
		} else {
			c.emit(", %s", c.convertValueToNarrowerType(argVal).value)
		}
	}

	c.emit(")\n")

	returnVal := newGoValue(
		"result",
		returnType,
		c.elkTypeToGoType(returnType, false),
	)
	c.emit("return %s, err", c.convertValueToWiderType(returnVal).fetchValue())

	c.emit("}")
}

func (c *GoCompiler) compileMethodFuncLiteralWithNativeArgsBody(parameters []ast.ParameterNode, body []ast.StatementNode, returnType types.Type, loc *position.Location) {
	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "func %s(thread *vm.Thread, self value.Value", c.goName)

	self := c.registerGoLocal("self", goValueType)
	self.predefined = true

	goReturnType := c.elkTypeToGoType(returnType, false)
	errVal := c.registerGoLocal("err", goValueType)
	errVal.predefined = true

	result := c.registerGoLocal("result", goReturnType)
	result.predefined = true

	returnVal := c.compileWithDefer(
		func() *goValue {
			for _, param := range parameters {
				p := param.(*ast.MethodParameterNode)
				pSpan := p.Location()

				pName := identifierToName(p.Name)
				paramType := c.typeOf(p).(*types.Parameter)
				typ := paramType.Type
				local := c.defineLocal(pName, typ, c.elkTypeToGoType(typ, false), pSpan)
				if local == nil {
					return errGoValue
				}

				localName := local.goIdent()
				if p.Initialiser != nil {
					argName := fmt.Sprintf("arg_%s", localName)
					fmt.Fprintf(&funcBuffer, ", %s value.Value", argName)

					c.emit("if (%s).IsUndefined() {\n", argName)
					val := c.compileExpression(p.Initialiser, false)
					c.emitAssignGoLocal(local.goLocal, val)
					c.emit("} else {\n")

					argVal := newGoValue(
						argName,
						typ,
						goValueType,
					)
					c.emitAssignGoLocal(local.goLocal, argVal)
					c.emit("}\n")
				} else {
					local.goLocal.predefined = true
					fmt.Fprintf(&funcBuffer, ", %s %s", localName, local.goLocal.goType.String())
				}

				if p.SetInstanceVariable {
					val := c.convertValueToWiderType(
						newGoValue(
							localName,
							local.elkType,
							local.goLocal.goType,
						),
					)
					c.emitSetInstanceVariable(value.ToSymbol(pName), val)
					val.markFree()
				}
			}

			c.emitAddCallFrame(loc)
			return c.compileStatements(body, false)
		},
		returnType,
		false,
	)

	c.emitReturn(c.methodReturnValue(returnVal))

	fmt.Fprintf(&funcBuffer, ") (result %s, err value.Value) { // method: %s, loc: %s\n", goReturnType, types.Inspect(c.method), loc.String())
	c.compileAllLocalsTo(&funcBuffer)
	c.callFrameStartOffset += funcBuffer.Len()
	c.callFrameEndOffset += funcBuffer.Len()
	c.emitPrependBytes(funcBuffer.Bytes())
	c.emit("\n}\n")
}

func (c *GoCompiler) optimiseNativeCalls() bool {
	if c.optimisedNativeCalls || c.unoptimisableError {
		return true
	}

	for _, nativeCall := range c.nativeCallsToOptimise {
		if !nativeCall.method.optimiseNativeCalls() {
			return false
		}
	}

	var originalBytes []byte
	if c.mode == closureGoCompilerMode {
		originalBytes = c.buff.Bytes()
	} else {
		originalBytes = c.packageBuff.Bytes()
	}

	var newBuff bytes.Buffer
	newBuff.Write(originalBytes[:c.callFrameStartOffset])
	newBuff.Write(originalBytes[c.callFrameEndOffset:])

	if c.mode == closureGoCompilerMode {
		c.buff = &newBuff
	} else {
		c.packageBuff = &newBuff
	}

	c.optimisedNativeCalls = true
	return true
}

func (c *GoCompiler) compileClosureLiteralNode(node *ast.ClosureLiteralNode, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	typ := c.typeOf(node)
	closureId := c.globalData.native.closureCounter.Add(1) - 1
	closureCompiler := NewGoCompiler("<closure>", fmt.Sprintf("fn_cl%d", closureId), closureGoCompilerMode, node.Location(), c.checker, c.globalData, c.output)
	closureCompiler.closureLevel = c.closureLevel + 1
	closureCompiler.parent = c
	closureCompiler.Errors = c.Errors
	closureType := typ.(*types.Callable)
	closureCompiler.hasDefer = closureType.Body.HasDefer()

	tmp := c.defineTmpGoLocal(value.FetchGoType("*vm.NativeClosure"))
	closureCompiler.compileClosureFuncLiteralBody(node.Parameters, node.Body, closureType, closureType.Body.ReturnType, node.Lambda, tmp, node.Location())
	closureCompiler.optimiseNativeCalls()

	c.emitPackageBytes(closureCompiler.packageBuff.Bytes())
	c.emitBytes(closureCompiler.buff.Bytes())

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileDeferExpressionNode(node *ast.DeferExpressionNode) *goValue {
	closureId := c.globalData.native.closureCounter.Add(1) - 1
	closureCompiler := NewGoCompiler("<defer>", fmt.Sprintf("fn_cl%d", closureId), deferGoCompilerMode, node.Location(), c.checker, c.globalData, c.output)
	closureCompiler.closureLevel = c.closureLevel + 1
	closureCompiler.parent = c
	closureCompiler.Errors = c.Errors
	closureCompiler.hasDefer = node.HasDefer

	tmp := c.defineTmpGoLocal(value.FetchGoType("func(*vm.Thread) value.Value"))
	closureCompiler.compileDeferExpressionBody(node.Expression, tmp, node.Location())

	c.emitPackageBytes(closureCompiler.packageBuff.Bytes())
	c.emitBytes(closureCompiler.buff.Bytes())

	c.emit("%[1]s = append(%[1]s, %s)\n", deferFnsVarName, tmp.name)
	tmp.markFree()

	return nilGoValue
}

type goSelectCase struct {
	expression   ast.ExpressionNode
	direction    reflect.SelectDir
	channelValue *goValue
	pushedValue  *goValue
	scope        *nativeElkScope
	body         []ast.StatementNode
}

func (c *goSelectCase) markFree() {
	if c.channelValue != nil {
		c.channelValue.markFree()
	}
	if c.pushedValue != nil {
		c.pushedValue.markFree()
	}
}

func newGoSelectCase(scope *nativeElkScope, expr ast.ExpressionNode, body []ast.StatementNode, dir reflect.SelectDir, chanVal *goValue, pushedVal *goValue) *goSelectCase {
	return &goSelectCase{
		scope:        scope,
		expression:   expr,
		body:         body,
		direction:    dir,
		channelValue: chanVal,
		pushedValue:  pushedVal,
	}
}

func newGoSelectReceiveCase(scope *nativeElkScope, expr ast.ExpressionNode, body []ast.StatementNode, chanVal *goValue) *goSelectCase {
	return &goSelectCase{
		scope:        scope,
		expression:   expr,
		body:         body,
		direction:    reflect.SelectRecv,
		channelValue: chanVal,
	}
}

func newGoSelectDefaultCase(scope *nativeElkScope, body []ast.StatementNode) *goSelectCase {
	return &goSelectCase{
		scope:     scope,
		body:      body,
		direction: reflect.SelectDefault,
	}
}

func newGoSelectSendCase(scope *nativeElkScope, expr ast.ExpressionNode, body []ast.StatementNode, chanVal *goValue, pushedVal *goValue) *goSelectCase {
	return &goSelectCase{
		scope:        scope,
		expression:   expr,
		body:         body,
		direction:    reflect.SelectSend,
		channelValue: chanVal,
		pushedValue:  pushedVal,
	}
}

func (c *GoCompiler) compileSelectCaseValues(expression ast.ExpressionNode, body []ast.StatementNode) *goSelectCase {
exprSwitch:
	switch expr := expression.(type) {
	case *ast.MacroArgumentNode:
		expression = expr.Expression
		goto exprSwitch
	case nil:
		return newGoSelectDefaultCase(nil, body)
	case *ast.UnaryExpressionNode:
		if expr.Op.Type != token.LBITSHIFT {
			panic(fmt.Sprintf("invalid unary op in select case: %s", expr.Op.String()))
		}

		scope := c.enterScope(defaultNativeElkScopeType)
		defer c.leaveScope()

		return newGoSelectReceiveCase(
			scope,
			expr,
			body,
			c.wrapValueInTmpGoLocalVal(
				c.convertValueToAnyChannel(
					c.compileExpression(expr.Right, false),
				),
			),
		)
	case *ast.AssignmentExpressionNode:
		switch expr.Op.Type {
		case token.EQUAL_OP, token.COLON_EQUAL, token.COLON_COLON_EQUAL:
		default:
			panic(fmt.Sprintf("invalid select case assignment operator: %s", expr.Op.Type.String()))
		}
		result := c.compileSelectCaseValues(expr.Right, body)
		result.expression = expr
		return result
	case *ast.VariableDeclarationNode:
		if expr.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		return c.compileSelectCaseValues(expr.Initialiser, body)
	case *ast.ValueDeclarationNode:
		if expr.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		result := c.compileSelectCaseValues(expr.Initialiser, body)
		result.expression = expr
		return result
	case *ast.VariablePatternDeclarationNode:
		if expr.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		result := c.compileSelectCaseValues(expr.Initialiser, body)
		result.expression = expr
		return result
	case *ast.ValuePatternDeclarationNode:
		if expr.Initialiser == nil {
			panic("select case variable must be initialised: %s")
		}
		result := c.compileSelectCaseValues(expr.Initialiser, body)
		result.expression = expr
		return result
	case *ast.BinaryExpressionNode:
		if expr.Op.Type != token.LBITSHIFT {
			panic(fmt.Sprintf("invalid binary op in select case: %s", expr.Op.String()))
		}
		scope := c.enterScope(defaultNativeElkScopeType)
		defer c.leaveScope()

		return newGoSelectSendCase(
			scope,
			expr,
			body,
			c.wrapValueInTmpGoLocalVal(
				c.convertValueToAnyChannel(
					c.compileExpression(expr.Left, false),
				),
			),
			c.convertValueToWiderType(
				c.compileExpression(expr.Right, false),
			),
		)
	default:
		panic(fmt.Sprintf("invalid select case expression: %T", expr))
	}
}

func (c *GoCompiler) convertValueToAnyChannel(val *goValue) *goValue {
	narrowVal := c.convertValueToNarrowerType(val)
	switch narrowVal.goType.Name {
	case "value.Channel", "value.AnyChannel", "value.ReadChannel", "value.WriteChannel",
		"*value.ChannelOfValue", "*value.ReadChannelOfValue", "*value.WriteChannelOfValue",
		"*value.NativeChannel", "*value.NativeReadChannel", "*vm.NativeWriteChannel",
		"*value.NativeTransformerChannel", "*value.NativeTransformerReadChannel", "*value.NativeTransformerWriteChannel":
		return narrowVal
	default:
		wider := c.convertValueToWiderType(val)
		return wider.newGoValue(
			fmt.Sprintf("(%s).AsReference().(value.AnyChannel)", wider.value),
			wider.elkType,
			value.FetchGoType("value.AnyChannel"),
		)
	}
}

func (c *GoCompiler) compileSelectCaseStruct(caseValue *goSelectCase) {
	switch caseValue.direction {
	case reflect.SelectRecv:
		c.emit("{\n")
		c.emit("  Chan: reflect.ValueOf(%s.NativeChannelAny()),\n", caseValue.channelValue.value)
		c.emit("	Dir:  reflect.SelectRecv,\n")
		c.emit("},\n")
	case reflect.SelectSend:
		c.emit("{\n")
		c.emit("  Chan: reflect.ValueOf(%s.NativeChannelAny()),\n", caseValue.channelValue.value)
		c.emit("  Send: reflect.ValueOf(value.NormaliseSentValueToChannel(%s, %s)),\n", caseValue.channelValue.value, caseValue.pushedValue.value)
		c.emit("	Dir:  reflect.SelectSend,\n")
		c.emit("},\n")
	case reflect.SelectDefault:
		c.emit("{\n")
		c.emit("	Dir:  reflect.SelectDefault,\n")
		c.emit("},\n")
	default:
		panic(fmt.Sprintf("invalid select case direction: %d\n", caseValue.direction))
	}
}

func (c *GoCompiler) compileSelectCaseBody(caseValue *goSelectCase, i int, selectResultTmp *goLocal) {
	if caseValue.scope != nil {
		c.addScope(caseValue.scope)
		defer c.leaveScope()
	}

	expression := caseValue.expression
exprSwitch:
	switch expr := expression.(type) {
	case *ast.MacroArgumentNode:
		expression = expr.Expression
		goto exprSwitch
	case nil:
		c.compileSimpleSelectCaseBody(caseValue, i)
	case *ast.UnaryExpressionNode:
		c.compileSimpleSelectCaseBody(caseValue, i)
	case *ast.AssignmentExpressionNode:
		c.compileSelectCaseAssignmentBody(expr, caseValue, i, selectResultTmp)
	case *ast.VariablePatternDeclarationNode:
		c.compileSelectCaseLocalPatternDeclarationBody(expr.Pattern, expr.Initialiser, caseValue, i, selectResultTmp)
	case *ast.ValuePatternDeclarationNode:
		c.compileSelectCaseLocalPatternDeclarationBody(expr.Pattern, expr.Initialiser, caseValue, i, selectResultTmp)
	case *ast.VariableDeclarationNode:
		c.compileSelectCaseLocalDeclarationBody(expr.Name, expr.Initialiser, caseValue, i, selectResultTmp)
	case *ast.ValueDeclarationNode:
		c.compileSelectCaseLocalDeclarationBody(expr.Name, expr.Initialiser, caseValue, i, selectResultTmp)
	case *ast.BinaryExpressionNode:
		c.compileSimpleSelectCaseBody(caseValue, i)
	default:
		panic(fmt.Sprintf("invalid select case direction: %d\n", caseValue.direction))
	}
}

func (c *GoCompiler) compileSimpleSelectCaseBody(caseValue *goSelectCase, i int) {
	c.emit("case %d:\n", i)
	c.compileStatements(caseValue.body, true)
}

func (c *GoCompiler) emitChannelPopValueHandler(localName string, elkType types.Type, caseValue *goSelectCase, selectResultTmp *goLocal) {
	c.emitSetLocal(
		localName,
		newGoValue(
			fmt.Sprintf("%s.Result(%s)", selectResultTmp.name, caseValue.channelValue.value),
			elkType,
			value.FetchGoType("value.Result"),
		),
	)
}

func (c *GoCompiler) emitChannelPopResultValueHandler(elkType types.Type, caseValue *goSelectCase, selectResultTmp *goLocal) *goValue {
	resultTmp := c.defineTmpGoLocal(value.FetchGoType("value.Result"))
	c.emitAssignGoLocal(
		resultTmp,
		newGoValue(
			fmt.Sprintf("%s.Result(%s)", selectResultTmp.name, caseValue.channelValue.value),
			elkType,
			value.FetchGoType("value.Result"),
		),
	)

	return newGoValueWithLocal(
		resultTmp,
		elkType,
		false,
	)
}

func (c *GoCompiler) compileSelectCaseAssignmentBody(node *ast.AssignmentExpressionNode, caseValue *goSelectCase, i int, selectResultTmp *goLocal) {
	c.emit("case %d:\n", i)

	name := identifierToName(node.Left.(ast.IdentifierNode))
	switch node.Op.Type {
	case token.EQUAL_OP:
	case token.COLON_EQUAL:
		typ := c.typeOf(node.Left)
		goType := c.elkTypeToGoType(typ, false)
		c.defineLocal(
			name,
			typ,
			goType,
			node.Left.Location(),
		)
	case token.COLON_COLON_EQUAL:
		typ := c.typeOf(node.Left)
		goType := c.elkTypeToGoType(typ, false)
		c.defineLocal(
			name,
			typ,
			goType,
			node.Left.Location(),
		)
	default:
		panic(fmt.Sprintf("invalid select case assignment operator: %s", node.Op.Type.String()))
	}

	c.emitChannelPopValueHandler(name, c.typeOf(node.Left), caseValue, selectResultTmp)
	c.compileStatements(caseValue.body, true)
}

func (c *GoCompiler) compileSelectCaseLocalPatternDeclarationBody(pattern ast.PatternNode, initNode ast.ExpressionNode, caseValue *goSelectCase, i int, selectResultTmp *goLocal) {
	c.emit("case %d:\n", i)

	unary := initNode.(*ast.UnaryExpressionNode)

	val := c.emitChannelPopResultValueHandler(
		c.typeOf(unary),
		caseValue,
		selectResultTmp,
	)
	val.enableManualFree()
	patternResult := c.compilePattern(pattern, val)
	val.markFree()

	c.emit("if %s {\n", c.convertValueToNotBool(patternResult).fetchValue())
	c.emitThrow(
		newGoValue(
			"value.NewPatternNotMatchedInVariableDeclarationError()",
			c.checker.Std(symbol.C_Error),
			value.FetchGoType("*value.Object"),
		),
	)
	c.emit("}\n")

	c.compileStatements(caseValue.body, true)
}

func (c *GoCompiler) compileSelectCaseLocalDeclarationBody(localName ast.IdentifierNode, initNode ast.ExpressionNode, caseValue *goSelectCase, i int, selectResultTmp *goLocal) {
	c.emit("case %d:\n", i)

	unary := initNode.(*ast.UnaryExpressionNode)
	name := identifierToName(localName.(ast.IdentifierNode))
	typ := c.typeOf(unary)
	goType := c.elkTypeToGoType(typ, false)
	c.defineLocal(
		name,
		typ,
		goType,
		localName.Location(),
	)

	c.emitChannelPopValueHandler(name, typ, caseValue, selectResultTmp)
	c.compileStatements(caseValue.body, true)
}

func (c *GoCompiler) compileSelectExpressionNode(node *ast.SelectExpressionNode) *goValue {
	c.enterScope(defaultNativeElkScopeType)
	defer c.leaveScope()

	caseValues := make([]*goSelectCase, 0, len(node.Cases)+1)
	for _, selectCase := range node.Cases {
		caseValue := c.compileSelectCaseValues(selectCase.Expression, selectCase.Body)
		caseValues = append(caseValues, caseValue)
		defer caseValue.markFree()
	}
	if len(node.ElseBody) > 0 {
		caseValue := c.compileSelectCaseValues(nil, node.ElseBody)
		caseValues = append(caseValues, caseValue)
	}

	selectResultTmp := c.defineTmpGoLocal(value.FetchGoType("*vm.SelectResult"))
	defer selectResultTmp.markFree()

	c.registerGoImport("reflect", "")
	c.emit(
		"%s = vm.DoSelect([]reflect.SelectCase{\n",
		selectResultTmp.name,
	)
	c.emit("{\n")
	c.emit("  Chan: reflect.ValueOf(thread.Aborter.Context().Done()),\n")
	c.emit("	Dir:  reflect.SelectRecv,\n")
	c.emit("},\n")
	for _, caseValue := range caseValues {
		c.compileSelectCaseStruct(caseValue)
	}
	c.emit("})\n")

	c.emit("if %s.Err.IsNotUndefined() {\n", selectResultTmp.name)
	c.emitThrow(
		newGoValue(
			fmt.Sprintf("%s.Err", selectResultTmp.name),
			c.checker.Std(symbol.C_Error),
			goValueType,
		),
	)
	c.emit("}\n")

	c.emit("switch %s.ChosenCaseIndex {\n", selectResultTmp.name)
	for i, selectCase := range caseValues {
		c.compileSelectCaseBody(selectCase, i, selectResultTmp)
	}
	c.emit("}\n")

	return nilGoValue
}

func (c *GoCompiler) compileSwitchExpressionNode(node *ast.SwitchExpressionNode, valueIsIgnored bool) *goValue {
	endLabel := c.registerGoLabel()
	c.enterDefaultScope()
	typ := c.typeOf(node)
	_, resultVar := c.defineTmpGoLocalIfNotIgnored(c.elkTypeToGoType(typ, false), valueIsIgnored)
	val := c.wrapValueInTmpGoLocalVal(c.compileExpression(node.Value, false))
	defer val.markFree()

	for _, caseNode := range node.Cases {
		c.enterDefaultScope()
		patternResult := c.compilePattern(caseNode.Pattern, val)

		if patternResult.value == "value.True" {
			caseResult := c.compileStatements(caseNode.Body, valueIsIgnored)
			if !valueIsIgnored {
				c.emitAssignGoLocal(resultVar, caseResult)
			}
			c.emitGoto(endLabel)
		} else {
			c.emit("if %s {\n", c.convertValueToBool(patternResult).fetchValue())
			caseResult := c.compileStatements(caseNode.Body, valueIsIgnored)
			if !valueIsIgnored {
				c.emitAssignGoLocal(resultVar, caseResult)
			}
			c.emitGoto(endLabel)
			c.emit("}\n")
		}

		c.leaveScope()
	}

	elseResult := c.compileStatements(node.ElseBody, valueIsIgnored)
	if !valueIsIgnored {
		c.emitAssignGoLocal(resultVar, elseResult)
	}

	c.leaveScope()
	c.emitGoLabel(endLabel)
	if !valueIsIgnored {
		return newGoValueWithLocal(resultVar, typ, false)
	}
	return nilGoValue
}

func (c *GoCompiler) compileMatchExpressionNode(node *ast.MatchExpressionNode) *goValue {
	val := c.wrapValueInTmpGoLocalVal(c.compileExpression(node.Expression, false))
	defer val.markFree()

	return c.compilePattern(node.Pattern, val)
}

func (c *GoCompiler) compileGoExpressionNode(node *ast.GoExpressionNode, valueIsIgnored bool) *goValue {
	typ := c.typeOf(node)
	closureId := c.globalData.native.closureCounter.Add(1) - 1
	closureCompiler := NewGoCompiler("<closure>", fmt.Sprintf("fn_cl%d", closureId), closureGoCompilerMode, node.Location(), c.checker, c.globalData, c.output)
	closureCompiler.closureLevel = c.closureLevel + 1
	closureCompiler.parent = c
	closureCompiler.Errors = c.Errors
	closureCompiler.hasDefer = node.HasDefer

	closureTmp := c.defineTmpGoLocal(value.FetchGoType("*vm.NativeClosure"))
	closureCompiler.compileClosureFuncLiteralBody(nil, node.Body, typ, typ, true, closureTmp, node.Location())
	c.emitPackageBytes(closureCompiler.packageBuff.Bytes())
	c.emitBytes(closureCompiler.buff.Bytes())

	if valueIsIgnored {
		c.emit("thread.GoNative(%s)\n", closureTmp.name)
		closureTmp.markFree()
		return nilGoValue
	}

	threadTmp := c.defineTmpGoLocal(value.FetchGoType("*vm.Thread"))
	c.emit("%s = thread.GoNative(%s)\n", threadTmp.name, closureTmp.name)
	closureTmp.markFree()

	return newGoValueWithLocal(
		threadTmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileClosureFuncLiteralBody(parameters []ast.ParameterNode, body []ast.StatementNode, closureType types.Type, returnType types.Type, lambda bool, result *goLocal, loc *position.Location) {
	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "vm.NewNativeClosure(\n")
	fmt.Fprintf(&funcBuffer, "func(thread *vm.Thread, args []value.Value) (value.Value, value.Value) { // name: %s, sig: %s, loc: %s \n", c.goName, types.Inspect(closureType), loc.String())
	selfLocal := c.registerGoLocal("self", goValueType)
	selfLocal.predefined = true

	val := c.compileWithDefer(
		func() *goValue {
			for i, paramNode := range parameters {
				p := paramNode.(*ast.FormalParameterNode)
				pSpan := p.Location()

				pName := identifierToName(p.Name)
				param := c.typeOf(p).(*types.Parameter)
				paramType := param.Type
				local := c.defineLocal(pName, paramType, c.elkTypeToGoType(paramType, false), pSpan)
				if local == nil {
					return errGoValue
				}

				if p.Initialiser != nil {
					argVal := newGoValue(
						fmt.Sprintf("args[%d]", i),
						paramType,
						goValueType,
					)
					c.emit("if (%s).IsUndefined() {\n", argVal.value)
					val := c.compileExpression(p.Initialiser, false)
					c.emitAssignGoLocal(local.goLocal, val)
					c.emit("} else {\n")

					c.emitAssignGoLocal(local.goLocal, argVal)

					c.emit("}\n")
				} else {
					argVal := newGoValue(
						fmt.Sprintf("args[%d]", i),
						paramType,
						goValueType,
					)
					c.emitAssignGoLocal(local.goLocal, argVal)
				}
			}

			c.emitAddCallFrame(loc)
			return c.compileStatements(body, false)
		},
		returnType,
		false,
	)

	c.emitReturn(c.convertValueToWiderType(val).fetchValue())

	c.registerGoImport("github.com/elk-language/elk/position", "")

	c.compileAllLocalsTo(&funcBuffer)

	c.callFrameStartOffset += funcBuffer.Len()
	c.callFrameEndOffset += funcBuffer.Len()
	c.emitPrependBytes(funcBuffer.Bytes())

	hasUpvalues := c.hasUpvalues()
	if lambda && hasUpvalues {
		var scopeBuffer bytes.Buffer
		fmt.Fprintf(&scopeBuffer, "{\n")
		c.compileClosedUpvaluesTo(&scopeBuffer)
		fmt.Fprintf(&scopeBuffer, "%s = ", result.name)

		c.callFrameStartOffset += scopeBuffer.Len()
		c.callFrameEndOffset += scopeBuffer.Len()
		c.emitPrependBytes(scopeBuffer.Bytes())
	} else {
		var scopeBuffer bytes.Buffer
		fmt.Fprintf(&scopeBuffer, "%s = ", result.name)

		c.callFrameStartOffset += scopeBuffer.Len()
		c.callFrameEndOffset += scopeBuffer.Len()
		c.emitPrependBytes(scopeBuffer.Bytes())
	}

	c.emit("}, \n")
	c.emit("%d, \n", len(parameters))
	c.emit("position.NewLocation(%q, ", loc.FilePath)
	c.emit("position.NewSpan(")
	c.emit("position.New(%d, %d, %d),", loc.StartPos.ByteOffset, loc.StartPos.Line, loc.StartPos.Column)
	c.emit("position.New(%d, %d, %d)", loc.StartPos.ByteOffset, loc.StartPos.Line, loc.StartPos.Column)
	c.emit(")),\n)\n")

	if lambda && hasUpvalues {
		c.emit("}\n") // close scope
	}
}

func (c *GoCompiler) compileDeferExpressionBody(body ast.ExpressionNode, result *goLocal, loc *position.Location) {
	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "func(thread *vm.Thread) value.Value { // defer, loc: %s \n", loc.String())
	selfLocal := c.registerGoLocal("self", goValueType)
	selfLocal.predefined = true

	c.compileWithDefer(
		func() *goValue {
			c.emitAddCallFrame(loc)
			return c.compileExpression(body, true)
		},
		c.typeOf(body),
		true,
	)

	c.emitReturn("")

	c.compileAllLocalsTo(&funcBuffer)
	c.emitPrependBytes(funcBuffer.Bytes())

	var scopeBuffer bytes.Buffer
	fmt.Fprintf(&scopeBuffer, "%s = ", result.name)
	c.emitPrependBytes(scopeBuffer.Bytes())

	c.emit("}\n")
}

func (c *GoCompiler) compileAllFinally() {
	for _, scope := range slices.Backward(c.scopes) {
		switch scope.typ {
		case catchNativeElkScopeType:
			c.compileFinallyFromCatchInfo(scope.catchInfo)
		}
	}
}

func (c *GoCompiler) emitReturn(val string) {
	c.compileAllFinally()

	if c.goName == "main" {
		c.emit("return\n")
		return
	}

	switch c.mode {
	case topLevelGoCompilerMode:
	case setterMethodGoCompilerMode:
		scope := c.goScopes.last()
		firstArg := scope.Get("l0")
		result := newGoValueWithLocal(firstArg, c.method.ReturnType, false)
		val = c.methodReturnValue(result)
		c.emit("return %s, value.Undefined\n", val)
	case initMethodGoCompilerMode:
		c.emit("return self, value.Undefined\n")
	case deferGoCompilerMode:
		c.emit("return value.Undefined\n")
	default:
		c.emit("return %s, value.Undefined\n", val)
	}
}

func (c *GoCompiler) emitSetInstanceVariable(name value.Symbol, val *goValue) {
	self := c.checker.SelfType()

	switch self := self.(type) {
	case types.NamespaceWithIvarIndices:
		index := self.IvarIndices().GetIndex(name.Id)
		c.emitSetInstanceVariableByIndex(index, val)
	default:
		c.emitSetInstanceVariableByName(name, val)
	}
}

// Emit an instruction that sets the value of an instance variable by its index
func (c *GoCompiler) emitSetInstanceVariableByIndex(index int, val *goValue) {
	c.emit("value.SetInstanceVariable(self, %d, %s)\n", index, c.convertValueToWiderType(val).value)
}

// Emit an instruction that sets the value of an instance variable by name
func (c *GoCompiler) emitSetInstanceVariableByName(name value.Symbol, val *goValue) {
	c.registerGoLocal("err", goValueType)
	symbol := c.emitSymbol(name.String())
	c.emit("err = value.SetInstanceVariableByName(self, %s, %s)\n", symbol, c.convertValueToWiderType(val).value)
	c.emit("if err.IsNotUndefined() { panic(err) }\n")
}

// Emit an instruction that gets the box of (pointer to) an instance variable by its index
func (c *GoCompiler) emitGetBoxOfInstanceVariableByIndex(index int, typ types.Type, immutable bool) *goValue {
	if immutable {
		return newGoValue(
			fmt.Sprintf("value.GetImmutableBoxOfInstanceVariable(self, %d)", index),
			typ,
			value.FetchGoType("*value.BoxOfValue"),
		)
	} else {
		return newGoValue(
			fmt.Sprintf("value.GetBoxOfInstanceVariable(self, %d)", index),
			typ,
			value.FetchGoType("*value.BoxOfValue"),
		)
	}
}

// Emit an instruction that gets the box of (pointer to) an instance variable by name
func (c *GoCompiler) emitGetBoxOfInstanceVariableByName(name value.Symbol, typ types.Type, immutable, valueIsIgnored bool) *goValue {
	c.registerUnoptimisableErr()
	symbol := c.emitSymbol(name.String())
	tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(value.FetchGoType("*value.BoxOfValue"), valueIsIgnored)
	if immutable {
		c.emit("%s, err = value.GetImmutableBoxOfInstanceVariableByName(self, %s)\n", tmpName, symbol)
	} else {
		c.emit("%s, err = value.GetBoxOfInstanceVariableByName(self, %s)\n", tmpName, symbol)
	}
	c.emit("if err.IsNotUndefined() { panic(err) }\n")

	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) emitGetInstanceVariable(name value.Symbol, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	self := c.checker.SelfType()

	switch self := self.(type) {
	case types.NamespaceWithIvarIndices:
		index := self.IvarIndices().GetIndex(name.Id)
		return c.emitGetInstanceVariableByIndex(index, typ)
	default:
		return c.emitGetInstanceVariableByName(name, typ, valueIsIgnored)
	}
}

// Emit an instruction that gets the value of an instance variable by its index
func (c *GoCompiler) emitGetInstanceVariableByIndex(index int, typ types.Type) *goValue {
	return newGoValue(
		fmt.Sprintf("value.GetInstanceVariable(self, %d)", index),
		typ,
		goValueType,
	)
}

// Emit an instruction that gets the value of an instance variable by name
func (c *GoCompiler) emitGetInstanceVariableByName(name value.Symbol, typ types.Type, valueIsIgnored bool) *goValue {
	c.registerUnoptimisableErr()
	symbol := c.emitSymbol(name.String())
	tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(goValueType, valueIsIgnored)
	c.emit("%s, err = value.GetInstanceVariableByName(self, %s)\n", tmpName, symbol)
	c.emit("if err.IsNotUndefined() { panic(err) }\n")

	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMethodsWithinInterface(iface *types.Interface, location *position.Location) {
	singleton := iface.Singleton()
	if types.NamespaceHasAnyDefinableMethods(singleton) {
		ifaceVal := c.emitGetConst(value.ToSymbol(iface.Name()), c.checker.Std(symbol.C_Interface))
		c.emit("class = (%s).SingletonClass() // %s\n", ifaceVal.fetchValue(), iface.Name())

		for methodName, method := range types.SortedOwnMethods(singleton) {
			c.compileMethodDefinition(value.S(methodName), method, location)

			for i, overload := range method.Overloads {
				overloadName := value.ToSymbol(
					fmt.Sprintf("%s@%d", methodName.String(), i+1),
				)
				c.compileMethodDefinition(overloadName, overload, location)
			}
		}
	}

	for _, subtype := range types.SortedSubtypes(iface) {
		if subtype.Type == iface {
			continue
		}
		c.compileMethodsWithinType(subtype.Type, location)
	}
}

func (c *GoCompiler) compileMethodsWithinModule(module *types.Module, location *position.Location) {
	if types.NamespaceHasAnyDefinableMethods(module) {
		moduleVal := c.emitGetConst(value.ToSymbol(module.Name()), c.checker.Std(symbol.C_Module))
		c.emit("class = (%s).SingletonClass() // %s\n", moduleVal.fetchValue(), module.Name())

		for methodName, method := range types.SortedOwnMethods(module) {
			c.compileMethodDefinition(value.S(methodName), method, location)

			for i, overload := range method.Overloads {
				overloadName := value.ToSymbol(
					fmt.Sprintf("%s@%d", methodName.String(), i+1),
				)
				c.compileMethodDefinition(overloadName, overload, location)
			}
		}
	}

	for _, subtype := range types.SortedSubtypes(module) {
		if subtype.Type == module {
			continue
		}
		c.compileMethodsWithinType(subtype.Type, location)
	}
}

func (c *GoCompiler) compileMethodsWithinClassOrMixin(namespace types.Namespace, location *position.Location) {
	namespaceHasCompiledMethods := types.NamespaceHasAnyDefinableMethods(namespace)

	singleton := namespace.Singleton()
	singletonHasCompiledMethods := types.NamespaceHasAnyDefinableMethods(singleton)

	if namespaceHasCompiledMethods || singletonHasCompiledMethods {
		namespaceVal := c.emitGetConst(value.ToSymbol(namespace.Name()), c.checker.Std(symbol.C_Class))
		c.emit("class = %s // %s\n", c.convertValueToNarrowerType(namespaceVal).fetchValue(), namespace.Name())

		for methodName, method := range types.SortedOwnMethods(namespace) {
			c.compileMethodDefinition(value.S(methodName), method, location)
		}

		if singletonHasCompiledMethods {
			c.emit("class = class.SingletonClass() // &%s\n", namespace.Name())

			for methodName, method := range types.SortedOwnMethods(singleton) {
				c.compileMethodDefinition(value.S(methodName), method, location)
			}
		}
	}

	for _, subtype := range types.SortedSubtypes(namespace) {
		if subtype.Type == namespace {
			continue
		}
		c.compileMethodsWithinType(subtype.Type, location)
	}
}

func (c *GoCompiler) compileMethodsWithinType(typ types.Type, location *position.Location) {
	switch t := typ.(type) {
	case *types.Module:
		c.compileMethodsWithinModule(t, location)
	case *types.Class:
		c.compileMethodsWithinClassOrMixin(t, location)
	case *types.Mixin:
		c.compileMethodsWithinClassOrMixin(t, location)
	case *types.Interface:
		c.compileMethodsWithinInterface(t, location)
	}
}

func (c *GoCompiler) compileMethodDefinition(name value.Symbol, method *types.Method, location *position.Location) {
	if !method.IsDefinable() {
		return
	}

	origMethod := method
	if method.Base != nil {
		c.registerElkMethodAliasName(method.Base.NamespacedName(), method.NamespacedName())
		// handle aliases
		method = method.Base

		if method.IsNative() {
			namespace := value.RootModule.Constants().GetString(method.DefinedUnder.Name()).AsReference()
			c.registerGoLocal("aliasClass", value.FetchGoType("*value.Class"))

			switch namespace.(type) {
			case *value.Class:
				classVal := c.emitGetConst(value.ToSymbol(method.DefinedUnder.Name()), c.checker.Std(symbol.C_Class))
				c.emit("aliasClass = %s\n", c.convertValueToNarrowerType(classVal).fetchValue())
			case *value.Module:
				moduleVal := c.emitGetConst(value.ToSymbol(method.DefinedUnder.Name()), c.checker.Std(symbol.C_Module))
				c.emit("aliasClass = (%s).SingletonClass()\n", moduleVal.fetchValue())
			default:
				panic(
					fmt.Sprintf(
						"invalid runtime namespace: %T, for method: %s, under namespace: %s",
						namespace,
						method.InspectSignatureWithModifiers(false),
						types.Inspect(method.DefinedUnder),
					),
				)
			}

			oldNameSymbol := c.emitSymbol(method.Name.String())
			newNameSymbol := c.emitSymbol(name.String())
			c.emit("class.AttachMethod(%s, aliasClass.Methods()[%s])\n", newNameSymbol, oldNameSymbol)

			origMethod.SetCompiled(true)
			return
		}
	}

	if method.IsAttribute() {
		if method.IsSetter() {
			nameStr := name.String()
			ivarName := symbol.ToSymbol(nameStr[:len(nameStr)-1])
			namespace := method.DefinedUnder

			var index int
			var ok bool

			switch n := namespace.(type) {
			case *types.Class:
				index, ok = n.IvarIndices().GetIndexOk(ivarName)
			case *types.SingletonClass:
				index, ok = n.IvarIndices().GetIndexOk(ivarName)
			case *types.Module:
				index, ok = n.IvarIndices().GetIndexOk(ivarName)
			default:
				index = -1
				ok = true
			}

			if !ok {
				panic(fmt.Sprintf("cannot get index of ivar `%s` in `%s`", ivarName.String(), namespace.Name()))
			}

			ivarNameSymbol := c.emitSymbol(ivarName.String())
			c.emit("vm.DefineSetter(class, %s, %d)\n", ivarNameSymbol, index)

			origMethod.SetCompiled(true)
			return
		}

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

		nameSymbol := c.emitSymbol(name.String())
		c.emit("vm.DefineGetter(class, %s, %d)\n", nameSymbol, index)

		origMethod.SetCompiled(true)
		return
	}

	switch body := method.Body.(type) {
	case *GoSourceMethod:
		methodCompiler := (*GoCompiler)(body)
		methodCompiler.goMethod.optimiseNativeCalls()

		c.emit("vm.Def(class, %q, ", name.String())
		c.emitBytes(methodCompiler.buff.Bytes())

		c.emitPackageBytes(methodCompiler.packageBuff.Bytes())
		methodCompiler.packageBuff.Reset()
		c.emit(",")

		if len(method.Params) > 0 {
			c.emit("vm.DefWithParameters(%d), ", len(method.Params))
		}

		c.emit(")\n")
	case *vm.BytecodeFunction:
		nativeMethod, goSource := c.compileBytecodeMethodBody(body, method)
		c.emit("%s = %s\n", nativeMethod.goIdent(), goSource)
		c.emit("vm.DefBytecode(class, %q, %s)\n", name.String(), nativeMethod.goIdent())
	default:
		panic(fmt.Sprintf("invalid method body type: %T", body))
	}

	origMethod.SetCompiled(true)
}

func (c *GoCompiler) compileBytecodeMethodBody(body *vm.BytecodeFunction, method *types.Method) (*nativeMethod, string) {
	nativeMethod := c.registerElkMethodName(method.NamespacedName(), true)
	bodySource := c.bytecodeToGoSource(body)
	c.emitPackage("var %s *vm.BytecodeFunction // method: %s, loc: %s\n", nativeMethod.goIdent(), types.Inspect(method), body.Location.String())
	return nativeMethod, bodySource
}

func (c *GoCompiler) registerBytecodeImport() {
	c.registerGoImport("github.com/elk-language/elk/bytecode", "")
}

func (c *GoCompiler) bytecodeToGoSource(body *vm.BytecodeFunction) string {
	var buff bytes.Buffer

	fmt.Fprintf(&buff, "vm.NewBytecodeFunctionWithOptions(\n")
	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithInstructions([]byte{\n")
	c.registerBytecodeImport()

	for opcode, operands := range body.AllInstructions() {
		fmt.Fprintf(&buff, "byte(bytecode.%s), ", opcode.String())
		for _, operand := range operands {
			fmt.Fprintf(&buff, "0x%02x, ", operand)
		}
		fmt.Fprintln(&buff)
	}
	fmt.Fprintf(&buff, "\n}),\n")

	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithLocation(%s),\n", c.locationToGoSource(body.Location))

	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithUpvalueCount(%d),\n", body.UpvalueCount)
	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithStringName(%q),\n", body.Name().String())
	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithParameters(%d),\n", body.ParameterCount())
	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithOptionalParameters(%d),\n", body.OptionalParameterCount())

	if len(body.CatchEntries) > 0 {
		fmt.Fprintf(&buff, "vm.BytecodeFunctionWithCatchEntriesVar(\n")
		for _, entry := range body.CatchEntries {
			fmt.Fprintf(&buff, "vm.NewCatchEntry(%d, %d, %d, %t),\n", entry.From, entry.To, entry.JumpAddress, entry.Finally)
		}
		fmt.Fprintf(&buff, "),\n") // end catch entries
	}

	c.registerGoImport("github.com/elk-language/elk/bytecode", "")
	fmt.Fprintf(&buff, "vm.BytecodeFunctionWithLineInfoListVar(\n")
	for _, info := range body.LineInfoList {
		fmt.Fprintf(&buff, "bytecode.NewLineInfo(%d, %d),\n", info.LineNumber, info.InstructionCount)
	}
	fmt.Fprintf(&buff, "),\n") // end line info list

	if len(body.Values) > 0 {
		fmt.Fprintf(&buff, "vm.BytecodeFunctionWithValuesVar(\n")
		for _, val := range body.Values {
			// TODO: use the static type stored in runtime value instead of any
			goVal := c.valueToGoSource(val, types.Any{}, true)
			fmt.Fprintf(&buff, "%s,\n", c.convertValueToWiderType(goVal).fetchValue())
		}
		fmt.Fprintf(&buff, "),\n") // end values
	}

	fmt.Fprintf(&buff, ")") // end constructor

	return buff.String()
}

func (c *GoCompiler) compileNamespaceDefinition(parentNamespace, namespace types.Namespace, constName value.Symbol, fullName string) {
	if !namespace.IsDefined() && !namespace.IsNative() {
		switch p := parentNamespace.(type) {
		case *types.SingletonClass:
			namespaceVal := c.emitGetConst(value.ToSymbol(p.AttachedObject.Name()), types.Any{})
			c.emit("parentNamespace = (%s).SingletonClass()\n", namespaceVal.fetchValue())
		default:
			namespaceVal := c.emitGetConst(value.ToSymbol(p.Name()), types.Any{})
			c.emit("parentNamespace = %s\n", c.convertValueToWiderType(namespaceVal).fetchValue())
		}

		goIdent := fmt.Sprintf("const%d", c.globalData.native.constantCache.Len())
		var elkType types.Type
		var goType *value.GoType

		switch namespace.(type) {
		case *types.Module:
			elkType = c.checker.Std(symbol.C_Module)
			goType = value.FetchGoType("*value.Module")
			c.emit("%s = value.NewModule()\n", goIdent)
			c.emit("namespace = value.Ref(%s)\n", goIdent)
		case *types.Class:
			elkType = c.checker.Std(symbol.C_Class)
			goType = value.FetchGoType("*value.Class")
			c.emit("%s = value.NewClassWithOptions(value.ClassWithSuperclass(nil))\n", goIdent)
			c.emit("namespace = value.Ref(%s)\n", goIdent)
		case *types.Mixin:
			elkType = c.checker.Std(symbol.C_Mixin)
			goType = value.FetchGoType("*value.Mixin")
			c.emit("%s = value.NewMixin()\n", goIdent)
		case *types.Interface:
			elkType = c.checker.Std(symbol.C_Interface)
			goType = value.FetchGoType("*value.Interface")
			c.emit("%s = value.NewInterface()\n", goIdent)
			c.emit("namespace = value.Ref(%s)\n", goIdent)
		}
		goLocal := newGoLocal(goIdent, goType, "")

		c.globalData.native.constantCache.SetUnsafe(
			fullName,
			&nativeConstant{
				goLocal: goLocal,
				elkType: elkType,
			},
		)
		c.emitPackage("var %s %s // %s\n", goIdent, goType, fullName)
		constNameSymbol := c.emitSymbol(constName.String())
		c.emit("value.AddConstant(parentNamespace, %s, namespace)\n\n", constNameSymbol)
		namespace.SetDefined(true)
	}

	for name, subtype := range types.SortedSubtypes(namespace) {
		if subtype.Type == namespace {
			continue
		}
		c.compileSubtypeDefinition(namespace, subtype.Type, value.S(name), subtype.FullName())
	}
}

func (c *GoCompiler) compileSubtypeDefinition(parentNamespace types.Namespace, typ types.Type, constName value.Symbol, fullName string) {
	switch t := typ.(type) {
	case *types.Module:
		c.compileModuleDefinition(parentNamespace, t, constName, fullName)
	case *types.Class:
		c.compileClassDefinition(parentNamespace, t, constName, fullName)
	case *types.Mixin:
		c.compileMixinDefinition(parentNamespace, t, constName, fullName)
	case *types.Interface:
		c.compileInterfaceDefinition(parentNamespace, t, constName, fullName)
	}
}

// Prepend before the main block of source code in a func
func (c *GoCompiler) emitPrepend(format string, a ...any) {
	prevBuff := c.buff.Bytes()
	c.buff = &bytes.Buffer{}
	c.emit(format, a...)
	c.emitBytes(prevBuff)
}

// Prepend before the main block of source code in a func
func (c *GoCompiler) emitPrependBytes(byt []byte) {
	prevBuff := c.buff.Bytes()
	c.buff = &bytes.Buffer{}
	c.emitBytes(byt)
	c.emitBytes(prevBuff)
}

// Emit code inside of a func
func (c *GoCompiler) emit(format string, a ...any) {
	fmt.Fprintf(c.buff, format, a...)
}

// Emit code inside of a func
func (c *GoCompiler) emitBytes(byt []byte) {
	_, err := c.buff.Write(byt)
	if err != nil {
		panic(fmt.Sprintf("cannot emit bytes: %s", err))
	}
}

// Emit package level code
func (c *GoCompiler) emitPackage(format string, a ...any) {
	fmt.Fprintf(c.packageBuff, format, a...)
}

// Emit package level code
func (c *GoCompiler) emitPackageBytes(byt []byte) {
	_, err := c.packageBuff.Write(byt)
	if err != nil {
		panic(fmt.Sprintf("cannot emit bytes: %s", err))
	}
}

// Emit go package clause line
func (c *GoCompiler) registerGoPackageClause(name string) {
	c.registerGoImport("", name)
}

// Emit import level code
func (c *GoCompiler) registerGoImport(path, name string) *goImportEntry {
	imports := c.globalData.native.goImports
	imports.Lock()
	defer imports.Unlock()

	if entry, ok := imports.GetUnsafe(path); ok {
		return entry
	}

	entry := newGoImportEntry(path, name)
	imports.SetUnsafe(path, entry)
	return entry
}

func (c *GoCompiler) typeOf(node ast.Node) types.Type {
	return node.Type(c.checker.Env())
}

func (c *GoCompiler) compileModuleDefinition(parentNamespace types.Namespace, module *types.Module, constName value.Symbol, fullName string) {
	c.compileNamespaceDefinition(parentNamespace, module, constName, fullName)
}

func (c *GoCompiler) compileClassDefinition(parentNamespace types.Namespace, class *types.Class, constName value.Symbol, fullName string) {
	c.compileNamespaceDefinition(parentNamespace, class, constName, fullName)
}

func (c *GoCompiler) compileMixinDefinition(parentNamespace types.Namespace, mixin *types.Mixin, constName value.Symbol, fullName string) {
	c.compileNamespaceDefinition(parentNamespace, mixin, constName, fullName)
}

func (c *GoCompiler) compileInterfaceDefinition(parentNamespace types.Namespace, iface *types.Interface, constName value.Symbol, fullName string) {
	c.compileNamespaceDefinition(parentNamespace, iface, constName, fullName)
}

func (c *GoCompiler) emitGetConst(fullName value.Symbol, elkType types.Type) *goValue {
	if nativeConst, ok := value.NativeConstantMap[fullName.String()]; ok {
		return newGoValue(
			nativeConst.GoExpr,
			elkType,
			nativeConst.GoType,
		)
	}

	c.globalData.native.constantCache.Lock()
	defer c.globalData.native.constantCache.Unlock()

	fullNameString := fullName.String()
	if constant, ok := c.globalData.native.constantCache.GetUnsafe(fullNameString); ok {
		return newGoValue(
			constant.goLocal.name,
			elkType,
			constant.goLocal.goType,
		)
	}

	val := c.convertValueToNarrowerType(c.emitDynamicGetConst(fullName, elkType))
	goIdent := fmt.Sprintf("const%d", c.globalData.native.constantCache.Len())
	goLocal := newGoLocal(goIdent, val.goType, "")
	c.emitPackage("var %s %s // %s\n", goIdent, val.goType, fullNameString)
	if fullNameString == "" {
		panic("empty const name")
	}
	c.globalData.native.constantCache.SetUnsafe(
		fullNameString,
		&nativeConstant{
			goLocal: goLocal,
			elkType: elkType,
			init:    val.fetchValue(),
		},
	)

	return newGoValue(
		goIdent,
		elkType,
		val.goType,
	)
}

func (c *GoCompiler) emitDynamicGetConst(fullName value.Symbol, elkType types.Type) *goValue {
	constNameSymbol := c.emitSymbol(fullName.String())

	return newGoValue(
		fmt.Sprintf("value.GetConstant(%s)", constNameSymbol),
		elkType,
		goValueType,
	)
}

func (c *GoCompiler) CompileClassInheritance(class *types.Class, location *position.Location) {
	if class.IsCompiled() {
		return
	}
	superclass := class.Superclass()
	if superclass == nil {
		return
	}

	class.SetCompiled(true)

	classVal := c.emitGetConst(value.ToSymbol(class.Name()), c.checker.Std(symbol.C_Class))
	c.emit("class = %s\n", c.convertValueToNarrowerType(classVal).fetchValue())

	superclassVal := c.emitGetConst(value.ToSymbol(superclass.Name()), c.checker.Std(symbol.C_Class))
	c.emit("superclass = %s\n", c.convertValueToNarrowerType(superclassVal).fetchValue())

	c.emit("class.SetSuperclass(superclass)\n")
}

func (c *GoCompiler) CompileIvarIndices(target types.NamespaceWithIvarIndices, location *position.Location) {
	c.registerGoLocal("class", value.FetchGoType("*value.Class"))

	switch target := target.(type) {
	case *types.SingletonClass:
		namespaceVal := c.emitGetConst(value.ToSymbol(target.AttachedObject.Name()), types.Any{})
		c.emit("class = (%s).SingletonClass()\n", namespaceVal.fetchValue())
	case *types.Module:
		namespaceVal := c.emitGetConst(value.ToSymbol(target.Name()), types.Any{})
		c.emit("class = (%s).SingletonClass()\n", namespaceVal.fetchValue())
	default:
		namespaceVal := c.emitGetConst(value.ToSymbol(target.Name()), c.checker.Std(symbol.C_Class))
		c.emit("class = %s\n", c.convertValueToNarrowerType(namespaceVal).fetchValue())
	}

	c.emit("class.IvarIndices = %s\n", c.ivarIndicesToGoSource(target.IvarIndices()))
}

func (c *GoCompiler) CompileInclude(target types.Namespace, mixin *types.Mixin, location *position.Location) {
	switch t := target.(type) {
	case *types.SingletonClass:
		namespaceVal := c.emitGetConst(value.ToSymbol(t.AttachedObject.Name()), types.Any{})
		c.emit("class = (%s).SingletonClass()\n", namespaceVal.fetchValue())
	default:
		namespaceVal := c.emitGetConst(value.ToSymbol(target.Name()), c.checker.Std(symbol.C_Class))
		c.emit("class = %s\n", c.convertValueToNarrowerType(namespaceVal).fetchValue())
	}

	mixinVal := c.emitGetConst(value.ToSymbol(mixin.Name()), c.checker.Std(symbol.C_Mixin))
	c.emit("mixin = %s\n", c.convertValueToNarrowerType(mixinVal).fetchValue())

	c.emit("class.IncludeMixin(mixin)\n")
}

func isValidGoIdentRune(r rune, first bool) bool {
	return r == '_' || unicode.IsLetter(r) || !first && unicode.IsDigit(r)
}

type goMangleMapping struct {
	from string
	to   string
}

var goMangleMap = []goMangleMapping{
	{"[]=", "_subs_"},
	{"[]", "_sub_"},
	{"===", "_eqq_"},
	{"<=>", "_cmp_"},
	{"<<<", "_llsh_"},
	{">>>", "_rrsh_"},
	{".:", "_im_"},
	{"::", "_ns_"},
	{">=", "_gte_"},
	{"<=", "_lte_"},
	{"<<", "_lsh_"},
	{">>", "_rsh_"},
	{"==", "_eq_"},
	{"=~", "_leq_"},
	{"&~", "_andnot_"},
	{"++", "_inc_"},
	{"--", "_dec_"},
	{"**", "_exp_"},
	{"+@", "_plus_"},
	{"-@", "_neg_"},
	{":", "_cln_"},
	{".", "_dot_"},
	{"@", "_at_"},
	{">", "_gt_"},
	{"<", "_lt_"},
	{"~", "_tld_"},
	{"&", "_and_"},
	{"|", "_or_"},
	{"^", "_xor_"},
	{"+", "_add_"},
	{"-", "_sub_"},
	{"*", "_mul_"},
	{"/", "_div_"},
	{"%", "_mod_"},
}

func MangleGoIdentifier(name string) string {
	for _, mapping := range goMangleMap {
		name = strings.ReplaceAll(name, mapping.from, mapping.to)
	}

	var b strings.Builder

	for i, r := range name {
		if isValidGoIdentRune(r, i == 0) {
			b.WriteRune(r)
			continue
		}

		if r>>8 == 0 {
			fmt.Fprintf(&b, `_x%02x_`, r)
		} else if r>>16 == 0 {
			fmt.Fprintf(&b, `_u%04x_`, r)
		} else {
			fmt.Fprintf(&b, `_U%08X_`, r)
		}
	}

	return b.String()
}

func (c *GoCompiler) InitExpressionCompiler(location *position.Location) Compiler {
	file := c.registerFile(location.FilePath)
	exprCompiler := NewGoCompiler(location.FilePath, file.goIdent, topLevelGoCompilerMode, location, c.checker, c.globalData, c.output)
	exprCompiler.file = file
	exprCompiler.SetParent(c)
	exprCompiler.Errors = c.Errors

	return exprCompiler
}

func (c *GoCompiler) CompileExpressionsInFile(node *ast.ProgramNode) {
	c.hasDefer = node.HasDefer

	var initCode string
	if c.goName == "main" {
		initCode = c.buff.String()
		c.buff.Reset()
	}

	c.emitAddCallFrame(node.Location())

	buffLenBeforeStatements := c.buff.Len()
	c.compileProgram(node, true)

	if c.buff.Len() == buffLenBeforeStatements && c.goName != "main" {
		c.buff.Reset()
		c.packageBuff.Reset()
		return
	}

	if c.file != nil {
		c.file.compiled = true
	}

	var funcBuffer bytes.Buffer
	if c.goName == "main" {
		var prependBuff bytes.Buffer

		var initConstPresent bool
		for _, nativeConst := range c.globalData.native.constantCache.Map.All() {
			if nativeConst.init == "" {
				continue
			}

			initConstPresent = true
			fmt.Fprintf(&prependBuff, "%s = %s\n", nativeConst.goLocal.name, nativeConst.init)
		}
		if initConstPresent {
			fmt.Fprintln(&prependBuff)
		}

		var nativeMethodsPresent bool
		for _, nativeMethod := range c.globalData.native.methodCache.Map.All() {
			if nativeMethod.init == "" {
				continue
			}

			nativeMethodsPresent = true
			fmt.Fprintf(&prependBuff, "%s = %s\n", nativeMethod.goIdent(), nativeMethod.init)
		}
		if nativeMethodsPresent {
			fmt.Fprintln(&prependBuff)
		}

		var compiledConstPresent bool
		for _, nativeConst := range c.globalData.native.constantCache.Map.All() {
			if nativeConst.node == nil {
				continue
			}

			compiledConstPresent = true
			prevBuff := c.switchBuffer(&prependBuff)
			c.compileConstantInit(nativeConst)
			c.switchBuffer(prevBuff)
		}
		if compiledConstPresent {
			fmt.Fprintln(&prependBuff)
		}

		var filesPresent bool
		for _, file := range c.globalData.native.files.Map {
			if !file.compiled {
				continue
			}

			filesPresent = true
			fmt.Fprintf(&prependBuff, "%s(thread)\n", file.goIdent)
		}
		if filesPresent {
			fmt.Fprintln(&prependBuff)
		}

		if prependBuff.Len() > 0 {
			c.emitPrependBytes(prependBuff.Bytes())
		}

		c.emitPrependBytes([]byte(initCode))
		fmt.Fprintf(&funcBuffer, "func %s() { // loc: %s\n", c.goName, c.loc.FilePath)
		fmt.Fprintf(&funcBuffer, "thread := vm.New()\n")
		fmt.Fprintf(&funcBuffer, "_ = thread\n\n")
		fmt.Fprintf(&funcBuffer, "defer func() {\n")
		fmt.Fprintf(&funcBuffer, "  switch r := recover().(type) {\n")
		fmt.Fprintf(&funcBuffer, "  case value.Value: thread.Exit(r)\n")
		fmt.Fprintf(&funcBuffer, "  case nil:\n")
		if c.test {
			fmt.Fprintf(&funcBuffer, "    test.MustRun()\n")
		}
		fmt.Fprintf(&funcBuffer, "  default: panic(r)\n")
		fmt.Fprintf(&funcBuffer, "  }\n")
		fmt.Fprintf(&funcBuffer, "}()\n\n")

		if c.measureTime {
			c.registerGoImport("fmt", "")
			fmt.Fprintf(&funcBuffer, "\nstartTime := value.TimeNow()\n")
			fmt.Fprintf(&funcBuffer, "defer func() { fmt.Printf(\"?: %%s\\n\", value.TimeSince(startTime).String()) }()\n\n")
		}

	} else {
		fmt.Fprintf(&funcBuffer, "func %s(thread *vm.Thread) { // loc: %s\n", c.goName, c.loc.FilePath)
	}
	c.registerGoLocal("self", goValueType)
	c.compileAllLocalsTo(&funcBuffer)
	fmt.Fprintf(&funcBuffer, "self = value.Ref(value.GlobalObject)\n")
	c.emitPrependBytes(funcBuffer.Bytes())

	c.emit("}\n")
}

func (c *GoCompiler) hasUpvalues() bool {
	for _, scope := range c.goScopes {
		for _, local := range scope.All() {
			if local.upvalue {
				return true
			}
		}
	}
	return false
}

func (c *GoCompiler) compileClosedUpvaluesTo(buff io.Writer) {
	for _, scope := range c.goScopes {
		for _, local := range scope.All() {
			if !local.upvalue {
				continue
			}

			fmt.Fprintf(buff, "%[1]s := %[1]s // close: %s", local.name, local.comment)
		}
	}
	buff.Write([]byte("\n"))
}

func (c *GoCompiler) withGoScope(fn func()) {
	c.enterGoScope()
	defer c.leaveGoScope()

	prevBuff := c.switchNewBuffer()
	fn()

	newBuff := c.switchBuffer(prevBuff)
	c.compileCurrentLocals()
	c.emitBytes(newBuff.Bytes())
}

func (c *GoCompiler) compileCurrentLocalsTo(buff io.Writer) {
	for _, local := range c.goScopes.last().All() {
		if local.predefined {
			continue
		}

		fmt.Fprintf(buff, "var %s %s", local.name, local.goType)
		if local.comment != "" {
			fmt.Fprintf(buff, " // %s", local.comment)
		}
		fmt.Fprintf(buff, "\n_ = %s\n", local.name)
	}
	buff.Write([]byte("\n"))
}

func (c *GoCompiler) compileCurrentLocals() {
	c.compileCurrentLocalsTo(c.buff)
}

func (c *GoCompiler) compileAllLocalsTo(buff io.Writer) {
	for _, scope := range c.goScopes {
		for _, local := range scope.All() {
			if local.predefined {
				continue
			}

			fmt.Fprintf(buff, "var %s %s", local.name, local.goType)
			if local.comment != "" {
				fmt.Fprintf(buff, " // %s", local.comment)
			}
			fmt.Fprintf(buff, "\n_ = %s\n", local.name)
		}
	}
	buff.Write([]byte("\n"))
}

func (c *GoCompiler) compileAllLocals() {
	c.compileAllLocalsTo(c.buff)
}

// Entry point to the compilation process
func (c *GoCompiler) compileProgram(node *ast.ProgramNode, valueIsIgnored bool) *goValue {
	return c.compileWithDefer(
		func() *goValue {
			return c.compileStatements(node.Body, valueIsIgnored)
		},
		types.Any{},
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileStatements(nodes []ast.StatementNode, valueIsIgnored bool) *goValue {
	var lastValue *goValue
	for i, stmt := range nodes {
		lastValue = c.compileStatement(stmt, valueIsIgnored || i != len(nodes)-1)
		if types.IsNever(lastValue.elkType) {
			break
		}
	}

	if lastValue == nil {
		return nilGoValue
	}
	return lastValue
}

func (c *GoCompiler) compileStatement(node ast.StatementNode, valueIsIgnored bool) *goValue {
	switch node := node.(type) {
	case *ast.ExpressionStatementNode:
		return c.compileExpression(node.Expression, valueIsIgnored)
	default:
		return nilGoValue
	}
}

func (c *GoCompiler) compileExpression(node ast.ExpressionNode, valueIsIgnored bool) *goValue {
	switch node := node.(type) {
	case nil, *ast.AliasDeclarationNode, *ast.IncludeExpressionNode,
		*ast.MethodDefinitionNode, *ast.UsingExpressionNode,
		*ast.ConstantDeclarationNode, *ast.TypeDefinitionNode, *ast.GenericTypeDefinitionNode,
		*ast.MethodSignatureDefinitionNode, *ast.ImplementExpressionNode,
		*ast.StructDeclarationNode, *ast.GenericReceiverlessMethodCallNode,
		*ast.ReceiverlessMethodCallNode, *ast.AttrDeclarationNode,
		*ast.SetterDeclarationNode, *ast.GetterDeclarationNode, *ast.InitDefinitionNode,
		*ast.InstanceVariableDeclarationNode, *ast.InstanceValueDeclarationNode, *ast.MacroDefinitionNode,
		*ast.ReceiverlessMacroCallNode, *ast.MacroCallNode, *ast.ScopedMacroCallNode:
		return nilGoValue
	case *ast.MacroBoundaryNode:
		return c.compileMacroBoundaryNode(node, valueIsIgnored)
	case *ast.MacroArgumentNode:
		return c.compileExpression(node.Expression, valueIsIgnored)
	case *ast.UnhygienicNode:
		return c.compileUnhygienicExpressionNode(node, valueIsIgnored)
	case *ast.TypeofExpressionNode:
		return c.compileExpression(node.Value, valueIsIgnored)
	case *ast.ExtendWhereBlockExpressionNode:
		return c.compileStatements(node.Body, valueIsIgnored)
	case *ast.SingletonBlockExpressionNode:
		return c.compileSingletonBlockExpressionNode(node)
	case *ast.ClassDeclarationNode:
		return c.compileClassDeclarationNode(node)
	case *ast.ModuleDeclarationNode:
		return c.compileModuleDeclarationNode(node)
	case *ast.MixinDeclarationNode:
		return c.compileMixinDeclarationNode(node)
	case *ast.InterfaceDeclarationNode:
		return c.compileInterfaceDeclarationNode(node)
	case *ast.VariableDeclarationNode:
		return c.compileVariableDeclarationNode(node)
	case *ast.VariablePatternDeclarationNode:
		return c.compileVariablePatternDeclarationNode(node)
	case *ast.ValuePatternDeclarationNode:
		return c.compileValuePatternDeclarationNode(node)
	case *ast.ValueDeclarationNode:
		return c.compileValueDeclarationNode(node)
	case *ast.ConstructorCallNode:
		return c.compileConstructorCallNode(node, valueIsIgnored)
	case *ast.GenericConstructorCallNode:
		return c.compileGenericConstructorCallNode(node, valueIsIgnored)
	case *ast.MethodCallNode:
		return c.compileMethodCallNode(node, valueIsIgnored)
	case *ast.GenericMethodCallNode:
		return c.compileGenericMethodCallNode(node, valueIsIgnored)
	case *ast.PublicConstantNode:
		return c.compilePublicConstantNode(node)
	case *ast.PrivateConstantNode:
		return c.compilePrivateConstantNode(node)
	case *ast.GenericConstantNode:
		return c.compileExpression(node.Constant, valueIsIgnored)
	case *ast.CallNode:
		return c.compileCallNode(node, valueIsIgnored)
	case *ast.SelfLiteralNode:
		return newGoValue("self", c.checker.SelfType(), goValueType)
	case *ast.ReturnExpressionNode:
		return c.compileReturnExpressionNode(node)
	case *ast.BoxOfExpressionNode:
		return c.compileBoxOfExpressionNode(node, valueIsIgnored)
	case *ast.IntLiteralNode:
		return c.compileIntLiteralNode(node)
	case *ast.Int8LiteralNode:
		return c.compileInt8LiteralNode(node)
	case *ast.Int16LiteralNode:
		return c.compileInt16LiteralNode(node)
	case *ast.Int32LiteralNode:
		return c.compileInt32LiteralNode(node)
	case *ast.Int64LiteralNode:
		return c.compileInt64LiteralNode(node)
	case *ast.UInt8LiteralNode:
		return c.compileUInt8LiteralNode(node)
	case *ast.UInt16LiteralNode:
		return c.compileUInt16LiteralNode(node)
	case *ast.UInt32LiteralNode:
		return c.compileUInt32LiteralNode(node)
	case *ast.UInt64LiteralNode:
		return c.compileUInt64LiteralNode(node)
	case *ast.UIntLiteralNode:
		return c.compileUIntLiteralNode(node)
	case *ast.BigFloatLiteralNode:
		return c.compileBigFloatLiteralNode(node)
	case *ast.FloatLiteralNode:
		return c.compileFloatLiteralNode(node)
	case *ast.Float64LiteralNode:
		return c.compileFloat64LiteralNode(node)
	case *ast.Float32LiteralNode:
		return c.compileFloat32LiteralNode(node)
	case *ast.RawStringLiteralNode:
		return c.compileRawStringLiteralNode(node)
	case *ast.DoubleQuotedStringLiteralNode:
		return c.compileDoubleQuotedStringLiteralNode(node)
	case *ast.InterpolatedStringLiteralNode:
		return c.compileInterpolatedStringLiteralNode(node)
	case *ast.InterpolatedSymbolLiteralNode:
		return c.compileInterpolatedSymbolLiteralNode(node)
	case *ast.UninterpolatedRegexLiteralNode:
		return c.compileUninterpolatedRegexLiteralNode(node)
	case *ast.InterpolatedRegexLiteralNode:
		return c.compileInterpolatedRegexLiteralNode(node)
	case *ast.RawCharLiteralNode:
		return c.compileRawCharLiteralNode(node)
	case *ast.CharLiteralNode:
		return c.compileCharLiteralNode(node)
	case *ast.SimpleSymbolLiteralNode:
		return c.compileSimpleSymbolLiteralNode(node)
	case *ast.TryExpressionNode:
		return c.compileExpression(node.Value, valueIsIgnored)
	case *ast.NilLiteralNode:
		return nilGoValue
	case *ast.TypeExpressionNode, *ast.PatternExpressionNode:
		return nilGoValue
	case *ast.UndefinedLiteralNode:
		return newGoValue(
			"value.Undefined",
			types.Untyped{},
			goValueType,
		)
	case *ast.BreakpointNode:
		c.emitThrow(
			newGoValue(
				"value.NewError(value.NotImplementedError, \"breakpoint is not supported in native mode.\")",
				c.checker.Std(symbol.C_Error),
				value.FetchGoType("*value.Object"),
			),
		)
		return neverGoValue
	case *ast.TrueLiteralNode:
		return newGoValue("value.True", types.Bool{}, value.FetchGoType("value.Bool"))
	case *ast.FalseLiteralNode:
		return newGoValue("value.False", types.Bool{}, value.FetchGoType("value.Bool"))
	case *ast.UnaryExpressionNode:
		return c.compileUnaryExpressionNode(node, valueIsIgnored)
	case *ast.BinaryExpressionNode:
		return c.compileBinaryExpressionNode(node, valueIsIgnored)
	case *ast.NilSafeSubscriptExpressionNode:
		return c.compileNilSafeSubscriptExpressionNode(node, valueIsIgnored)
	case *ast.SubscriptExpressionNode:
		return c.compileSubscriptExpressionNode(node, valueIsIgnored)
	case *ast.PostfixExpressionNode:
		return c.compilePostfixExpressionNode(node, valueIsIgnored)
	case *ast.LogicalExpressionNode:
		return c.compileLogicalExpressionNode(node, valueIsIgnored)
	case *ast.ArrayTupleLiteralNode:
		return c.compileArrayTupleLiteralNode(node)
	case *ast.WordArrayTupleLiteralNode:
		return c.compileWordArrayTupleLiteralNode(node)
	case *ast.SymbolArrayTupleLiteralNode:
		return c.compileSymbolArrayTupleLiteralNode(node)
	case *ast.BinArrayTupleLiteralNode:
		return c.compileBinArrayTupleLiteralNode(node)
	case *ast.HexArrayTupleLiteralNode:
		return c.compileHexArrayTupleLiteralNode(node)
	case *ast.ArrayListLiteralNode:
		return c.compileArrayListLiteralNode(node)
	case *ast.WordArrayListLiteralNode:
		return c.compileWordArrayListLiteralNode(node)
	case *ast.SymbolArrayListLiteralNode:
		return c.compileSymbolArrayListLiteralNode(node)
	case *ast.BinArrayListLiteralNode:
		return c.compileBinArrayListLiteralNode(node)
	case *ast.HexArrayListLiteralNode:
		return c.compileHexArrayListLiteralNode(node)
	case *ast.HashSetLiteralNode:
		return c.compileHashSetLiteralNode(node)
	case *ast.WordHashSetLiteralNode:
		return c.compileWordHashSetLiteralNode(node)
	case *ast.SymbolHashSetLiteralNode:
		return c.compileSymbolHashSetLiteralNode(node)
	case *ast.BinHashSetLiteralNode:
		return c.compileBinHashSetLiteralNode(node)
	case *ast.HexHashSetLiteralNode:
		return c.compileHexHashSetLiteralNode(node)
	case *ast.HashMapLiteralNode:
		return c.compileHashMapLiteralNode(node)
	case *ast.HashRecordLiteralNode:
		return c.compileHashRecordLiteralNode(node)
	case *ast.AttributeAccessNode:
		return c.compileAttributeAccessNode(node, valueIsIgnored)
	case *ast.PublicInstanceVariableNode:
		return c.compilePublicInstanceVariableNode(node, valueIsIgnored)
	case *ast.AssignmentExpressionNode:
		return c.compileAssignmentExpressionNode(node, valueIsIgnored)
	case *ast.PublicIdentifierNode:
		return c.compileLocalVariableAccess(node.Value, c.typeOf(node))
	case *ast.PrivateIdentifierNode:
		return c.compileLocalVariableAccess(node.Value, c.typeOf(node))
	case *ast.RangeLiteralNode:
		return c.compileRangeLiteralNode(node)
	case *ast.AsExpressionNode:
		return c.compileAsExpressionNode(node, valueIsIgnored)
	case *ast.MustExpressionNode:
		return c.compileMustExpressionNode(node, valueIsIgnored)
	case *ast.AwaitExpressionNode:
		return c.compileAwaitExpressionNode(node)
	case *ast.QuoteExpressionNode:
		return c.compileQuoteExpressionNode(node)
	case *ast.UnquoteNode:
		return c.compileUnquoteNode(node, valueIsIgnored)
	case *ast.DoExpressionNode:
		return c.compileDoExpressionNode(node, valueIsIgnored)
	case *ast.ThrowExpressionNode:
		return c.compileThrowExpressionNode(node)
	case *ast.DeferExpressionNode:
		return c.compileDeferExpressionNode(node)
	case *ast.LabeledExpressionNode:
		return c.compileLabeledExpressionNode(node, valueIsIgnored)
	case *ast.ModifierNode:
		return c.compileModifierNode("", node, valueIsIgnored)
	case *ast.WhileExpressionNode:
		return c.compileWhileExpressionNode("", node, valueIsIgnored)
	case *ast.UntilExpressionNode:
		return c.compileUntilExpressionNode("", node, valueIsIgnored)
	case *ast.LoopExpressionNode:
		return c.compileLoopExpressionNode("", node, valueIsIgnored)
	case *ast.NumericForExpressionNode:
		return c.compileNumericForExpressionNode("", node, valueIsIgnored)
	case *ast.BreakExpressionNode:
		return c.compileBreakExpressionNode(node)
	case *ast.ContinueExpressionNode:
		return c.compileContinueExpressionNode(node)
	case *ast.IfExpressionNode:
		return c.compileIfExpression(
			ifConditionType,
			node.Condition,
			node.ThenBody,
			node.ElseBody,
			c.typeOf(node),
			valueIsIgnored,
		)
	case *ast.UnlessExpressionNode:
		return c.compileIfExpression(
			unlessConditionType,
			node.Condition,
			node.ThenBody,
			node.ElseBody,
			c.typeOf(node),
			valueIsIgnored,
		)
	case *ast.ModifierIfElseNode:
		return c.compileModifierIfExpression(
			ifConditionType,
			node.Condition,
			node.ThenExpression,
			node.ElseExpression,
			c.typeOf(node),
			valueIsIgnored,
		)
	case *ast.ClosureLiteralNode:
		return c.compileClosureLiteralNode(node, valueIsIgnored)
	case *ast.SelectExpressionNode:
		return c.compileSelectExpressionNode(node)
	case *ast.SwitchExpressionNode:
		return c.compileSwitchExpressionNode(node, valueIsIgnored)
	case *ast.MatchExpressionNode:
		return c.compileMatchExpressionNode(node)
	case *ast.GoExpressionNode:
		return c.compileGoExpressionNode(node, valueIsIgnored)
	case *ast.ForInExpressionNode:
		return c.compileForInExpressionNode("", node, valueIsIgnored)
	case *ast.ModifierForInNode:
		return c.compileModifierForInNode("", node, valueIsIgnored)
	default:
		panic(fmt.Sprintf("invalid expression node: %T", node))
	}
}

func (c *GoCompiler) compileRelationalPatternNode(pattern ast.Node, val *goValue, op token.Type) *goValue {
	resultVar := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))

	valClass := c.compileGetClass(val)
	patternVal := c.compileExpression(pattern.(ast.ExpressionNode), false)
	isAResult := c.compileIsA(patternVal, valClass, types.Bool{}, pattern.Location(), false)
	c.emit("if %s {\n", c.convertValueToBool(isAResult).fetchValue())
	relationResult := c.compileBinaryExpression(val, patternVal, types.Bool{}, op, pattern.Location(), false)
	c.emitAssignGoLocal(resultVar, relationResult)
	c.emit("} else {\n")
	c.emitAssignGoLocal(resultVar, falseGoValue)
	c.emit("}\n")

	return newGoValueWithLocal(resultVar, types.Bool{}, false)
}

func (c *GoCompiler) compileLiteralPatternNode(pattern ast.PatternNode, val *goValue, op token.Type) *goValue {
	return c.compileLiteralPatternExpressionNode(pattern.(ast.ExpressionNode), val, op)
}

func (c *GoCompiler) compileLiteralPatternExpressionNode(pattern ast.ExpressionNode, val *goValue, op token.Type) *goValue {
	return c.compileLiteralPattern(
		func() *goValue {
			return c.compileExpression(pattern, false)
		},
		val,
		op,
		pattern.Location(),
	)
}

func (c *GoCompiler) compileLiteralPattern(pattern func() *goValue, val *goValue, op token.Type, loc *position.Location) *goValue {
	return c.compileBinaryExpression(val, pattern(), types.Bool{}, op, loc, false)
}

func (c *GoCompiler) compileBinaryPattern(op token.Type, left func() *goValue, right func() *goValue, loc *position.Location) *goValue {
	switch op {
	case token.OR_OR:
		tmp := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
		leftVal := left()
		c.emitAssignGoLocal(tmp, leftVal)

		result := newGoValueWithLocal(tmp, types.Bool{}, false)
		c.emit("if %s {\n", c.convertValueToNotBool(result).value)
		rightVal := right()
		c.emitAssignGoLocal(tmp, rightVal)
		c.emit("}\n")

		return result
	case token.AND_AND:
		tmp := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
		leftVal := left()
		c.emitAssignGoLocal(tmp, leftVal)

		result := newGoValueWithLocal(tmp, types.Bool{}, false)
		c.emit("if %s {\n", c.convertValueToBool(result).value)
		rightVal := right()
		c.emitAssignGoLocal(tmp, rightVal)
		c.emit("}\n")

		return result
	default:
		c.addFailure(
			fmt.Sprintf("compilation of this binary pattern operator has not been implemented: %s", op.String()),
			loc,
		)
		return errGoValue
	}
}

func (c *GoCompiler) compileNilablePatternNode(node *ast.NilablePatternNode, val *goValue) *goValue {
	location := node.Location()
	return c.compileBinaryPattern(
		token.OR_OR,
		func() *goValue {
			return c.compilePattern(node.Pattern, val)
		},
		func() *goValue {
			return c.compileLiteralPattern(
				func() *goValue { return nilGoValue },
				val,
				token.EQUAL_EQUAL,
				location,
			)
		},
		location,
	)
}

func (c *GoCompiler) compileMustPatternNode(node *ast.MustPatternNode, val *goValue) *goValue {
	location := node.Location()
	return c.compileLiteralPattern(
		func() *goValue {
			return nilGoValue
		},
		val,
		token.NOT_EQUAL,
		location,
	)
}

func (c *GoCompiler) compileIdentifierPattern(name string, val *goValue, loc *position.Location) *goValue {
	var local *nativeElkLocal
	switch c.mode {
	case valuePatternDeclarationGoCompilerMode:
		local = c.defineLocal(name, val.elkType, val.goType, loc)
	default:
		local = c.defineLocalOverrideCurrentScope(name, val.elkType, val.goType, loc)
	}

	c.emitAssignGoLocal(local.goLocal, val)
	return newGoValue(
		"value.True",
		types.True{},
		value.FetchGoType("value.Bool"),
	)
}

func (c *GoCompiler) compilePattern(pattern ast.PatternNode, val *goValue) *goValue {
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
		return c.compileLiteralPatternNode(
			pat,
			val,
			token.EQUAL_EQUAL,
		)
	case *ast.NilablePatternNode:
		return c.compileNilablePatternNode(pat, val)
	case *ast.MustPatternNode:
		return c.compileMustPatternNode(pat, val)
	case *ast.RangeLiteralNode:
		return c.compileRangePatternNode(pat, val)
	case *ast.PublicIdentifierNode:
		return c.compileIdentifierPattern(pat.Value, val, location)
	case *ast.PrivateIdentifierNode:
		return c.compileIdentifierPattern(pat.Value, val, location)
	case *ast.ObjectPatternNode:
		return c.compileObjectPatternNode(pat, val)
	case *ast.InferredObjectPatternNode:
		return c.compileInferredObjectPatternNode(pat, val)
	case *ast.AsPatternNode:
		return c.compileAsPatternNode(pat, val)
	case *ast.UninterpolatedRegexLiteralNode:
		return c.compileRegexPatternNode(pat, val)
	case *ast.InterpolatedRegexLiteralNode:
		return c.compileRegexPatternNode(pat, val)
	case *ast.UnaryExpressionNode:
		return c.compileUnaryPatternNode(pat, val)
	case *ast.BinaryPatternNode:
		return c.compileBinaryPatternNode(pat, val)
	case *ast.MapPatternNode:
		return c.compileMapOrRecordPattern(val, c.typeOf(pat), pat.Elements, pat.Location(), true)
	case *ast.RecordPatternNode:
		return c.compileMapOrRecordPattern(val, c.typeOf(pat), pat.Elements, pat.Location(), false)
	case *ast.SetPatternNode:
		return c.compileSetPattern(val, pat.Elements, pat.Location())
	case *ast.ListPatternNode:
		return c.compileListOrTuplePattern(val, pat.ElementType, pat.Elements, pat.Location(), true)
	case *ast.TuplePatternNode:
		return c.compileListOrTuplePattern(val, pat.ElementType, pat.Elements, pat.Location(), false)
	case *ast.MacroBoundaryNode:
		stmt := pat.Body[0].(*ast.PatternStatementNode)
		return c.compilePattern(stmt.Pattern, val)
	case *ast.UnhygienicNode:
		return c.compileUnhygienicPatternNode(pat, val)
	case *ast.MacroArgumentNode:
		return c.compilePattern(pat.Expression.(ast.PatternNode), val)
	default:
		c.addFailure(
			fmt.Sprintf("compilation of this pattern has not been implemented: %T", pattern),
			location,
		)
		return errGoValue
	}
}

func (c *GoCompiler) compileUnaryPatternNode(pat *ast.UnaryExpressionNode, val *goValue) *goValue {
	switch pat.Op.Type {
	case token.EQUAL_EQUAL, token.NOT_EQUAL, token.LAX_EQUAL, token.LAX_NOT_EQUAL,
		token.STRICT_EQUAL, token.STRICT_NOT_EQUAL:
		return c.compileLiteralPatternExpressionNode(
			pat.Right,
			val,
			pat.Op.Type,
		)
	case token.LESS, token.LESS_EQUAL, token.GREATER, token.GREATER_EQUAL:
		return c.compileRelationalPatternNode(
			pat.Right,
			val,
			pat.Op.Type,
		)
	default:
		return c.compileLiteralPatternExpressionNode(
			pat,
			val,
			token.EQUAL_EQUAL,
		)
	}
}

func (c *GoCompiler) compileBinaryPatternNode(pat *ast.BinaryPatternNode, val *goValue) *goValue {
	return c.compileBinaryPattern(
		pat.Op.Type,
		func() *goValue {
			return c.compilePattern(pat.Left, val)
		},
		func() *goValue {
			return c.compilePattern(pat.Right, val)
		},
		pat.Location(),
	)
}

func (c *GoCompiler) compileUnhygienicPatternNode(pat *ast.UnhygienicNode, val *goValue) *goValue {
	prevUnhygienic := c.unhygienic
	c.unhygienic = true

	result := c.compilePattern(pat.Node.(ast.PatternNode), val)

	c.unhygienic = prevUnhygienic
	return result
}

func (c *GoCompiler) compileRegexPatternNode(node ast.ExpressionNode, val *goValue) *goValue {
	regexVal := c.compileExpression(node, false)
	regexType := regexVal.elkType
	return c.compileMethodCallWithLiteralArgValuesAndName(
		regexType,
		types.Bool{},
		"value.S(symbol.L_matches)",
		"matches",
		[]*goValue{
			regexVal,
			val,
		},
		node.Location(),
		false,
	)
}

func (c *GoCompiler) compileRangePatternNode(node *ast.RangeLiteralNode, val *goValue) *goValue {
	rangeVal := c.compileRangeLiteralNode(node)
	rangeType := rangeVal.elkType
	return c.compileMethodCallWithLiteralArgValuesAndName(
		rangeType,
		types.Bool{},
		"value.S(symbol.S_contains)",
		symbol.ReservedIdentifierName("contains"),
		[]*goValue{
			rangeVal,
			val,
		},
		node.Location(),
		false,
	)
}

func (c *GoCompiler) compileMapOrRecordPattern(val *goValue, typ types.Type, elementNodes []ast.PatternNode, loc *position.Location, isMap bool) *goValue {
	endLabel := c.registerGoLabel()
	resultVar := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
	c.emitAssignGoLocal(resultVar, trueGoValue)

	var mixin string
	if isMap {
		mixin = "value.MapMixin"
	} else {
		mixin = "value.RecordMixin"
	}
	isAResult := c.compileIsA(
		val,
		newGoValue(mixin, c.checker.Std(symbol.C_Mixin),
			value.FetchGoType("*value.Mixin")),
		types.Bool{},
		loc,
		false,
	)

	c.emitPatternUnmatchedJump(endLabel, resultVar, isAResult)

	for _, elementNode := range elementNodes {
		loc := elementNode.Location()
	elementSwitch:
		switch e := elementNode.(type) {
		case *ast.SymbolKeyValuePatternNode:
			keyName := identifierToName(e.Key)
			keyNameSymbol := c.emitSymbolValue(keyName)
			elementValue := c.wrapValueInTmpGoLocalVal(
				c.compileSubscript(val, keyNameSymbol, c.typeOf(e), loc, false),
			)
			patternResult := c.compilePattern(e.Value, elementValue)
			elementValue.markFree()

			c.emitPatternUnmatchedJump(endLabel, resultVar, patternResult)
		case *ast.KeyValuePatternNode:
			keyVal := c.compileExpression(e.Key, false)
			elementValue := c.wrapValueInTmpGoLocalVal(
				c.compileSubscript(val, keyVal, c.typeOf(e), loc, false),
			)
			patternResult := c.compilePattern(e.Value, elementValue)
			elementValue.markFree()

			c.emitPatternUnmatchedJump(endLabel, resultVar, patternResult)
		case *ast.PublicIdentifierNode:
			c.compileIdentifierMapPatternElement(val, e.Value, typ, loc)
		case *ast.PrivateIdentifierNode:
			c.compileIdentifierMapPatternElement(val, e.Value, typ, loc)
		case *ast.MacroArgumentNode:
			elementNode = e.Expression.(ast.PatternNode)
			goto elementSwitch
		default:
			c.addFailure(
				fmt.Sprintf("invalid map pattern element: %T", elementNode),
				loc,
			)
		}
	}

	c.emitGoLabel(endLabel)
	return newGoValueWithLocal(resultVar, types.Bool{}, false)
}

func (c *GoCompiler) newSmallIntValue(number int) *goValue {
	return newGoValue(
		fmt.Sprintf("value.SmallInt(%d)", number),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
	)
}

func (c *GoCompiler) compileListOrTuplePattern(val *goValue, elementType types.Type, elementNodes []ast.PatternNode, loc *position.Location, isList bool) *goValue {
	endLabel := c.registerGoLabel()
	resultVar := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
	c.emitAssignGoLocal(resultVar, trueGoValue)

	var restVariableName string
	elementBeforeRestCount := -1
	for i, element := range elementNodes {
	elementSwitch:
		switch e := element.(type) {
		case *ast.MacroArgumentNode:
			element = e.Expression.(ast.PatternNode)
			goto elementSwitch
		case *ast.RestPatternNode:
			if elementBeforeRestCount != -1 {
				c.addFailure(
					"there should be only a single rest element",
					element.Location(),
				)
			}
			elementBeforeRestCount = i

			identifier := e.Identifier
		identSwitch:
			switch ident := identifier.(type) {
			case *ast.PrivateIdentifierNode:
				restVariableName = ident.Value
			case *ast.PublicIdentifierNode:
				restVariableName = ident.Value
			case *ast.MacroArgumentNode:
				identifier = ident.Expression.(ast.IdentifierNode)
				goto identSwitch
			case nil:
			default:
				return errGoValue
			}
		}
	}

	elementAfterRestCount := len(elementNodes) - 1 - elementBeforeRestCount

	var restListVar *nativeElkLocal
	if restVariableName != "" {
		restVarType := types.NewGenericWithTypeArgs(
			c.checker.Std(symbol.C_ArrayList).(types.Namespace),
			elementType,
		)
		restArrayListVal := c.arrayListToGoSource(
			value.NewArrayListOfValue(0),
			restVarType,
		)

		restListVar = c.defineLocal(restVariableName, restVarType, restArrayListVal.goType, loc)
		c.emitAssignGoLocal(restListVar.goLocal, restArrayListVal)
	}

	var mixin string
	if isList {
		mixin = "value.ListMixin"
	} else {
		mixin = "value.TupleMixin"
	}
	isAResult := c.compileIsA(
		val,
		newGoValue(
			mixin,
			c.checker.Std(symbol.C_Mixin),
			value.FetchGoType("*value.Mixin"),
		),
		types.Bool{},
		loc,
		false,
	)
	c.emitPatternUnmatchedJump(endLabel, resultVar, isAResult)

	lengthVal := c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		c.checker.Std(symbol.C_Int),
		"value.S(symbol.L_length)",
		"length",
		[]*goValue{
			val,
		},
		loc,
		false,
	)
	lengthVar, lengthVal := c.wrapValueInTmpGoLocal(c.convertValueToSmallInt(lengthVal))
	defer lengthVar.markFree()

	if elementBeforeRestCount == -1 {
		c.emit("if %s != %d {\n", lengthVar.name, len(elementNodes))
		c.emitAssignGoLocal(resultVar, falseGoValue)
		c.emitGoto(endLabel)
		c.emit("}\n")
	} else {
		staticElementCount := elementBeforeRestCount + elementAfterRestCount
		c.emit("if %s < %d {\n", lengthVar.name, staticElementCount)
		c.emitAssignGoLocal(resultVar, falseGoValue)
		c.emitGoto(endLabel)
		c.emit("}\n")
	}

	elementsBeforeRest := elementNodes
	if elementBeforeRestCount != -1 {
		elementsBeforeRest = elementNodes[:elementBeforeRestCount]
	}
	for i, elementNode := range elementsBeforeRest {
		loc := elementNode.Location()
		elementVal := c.wrapValueInTmpGoLocalVal(
			c.compileSubscript(
				val,
				c.newSmallIntValue(i),
				elementType,
				loc,
				false,
			),
		)
		patternResult := c.compilePattern(elementNode, elementVal)
		elementVal.markFree()

		c.emitPatternUnmatchedJump(endLabel, resultVar, patternResult)
	}

	if elementBeforeRestCount != -1 {
		iteratorVar := c.defineTmpGoLocal(value.FetchGoType("value.SmallInt"))
		iteratorVal := newGoValueWithLocal(iteratorVar, c.checker.StdInt(), true)

		if restVariableName != "" {
			// adjust the length variable
			// length -= element_after_rest_count
			if elementAfterRestCount != 0 {
				c.emit("%s -= %d\n", lengthVar.name, elementAfterRestCount)
			}

			// create the iterator variable
			// i := element_before_rest_count
			c.emit("%s = %d\n", iteratorVar.name, elementBeforeRestCount)

			// loop header
			// i < length
			c.emit("for %s < %s {\n", iteratorVar.name, lengthVar.name)

			// loop body
			elementVal := c.compileSubscript(val, iteratorVal, elementType, loc, false)
			c.compileCollectionAppend(restListVar.goLocal, elementVal)

			// i++
			c.emit("%s++\n", iteratorVar.name)

			// loop end
			c.emit("}\n")
		} else {
			// create the iterator variable
			if elementAfterRestCount == 0 {
				// i := length
				c.emitAssignGoLocal(iteratorVar, lengthVal)
			} else {
				// i := length - element_after_rest_count
				c.emit("%s = %s - %d\n", iteratorVar.name, lengthVar.name, elementAfterRestCount)
			}
		}

		elementsAfterRest := elementNodes[elementBeforeRestCount+1:]
		for _, elementNode := range elementsAfterRest {
			loc := elementNode.Location()
			elementVal := c.wrapValueInTmpGoLocalVal(
				c.compileSubscript(
					val,
					iteratorVal,
					elementType,
					loc,
					false,
				),
			)
			patternResult := c.compilePattern(elementNode, elementVal)
			elementVal.markFree()

			c.emitPatternUnmatchedJump(endLabel, resultVar, patternResult)

			// i++
			c.emit("%s++\n", iteratorVar.name)
		}

		iteratorVar.markFree()
	}

	c.emitGoLabel(endLabel)
	return newGoValueWithLocal(resultVar, types.Bool{}, false)
}

func (c *GoCompiler) emitPatternUnmatchedJump(endLabel *goLabel, resultVar *goLocal, patternResult *goValue) {
	if patternResult.value != "value.True" {
		c.emit("if %s {\n", c.convertValueToNotBool(patternResult).fetchValue())
		c.emitAssignGoLocal(resultVar, falseGoValue)
		c.emitGoto(endLabel)
		c.emit("}\n")
	}
}

func (c *GoCompiler) compileSetPattern(val *goValue, elementNodes []ast.PatternNode, loc *position.Location) *goValue {
	endLabel := c.registerGoLabel()
	resultVar := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
	c.emitAssignGoLocal(resultVar, trueGoValue)

	var subPatternElements []ast.PatternNode

	var restElementIsPresent bool
	for _, elementNode := range elementNodes {
		switch e := elementNode.(type) {
		case *ast.RestPatternNode:
			if restElementIsPresent {
				c.addFailure(
					"there should be only a single rest element",
					elementNode.Location(),
				)
			}
			restElementIsPresent = true
		default:
			subPatternElements = append(subPatternElements, e)
		}
	}

	isAResult := c.compileIsA(
		val,
		newGoValue(
			"value.SetMixin",
			c.checker.Std(symbol.C_Set),
			value.FetchGoType("*value.Mixin"),
		),
		types.Bool{},
		loc,
		false,
	)
	c.emitPatternUnmatchedJump(endLabel, resultVar, isAResult)

	lengthVal := c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		c.checker.Std(symbol.C_Int),
		"value.S(symbol.L_length)",
		"length",
		[]*goValue{
			val,
		},
		loc,
		false,
	)

	if !restElementIsPresent {
		elementsLenVal := c.newSmallIntValue(len(subPatternElements))
		equalVal := c.compileEqual(lengthVal, elementsLenVal, types.Bool{}, loc, false)
		c.emitPatternUnmatchedJump(endLabel, resultVar, equalVal)
	} else {
		elementsLenVal := c.newSmallIntValue(len(subPatternElements))
		greaterEqualVal := c.compileGreaterEqual(lengthVal, elementsLenVal, types.Bool{}, loc, false)
		c.emitPatternUnmatchedJump(endLabel, resultVar, greaterEqualVal)
	}

subPatternLoop:
	for _, elementNode := range subPatternElements {
		switch elementNode.(type) {
		case *ast.PrivateIdentifierNode:
			continue subPatternLoop
		}

		loc := elementNode.Location()

		elementVal := c.compileExpression(elementNode.(ast.ExpressionNode), false)
		containsVal := c.compileMethodCallWithLiteralArgValuesAndName(
			val.elkType,
			types.Bool{},
			"value.S(symbol.L_contains)",
			"contains",
			[]*goValue{
				val,
				elementVal,
			},
			loc,
			false,
		)

		c.emitPatternUnmatchedJump(endLabel, resultVar, containsVal)
	}

	c.emitGoLabel(endLabel)
	return newGoValueWithLocal(resultVar, types.Bool{}, false)
}

func (c *GoCompiler) compileIdentifierMapPatternElement(val *goValue, name string, typ types.Type, loc *position.Location) {
	keyNameSymbol := c.emitSymbolValue(name)
	elementValue := c.compileSubscript(val, keyNameSymbol, typ, loc, false)

	var identVar *nativeElkLocal
	switch c.mode {
	case valuePatternDeclarationGoCompilerMode:
		identVar = c.defineLocal(name, elementValue.elkType, elementValue.goType, loc)
	default:
		identVar = c.defineLocalOverrideCurrentScope(name, elementValue.elkType, elementValue.goType, loc)
	}
	c.emitAssignGoLocal(identVar.goLocal, elementValue)
}

func (c *GoCompiler) compileObjectPatternNode(node *ast.ObjectPatternNode, val *goValue) *goValue {
	return c.compileObjectPattern(val, node.ObjectType, node.Attributes, node.Location())
}

func (c *GoCompiler) compileInferredObjectPatternNode(node *ast.InferredObjectPatternNode, val *goValue) *goValue {
	return c.compileObjectPattern(val, nil, node.Attributes, node.Location())
}

func (c *GoCompiler) compileObjectPattern(val *goValue, objectTypeNode ast.ComplexConstantNode, attributes []ast.PatternNode, loc *position.Location) *goValue {
	if len(attributes) == 0 && objectTypeNode == nil {
		return trueGoValue
	}

	if len(attributes) == 0 {
		classVal := c.compileExpression(objectTypeNode, false)
		isAResult := c.compileIsA(val, classVal, types.Bool{}, loc, false)
		return isAResult
	}

	resultVar := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
	c.emitAssignGoLocal(resultVar, trueGoValue)

	endLabel := c.registerGoLabel()
	if objectTypeNode != nil {
		classVal := c.compileExpression(objectTypeNode, false)
		isAResult := c.compileIsA(val, classVal, types.Bool{}, loc, false)
		c.emitPatternUnmatchedJump(endLabel, resultVar, isAResult)
	}

	for _, attr := range attributes {
		loc := attr.Location()
	attrSwitch:
		switch e := attr.(type) {
		case *ast.SymbolKeyValuePatternNode:
			methodName := identifierToName(e.Key)
			methodNameSym := c.emitSymbol(methodName)

			callVal := c.compileMethodCallWithLiteralArgValuesAndName(
				val.elkType,
				c.typeOf(e),
				methodNameSym,
				methodName,
				[]*goValue{
					val,
				},
				loc,
				false,
			)
			attrVal := c.wrapValueInTmpGoLocalVal(callVal)

			patternResult := c.compilePattern(e.Value, attrVal)
			attrVal.markFree()
			callVal.markFree()

			c.emitPatternUnmatchedJump(endLabel, resultVar, patternResult)
		case *ast.PublicIdentifierNode:
			c.compileIdentifierObjectPatternAttribute(e.Value, c.typeOf(e), val, loc)
		case *ast.PrivateIdentifierNode:
			c.compileIdentifierObjectPatternAttribute(e.Value, c.typeOf(e), val, loc)
		case *ast.MacroArgumentNode:
			attr = e.Expression.(ast.PatternNode)
			goto attrSwitch
		default:
			c.addFailure(
				fmt.Sprintf("invalid object pattern attribute: %T", attr),
				loc,
			)
		}
	}

	c.emitGoLabel(endLabel)
	return newGoValueWithLocal(resultVar, types.Bool{}, false)
}

func (c *GoCompiler) compileIdentifierObjectPatternAttribute(name string, returnType types.Type, val *goValue, loc *position.Location) {
	attrSymbol := c.emitSymbol(name)
	attrVal := c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		returnType,
		attrSymbol,
		name,
		[]*goValue{
			val,
		},
		loc,
		false,
	)

	var identVar *nativeElkLocal
	switch c.mode {
	case valuePatternDeclarationGoCompilerMode:
		identVar = c.defineLocal(name, attrVal.elkType, attrVal.goType, loc)
	default:
		identVar = c.defineLocalOverrideCurrentScope(name, attrVal.elkType, attrVal.goType, loc)
	}
	c.emitAssignGoLocal(identVar.goLocal, attrVal)
}

func (c *GoCompiler) compileAsPatternNode(node *ast.AsPatternNode, val *goValue) *goValue {
	loc := node.Location()
	varName := identifierToName(node.Name)

	var local *nativeElkLocal
	switch c.mode {
	case valuePatternDeclarationGoCompilerMode:
		local = c.defineLocal(varName, val.elkType, val.goType, loc)
	default:
		local = c.defineLocalOverrideCurrentScope(varName, val.elkType, val.goType, loc)
	}
	c.emitAssignGoLocal(local.goLocal, val)
	return c.compilePattern(node.Pattern, val)
}

type goLabel struct {
	name string
	used bool
}

func newGoLabel(name string, used bool) *goLabel {
	return &goLabel{
		name: name,
		used: used,
	}
}

func (c *GoCompiler) registerGoLabel() *goLabel {
	c.goLabelCounter++
	return newGoLabel(
		fmt.Sprintf("lbl%d", c.goLabelCounter),
		false,
	)
}

func (c *GoCompiler) registerUsedGoLabel() *goLabel {
	label := c.registerGoLabel()
	label.used = true
	return label
}

func (c *GoCompiler) emitGoLabel(label *goLabel) {
	if label.used {
		c.emit("%s:\n", label.name)
	}
}

func (c *GoCompiler) emitGoLabelWithComment(label *goLabel, comment string) {
	if label.used {
		c.emit("%s: // %s \n", label.name, comment)
	}
}

func (c *GoCompiler) emitGoto(label *goLabel) {
	label.used = true
	c.emit("goto %s\n", label.name)
}

// Compile a for in loop eg. `println(i) for i in [1, 2]`
func (c *GoCompiler) compileModifierForInNode(label string, node *ast.ModifierForInNode, valueIsIgnored bool) *goValue {
	return c.compileForIn(
		label,
		node.Pattern,
		node.InExpression,
		func() *goValue {
			return c.compileExpression(node.ThenExpression, false)
		},
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

// Compile a for in loop eg. `for i in [1, 2] then println(i)`
func (c *GoCompiler) compileForInExpressionNode(label string, node *ast.ForInExpressionNode, valueIsIgnored bool) *goValue {
	return c.compileForIn(
		label,
		node.Pattern,
		node.InExpression,
		func() *goValue {
			return c.compileStatements(node.ThenBody, false)
		},
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileForIn(
	label string,
	param ast.PatternNode,
	inExpression ast.ExpressionNode,
	then func() *goValue,
	typ types.Type,
	loc *position.Location,
	valueIsIgnored bool,
) *goValue {
	if result := c.compileForInAsNumericFor(label, param, inExpression, then, typ, loc, valueIsIgnored); result != nil {
		return result
	}

	var result *goValue
	var resultVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		goType := c.elkTypeToGoType(typ, false)
		resultVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(resultVar, typ, false)

		if c.checker.IsSubtype(types.Nil{}, typ) {
			c.emit("%s = value.Nil\n", resultVar.name)
		}
	}

	scope := c.enterLoopScope(label, resultVar, false, false)

	inVal := c.compileExpression(inExpression, false)
	inExpressionType := c.typeOf(inExpression)
	nextType, _ := c.checker.GetIteratorElementType(inExpressionType)
	loopTmpVar := c.defineTmpGoLocal(goValueType)
	loopTmpVal := newGoValueWithLocal(loopTmpVar, nextType, true)
	c.registerUnoptimisableErr()

	prevBuff := c.switchNewBuffer()
	c.emit("for %s, err = range vm.Iterate(thread, %s) {\n", loopTmpVar.name, c.convertValueToWiderType(inVal).fetchValue())

	c.withGoScope(func() {
		patternResult := c.compilePattern(param, loopTmpVal)
		loopTmpVal.markFree()

		if patternResult.value != "value.True" {
			c.emit("if %s {\n", c.convertValueToNotBool(patternResult).fetchValue())
			errVal := newGoValue(
				"value.NewPatternNotMatchedInForInLoopError()",
				c.checker.Std(symbol.C_Error),
				value.FetchGoType("*value.Object"),
			)
			c.emitThrow(errVal)
			c.emit("}\n")
		}

		// loop body
		then()
	})

	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()
	return result
}

func (c *GoCompiler) compileForInAsNumericFor(
	label string,
	param ast.PatternNode,
	inExpression ast.ExpressionNode,
	then func() *goValue,
	typ types.Type,
	loc *position.Location,
	valueIsIgnored bool,
) *goValue {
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
		return nil
	}

inSwitch:
	switch in := inExpression.(type) {
	case *ast.RangeLiteralNode:
		return c.compileForInRangeLiteralAsNumericFor(label, in, then, paramExpr, paramName, typ, loc, valueIsIgnored)
	case *ast.IntLiteralNode:
		return c.compileForInIntLiteralAsNumericFor(label, in, then, paramExpr, paramName, typ, loc, valueIsIgnored)
	case *ast.MacroArgumentNode:
		inExpression = in.Expression
		goto inSwitch
	}

	inExpressionType := c.typeOf(inExpression)
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_Range)) {
		return c.compileForInRangeAsNumericFor(label, inExpression, then, paramExpr, paramName, typ, loc, valueIsIgnored)
	}
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_Int)) {
		return c.compileForInIntAsNumericFor(label, inExpression, then, paramExpr, paramName, typ, loc, valueIsIgnored)
	}

	return nil
}

func (c *GoCompiler) compileForInRangeLiteralAsNumericFor(label string, inRange *ast.RangeLiteralNode, then func() *goValue, paramExpr ast.ExpressionNode, paramName string, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if inRange.Start == nil {
		return nil
	}

	startType := c.typeOf(inRange.Start)
	var paramLocal *nativeElkLocal
	var paramVal *goValue

	var op token.Type
	switch inRange.Op.Type {
	case token.CLOSED_RANGE_OP:
		op = token.LESS_EQUAL
	case token.RIGHT_OPEN_RANGE_OP:
		op = token.LESS
	case token.LEFT_OPEN_RANGE_OP:
		op = token.LESS_EQUAL
	case token.OPEN_RANGE_OP:
		op = token.LESS
	default:
		panic(fmt.Sprintf("invalid range op: %s", inRange.Op.Type.String()))
	}

	init := func() {
		paramLocal = c.defineLocal(paramName, startType, c.elkTypeToGoType(startType, false), paramExpr.Location())
		paramVal = newGoValueWithLocal(paramLocal.goLocal, paramLocal.elkType, true)
		var initVal *goValue

		switch inRange.Op.Type {
		case token.CLOSED_RANGE_OP:
			initVal = c.compileExpression(inRange.Start, false)
		case token.RIGHT_OPEN_RANGE_OP:
			initVal = c.compileExpression(inRange.Start, false)
		case token.LEFT_OPEN_RANGE_OP:
			startVal := c.compileExpression(inRange.Start, false)
			initVal = c.compileIncrement(
				startVal,
				startVal.elkType,
				loc,
				false,
			)
		case token.OPEN_RANGE_OP:
			startVal := c.compileExpression(inRange.Start, false)
			initVal = c.compileIncrement(
				startVal,
				startVal.elkType,
				loc,
				false,
			)
		default:
			panic(fmt.Sprintf("invalid range op: %s", inRange.Op.Type.String()))
		}

		c.emitAssignGoLocal(paramLocal.goLocal, initVal)
	}

	increment := func() {
		c.emitAssignGoLocal(
			paramLocal.goLocal,
			c.compileIncrement(
				paramVal,
				paramVal.elkType,
				loc,
				false,
			),
		)
	}

	var cond func() *goValue
	if inRange.End != nil {
		cond = func() *goValue {
			return c.compileBinaryExpression(
				paramVal,
				c.compileExpression(inRange.End, false),
				types.Bool{},
				op,
				loc,
				false,
			)
		}
	}

	return c.compileNumericForVal(
		label,
		init,
		cond,
		increment,
		then,
		typ,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileForInRangeAsNumericFor(label string, inRange ast.ExpressionNode, then func() *goValue, paramExpr ast.ExpressionNode, paramName string, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	inExpressionType := c.typeOf(inRange).(*types.Generic)

	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_BeginlessClosedRange)) ||
		c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_BeginlessOpenRange)) {
		return nil
	}

	var cmpOp token.Type
	if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_ClosedRange)) {
		cmpOp = token.LESS_EQUAL
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_RightOpenRange)) {
		cmpOp = token.LESS
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_OpenRange)) {
		cmpOp = token.LESS
	} else if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_LeftOpenRange)) {
		cmpOp = token.LESS_EQUAL
	}

	rangeType, rangeIsGeneric := c.typeOf(inRange).(*types.Generic)
	if !rangeIsGeneric {
		return nil
	}

	elementType := rangeType.TypeArguments.Get(0).Type
	var paramLocal *nativeElkLocal
	var paramVal *goValue
	var rangeVal *goValue
	defer func() {
		if rangeVal != nil {
			rangeVal.markFree()
		}
	}()

	init := func() {
		paramLocal = c.defineLocal(paramName, elementType, c.elkTypeToGoType(elementType, false), paramExpr.Location())
		paramVal = newGoValueWithLocal(paramLocal.goLocal, paramLocal.elkType, true)
		_, rangeVal = c.wrapValueInTmpGoLocal(c.compileExpression(inRange, false))

		startSymbol := c.emitSymbol("start")
		initVal := c.compileMethodCallWithLiteralArgValuesAndName(
			rangeType,
			elementType,
			startSymbol,
			"start",
			[]*goValue{
				rangeVal,
			},
			loc,
			false,
		)

		if c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_OpenRange)) ||
			c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_LeftOpenRange)) ||
			c.checker.IsSubtype(inExpressionType, c.checker.Std(symbol.C_EndlessOpenRange)) {
			initVal = c.compileIncrement(
				initVal,
				elementType,
				loc,
				false,
			)
		}

		c.emitAssignGoLocal(paramLocal.goLocal, initVal)
	}

	increment := func() {
		c.emitAssignGoLocal(
			paramLocal.goLocal,
			c.compileIncrement(
				paramVal,
				paramVal.elkType,
				loc,
				false,
			),
		)
	}

	var endVal *goValue
	defer func() {
		if endVal != nil {
			endVal.markFree()
		}
	}()

	var cond func() *goValue
	if cmpOp != token.ZERO_VALUE {
		cond = func() *goValue {
			endSymbol := c.emitSymbol("end")
			_, endVal := c.wrapValueInTmpGoLocal(
				c.compileMethodCallWithLiteralArgValuesAndName(
					rangeType,
					elementType,
					endSymbol,
					"end",
					[]*goValue{
						rangeVal,
					},
					loc,
					false,
				),
			)
			return c.compileBinaryExpression(
				paramVal,
				endVal,
				types.Bool{},
				cmpOp,
				loc,
				false,
			)
		}
	}

	return c.compileNumericForVal(
		label,
		init,
		cond,
		increment,
		then,
		typ,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileForInIntLiteralAsNumericFor(label string, inInt *ast.IntLiteralNode, then func() *goValue, paramExpr ast.ExpressionNode, paramName string, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	i, err := value.ParseBigInt(inInt.Value, 0)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), inInt.Location())
		return errGoValue
	}
	isSmallInt := i.IsSmallInt()

	var paramLocal *nativeElkLocal
	var paramType *value.GoType
	var paramVal *goValue

	init := func() {
		if isSmallInt {
			paramType = value.FetchGoType("value.SmallInt")
			paramLocal = c.defineLocal(paramName, c.checker.Std(symbol.C_Int), paramType, paramExpr.Location())
		} else {
			paramType = goValueType
			paramLocal = c.defineLocal(paramName, c.checker.Std(symbol.C_Int), paramType, paramExpr.Location())
		}
		paramVal = newGoValueWithLocal(paramLocal.goLocal, paramLocal.elkType, true)

		var initVal *goValue
		if isSmallInt {
			initVal = newGoValue("value.SmallInt(0)", c.checker.Std(symbol.C_Int), paramType)
		} else {
			initVal = newGoValue("value.SmallInt(0).ToValue()", c.checker.Std(symbol.C_Int), paramType)
		}
		c.emitAssignGoLocal(paramLocal.goLocal, initVal)
	}
	increment := func() {
		if isSmallInt {
			c.emit("%s++\n", paramLocal.goLocal.name)
		} else {
			c.emitAssignGoLocal(
				paramLocal.goLocal,
				c.compileIncrement(
					paramVal,
					paramVal.elkType,
					loc,
					false,
				),
			)
		}
	}

	cond := func() *goValue {
		return c.compileBinaryExpression(
			paramVal,
			c.compileExpression(inInt, false),
			types.Bool{},
			token.LESS,
			loc,
			false,
		)
	}
	return c.compileNumericForVal(
		label,
		init,
		cond,
		increment,
		then,
		typ,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileForInIntAsNumericFor(label string, inInt ast.ExpressionNode, then func() *goValue, paramExpr ast.ExpressionNode, paramName string, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	paramType := goValueType
	var paramLocal *nativeElkLocal
	var paramVal *goValue

	init := func() {
		paramLocal = c.defineLocal(paramName, c.checker.Std(symbol.C_Int), paramType, paramExpr.Location())
		paramVal = newGoValueWithLocal(paramLocal.goLocal, paramLocal.elkType, true)

		initVal := newGoValue("value.SmallInt(0).ToValue()", c.checker.Std(symbol.C_Int), paramType)
		c.emitAssignGoLocal(paramLocal.goLocal, initVal)
	}
	increment := func() {

		c.emitAssignGoLocal(
			paramLocal.goLocal,
			c.compileIncrement(
				paramVal,
				paramVal.elkType,
				loc,
				false,
			),
		)
	}

	cond := func() *goValue {
		return c.compileBinaryExpression(
			paramVal,
			c.compileExpression(inInt, false),
			types.Bool{},
			token.LESS,
			loc,
			false,
		)
	}
	return c.compileNumericForVal(
		label,
		init,
		cond,
		increment,
		then,
		typ,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileSimpleSymbolLiteralNode(node *ast.SimpleSymbolLiteralNode) *goValue {
	varName := c.emitSymbol(node.Content)
	return newGoValue(
		varName,
		c.typeOf(node),
		value.FetchGoType("value.Symbol"),
	)
}

func (c *GoCompiler) compileCharLiteralNode(node *ast.CharLiteralNode) *goValue {
	return newGoValue(
		fmt.Sprintf("value.Char(%q)", node.Value),
		c.typeOf(node),
		value.FetchGoType("value.Char"),
	)
}

func (c *GoCompiler) compileRawCharLiteralNode(node *ast.RawCharLiteralNode) *goValue {
	return newGoValue(
		fmt.Sprintf("value.Char(%q)", node.Value),
		c.typeOf(node),
		value.FetchGoType("value.Char"),
	)
}

func (c *GoCompiler) compileRangeLiteralNode(node *ast.RangeLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	if node.Start == nil {
		end := c.compileExpression(node.End, false)

		switch node.Op.Type {
		case token.CLOSED_RANGE_OP, token.LEFT_OPEN_RANGE_OP:
			end := c.convertValueToWiderType(end)
			return newGoValueWithDependencies(
				fmt.Sprintf("value.NewBeginlessClosedRange(%s)", end.value),
				c.typeOf(node),
				value.FetchGoType("*value.BeginlessClosedRange"),
				end,
			)
		case token.RIGHT_OPEN_RANGE_OP, token.OPEN_RANGE_OP:
			end := c.convertValueToWiderType(end)
			return newGoValueWithDependencies(
				fmt.Sprintf("value.NewBeginlessOpenRange(%s)", end.value),
				c.typeOf(node),
				value.FetchGoType("*value.BeginlessOpenRange"),
				end,
			)
		default:
			panic(fmt.Sprintf("invalid range operator: %#v", node.Op))
		}
	}
	if node.End == nil {
		start := c.compileExpression(node.Start, false)

		switch node.Op.Type {
		case token.CLOSED_RANGE_OP, token.RIGHT_OPEN_RANGE_OP:
			start := c.convertValueToWiderType(start)
			return newGoValueWithDependencies(
				fmt.Sprintf("value.NewEndlessClosedRange(%s)", start.value),
				c.typeOf(node),
				value.FetchGoType("*value.EndlessClosedRange"),
				start,
			)
		case token.LEFT_OPEN_RANGE_OP, token.OPEN_RANGE_OP:
			start := c.convertValueToWiderType(start)
			return newGoValueWithDependencies(
				fmt.Sprintf("value.NewEndlessOpenRange(%s)", start.value),
				c.typeOf(node),
				value.FetchGoType("*value.EndlessOpenRange"),
				start,
			)
		default:
			panic(fmt.Sprintf("invalid range operator: %#v", node.Op))
		}
	}

	start := c.compileExpression(node.Start, false)
	end := c.compileExpression(node.End, false)
	switch node.Op.Type {
	case token.CLOSED_RANGE_OP:
		start := c.convertValueToWiderType(start)
		end := c.convertValueToWiderType(end)
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NewClosedRange(%s, %s)", start.value, end.value),
			c.typeOf(node),
			value.FetchGoType("*value.ClosedRange"),
			start, end,
		)
	case token.OPEN_RANGE_OP:
		start := c.convertValueToWiderType(start)
		end := c.convertValueToWiderType(end)
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NewOpenRange(%s, %s)", start.value, end.value),
			c.typeOf(node),
			value.FetchGoType("*value.OpenRange"),
			start, end,
		)
	case token.LEFT_OPEN_RANGE_OP:
		start := c.convertValueToWiderType(start)
		end := c.convertValueToWiderType(end)
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NewLeftOpenRange(%s, %s)", start.value, end.value),
			c.typeOf(node),
			value.FetchGoType("*value.LeftOpenRange"),
			start, end,
		)
	case token.RIGHT_OPEN_RANGE_OP:
		start := c.convertValueToWiderType(start)
		end := c.convertValueToWiderType(end)
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NewRightOpenRange(%s, %s)", start.value, end.value),
			c.typeOf(node),
			value.FetchGoType("*value.RightOpenRange"),
			start, end,
		)
	default:
		panic(fmt.Sprintf("invalid range operator: %#v", node.Op))
	}
}

func (c *GoCompiler) compileBreakExpressionNode(node *ast.BreakExpressionNode) *goValue {
	var value *goValue
	if node.Value == nil {
		value = nilGoValue
	} else {
		value = c.compileExpression(node.Value, false)
	}

	elkLabelName := identifierToName(node.Label)
	loopInfo, catchInfoSlice := c.findLoopInfoAndGatherCatchInfo(elkLabelName, node.Location())
	if loopInfo == nil {
		return neverGoValue
	}

	loopInfo.markLoopLabelUsed()

	if loopInfo.resultVar != nil {
		c.emitAssignGoLocal(loopInfo.resultVar, value)
	}

	for _, catchInfo := range catchInfoSlice {
		c.compileFinallyFromCatchInfo(catchInfo)
	}

	c.emit("break %s\n", loopInfo.loopGoLabel.name)
	return neverGoValue
}

func (c *GoCompiler) compileFinallyFromCatchInfo(catchInfo *nativeCatchInfo) {
	finally := catchInfo.finallyData
	if finally == nil {
		return
	}

	prevScopes := c.scopes
	prevLoopInfo := c.loopInfo
	prevCatchInfo := c.catchInfo

	c.scopes = finally.scopes
	c.loopInfo = finally.loopInfo
	c.catchInfo = finally.catchInfo

	c.enterDefaultScope()
	c.compileFinallyBody(finally.body)
	c.leaveScope()

	c.scopes = prevScopes
	c.catchInfo = prevCatchInfo
	c.loopInfo = prevLoopInfo
}

func (c *GoCompiler) compileFinallyBody(body nativeFinallyBody) {
	if len(body.nodes) > 0 {
		c.compileStatements(body.nodes, true)
		return
	}
	if len(body.goSource) > 0 {
		c.emitBytes(body.goSource)
		return
	}
}

func (c *GoCompiler) compileContinueExpressionNode(node *ast.ContinueExpressionNode) *goValue {
	var value *goValue
	if node.Value == nil {
		value = nilGoValue
	} else {
		value = c.compileExpression(node.Value, false)
	}

	elkLabelName := identifierToName(node.Label)
	loopInfo, catchInfoSlice := c.findLoopInfoAndGatherCatchInfo(elkLabelName, node.Location())
	if loopInfo == nil {
		return neverGoValue
	}

	if loopInfo.resultVar != nil {
		c.emitAssignGoLocal(loopInfo.resultVar, value)
	}

	for _, catchInfo := range catchInfoSlice {
		c.compileFinallyFromCatchInfo(catchInfo)
	}

	if loopInfo.continueGoLabel != nil {
		loopInfo.markContinueLabelUsed()
		c.emit("goto %s\n", loopInfo.continueGoLabel.name)
	} else {
		loopInfo.markLoopLabelUsed()
		c.emit("continue %s\n", loopInfo.loopGoLabel.name)
	}
	return neverGoValue
}

func (c *GoCompiler) emitAssignGoLocalByName(name string, localType *value.GoType, val *goValue) {
	if val.isNever() {
		return
	}

	if localType.Name == "value.Value" {
		c.emit("%s = %s\n", name, c.convertValueToWiderType(val).fetchValue())
	} else {
		c.emit("%s = %s\n", name, c.convertValueToNarrowerType(val).fetchValue())
	}
}

func (c *GoCompiler) emitAssignGoLocal(local *goLocal, val *goValue) {
	c.emitAssignGoLocalByName(local.name, local.goType, val)
}

func (c *GoCompiler) emitAssignGoLocalInValue(local *goValue, val *goValue) {
	c.emitAssignGoLocalByName(local.value, local.goType, val)
}

// Compile a numeric for loop eg. `for i := 0; i < 5; i += 1 then println(i)`
func (c *GoCompiler) compileNumericForExpressionNode(label string, node *ast.NumericForExpressionNode, valueIsIgnored bool) *goValue {
	location := node.Location()

	if node.Initialiser == nil && node.Condition == nil && node.Increment == nil {
		// the loop is endless
		return c.compileLoop(label, node.ThenBody, c.typeOf(node), valueIsIgnored)
	}

	return c.compileNumericFor(
		label,
		node.Initialiser,
		node.Condition,
		node.Increment,
		func() *goValue {
			return c.compileStatements(node.ThenBody, valueIsIgnored)
		},
		c.typeOf(node),
		location,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileNumericFor(label string, init, cond, increment ast.ExpressionNode, then func() *goValue, typ types.Type, location *position.Location, valueIsIgnored bool) *goValue {
	return c.compileNumericForVal(
		label,
		func() {
			c.compileExpression(init, true)
		},
		func() *goValue {
			if cond == nil {
				return nil
			}
			return c.compileExpression(cond, false)
		},
		func() {
			c.compileExpression(increment, true)
		},
		then,
		typ,
		location,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileNumericForVal(label string, init func(), cond func() *goValue, increment func(), then func() *goValue, typ types.Type, location *position.Location, valueIsIgnored bool) *goValue {
	var result *goValue
	var tmpVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		goType := c.elkTypeToGoType(typ, false)
		tmpVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(tmpVar, typ, false)

		if c.checker.IsSubtype(types.Nil{}, typ) {
			c.emit("%s = value.Nil\n", tmpVar.name)
		}
	}

	scope := c.enterLoopScope(label, tmpVar, true, true)

	outerGoScope := c.enterGoScope()
	// loop initialiser eg. `i := 0`
	if init != nil {
		init()
	}

	prevBuff := c.switchNewBuffer()
	// loop start
	c.emit("for {\n")

	c.emit("{\n")
	for _, local := range outerGoScope.All() {
		c.emit("%[1]s := %[1]s\n", local.name)
	}
	c.leaveGoScope()
	c.mergeGoScope(outerGoScope)

	c.withGoScope(func() {
		// loop condition eg. `i < 5`
		if cond != nil {
			condVal := cond()
			if condVal != nil {
				c.emit("if %s { break }\n", c.convertValueToNotBool(condVal).fetchValue())
			}
		}

		// loop body
		thenVal := then()

		if !valueIsIgnored {
			c.emitAssignGoLocal(tmpVar, thenVal)
		}

		c.emitGoLabel(scope.loopInfo.continueGoLabel)
	})
	c.emit("}\n")

	if increment != nil {
		// increment step eg. `i += 1`
		increment()
	}

	// after loop
	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()

	return result
}

func (c *GoCompiler) compileLoopExpressionNode(label string, node *ast.LoopExpressionNode, valueIsIgnored bool) *goValue {
	return c.compileLoop(label, node.ThenBody, c.typeOf(node), valueIsIgnored)
}

func (c *GoCompiler) compileLoop(label string, body []ast.StatementNode, elkType types.Type, valueIsIgnored bool) *goValue {
	var result *goValue
	var tmpVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		goType := c.elkTypeToGoType(elkType, false)
		tmpVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(tmpVar, elkType, false)

		if c.checker.IsSubtype(types.Nil{}, elkType) {
			c.emit("%s = value.Nil\n", tmpVar.name)
		}
	}

	scope := c.enterLoopScope(label, tmpVar, false, false)

	prevBuff := c.switchNewBuffer()
	c.emit("for {\n")
	c.withGoScope(func() {
		c.compileStatements(body, true)
	})
	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()
	return result
}

// Switch to the given buffer and return the previous one
func (c *GoCompiler) switchBuffer(buff *bytes.Buffer) *bytes.Buffer {
	prevBuff := c.buff
	c.buff = buff
	return prevBuff
}

// Switch to a new buffer and return the previous one
func (c *GoCompiler) switchNewBuffer() *bytes.Buffer {
	return c.switchBuffer(&bytes.Buffer{})
}

func (c *GoCompiler) compileThrowExpressionNode(node *ast.ThrowExpressionNode) *goValue {
	var val *goValue
	if node.Value != nil {
		val = c.compileExpression(node.Value, false)
	} else {
		val = newGoValue(
			"value.NewError(value.ErrorClass, \"error\")",
			c.checker.Std(symbol.C_Error),
			value.FetchGoType("*value.Object"),
		)
	}
	c.emitThrow(val)
	return nilGoValue
}

func (c *GoCompiler) compileUnhygienicExpressionNode(node *ast.UnhygienicNode, valueIsIgnored bool) *goValue {
	prevUnhygienic := c.unhygienic
	c.unhygienic = true

	val := c.compileExpression(node.Node.(ast.ExpressionNode), valueIsIgnored)

	c.unhygienic = prevUnhygienic
	return val
}

func (c *GoCompiler) compileMacroBoundaryNode(node *ast.MacroBoundaryNode, valueIsIgnored bool) *goValue {
	c.enterScope(macroBoundaryNativeElkScopeType)
	val := c.compileStatements(node.Body, valueIsIgnored)
	c.leaveScope()

	return val
}

func (c *GoCompiler) compileDoExpressionNode(node *ast.DoExpressionNode, valueIsIgnored bool) *goValue {
	return c.compileDo(
		func() *goValue {
			return c.compileStatements(node.Body, valueIsIgnored)
		},
		node.Catches,
		makeNativeFinallyNodes(node.Finally),
		c.typeOf(node),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileQuoteExpressionNode(node *ast.QuoteExpressionNode) *goValue {
	location := node.Location()

	var newNode ast.ExpressionNode
	if expr := node.SingleExpression(); expr != nil {
		newNode = expr
	} else {
		newNode = ast.NewDoExpressionNode(location, node.Body, nil, nil)
	}

	var unquoteVals []*goValue
	ast.Traverse(
		node,
		func(node, parent ast.Node) ast.TraverseOption {
			switch node := node.(type) {
			case *ast.UnquoteNode:
				unquoteVals = append(unquoteVals, c.compileExpression(node, false))
				return ast.TraverseSkip
			}

			return ast.TraverseContinue
		},
		nil,
	)

	resultTmp := c.defineTmpGoLocal(value.FetchGoType("ast.Node"))
	var nodeVal *goValue
	if len(unquoteVals) > 0 {
		spliceInfo := newGoAstSpliceInfo(unquoteVals)
		nodeVal = c.astNodeToGoSource(newNode, spliceInfo)
	} else {
		nodeVal = c.astNodeToGoSource(newNode, nil)
	}

	c.emit(
		"%s = %s\n",
		resultTmp.name,
		nodeVal.fetchValue(),
	)
	return newGoValueWithLocal(resultTmp, c.AstNodeType(), false)
}

func (c *GoCompiler) compileUnquoteNode(node *ast.UnquoteNode, valueIsIgnored bool) *goValue {
	exprType := c.typeOf(node.Expression)

	var methodNameSym string
	var methodName string
	var nodeType types.Type
	switch node.Kind {
	case ast.UNQUOTE_EXPRESSION_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_ExpressionNode)
		methodName = "to_ast_expr_node"
		methodNameSym = "symbol.L_to_ast_expr_node"
	case ast.UNQUOTE_CONSTANT_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_ConstantNode)
		methodName = "to_ast_const_node"
		methodNameSym = "symbol.L_to_ast_const_node"
	case ast.UNQUOTE_COMPLEX_CONSTANT_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_ComplexConstantNode)
		methodName = "to_ast_complex_const_node"
		methodNameSym = "symbol.L_to_ast_complex_const_node"
	case ast.UNQUOTE_PATTERN_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_PatternNode)
		methodName = "to_ast_pattern_node"
		methodNameSym = "symbol.L_to_ast_pattern_node"
	case ast.UNQUOTE_PATTERN_EXPRESSION_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_LiteralPatternNode)
		methodName = "to_ast_pattern_expr_node"
		methodNameSym = "symbol.L_to_ast_pattern_expr_node"
	case ast.UNQUOTE_TYPE_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_TypeNode)
		methodName = "to_ast_type_node"
		methodNameSym = "symbol.L_to_ast_type_node"
	case ast.UNQUOTE_IDENTIFIER_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_IdentifierNode)
		methodName = "to_ast_ident_node"
		methodNameSym = "symbol.L_to_ast_ident_node"
	case ast.UNQUOTE_INSTANCE_VARIABLE_KIND:
		nodeType = types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_InstanceVariableNode)
		methodName = "to_ast_ivar_node"
		methodNameSym = "symbol.L_to_ast_ivar_node"
	default:
		panic(fmt.Sprintf("invalid unquote kind %d", node.Kind))
	}

	expr := c.compileExpression(node.Expression, false)
	if c.checker.IsSubtype(expr.elkType, nodeType) {
		return expr
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		exprType,
		nodeType,
		methodNameSym,
		methodName,
		[]*goValue{expr},
		node.Expression.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) AstNodeType() types.Type {
	return types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_Node)
}

const deferFnsVarName = "deferFns"

func (c *GoCompiler) compileWithDefer(body func() *goValue, typ types.Type, valueIsIgnored bool) *goValue {
	if !c.hasDefer {
		return body()
	}

	c.registerGoLocal(deferFnsVarName, value.FetchGoType("[]func(*vm.Thread) value.Value"))

	c.registerUnoptimisableErr()
	origBuff := c.switchNewBuffer()
	c.emit("for i := len(deferFns)-1; i >= 0; i-- {\n")
	c.emit("fn := deferFns[i]\n")
	c.emit("err = fn(thread)\n")
	c.emitErrorPropagation()
	c.emit("}\n")
	finallyBuff := c.switchBuffer(origBuff)

	return c.compileDo(
		body,
		nil,
		makeNativeFinallyGoSource(finallyBuff.Bytes()),
		typ,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileDo(body func() *goValue, catches []*ast.CatchNode, finally nativeFinallyBody, typ types.Type, valueIsIgnored bool) *goValue {
	finallyIsPresent := finally.isPresent()
	if len(catches) <= 0 && !finallyIsPresent {
		// simple block without catch and finally
		c.enterDefaultScope()
		then := body()
		c.leaveScope()

		return then
	}

	var resultVar *goLocal
	var resultVal *goValue

	var finallyData *nativeFinallyData
	if finallyIsPresent {
		finallyData = newNativeFinallyData(
			finally,
			slices.Clone(c.scopes),
			slices.Clone(c.loopInfo),
			slices.Clone(c.catchInfo),
		)
	}
	catchLabel := c.registerGoLabel()
	c.enterCatchScope(catchLabel, finallyData)

	thenVal := body()
	if valueIsIgnored {
		resultVal = nilGoValue
	} else if catchLabel.used {
		resultVar = c.defineTmpGoLocal(c.elkTypeToGoType(typ, false))
		resultVal = newGoValueWithLocal(resultVar, typ, false)
		c.emitAssignGoLocal(resultVar, thenVal)
	} else {
		resultVal = thenVal
	}

	c.leaveScope()

	if finallyIsPresent {
		// finally post do statements
		// only executed on the happy path
		c.enterDefaultScope()
		c.compileFinallyBody(finally)
		c.leaveScope()
	}

	if catchLabel.used {
		finallyAfterCatchLabel := c.registerGoLabel()
		endLabel := c.registerUsedGoLabel()
		c.emitGoto(endLabel)

		c.emitGoLabel(catchLabel)

		errVar := c.defineTmpGoLocal(goValueType)
		errVal := newGoValueWithLocal(errVar, types.Any{}, true)
		c.emit("%s = err\n", errVar.name)

		for _, catchNode := range catches {
			c.enterDefaultScope()

			location := catchNode.Location()

			if catchNode.StackTraceVar != nil {
				stackTraceVarName := identifierToName(catchNode.StackTraceVar)
				stackTraceType := c.typeOf(catchNode.StackTraceVar)
				stackTraceVar := c.defineLocal(stackTraceVarName, stackTraceType, c.elkTypeToGoType(stackTraceType, false), location)
				if stackTraceVar != nil {
					c.emit("%s = thread.ErrStackTrace().ToValue()\n", stackTraceVar.goLocal.name)
				}
			}

			patternResult := c.compilePattern(catchNode.Pattern, errVal)
			c.emit("if %s {\n", c.convertValueToBool(patternResult).fetchValue())
			catchResult := c.compileStatements(catchNode.Body, valueIsIgnored)
			if !valueIsIgnored {
				c.emitAssignGoLocal(resultVar, catchResult)
			}

			if finallyIsPresent {
				c.emitGoto(finallyAfterCatchLabel)
			} else {
				c.emitGoto(endLabel)
			}

			c.emit("}\n")

			c.leaveScope()
		}

		if finallyIsPresent {
			// finally when the exception wasn't caught
			// results in the exception being rethrown
			c.enterDefaultScope()
			c.compileFinallyBody(finally)
			c.leaveScope()
		}

		c.emitRethrow(errVal)
		errVal.markFree()

		if finallyIsPresent && len(catches) > 0 {
			// finally after a successful catch
			// does not rethrow, just continues the regular flow
			c.emitGoLabel(finallyAfterCatchLabel)

			c.enterDefaultScope()
			c.compileFinallyBody(finally)
			c.leaveScope()
		}

		c.emitGoLabel(endLabel)
	}

	return resultVal
}

// Compile a labeled expression eg. `$foo: println("bar")`
func (c *GoCompiler) compileLabeledExpressionNode(node *ast.LabeledExpressionNode, valueIsIgnored bool) *goValue {
	switch expr := node.Expression.(type) {
	case *ast.WhileExpressionNode:
		return c.compileWhileExpressionNode(node.Label, expr, valueIsIgnored)
	case *ast.UntilExpressionNode:
		return c.compileUntilExpressionNode(node.Label, expr, valueIsIgnored)
	case *ast.LoopExpressionNode:
		return c.compileLoopExpressionNode(node.Label, expr, valueIsIgnored)
	case *ast.NumericForExpressionNode:
		return c.compileNumericForExpressionNode(node.Label, expr, valueIsIgnored)
	case *ast.ForInExpressionNode:
		return c.compileForInExpressionNode(node.Label, expr, valueIsIgnored)
	case *ast.ModifierForInNode:
		return c.compileModifierForInNode(node.Label, expr, valueIsIgnored)
	case *ast.ModifierNode:
		return c.compileModifierNode(node.Label, expr, valueIsIgnored)
	default:
		return c.compileExpression(node.Expression, valueIsIgnored)
	}
}

func (c *GoCompiler) compileModifierNode(label string, node *ast.ModifierNode, valueIsIgnored bool) *goValue {
	switch node.Modifier.Type {
	case token.IF:
		return c.compileModifierIfExpression(ifConditionType, node.Right, node.Left, nil, c.typeOf(node), valueIsIgnored)
	case token.UNLESS:
		return c.compileModifierIfExpression(unlessConditionType, node.Right, node.Left, nil, c.typeOf(node), valueIsIgnored)
	case token.WHILE:
		return c.compileModifierWhileExpressionNode(label, node, valueIsIgnored)
	case token.UNTIL:
		return c.compileModifierUntilExpressionNode(label, node, valueIsIgnored)
	default:
		c.addFailure(
			fmt.Sprintf("illegal modifier: %s", node.Modifier.FetchValue()),
			node.Location(),
		)
		return nilGoValue
	}
}

func (c *GoCompiler) compileModifierWhileExpressionNode(label string, node *ast.ModifierNode, valueIsIgnored bool) *goValue {
	body := node.Left
	condition := node.Right

	var conditionIsStaticFalsy bool

	if result := resolve(condition, c.checker); result.IsNotUndefined() {
		if value.Truthy(result) {
			// the loop is endless
			return c.compileLoop(label, ast.ExpressionToStatements(body), c.typeOf(node), valueIsIgnored)
		}

		// the loop will only iterate once
		conditionIsStaticFalsy = true
	}

	var result *goValue
	var tmpVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		elkType := c.typeOf(node)
		goType := c.elkTypeToGoType(elkType, false)
		tmpVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(tmpVar, elkType, false)

		if c.checker.IsSubtype(types.Nil{}, elkType) {
			c.emit("%s = value.Nil\n", tmpVar.name)
		}
	}

	scope := c.enterLoopScope(label, tmpVar, true, true)

	var doneTmp *goLocal
	if conditionIsStaticFalsy {
		doneTmp = c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
		defer doneTmp.markFree()
		c.emitAssignGoLocal(doneTmp, falseGoValue)
	}

	prevBuff := c.switchNewBuffer()
	// loop start
	c.emit("for {\n")
	c.withGoScope(func() {
		if conditionIsStaticFalsy {
			c.emit("if %s {\n", doneTmp.name)
			c.emit("  break\n")
			c.emit("}\n")
			c.emitAssignGoLocal(doneTmp, trueGoValue)
		}

		// loop body
		then := c.convertValueToNarrowerType(c.compileExpression(body, valueIsIgnored))
		if !valueIsIgnored {
			c.emitAssignGoLocal(tmpVar, then)
		}

		c.emitGoLabel(scope.loopInfo.continueGoLabel)
		if !conditionIsStaticFalsy {
			// loop condition eg. `i < 5`
			cond := c.convertValueToNarrowerType(c.compileExpression(condition, false))
			c.emit("if %s { break }\n", c.convertValueToNotBool(cond).fetchValue())
		}
	})

	// after loop
	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()

	return result
}

func (c *GoCompiler) compileModifierUntilExpressionNode(label string, node *ast.ModifierNode, valueIsIgnored bool) *goValue {
	body := node.Left
	condition := node.Right

	var conditionIsStaticTruthy bool

	if result := resolve(condition, c.checker); result.IsNotUndefined() {
		if value.Falsy(result) {
			// the loop is endless
			return c.compileLoop(label, ast.ExpressionToStatements(body), c.typeOf(node), valueIsIgnored)
		}

		// the loop will only iterate once
		conditionIsStaticTruthy = true
	}

	var result *goValue
	var tmpVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		elkType := c.typeOf(node)
		goType := c.elkTypeToGoType(elkType, false)
		tmpVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(tmpVar, elkType, false)

		if c.checker.IsSubtype(types.Nil{}, elkType) {
			c.emit("%s = value.Nil\n", tmpVar.name)
		}
	}

	scope := c.enterLoopScope(label, tmpVar, true, true)

	var doneTmp *goLocal
	if conditionIsStaticTruthy {
		doneTmp = c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
		c.emitAssignGoLocal(doneTmp, falseGoValue)
	}

	prevBuff := c.switchNewBuffer()
	// loop start
	c.emit("for {\n")
	c.withGoScope(func() {
		if conditionIsStaticTruthy {
			c.emit("if %s {\n", doneTmp.name)
			c.emit("  break\n")
			c.emit("}\n")
			c.emitAssignGoLocal(doneTmp, trueGoValue)
		}

		// loop body
		then := c.convertValueToNarrowerType(c.compileExpression(body, valueIsIgnored))
		if !valueIsIgnored {
			c.emitAssignGoLocal(tmpVar, then)
		}

		c.emitGoLabel(scope.loopInfo.continueGoLabel)
		if !conditionIsStaticTruthy {
			// loop condition eg. `i < 5`
			cond := c.convertValueToNarrowerType(c.compileExpression(condition, false))
			c.emit("if %s { break }\n", c.convertValueToBool(cond).fetchValue())
		}
	})

	// after loop
	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()

	return result
}

func (c *GoCompiler) compileWhileExpressionNode(label string, node *ast.WhileExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := resolve(node.Condition, c.checker); resolved.IsNotUndefined() {
		if value.Falsy(resolved) {
			// the loop won't run at all
			// it can be optimised into a simple NIL operation
			return nilGoValue
		}

		// the loop is endless
		return c.compileLoop(label, node.ThenBody, c.typeOf(node), valueIsIgnored)
	}

	var result *goValue
	var tmpVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		elkType := c.typeOf(node)
		goType := c.elkTypeToGoType(elkType, false)
		tmpVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(tmpVar, elkType, false)

		if c.checker.IsSubtype(types.Nil{}, elkType) {
			c.emit("%s = value.Nil\n", tmpVar.name)
		}
	}

	scope := c.enterLoopScope(label, tmpVar, true, false)

	prevBuff := c.switchNewBuffer()
	// loop start
	c.emit("for {\n")

	c.withGoScope(func() {
		// loop condition eg. `i < 5`
		cond := c.convertValueToNarrowerType(c.compileExpression(node.Condition, false))
		c.emit("if %s { break }\n", c.convertValueToNotBool(cond).fetchValue())

		// loop body
		then := c.convertValueToNarrowerType(c.compileStatements(node.ThenBody, valueIsIgnored))
		if !valueIsIgnored {
			c.emitAssignGoLocal(tmpVar, then)
		}
	})

	// after loop
	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()

	return result
}

func (c *GoCompiler) compileUntilExpressionNode(label string, node *ast.UntilExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := resolve(node.Condition, c.checker); resolved.IsNotUndefined() {
		if value.Truthy(resolved) {
			// the loop won't run at all
			// it can be optimised into a simple NIL operation
			return nilGoValue
		}

		// the loop is endless
		return c.compileLoop(label, node.ThenBody, c.typeOf(node), valueIsIgnored)
	}

	var result *goValue
	var tmpVar *goLocal

	if valueIsIgnored {
		result = nilGoValue
	} else {
		elkType := c.typeOf(node)
		goType := c.elkTypeToGoType(elkType, false)
		tmpVar = c.defineTmpGoLocal(goType)
		result = newGoValueWithLocal(tmpVar, elkType, false)

		if c.checker.IsSubtype(types.Nil{}, elkType) {
			c.emit("%s = value.Nil\n", tmpVar.name)
		}
	}

	scope := c.enterLoopScope(label, tmpVar, true, false)

	prevBuff := c.switchNewBuffer()
	// loop start
	c.emit("for {\n")

	c.withGoScope(func() {
		// loop condition eg. `i < 5`
		cond := c.convertValueToNarrowerType(c.compileExpression(node.Condition, false))
		c.emit("if %s { break }\n", c.convertValueToBool(cond).fetchValue())

		// loop body
		then := c.convertValueToNarrowerType(c.compileStatements(node.ThenBody, valueIsIgnored))
		if !valueIsIgnored {
			c.emitAssignGoLocal(tmpVar, then)
		}
	})

	// after loop
	c.emit("}\n")

	newBuff := c.switchBuffer(prevBuff)
	c.emitGoLabel(scope.loopInfo.loopGoLabel)
	c.emitBytes(newBuff.Bytes())

	c.leaveScope()

	return result
}

func (c *GoCompiler) compileAwaitExpressionNode(node *ast.AwaitExpressionNode) *goValue {
	val := c.convertValueToNarrowerType(c.compileExpression(node.Value, false))

	resultType := c.typeOf(node)
	resultGoType := c.elkTypeToGoType(resultType, false)
	resultVar := c.defineTmpGoLocal(resultGoType)
	resultVal := newGoValueWithLocal(resultVar, resultType, false)

	stackTraceVar := c.defineTmpGoLocal(value.FetchGoType("*value.StackTrace"))
	stackTraceVal := newGoValueWithLocal(stackTraceVar, c.checker.Std(symbol.C_StackTrace), false)

	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(node.Location())
	c.emit("%s, %s, err = (%s).AwaitSync()\n", resultVar.name, stackTraceVar.name, val.fetchValue())
	c.emitErrorPropagationPrependStackTrace(stackTraceVal)

	return resultVal
}

func (c *GoCompiler) compileMustExpressionNode(node *ast.MustExpressionNode, valueIsIgnored bool) *goValue {
	val := c.compileExpression(node.Value, false)
	defer val.markFree()

	var result *goValue

	if valueIsIgnored {
		result = val
	} else {
		tmpVar := c.defineTmpGoLocal(val.goType)
		result = newGoValueWithLocal(tmpVar, c.typeOf(node), false)
		c.emitAssignGoLocal(tmpVar, val)
	}

	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(node.Location())
	c.emit("err = value.Must(%s)\n", c.convertValueToWiderType(result).value)
	c.emitErrorPropagation()

	return result
}

func (c *GoCompiler) compileAsExpressionNode(node *ast.AsExpressionNode, valueIsIgnored bool) *goValue {
	val := c.compileExpression(node.Value, false)
	class := c.compileExpression(node.RuntimeType, false)
	defer val.markFree()
	defer class.markFree()

	narrowClass := c.convertValueToNarrowerType(class)

	var result *goValue

	if valueIsIgnored {
		result = val
	} else {
		tmpVar := c.defineTmpGoLocal(val.goType)
		result = newGoValueWithLocal(tmpVar, val.elkType, false)
		c.emitAssignGoLocal(tmpVar, val)
	}

	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(node.Location())
	switch narrowClass.goType.Name {
	case "*value.Class", "*value.Mixin":
		c.emit("err = value.As(%s, %s)\n", c.convertValueToWiderType(result).value, narrowClass.value)
	default:
		c.emit("err = value.AsUnsafe(%s, %s)\n", c.convertValueToWiderType(result).value, c.convertValueToWiderType(class).value)
	}
	c.emitErrorPropagation()

	return result
}

func (c *GoCompiler) compileWordArrayTupleLiteralNode(node *ast.WordArrayTupleLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid word arrayTuple literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileSymbolArrayTupleLiteralNode(node *ast.SymbolArrayTupleLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid symbol arrayTuple literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileBinArrayTupleLiteralNode(node *ast.BinArrayTupleLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid binary arrayTuple literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileHexArrayTupleLiteralNode(node *ast.HexArrayTupleLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid hex arrayTuple literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileWordArrayListLiteralNode(node *ast.WordArrayListLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid word arrayList literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileSymbolArrayListLiteralNode(node *ast.SymbolArrayListLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid symbol arrayList literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileBinArrayListLiteralNode(node *ast.BinArrayListLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid binary arrayList literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileHexArrayListLiteralNode(node *ast.HexArrayListLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid hex arrayList literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileArrayTupleLiteralNode(node *ast.ArrayTupleLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	var buff bytes.Buffer

	elementValues := make([]*goValue, 0, len(node.Elements))
	var tmp *goLocal

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	goElementType := c.elkTypeToGoType(elementType, false)
	var goType *value.GoType
	if goElementType.Name == "value.Value" {
		goType = value.FetchGoType("*value.ArrayTupleOfValue")
	} else {
		goType = value.FetchGenericGoType(
			"*value.NativeArrayTuple",
			[]*value.GoType{
				goElementType,
			},
		)
	}

	finalizeStaticElements := func() {
		if tmp != nil {
			return
		}

		tmp = c.defineTmpGoLocal(goType)
		for _, elementValue := range elementValues {
			if goElementType.Name == "value.Value" {
				buff.WriteString(c.convertValueToWiderType(elementValue).value)
			} else {
				buff.WriteString(c.convertValueToNarrowerType(elementValue).value)
			}
			buff.WriteRune(',')
		}
		buff.WriteString(")")
		c.emit("%s = %s\n", tmp.name, buff.String())
		buff.Reset()
	}

	if goType.Name == "*value.ArrayTupleOfValue" {
		fmt.Fprintf(&buff, "value.NewArrayTupleOfValueWithElementsAndTotalCapacity(%d,", len(node.Elements))
	} else {
		fmt.Fprintf(&buff, "value.NewNativeArrayTupleWithElementsAndTotalCapacity[%s](%d,", goElementType.String(), len(node.Elements))
	}

	for i := 0; i < len(node.Elements); i++ {
		elementNode := node.Elements[i]

		switch elementNode := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if tmp != nil {
				c.compileArrayAppend(tmp, elementNode)
				continue
			}
			index, ok := c.parseArrayIndex(elementNode.Key)
			if !ok {
				return errGoValue
			}
			if index == -1 {
				finalizeStaticElements()
				i--
				continue
			}

			value := c.compileExpression(elementNode.Value, false)
			if index >= len(elementValues) {
				newElementsCount := (index + 1) - len(elementValues)
				c.expandValueSlice(&elementValues, newElementsCount)
			}

			elementValues[index] = value
		case *ast.ModifierNode:
			finalizeStaticElements()

			var condType conditionType
			switch elementNode.Modifier.Type {
			case token.IF:
				condType = ifConditionType
			case token.UNLESS:
				condType = unlessConditionType
			default:
				panic(fmt.Sprintf("invalid collection modifier: %#v", elementNode.Modifier))
			}

			c.compileIfWithConditionExpression(
				condType,
				elementNode.Right,
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.Left)
					return nilGoValue
				},
				nil,
				c.typeOf(elementNode),
				true,
			)
		case *ast.ModifierForInNode:
			finalizeStaticElements()

			c.compileForIn(
				"",
				elementNode.Pattern,
				elementNode.InExpression,
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.ThenExpression)
					return nilGoValue
				},
				c.typeOf(elementNode),
				elementNode.Location(),
				true,
			)
		case *ast.ModifierIfElseNode:
			finalizeStaticElements()

			c.compileIfWithConditionExpression(
				ifConditionType,
				elementNode.Condition,
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.ThenExpression)
					return nilGoValue
				},
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.ElseExpression)
					return nilGoValue
				},
				c.typeOf(elementNode),
				true,
			)
		default:
			if tmp != nil {
				c.compileArrayAppend(tmp, elementNode)
			} else {
				element := c.compileExpression(elementNode, false)
				elementValues = append(elementValues, element)
			}
		case *ast.SymbolKeyValueExpressionNode:
			panic(fmt.Sprintf("invalid arraytuple literal element node: %T", elementNode))
		}
	}

	if tmp == nil {
		for _, elementValue := range elementValues {
			if goElementType.Name == "value.Value" {
				buff.WriteString(c.convertValueToWiderType(elementValue).value)
			} else {
				buff.WriteString(c.convertValueToNarrowerType(elementValue).value)
			}
			buff.WriteRune(',')
		}
		buff.WriteString(")")

		return newGoValueWithDependencies(
			buff.String(),
			c.typeOf(node),
			goType,
			elementValues...,
		)
	}

	for _, dependency := range elementValues {
		dependency.markFree()
	}
	return newGoValueWithLocal(
		tmp,
		c.typeOf(node),
		false,
	)
}

func (c *GoCompiler) compileArrayAppend(tmp *goLocal, expr ast.ExpressionNode) {
	switch expr := expr.(type) {
	case *ast.KeyValueExpressionNode:
		key := c.compileExpression(expr.Key, false)
		value := c.compileExpression(expr.Value, false)

		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(expr.Location())

		switch key.goType.Name {
		case "value.SmallInt", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
			"value.UInt", "value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
			c.emit(
				"err = %s.AppendAtInt(%s, %s)\n",
				tmp.name,
				c.mustConvertValueToNativeInt(key).fetchValue(),
				c.convertValueToWiderType(value).fetchValue(),
			)
		default:
			c.emit(
				"err = %s.AppendAt(%s, %s)\n",
				tmp.name,
				c.convertValueToWiderType(key).fetchValue(),
				c.convertValueToWiderType(value).fetchValue(),
			)
		}
		c.emitErrorPropagation()
	default:
		c.compileCollectionAppendExpr(tmp, expr)
	}
}

func (c *GoCompiler) compileCollectionAppendExpr(tmp *goLocal, expr ast.ExpressionNode) {
	c.compileCollectionAppend(tmp, c.compileExpression(expr, false))
}

func (c *GoCompiler) compileCollectionAppend(tmp *goLocal, val *goValue) {
	switch tmp.goType.Name {
	case "*value.NativeArrayList", "*value.NativeArrayTuple":
		c.emit("%s.Append(%s)\n", tmp.name, c.convertValueToNarrowerType(val).fetchValue())
	default:
		c.emit("%s.Append(%s)\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
	}
}

func (c *GoCompiler) compileHashSetAppendExpr(tmp *goLocal, expr ast.ExpressionNode) {
	c.compileHashSetAppend(tmp, c.compileExpression(expr, false), expr.Location())
}

func (c *GoCompiler) compileHashSetAppend(tmp *goLocal, val *goValue, loc *position.Location) {
	switch tmp.goType.Name {
	case "*vm.HashSetOfValue", "vm.HashSet":
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("_, err = %s.AppendVal(thread, %s)\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
		c.emitErrorPropagation()
	default:
		c.emit("%s.Append(%s)\n", tmp.name, c.convertValueToNarrowerType(val).fetchValue())
	}
}

func (c *GoCompiler) compileMapSet(tmp *goLocal, key, val *goValue, loc *position.Location) {
	switch tmp.goType.Name {
	case "*vm.HashMapOfValue", "vm.HashMap", "*vm.HashRecordOfValue", "vm.HashRecord":
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("err = %s.SetVal(thread, %s, %s)\n", tmp.name, c.convertValueToWiderType(key).fetchValue(), c.convertValueToWiderType(val).fetchValue())
		c.emitErrorPropagation()
	case "vm.NativeKeyHashRecord", "*vm.NativeKeyHashMap":
		c.emit("%s.Set(%s, %s)\n", tmp.name, c.convertValueToNarrowerType(key).fetchValue(), c.convertValueToWiderType(val).fetchValue())
	default:
		c.emit("%s.Set(%s, %s)\n", tmp.name, c.convertValueToNarrowerType(key).fetchValue(), c.convertValueToNarrowerType(val).fetchValue())
	}
}

func (c *GoCompiler) parseArrayIndex(node ast.ExpressionNode) (int, bool) {
	var index int

	switch n := node.(type) {
	case *ast.IntLiteralNode:
		i, err := value.ParseBigInt(n.Value, 0)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i.ToSmallInt())
	case *ast.Int8LiteralNode:
		i, err := value.StrictParseInt(n.Value, 0, 8)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.Int16LiteralNode:
		i, err := value.StrictParseInt(n.Value, 0, 16)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.Int32LiteralNode:
		i, err := value.StrictParseInt(n.Value, 0, 32)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.Int64LiteralNode:
		i, err := value.StrictParseInt(n.Value, 0, 64)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.UInt8LiteralNode:
		i, err := value.StrictParseUint(n.Value, 0, 8)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.UInt16LiteralNode:
		i, err := value.StrictParseUint(n.Value, 0, 16)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.UInt32LiteralNode:
		i, err := value.StrictParseUint(n.Value, 0, 32)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.UInt64LiteralNode:
		i, err := value.StrictParseUint(n.Value, 0, 64)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	case *ast.UIntLiteralNode:
		i, err := value.StrictParseUint(n.Value, 0, value.SmallIntBits)
		if !err.IsUndefined() {
			c.addFailure(err.Error(), node.Location())
			return 0, false
		}
		index = int(i)
	default:
		return -1, true
	}

	if index < 0 {
		c.addFailure(
			fmt.Sprintf("negative array indices are invalid: %d", index),
			node.Location(),
		)
	}

	return index, true
}

func (c *GoCompiler) expandValueSlice(slice *[]*goValue, newElements int) {
	if newElements < 1 {
		return
	}

	newCollection := slices.Grow(*slice, newElements)
	for range newElements {
		newCollection = append(newCollection, nilGoValue)
	}
	*slice = newCollection
}

const invalidCapacityErrMessage = "capacity cannot be specified in collection literals with conditional elements or loops"

func (c *GoCompiler) compileArrayListLiteralNode(node *ast.ArrayListLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	var buff bytes.Buffer
	var capacity *goValue
	if node.Capacity != nil {
		capacity = c.compileExpression(node.Capacity, false)
	} else {
		capacity = newGoValue(
			"0",
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("int"),
		)
	}

	elementValues := make([]*goValue, 0, len(node.Elements))
	dependencies := make([]*goValue, 0, len(node.Elements)+1)
	var tmp *goLocal

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	goElementType := c.elkTypeToGoType(elementType, false)
	var goType *value.GoType
	if goElementType.Name == "value.Value" {
		goType = value.FetchGoType("*value.ArrayListOfValue")
	} else {
		goType = value.FetchGenericGoType(
			"*value.NativeArrayList",
			[]*value.GoType{
				goElementType,
			},
		)
	}

	finalizeStaticElements := func() {
		if tmp != nil {
			return
		}

		tmp = c.defineTmpGoLocal(goType)
		for _, elementValue := range elementValues {
			if goElementType.Name == "value.Value" {
				buff.WriteString(c.convertValueToWiderType(elementValue).value)
			} else {
				buff.WriteString(c.convertValueToNarrowerType(elementValue).value)
			}
			buff.WriteRune(',')
		}
		buff.WriteString(")")
		c.emit("%s = %s\n", tmp.name, buff.String())
		buff.Reset()
		elementValues = nil
	}

	dependencies = append(dependencies, capacity)
	if goType.Name == "*value.ArrayListOfValue" {
		fmt.Fprintf(&buff, "value.NewArrayListOfValueWithElementsAndTotalCapacity(%d + %s,", len(node.Elements), c.mustConvertValueToNativeInt(capacity).value)
	} else {
		fmt.Fprintf(&buff, "value.NewNativeArrayListWithElementsAndTotalCapacity[%s](%d + %s,", goElementType.String(), len(node.Elements), c.mustConvertValueToNativeInt(capacity).value)
	}

	for i := 0; i < len(node.Elements); i++ {
		elementNode := node.Elements[i]

		switch elementNode := elementNode.(type) {
		case *ast.KeyValueExpressionNode:
			if tmp != nil {
				c.compileArrayAppend(tmp, elementNode)
				continue
			}
			index, ok := c.parseArrayIndex(elementNode.Key)
			if !ok {
				return errGoValue
			}
			if index == -1 {
				finalizeStaticElements()
				i--
				continue
			}

			value := c.compileExpression(elementNode.Value, false)
			if index >= len(elementValues) {
				newElementsCount := (index + 1) - len(elementValues)
				c.expandValueSlice(&elementValues, newElementsCount)
			}

			elementValues[index] = value
			dependencies = append(dependencies, value)
		case *ast.ModifierNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			var condType conditionType
			switch elementNode.Modifier.Type {
			case token.IF:
				condType = ifConditionType
			case token.UNLESS:
				condType = unlessConditionType
			default:
				panic(fmt.Sprintf("invalid collection modifier: %#v", elementNode.Modifier))
			}

			c.compileIfWithConditionExpression(
				condType,
				elementNode.Right,
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.Left)
					return nilGoValue
				},
				nil,
				c.typeOf(elementNode),
				true,
			)
		case *ast.ModifierForInNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			c.compileForIn(
				"",
				elementNode.Pattern,
				elementNode.InExpression,
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.ThenExpression)
					return nilGoValue
				},
				c.typeOf(elementNode),
				elementNode.Location(),
				true,
			)
		case *ast.ModifierIfElseNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			c.compileIfWithConditionExpression(
				ifConditionType,
				elementNode.Condition,
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.ThenExpression)
					return nilGoValue
				},
				func() *goValue {
					c.compileArrayAppend(tmp, elementNode.ElseExpression)
					return nilGoValue
				},
				c.typeOf(elementNode),
				true,
			)
		default:
			if tmp != nil {
				c.compileArrayAppend(tmp, elementNode)
			} else {
				element := c.compileExpression(elementNode, false)
				elementValues = append(elementValues, element)
				dependencies = append(dependencies, dependencies...)
			}
		case *ast.SymbolKeyValueExpressionNode:
			panic(fmt.Sprintf("invalid arraylist literal element node: %T", elementNode))
		}
	}

	if tmp == nil {
		for _, elementValue := range elementValues {
			if goElementType.Name == "value.Value" {
				buff.WriteString(c.convertValueToWiderType(elementValue).value)
			} else {
				buff.WriteString(c.convertValueToNarrowerType(elementValue).value)
			}
			buff.WriteRune(',')
		}
		buff.WriteString(")")

		return newGoValueWithDependencies(
			buff.String(),
			c.typeOf(node),
			goType,
			dependencies...,
		)
	}

	for _, dependency := range dependencies {
		dependency.markFree()
	}
	return newGoValueWithLocal(
		tmp,
		c.typeOf(node),
		false,
	)
}

func (c *GoCompiler) compileWordHashSetLiteralNode(node *ast.WordHashSetLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid word hashset literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileSymbolHashSetLiteralNode(node *ast.SymbolHashSetLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid symbol hashset literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileBinHashSetLiteralNode(node *ast.BinHashSetLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid bin hashset literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileHexHashSetLiteralNode(node *ast.HexHashSetLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	c.addFailure("invalid hex hashset literal", node.Location())
	return nilGoValue
}

func (c *GoCompiler) compileHashSetLiteralNode(node *ast.HashSetLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	var buff bytes.Buffer
	var capacity *goValue
	if node.Capacity != nil {
		capacity = c.compileExpression(node.Capacity, false)
	} else {
		capacity = newGoValue(
			"0",
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("int"),
		)
	}

	elementValues := make([]*goValue, 0, len(node.Elements))
	dependencies := make([]*goValue, 0, len(node.Elements)+1)
	var tmp *goLocal

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	goElementType := c.elkTypeToGoType(elementType, false)
	var goType *value.GoType
	if goElementType.Name == "value.Value" {
		goType = value.FetchGoType("*vm.HashSetOfValue")
	} else {
		goType = value.FetchGenericGoType(
			"*vm.NativeHashSet",
			[]*value.GoType{
				goElementType,
			},
		)
	}

	finalizeStaticElements := func() {
		if tmp != nil {
			return
		}

		tmp = c.defineTmpGoLocal(goType)
		for _, elementValue := range elementValues {
			if goType.Name == "*vm.HashSetOfValue" {
				buff.WriteString(c.convertValueToWiderType(elementValue).value)
			} else {
				buff.WriteString(c.convertValueToNarrowerType(elementValue).value)
			}
			buff.WriteRune(',')
			elementValue.markFree()
		}

		buff.WriteString(")")

		for _, dependency := range dependencies {
			dependency.markFree()
		}
		if goType.Name == "*vm.HashSetOfValue" {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(node.Location())
			c.emit("%s, err = %s\n", tmp.name, buff.String())
			c.emitErrorPropagation()

		} else {
			c.emit("%s = %s\n", tmp.name, buff.String())
		}
		buff.Reset()
		elementValues = nil
	}

	dependencies = append(dependencies, capacity)
	if goType.Name == "*vm.HashSetOfValue" {
		fmt.Fprintf(&buff, "vm.NewHashSetOfValueWithCapacityAndElements(thread, %d + %s,", len(node.Elements), c.mustConvertValueToNativeInt(capacity).value)
	} else {
		fmt.Fprintf(&buff, "vm.NewNativeHashSetWithElementsAndTotalCapacity[%s](%d + %s,", goElementType.String(), len(node.Elements), c.mustConvertValueToNativeInt(capacity).value)
	}

	for i := 0; i < len(node.Elements); i++ {
		elementNode := node.Elements[i]

		switch elementNode := elementNode.(type) {
		case *ast.ModifierNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			var condType conditionType
			switch elementNode.Modifier.Type {
			case token.IF:
				condType = ifConditionType
			case token.UNLESS:
				condType = unlessConditionType
			default:
				panic(fmt.Sprintf("invalid collection modifier: %#v", elementNode.Modifier))
			}

			c.compileIfWithConditionExpression(
				condType,
				elementNode.Right,
				func() *goValue {
					c.compileHashSetAppendExpr(tmp, elementNode.Left)
					return nilGoValue
				},
				nil,
				c.typeOf(elementNode),
				true,
			)
		case *ast.ModifierForInNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			c.compileForIn(
				"",
				elementNode.Pattern,
				elementNode.InExpression,
				func() *goValue {
					c.compileHashSetAppendExpr(tmp, elementNode.ThenExpression)
					return nilGoValue
				},
				c.typeOf(elementNode),
				elementNode.Location(),
				true,
			)
		case *ast.ModifierIfElseNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			c.compileIfWithConditionExpression(
				ifConditionType,
				elementNode.Condition,
				func() *goValue {
					c.compileHashSetAppendExpr(tmp, elementNode.ThenExpression)
					return nilGoValue
				},
				func() *goValue {
					c.compileHashSetAppendExpr(tmp, elementNode.ElseExpression)
					return nilGoValue
				},
				c.typeOf(elementNode),
				true,
			)
		default:
			if tmp != nil {
				c.compileHashSetAppendExpr(tmp, elementNode)
			} else {
				element := c.compileExpression(elementNode, false)
				elementValues = append(elementValues, element)
				dependencies = append(dependencies, element)
			}
		case *ast.SymbolKeyValueExpressionNode:
			panic(fmt.Sprintf("invalid hashset literal element node: %T", elementNode))
		}
	}

	if tmp == nil {
		if goType.Name != "*vm.HashSetOfValue" {
			for _, elementValue := range elementValues {
				if goElementType.Name == "value.Value" {
					buff.WriteString(c.convertValueToWiderType(elementValue).value)
				} else {
					buff.WriteString(c.convertValueToNarrowerType(elementValue).value)
				}
				buff.WriteRune(',')
			}
			buff.WriteString(")")

			return newGoValueWithDependencies(
				buff.String(),
				c.typeOf(node),
				goType,
				elementValues...,
			)
		}

		finalizeStaticElements()
	} else {
		for _, dependency := range dependencies {
			dependency.markFree()
		}
	}

	return newGoValueWithLocal(
		tmp,
		c.typeOf(node),
		false,
	)
}

func (c *GoCompiler) compileHashMapLiteralNode(node *ast.HashMapLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	var buff bytes.Buffer
	var capacity *goValue
	if node.Capacity != nil {
		capacity = c.compileExpression(node.Capacity, false)
	} else {
		capacity = newGoValue(
			"0",
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("int"),
		)
	}

	pairValues := make([]goValuePair, 0, len(node.Elements))
	dependencies := make([]*goValue, 0, len(node.Elements)*2+1)
	var tmp *goLocal

	var keyType, valType types.Type
	goKeyType := goValueType
	goValType := goValueType

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if g, ok := elementType.(*types.Generic); ok {
		if c.checker.IsTheSameNamespace(g.Namespace, c.checker.Std(symbol.C_Pair).(*types.Class)) {
			keyType = types.Normalise(g.Get(0).Type)
			goKeyType = c.elkTypeToGoKeyType(keyType)

			valType = types.Normalise(g.Get(1).Type)
			goValType = c.elkTypeToGoType(valType, false)
		}
	}
	var goType *value.GoType
	if goKeyType.Name == "value.Value" {
		goType = value.FetchGoType("*vm.HashMapOfValue")
	} else if goValType.Name == "value.Value" {
		goType = value.FetchGenericGoType(
			"*vm.NativeKeyHashMap",
			[]*value.GoType{
				goKeyType,
			},
		)
	} else {
		goType = value.FetchGenericGoType(
			"*vm.NativeHashMap",
			[]*value.GoType{
				goKeyType,
				goValType,
			},
		)
	}

	finalizeStaticElements := func() {
		if tmp != nil {
			return
		}

		tmp = c.defineTmpGoLocal(goType)
		for _, pairValue := range pairValues {
			switch goType.Name {
			case "*vm.HashMapOfValue":
				fmt.Fprintf(
					&buff,
					"value.MakePairOfValue(%s, %s)",
					c.convertValueToWiderType(pairValue.key).value,
					c.convertValueToWiderType(pairValue.value).value,
				)
			case "*vm.NativeKeyHashMap":
				fmt.Fprintf(
					&buff,
					"value.MakeNativePair(%s, %s)",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToWiderType(pairValue.value).value,
				)
			case "*vm.NativeHashMap":
				fmt.Fprintf(
					&buff,
					"value.MakeNativePair(%s, %s)",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToNarrowerType(pairValue.value).value,
				)
			default:
				panic(fmt.Sprintf("invalid hash map go type: %s", goType.String()))
			}

			buff.WriteRune(',')
		}

		for _, dependency := range dependencies {
			dependency.markFree()
		}
		buff.WriteString(")")
		if goType.Name == "*vm.HashMapOfValue" {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(node.Location())
			c.emit("%s, err = %s\n", tmp.name, buff.String())
			c.emitErrorPropagation()
		} else {
			c.emit("%s = %s\n", tmp.name, buff.String())
		}
		buff.Reset()
		pairValues = nil
	}

	dependencies = append(dependencies, capacity)
	switch goType.Name {
	case "*vm.HashMapOfValue":
		fmt.Fprintf(
			&buff,
			"vm.NewHashMapOfValueWithCapacityAndElements(thread, %d + %s,",
			len(node.Elements),
			c.mustConvertValueToNativeInt(capacity).value,
		)
	case "*vm.NativeKeyHashMap":
		fmt.Fprintf(
			&buff,
			"vm.NewNativeKeyHashMapWithElementsAndTotalCapacity[%s](%d + %s,",
			goKeyType.String(),
			len(node.Elements),
			c.mustConvertValueToNativeInt(capacity).value,
		)
	case "*vm.NativeHashMap":
		fmt.Fprintf(
			&buff,
			"vm.NewNativeHashMapWithElementsAndTotalCapacity[%s, %s](%d + %s,",
			goKeyType.String(),
			goValType.String(),
			len(node.Elements),
			c.mustConvertValueToNativeInt(capacity).value,
		)
	default:
		panic(fmt.Sprintf("invalid hash map go type: %s", goType.String()))
	}

	for i := 0; i < len(node.Elements); i++ {
		elementNode := node.Elements[i]

	elementSwitch:
		switch elem := elementNode.(type) {
		case *ast.MacroArgumentNode:
			elementNode = elem.Expression
			goto elementSwitch
		case *ast.ModifierNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			var condType conditionType
			switch elem.Modifier.Type {
			case token.IF:
				condType = ifConditionType
			case token.UNLESS:
				condType = unlessConditionType
			default:
				panic(fmt.Sprintf("invalid collection modifier: %#v", elem.Modifier))
			}

			c.compileIfWithConditionExpression(
				condType,
				elem.Right,
				func() *goValue {
					switch then := elem.Left.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
					}

					return nilGoValue
				},
				nil,
				c.typeOf(elementNode),
				true,
			)
		case *ast.ModifierForInNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			c.compileForIn(
				"",
				elem.Pattern,
				elem.InExpression,
				func() *goValue {
					switch then := elem.ThenExpression.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
					}

					return nilGoValue
				},
				c.typeOf(elementNode),
				elementNode.Location(),
				true,
			)
		case *ast.ModifierIfElseNode:
			if node.Capacity != nil {
				c.addFailure(
					invalidCapacityErrMessage,
					node.Capacity.Location(),
				)
				return nilGoValue
			}

			finalizeStaticElements()

			c.compileIfWithConditionExpression(
				ifConditionType,
				elem.Condition,
				func() *goValue {
					switch then := elem.ThenExpression.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
					}

					return nilGoValue
				},
				func() *goValue {
					switch then := elem.ElseExpression.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash map element: %#v", elementNode))
					}

					return nilGoValue
				},
				c.typeOf(elementNode),
				true,
			)
		case *ast.PublicIdentifierNode:
			key := c.valueToGoSource(value.ToSymbol(elem.Value).ToValue(), c.checker.Std(symbol.C_Symbol), false)
			val := c.compileLocalVariableAccess(elem.Value, c.typeOf(elementNode))
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elementNode.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		case *ast.PrivateIdentifierNode:
			key := c.valueToGoSource(value.ToSymbol(elem.Value).ToValue(), c.checker.Std(symbol.C_Symbol), false)
			val := c.compileLocalVariableAccess(elem.Value, c.typeOf(elementNode))
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elementNode.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		case *ast.KeyValueExpressionNode:
			key := c.compileExpression(elem.Key, false)
			val := c.compileExpression(elem.Value, false)
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elementNode.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		case *ast.SymbolKeyValueExpressionNode:
			key := c.valueToGoSource(value.ToSymbol(identifierToName(elem.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
			val := c.compileExpression(elem.Value, false)
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elementNode.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		default:
			panic(fmt.Sprintf("invalid element in hashmap literal: %#v", elementNode))
		}
	}

	if tmp == nil {
		switch goType.Name {
		case "*vm.NativeKeyHashMap":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff,
					"value.MakeNativePair(%s, %s),",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToWiderType(pairValue.value).value,
				)
			}
			buff.WriteString(")")

			return newGoValueWithDependencies(
				buff.String(),
				c.typeOf(node),
				goType,
				dependencies...,
			)
		case "*vm.NativeHashMap":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff,
					"value.MakeNativePair(%s, %s),",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToNarrowerType(pairValue.value).value,
				)
			}
			buff.WriteString(")")

			return newGoValueWithDependencies(
				buff.String(),
				c.typeOf(node),
				goType,
				dependencies...,
			)
		default:
			finalizeStaticElements()
		}
	} else {
		for _, dependency := range dependencies {
			dependency.markFree()
		}
	}

	return newGoValueWithLocal(
		tmp,
		c.typeOf(node),
		false,
	)
}

func (c *GoCompiler) compileHashRecordLiteralNode(node *ast.HashRecordLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	var buff bytes.Buffer

	pairValues := make([]goValuePair, 0, len(node.Elements))
	dependencies := make([]*goValue, 0, len(node.Elements)*2)
	var tmp *goLocal

	var keyType, valType types.Type
	goKeyType := goValueType
	goValType := goValueType

	typ := c.typeOf(node)
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if g, ok := elementType.(*types.Generic); ok {
		if c.checker.IsTheSameNamespace(g.Namespace, c.checker.Std(symbol.C_Pair).(*types.Class)) {
			keyType = types.Normalise(g.Get(0).Type)
			goKeyType = c.elkTypeToGoKeyType(keyType)

			valType = types.Normalise(g.Get(1).Type)
			goValType = c.elkTypeToGoType(valType, false)
		}
	}
	var goType *value.GoType
	if goKeyType.Name == "value.Value" {
		goType = value.FetchGoType("*vm.HashRecordOfValue")
	} else if goValType.Name == "value.Value" {
		goType = value.FetchGenericGoType(
			"vm.NativeKeyHashRecord",
			[]*value.GoType{
				goKeyType,
			},
		)
	} else {
		goType = value.FetchGenericGoType(
			"vm.NativeHashRecord",
			[]*value.GoType{
				goKeyType,
				goValType,
			},
		)
	}

	finalizeStaticElements := func() {
		if tmp != nil {
			return
		}

		tmp = c.defineTmpGoLocal(goType)
		switch goType.Name {
		case "*vm.HashRecordOfValue":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff,
					"value.MakePairOfValue(%s, %s),",
					c.convertValueToWiderType(pairValue.key).value,
					c.convertValueToWiderType(pairValue.value).value,
				)
			}
			buff.WriteString(")")
		case "vm.NativeKeyHashRecord":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff,
					"%s: %s,",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToWiderType(pairValue.value).value,
				)
			}
			buff.WriteString("})")
		case "vm.NativeHashRecord":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff, "%s: %s,",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToNarrowerType(pairValue.value).value,
				)
			}
			buff.WriteString("})")
		default:
			panic(fmt.Sprintf("invalid hash record go type: %s", goType.String()))
		}

		for _, dependency := range dependencies {
			dependency.markFree()
		}
		if goType.Name == "*vm.HashRecordOfValue" {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(node.Location())
			c.emit("%s, err = %s\n", tmp.name, buff.String())
			c.emitErrorPropagation()
		} else {
			c.emit("%s = %s\n", tmp.name, buff.String())
		}
		buff.Reset()
		pairValues = nil
	}

	switch goType.Name {
	case "*vm.HashRecordOfValue":
		buff.WriteString("vm.NewHashRecordOfValueWithElements(thread,")
	case "vm.NativeKeyHashRecord":
		fmt.Fprintf(&buff, "vm.MakeNativeKeyHashRecordFromMap(map[%s]value.Value{", goKeyType.String())
	case "vm.NativeHashRecord":
		fmt.Fprintf(&buff, "vm.MakeNativeHashRecordFromMap(map[%s]%s{", goKeyType.String(), goValType.String())
	default:
		panic(fmt.Sprintf("invalid hash record go type: %s", goType.String()))
	}

	for i := 0; i < len(node.Elements); i++ {
		elementNode := node.Elements[i]

	elementSwitch:
		switch elem := elementNode.(type) {
		case *ast.MacroArgumentNode:
			elementNode = elem.Expression
			goto elementSwitch
		case *ast.ModifierNode:
			finalizeStaticElements()

			var condType conditionType
			switch elem.Modifier.Type {
			case token.IF:
				condType = ifConditionType
			case token.UNLESS:
				condType = unlessConditionType
			default:
				panic(fmt.Sprintf("invalid collection modifier: %#v", elem.Modifier))
			}

			c.compileIfWithConditionExpression(
				condType,
				elem.Right,
				func() *goValue {
					switch then := elem.Left.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash record element: %#v", elem))
					}

					return nilGoValue
				},
				nil,
				c.typeOf(elem),
				true,
			)
		case *ast.ModifierForInNode:
			finalizeStaticElements()

			c.compileForIn(
				"",
				elem.Pattern,
				elem.InExpression,
				func() *goValue {
					switch then := elem.ThenExpression.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash map element: %#v", elem))
					}

					return nilGoValue
				},
				c.typeOf(elem),
				elem.Location(),
				true,
			)
		case *ast.ModifierIfElseNode:
			finalizeStaticElements()

			c.compileIfWithConditionExpression(
				ifConditionType,
				elem.Condition,
				func() *goValue {
					switch then := elem.ThenExpression.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash record element: %#v", elem))
					}

					return nilGoValue
				},
				func() *goValue {
					switch then := elem.ElseExpression.(type) {
					case *ast.KeyValueExpressionNode:
						key := c.compileExpression(then.Key, false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					case *ast.SymbolKeyValueExpressionNode:
						key := c.valueToGoSource(value.ToSymbol(identifierToName(then.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
						val := c.compileExpression(then.Value, false)
						c.compileMapSet(tmp, key, val, then.Location())
					default:
						panic(fmt.Sprintf("invalid hash record element: %#v", elem))
					}

					return nilGoValue
				},
				c.typeOf(elem),
				true,
			)
		case *ast.PublicIdentifierNode:
			key := c.valueToGoSource(value.ToSymbol(elem.Value).ToValue(), c.checker.Std(symbol.C_Symbol), false)
			val := c.compileLocalVariableAccess(elem.Value, c.typeOf(elem))
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elem.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		case *ast.PrivateIdentifierNode:
			key := c.valueToGoSource(value.ToSymbol(elem.Value).ToValue(), c.checker.Std(symbol.C_Symbol), false)
			val := c.compileLocalVariableAccess(elem.Value, c.typeOf(elem))
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elem.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		case *ast.KeyValueExpressionNode:
			key := c.compileExpression(elem.Key, false)
			val := c.compileExpression(elem.Value, false)
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elem.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		case *ast.SymbolKeyValueExpressionNode:
			key := c.valueToGoSource(value.ToSymbol(identifierToName(elem.Key)).ToValue(), c.checker.Std(symbol.C_Symbol), false)
			val := c.compileExpression(elem.Value, false)
			if tmp != nil {
				c.compileMapSet(tmp, key, val, elem.Location())
			} else {
				pairValues = append(pairValues, goValuePair{key: key, value: val})
				dependencies = append(dependencies, key, val)
			}
		default:
			panic(fmt.Sprintf("invalid element in hashrecord literal: %#v", elem))
		}
	}

	if tmp == nil {
		switch goType.Name {
		case "vm.NativeKeyHashRecord":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff,
					"%s: %s,",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToWiderType(pairValue.value).value,
				)
			}
			buff.WriteString("})")

			return newGoValueWithDependencies(
				buff.String(),
				c.typeOf(node),
				goType,
				dependencies...,
			)
		case "vm.NativeHashRecord":
			for _, pairValue := range pairValues {
				fmt.Fprintf(
					&buff,
					"%s: %s,",
					c.convertValueToNarrowerType(pairValue.key).value,
					c.convertValueToNarrowerType(pairValue.value).value,
				)
			}
			buff.WriteString("})")

			return newGoValueWithDependencies(
				buff.String(),
				c.typeOf(node),
				goType,
				dependencies...,
			)
		default:
			finalizeStaticElements()
		}
	} else {
		for _, dependency := range dependencies {
			dependency.markFree()
		}
	}

	return newGoValueWithLocal(
		tmp,
		c.typeOf(node),
		false,
	)
}

func (c *GoCompiler) compileStringInterpolationNode(node *ast.StringInterpolationNode) *goValue {
	return c.compileInterpolationNode(node.Expression, node.Location())
}

func (c *GoCompiler) compileRegexInterpolationNode(node *ast.RegexInterpolationNode) *goValue {
	return c.compileInterpolationNode(node.Expression, node.Location())
}

func (c *GoCompiler) compileInterpolationNode(expr ast.ExpressionNode, loc *position.Location) *goValue {
	exprVal := c.compileExpression(expr, false)
	narrowExprVal := c.convertValueToNarrowerType(exprVal)

	typ := narrowExprVal.goType
	switch typ.Name {
	case "value.String":
		return narrowExprVal
	case "value.Char", "value.Float64", "value.Float32",
		"value.Float", "value.SmallInt",
		"value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8",
		"value.Symbol", "*value.BigInt", "*value.Regex":
		return narrowExprVal.newGoValue(
			fmt.Sprintf("(%s).ToString()", narrowExprVal.value),
			c.checker.Std(symbol.C_String),
			value.FetchGoType("value.String"),
		)
	}

	result := c.compileMethodCallWithLiteralArgValuesAndName(
		exprVal.elkType,
		c.checker.StdString(),
		"value.S(symbol.L_to_string)",
		"to_string",
		[]*goValue{exprVal},
		loc,
		false,
	)
	return c.convertValueToNarrowerType(result)
}

func (c *GoCompiler) compileStringInspectInterpolationNode(node *ast.StringInspectInterpolationNode) *goValue {
	expr := c.compileExpression(node.Expression, false)
	narrowExpr := c.convertValueToNarrowerType(expr)

	typ := narrowExpr.goType
	switch typ.Name {
	case "value.String", "value.Char", "value.Float64", "value.Float32",
		"value.Float", "value.SmallInt",
		"value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8",
		"value.Symbol", "*value.BigInt", "*value.Regex":
		return narrowExpr.newGoValue(
			fmt.Sprintf("value.String((%s).Inspect())", narrowExpr.value),
			c.checker.Std(symbol.C_String),
			value.FetchGoType("value.String"),
		)
	}

	result := c.compileMethodCallWithLiteralArgValuesAndName(
		expr.elkType,
		c.checker.StdString(),
		"value.S(symbol.L_inspect)",
		"inspect",
		[]*goValue{expr},
		node.Location(),
		false,
	)
	return c.convertValueToNarrowerType(result)
}

func (c *GoCompiler) compileStringLiteralContentNode(node ast.StringLiteralContentNode) *goValue {
	switch node := node.(type) {
	case *ast.StringLiteralContentSectionNode:
		return newGoValue(
			fmt.Sprintf("value.String(%q)", node.Value),
			c.checker.StdString(),
			value.FetchGoType("value.String"),
		)
	case *ast.StringInspectInterpolationNode:
		return c.compileStringInspectInterpolationNode(node)
	case *ast.StringInterpolationNode:
		return c.compileStringInterpolationNode(node)
	case *ast.MacroArgumentNode:
		return c.compileStringLiteralContentNode(node.Expression.(ast.StringLiteralContentNode))
	default:
		panic(fmt.Sprintf("invalid string content node: %T", node))
	}
}

func (c *GoCompiler) compileRegexLiteralContentNode(node ast.RegexLiteralContentNode) *goValue {
	switch node := node.(type) {
	case *ast.RegexLiteralContentSectionNode:
		return newGoValue(
			fmt.Sprintf("value.String(%q)", node.Value),
			c.checker.StdString(),
			value.FetchGoType("value.String"),
		)
	case *ast.RegexInterpolationNode:
		return c.compileRegexInterpolationNode(node)
	case *ast.MacroArgumentNode:
		return c.compileRegexLiteralContentNode(node.Expression.(ast.RegexLiteralContentNode))
	default:
		panic(fmt.Sprintf("invalid regex content node: %T", node))
	}
}

func (c *GoCompiler) compileUninterpolatedRegexLiteralNode(node *ast.UninterpolatedRegexLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	re, err := value.CompileRegex(node.Content, node.Flags)
	if mergeRegexDiagnostics(c.Errors, err, node.Location()) {
		return nilGoValue
	}

	return c.valueToGoSource(re.ToValue(), c.typeOf(node), false)
}

func (c *GoCompiler) compileInterpolatedRegexLiteralNode(node *ast.InterpolatedRegexLiteralNode) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	elkType := c.typeOf(node)
	goType := c.elkTypeToGoType(elkType, false)
	resultVar := c.defineTmpGoLocal(goType)
	c.registerUnoptimisableErr()

	var buff bytes.Buffer
	fmt.Fprintf(&buff, "%s, err = value.CompileRegexVal(", resultVar.name)

	for i, element := range node.Content {
		if i != 0 {
			buff.WriteString(" + ")
		}
		section := c.compileRegexLiteralContentNode(element)
		buff.WriteString(section.fetchValue())
	}

	buff.WriteByte(',')
	c.compileRegexFlags(&buff, node.Flags)

	buff.WriteString(")\n")
	c.emitBytes(buff.Bytes())

	c.emitErrorPropagation()

	return newGoValueWithLocal(
		resultVar,
		elkType,
		false,
	)
}

func (c *GoCompiler) compileInterpolatedStringLiteralNode(node *ast.InterpolatedStringLiteralNode) *goValue {
	var buff strings.Builder
	var dependencies []*goValue

	for i, element := range node.Content {
		if i != 0 {
			buff.WriteString(" + ")
		}
		section := c.compileStringLiteralContentNode(element)
		dependencies = append(dependencies, section)
		buff.WriteString(section.value)
	}

	return newGoValueWithDependencies(
		buff.String(),
		c.checker.StdString(),
		value.FetchGoType("value.String"),
		dependencies...,
	)
}

func (c *GoCompiler) compileInterpolatedSymbolLiteralNode(node *ast.InterpolatedSymbolLiteralNode) *goValue {
	result := c.compileInterpolatedStringLiteralNode(node.Content)
	return result.newGoValue(
		fmt.Sprintf("(%s).ToSymbol()", result.value),
		c.typeOf(node),
		value.FetchGoType("value.Symbol"),
	)
}

func (c *GoCompiler) compileDoubleQuotedStringLiteralNode(node *ast.DoubleQuotedStringLiteralNode) *goValue {
	return newGoValue(
		fmt.Sprintf("value.String(%q)", node.Value),
		c.typeOf(node),
		value.FetchGoType("value.String"),
	)
}

func (c *GoCompiler) compileRawStringLiteralNode(node *ast.RawStringLiteralNode) *goValue {
	return newGoValue(
		fmt.Sprintf("value.String(%q)", node.Value),
		c.typeOf(node),
		value.FetchGoType("value.String"),
	)
}

func (c *GoCompiler) compileBoxOfLocal(node ast.ExpressionNode, typ types.Type) *goValue {
	val := c.compileExpression(node, false)

	generic := typ.(*types.Generic)
	var immutable bool
	if generic.Namespace.Name() == "Std::ImmutableBox" {
		immutable = true
	}

	if val.goType.Name == "value.Value" {
		if immutable {
			return newGoValueWithDependencies(
				fmt.Sprintf("(*value.ImmutableBoxOfValue)(&%s)", val.value),
				typ,
				value.FetchGoType("*value.ImmutableBoxOfValue"),
				val,
			)
		} else {
			return newGoValueWithDependencies(
				fmt.Sprintf("(*value.BoxOfValue)(&%s)", val.value),
				typ,
				value.FetchGoType("*value.BoxOfValue"),
				val,
			)
		}
	}

	if immutable {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NewImmutableNativeBox(&%s)", val.value),
			typ,
			value.FetchGenericGoType(
				"*value.ImmutableNativeBox",
				[]*value.GoType{
					val.goType,
				},
			),
			val,
		)
	} else {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NewNativeBox(&%s)", val.value),
			typ,
			value.FetchGenericGoType(
				"*value.NativeBox",
				[]*value.GoType{
					val.goType,
				},
			),
			val,
		)
	}
}

func (c *GoCompiler) compileBoxOfInstanceVariableNode(node *ast.BoxOfExpressionNode, ivarNode *ast.PublicInstanceVariableNode, valueIsIgnored bool) *goValue {
	return c.compileBoxOfInstanceVariable(value.ToSymbol(ivarNode.Value), c.typeOf(node), valueIsIgnored)
}

func (c *GoCompiler) compileBoxOfInstanceVariable(ivarName value.Symbol, typ types.Type, valueIsIgnored bool) *goValue {
	self := c.checker.SelfType()

	generic := typ.(*types.Generic)
	var immutable bool
	if generic.Namespace.Name() == "Std::ImmutableBox" {
		immutable = true
	}

	switch self := self.(type) {
	case types.NamespaceWithIvarIndices:
		index := self.IvarIndices().GetIndex(ivarName.Id)
		return c.emitGetBoxOfInstanceVariableByIndex(index, typ, immutable)
	default:
		return c.emitGetBoxOfInstanceVariableByName(ivarName, typ, immutable, valueIsIgnored)
	}
}

func (c *GoCompiler) compileBoxOfExpressionNode(node *ast.BoxOfExpressionNode, valueIsIgnored bool) *goValue {
	expression := node.Expression
exprSwitch:
	switch n := expression.(type) {
	case *ast.PublicIdentifierNode, *ast.PrivateIdentifierNode:
		return c.compileBoxOfLocal(n, c.typeOf(node))
	case *ast.PublicInstanceVariableNode:
		return c.compileBoxOfInstanceVariableNode(node, n, valueIsIgnored)
	case *ast.MacroArgumentNode:
		expression = n.Expression
		goto exprSwitch
	default:
		c.addFailure(fmt.Sprintf("cannot take the address of: `%s`", node.Expression.Inspect()), node.Location())
		return nilGoValue
	}
}

func (c *GoCompiler) compileIntLiteralNode(node *ast.IntLiteralNode) *goValue {
	i, err := value.ParseBigInt(node.Value, 0)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	if i.IsSmallInt() {
		return newGoValue(
			fmt.Sprintf("value.SmallInt(%d)", i.ToSmallInt()),
			c.typeOf(node),
			value.FetchGoType("value.SmallInt"),
		)
	}
	bigIntVar := c.emitBigInt(node.Value)
	return newGoValue(
		bigIntVar,
		c.typeOf(node),
		value.FetchGoType("*value.BigInt"),
	)
}

func (c *GoCompiler) compileInt8LiteralNode(node *ast.Int8LiteralNode) *goValue {
	i, err := value.StrictParseInt(node.Value, 0, 8)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Int8(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.Int8"),
	)
}

func (c *GoCompiler) compileInt16LiteralNode(node *ast.Int16LiteralNode) *goValue {
	i, err := value.StrictParseInt(node.Value, 0, 16)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Int16(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.Int16"),
	)
}

func (c *GoCompiler) compileInt32LiteralNode(node *ast.Int32LiteralNode) *goValue {
	i, err := value.StrictParseInt(node.Value, 0, 32)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Int32(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.Int32"),
	)
}

func (c *GoCompiler) compileInt64LiteralNode(node *ast.Int64LiteralNode) *goValue {
	i, err := value.StrictParseInt(node.Value, 0, 64)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Int64(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.Int64"),
	)
}

func (c *GoCompiler) compileUInt8LiteralNode(node *ast.UInt8LiteralNode) *goValue {
	i, err := value.StrictParseUint(node.Value, 0, 8)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.UInt8(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.UInt8"),
	)
}

func (c *GoCompiler) compileUInt16LiteralNode(node *ast.UInt16LiteralNode) *goValue {
	i, err := value.StrictParseUint(node.Value, 0, 16)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.UInt16(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.UInt16"),
	)
}

func (c *GoCompiler) compileUInt32LiteralNode(node *ast.UInt32LiteralNode) *goValue {
	i, err := value.StrictParseUint(node.Value, 0, 32)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.UInt32(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.UInt32"),
	)
}

func (c *GoCompiler) compileUInt64LiteralNode(node *ast.UInt64LiteralNode) *goValue {
	i, err := value.StrictParseUint(node.Value, 0, 64)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.UInt64(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.UInt64"),
	)
}

func (c *GoCompiler) compileUIntLiteralNode(node *ast.UIntLiteralNode) *goValue {
	i, err := value.StrictParseUint(node.Value, 0, value.SmallIntBits)
	if !err.IsUndefined() {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.UInt(%d)", i),
		c.typeOf(node),
		value.FetchGoType("value.UInt"),
	)
}

func (c *GoCompiler) compileBigFloatLiteralNode(node *ast.BigFloatLiteralNode) *goValue {
	v := c.emitBigFloat(node.Value)
	return newGoValue(
		v,
		c.typeOf(node),
		value.FetchGoType("*value.BigFloat"),
	)
}

func (c *GoCompiler) compileFloatLiteralNode(node *ast.FloatLiteralNode) *goValue {
	f, err := strconv.ParseFloat(node.Value, value.SmallIntBits)
	if err != nil {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Float(%g)", f),
		c.typeOf(node),
		value.FetchGoType("value.Float"),
	)
}

func (c *GoCompiler) compileFloat64LiteralNode(node *ast.Float64LiteralNode) *goValue {
	f, err := strconv.ParseFloat(node.Value, 64)
	if err != nil {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Float64(%g)", f),
		c.typeOf(node),
		value.FetchGoType("value.Float64"),
	)
}

func (c *GoCompiler) compileFloat32LiteralNode(node *ast.Float32LiteralNode) *goValue {
	f, err := strconv.ParseFloat(node.Value, 32)
	if err != nil {
		c.addFailure(err.Error(), node.Location())
		return errGoValue
	}
	return newGoValue(
		fmt.Sprintf("value.Float32(%g)", f),
		c.typeOf(node),
		value.FetchGoType("value.Float32"),
	)
}

func (c *GoCompiler) compileVariablePatternDeclarationNode(node *ast.VariablePatternDeclarationNode) *goValue {
	initVal := c.wrapValueInTmpGoLocalVal(c.compileExpression(node.Initialiser, false))
	patternResult := c.compilePattern(node.Pattern, initVal)

	c.emit("if %s {\n", c.convertValueToNotBool(patternResult).fetchValue())
	c.emitThrow(
		newGoValue(
			"value.NewPatternNotMatchedInVariableDeclarationError()",
			c.checker.Std(symbol.C_Error),
			value.FetchGoType("*value.Object"),
		),
	)
	c.emit("}\n")

	initVal.disableManualFree()
	return initVal
}

func (c *GoCompiler) compileValuePatternDeclarationNode(node *ast.ValuePatternDeclarationNode) *goValue {
	initVal := c.wrapValueInTmpGoLocalVal(c.compileExpression(node.Initialiser, false))
	patternResult := c.compilePattern(node.Pattern, initVal)

	c.emit("if %s {\n", c.convertValueToNotBool(patternResult).fetchValue())
	c.emitThrow(
		newGoValue(
			"value.NewPatternNotMatchedInVariableDeclarationError()",
			c.checker.Std(symbol.C_Error),
			value.FetchGoType("*value.Object"),
		),
	)
	c.emit("}\n")

	initVal.disableManualFree()
	return initVal
}

func (c *GoCompiler) compileVariableDeclarationNode(node *ast.VariableDeclarationNode) *goValue {
	initialised := node.Initialiser != nil

	var elkType types.Type
	if node.TypeNode != nil {
		elkType = c.typeOf(node.TypeNode)
	} else {
		elkType = c.typeOf(node)
	}

	goType := c.elkTypeToGoType(elkType, false)
	local := c.defineLocal(
		identifierToName(node.Name),
		elkType,
		goType,
		node.Location(),
	)
	if local == nil {
		return errGoValue
	}

	if initialised {
		init := c.compileExpression(node.Initialiser, false)
		return c.emitSetLocal(local.name, c.convertValueToNarrowerType(init))
	}

	return nilGoValue
}

func (c *GoCompiler) compileValueDeclarationNode(node *ast.ValueDeclarationNode) *goValue {
	initialised := node.Initialiser != nil

	var elkType types.Type
	if node.TypeNode != nil {
		elkType = c.typeOf(node.TypeNode)
	} else {
		elkType = c.typeOf(node)
	}

	if initialised {
		var local *nativeElkLocal
		var init *goValue

		if initNode, ok := node.Initialiser.(*ast.ClosureLiteralNode); ok {
			// make recursion in closure literals work
			local = c.defineLocal(
				identifierToName(node.Name),
				elkType,
				c.elkTypeToGoType(elkType, false),
				node.Location(),
			)
			init = c.convertValueToNarrowerType(c.compileClosureLiteralNode(initNode, false))
		} else {
			init = c.convertValueToNarrowerType(c.compileExpression(node.Initialiser, false))
			local = c.defineLocal(
				identifierToName(node.Name),
				elkType,
				init.goType,
				node.Location(),
			)
		}

		if local == nil {
			return errGoValue
		}

		return c.emitSetLocal(local.name, init)
	}

	local := c.defineLocal(
		identifierToName(node.Name),
		elkType,
		c.elkTypeToGoType(elkType, false),
		node.Location(),
	)
	if local == nil {
		return errGoValue
	}

	return nilGoValue
}

func (c *GoCompiler) compileReturnExpressionNode(node *ast.ReturnExpressionNode) *goValue {
	var val string

	if node.Value != nil {
		expr := c.compileExpression(node.Value, false)
		val = c.methodReturnValue(expr)
	} else {
		val = "value.Nil"
	}

	c.emitReturn(val)

	return neverGoValue
}

func (c *GoCompiler) methodReturnValue(val *goValue) string {
	if c.method == nil {
		return c.convertValueToWiderType(val).fetchValue()
	}
	if types.IsNever(val.elkType) {
		return "result"
	}

	goReturnType := c.elkTypeToGoType(c.method.ReturnType, false)
	if goReturnType.Name == "value.Value" {
		return c.convertValueToWiderType(val).fetchValue()
	} else {
		return c.convertValueToNarrowerType(val).fetchValue()
	}
}

func (c *GoCompiler) compilePublicConstantNode(node *ast.PublicConstantNode) *goValue {
	return c.emitGetConst(value.ToSymbol(node.Value), c.typeOf(node))
}

func (c *GoCompiler) compilePrivateConstantNode(node *ast.PrivateConstantNode) *goValue {
	return c.emitGetConst(value.ToSymbol(node.Value), c.typeOf(node))
}

func (c *GoCompiler) compileCallNode(node *ast.CallNode, valueIsIgnored bool) *goValue {
	return c.compileMethodCall(
		node.Receiver,
		node.OpType(),
		"call",
		node.PositionalArguments,
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileConstructorCallNode(node *ast.ConstructorCallNode, valueIsIgnored bool) *goValue {
	class := c.compileExpression(node.ClassNode, false)
	return c.compileConstructorCall(
		node.Method,
		class,
		node.PositionalArguments,
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileGenericConstructorCallNode(node *ast.GenericConstructorCallNode, valueIsIgnored bool) *goValue {
	class := c.compileExpression(node.ClassNode, false)
	return c.compileConstructorCall(
		node.Method,
		class,
		node.PositionalArguments,
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileConstructorCall(method *types.Method, class *goValue, posArgs []ast.ExpressionNode, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	class = c.convertValueToNarrowerType(class)
	instance := newGoValue(
		fmt.Sprintf("%s.CreateInstance()", class.fetchValue()),
		typ,
		goValueType,
	)
	if method == nil {
		return instance
	}

	return c.compileMethodCallWithArgNodes(
		instance,
		instance.elkType,
		typ,
		symbol.ReservedIdentifierName("init"),
		posArgs,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileMethodCallNode(node *ast.MethodCallNode, valueIsIgnored bool) *goValue {
	return c.compileMethodCall(
		node.Receiver,
		node.Op.Type,
		identifierToName(node.MethodName),
		node.PositionalArguments,
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileGenericMethodCallNode(node *ast.GenericMethodCallNode, valueIsIgnored bool) *goValue {
	return c.compileMethodCall(
		node.Receiver,
		node.Op.Type,
		identifierToName(node.MethodName),
		node.PositionalArguments,
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileMethodCall(receiver ast.ExpressionNode, op token.Type, name string, args []ast.ExpressionNode, typ types.Type, location *position.Location, valueIsIgnored bool) *goValue {
	switch op {
	case token.QUESTION_DOT:
		receiverVal := c.compileExpression(receiver, false)
		resultVar := c.defineTmpGoLocal(goValueType)

		c.emit("if value.IsNil(%s) {\n", c.convertValueToWiderType(receiverVal).fetchValue())
		c.emit("%s = value.Nil\n", resultVar.name)
		c.emit("} else {\n")
		callResult := c.compileInnerMethodCall(receiverVal, c.typeOf(receiver), name, args, typ, location, valueIsIgnored)
		c.emitAssignGoLocal(resultVar, callResult)
		c.emit("}\n")

		return newGoValueWithLocal(resultVar, typ, false)
	case token.QUESTION_DOT_DOT:
		receiverVal := c.compileExpression(receiver, false)
		resultVar := c.defineTmpGoLocal(goValueType)

		c.emit("if value.IsNil(%s) {\n", c.convertValueToWiderType(receiverVal).fetchValue())
		c.emit("%s = value.Nil\n", resultVar.name)
		c.emit("} else {\n")
		c.compileInnerMethodCall(receiverVal, c.typeOf(receiver), name, args, typ, location, valueIsIgnored)
		c.emitAssignGoLocal(resultVar, receiverVal)
		c.emit("}\n")

		return newGoValueWithLocal(resultVar, typ, false)
	case token.DOT_DOT:
		receiverVal := c.compileExpression(receiver, false)
		resultVar := c.defineTmpGoLocal(goValueType)

		c.compileInnerMethodCall(receiverVal, c.typeOf(receiver), name, args, typ, location, valueIsIgnored)
		c.emitAssignGoLocal(resultVar, receiverVal)

		return newGoValueWithLocal(resultVar, typ, false)
	case token.DOT:
		receiverVal := c.compileExpression(receiver, false)
		return c.compileInnerMethodCall(receiverVal, c.typeOf(receiver), name, args, typ, location, valueIsIgnored)
	default:
		panic(fmt.Sprintf("invalid method call operator: %#v", op))
	}
}

func (c *GoCompiler) compileInnerMethodCall(receiver *goValue, receiverType types.Type, name string, args []ast.ExpressionNode, typ types.Type, location *position.Location, valueIsIgnored bool) *goValue {
	return c.compileMethodCallWithArgNodes(receiver, receiverType, typ, name, args, location, valueIsIgnored)
}

func (c *GoCompiler) compileMethodCallWithArgNodes(receiver *goValue, receiverType, returnType types.Type, name string, args []ast.ExpressionNode, loc *position.Location, valueIsIgnored bool) *goValue {
	argsSlice := make([]*goValue, len(args)+1)

	argsSlice[0] = receiver
	for i, posArg := range args {
		argsSlice[i+1] = c.compileExpression(posArg, false)
	}

	return c.compileMethodCallWithLiteralArgValues(receiverType, returnType, name, argsSlice, loc, valueIsIgnored)
}

func (c *GoCompiler) compileMethodCallWithLiteralArgValues(receiverType, returnType types.Type, name string, args []*goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	nameSym := c.emitSymbol(name)
	return c.compileMethodCallWithLiteralArgValuesAndName(
		receiverType,
		returnType,
		nameSym,
		name,
		args,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) registerElkMethodName(methodName string, isBytecode bool) *nativeMethod {
	c.globalData.native.methodCache.Lock()

	var method *nativeMethod
	entry, ok := c.globalData.native.methodCache.GetUnsafe(methodName)
	if ok {
		method = entry
	} else {
		goName := fmt.Sprintf("fn_method%d", c.globalData.native.methodCache.Len())
		method = &nativeMethod{
			ident:      goName,
			isBytecode: isBytecode,
		}
		c.globalData.native.methodCache.SetUnsafe(
			methodName,
			method,
		)
	}

	c.globalData.native.methodCache.Unlock()

	return method
}

func (c *GoCompiler) registerElkMethodAliasName(baseMethodName, aliasMethodName string) *nativeMethod {
	c.globalData.native.methodCache.Lock()

	var method *nativeMethod
	baseEntry, ok := c.globalData.native.methodCache.GetUnsafe(baseMethodName)
	if !ok {
		return nil
	}

	c.globalData.native.methodCache.SetUnsafe(
		aliasMethodName,
		baseEntry,
	)

	c.globalData.native.methodCache.Unlock()

	return method
}

func (c *GoCompiler) getGoIdentForNamespaceBody() string {
	id := c.globalData.native.namespaceBodyCounter.Add(1) - 1
	return fmt.Sprintf("fn_ns_expr%d", id)
}

func (c *GoCompiler) registerFile(fileName string) *nativeFile {
	c.globalData.native.files.Lock()
	defer c.globalData.native.files.Unlock()

	file, ok := c.globalData.native.files.GetUnsafe(fileName)
	if ok {
		return file
	}

	file = newNativeFile(
		fileName,
		fmt.Sprintf("fn_file_expr%d", c.globalData.native.files.Len()),
	)
	c.globalData.native.files.SetUnsafe(fileName, file)
	return file
}

func (c *GoCompiler) RegisterMethod(node *ast.MethodDefinitionNode) {
	method := c.typeOf(node).(*types.Method)
	if !method.IsAttribute() && !method.IsNative() {
		c.registerElkMethodName(method.NamespacedName(), node.IsAsync() || node.IsGenerator())
	}
}

func (c *GoCompiler) compileOptimizedNativeMethodCall(receiverType, returnType types.Type, args []*goValue, name string, loc *position.Location, valueIsIgnored bool) *goValue {
	result := c.compileOptimizedNativeMethodCallFromName(receiverType, returnType, args, name, loc, valueIsIgnored)
	if result != nil {
		return result
	}

	return c.compileOptimizedNativeMethodCallFromType(receiverType, returnType, args, name, loc, valueIsIgnored)
}

func (c *GoCompiler) compileOptimizedNativeMethodCallFromName(receiverType, returnType types.Type, args []*goValue, name string, loc *position.Location, valueIsIgnored bool) *goValue {
	receiver := args[0]
	narrowReceiver := c.convertValueToNarrowerType(receiver)

	switch name {
	case "get":
		switch narrowReceiver.goType.Name {
		case "value.Box", "value.ImmutableBox", "*value.BoxOfValue", "*value.ImmutableBoxOfValue":
			return newGoValueWithDependencies(
				fmt.Sprintf("(%s).GetValue()", narrowReceiver.value),
				returnType,
				goValueType,
				narrowReceiver,
			)
		case "*value.NativeBox", "*value.ImmutableNativeBox":
			return newGoValueWithDependencies(
				fmt.Sprintf("(%s).Get()", narrowReceiver.value),
				returnType,
				narrowReceiver.goType.TypeArgs[0],
				narrowReceiver,
			)
		}
	case "set":
		switch narrowReceiver.goType.Name {
		case "value.Box", "*value.BoxOfValue":
			_, arg := c.wrapValueInTmpGoLocalIfNotIgnored(c.convertValueToWiderType(args[1]), valueIsIgnored)
			c.emit("(%s).SetValue(%s)\n", narrowReceiver.fetchValue(), arg.value)
			arg.disableManualFree()
			if valueIsIgnored {
				arg.fetchValue()
				return nilGoValue
			}

			return arg
		case "*value.NativeBox", "*value.ImmutableNativeBox":
			_, arg := c.wrapValueInTmpGoLocalIfNotIgnored(c.convertValueToNarrowerType(args[1]), valueIsIgnored)
			c.emit("(%s).Set(%s)\n", narrowReceiver.fetchValue(), arg.value)
			arg.disableManualFree()
			if valueIsIgnored {
				arg.fetchValue()
				return nilGoValue
			}

			return arg
		}
	case "call":
		switch narrowReceiver.goType.Name {
		case "*vm.BytecodeClosure":
			tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(goValueType, valueIsIgnored)
			callArgsVar := c.defineCallArgs(len(args) - 1)

			for i, posArg := range args[1:] {
				c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
			}

			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			if callArgsVar == nil {
				c.emit(
					"%s, err = thread.CallBytecodeClosure(%s) // receiver: %s, name: %s\n",
					tmpName,
					narrowReceiver.fetchValue(),
					types.Inspect(receiverType),
					name,
				)
			} else {
				c.emit(
					"%s, err = thread.CallBytecodeClosure(%s, %s...) // receiver: %s, name: %s\n",
					tmpName,
					narrowReceiver.fetchValue(),
					callArgsVar.name,
					types.Inspect(receiverType),
					name,
				)
				callArgsVar.markFree()
			}
			c.emitErrorPropagation()

			if valueIsIgnored {
				return nilGoValue
			}

			return newGoValueWithLocal(
				tmp,
				returnType,
				false,
			)
		case "*vm.NativeClosure":
			tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(goValueType, valueIsIgnored)
			callArgsVar := c.defineCallArgs(len(args) - 1)

			for i, posArg := range args[1:] {
				c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
			}

			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			if callArgsVar == nil {
				c.emit(
					"%s, err = thread.CallNativeClosure(%s) // receiver: %s, name: %s\n",
					tmpName,
					narrowReceiver.fetchValue(),
					types.Inspect(receiverType),
					name,
				)
			} else {
				c.emit(
					"%s, err = thread.CallNativeClosure(%s, %s...) // receiver: %s, name: %s\n",
					tmpName,
					narrowReceiver.fetchValue(),
					callArgsVar.name,
					types.Inspect(receiverType),
					name,
				)
				callArgsVar.markFree()
			}
			c.emitErrorPropagation()

			if valueIsIgnored {
				return nilGoValue
			}

			return newGoValueWithLocal(
				tmp,
				returnType,
				false,
			)
		case "vm.Closure":
			tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(goValueType, valueIsIgnored)
			callArgsVar := c.defineCallArgs(len(args) - 1)

			for i, posArg := range args[1:] {
				c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
			}

			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			if callArgsVar == nil {
				c.emit(
					"%s, err = thread.CallClosure(%s) // receiver: %s, name: %s\n",
					tmpName,
					narrowReceiver.fetchValue(),
					types.Inspect(receiverType),
					name,
				)
			} else {
				c.emit(
					"%s, err = thread.CallClosure(%s, %s...) // receiver: %s, name: %s\n",
					tmpName,
					narrowReceiver.fetchValue(),
					callArgsVar.name,
					types.Inspect(receiverType),
					name,
				)
				callArgsVar.markFree()
			}
			c.emitErrorPropagation()

			if valueIsIgnored {
				return nilGoValue
			}

			return newGoValueWithLocal(
				tmp,
				returnType,
				false,
			)
		default:
			optimisedValue := c.compileOptimizedNativeMethodCallFromType(receiverType, returnType, args, name, loc, valueIsIgnored)
			if optimisedValue != nil {
				return optimisedValue
			}

			callCache := c.emitCallCache()
			tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(goValueType, valueIsIgnored)
			callArgsVar := c.defineCallArgs(len(args))

			for i, posArg := range args {
				c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
			}

			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit(
				"%s, err = thread.CallCallableWithCache(&%s, %s...) // receiver: %s, name: %s\n",
				tmpName,
				callCache,
				callArgsVar.name,
				types.Inspect(receiverType),
				name,
			)
			callArgsVar.markFree()
			c.emitErrorPropagation()

			if valueIsIgnored {
				return nilGoValue
			}

			return newGoValueWithLocal(
				tmp,
				returnType,
				false,
			)
		}
	}

	return nil
}

func (c *GoCompiler) compileOptimizedNativeMethodCallFromType(receiverType, returnType types.Type, args []*goValue, name string, loc *position.Location, valueIsIgnored bool) *goValue {
	var fallback bool
	var exact bool

	for {
		switch narrowReceiverType := receiverType.(type) {
		case *types.Exact:
			receiverType = narrowReceiverType.Type
			exact = true
			continue
		case types.Self:
			return c.compileOptimizedNativeMethodCall(
				c.checker.SelfType(),
				returnType,
				args,
				name,
				loc,
				valueIsIgnored,
			)
		case *types.SingletonClass:
			switch o := narrowReceiverType.AttachedObject.(type) {
			case *types.Class:
				if exact || o.Children.Len() == 0 {
					// singleton class has no children so method lookup can be static
					return c.compileOptimizedNativeMethodCallFromNamespace(
						receiverType,
						returnType,
						args,
						name,
						loc,
						valueIsIgnored,
					)
				}
				return nil
			default:
				// singleton classes of namespaces other that classes
				// cannot have children, therefore it is safe
				// to optimise method calls on them
				return c.compileOptimizedNativeMethodCallFromNamespace(
					receiverType,
					returnType,
					args,
					name,
					loc,
					valueIsIgnored,
				)
			}
		case *types.Class:
			if exact || narrowReceiverType.Children.Len() == 0 {
				// class has no children so method lookup can be static
				return c.compileOptimizedNativeMethodCallFromNamespace(
					receiverType,
					returnType,
					args,
					name,
					loc,
					valueIsIgnored,
				)
			}
			return nil
		case *types.Module:
			return c.compileOptimizedNativeMethodCallFromNamespace(
				receiverType,
				returnType,
				args,
				name,
				loc,
				valueIsIgnored,
			)
		case *types.Generic:
			switch n := narrowReceiverType.Namespace.(type) {
			case *types.Class:
				if exact || n.Children.Len() == 0 {
					return c.compileOptimizedNativeMethodCallFromNamespace(
						receiverType,
						returnType,
						args,
						name,
						loc,
						valueIsIgnored,
					)
				}

			}

			return nil
		default:
			if fallback {
				return nil
			}

			fallback = true
			receiverType = receiverType.ToNonLiteral(c.checker.Env())
			continue
		}
	}
}

func (c *GoCompiler) generateGetNamespace(typ types.Namespace) string {
	switch typ := typ.(type) {
	case *types.SingletonClass:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.AttachedObject.Name()), types.Any{})
		return fmt.Sprintf("(%s).SingletonClass()", namespaceVal.value)
	case *types.Module:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.Name()), c.checker.Std(symbol.C_Module))
		return fmt.Sprintf("(%s).SingletonClass()", namespaceVal.value)
	case *types.Class:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.Name()), c.checker.Std(symbol.C_Class))
		return c.convertValueToNarrowerType(namespaceVal).value
	case *types.Mixin:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.Name()), c.checker.Std(symbol.C_Mixin))
		return c.convertValueToNarrowerType(namespaceVal).value
	case *types.MixinWithWhere:
		return c.generateGetNamespace(typ.Namespace)
	default:
		panic(fmt.Sprintf("invalid namespace: %T", typ))
	}
}

func (c *GoCompiler) compileOptimizedNativeMethodCallFromNamespace(receiverType, returnType types.Type, args []*goValue, name string, loc *position.Location, valueIsIgnored bool) *goValue {
	method := c.checker.GetMethod(receiverType, symbol.ToSymbol(name), nil)
	if method == nil {
		return nil
	}
	if method.IsAttribute() {
		return nil
	}

	c.globalData.native.methodCache.Lock()

	namespacedMethodName := method.NamespacedName()
	goMethod, ok := c.globalData.native.methodCache.GetUnsafe(namespacedMethodName)
	if !ok {
		goIdent := fmt.Sprintf("fn_method%d", c.globalData.native.methodCache.Len())
		nameSym := c.emitSymbol(name)
		goMethod = &nativeMethod{
			ident: goIdent,
			init: fmt.Sprintf(
				"vm.MethodToFunc((%s).LookupMethod(%s))",
				c.generateGetNamespace(method.DefinedUnder),
				nameSym,
			),
		}
		c.globalData.native.methodCache.SetUnsafe(
			namespacedMethodName,
			goMethod,
		)

		c.emitPackage(
			"var %s vm.NativeFunction // %s\n",
			goIdent,
			namespacedMethodName,
		)
	}

	c.globalData.native.methodCache.Unlock()

	var tmp *goLocal
	var tmpName string
	if valueIsIgnored {
		tmpName = "_"
	} else {
		if goMethod.hasArgsSlice() {
			tmp = c.defineTmpGoLocal(goValueType)
		} else {
			tmp = c.defineTmpGoLocal(c.elkTypeToGoType(method.ReturnType, false))
		}
		tmpName = tmp.name
	}

	goMethod.lock()
	goMethodChecked := goMethod.checked()
	goMethodWithoutErr := goMethod.withoutErr
	goMethod.unlock()

	if goMethod.isBytecode {
		callArgsVar := c.defineCallArgs(len(args) + 1)
		for i, posArg := range args {
			c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
		}

		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = thread.CallBytecodeMethod(%s, %s...) // receiver: %s, name: %s\n",
			tmpName,
			goMethod.goIdent(),
			callArgsVar.name,
			types.Inspect(receiverType),
			name,
		)
		callArgsVar.markFree()

		c.emitErrorPropagation()
	} else if goMethod.hasArgsSlice() {
		callArgsVar := c.defineCallArgs(len(args) + 1)
		for i, posArg := range args {
			c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
		}

		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = %s(thread, %s) // receiver: %s, name: %s\n",
			tmpName,
			goMethod.goIdent(),
			callArgsVar.name,
			types.Inspect(receiverType),
			name,
		)
		callArgsVar.markFree()

		c.emitErrorPropagation()
	} else if goMethodChecked && goMethodWithoutErr {
		c.registerErr()
		c.emit(
			"%s, err = %s(thread, %s",
			tmpName,
			goMethod.goIdent(),
			c.convertValueToWiderType(args[0]).fetchValue(),
		)

		for i, arg := range args[1:] {
			param := method.Params[i]
			goParamType := c.elkTypeToGoType(param.Type, false)
			if param.IsOptional() || goParamType.Name == "value.Value" {
				c.emit(", %s", c.convertValueToWiderType(arg).fetchValue())
				continue
			}

			c.emit(", %s", c.convertValueToNarrowerType(arg).fetchValue())
		}

		c.emit(
			") // receiver: %s, name: %s\n",
			types.Inspect(receiverType),
			name,
		)
		c.emitErrorPropagation()
	} else {
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = %s(thread, %s",
			tmpName,
			goMethod.goIdent(),
			c.convertValueToWiderType(args[0]).fetchValue(),
		)

		for i, arg := range args[1:] {
			param := method.Params[i]
			goParamType := c.elkTypeToGoType(param.Type, false)
			if param.IsOptional() || goParamType.Name == "value.Value" {
				c.emit(", %s", c.convertValueToWiderType(arg).fetchValue())
				continue
			}

			c.emit(", %s", c.convertValueToNarrowerType(arg).fetchValue())
		}

		c.emit(
			") // receiver: %s, name: %s\n",
			types.Inspect(receiverType),
			name,
		)
		c.emitErrorPropagation()

		if !goMethodChecked && goMethod != c.goMethod {
			nativeCall := newNativeCall(goMethod)
			c.nativeCallsToOptimise = append(c.nativeCallsToOptimise, nativeCall)
		}
	}

	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithLocal(
		tmp,
		returnType,
		false,
	)
}

func (c *GoCompiler) defineTmpGoLocalIfNotIgnored(goType *value.GoType, valueIsIgnored bool) (tmpName string, tmp *goLocal) {
	if valueIsIgnored {
		tmpName = "_"
	} else {
		tmp = c.defineTmpGoLocal(goType)
		tmpName = tmp.name
	}
	return tmpName, tmp
}

func (c *GoCompiler) defineCallArgs(argsLen int) *goLocal {
	if argsLen == 0 {
		return nil
	}

	callArgsVar := c.defineTmpGoLocal(value.FetchGoType("[]value.Value"))
	c.emit("%[1]s = value.ResizeNativeArgs(%[1]s, %d)\n", callArgsVar.name, argsLen)
	return callArgsVar
}

func (c *GoCompiler) compileMethodCallWithLiteralArgValuesAndName(receiverType, returnType types.Type, nameSym, name string, args []*goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	result := c.compileOptimizedNativeMethodCall(
		receiverType,
		returnType,
		args,
		name,
		loc,
		valueIsIgnored,
	)
	if result != nil {
		return result
	}

	callCache := c.emitCallCache()
	tmpName, tmp := c.defineTmpGoLocalIfNotIgnored(goValueType, valueIsIgnored)
	callArgsVar := c.defineCallArgs(len(args) + 1)

	for i, posArg := range args {
		c.emit("%s[%d] = %s\n", callArgsVar.name, i, c.convertValueToWiderType(posArg).fetchValue())
	}

	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit(
		"%s, err = thread.CallMethodByNameWithCache(%s, &%s, %s...) // receiver: %s, name: %s\n",
		tmpName,
		nameSym,
		callCache,
		callArgsVar.name,
		types.Inspect(receiverType),
		name,
	)
	callArgsVar.markFree()
	c.emitErrorPropagation()

	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithLocal(
		tmp,
		returnType,
		false,
	)
}

func (c *GoCompiler) compileModuleDeclarationNode(node *ast.ModuleDeclarationNode) *goValue {
	typ := c.typeOf(node).(*types.Module)
	elkName := fmt.Sprintf("<module: %s>", typ.Name())
	goName := c.getGoIdentForNamespaceBody()

	return c.compileNamespaceDeclarationNode(elkName, goName, node.Body, typ, node.HasDefer, node.Location())
}

func (c *GoCompiler) compileInterfaceDeclarationNode(node *ast.InterfaceDeclarationNode) *goValue {
	typ := c.typeOf(node).(*types.Interface)
	elkName := fmt.Sprintf("<interface: %s>", typ.Name())
	goName := c.getGoIdentForNamespaceBody()

	return c.compileNamespaceDeclarationNode(elkName, goName, node.Body, typ, node.HasDefer, node.Location())
}

func (c *GoCompiler) compileMixinDeclarationNode(node *ast.MixinDeclarationNode) *goValue {
	typ := c.typeOf(node).(*types.Mixin)
	elkName := fmt.Sprintf("<mixin: %s>", typ.Name())
	goName := c.getGoIdentForNamespaceBody()

	return c.compileNamespaceDeclarationNode(elkName, goName, node.Body, typ, node.HasDefer, node.Location())
}

func (c *GoCompiler) compileClassDeclarationNode(node *ast.ClassDeclarationNode) *goValue {
	typ := c.typeOf(node).(*types.Class)
	elkName := fmt.Sprintf("<class: %s>", typ.Name())
	goName := c.getGoIdentForNamespaceBody()

	return c.compileNamespaceDeclarationNode(elkName, goName, node.Body, typ, node.HasDefer, node.Location())
}

func (c *GoCompiler) compileSingletonBlockExpressionNode(node *ast.SingletonBlockExpressionNode) *goValue {
	typ := c.typeOf(node).(*types.SingletonClass)
	elkName := fmt.Sprintf("<singleton: %s>", typ.Name())
	goName := c.getGoIdentForNamespaceBody()

	return c.compileNamespaceDeclarationNode(elkName, goName, node.Body, typ, node.HasDefer, node.Location())
}

func (c *GoCompiler) compileNamespaceDeclarationNode(elkName, goName string, body []ast.StatementNode, typ types.Namespace, hasDefer bool, loc *position.Location) *goValue {
	if len(body) <= 0 {
		return nilGoValue
	}

	classCompiler := NewGoCompiler(elkName, goName, topLevelGoCompilerMode, loc, c.checker, c.globalData, c.output)
	classCompiler.SetParent(c)
	classCompiler.Errors = c.Errors
	classCompiler.hasDefer = hasDefer

	classCompiler.compileNamespaceBody(body, typ, loc)

	return nilGoValue
}

func (c *GoCompiler) compileNamespaceBody(body []ast.StatementNode, typ types.Namespace, loc *position.Location) {
	c.registerGoLocal("self", goValueType)
	c.emitAddCallFrame(loc)
	buffLenBeforeStatements := c.buff.Len()
	c.compileWithDefer(
		func() *goValue {
			return c.compileStatements(body, true)
		},
		types.Any{},
		true,
	)
	if c.buff.Len() == buffLenBeforeStatements {
		c.buff.Reset()
		c.packageBuff.Reset()
		return
	}

	c.parent.emit("%s(thread)\n", c.goName)

	var funcBuffer bytes.Buffer
	fmt.Fprintf(&funcBuffer, "func %s(thread *vm.Thread) { // namespace: %s, loc: %s\n", c.goName, typ.Name(), c.loc.String())
	c.compileAllLocalsTo(&funcBuffer)

	switch typ := typ.(type) {
	case *types.SingletonClass:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.AttachedObject.Name()), types.Any{})
		fmt.Fprintf(&funcBuffer, "self = value.Ref((%s).SingletonClass())\n", namespaceVal.fetchValue())
	case *types.Module:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.Name()), types.Any{})
		fmt.Fprintf(&funcBuffer, "self = value.Ref((%s).SingletonClass())\n", namespaceVal.fetchValue())
	default:
		namespaceVal := c.emitGetConst(value.ToSymbol(typ.Name()), types.Any{})
		fmt.Fprintf(&funcBuffer, "self = %s\n", c.convertValueToWiderType(namespaceVal).fetchValue())
	}

	c.emitPrependBytes(funcBuffer.Bytes())
	c.emit("}\n")
}

func (c *GoCompiler) compileAssignmentExpressionNode(node *ast.AssignmentExpressionNode, valueIsIgnored bool) *goValue {
	left := node.Left
leftSwitch:
	switch n := left.(type) {
	case *ast.PublicIdentifierNode:
		return c.compileLocalVariableAssignment(n.Value, node.Op, node.Right, c.typeOf(node.Left), c.typeOf(node), node.Location())
	case *ast.PrivateIdentifierNode:
		return c.compileLocalVariableAssignment(n.Value, node.Op, node.Right, c.typeOf(node.Left), c.typeOf(node), node.Location())
	case *ast.SubscriptExpressionNode:
		return c.compileSubscriptAssignmentNode(n.Receiver, n.Key, node.Op, node.Right, node.Location(), valueIsIgnored)
	case *ast.PublicInstanceVariableNode:
		return c.compileInstanceVariableAssignment(node, n, valueIsIgnored)
	case *ast.AttributeAccessNode:
		return c.compileAttributeAssignmentNode(n.Receiver, n.AttributeName, node.Op, node.Right, node.Location(), valueIsIgnored)
	case *ast.MacroArgumentNode:
		left = n.Expression
		goto leftSwitch
	default:
		c.addFailure(
			fmt.Sprintf("cannot assign to: %T", node.Left),
			node.Location(),
		)
		return errGoValue
	}
}

func (c *GoCompiler) compileInstanceVariableAssignment(node *ast.AssignmentExpressionNode, ivar *ast.PublicInstanceVariableNode, valueIsIgnored bool) *goValue {
	ivarSymbol := value.ToSymbol(ivar.Value)
	switch node.Op.Type {
	case token.EQUAL_OP:
		expr := c.compileExpression(node.Right, false)
		defer expr.markFree()

		if valueIsIgnored {
			c.emitSetInstanceVariable(ivarSymbol, expr)
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.emit("%s = %s\n", tmp.name, c.convertValueToWiderType(expr).value)
		val := newGoValueWithLocal(tmp, expr.elkType, false)
		c.emitSetInstanceVariable(ivarSymbol, val)
		return val
	default:
		c.addFailure(fmt.Sprintf("unknown binary operator: %s", node.Op.String()), node.Location())
		return errGoValue
	}
}

func (c *GoCompiler) compilePublicInstanceVariableNode(node *ast.PublicInstanceVariableNode, valueIsIgnored bool) *goValue {
	return c.emitGetInstanceVariable(value.ToSymbol(node.Value), c.typeOf(node), node.Location(), valueIsIgnored)
}

func (c *GoCompiler) compileAttributeAccessNode(node *ast.AttributeAccessNode, valueIsIgnored bool) *goValue {
	receiver := c.compileExpression(node.Receiver, false)
	name := identifierToName(node.AttributeName)

	return c.compileAttributeAccess(
		receiver,
		name,
		c.typeOf(node),
		node.Location(),
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileAttributeAccess(receiver *goValue, name string, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	return c.compileMethodCallWithArgNodes(
		receiver,
		receiver.elkType,
		typ,
		name,
		nil,
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileAttributeAssignmentNode(receiverNode ast.ExpressionNode, attrName ast.IdentifierNode, operator *token.Token, valNode ast.ExpressionNode, loc *position.Location, valueIsIgnored bool) *goValue {
	switch operator.Type {
	case token.EQUAL_OP:
		receiver := c.compileExpression(receiverNode, false)
		val := c.compileExpression(valNode, false)
		return c.compileAttributeAssignment(receiver, identifierToName(attrName), val, loc, valueIsIgnored)
	default:
		c.addFailure(
			fmt.Sprintf("subscript assignment using this operator has not been implemented: %s", operator.Type.Name()),
			loc,
		)
		return errGoValue
	}
}

func (c *GoCompiler) compileAttributeAssignment(receiver *goValue, attrName string, val *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	methodName := attrName + "="
	methodNameSym := c.emitSymbol(methodName)

	return c.compileMethodCallWithLiteralArgValuesAndName(
		receiver.elkType,
		val.elkType,
		methodNameSym,
		methodName,
		[]*goValue{
			receiver,
			val,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileSubscriptAssignmentNode(receiverNode ast.ExpressionNode, keyNode ast.ExpressionNode, operator *token.Token, valNode ast.ExpressionNode, loc *position.Location, valueIsIgnored bool) *goValue {
	switch operator.Type {
	case token.EQUAL_OP:
		receiver := c.compileExpression(receiverNode, false)
		key := c.compileExpression(keyNode, false)
		val := c.compileExpression(valNode, false)
		return c.compileSubscriptAssignment(receiver, key, val, loc, valueIsIgnored)
	default:
		c.addFailure(
			fmt.Sprintf("subscript assignment using this operator has not been implemented: %s", operator.Type.Name()),
			loc,
		)
		return errGoValue
	}
}

func (c *GoCompiler) compileSubscriptAssignment(receiver, key, val *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowReceiver := c.convertValueToNarrowerType(receiver)
	narrowKey := c.convertValueToNarrowerType(key)
	narrowVal := c.convertValueToNarrowerType(val)

	switch narrowReceiver.goType.Name {
	case "*value.ArrayListOfValue":
		intKey := c.convertValueToNativeInt(key)
		if intKey != nil {
			tmp := c.defineTmpGoLocal(goValueType)
			c.registerUnoptimisableErr()
			c.emit("%s = %s\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
			c.emitSetCallFrameLineNumber(loc)
			c.emit("err = (%s).Set(%s, %s)\n", narrowReceiver.fetchValue(), intKey.fetchValue(), tmp.name)
			c.emitErrorPropagation()
			return newGoValueWithLocal(
				tmp,
				val.elkType,
				false,
			)
		}
	case "*value.NativeArrayList":
		intKey := c.convertValueToNativeInt(key)
		expectedElementGoType := narrowReceiver.goType.TypeArgs[0]
		if intKey != nil && narrowVal.goType.Name == expectedElementGoType.Name {
			tmp := c.defineTmpGoLocal(expectedElementGoType)
			c.registerUnoptimisableErr()
			c.emit("%s = %s\n", tmp.name, narrowVal.fetchValue())
			c.emitSetCallFrameLineNumber(loc)
			c.emit("err = (%s).Set(%s, %s)\n", narrowReceiver.fetchValue(), intKey.fetchValue(), tmp.name)
			c.emitErrorPropagation()
			return newGoValueWithLocal(
				tmp,
				val.elkType,
				false,
			)
		}
	case "*vm.NativeKeyHashMap":
		expectedKeyGoType := narrowReceiver.goType.TypeArgs[0]
		switch narrowKey.goType.Name {
		case expectedKeyGoType.Name:
			tmp := c.defineTmpGoLocal(goValueType)
			c.emit("%s = %s\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
			c.emit("(%s).Set(%s, %s)\n", narrowReceiver.fetchValue(), narrowKey.fetchValue(), tmp.name)
			return newGoValueWithLocal(
				tmp,
				val.elkType,
				false,
			)
		}
	case "*vm.NativeHashMap":
		expectedKeyGoType := narrowReceiver.goType.TypeArgs[0]
		expectedValueGoType := narrowReceiver.goType.TypeArgs[1]
		if narrowKey.goType.Name == expectedKeyGoType.Name && narrowVal.goType.Name == expectedValueGoType.Name {
			tmp := c.defineTmpGoLocal(expectedValueGoType)
			c.emit("%s = %s\n", tmp.name, narrowVal.fetchValue())
			c.emit("(%s).Set(%s, %s)\n", narrowReceiver.fetchValue(), narrowKey.fetchValue(), tmp.name)
			return newGoValueWithLocal(
				tmp,
				val.elkType,
				false,
			)
		}
	}

	if c.checker.IsSubtype(receiver.elkType, c.checker.Std(symbol.C_ArrayList)) {
		intKey := c.convertValueToNativeInt(key)
		if intKey != nil {
			tmp := c.defineTmpGoLocal(goValueType)
			c.emit("%s = %s\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("err = (%s).SubscriptSetInt(%s, %s)\n", narrowReceiver.fetchValue(), intKey.fetchValue(), tmp.name)
			c.emitErrorPropagation()
			return newGoValueWithLocal(
				tmp,
				val.elkType,
				false,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.emit("%s = %s\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("err = (%s).SubscriptSet(%s, %s)\n", narrowReceiver.fetchValue(), c.convertValueToWiderType(key).fetchValue(), tmp.name)
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			val.elkType,
			false,
		)
	}

	if c.checker.IsSubtype(receiver.elkType, c.checker.Std(symbol.C_HashMap)) {
		tmp := c.defineTmpGoLocal(goValueType)
		c.emit("%s = %s\n", tmp.name, c.convertValueToWiderType(val).fetchValue())
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("err = (%s).SetVal(thread, %s, %s)\n", narrowReceiver.fetchValue(), c.convertValueToWiderType(key).fetchValue(), tmp.name)
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			val.elkType,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		receiver.elkType,
		val.elkType,
		"value.S(symbol.OpSubscriptSet)",
		"[]=",
		[]*goValue{
			receiver,
			key,
			val,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLocalVariableAssignment(name string, operator *token.Token, right ast.ExpressionNode, varType, assignmentType types.Type, loc *position.Location) *goValue {
	switch operator.Type {
	case token.EQUAL_OP:
		return c.setLocal(name, right)
	case token.COLON_EQUAL:
		goType := c.elkTypeToGoType(assignmentType, false)
		c.defineLocal(name, assignmentType, goType, nil)
		return c.setLocal(name, right)
	case token.COLON_COLON_EQUAL:
		goType := c.elkTypeToGoType(assignmentType, false)
		c.defineLocal(name, assignmentType, goType, loc)
		return c.setLocal(name, right)
	default:
		c.addFailure(
			fmt.Sprintf("assignment using this operator has not been implemented: %s", operator.Type.Name()),
			loc,
		)
		return errGoValue
	}
}

func (c *GoCompiler) setLocal(name string, valueNode ast.ExpressionNode) *goValue {
	val := c.compileExpression(valueNode, false)
	return c.emitSetLocal(name, val)
}

func (c *GoCompiler) emitSetLocal(name string, val *goValue) *goValue {
	var variable *nativeElkLocal
	if local, ok := c.resolveLocal(name); ok {
		variable = local
	} else if upvalue, ok := c.resolveUpvalue(name); ok {
		variable = upvalue
	} else {
		panic(fmt.Sprintf("undefined local: %s\n", name))
	}

	c.emitAssignGoLocal(variable.goLocal, val)

	return newGoValueWithLocal(
		variable.goLocal,
		variable.elkType,
		false,
	)
}

func (c *GoCompiler) compileModifierIfExpression(condType conditionType, condition, then, els ast.ExpressionNode, typ types.Type, valueIsIgnored bool) *goValue {
	var elsFunc func() *goValue
	if els != nil {
		elsFunc = func() *goValue {
			return c.compileExpression(els, valueIsIgnored)
		}
	}

	return c.compileIfWithConditionExpression(
		condType,
		condition,
		func() *goValue {
			return c.compileExpression(then, valueIsIgnored)
		},
		elsFunc,
		typ,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileIfExpression(condType conditionType, condition ast.ExpressionNode, then, els []ast.StatementNode, typ types.Type, valueIsIgnored bool) *goValue {
	var elsFunc func() *goValue
	if els != nil {
		elsFunc = func() *goValue {
			return c.compileStatements(els, valueIsIgnored)
		}
	}

	return c.compileIfWithConditionExpression(
		condType,
		condition,
		func() *goValue {
			return c.compileStatements(then, valueIsIgnored)
		},
		elsFunc,
		typ,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileIfWithConditionExpression(condType conditionType, condition ast.ExpressionNode, then, els func() *goValue, typ types.Type, valueIsIgnored bool) *goValue {
	if result := resolve(condition, c.checker); !result.IsUndefined() {
		// if gets optimised away
		c.enterDefaultScope()
		defer c.leaveScope()

		var checkFunc func(value.Value) bool
		switch condType {
		case ifConditionType:
			checkFunc = value.Truthy
		case unlessConditionType:
			checkFunc = value.Falsy
		case isNilConditionType:
			checkFunc = value.IsNil
		default:
			panic(fmt.Sprintf("invalid if condition type: %d", condType))
		}

		if checkFunc(result) {
			if then == nil {
				return nilGoValue
			}
			return then()
		}

		if els == nil {
			return nilGoValue
		}
		return els()
	}

	cond := func() *goValue {
		return c.compileExpression(condition, false)
	}

	return c.compileIf(
		condType,
		cond,
		then,
		els,
		typ,
		valueIsIgnored,
	)
}

type conditionType uint8

const (
	ifConditionType conditionType = iota
	unlessConditionType
	isNilConditionType
)

func (c *GoCompiler) compileIf(condType conditionType, condition, then, els func() *goValue, typ types.Type, valueIsIgnored bool) *goValue {
	c.enterDefaultScope()
	condVal := condition()

	var ifResultVar *goLocal
	if !valueIsIgnored {
		ifResultVar = c.defineTmpGoLocal(goValueType)
	}

	switch condVal.goType.Name {
	case "bool", "value.Bool":
		switch condType {
		case ifConditionType:
			c.emit("if %s {\n", condVal.fetchValue())
		case unlessConditionType:
			c.emit("if !(%s) {\n", condVal.fetchValue())
		default:
			panic(fmt.Sprintf("invalid if condition type: %d", condType))
		}

		thenVal := then()
		if !valueIsIgnored {
			c.emitAssignGoLocal(ifResultVar, thenVal)
		}
		c.emit("}")
	default:
		var condFunc string
		switch condType {
		case ifConditionType:
			condFunc = "value.Truthy"
		case unlessConditionType:
			condFunc = "value.Falsy"
		case isNilConditionType:
			condFunc = "value.IsNil"
		default:
			panic(fmt.Sprintf("invalid if condition type: %d", condType))
		}

		c.emit("if %s(%s) {\n", condFunc, c.convertValueToWiderType(condVal).fetchValue())

		thenVal := then()
		if !valueIsIgnored {
			c.emitAssignGoLocal(ifResultVar, thenVal)
		}
		thenVal.markFree()

		c.emit("}")
	}

	c.leaveScope()

	if els != nil {
		c.emit(" else {\n")
		elseVal := els()
		if !valueIsIgnored {
			c.emitAssignGoLocal(ifResultVar, elseVal)
		}
		elseVal.markFree()

		c.emit("}")
	} else if !valueIsIgnored {
		c.emit(" else {\n")
		c.emit("%s = value.Nil\n", ifResultVar.name)
		c.emit("}")
	}

	c.emit("\n")

	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithLocal(
		ifResultVar,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLocalVariableAccess(name string, elkType types.Type) *goValue {
	if local, ok := c.resolveLocal(name); ok {
		return newGoValueWithLocal(
			local.goLocal,
			elkType,
			true,
		)
	}

	if upvalue, ok := c.resolveUpvalue(name); ok {
		return newGoValueWithLocal(
			upvalue.goLocal,
			elkType,
			true,
		)
	}

	panic(fmt.Sprintf("no such variable: %s", name))
}

// Resolve a local variable
func (c *GoCompiler) resolveLocal(name string) (*nativeElkLocal, bool) {
	var localVal *nativeElkLocal
	var found bool
	for _, varScope := range slices.Backward(c.scopes) {
		local, ok := varScope.localTable[name]
		if ok {
			localVal = local
			found = true
			break
		}
		if !c.unhygienic && varScope.typ == macroBoundaryNativeElkScopeType {
			break
		}
	}

	if !found {
		return localVal, false
	}

	return localVal, true
}

// Resolve an upvalue from an outer context
func (c *GoCompiler) resolveUpvalue(name string) (*nativeElkLocal, bool) {
	switch c.mode {
	case closureGoCompilerMode, deferGoCompilerMode:
	default:
		// don't look into parent compilers if we aren't in a closure or defer
		return nil, false
	}

	parent := c.parent
	if parent == nil {
		return nil, false
	}
	local, ok := parent.resolveLocal(name)
	if ok {
		c.registerUpvalue(local)
		return local, true
	}

	local, ok = parent.resolveUpvalue(name)
	if ok {
		c.registerUpvalue(local)
		return local, true
	}

	return nil, false
}

func (c *GoCompiler) emitBigFloat(val string) string {
	c.globalData.native.bigFloatCache.Lock()
	defer c.globalData.native.bigFloatCache.Unlock()

	bigFloat, ok := c.globalData.native.bigFloatCache.GetUnsafe(val)
	if ok {
		return bigFloat.goIdent()
	}

	bigFloat = &nativeBigFloat{
		id:  c.globalData.native.bigFloatCache.Len(),
		val: val,
	}
	c.globalData.native.bigFloatCache.SetUnsafe(val, bigFloat)
	ident := bigFloat.goIdent()
	c.emitPackage("var %s = value.ParseBigFloatPanic(%q)\n", ident, val)
	return ident
}

func (c *GoCompiler) emitBigInt(val string) string {
	c.globalData.native.bigIntCache.Lock()
	defer c.globalData.native.bigIntCache.Unlock()

	bigInt, ok := c.globalData.native.bigIntCache.GetUnsafe(val)
	if ok {
		return bigInt.goIdent()
	}

	bigInt = &nativeBigInt{
		id:  c.globalData.native.bigIntCache.Len(),
		val: val,
	}
	c.globalData.native.bigIntCache.SetUnsafe(val, bigInt)
	ident := bigInt.goIdent()
	c.emitPackage("var %s = value.ParseBigIntPanic(%q, 0)\n", ident, val)
	return ident
}

func (c *GoCompiler) emitSymbolValue(val string) *goValue {
	symbolName := c.emitSymbol(val)
	return newGoValue(
		symbolName,
		c.checker.Std(symbol.C_Symbol),
		value.FetchGoType("value.Symbol"),
	)
}

func (c *GoCompiler) emitSymbol(val string) string {
	c.globalData.native.symbolCache.Lock()
	defer c.globalData.native.symbolCache.Unlock()

	symbol, ok := c.globalData.native.symbolCache.GetUnsafe(val)
	if ok {
		return symbol.goIdent()
	}

	symbol = &nativeSymbol{
		id:  c.globalData.native.symbolCache.Len(),
		val: val,
	}
	c.globalData.native.symbolCache.SetUnsafe(val, symbol)
	ident := symbol.goIdent()
	c.emitPackage("var %s = value.ToSymbol(%q) // %s\n", ident, val, val)
	return ident
}

func (c *GoCompiler) emitCachedRange(val value.Value, typ types.Type) *goValue {
	rangeSource := c.rangeToGoSource(val, typ, false)
	return c.emitCachedValue("range", val, rangeSource, typ)
}

func (c *GoCompiler) emitCachedValue(prefix string, val value.Value, goValue *goValue, elkType types.Type) *goValue {
	if goValue == nil {
		return nil
	}

	c.globalData.native.valueCache.Lock()
	defer c.globalData.native.valueCache.Unlock()

	inspect := val.Inspect()
	if nativeVal, ok := c.globalData.native.valueCache.GetUnsafe(inspect); ok {
		return newGoValue(
			nativeVal.goIdent(),
			nativeVal.elkType,
			nativeVal.goType,
		)
	}

	nativeVal := &nativeValue{
		ident: fmt.Sprintf("%s%d", prefix, c.globalData.native.valueCache.Len()),
		val:   val,
	}
	c.globalData.native.valueCache.SetUnsafe(inspect, nativeVal)
	ident := nativeVal.goIdent()

	c.emitPackage("var %s = %s\n", ident, goValue.fetchValue())

	nativeVal.goType = goValue.goType
	if elkType == nil {
		elkType = nativeVal.elkType
	}
	nativeVal.elkType = elkType

	return newGoValue(
		ident,
		elkType,
		nativeVal.goType,
	)
}

func (c *GoCompiler) emitCachedRegex(val *value.Regex, typ types.Type) *goValue {
	source := c.regexToGoSource(val, typ)
	return c.emitCachedValue("regex", val.ToValue(), source, typ)
}

func (c *GoCompiler) emitCachedArrayTuple(tuple value.ArrayTuple, typ types.Type) *goValue {
	tupleSource := c.arrayTupleToGoSource(tuple, typ, false)
	return c.emitCachedValue("arrtuple", tuple.ToValue(), tupleSource, typ)
}

func (c *GoCompiler) emitCachedHashRecord(record vm.HashRecord, typ types.Type) *goValue {
	recordSource := c.hashRecordToGoSource(record, typ, false)
	return c.emitCachedValue("hshrec", record.ToValue(), recordSource, typ)
}

func (c *GoCompiler) getTmpIdent() string {
	c.tmpLocalCounter++
	return fmt.Sprintf("t%d", c.tmpLocalCounter)
}

func (c *GoCompiler) defineTmpGoLocal(goType *value.GoType) *goLocal {
	for _, local := range c.goScopes.first().All() {
		if !local.elkLocal && local.free && local.goType.Equal(goType) {
			local.markReserved()
			return local
		}
	}

	tmp := c.getTmpIdent()
	return c.registerGoLocal(tmp, goType)
}

func (c *GoCompiler) defineTmpGoLocalForValue(val *goValue) *goLocal {
	tmp := c.defineTmpGoLocal(val.goType)
	c.emit("%s = %s\n", tmp.name, val.fetchValue())
	return tmp
}

func (c *GoCompiler) wrapValueInTmpGoLocal(val *goValue) (*goLocal, *goValue) {
	// is already a go local
	if val.isLocal() {
		return val.locals[0], newGoValueWithDetachedLocal(val.locals[0], val.elkType, true)
	}

	tmp := c.defineTmpGoLocalForValue(val)
	tmpVal := newGoValueWithLocal(tmp, val.elkType, true)
	return tmp, tmpVal
}

func (c *GoCompiler) wrapValueInTmpGoLocalVal(val *goValue) *goValue {
	_, result := c.wrapValueInTmpGoLocal(val)
	return result
}

func (c *GoCompiler) wrapValueInTmpGoLocalIfNotIgnored(val *goValue, valueIsIgnored bool) (*goLocal, *goValue) {
	if valueIsIgnored {
		return nil, val
	}
	return c.wrapValueInTmpGoLocal(val)
}

func (c *GoCompiler) emitErrorPropagationPrependStackTrace(stackTrace *goValue) {
	c.emit("if err.IsNotUndefined() {\n")
	errVal := newGoValue("err", types.Any{}, goValueType)
	c.emitThrowPrependStackTrace(errVal, stackTrace)
	c.emit("}\n")
}

func (c *GoCompiler) emitErrorPropagation() {
	c.emitErrorPropagationPrependStackTrace(nil)
}

func (c *GoCompiler) emitThrowPrependStackTrace(val *goValue, stackTrace *goValue) {
	c.emitCaptureStackTracePrepend(stackTrace)
	c.emitRethrow(val)
}

func (c *GoCompiler) emitThrow(val *goValue) {
	c.emitCaptureStackTrace()
	c.emitRethrow(val)
}

func (c *GoCompiler) lastCatchInfo() *nativeCatchInfo {
	if len(c.catchInfo) < 1 {
		return nil
	}

	return c.catchInfo[len(c.catchInfo)-1]
}

func (c *GoCompiler) emitRethrow(val *goValue) {
	catchInfo := c.lastCatchInfo()
	if catchInfo != nil {
		if val.value != "err" && (!val.isLocal() || val.locals[0].name != "err") {
			c.emitAssignGoLocalByName("err", goValueType, val)
			val = newGoValue("err", types.Any{}, goValueType)
		}

		c.emitGoto(catchInfo.goLabel)
		return
	}

	switch c.mode {
	case topLevelGoCompilerMode:
		c.emit("thread.Panic(%s)\n", c.convertValueToWiderType(val).fetchValue())
	case methodGoCompilerMode, setterMethodGoCompilerMode, initMethodGoCompilerMode:
		c.emit("return result, %s\n", c.convertValueToWiderType(val).fetchValue())
	case deferGoCompilerMode:
		c.emit("return %s\n", c.convertValueToWiderType(val).fetchValue())
	default:
		c.emit("return value.Undefined, %s\n", c.convertValueToWiderType(val).fetchValue())
	}
}

func (c *GoCompiler) emitCaptureStackTrace() {
	c.emitCaptureStackTracePrepend(nil)
}

func (c *GoCompiler) emitCaptureStackTracePrepend(stackTrace *goValue) {
	if stackTrace == nil {
		c.emit("thread.CaptureStackTrace()\n")
	} else {
		c.emit("thread.CaptureStackTracePrepend(%s)\n", stackTrace.fetchValue())
	}
}

func (c *GoCompiler) emitCallCache() string {
	c.callCacheCounter++
	callCacheName := fmt.Sprintf("cc_%s_%d", c.goName, c.callCacheCounter)
	c.emitPackage("var %s = &vm.CallCache{}\n", callCacheName)

	return callCacheName
}

func (c *GoCompiler) emitAddCallFrame(loc *position.Location) {
	funcNameSym := c.emitSymbol(c.elkName)
	fileNameSym := c.emitSymbol(loc.FilePath)
	lineNumber := loc.StartPos.Line

	c.currentLineNumber = lineNumber
	c.registerGoLocal("callFrame", value.FetchGoType("*vm.CallFrame"))

	c.callFrameStartOffset = c.buff.Len()
	c.emit(
		"callFrame = thread.AddNativeCallFrame(%s, %s, %d)\n",
		fileNameSym,
		funcNameSym,
		lineNumber,
	)
	c.emit("defer thread.PopNativeCallFrame()\n")
	c.callFrameEndOffset = c.buff.Len()
}

func (c *GoCompiler) emitSetCallFrameLineNumber(loc *position.Location) {
	newLineNumber := loc.StartPos.Line
	if c.currentLineNumber == newLineNumber {
		return
	}

	c.currentLineNumber = newLineNumber
	c.emit(
		"callFrame.SetNativeLineNumber(%d)\n",
		newLineNumber,
	)
}

func (c *GoCompiler) markUnoptimisableError() {
	c.unoptimisableError = true

	if c.goMethod == nil {
		return
	}

	c.goMethod.lock()

	c.goMethod.withoutErr = false
	c.goMethod.state = nativeMethodChecked

	c.goMethod.unlock()
}

func (c *GoCompiler) registerUnoptimisableErr() {
	c.registerErr()
	c.markUnoptimisableError()
}

func (c *GoCompiler) registerErr() {
	c.registerGoLocal("err", goValueType)
}

func (c *GoCompiler) compileLogicalExpressionNode(node *ast.LogicalExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	switch node.Op.Type {
	case token.AND_AND:
		return c.compileLogicalAnd(node, valueIsIgnored)
	case token.OR_OR:
		return c.compileLogicalOr(node, valueIsIgnored)
	case token.QUESTION_QUESTION:
		return c.compileNilCoalescing(node, valueIsIgnored)
	default:
		c.addFailure(fmt.Sprintf("unknown logical operator: %s", node.Op.String()), node.Location())
		return errGoValue
	}
}

func (c *GoCompiler) compileLogicalAnd(node *ast.LogicalExpressionNode, valueIsIgnored bool) *goValue {
	typ := c.typeOf(node)

	leftType := c.typeOf(node.Left)
	if c.checker.IsFalsy(leftType) {
		return c.compileExpression(node.Left, valueIsIgnored)
	}
	if c.checker.IsTruthy(leftType) {
		c.compileExpression(node.Left, true)
		return c.compileExpression(node.Right, valueIsIgnored)
	}

	left := c.compileExpression(node.Left, false)
	tmp := c.defineTmpGoLocal(c.elkTypeToGoType(typ, false))
	c.emitAssignGoLocal(tmp, left)

	result := newGoValueWithLocal(tmp, typ, false)
	c.emit("if %s {\n", c.convertValueToBool(result).value)
	c.emitAssignGoLocal(tmp, c.compileExpression(node.Right, valueIsIgnored))
	c.emit("}\n")

	return result
}

func (c *GoCompiler) compileLogicalOr(node *ast.LogicalExpressionNode, valueIsIgnored bool) *goValue {
	typ := c.typeOf(node)

	leftType := c.typeOf(node.Left)
	if c.checker.IsTruthy(leftType) {
		return c.compileExpression(node.Left, valueIsIgnored)
	}
	if c.checker.IsFalsy(leftType) {
		c.compileExpression(node.Left, true)
		return c.compileExpression(node.Right, valueIsIgnored)
	}

	left := c.compileExpression(node.Left, false)
	tmp := c.defineTmpGoLocal(c.elkTypeToGoType(typ, false))
	c.emitAssignGoLocal(tmp, left)

	result := newGoValueWithLocal(tmp, typ, false)
	c.emit("if %s {\n", c.convertValueToNotBool(result).value)
	c.emitAssignGoLocal(tmp, c.compileExpression(node.Right, valueIsIgnored))
	c.emit("}\n")

	return result
}

func (c *GoCompiler) compileNilCoalescing(node *ast.LogicalExpressionNode, valueIsIgnored bool) *goValue {
	typ := c.typeOf(node)

	leftType := c.typeOf(node.Left)
	if c.checker.IsNotNilable(leftType) {
		return c.compileExpression(node.Left, valueIsIgnored)
	}
	if c.checker.IsNil(leftType) {
		c.compileExpression(node.Left, true)
		return c.compileExpression(node.Right, valueIsIgnored)
	}

	left := c.compileExpression(node.Left, false)
	tmp := c.defineTmpGoLocal(c.elkTypeToGoType(typ, false))
	c.emitAssignGoLocal(tmp, left)

	result := newGoValueWithLocal(tmp, typ, false)
	c.emit("if value.IsNil(%s) {\n", c.convertValueToWiderType(result).value)
	c.emitAssignGoLocal(tmp, c.compileExpression(node.Right, valueIsIgnored))
	c.emit("}\n")

	return result
}

func (c *GoCompiler) compilePostfixExpressionNode(node *ast.PostfixExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	expr := node.Expression
exprSwitch:
	switch n := expr.(type) {
	case *ast.MacroArgumentNode:
		expr = n.Expression
		goto exprSwitch
	case *ast.PublicIdentifierNode:
		// get variable value
		local := c.compileLocalVariableAccess(n.Value, c.typeOf(node))

		var result *goValue
		switch node.Op.Type {
		case token.PLUS_PLUS:
			result = c.compileIncrement(local, c.typeOf(node), node.Location(), false)
		case token.MINUS_MINUS:
			result = c.compileDecrement(local, c.typeOf(node), node.Location(), false)
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		return c.emitSetLocal(n.Value, result)
	case *ast.PrivateIdentifierNode:
		// get variable value
		local := c.compileLocalVariableAccess(n.Value, c.typeOf(node))

		var result *goValue
		switch node.Op.Type {
		case token.PLUS_PLUS:
			result = c.compileIncrement(local, c.typeOf(node), node.Location(), false)
		case token.MINUS_MINUS:
			result = c.compileDecrement(local, c.typeOf(node), node.Location(), false)
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		return c.emitSetLocal(n.Value, result)
	case *ast.SubscriptExpressionNode:
		loc := node.Location()
		typ := c.typeOf(node)

		receiver := c.compileExpression(n.Receiver, false)
		_, receiverTmpVal := c.wrapValueInTmpGoLocal(receiver)
		defer receiverTmpVal.markFree()

		key := c.compileExpression(n.Key, false)
		_, keyTmpVal := c.wrapValueInTmpGoLocal(key)
		defer keyTmpVal.markFree()

		val := c.compileSubscript(receiverTmpVal, keyTmpVal, typ, loc, valueIsIgnored)

		var result *goValue
		switch node.Op.Type {
		case token.PLUS_PLUS:
			result = c.compileIncrement(val, c.typeOf(node), node.Location(), false)
		case token.MINUS_MINUS:
			result = c.compileDecrement(val, c.typeOf(node), node.Location(), false)
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set value
		return c.compileSubscriptAssignment(receiverTmpVal, keyTmpVal, result, node.Location(), valueIsIgnored)
	case *ast.PublicInstanceVariableNode:
		// get value
		ivarSymbol := value.ToSymbol(n.Value)
		val := c.emitGetInstanceVariable(ivarSymbol, c.typeOf(n), n.Location(), false)

		var result *goValue
		switch node.Op.Type {
		case token.PLUS_PLUS:
			result = c.compileIncrement(val, c.typeOf(node), node.Location(), false)
		case token.MINUS_MINUS:
			result = c.compileDecrement(val, c.typeOf(node), node.Location(), false)
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}
		_, resultTmpVal := c.wrapValueInTmpGoLocal(result)

		// set instance variable
		c.emitSetInstanceVariable(ivarSymbol, resultTmpVal)
		resultTmpVal.disableManualFree()
		return resultTmpVal
	case *ast.AttributeAccessNode:
		name := identifierToName(n.AttributeName)
		receiver := c.compileExpression(n.Receiver, false)
		_, receiverTmpVal := c.wrapValueInTmpGoLocal(receiver)
		defer receiverTmpVal.markFree()

		// get value
		val := c.compileAttributeAccess(
			receiverTmpVal,
			name,
			c.typeOf(node),
			n.Location(),
			false,
		)

		var result *goValue
		switch node.Op.Type {
		case token.PLUS_PLUS:
			result = c.compileIncrement(val, val.elkType, node.Location(), false)
		case token.MINUS_MINUS:
			result = c.compileDecrement(val, val.elkType, node.Location(), false)
		default:
			panic(fmt.Sprintf("invalid postfix operator: %#v", node.Op))
		}

		// set attribute
		return c.compileAttributeAssignment(
			receiverTmpVal,
			name,
			result,
			node.Location(),
			valueIsIgnored,
		)
	default:
		c.addFailure(
			fmt.Sprintf("cannot assign to: %T", node.Expression),
			node.Location(),
		)
		return nilGoValue
	}
}

func (c *GoCompiler) compileNilSafeSubscriptExpressionNode(node *ast.NilSafeSubscriptExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	loc := node.Location()
	typ := c.typeOf(node)
	_, receiver := c.wrapValueInTmpGoLocal(c.compileExpression(node.Receiver, false))
	defer receiver.markFree()

	return c.compileIf(
		isNilConditionType,
		func() *goValue {
			return receiver
		},
		func() *goValue {
			key := c.compileExpression(node.Key, false)
			return c.compileSubscript(receiver, key, typ, loc, false)
		},
		func() *goValue {
			return nilGoValue
		},
		typ,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileSubscriptExpressionNode(node *ast.SubscriptExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	loc := node.Location()
	typ := c.typeOf(node)
	receiver := c.compileExpression(node.Receiver, false)
	key := c.compileExpression(node.Key, false)
	return c.compileSubscript(receiver, key, typ, loc, valueIsIgnored)
}

func (c *GoCompiler) compileSubscript(receiver, key *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowReceiver := c.convertValueToNarrowerType(receiver)
	narrowKey := c.convertValueToNarrowerType(key)

	switch narrowReceiver.goType.Name {
	case "*value.ArrayListOfValue", "*value.ArrayTupleOfValue":
		intKey := c.convertValueToNativeInt(key)
		if intKey != nil {
			tmp := c.defineTmpGoLocal(goValueType)
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("%s, err = (%s).Get(%s)\n", tmp.name, narrowReceiver.fetchValue(), intKey.fetchValue())
			c.emitErrorPropagation()
			return newGoValueWithLocal(
				tmp,
				typ,
				false,
			)
		}
	case "*value.NativeArrayList", "*value.NativeArrayTuple":
		intKey := c.convertValueToNativeInt(key)
		if intKey != nil {
			tmp := c.defineTmpGoLocal(narrowReceiver.goType.TypeArgs[0])
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("%s, err = (%s).Get(%s)\n", tmp.name, narrowReceiver.fetchValue(), intKey.fetchValue())
			c.emitErrorPropagation()
			return newGoValueWithLocal(
				tmp,
				typ,
				false,
			)
		}
	case "*vm.NativeKeyHashMap", "vm.NativeKeyHashRecord":
		switch narrowKey.goType.Name {
		case narrowReceiver.goType.TypeArgs[0].Name:
			return newGoValueWithDependencies(
				fmt.Sprintf("(%s).Get(%s)", narrowReceiver.value, narrowKey.value),
				typ,
				goValueType,
				narrowReceiver,
				narrowKey,
			)
		}
	case "*vm.NativeHashMap", "vm.NativeHashRecord":
		expectedKeyGoType := narrowReceiver.goType.TypeArgs[0]
		expectedValueGoType := narrowReceiver.goType.TypeArgs[1]
		switch narrowKey.goType.Name {
		case expectedKeyGoType.Name:
			return newGoValueWithDependencies(
				fmt.Sprintf("(%s).Get(%s)", narrowReceiver.value, narrowKey.value),
				typ,
				expectedValueGoType,
				narrowReceiver,
				narrowKey,
			)
		}
	}

	if c.checker.IsSubtype(receiver.elkType, c.checker.Std(symbol.C_ArrayList)) || c.checker.IsSubtype(receiver.elkType, c.checker.Std(symbol.C_ArrayTuple)) {
		intKey := c.convertValueToNativeInt(key)
		if intKey != nil {
			tmp := c.defineTmpGoLocal(goValueType)
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("%s, err = (%s).SubscriptInt(%s)\n", tmp.name, narrowReceiver.fetchValue(), intKey.fetchValue())
			c.emitErrorPropagation()
			return newGoValueWithLocal(
				tmp,
				typ,
				false,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).Subscript(%s)\n", tmp.name, narrowReceiver.fetchValue(), key.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(receiver.elkType, c.checker.Std(symbol.C_HashMap)) || c.checker.IsSubtype(receiver.elkType, c.checker.Std(symbol.C_HashRecord)) {
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).GetValNil(thread, %s)\n", tmp.name, narrowReceiver.fetchValue(), c.convertValueToWiderType(key).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		receiver.elkType,
		typ,
		"value.S(symbol.OpSubscript)",
		"[]",
		[]*goValue{
			receiver,
			key,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileUnaryExpressionNode(node *ast.UnaryExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	rightVal := c.compileExpression(node.Right, false)
	typ := c.typeOf(node)
	loc := node.Location()

	switch node.Op.Type {
	case token.PLUS:
		if c.checker.IsSubtype(rightVal.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
			return rightVal
		}
		return c.compileMethodCallWithLiteralArgValuesAndName(
			rightVal.elkType,
			typ,
			"value.S(symbol.OpUnaryPlus)",
			"+@",
			[]*goValue{rightVal},
			loc,
			valueIsIgnored,
		)
	case token.MINUS:
		return c.compileArithmeticNegate(rightVal, typ, loc, valueIsIgnored)
	case token.BANG:
		return c.compileNegate(rightVal)
	case token.TILDE:
		return c.compileBitwiseNot(rightVal, typ, loc, valueIsIgnored)
	case token.AND:
		return c.compileGetSingleton(rightVal)
	case token.LBITSHIFT:
		return c.compileMethodCallWithLiteralArgValuesAndName(
			rightVal.elkType,
			typ,
			"value.S(symbol.OpPop)",
			"<<@",
			[]*goValue{rightVal},
			loc,
			valueIsIgnored,
		)
	default:
		c.addFailure(fmt.Sprintf("unknown unary operator: %s", node.Op.String()), loc)
		return errGoValue
	}
}

func (c *GoCompiler) compileArithmeticNegate(val *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowVal := c.convertValueToNarrowerType(val)
	switch narrowVal.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).NegateVal()", narrowVal.value),
			val.elkType,
			goValueType,
			val,
		)
	case "*value.BigInt", "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).Negate()", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	case "value.Float", "value.Float64", "value.Float32",
		"value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("-(%s)", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	}

	if c.checker.IsSubtype(val.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.NegateVal(%s)", c.convertValueToWiderType(val).value),
			val.elkType,
			goValueType,
			val,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		typ,
		"value.S(symbol.OpNegate)",
		"-@",
		[]*goValue{val},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileBitwiseNot(val *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowVal := c.convertValueToNarrowerType(val)
	switch narrowVal.goType.Name {
	case "value.SmallInt", "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseNot()", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	case "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("^(%s)", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	}

	if c.checker.IsSubtype(val.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.BitwiseNotVal(%s)", c.convertValueToWiderType(val).value),
			val.elkType,
			goValueType,
			val,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		typ,
		"value.S(symbol.OpBitwiseNot)",
		"~",
		[]*goValue{val},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileGetSingleton(val *goValue) *goValue {
	return val.newGoValue(
		fmt.Sprintf("(%s).SingletonClass()", c.convertValueToWiderType(val).value),
		c.checker.Std(symbol.C_Class),
		value.FetchGoType("*value.Class"),
	)
}

func (c *GoCompiler) compileBinaryExpressionNode(node *ast.BinaryExpressionNode, valueIsIgnored bool) *goValue {
	if resolved := c.resolve(node); resolved != nil {
		return resolved
	}

	leftVal := c.compileExpression(node.Left, false)
	rightVal := c.compileExpression(node.Right, false)
	return c.compileBinaryExpression(leftVal, rightVal, c.typeOf(node), node.Op.Type, node.Location(), valueIsIgnored)
}

func (c *GoCompiler) compileBinaryExpression(leftVal *goValue, rightVal *goValue, typ types.Type, op token.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	switch op {
	case token.PLUS:
		return c.compileAdd(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.MINUS:
		return c.compileSubtract(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.STAR:
		return c.compileMultiply(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.SLASH:
		return c.compileDivide(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.STAR_STAR:
		return c.compileExponentiate(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.LBITSHIFT:
		return c.compileLeftBitshift(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.LTRIPLE_BITSHIFT:
		return c.compileLogicalLeftBitshift(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.RBITSHIFT:
		return c.compileRightBitshift(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.RTRIPLE_BITSHIFT:
		return c.compileLogicalRightBitshift(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.AND:
		return c.compileBitwiseAnd(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.OR:
		return c.compileBitwiseOr(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.AND_TILDE:
		return c.compileBitwiseAndNot(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.XOR:
		return c.compileBitwiseXor(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.PERCENT:
		return c.compileModulo(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.LAX_EQUAL:
		return c.compileLaxEqual(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.LAX_NOT_EQUAL:
		return c.compileNegate(c.compileLaxEqual(leftVal, rightVal, typ, loc, valueIsIgnored))
	case token.EQUAL_EQUAL:
		return c.compileEqual(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.NOT_EQUAL:
		return c.compileNegate(c.compileEqual(leftVal, rightVal, typ, loc, valueIsIgnored))
	case token.STRICT_EQUAL:
		return c.compileStrictEqual(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.STRICT_NOT_EQUAL:
		return c.compileNegate(c.compileStrictEqual(leftVal, rightVal, typ, loc, valueIsIgnored))
	case token.GREATER:
		return c.compileGreater(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.GREATER_EQUAL:
		return c.compileGreaterEqual(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.LESS:
		return c.compileLess(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.LESS_EQUAL:
		return c.compileLessEqual(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.SPACESHIP_OP:
		return c.compileCompare(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.INSTANCE_OF_OP:
		return c.compileInstanceOf(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.REVERSE_INSTANCE_OF_OP:
		return c.compileReverseInstanceOf(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.ISA_OP:
		return c.compileIsA(leftVal, rightVal, typ, loc, valueIsIgnored)
	case token.REVERSE_ISA_OP:
		return c.compileReverseIsA(leftVal, rightVal, typ, loc, valueIsIgnored)
	default:
		c.addFailure(fmt.Sprintf("unknown binary operator: %s", op.String()), loc)
		return errGoValue
	}
}

func (c *GoCompiler) compileReverseIsA(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	return c.compileIsA(right, left, typ, loc, valueIsIgnored)
}

func (c *GoCompiler) compileIsA(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)

	switch narrowRight.goType.Name {
	case "*value.Class", "*value.Mixin":
		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.Bool(value.IsA(%s, %s))",
				c.convertValueToWiderType(left).value,
				narrowRight.value,
			),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	default:
		tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.IsAVal(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.Bool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}
}

func (c *GoCompiler) compileReverseInstanceOf(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	return c.compileInstanceOf(right, left, typ, loc, valueIsIgnored)
}

func (c *GoCompiler) compileInstanceOf(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)

	switch narrowRight.goType.Name {
	case "*value.Class", "*value.Mixin":
		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.Bool(value.InstanceOf(%s, %s))",
				c.convertValueToWiderType(left).value,
				narrowRight.value,
			),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	default:
		tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.InstanceOfVal(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.Bool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}
}

func (c *GoCompiler) compileGreaterEqual(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.String", "value.Char":
		return c.compileGreaterEqualStringlike(narrowLeft, right, loc)
	case "value.SmallInt", "*value.BigInt", "value.Float", "*value.BigFloat":
		return c.compileGreaterEqualCoercibleNumeric(narrowLeft, right, loc)
	case "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt",
		"value.Float64", "value.Float32":
		return c.compileGreaterEqualStrictNumeric(narrowLeft, right)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.Bool(value.GreaterThanEqualInts(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				types.Bool{},
				value.FetchGoType("value.Bool"),
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.GreaterThanEqualInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.ToBool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit(
				"_, err = value.GreaterThanEqual(%s, %s)\n",
				c.convertValueToWiderType(left).fetchValue(),
				c.convertValueToWiderType(right).fetchValue(),
			)
			c.emitErrorPropagation()

			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.GreaterThanEqual(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.Bool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpGreaterThanEqual)",
		">=",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileGreaterEqualStringlike(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualString(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualChar(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).GreaterThanEqual(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileGreaterEqualCoercibleNumeric(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualSmallInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualBigInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualBigFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanEqualInt(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).GreaterThanEqual(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileGreaterEqualStrictNumeric(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s) >= (%s))", left.value, c.convertValueToNarrowerType(right).value),
		types.Bool{},
		value.FetchGoType("bool"),
		left,
		right,
	)
}

func (c *GoCompiler) compileGreater(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.String", "value.Char":
		return c.compileGreaterStringlike(narrowLeft, right, loc)
	case "value.SmallInt", "*value.BigInt", "value.Float", "*value.BigFloat":
		return c.compileGreaterCoercibleNumeric(narrowLeft, right, loc)
	case "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt",
		"value.Float64", "value.Float32":
		return c.compileGreaterStrictNumeric(narrowLeft, right)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.Bool(value.GreaterThanInts(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				types.Bool{},
				value.FetchGoType("value.Bool"),
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.GreaterThanInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.ToBool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit(
				"_, err = value.GreaterThan(%s, %s)\n",
				c.convertValueToWiderType(left).fetchValue(),
				c.convertValueToWiderType(right).fetchValue(),
			)
			c.emitErrorPropagation()

			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.GreaterThan(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.Bool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpGreaterThan)",
		">",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileGreaterStringlike(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanString(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanChar(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).GreaterThan(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileGreaterCoercibleNumeric(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanSmallInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanBigInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanBigFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).GreaterThanInt(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).GreaterThan(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileGreaterStrictNumeric(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s) > (%s))", left.value, c.convertValueToNarrowerType(right).value),
		types.Bool{},
		value.FetchGoType("bool"),
		left,
		right,
	)
}

func (c *GoCompiler) compileLess(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt", "*value.BigInt", "value.Float", "*value.BigFloat":
		return c.compileLessCoercibleNumeric(narrowLeft, right, loc)
	case "value.String", "value.Char":
		return c.compileLessStringlike(narrowLeft, right, loc)
	case "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt",
		"value.Float64", "value.Float32":
		return c.compileLessStrictNumeric(narrowLeft, right)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.Bool(value.LessThanInts(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				types.Bool{},
				value.FetchGoType("value.Bool"),
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.LessThanInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.ToBool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit(
				"_, err = value.LessThan(%s, %s)\n",
				c.convertValueToWiderType(left).fetchValue(),
				c.convertValueToWiderType(right).fetchValue(),
			)
			c.emitErrorPropagation()

			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.LessThan(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.Bool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpLessThan)",
		"<",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLessStringlike(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanString(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanChar(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).LessThan(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileLessCoercibleNumeric(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanSmallInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanBigInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanBigFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanInt(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).LessThan(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileLessStrictNumeric(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s) < (%s))", left.value, c.convertValueToNarrowerType(right).value),
		types.Bool{},
		value.FetchGoType("bool"),
		left,
		right,
	)
}

func (c *GoCompiler) compileLessEqual(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt", "*value.BigInt", "value.Float", "*value.BigFloat":
		return c.compileLessEqualCoercibleNumeric(narrowLeft, right, loc)
	case "value.String", "value.Char":
		return c.compileLessEqualStringlike(narrowLeft, right, loc)
	case "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt",
		"value.Float64", "value.Float32":
		return c.compileLessEqualStrictNumeric(narrowLeft, right)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.Bool(value.LessThanEqualInts(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				types.Bool{},
				value.FetchGoType("value.Bool"),
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.LessThanEqualInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.ToBool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit(
				"_, err = value.LessThanEqual(%s, %s)\n",
				c.convertValueToWiderType(left).fetchValue(),
				c.convertValueToWiderType(right).fetchValue(),
			)
			c.emitErrorPropagation()

			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.LessThanEqual(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocals(
			fmt.Sprintf("value.Bool(%s)", tmp.name),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			tmp,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpLessThanEqual)",
		"<=",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLessEqualStringlike(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualString(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualChar(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).LessThanEqual(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileLessEqualCoercibleNumeric(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualSmallInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualBigInt(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualBigFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LessThanEqualInt(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("bool"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).LessThanEqual(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocals(
		fmt.Sprintf("value.Bool(%s)", tmp.name),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		tmp,
	)
}

func (c *GoCompiler) compileLessEqualStrictNumeric(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s) <= (%s))", left.value, c.convertValueToNarrowerType(right).value),
		types.Bool{},
		value.FetchGoType("bool"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompare(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt", "*value.BigInt", "value.Float", "*value.BigFloat":
		return c.compileCompareCoercibleNumeric(narrowLeft, right, loc)
	case "value.String", "value.Char":
		return c.compileCompareStringlike(narrowLeft, right, loc)
	case "value.Int64":
		return c.compileCompareInt64(narrowLeft, right)
	case "value.Int32":
		return c.compileCompareInt32(narrowLeft, right)
	case "value.Int16":
		return c.compileCompareInt16(narrowLeft, right)
	case "value.Int8":
		return c.compileCompareInt8(narrowLeft, right)
	case "value.UInt64":
		return c.compileCompareUInt64(narrowLeft, right)
	case "value.UInt32":
		return c.compileCompareUInt32(narrowLeft, right)
	case "value.UInt16":
		return c.compileCompareUInt16(narrowLeft, right)
	case "value.UInt8":
		return c.compileCompareUInt8(narrowLeft, right)
	case "value.UInt":
		return c.compileCompareUInt(narrowLeft, right)
	case "value.Float64":
		return c.compileCompareFloat64(narrowLeft, right)
	case "value.Float32":
		return c.compileCompareFloat32(narrowLeft, right)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.CompareInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				c.checker.Std(symbol.C_Int),
				value.FetchGoType("value.SmallInt"),
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.CompareInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.CompareVal(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpSpaceship)",
		"<=>",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileCompareStringlike(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).CompareString(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("value.SmallInt"),
			left,
			narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).CompareChar(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("value.SmallInt"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit(
		"%s, err = value.CompareVal(%s, %s)\n",
		tmp.name,
		c.convertValueToWiderType(left).fetchValue(),
		c.convertValueToWiderType(right).fetchValue(),
	)
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		c.checker.Std(symbol.C_Int),
		false,
	)
}

func (c *GoCompiler) compileCompareCoercibleNumeric(left, right *goValue, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).CompareSmallInt(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("value.SmallInt"),
			left,
			narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).CompareBigInt(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_Int),
			value.FetchGoType("value.SmallInt"),
			left,
			narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).CompareFloat(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_Int),
			goValueType,
			left,
			narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).CompareBigFloat(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_Int),
			goValueType,
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit(
		"%s, err = (%s).CompareVal(%s)\n",
		tmp.name,
		c.convertValueToNarrowerType(left).fetchValue(),
		c.convertValueToWiderType(right).fetchValue(),
	)
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		c.checker.Std(symbol.C_Int),
		false,
	)
}

func (c *GoCompiler) compileCompareInt64(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareInt64(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareInt32(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareInt32(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareInt16(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareInt16(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareInt8(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareInt8(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareUInt64(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareUInt64(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareUInt32(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareUInt32(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareUInt16(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareUInt16(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareUInt8(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareUInt8(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareUInt(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareUInt(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		value.FetchGoType("value.SmallInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareFloat64(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareFloat64(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		goValueType,
		left,
		right,
	)
}

func (c *GoCompiler) compileCompareFloat32(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).CompareFloat32(%s)", left.value, c.convertValueToNarrowerType(right).value),
		c.checker.Std(symbol.C_Int),
		goValueType,
		left,
		right,
	)
}

func (c *GoCompiler) compileDivide(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileDivideSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileDivideBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileDivideInt64(narrowLeft, right, loc)
	case "value.Int32":
		return c.compileDivideInt32(narrowLeft, right, loc)
	case "value.Int16":
		return c.compileDivideInt16(narrowLeft, right, loc)
	case "value.Int8":
		return c.compileDivideInt8(narrowLeft, right, loc)
	case "value.UInt64":
		return c.compileDivideUInt64(narrowLeft, right, loc)
	case "value.UInt32":
		return c.compileDivideUInt32(narrowLeft, right, loc)
	case "value.UInt16":
		return c.compileDivideUInt16(narrowLeft, right, loc)
	case "value.UInt8":
		return c.compileDivideUInt8(narrowLeft, right, loc)
	case "value.UInt":
		return c.compileDivideUInt(narrowLeft, right, loc)
	case "value.Float":
		return c.compileDivideFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileDivideBigFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Float64":
		return c.compileDivideFloat64(narrowLeft, right)
	case "value.Float32":
		return c.compileDivideFloat32(narrowLeft, right)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			tmp := c.defineTmpGoLocal(goValueType)
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("%s, err = value.DivideInts(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
			c.emitErrorPropagation()

			return newGoValueWithLocal(
				tmp,
				typ,
				false,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.DivideInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinDividable)) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("_, err = value.DivideVal(%s, %s)\n", c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
			c.emitErrorPropagation()
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.DivideVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpDivide)",
		"/",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileDivideBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).DivideSmallInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "*value.BigInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).DivideBigInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("_, err = (%s).DivideInt(%s)\n", left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
			c.emitErrorPropagation()
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).DivideInt(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if valueIsIgnored {
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("_, err = (%s).DivideVal(%s)\n", left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileDivideSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).DivideSmallInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "*value.BigInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).DivideBigInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		if valueIsIgnored {
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("_, err = (%s).DivideInt(%s)\n", left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
			c.emitErrorPropagation()
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).DivideInt(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if valueIsIgnored {
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("_, err = (%s).DivideVal(%s)\n", left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileDivideFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	}

	if valueIsIgnored {
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("_, err = (%s).DivideVal(%s)\n", left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileDivideBigFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideBigFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).DivideInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if valueIsIgnored {
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("_, err = (%s).DivideVal(%s)\n", left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileDivideFloat64(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) / (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Float64"),
		left,
		right,
	)
}

func (c *GoCompiler) compileDivideFloat32(left, right *goValue) *goValue {
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) / (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Float32"),
		left,
		right,
	)
}

func (c *GoCompiler) compileDivideInt64(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideInt64(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideInt32(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideInt32(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideInt16(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideInt16(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideInt8(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideInt8(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideUInt64(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideUInt64(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideUInt32(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideUInt32(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideUInt16(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideUInt16(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideUInt8(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideUInt8(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileDivideUInt(left, right *goValue, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).DivideUInt(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileExponentiate(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileExponentiateSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileExponentiateBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileExponentiateInt64(narrowLeft, right)
	case "value.Int32":
		return c.compileExponentiateInt32(narrowLeft, right)
	case "value.Int16":
		return c.compileExponentiateInt16(narrowLeft, right)
	case "value.Int8":
		return c.compileExponentiateInt8(narrowLeft, right)
	case "value.UInt64":
		return c.compileExponentiateUInt64(narrowLeft, right)
	case "value.UInt32":
		return c.compileExponentiateUInt32(narrowLeft, right)
	case "value.UInt16":
		return c.compileExponentiateUInt16(narrowLeft, right)
	case "value.UInt8":
		return c.compileExponentiateUInt8(narrowLeft, right)
	case "value.UInt":
		return c.compileExponentiateUInt(narrowLeft, right)
	case "value.Float":
		return c.compileExponentiateFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Float64":
		return c.compileExponentiateFloat64(narrowLeft, right)
	case "value.Float32":
		return c.compileExponentiateFloat32(narrowLeft, right)
	case "*value.BigFloat":
		return c.compileExponentiateBigFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.ExponentiateInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.ExponentiateInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinMultipliable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit(
			"%s, err = value.ExponentiateVal(%s, %s)\n",
			tmp.name,
			c.convertValueToWiderType(left).fetchValue(),
			c.convertValueToWiderType(right).fetchValue(),
		)
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpExponentiate)",
		"**",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileExponentiateBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ExponentiateVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileExponentiateSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			goValueType,
			left, right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ExponentiateVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileExponentiateFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ExponentiateVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileExponentiateBigFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateBigFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ExponentiateInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ExponentiateVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileExponentiateFloat64(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateFloat64(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Float64"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateFloat32(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateFloat32(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Float32"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateInt64(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateInt64(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int64"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateInt32(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateInt32(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int32"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateInt16(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateInt16(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int16"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateInt8(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateInt8(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int8"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateUInt64(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateUInt64(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt64"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateUInt32(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateUInt32(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt32"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateUInt16(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateUInt16(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt16"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateUInt8(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateUInt8(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt8"),
		left,
		right,
	)
}

func (c *GoCompiler) compileExponentiateUInt(left, right *goValue) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ExponentiateUInt(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt"),
		left,
		right,
	)
}

func (c *GoCompiler) compileBitwiseAnd(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileBitwiseAndSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileBitwiseAndBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s) & (%s)", narrowLeft.value, c.convertValueToNarrowerType(right).value),
			typ,
			narrowLeft.goType,
			left,
			right,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.BitwiseAndInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseAndInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinInt)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseAndVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpAnd)",
		"&",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileBitwiseAndSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseAndVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseAndBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseAndVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseAndNot(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileBitwiseAndNotSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileBitwiseAndNotBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s) &^ (%s)", narrowLeft.value, c.convertValueToNarrowerType(right).value),
			typ,
			narrowLeft.goType,
			left,
			right,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.BitwiseAndNotInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseAndNotInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinInt)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseAndNotVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpAndNot)",
		"&~",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileBitwiseAndNotSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndNotSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndNotBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndNotInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseAndNotVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseAndNotBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndNotSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndNotBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseAndNotInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseAndNotVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseOr(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileBitwiseOrSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileBitwiseOrBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s) | (%s)", narrowLeft.value, c.convertValueToNarrowerType(right).value),
			typ,
			narrowLeft.goType,
			left,
			right,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.BitwiseOrInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseOrInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinInt)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseOrVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpOr)",
		"|",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileBitwiseOrSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseOrSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseOrBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseOrInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseOrVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseOrBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseOrSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseOrBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseOrInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseOrVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseXor(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileBitwiseXorSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileBitwiseXorBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s) ^ (%s)", narrowLeft.value, c.convertValueToNarrowerType(right).value),
			typ,
			narrowLeft.goType,
			left,
			right,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.BitwiseXorInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseXorInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinInt)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.BitwiseXorVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpXor)",
		"^",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileBitwiseXorSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseXorSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseXorBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseXorInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseXorVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileBitwiseXorBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseXorSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseXorBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).BitwiseXorInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).BitwiseXorVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshift(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileLeftBitshiftSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileLeftBitshiftBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileLeftBitshiftInt64(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int32":
		return c.compileLeftBitshiftInt32(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int16":
		return c.compileLeftBitshiftInt16(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int8":
		return c.compileLeftBitshiftInt8(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt64":
		return c.compileLeftBitshiftUInt64(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt32":
		return c.compileLeftBitshiftUInt32(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt16":
		return c.compileLeftBitshiftUInt16(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt8":
		return c.compileLeftBitshiftUInt8(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt":
		return c.compileLeftBitshiftUInt(narrowLeft, right, typ, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.LeftBitshiftInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.LeftBitshiftInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinLogicBitshiftable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.LeftBitshiftVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpLeftBitshift)",
		"<<",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLogicalLeftBitshift(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.Int64":
		return c.compileLeftBitshiftInt64(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int32":
		return c.compileLeftBitshiftInt32(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int16":
		return c.compileLeftBitshiftInt16(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int8":
		return c.compileLeftBitshiftInt8(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt64":
		return c.compileLeftBitshiftUInt64(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt32":
		return c.compileLeftBitshiftUInt32(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt16":
		return c.compileLeftBitshiftUInt16(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt8":
		return c.compileLeftBitshiftUInt8(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.UInt":
		return c.compileLeftBitshiftUInt(narrowLeft, right, typ, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinLogicBitshiftable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.LogicalLeftBitshiftVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpLogicalLeftBitshift)",
		"<<<",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileRightBitshift(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileRightBitshiftSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileRightBitshiftBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileRightBitshiftInt64(narrowLeft, right, typ, loc)
	case "value.Int32":
		return c.compileRightBitshiftInt32(narrowLeft, right, typ, loc)
	case "value.Int16":
		return c.compileRightBitshiftInt16(narrowLeft, right, typ, loc)
	case "value.Int8":
		return c.compileRightBitshiftInt8(narrowLeft, right, typ, loc)
	case "value.UInt64":
		return c.compileRightBitshiftUInt64(narrowLeft, right, typ, loc)
	case "value.UInt32":
		return c.compileRightBitshiftUInt32(narrowLeft, right, typ, loc)
	case "value.UInt16":
		return c.compileRightBitshiftUInt16(narrowLeft, right, typ, loc)
	case "value.UInt8":
		return c.compileRightBitshiftUInt8(narrowLeft, right, typ, loc)
	case "value.UInt":
		return c.compileRightBitshiftUInt(narrowLeft, right, typ, loc)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.RightBitshiftInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.RightBitshiftInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinLogicBitshiftable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.RightBitshiftVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpRightBitshift)",
		">>",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLogicalRightBitshift(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.Int64":
		return c.compileLogicalRightBitshiftInt64(narrowLeft, right, typ, loc)
	case "value.Int32":
		return c.compileLogicalRightBitshiftInt32(narrowLeft, right, typ, loc)
	case "value.Int16":
		return c.compileLogicalRightBitshiftInt16(narrowLeft, right, typ, loc)
	case "value.Int8":
		return c.compileLogicalRightBitshiftInt8(narrowLeft, right, typ, loc)
	case "value.UInt64":
		return c.compileRightBitshiftUInt64(narrowLeft, right, typ, loc)
	case "value.UInt32":
		return c.compileRightBitshiftUInt32(narrowLeft, right, typ, loc)
	case "value.UInt16":
		return c.compileRightBitshiftUInt16(narrowLeft, right, typ, loc)
	case "value.UInt8":
		return c.compileRightBitshiftUInt8(narrowLeft, right, typ, loc)
	case "value.UInt":
		return c.compileRightBitshiftUInt(narrowLeft, right, typ, loc)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinLogicBitshiftable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.LogicalRightBitshiftVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpLogicalRightBitshift)",
		">>>",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLeftBitshiftSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).LeftBitshiftVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left,
			right,
		)
	case "value.UInt32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left,
			right,
		)
	case "value.UInt16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left,
			right,
		)
	case "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left,
			right,
		)
	case "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.SmallInt"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).RightBitshiftVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigInt"),
			left,
			right,
		)
	case "value.UInt32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigInt"),
			left,
			right,
		)
	case "value.UInt16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigInt"),
			left,
			right,
		)
	case "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigInt"),
			left,
			right,
		)
	case "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigInt"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).LeftBitshiftVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftInt64(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int64"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftInt32(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int32"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftInt16(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int16"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftInt8(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int8"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftUInt64(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt64"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftUInt32(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt32"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftUInt16(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt16"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftUInt8(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt8"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLeftBitshiftUInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).LeftBitshiftUInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLeftBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Int8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).RightBitshiftVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLogicalRightBitshiftInt64(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLogicalRightBitshift(%s, %s, value.LogicalRightShift64)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLogicalRightBitshiftInt32(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLogicalRightBitshift(%s, %s, value.LogicalRightShift32)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLogicalRightBitshiftInt16(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLogicalRightBitshift(%s, %s, value.LogicalRightShift16)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileLogicalRightBitshiftInt8(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntLogicalRightBitshift(%s, %s, value.LogicalRightShift8)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftInt64(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int64"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftInt32(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int32"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftInt16(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int16"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftInt8(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.Int8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Int8"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.Int8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftUInt64(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt64":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt64(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt64"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt64"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftUInt32(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt32":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt32(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt32"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt32"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftUInt16(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt16":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt16(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt16"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt16"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftUInt8(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt8":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt8(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt8"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt8"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileRightBitshiftUInt(left, right *goValue, typ types.Type, loc *position.Location) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).RightBitshiftUInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.UInt"),
			left,
			narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.UInt"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = value.StrictIntRightBitshift(%s, %s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiply(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileMultiplySmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileMultiplyBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileMultiplyInt64(narrowLeft, right, valueIsIgnored)
	case "value.Int32":
		return c.compileMultiplyInt32(narrowLeft, right, valueIsIgnored)
	case "value.Int16":
		return c.compileMultiplyInt16(narrowLeft, right, valueIsIgnored)
	case "value.Int8":
		return c.compileMultiplyInt8(narrowLeft, right, valueIsIgnored)
	case "value.UInt64":
		return c.compileMultiplyUInt64(narrowLeft, right, valueIsIgnored)
	case "value.UInt32":
		return c.compileMultiplyUInt32(narrowLeft, right, valueIsIgnored)
	case "value.UInt16":
		return c.compileMultiplyUInt16(narrowLeft, right, valueIsIgnored)
	case "value.UInt8":
		return c.compileMultiplyUInt8(narrowLeft, right, valueIsIgnored)
	case "value.UInt":
		return c.compileMultiplyUInt(narrowLeft, right, valueIsIgnored)
	case "value.Float":
		return c.compileMultiplyFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileMultiplyBigFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Float64":
		return c.compileMultiplyFloat64(narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileMultiplyFloat32(narrowLeft, right, valueIsIgnored)
	case "value.String":
		return c.compileMultiplyString(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Char":
		return c.compileMultiplyChar(narrowLeft, right, typ, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.MultiplyInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.MultiplyInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinMultipliable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.MultiplyVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpMultiply)",
		"*",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileMultiplyBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplySmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).MultiplyVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiplySmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplySmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			goValueType,
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).MultiplyVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiplyFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplySmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).MultiplyVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiplyBigFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplySmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyBigFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).MultiplyInt(%s)", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left,
			right,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).MultiplyVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiplyString(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		tmp := c.defineTmpGoLocal(value.FetchGoType("value.String"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).RepeatSmallInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.String"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).Repeat(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiplyChar(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		tmp := c.defineTmpGoLocal(value.FetchGoType("value.String"))
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).RepeatSmallInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.String"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).Repeat(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileMultiplyFloat64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Float64"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyFloat32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Float32"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyInt64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Int64"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyInt32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Int32"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyInt16(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Int16"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyInt8(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.Int8"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyUInt64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.UInt64"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyUInt32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.UInt32"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyUInt16(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.UInt16"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyUInt8(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.UInt8"),
		left, right,
	)
}

func (c *GoCompiler) compileMultiplyUInt(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) * (%s)", left.value, c.convertValueToNarrowerType(right).value),
		left.elkType,
		value.FetchGoType("value.UInt"),
		left, right,
	)
}

func (c *GoCompiler) compileSubtract(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileSubtractSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileSubtractBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileSubtractInt64(narrowLeft, right, valueIsIgnored)
	case "value.Int32":
		return c.compileSubtractInt32(narrowLeft, right, valueIsIgnored)
	case "value.Int16":
		return c.compileSubtractInt16(narrowLeft, right, valueIsIgnored)
	case "value.Int8":
		return c.compileSubtractInt8(narrowLeft, right, valueIsIgnored)
	case "value.UInt64":
		return c.compileSubtractUInt64(narrowLeft, right, valueIsIgnored)
	case "value.UInt32":
		return c.compileSubtractUInt32(narrowLeft, right, valueIsIgnored)
	case "value.UInt16":
		return c.compileSubtractUInt16(narrowLeft, right, valueIsIgnored)
	case "value.UInt8":
		return c.compileSubtractUInt8(narrowLeft, right, valueIsIgnored)
	case "value.UInt":
		return c.compileSubtractUInt(narrowLeft, right, valueIsIgnored)
	case "value.Float":
		return c.compileSubtractFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Float64":
		return c.compileSubtractFloat64(narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileSubtractFloat32(narrowLeft, right, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileSubtractBigFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.SubtractInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.SubtractInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinSubtractable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.SubtractVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpSubtract)",
		"-",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileSubtractBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		rightVal := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractInt(%s)", left.value, rightVal.value),
			left.elkType,
			goValueType,
			left, rightVal,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).SubtractVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileSubtractSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		rightVal := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractInt(%s)", left.value, rightVal.value),
			left.elkType,
			goValueType,
			left, rightVal,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).SubtractVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileSubtractFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		rightVal := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractInt(%s)", left.value, rightVal.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, rightVal,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).SubtractVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileSubtractBigFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractBigFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		rightVal := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).SubtractInt(%s)", left.value, rightVal.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, rightVal,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).SubtractVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileSubtractFloat64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Float64"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractFloat32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Float32"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractInt64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int64"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractInt32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int32"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractInt16(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int16"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractInt8(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Int8"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractUInt64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt64"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractUInt32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt32"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractUInt16(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt16"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractUInt8(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt8"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileSubtractUInt(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s) - (%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.UInt"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileIncrement(val *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowVal := c.convertValueToNarrowerType(val)
	switch narrowVal.goType.Name {
	case "value.SmallInt", "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).Increment()", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	case "value.Char", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s) + 1", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	}

	if c.checker.IsSubtype(narrowVal.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		return newGoValueWithDependencies(
			fmt.Sprintf("value.IncrementInt(%s)", c.convertValueToWiderType(val).value),
			val.elkType,
			goValueType,
			val,
		)
	}

	if c.checker.IsSubtype(val.elkType, c.checker.Std(symbol.S_BuiltinIncrementable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		return newGoValueWithDependencies(
			fmt.Sprintf("value.IncrementVal(%s)", c.convertValueToWiderType(val).value),
			val.elkType,
			goValueType,
			val,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		typ,
		"value.S(symbol.OpIncrement)",
		"++",
		[]*goValue{
			val,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileDecrement(val *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowVal := c.convertValueToNarrowerType(val)
	switch narrowVal.goType.Name {
	case "value.SmallInt", "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).Decrement()", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	case "value.Char", "value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8", "value.UInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s) - 1", narrowVal.value),
			val.elkType,
			narrowVal.goType,
			val,
		)
	}

	if c.checker.IsSubtype(narrowVal.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		return newGoValueWithDependencies(
			fmt.Sprintf("value.DecrementInt(%s)", c.convertValueToWiderType(val).value),
			val.elkType,
			goValueType,
			val,
		)
	}

	if c.checker.IsSubtype(val.elkType, c.checker.Std(symbol.S_BuiltinIncrementable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		return newGoValueWithDependencies(
			fmt.Sprintf("value.DecrementVal(%s)", c.convertValueToWiderType(val).value),
			val.elkType,
			goValueType,
			val,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		val.elkType,
		typ,
		"value.S(symbol.OpDecrement)",
		"--",
		[]*goValue{
			val,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileLaxEqual(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileLaxEqualSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileLaxEqualBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileLaxEqualStrictSignedInt("value.Int64", narrowLeft, right, valueIsIgnored)
	case "value.Int32":
		return c.compileLaxEqualStrictSignedInt("value.Int32", narrowLeft, right, valueIsIgnored)
	case "value.Int16":
		return c.compileLaxEqualStrictSignedInt("value.Int16", narrowLeft, right, valueIsIgnored)
	case "value.Int8":
		return c.compileLaxEqualStrictSignedInt("value.Int8", narrowLeft, right, valueIsIgnored)
	case "value.UInt64":
		return c.compileLaxEqualStrictUnsignedInt("value.UInt64", narrowLeft, right, valueIsIgnored)
	case "value.UInt32":
		return c.compileLaxEqualStrictUnsignedInt("value.UInt32", narrowLeft, right, valueIsIgnored)
	case "value.UInt16":
		return c.compileLaxEqualStrictUnsignedInt("value.UInt16", narrowLeft, right, valueIsIgnored)
	case "value.UInt8":
		return c.compileLaxEqualStrictUnsignedInt("value.UInt8", narrowLeft, right, valueIsIgnored)
	case "value.UInt":
		return c.compileLaxEqualStrictUnsignedInt("value.UInt", narrowLeft, right, valueIsIgnored)
	case "value.Float":
		return c.compileLaxEqualPrimitive("value.Float", narrowLeft, right, valueIsIgnored)
	case "value.Float64":
		return c.compileLaxEqualStrictFloat("value.Float64", narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileLaxEqualStrictFloat("value.Float32", narrowLeft, right, valueIsIgnored)
	case "value.String":
		return c.compileLaxEqualPrimitive("value.String", narrowLeft, right, valueIsIgnored)
	case "value.Char":
		return c.compileLaxEqualPrimitive("value.Char", narrowLeft, right, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileLaxEqualBigFloat(narrowLeft, right, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.Bool(value.EqualInts(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				types.Bool{},
				value.FetchGoType("value.Bool"),
				left, right,
			)
		}
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinEquatable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool(value.LaxEqual(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpLaxEqual)",
		"=~",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileStrictEqual(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileEqualSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileEqualBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileEqualPrimitive("value.Int64", narrowLeft, right, valueIsIgnored)
	case "value.Int32":
		return c.compileEqualPrimitive("value.Int32", narrowLeft, right, valueIsIgnored)
	case "value.Int16":
		return c.compileEqualPrimitive("value.Int16", narrowLeft, right, valueIsIgnored)
	case "value.Int8":
		return c.compileEqualPrimitive("value.Int8", narrowLeft, right, valueIsIgnored)
	case "value.UInt64":
		return c.compileEqualPrimitive("value.UInt64", narrowLeft, right, valueIsIgnored)
	case "value.UInt32":
		return c.compileEqualPrimitive("value.UInt32", narrowLeft, right, valueIsIgnored)
	case "value.UInt16":
		return c.compileEqualPrimitive("value.UInt16", narrowLeft, right, valueIsIgnored)
	case "value.UInt8":
		return c.compileEqualPrimitive("value.UInt8", narrowLeft, right, valueIsIgnored)
	case "value.UInt":
		return c.compileEqualPrimitive("value.UInt", narrowLeft, right, valueIsIgnored)
	case "value.Float":
		return c.compileEqualPrimitive("value.Float", narrowLeft, right, valueIsIgnored)
	case "value.Float64":
		return c.compileEqualPrimitive("value.Float64", narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileEqualPrimitive("value.Float32", narrowLeft, right, valueIsIgnored)
	case "value.String":
		return c.compileEqualPrimitive("value.String", narrowLeft, right, valueIsIgnored)
	case "value.Char":
		return c.compileEqualPrimitive("value.Char", narrowLeft, right, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileEqualBigFloat(narrowLeft, right, valueIsIgnored)
	}

	return newGoValueWithDependencies(
		fmt.Sprintf(
			"value.Bool(value.StrictEqual(%s, %s))",
			c.convertValueToWiderType(left).value,
			c.convertValueToWiderType(right).value,
		),
		types.Bool{},
		value.FetchGoType("value.Bool"),
		left, right,
	)
}

func (c *GoCompiler) compileNegate(val *goValue) *goValue {
	narrowVal := c.convertValueToNarrowerType(val)

	switch narrowVal.goType.Name {
	case "value.Bool":
		return val.newGoValue(
			fmt.Sprintf("!(%s)", narrowVal.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
		)
	case "bool":
		return val.newGoValue(
			fmt.Sprintf("!value.Bool(%s)", narrowVal.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
		)
	default:
		return val.newGoValue(
			fmt.Sprintf("value.ToNotBool(%s)", c.convertValueToWiderType(val).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
		)
	}
}

func (c *GoCompiler) compileGetClass(val *goValue) *goValue {
	return val.newGoValue(
		fmt.Sprintf("(%s).Class()", val.value),
		c.checker.Std(symbol.C_Class),
		value.FetchGoType("*value.Class"),
	)
}

func (c *GoCompiler) compileEqual(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileEqualSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileEqualBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileEqualPrimitive("value.Int64", narrowLeft, right, valueIsIgnored)
	case "value.Int32":
		return c.compileEqualPrimitive("value.Int32", narrowLeft, right, valueIsIgnored)
	case "value.Int16":
		return c.compileEqualPrimitive("value.Int16", narrowLeft, right, valueIsIgnored)
	case "value.Int8":
		return c.compileEqualPrimitive("value.Int8", narrowLeft, right, valueIsIgnored)
	case "value.UInt64":
		return c.compileEqualPrimitive("value.UInt64", narrowLeft, right, valueIsIgnored)
	case "value.UInt32":
		return c.compileEqualPrimitive("value.UInt32", narrowLeft, right, valueIsIgnored)
	case "value.UInt16":
		return c.compileEqualPrimitive("value.UInt16", narrowLeft, right, valueIsIgnored)
	case "value.UInt8":
		return c.compileEqualPrimitive("value.UInt8", narrowLeft, right, valueIsIgnored)
	case "value.UInt":
		return c.compileEqualPrimitive("value.UInt", narrowLeft, right, valueIsIgnored)
	case "value.Float":
		return c.compileEqualPrimitive("value.Float", narrowLeft, right, valueIsIgnored)
	case "value.Float64":
		return c.compileEqualPrimitive("value.Float64", narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileEqualPrimitive("value.Float32", narrowLeft, right, valueIsIgnored)
	case "value.String":
		return c.compileEqualPrimitive("value.String", narrowLeft, right, valueIsIgnored)
	case "value.Char":
		return c.compileEqualPrimitive("value.Char", narrowLeft, right, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileEqualBigFloat(narrowLeft, right, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.Bool(value.EqualInts(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				types.Bool{},
				value.FetchGoType("value.Bool"),
				left, right,
			)
		}

		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool(value.EqualInt(%s, %s))", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinEquatable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.Bool(value.Equal(%s, %s))",
				c.convertValueToWiderType(left).value,
				c.convertValueToWiderType(right).value,
			),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpEqual)",
		"==",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileEqualBigFloat(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualBigFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).Equal(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileLaxEqualBigFloat(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualBigFloat(%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LaxEqual(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileEqualBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualSmallInt(%s))", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualBigInt(%s))", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualInt(%s))", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s).Equal(%s))", left.value, c.convertValueToWiderType(right).value),
		typ,
		value.FetchGoType("value.Bool"),
		left, right,
	)
}

func (c *GoCompiler) compileLaxEqualBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualSmallInt(%s))", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualBigInt(%s))", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualInt(%s))", left.value, c.convertValueToWiderType(right).value),
			left.elkType,
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s).LaxEqual(%s))", left.value, c.convertValueToWiderType(right).value),
		typ,
		value.FetchGoType("value.Bool"),
		left, right,
	)
}

func (c *GoCompiler) compileEqualSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualSmallInt(%s))", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualBigInt(%s))", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualInt(%s))", left.value, c.convertValueToWiderType(right).value),
			typ,
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s).Equal(%s))", left.value, c.convertValueToWiderType(right).value),
		typ,
		value.FetchGoType("value.Bool"),
		left, right,
	)
}

func (c *GoCompiler) compileEqualPrimitive(typeName string, left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case typeName:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s) == (%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).Equal(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileLaxEqualSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualSmallInt(%s))", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualBigInt(%s))", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).EqualInt(%s))", left.value, c.convertValueToWiderType(right).value),
			typ,
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}

	return newGoValueWithDependencies(
		fmt.Sprintf("value.Bool((%s).LaxEqual(%s))", left.value, c.convertValueToWiderType(right).value),
		typ,
		value.FetchGoType("value.Bool"),
		left, right,
	)
}

func (c *GoCompiler) compileLaxEqualPrimitive(typeName string, left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case typeName:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s) == (%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s).LaxEqual(%s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileLaxEqualStrictSignedInt(typeName string, left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case typeName:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s) == (%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool(value.StrictSignedIntLaxEqual(%s, %s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileLaxEqualStrictUnsignedInt(typeName string, left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case typeName:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s) == (%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool(value.StrictUnsignedIntLaxEqual(%s, %s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileLaxEqualStrictFloat(typeName string, left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case typeName:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool((%s) == (%s))", left.value, narrowRight.value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, narrowRight,
		)
	default:
		return newGoValueWithDependencies(
			fmt.Sprintf("value.Bool(value.StrictFloatLaxEqual(%s, %s))", left.value, c.convertValueToWiderType(right).value),
			types.Bool{},
			value.FetchGoType("value.Bool"),
			left, right,
		)
	}
}

func (c *GoCompiler) compileModulo(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileModuloSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileModuloBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileModuloInt64(narrowLeft, right, loc, valueIsIgnored)
	case "value.Int32":
		return c.compileModuloInt32(narrowLeft, right, loc, valueIsIgnored)
	case "value.Int16":
		return c.compileModuloInt16(narrowLeft, right, loc, valueIsIgnored)
	case "value.Int8":
		return c.compileModuloInt8(narrowLeft, right, loc, valueIsIgnored)
	case "value.UInt":
		return c.compileModuloUInt(narrowLeft, right, loc, valueIsIgnored)
	case "value.UInt64":
		return c.compileModuloUInt64(narrowLeft, right, loc, valueIsIgnored)
	case "value.UInt32":
		return c.compileModuloUInt32(narrowLeft, right, loc, valueIsIgnored)
	case "value.UInt16":
		return c.compileModuloUInt16(narrowLeft, right, loc, valueIsIgnored)
	case "value.UInt8":
		return c.compileModuloUInt8(narrowLeft, right, loc, valueIsIgnored)
	case "value.Float":
		return c.compileModuloFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Float64":
		return c.compileModuloFloat64(narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileModuloFloat32(narrowLeft, right, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileModuloBigFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			tmp := c.defineTmpGoLocal(goValueType)
			c.registerUnoptimisableErr()
			c.emitSetCallFrameLineNumber(loc)
			c.emit("%s, err = value.ModuloInts(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
			c.emitErrorPropagation()

			return newGoValueWithLocal(
				tmp,
				typ,
				false,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.ModuloInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinNumeric)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.ModuloVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpModulo)",
		"%",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileModuloFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloSmallInt(%s)", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloBigInt(%s)", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloFloat(%s)", left.value, narrowRight.value),
			typ,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloBigFloat(%s)", left.value, narrowRight.value),
			typ,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		valRight := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloInt(%s)", left.value, valRight.value),
			typ,
			value.FetchGoType("value.Float"),
			left, valRight,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileModuloBigFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloBigFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		valRight := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloInt(%s)", left.value, valRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, valRight,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileModuloSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).ModuloSmallInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "*value.BigInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).ModuloBigInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		valRight := c.convertValueToWiderType(right)
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).ModuloInt(%s)\n", tmp.name, left.fetchValue(), valRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	valRight := c.convertValueToWiderType(right)
	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloVal(%s)\n", tmp.name, left.fetchValue(), valRight.fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileModuloBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).ModuloSmallInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).ModuloBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigInt":
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).ModuloBigInt(%s)\n", tmp.name, left.fetchValue(), narrowRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		valRight := c.convertValueToWiderType(right)
		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = (%s).ModuloInt(%s)\n", tmp.name, left.fetchValue(), valRight.fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	valRight := c.convertValueToWiderType(right)
	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloVal(%s)\n", tmp.name, left.fetchValue(), valRight.fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileModuloInt64(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloInt64(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloInt32(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloInt32(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloInt16(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloInt16(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloInt8(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloInt8(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloUInt64(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloUInt64(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloUInt(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloUInt(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloUInt32(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloUInt32(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloUInt16(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloUInt16(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloUInt8(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	tmp := c.defineTmpGoLocal(left.goType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).ModuloUInt8(%s)\n", tmp.name, left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileModuloFloat64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ModuloFloat64(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Float64"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileModuloFloat32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValueWithDependencies(
		fmt.Sprintf("(%s).ModuloFloat32(%s)", left.value, narrowRight.value),
		left.elkType,
		value.FetchGoType("value.Float32"),
		left, narrowRight,
	)
}

func (c *GoCompiler) compileAdd(left *goValue, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	narrowLeft := c.convertValueToNarrowerType(left)

	switch narrowLeft.goType.Name {
	case "value.SmallInt":
		return c.compileAddSmallInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "*value.BigInt":
		return c.compileAddBigInt(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Int64":
		return c.compileAddInt64(narrowLeft, right, valueIsIgnored)
	case "value.Int32":
		return c.compileAddInt32(narrowLeft, right, valueIsIgnored)
	case "value.Int16":
		return c.compileAddInt16(narrowLeft, right, valueIsIgnored)
	case "value.Int8":
		return c.compileAddInt8(narrowLeft, right, valueIsIgnored)
	case "value.UInt64":
		return c.compileAddUInt64(narrowLeft, right, valueIsIgnored)
	case "value.UInt32":
		return c.compileAddUInt32(narrowLeft, right, valueIsIgnored)
	case "value.UInt16":
		return c.compileAddUInt16(narrowLeft, right, valueIsIgnored)
	case "value.UInt8":
		return c.compileAddUInt8(narrowLeft, right, valueIsIgnored)
	case "value.UInt":
		return c.compileAddUInt(narrowLeft, right, valueIsIgnored)
	case "value.Float":
		return c.compileAddFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.Float64":
		return c.compileAddFloat64(narrowLeft, right, valueIsIgnored)
	case "value.Float32":
		return c.compileAddFloat32(narrowLeft, right, valueIsIgnored)
	case "*value.BigFloat":
		return c.compileAddBigFloat(narrowLeft, right, typ, loc, valueIsIgnored)
	case "value.String":
		return c.compileAddString(narrowLeft, right, loc, valueIsIgnored)
	case "value.Char":
		return c.compileAddChar(narrowLeft, right, loc, valueIsIgnored)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.C_Int)) {
		if valueIsIgnored {
			return nilGoValue
		}

		if c.checker.IsSubtype(right.elkType, c.checker.Std(symbol.C_Int)) {
			return newGoValueWithDependencies(
				fmt.Sprintf("value.AddInts(%s, %s)", c.convertValueToWiderType(left).value, c.convertValueToWiderType(right).value),
				left.elkType,
				goValueType,
				left, right,
			)
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.AddInt(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	if c.checker.IsSubtype(left.elkType, c.checker.Std(symbol.S_BuiltinAddable)) {
		if valueIsIgnored {
			return nilGoValue
		}

		tmp := c.defineTmpGoLocal(goValueType)
		c.registerUnoptimisableErr()
		c.emitSetCallFrameLineNumber(loc)
		c.emit("%s, err = value.AddVal(%s, %s)\n", tmp.name, c.convertValueToWiderType(left).fetchValue(), c.convertValueToWiderType(right).fetchValue())
		c.emitErrorPropagation()

		return newGoValueWithLocal(
			tmp,
			typ,
			false,
		)
	}

	return c.compileMethodCallWithLiteralArgValuesAndName(
		left.elkType,
		typ,
		"value.S(symbol.OpAdd)",
		"+",
		[]*goValue{
			left,
			right,
		},
		loc,
		valueIsIgnored,
	)
}

func (c *GoCompiler) compileAddBigInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).AddVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileAddSmallInt(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			goValueType,
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddInt(%s)", left.value, converted.value),
			left.elkType,
			goValueType,
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).AddVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileAddFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("value.Float"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigFloat(%s)", left.value, narrowRight.value),
			narrowRight.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddInt(%s)", left.value, converted.value),
			left.elkType,
			value.FetchGoType("value.Float"),
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).AddVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileAddBigFloat(left, right *goValue, typ types.Type, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.SmallInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddSmallInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigInt":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigInt(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "value.Float":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	case "*value.BigFloat":
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddBigFloat(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, narrowRight,
		)
	}

	if c.checker.IsSubtype(right.elkType, c.checker.StdInt()) {
		converted := c.convertValueToWiderType(right)
		return newGoValueWithDependencies(
			fmt.Sprintf("(%s).AddInt(%s)", left.value, converted.value),
			left.elkType,
			value.FetchGoType("*value.BigFloat"),
			left, converted,
		)
	}

	tmp := c.defineTmpGoLocal(goValueType)
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = (%s).AddVal(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		typ,
		false,
	)
}

func (c *GoCompiler) compileAddString(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("%s.ConcatString(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.String"),
			left, narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("%s.ConcatChar(%s)", left.value, narrowRight.value),
			left.elkType,
			value.FetchGoType("value.String"),
			left, narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.String"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = %s.Concat(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		left.elkType,
		false,
	)
}

func (c *GoCompiler) compileAddChar(left, right *goValue, loc *position.Location, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	switch narrowRight.goType.Name {
	case "value.String":
		return newGoValueWithDependencies(
			fmt.Sprintf("%s.ConcatString(%s)", left.value, narrowRight.value),
			right.elkType,
			value.FetchGoType("value.String"),
			left, narrowRight,
		)
	case "value.Char":
		return newGoValueWithDependencies(
			fmt.Sprintf("%s.ConcatChar(%s)", left.value, narrowRight.value),
			c.checker.Std(symbol.C_String),
			value.FetchGoType("value.String"),
			left, narrowRight,
		)
	}

	tmp := c.defineTmpGoLocal(value.FetchGoType("value.String"))
	c.registerUnoptimisableErr()
	c.emitSetCallFrameLineNumber(loc)
	c.emit("%s, err = %s.Concat(%s)\n", tmp.name, left.fetchValue(), c.convertValueToWiderType(right).fetchValue())
	c.emitErrorPropagation()

	return newGoValueWithLocal(
		tmp,
		c.checker.Std(symbol.C_String),
		false,
	)
}

func (c *GoCompiler) compileAddFloat64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.Float64"),
	)
}

func (c *GoCompiler) compileAddFloat32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.Float32"),
	)
}

func (c *GoCompiler) compileAddInt64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), narrowRight.fetchValue()),
		left.elkType,
		value.FetchGoType("value.Int64"),
	)
}

func (c *GoCompiler) compileAddInt32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	narrowRight := c.convertValueToNarrowerType(right)
	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), narrowRight.fetchValue()),
		left.elkType,
		value.FetchGoType("value.Int32"),
	)
}

func (c *GoCompiler) compileAddInt16(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.Int16"),
	)
}

func (c *GoCompiler) compileAddInt8(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.Int8"),
	)
}

func (c *GoCompiler) compileAddUInt64(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.UInt64"),
	)
}

func (c *GoCompiler) compileAddUInt32(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.UInt32"),
	)
}

func (c *GoCompiler) compileAddUInt16(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.UInt16"),
	)
}

func (c *GoCompiler) compileAddUInt8(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.UInt8"),
	)
}

func (c *GoCompiler) compileAddUInt(left, right *goValue, valueIsIgnored bool) *goValue {
	if valueIsIgnored {
		return nilGoValue
	}

	return newGoValue(
		fmt.Sprintf("(%s) + (%s)", left.fetchValue(), c.convertValueToNarrowerType(right).fetchValue()),
		left.elkType,
		value.FetchGoType("value.UInt"),
	)
}

func (c *GoCompiler) resolve(node ast.ExpressionNode) *goValue {
	result := resolve(node, c.checker)
	if result.IsUndefined() {
		return nil
	}

	return c.valueToGoSource(result, c.typeOf(node), true)
}

func (c *GoCompiler) ivarIndicesToGoSource(ivars *ivar.IvarIndices) string {
	var buff strings.Builder

	buff.WriteString("value.IvarIndices{")
	for _, key := range symbol.SortKeys(*ivars) {
		val := ivars.GetIndex(key)
		fmt.Fprintf(&buff, "symbol.ToSymbol(%q): %d,", key.String(), val)
	}
	buff.WriteString("}")
	return buff.String()
}

func (c *GoCompiler) objectToGoSource(obj *value.Object) *goValue {
	class := obj.DirectClass()
	if class == nil {
		panic(fmt.Sprintf("cannot convert object to Go source: %s", obj.Inspect()))
	}

	classExpr := c.classExpr(class)
	ivars := obj.InstanceVariables()

	if len(*ivars) == 0 {
		return newGoValue(
			fmt.Sprintf("value.NewObject(value.ObjectWithClass(%s))", classExpr),
			types.Any{},
			value.FetchGoType("*value.Object"),
		)
	}

	var buff strings.Builder
	var dependencies []*goValue
	fmt.Fprintf(&buff, "value.NewObject(value.ObjectWithClass(%s), value.ObjectWithInstanceVariables([]value.Value{", classExpr)
	for i, ivar := range *ivars {
		ivarVal := c.valueToGoSource(ivar, types.Any{}, true)
		fmt.Fprintf(&buff, "%d: %s, ", i, ivarVal.value)
		dependencies = append(dependencies, ivarVal)
	}
	buff.WriteString("}))")

	return newGoValueWithDependencies(
		buff.String(),
		types.Any{},
		value.FetchGoType("*value.Object"),
		dependencies...,
	)
}

func (c *GoCompiler) classExpr(class *value.Class) string {
	if class.IsSingleton() {
		name := class.Name()
		if len(name) > 0 && name[0] == '&' {
			name = name[1:]
		}
		return fmt.Sprintf("value.GetSingletonClass(%s)", c.emitSymbol(name))
	}

	return fmt.Sprintf("value.GetClass(%s)", c.emitSymbol(class.Name()))
}

func (c *GoCompiler) valueToGoSource(val value.Value, typ types.Type, allowMutable bool) *goValue {
	if val.IsReference() {
		switch v := val.AsReference().(type) {
		case *vm.BytecodeFunction:
			source := c.bytecodeToGoSource(v)
			return newGoValue(
				source,
				types.Any{},
				value.FetchGoType("*vm.BytecodeFunction"),
			)
		case *value.IvarIndices:
			source := c.ivarIndicesToGoSource((*ivar.IvarIndices)(v))
			return newGoValue(
				source,
				types.Any{},
				value.FetchGoType("*value.IvarIndices"),
			)
		case *vm.CallSiteInfo:
			name := c.emitSymbol(v.Name.String())
			return newGoValue(
				fmt.Sprintf("vm.NewCallSiteInfo(%s, %d)", name, v.ArgumentCount),
				types.Any{},
				value.FetchGoType("*vm.CallSiteInfo"),
			)
		case *BytecodeBreakpointContext:
			return newGoValue(
				"value.Undefined",
				types.Any{},
				goValueType,
			)
		case *vm.Select:
			var buff bytes.Buffer

			buff.WriteString("vm.NewSelectVar(")
			for _, selectCase := range v.Cases {
				fmt.Fprintf(&buff, "vm.MakeSelectCase(%d), ", selectCase.Direction)
			}
			buff.WriteString(")")

			return newGoValue(
				buff.String(),
				types.Any{},
				value.FetchGoType("*vm.Select"),
			)
		case *value.Class:
			var buff bytes.Buffer
			if v.IsSingleton() {
				className := v.Name()[1:]
				classNameSym := c.emitSymbol(className)
				fmt.Fprintf(&buff, "value.GetSingletonClass(%s)", classNameSym)
			} else {
				className := v.Name()
				classNameSym := c.emitSymbol(className)
				fmt.Fprintf(&buff, "value.GetClass(%s)", classNameSym)
			}
			return newGoValue(
				buff.String(),
				types.Any{},
				value.FetchGoType("*value.Class"),
			)
		case value.Method:
			class := v.Namespace()
			classGoVal := c.valueToGoSource(class.ToValue(), types.Any{}, false)
			methodNameSym := c.emitSymbol(v.Name().String())

			return newGoValue(
				fmt.Sprintf("(%s).GetMethod(%s)", classGoVal.fetchValue(), methodNameSym),
				types.Any{},
				value.FetchGoType("value.Method"),
			)
		case *vm.NativeCallSiteInfo:
			methodGoVal := c.valueToGoSource(v.Method.ToValue(), types.Any{}, false)

			return newGoValue(
				fmt.Sprintf("vm.NewNativeCallSiteInfo(%s.(*vm.NativeMethod), %d)", methodGoVal.fetchValue(), v.ArgumentCount),
				types.Any{},
				value.FetchGoType("*vm.NativeCallSiteInfo"),
			)
		case *vm.BytecodeCallSiteInfo:
			methodGoVal := c.valueToGoSource(v.Method.ToValue(), types.Any{}, false)

			return newGoValue(
				fmt.Sprintf("vm.NewBytecodeCallSiteInfo(%s.(*vm.BytecodeFunction), %d, %t)", methodGoVal.fetchValue(), v.ArgumentCount, v.TailCall),
				types.Any{},
				value.FetchGoType("*vm.BytecodeCallSiteInfo"),
			)
		case value.ArrayList:
			if !allowMutable {
				return nil
			}
			return c.arrayListToGoSource(v, typ)
		case value.ArrayTuple:
			cached := c.emitCachedArrayTuple(v, typ)
			if cached != nil {
				return cached
			}
			if !allowMutable {
				return nil
			}
			return c.arrayTupleToGoSource(v, typ, true)
		case vm.HashSet:
			if !allowMutable {
				return nil
			}
			return c.hashSetToGoSource(v, typ)
		case vm.HashMap:
			if !allowMutable {
				return nil
			}
			return c.hashMapToGoSource(v, typ)
		case vm.HashRecord:
			cached := c.emitCachedHashRecord(v, typ)
			if cached != nil {
				return cached
			}
			if !allowMutable {
				return nil
			}
			return c.hashRecordToGoSource(v, typ, allowMutable)
		case value.String:
			return newGoValue(
				fmt.Sprintf("value.String(%q)", v.String()),
				c.checker.Std(symbol.C_String),
				value.FetchGoType("value.String"),
			)
		case value.Int64:
			return newGoValue(
				fmt.Sprintf("value.Int64(%d)", v),
				c.checker.Std(symbol.C_Int64),
				value.FetchGoType("value.Int64"),
			)
		case value.UInt64:
			return newGoValue(
				fmt.Sprintf("value.UInt64(%d)", v),
				c.checker.Std(symbol.C_UInt64),
				value.FetchGoType("value.UInt64"),
			)
		case value.Float64:
			return newGoValue(
				fmt.Sprintf("value.Float64(%g)", v),
				c.checker.Std(symbol.C_Float64),
				value.FetchGoType("value.Float64"),
			)
		case *value.BigInt:
			return newGoValue(
				c.emitBigInt(string(v.ToString())),
				c.checker.Std(symbol.C_Int),
				value.FetchGoType("*value.BigInt"),
			)
		case *value.BigFloat:
			return newGoValue(
				c.emitBigFloat(string(v.ToString())),
				c.checker.Std(symbol.C_BigFloat),
				value.FetchGoType("*value.BigFloat"),
			)
		case *value.Object:
			return c.objectToGoSource(v)
		case *value.BeginlessClosedRange, *value.BeginlessOpenRange,
			*value.EndlessClosedRange, *value.EndlessOpenRange,
			*value.ClosedRange, *value.OpenRange,
			*value.LeftOpenRange, *value.RightOpenRange:
			return c.emitCachedRange(value.Ref(v), typ)
		case *value.Regex:
			return c.emitCachedRegex(v, typ)
		case ast.Node:
			return c.astNodeToGoSource(v, nil)
		default:
			panic(fmt.Sprintf("cannot convert elk value to Go source: %T, %s", val, val.Inspect()))
		}
	}

	switch val.ValueFlag() {
	case value.UNDEFINED_FLAG:
		return newGoValue(
			"value.Undefined",
			types.Untyped{},
			goValueType,
		)
	case value.BOOL_FLAG:
		if val.AsBool() {
			return newGoValue(
				"value.True",
				types.Bool{},
				value.FetchGoType("value.Bool"),
			)
		} else {
			return newGoValue(
				"value.False",
				types.Bool{},
				value.FetchGoType("value.Bool"),
			)
		}
	case value.NIL_FLAG:
		return nilGoValue
	case value.SMALL_INT_FLAG:
		return newGoValue(
			fmt.Sprintf("value.SmallInt(%d)", val.AsSmallInt()),
			c.checker.StdInt(),
			value.FetchGoType("value.SmallInt"),
		)
	case value.INT64_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Int64(%d)", val.AsInt64()),
			c.checker.Std(symbol.C_Int64),
			value.FetchGoType("value.Int64"),
		)
	case value.UINT_FLAG:
		return newGoValue(
			fmt.Sprintf("value.UInt(%d)", val.AsUInt()),
			c.checker.Std(symbol.C_UInt),
			value.FetchGoType("value.UInt"),
		)
	case value.UINT64_FLAG:
		return newGoValue(
			fmt.Sprintf("value.UInt64(%d)", val.AsUInt64()),
			c.checker.Std(symbol.C_UInt64),
			value.FetchGoType("value.UInt64"),
		)
	case value.INT32_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Int32(%d)", val.AsInt32()),
			c.checker.Std(symbol.C_Int32),
			value.FetchGoType("value.Int32"),
		)
	case value.UINT32_FLAG:
		return newGoValue(
			fmt.Sprintf("value.UInt32(%d)", val.AsUInt32()),
			c.checker.Std(symbol.C_UInt32),
			value.FetchGoType("value.UInt32"),
		)
	case value.INT16_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Int16(%d)", val.AsInt16()),
			c.checker.Std(symbol.C_Int16),
			value.FetchGoType("value.Int16"),
		)
	case value.UINT16_FLAG:
		return newGoValue(
			fmt.Sprintf("value.UInt16(%d)", val.AsUInt16()),
			c.checker.Std(symbol.C_UInt16),
			value.FetchGoType("value.UInt16"),
		)
	case value.INT8_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Int8(%d)", val.AsInt8()),
			c.checker.Std(symbol.C_Int8),
			value.FetchGoType("value.Int8"),
		)
	case value.UINT8_FLAG:
		return newGoValue(
			fmt.Sprintf("value.UInt8(%d)", val.AsUInt8()),
			c.checker.Std(symbol.C_UInt8),
			value.FetchGoType("value.UInt8"),
		)
	case value.CHAR_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Char(%q)", rune(val.AsChar())),
			c.checker.Std(symbol.C_Char),
			value.FetchGoType("value.Char"),
		)
	case value.SYMBOL_FLAG:
		return newGoValue(
			c.emitSymbol(val.AsSymbol().String()),
			c.checker.Std(symbol.C_Symbol),
			value.FetchGoType("value.Symbol"),
		)
	case value.FLOAT_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Float(%g)", val.AsFloat()),
			c.checker.Std(symbol.C_Float),
			value.FetchGoType("value.Float"),
		)
	case value.FLOAT64_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Float64(%g)", val.AsFloat64()),
			c.checker.Std(symbol.C_Float64),
			value.FetchGoType("value.Float64"),
		)
	case value.FLOAT32_FLAG:
		return newGoValue(
			fmt.Sprintf("value.Float32(%g)", val.AsFloat32()),
			c.checker.Std(symbol.C_Float32),
			value.FetchGoType("value.Float32"),
		)
	}

	panic(fmt.Sprintf("cannot convert elk value to Go source: %T, %s", val, val.Inspect()))
}

func (c *GoCompiler) arrayListToGoSource(v value.ArrayList, typ types.Type) *goValue {
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if types.IsUntyped(elementType) {
		return c.arrayListOfValueToGoSource(v)
	}

	goElementType := c.elkTypeToGoType(elementType, false)
	if goElementType.Name == "value.Value" {
		return c.arrayListOfValueToGoSource(v)
	}

	var buff strings.Builder

	fmt.Fprintf(
		&buff,
		"value.NewNativeArrayListWithElements[%s](%d, ",
		goElementType.String(),
		v.LeftCapacity(),
	)

	var dependencies []*goValue
	for _, element := range v.Elements() {
		el := c.valueToGoSource(element, elementType, true)
		if el == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", c.convertValueToNarrowerType(el).value)
		dependencies = append(dependencies, el)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_ArrayList),
		value.FetchGenericGoType(
			"*value.NativeArrayList",
			[]*value.GoType{
				goElementType,
			},
		),
		dependencies...,
	)
}

func (c *GoCompiler) arrayListOfValueToGoSource(v value.ArrayList) *goValue {
	var buff strings.Builder

	fmt.Fprintf(
		&buff,
		"value.NewArrayListOfValueWithElements(%d, ",
		v.LeftCapacity(),
	)

	var dependencies []*goValue
	for _, element := range v.Elements() {
		el := c.valueToGoSource(element, nil, true)
		if el == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", c.convertValueToWiderType(el).value)
		dependencies = append(dependencies, el)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_ArrayList),
		value.FetchGoType("*value.ArrayListOfValue"),
		dependencies...,
	)
}

func (c *GoCompiler) convertValueToWiderType(v *goValue) *goValue {
	if v.wide != nil {
		return v.wide
	}

	switch v.goType.Name {
	case "value.Value":
		return v
	case "bool":
		return v.newGoValue(
			fmt.Sprintf("value.ToBoolVal(%s)", v.value),
			v.elkType,
			goValueType,
		)
	}

	return v.newWider(
		fmt.Sprintf("(%s).ToValue()", v.value),
		v.elkType,
		goValueType,
	)
}

func (c *GoCompiler) convertValueToNativeInt(v *goValue) *goValue {
	if v == nil || types.IsNever(v.elkType) {
		return nil
	}
	narrowV := c.convertValueToNarrowerType(v)

	switch narrowV.goType.Name {
	case "int":
		return narrowV
	case "value.SmallInt", "value.Float",
		"value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt", "value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return narrowV.newGoValue(
			fmt.Sprintf("int(%s)", narrowV.value),
			narrowV.elkType,
			value.FetchGoType("int"),
		)
	case "*value.BigInt":
		return narrowV.newGoValue(
			fmt.Sprintf("int((%s).ToSmallInt())", narrowV.value),
			narrowV.elkType,
			value.FetchGoType("int"),
		)
	default:
		if c.checker.IsSubtype(v.elkType, c.checker.Std(symbol.C_Int)) {
			return v.newGoValue(
				fmt.Sprintf("(%s).AsInt()", c.convertValueToWiderType(v).value),
				v.elkType,
				value.FetchGoType("int"),
			)
		}

		return nil
	}
}

func (c *GoCompiler) convertValueToSmallInt(v *goValue) *goValue {
	if v == nil || types.IsNever(v.elkType) {
		return nil
	}
	narrowV := c.convertValueToNarrowerType(v)

	switch narrowV.goType.Name {
	case "value.SmallInt":
		return narrowV
	case "int", "value.Float",
		"value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt", "value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return narrowV.newGoValue(
			fmt.Sprintf("value.SmallInt(%s)", narrowV.value),
			narrowV.elkType,
			value.FetchGoType("value.SmallInt"),
		)
	case "*value.BigInt":
		return narrowV.newGoValue(
			fmt.Sprintf("(%s).ToSmallInt()", narrowV.value),
			narrowV.elkType,
			value.FetchGoType("value.SmallInt"),
		)
	default:
		if c.checker.IsSubtype(v.elkType, c.checker.Std(symbol.C_Int)) {
			return v.newGoValue(
				fmt.Sprintf("value.SmallInt((%s).AsInt())", c.convertValueToWiderType(v).value),
				v.elkType,
				value.FetchGoType("value.SmallInt"),
			)
		}

		return nil
	}
}

func (c *GoCompiler) convertValueToBool(v *goValue) *goValue {
	if v == nil || types.IsNever(v.elkType) {
		return nil
	}
	narrowV := c.convertValueToNarrowerType(v)

	switch narrowV.goType.Name {
	case "value.Bool", "bool":
		return narrowV
	default:
		return narrowV.newGoValue(
			fmt.Sprintf("value.Truthy(%s)", narrowV.value),
			types.Bool{},
			value.FetchGoType("bool"),
		)
	}
}

func (c *GoCompiler) convertValueToNotBool(v *goValue) *goValue {
	if v == nil || types.IsNever(v.elkType) {
		return nil
	}
	narrowV := c.convertValueToNarrowerType(v)

	switch narrowV.goType.Name {
	case "value.Bool", "bool":
		return narrowV.newGoValue(
			fmt.Sprintf("!(%s)", narrowV.value),
			types.Bool{},
			value.FetchGoType("bool"),
		)
	default:
		return narrowV.newGoValue(
			fmt.Sprintf("value.Falsy(%s)", narrowV.value),
			types.Bool{},
			value.FetchGoType("bool"),
		)
	}
}

func (c *GoCompiler) mustConvertValueToNativeInt(v *goValue) *goValue {
	if v == nil || types.IsNever(v.elkType) {
		return newGoValue(
			"0",
			types.Any{},
			value.FetchGoType("int"),
		)
	}
	narrowV := c.convertValueToNarrowerType(v)

	switch narrowV.goType.Name {
	case "int":
		return narrowV
	case "value.SmallInt", "value.Float",
		"value.Int64", "value.Int32", "value.Int16", "value.Int8",
		"value.UInt", "value.UInt64", "value.UInt32", "value.UInt16", "value.UInt8":
		return narrowV.newGoValue(
			fmt.Sprintf("int(%s)", narrowV.value),
			narrowV.elkType,
			value.FetchGoType("int"),
		)
	case "*value.BigInt":
		return narrowV.newGoValue(
			fmt.Sprintf("int((%s).ToSmallInt())", narrowV.value),
			narrowV.elkType,
			value.FetchGoType("int"),
		)
	default:
		if c.checker.IsSubtype(v.elkType, c.checker.Std(symbol.C_Int)) {
			return v.newGoValue(
				fmt.Sprintf("(%s).AsInt()", c.convertValueToWiderType(v).value),
				v.elkType,
				value.FetchGoType("int"),
			)
		}

		return v.newGoValue(
			fmt.Sprintf("(%s).AsAnyInt()", c.convertValueToWiderType(v).value),
			v.elkType,
			value.FetchGoType("int"),
		)
	}
}

func (c *GoCompiler) convertValueToNarrowerType(v *goValue) *goValue {
	if v.narrow != nil {
		return v.narrow
	}

	if v.goType.Name != "value.Value" || types.IsNever(v.elkType) {
		return v
	}

	elkType := types.Normalise(v.elkType)
	if c.checker.IsSubtype(elkType, types.Bool{}) {
		return v.newNarrower(
			fmt.Sprintf("value.ToBool(%s)", v.value),
			elkType,
			value.FetchGoType("value.Bool"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Symbol)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsSymbol()", v.value),
			elkType,
			value.FetchGoType("value.Symbol"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_String)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsString()", v.value),
			elkType,
			value.FetchGoType("value.String"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Char)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsChar()", v.value),
			elkType,
			value.FetchGoType("value.Char"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsFloat()", v.value),
			elkType,
			value.FetchGoType("value.Float"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float64)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsFloat64()", v.value),
			elkType,
			value.FetchGoType("value.Float64"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float32)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsFloat32()", v.value),
			elkType,
			value.FetchGoType("value.Float32"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_BigFloat)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.BigFloat)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.BigFloat"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int64)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsInt64()", v.value),
			elkType,
			value.FetchGoType("value.Int64"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int32)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsInt32()", v.value),
			elkType,
			value.FetchGoType("value.Int32"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int16)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsInt16()", v.value),
			elkType,
			value.FetchGoType("value.Int16"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int8)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsInt8()", v.value),
			elkType,
			value.FetchGoType("value.Int8"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsUInt()", v.value),
			elkType,
			value.FetchGoType("value.UInt"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt64)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsUInt64()", v.value),
			elkType,
			value.FetchGoType("value.UInt64"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt32)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsUInt32()", v.value),
			elkType,
			value.FetchGoType("value.UInt32"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt16)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsUInt16()", v.value),
			elkType,
			value.FetchGoType("value.UInt16"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt8)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsUInt8()", v.value),
			elkType,
			value.FetchGoType("value.UInt8"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Promise)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(*vm.Promise)", v.value),
			elkType,
			value.FetchGoType("*vm.Promise"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ArrayList)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(value.ArrayList)", v.value),
			elkType,
			value.FetchGoType("value.ArrayList"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ArrayTuple)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(value.ArrayTuple)", v.value),
			elkType,
			value.FetchGoType("value.ArrayTuple"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_HashMap)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(vm.HashMap)", v.value),
			elkType,
			value.FetchGoType("vm.HashMap"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_HashRecord)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(vm.HashRecord)", v.value),
			elkType,
			value.FetchGoType("vm.HashRecord"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_HashSet)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(vm.HashSet)", v.value),
			elkType,
			value.FetchGoType("vm.HashSet"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Box)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(value.Box)", v.value),
			elkType,
			value.FetchGoType("value.Box"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ImmutableBox)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(value.ImmutableBox)", v.value),
			elkType,
			value.FetchGoType("value.ImmutableBox"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_BeginlessClosedRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.BeginlessClosedRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.BeginlessClosedRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_BeginlessOpenRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.BeginlessOpenRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.BeginlessOpenRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_EndlessClosedRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.EndlessClosedRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.EndlessClosedRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_EndlessOpenRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.EndlessOpenRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.EndlessOpenRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ClosedRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.ClosedRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.ClosedRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_OpenRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.OpenRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.OpenRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_LeftOpenRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.LeftOpenRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.LeftOpenRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_RightOpenRange)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.RightOpenRange)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.RightOpenRange"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Class)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.Class)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.Class"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Module)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.Module)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.Module"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Mixin)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.Mixin)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.Mixin"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Interface)) {
		return v.newNarrower(
			fmt.Sprintf("(*value.Interface)((%s).Pointer())", v.value),
			elkType,
			value.FetchGoType("*value.Interface"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Time)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsTime()", v.value),
			elkType,
			value.FetchGoType("value.Time"),
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Date)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsDate()", v.value),
			elkType,
			value.FetchGoType("value.Date"),
		)
	}
	if elkType, ok := elkType.(*types.Callable); ok {
		if elkType.IsClosure {
			return v.newNarrower(
				fmt.Sprintf("(%s).AsReference().(vm.Closure)", v.value),
				elkType,
				value.FetchGoType("vm.Closure"),
			)
		}
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_IdentifierNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.IdentifierNode)", v.value),
			elkType,
			value.FetchGoType("ast.IdentifierNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_LiteralPatternNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.LiteralPatternNode)", v.value),
			elkType,
			value.FetchGoType("ast.LiteralPatternNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_InstanceVariableNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.InstanceVariableNode)", v.value),
			elkType,
			value.FetchGoType("ast.InstanceVariableNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_ExpressionNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.ExpressionNode)", v.value),
			elkType,
			value.FetchGoType("ast.ExpressionNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_ConstantNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.ConstantNode)", v.value),
			elkType,
			value.FetchGoType("ast.ConstantNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_ComplexConstantNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.ComplexConstantNode)", v.value),
			elkType,
			value.FetchGoType("ast.ComplexConstantNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_PatternNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.PatternNode)", v.value),
			elkType,
			value.FetchGoType("ast.PatternNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_TypeNode)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.TypeNode)", v.value),
			elkType,
			value.FetchGoType("ast.TypeNode"),
		)
	}
	if c.checker.IsSubtype(elkType, types.GetType(c.checker.Env().Root, symbol.C_Std, symbol.C_Elk, symbol.C_AST, symbol.C_Node)) {
		return v.newNarrower(
			fmt.Sprintf("(%s).AsReference().(ast.Node)", v.value),
			elkType,
			value.FetchGoType("ast.Node"),
		)
	}

	return v
}

func (c *GoCompiler) elkTypeToGoType(elkType types.Type, specialized bool) *value.GoType {
	elkType = types.Normalise(elkType)
	if types.IsNever(elkType) {
		return value.FetchGoType("value.Value")
	}
	if c.checker.IsSubtype(elkType, types.Bool{}) {
		return value.FetchGoType("value.Bool")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Symbol)) {
		return value.FetchGoType("value.Symbol")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_String)) {
		return value.FetchGoType("value.String")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Char)) {
		return value.FetchGoType("value.Char")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Regex)) {
		return value.FetchGoType("*value.Regex")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float)) {
		return value.FetchGoType("value.Float")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float64)) {
		return value.FetchGoType("value.Float64")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float32)) {
		return value.FetchGoType("value.Float32")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_BigFloat)) {
		return value.FetchGoType("*value.BigFloat")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int64)) {
		return value.FetchGoType("value.Int64")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int32)) {
		return value.FetchGoType("value.Int32")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int16)) {
		return value.FetchGoType("value.Int16")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int8)) {
		return value.FetchGoType("value.Int8")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt)) {
		return value.FetchGoType("value.UInt")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt64)) {
		return value.FetchGoType("value.UInt64")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt32)) {
		return value.FetchGoType("value.UInt32")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt16)) {
		return value.FetchGoType("value.UInt16")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt8)) {
		return value.FetchGoType("value.UInt8")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ArrayList)) {
		if !specialized {
			return value.FetchGoType("value.ArrayList")
		}

		elkType, ok := elkType.(*types.Generic)
		if !ok {
			return value.FetchGoType("*value.ArrayListOfValue")
		}

		elementType := elkType.Get(0).Type

		goElementType := c.elkTypeToGoType(elementType, true)
		if goElementType.Equal(goValueType) {
			return value.FetchGoType("*value.ArrayListOfValue")
		}

		return value.FetchGenericGoType(
			"*value.NativeArrayList",
			[]*value.GoType{
				goElementType,
			},
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ArrayTuple)) {
		if !specialized {
			return value.FetchGoType("value.ArrayTuple")
		}

		elkType, ok := elkType.(*types.Generic)
		if !ok {
			return value.FetchGoType("*value.ArrayTupleOfValue")
		}

		elementType := elkType.Get(0).Type

		goElementType := c.elkTypeToGoType(elementType, true)
		if goElementType.Equal(goValueType) {
			return value.FetchGoType("*value.ArrayTupleOfValue")
		}

		return value.FetchGenericGoType(
			"*value.NativeArrayTuple",
			[]*value.GoType{
				goElementType,
			},
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_HashMap)) {
		if !specialized {
			return value.FetchGoType("vm.HashMap")
		}

		elkType, ok := elkType.(*types.Generic)
		if !ok {
			return value.FetchGoType("*vm.HashMapOfValue")
		}

		keyType := elkType.Get(0).Type
		valType := elkType.Get(1).Type

		nativeKeyType := c.elkTypeToGoKeyType(keyType)
		if nativeKeyType.Equal(goValueType) {
			return value.FetchGoType("*vm.HashMapOfValue")
		}
		nativeValType := c.elkTypeToGoType(valType, true)
		if nativeValType.Equal(goValueType) {
			return value.FetchGenericGoType(
				"*vm.NativeKeyHashMap",
				[]*value.GoType{
					nativeKeyType,
				},
			)
		}

		return value.FetchGenericGoType(
			"*vm.NativeHashMap",
			[]*value.GoType{
				nativeKeyType,
				nativeValType,
			},
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_HashRecord)) {
		if !specialized {
			return value.FetchGoType("vm.HashRecord")
		}

		elkType, ok := elkType.(*types.Generic)
		if !ok {
			return value.FetchGoType("vm.HashRecordOfValue")
		}

		keyType := elkType.Get(0).Type
		valType := elkType.Get(1).Type

		nativeKeyType := c.elkTypeToGoKeyType(keyType)
		if nativeKeyType.Equal(goValueType) {
			return value.FetchGoType("vm.HashRecordOfValue")
		}
		nativeValType := c.elkTypeToGoType(valType, true)
		if nativeValType.Equal(goValueType) {
			return value.FetchGenericGoType(
				"vm.NativeKeyHashRecord",
				[]*value.GoType{
					nativeKeyType,
				},
			)
		}

		return value.FetchGenericGoType(
			"vm.NativeHashRecord",
			[]*value.GoType{
				nativeKeyType,
				nativeValType,
			},
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_HashSet)) {
		if !specialized {
			return value.FetchGoType("vm.HashSet")
		}

		elkType, ok := elkType.(*types.Generic)
		if !ok {
			return value.FetchGoType("*vm.HashSetOfValue")
		}

		elementType := elkType.Get(0).Type

		goElementType := c.elkTypeToGoKeyType(elementType)
		if goElementType.Equal(goValueType) {
			return value.FetchGoType("*vm.HashSetOfValue")
		}

		return value.FetchGenericGoType(
			"*vm.NativeHashSet",
			[]*value.GoType{
				goElementType,
			},
		)
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Box)) {
		return value.FetchGoType("value.Box")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ImmutableBox)) {
		return value.FetchGoType("value.ImmutableBox")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_BeginlessClosedRange)) {
		return value.FetchGoType("*value.BeginlessClosedRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_BeginlessOpenRange)) {
		return value.FetchGoType("*value.BeginlessOpenRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_EndlessClosedRange)) {
		return value.FetchGoType("*value.EndlessClosedRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_EndlessOpenRange)) {
		return value.FetchGoType("*value.EndlessOpenRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_ClosedRange)) {
		return value.FetchGoType("*value.ClosedRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_OpenRange)) {
		return value.FetchGoType("*value.OpenRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_LeftOpenRange)) {
		return value.FetchGoType("*value.LeftOpenRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_RightOpenRange)) {
		return value.FetchGoType("*value.RightOpenRange")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Date)) {
		return value.FetchGoType("value.Date")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Time)) {
		return value.FetchGoType("value.Time")
	}
	if elkType, ok := elkType.(*types.Callable); ok {
		if elkType.IsClosure {
			return value.FetchGoType("vm.Closure")
		}
	}

	return goValueType
}

// Convert an elk type to a native go type that can be used as a key
// in a hash map or an element in a hash set
func (c *GoCompiler) elkTypeToGoKeyType(elkType types.Type) *value.GoType {
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Symbol)) {
		return value.FetchGoType("value.Symbol")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_String)) {
		return value.FetchGoType("value.String")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Char)) {
		return value.FetchGoType("value.Char")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float)) {
		return value.FetchGoType("value.Float")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float64)) {
		return value.FetchGoType("value.Float64")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Float32)) {
		return value.FetchGoType("value.Float32")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int64)) {
		return value.FetchGoType("value.Int64")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int32)) {
		return value.FetchGoType("value.Int32")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int16)) {
		return value.FetchGoType("value.Int16")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Int8)) {
		return value.FetchGoType("value.Int8")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt)) {
		return value.FetchGoType("value.UInt")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt64)) {
		return value.FetchGoType("value.UInt64")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt32)) {
		return value.FetchGoType("value.UInt32")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt16)) {
		return value.FetchGoType("value.UInt16")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_UInt8)) {
		return value.FetchGoType("value.UInt8")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Date)) {
		return value.FetchGoType("value.Date")
	}
	if c.checker.IsSubtype(elkType, c.checker.Std(symbol.C_Time)) {
		return value.FetchGoType("value.Time")
	}

	return goValueType
}

func (c *GoCompiler) rangeToGoSource(v value.Value, typ types.Type, mutable bool) *goValue {
	switch val := v.AsReference().(type) {
	case *value.BeginlessClosedRange:
		end := c.convertValueToWiderType(c.valueToGoSource(val.End, typ, mutable))
		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewBeginlessClosedRange(%s)",
				end.value,
			),
			c.checker.Std(symbol.C_BeginlessClosedRange),
			value.FetchGoType("*value.BeginlessClosedRange"),
			end,
		)
	case *value.BeginlessOpenRange:
		end := c.convertValueToWiderType(c.valueToGoSource(val.End, typ, mutable))
		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewBeginlessOpenRange(%s)",
				end.value,
			),
			c.checker.Std(symbol.C_BeginlessOpenRange),
			value.FetchGoType("*value.BeginlessOpenRange"),
			end,
		)
	case *value.EndlessClosedRange:
		start := c.convertValueToWiderType(c.valueToGoSource(val.Start, typ, mutable))
		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewEndlessClosedRange(%s)",
				start.value,
			),
			c.checker.Std(symbol.C_EndlessClosedRange),
			value.FetchGoType("*value.EndlessClosedRange"),
			start,
		)
	case *value.EndlessOpenRange:
		start := c.convertValueToWiderType(c.valueToGoSource(val.Start, typ, mutable))
		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewEndlessOpenRange(%s)",
				start.value,
			),
			c.checker.Std(symbol.C_EndlessOpenRange),
			value.FetchGoType("*value.EndlessOpenRange"),
			start,
		)
	case *value.ClosedRange:
		start := c.convertValueToWiderType(c.valueToGoSource(val.Start, typ, mutable))
		end := c.convertValueToWiderType(c.valueToGoSource(val.End, typ, mutable))

		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewClosedRange(%s, %s)",
				start.value,
				end.value,
			),
			c.checker.Std(symbol.C_ClosedRange),
			value.FetchGoType("*value.ClosedRange"),
			start,
			end,
		)
	case *value.OpenRange:
		start := c.convertValueToWiderType(c.valueToGoSource(val.Start, typ, mutable))
		end := c.convertValueToWiderType(c.valueToGoSource(val.End, typ, mutable))

		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewOpenRange(%s, %s)",
				start.value,
				end.value,
			),
			c.checker.Std(symbol.C_OpenRange),
			value.FetchGoType("*value.OpenRange"),
			start,
			end,
		)
	case *value.LeftOpenRange:
		start := c.convertValueToWiderType(c.valueToGoSource(val.Start, typ, mutable))
		end := c.convertValueToWiderType(c.valueToGoSource(val.End, typ, mutable))

		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewLeftOpenRange(%s, %s)",
				start.value,
				end.value,
			),
			c.checker.Std(symbol.C_LeftOpenRange),
			value.FetchGoType("*value.LeftOpenRange"),
			start,
			end,
		)
	case *value.RightOpenRange:
		start := c.convertValueToWiderType(c.valueToGoSource(val.Start, typ, mutable))
		end := c.convertValueToWiderType(c.valueToGoSource(val.End, typ, mutable))

		return newGoValueWithDependencies(
			fmt.Sprintf(
				"value.NewRightOpenRange(%s, %s)",
				start.value,
				end.value,
			),
			c.checker.Std(symbol.C_RightOpenRange),
			value.FetchGoType("*value.RightOpenRange"),
			start,
			end,
		)
	default:
		panic(fmt.Sprintf("invalid range value: %#v", val))
	}
}

func (c *GoCompiler) arrayTupleOfValueToGoSource(v value.ArrayTuple, mutable bool) *goValue {
	var buff strings.Builder

	buff.WriteString("value.NewArrayTupleOfValueWithElements(0, ")

	var dependencies []*goValue
	for _, element := range v.Elements() {
		el := c.valueToGoSource(element, nil, mutable)
		if el == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", c.convertValueToWiderType(el).value)
		dependencies = append(dependencies, el)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_ArrayTuple),
		value.FetchGoType("*value.ArrayTupleOfValue"),
		dependencies...,
	)
}

func (c *GoCompiler) compileRegexFlags(buff io.Writer, flags bitfield.BitField8) {
	c.registerGoImport("github.com/elk-language/elk/bitfield", "")

	if !flags.IsAnyFlagSet() {
		fmt.Fprint(buff, "bitfield.BitField8FromBitFlag(0)")
		return
	}

	c.registerGoImport("github.com/elk-language/elk/regex/flag", "reflag")

	fmt.Fprint(buff, "bitfield.BitField8FromBitFlag(")
	var i int
	for _, flag := range flags.AllSetFlags() {
		if i != 0 {
			fmt.Fprint(buff, " | ")
		}

		switch flag {
		case reflag.CaseInsensitiveFlag:
			fmt.Fprint(buff, "reflag.CaseInsensitiveFlag")
		case reflag.MultilineFlag:
			fmt.Fprint(buff, "reflag.MultilineFlag")
		case reflag.DotAllFlag:
			fmt.Fprint(buff, "reflag.DotAllFlag")
		case reflag.UngreedyFlag:
			fmt.Fprint(buff, "reflag.UngreedyFlag")
		case reflag.ExtendedFlag:
			fmt.Fprint(buff, "reflag.ExtendedFlag")
		case reflag.ASCIIFlag:
			fmt.Fprint(buff, "reflag.ASCIIFlag")
		default:
			panic(fmt.Sprintf("invalid regex flag: %d", flag))
		}

		i++
	}

	fmt.Fprint(buff, ")")
}

func (c *GoCompiler) regexToGoSource(v *value.Regex, typ types.Type) *goValue {
	var buff bytes.Buffer

	fmt.Fprintf(&buff, "value.MustCompileRegex(%q,", v.Source)
	c.compileRegexFlags(&buff, v.Flags)
	buff.WriteString(")")

	return newGoValue(
		buff.String(),
		c.checker.Std(symbol.C_Regex),
		value.FetchGoType("*value.Regex"),
	)
}

func (c *GoCompiler) arrayTupleToGoSource(v value.ArrayTuple, typ types.Type, mutable bool) *goValue {
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if types.IsUntyped(elementType) {
		return c.arrayTupleOfValueToGoSource(v, mutable)
	}

	goElementType := c.elkTypeToGoType(elementType, true)
	if goElementType.Name == "value.Value" {
		return c.arrayTupleOfValueToGoSource(v, mutable)
	}

	var buff strings.Builder

	fmt.Fprintf(&buff, "value.NewNativeArrayTupleWithElements[%s](0, ", goElementType.String())

	var dependencies []*goValue
	for _, element := range v.Elements() {
		el := c.valueToGoSource(element, elementType, mutable)
		if el == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", c.convertValueToNarrowerType(el).value)
		dependencies = append(dependencies, el)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_ArrayTuple),
		value.FetchGenericGoType(
			"*value.NativeArrayTuple",
			[]*value.GoType{
				goElementType,
			},
		),
		dependencies...,
	)
}

func (c *GoCompiler) hashSetToGoSource(v vm.HashSet, typ types.Type) *goValue {
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if types.IsUntyped(elementType) {
		return c.hashSetOfValueToGoSource(v)
	}

	goElementType := c.elkTypeToGoKeyType(elementType)
	if goElementType.Name == "value.Value" {
		return c.hashSetOfValueToGoSource(v)
	}

	var buff strings.Builder

	fmt.Fprintf(&buff, "vm.NewNativeHashSetWithElements[%s](", goElementType.String())

	var dependencies []*goValue
	for _, element := range inspectSort(slices.Collect(v.All())) {
		el := c.valueToGoSource(element, elementType, true)
		if el == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", c.convertValueToNarrowerType(el).value)
		dependencies = append(dependencies, el)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_HashSet),
		value.FetchGenericGoType(
			"*vm.NativeHashSet",
			[]*value.GoType{
				goElementType,
			},
		),
		dependencies...,
	)
}

func (c *GoCompiler) hashSetOfValueToGoSource(v vm.HashSet) *goValue {
	var buff strings.Builder

	fmt.Fprintf(&buff, "vm.MustNewHashSetOfValueWithCapacityAndElements(nil, 0, ")

	var dependencies []*goValue
	for _, element := range inspectSort(slices.Collect(v.All())) {
		el := c.valueToGoSource(element, nil, true)
		if el == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", c.convertValueToWiderType(el).value)
		dependencies = append(dependencies, el)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_HashSet),
		value.FetchGoType("*vm.HashSetOfValue"),
		dependencies...,
	)
}

func (c *GoCompiler) hashMapOfValueToGoSource(v vm.HashMap) *goValue {
	var buff strings.Builder

	fmt.Fprintf(&buff, "vm.MustNewHashMapOfValueWithCapacityAndElements(nil, 0, ")

	var dependencies []*goValue
	for _, pair := range inspectSort(slices.Collect(v.All())) {
		p := c.valuePairToGoSource(pair, true)
		if p == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", p.value)
		dependencies = append(dependencies, p)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_HashMap),
		value.FetchGoType("*vm.HashMapOfValue"),
		dependencies...,
	)
}

func (c *GoCompiler) hashMapToGoSource(v vm.HashMap, typ types.Type) *goValue {
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if types.IsUntyped(elementType) {
		return c.hashMapOfValueToGoSource(v)
	}
	if !c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Pair)) {
		return c.hashMapOfValueToGoSource(v)
	}

	pairType, ok := elementType.(*types.Generic)
	if !ok {
		return c.hashMapOfValueToGoSource(v)
	}

	keyType := pairType.Get(0).Type
	valType := pairType.Get(1).Type

	goKeyType := c.elkTypeToGoKeyType(keyType)
	if goKeyType.Name == "value.Value" {
		return c.hashMapOfValueToGoSource(v)
	}
	goValType := c.elkTypeToGoType(valType, false)

	if goValType.Name == "value.Value" {
		var buff strings.Builder

		fmt.Fprintf(&buff, "vm.NewNativeKeyHashMapFromMap(map[%s]value.Value{", goKeyType.String())

		var dependencies []*goValue
		for _, pair := range inspectSort(slices.Collect(v.All())) {
			keySource := c.valueToGoSource(pair.Key(), keyType, true)
			if keySource == nil {
				return nil
			}
			valSource := c.valueToGoSource(pair.Value(), valType, true)
			if valSource == nil {
				return nil
			}

			fmt.Fprintf(
				&buff,
				"%s: %s, ",
				c.convertValueToNarrowerType(keySource).value,
				c.convertValueToWiderType(valSource).value,
			)
			dependencies = append(dependencies, keySource, valSource)
		}

		buff.WriteString("})")
		return newGoValueWithDependencies(
			buff.String(),
			c.checker.Std(symbol.C_HashMap),
			value.FetchGenericGoType(
				"*vm.NativeKeyHashMap",
				[]*value.GoType{
					goKeyType,
				},
			),
			dependencies...,
		)
	}

	var buff strings.Builder

	fmt.Fprintf(&buff, "vm.NewNativeHashMapFromMap(map[%s]%s{", goKeyType.String(), goValType.String())

	var dependencies []*goValue
	for _, pair := range inspectSort(slices.Collect(v.All())) {
		keySource := c.valueToGoSource(pair.Key(), keyType, true)
		if keySource == nil {
			return nil
		}
		valSource := c.valueToGoSource(pair.Value(), valType, true)
		if valSource == nil {
			return nil
		}

		fmt.Fprintf(
			&buff,
			"%s: %s, ",
			c.convertValueToNarrowerType(keySource).value,
			c.convertValueToNarrowerType(valSource).value,
		)
		dependencies = append(dependencies, keySource, valSource)
	}

	buff.WriteString("})")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_HashMap),
		value.FetchGenericGoType(
			"*vm.NativeHashMap",
			[]*value.GoType{
				goKeyType,
				goValType,
			},
		),
		dependencies...,
	)
}

func (c *GoCompiler) hashRecordToGoSource(v vm.HashRecord, typ types.Type, allowMutable bool) *goValue {
	elementType, _ := c.checker.GetIteratorElementType(typ)
	if types.IsUntyped(elementType) {
		return c.hashRecordOfValueToGoSource(v, allowMutable)
	}
	if !c.checker.IsSubtype(elementType, c.checker.Std(symbol.C_Pair)) {
		return c.hashRecordOfValueToGoSource(v, allowMutable)
	}

	pairType, ok := elementType.(*types.Generic)
	if !ok {
		return c.hashRecordOfValueToGoSource(v, allowMutable)
	}

	keyType := pairType.Get(0).Type
	valType := pairType.Get(1).Type

	goKeyType := c.elkTypeToGoKeyType(keyType)
	if goKeyType.Name == "value.Value" {
		return c.hashRecordOfValueToGoSource(v, allowMutable)
	}
	goValType := c.elkTypeToGoType(valType, true)

	if goValType.Name == "value.Value" {
		var buff strings.Builder

		fmt.Fprintf(&buff, "vm.MakeNativeKeyHashRecordFromMap(map[%s]value.Value{", goKeyType.String())

		var dependencies []*goValue
		for _, pair := range inspectSort(slices.Collect(v.All())) {
			keySource := c.valueToGoSource(pair.Key(), keyType, true)
			if keySource == nil {
				return nil
			}
			valSource := c.valueToGoSource(pair.Value(), valType, true)
			if valSource == nil {
				return nil
			}

			fmt.Fprintf(
				&buff,
				"%s: %s, ",
				c.convertValueToNarrowerType(keySource).value,
				c.convertValueToWiderType(valSource).value,
			)
			dependencies = append(dependencies, keySource, valSource)
		}

		buff.WriteString("})")
		return newGoValueWithDependencies(
			buff.String(),
			c.checker.Std(symbol.C_HashMap),
			value.FetchGenericGoType(
				"vm.NativeKeyHashRecord",
				[]*value.GoType{
					goKeyType,
				},
			),
			dependencies...,
		)
	}

	var buff strings.Builder

	fmt.Fprintf(&buff, "vm.MakeNativeHashRecordFromMap(map[%s]%s{", goKeyType.String(), goValType.String())

	var dependencies []*goValue
	for _, pair := range inspectSort(slices.Collect(v.All())) {
		keySource := c.valueToGoSource(pair.Key(), keyType, true)
		if keySource == nil {
			return nil
		}
		valSource := c.valueToGoSource(pair.Value(), valType, true)
		if valSource == nil {
			return nil
		}

		fmt.Fprintf(
			&buff,
			"%s: %s, ",
			c.convertValueToNarrowerType(keySource).value,
			c.convertValueToNarrowerType(valSource).value,
		)
		dependencies = append(dependencies, keySource, valSource)
	}

	buff.WriteString("})")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_HashMap),
		value.FetchGenericGoType(
			"vm.NativeHashRecord",
			[]*value.GoType{
				goKeyType,
				goValType,
			},
		),
		dependencies...,
	)
}

func (c *GoCompiler) hashRecordOfValueToGoSource(v vm.HashRecord, allowMutable bool) *goValue {
	var buff strings.Builder

	buff.WriteString("vm.MustNewHashRecordOfValueWithElements(nil, ")

	var dependencies []*goValue
	for _, pair := range inspectSort(slices.Collect(v.All())) {
		p := c.valuePairToGoSource(pair, allowMutable)
		if p == nil {
			return nil
		}

		fmt.Fprintf(&buff, "%s, ", p.value)
		dependencies = append(dependencies, p)
	}

	buff.WriteString(")")
	return newGoValueWithDependencies(
		buff.String(),
		c.checker.Std(symbol.C_HashRecord),
		value.FetchGoType("*vm.HashRecordOfValue"),
		dependencies...,
	)
}

func (c *GoCompiler) valuePairToGoSource(p value.PairOfValue, allowMutable bool) *goValue {
	k := c.valueToGoSource(p.Key(), nil, allowMutable)
	if k == nil {
		return nil
	}
	v := c.valueToGoSource(p.Value(), nil, allowMutable)
	if v == nil {
		return nil
	}

	return newGoValueWithDependencies(
		fmt.Sprintf(
			"value.MakePairOfValue(%s, %s)",
			c.convertValueToWiderType(k).value,
			c.convertValueToWiderType(v).value,
		),
		c.checker.Std(symbol.C_Pair),
		value.FetchGoType("value.PairOfValue"),
		k, v,
	)
}

func (c *GoCompiler) enterGoScope() *goLocalTable {
	scope := ds.NewOrderedMap[string, *goLocal]()
	c.goScopes = append(c.goScopes, scope)
	return scope
}

func (c *GoCompiler) leaveGoScope() {
	currentDepth := len(c.goScopes) - 1
	c.goScopes[currentDepth] = nil
	c.goScopes = c.goScopes[:currentDepth]
}

func (c *GoCompiler) mergeGoScope(mergedScope *goLocalTable) {
	currentScope := c.goScopes.last()
	for name, local := range mergedScope.All() {
		currentScope.Set(name, local)
	}
}

func (c *GoCompiler) currentScope() *nativeElkScope {
	return c.scopes[len(c.scopes)-1]
}

func (c *GoCompiler) addScope(scope *nativeElkScope) {
	c.scopes = append(c.scopes, scope)
}

func (c *GoCompiler) enterScope(typ nativeElkScopeType) *nativeElkScope {
	scope := newNativeElkScope(typ)
	c.scopes = append(c.scopes, scope)
	return scope
}

func (c *GoCompiler) enterDefaultScope() *nativeElkScope {
	return c.enterScope(defaultNativeElkScopeType)
}

func (c *GoCompiler) enterLoopScope(elkLabel string, resultVar *goLocal, returnsValFromLastIteration bool, hasContinueLabel bool) *nativeElkScope {
	scope := c.enterScope(loopNativeElkScopeType)
	loopInfo := c.addLoopInfo(elkLabel, resultVar, returnsValFromLastIteration, hasContinueLabel)
	scope.loopInfo = loopInfo
	c.loopCounter++
	return scope
}

func (c *GoCompiler) enterCatchScope(goLabel *goLabel, finally *nativeFinallyData) *nativeElkScope {
	scope := c.enterScope(catchNativeElkScopeType)
	catchInfo := c.addCatchInfo(goLabel, finally)
	scope.catchInfo = catchInfo
	return scope
}

func (c *GoCompiler) leaveScope() {
	currentDepth := len(c.scopes) - 1
	scope := c.scopes[currentDepth]

	c.scopes[currentDepth] = nil
	c.scopes = c.scopes[:currentDepth]

	if scope.catchInfo != nil {
		c.popCatchInfo()
	}

	if scope.loopInfo != nil {
		c.popLoopInfo()
	}
}

func (c *GoCompiler) getLocal(name string) *nativeElkLocal {
	varScope := c.scopes.last()
	return varScope.localTable[name]
}

// Register a local variable.
func (c *GoCompiler) defineLocal(name string, elkType types.Type, goType *value.GoType, location *position.Location) *nativeElkLocal {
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
	return c.defineVariableInScope(varScope, name, elkType, goType, location)
}

// Register a local variable, reusing the variable with the same name that has already been defined in this scope.
func (c *GoCompiler) defineLocalOverrideCurrentScope(name string, elkType types.Type, goType *value.GoType, location *position.Location) *nativeElkLocal {
	varScope := c.scopes.last()
	if currentVar, ok := varScope.localTable[name]; ok {
		return currentVar
	}
	return c.defineVariableInScope(varScope, name, elkType, goType, location)
}

func (c *GoCompiler) addFailure(message string, loc *position.Location) {
	if loc == nil {
		return
	}

	c.Errors.AddFailure(
		message,
		loc,
	)
}

func (c *GoCompiler) addWarning(message string, loc *position.Location) {
	if loc == nil {
		return
	}

	c.Errors.AddWarning(
		message,
		loc,
	)
}

func (c *GoCompiler) registerUpvalue(local *nativeElkLocal) {
	varScope := c.scopes.first()
	if _, ok := varScope.localTable[local.name]; ok {
		return
	}

	upvalue := local.toUpvalue()
	varScope.localTable[upvalue.name] = upvalue
	goScope := c.goScopes.last()
	goScope.Set(upvalue.goLocal.name, upvalue.goLocal)
}

func (c *GoCompiler) defineVariableInScope(scope *nativeElkScope, name string, elkType types.Type, goType *value.GoType, location *position.Location) *nativeElkLocal {
	if c.lastElkLocalIndex == math.MaxInt {
		c.addFailure(
			fmt.Sprintf("exceeded the maximum number of local variables (%d): %s", math.MaxInt, name),
			location,
		)
		return nil
	}

	c.lastElkLocalIndex++
	var goName string
	if c.closureLevel > 0 {
		goName = fmt.Sprintf("lc%d_%d", c.closureLevel, c.lastElkLocalIndex)
	} else {
		goName = fmt.Sprintf("l%d", c.lastElkLocalIndex)
	}

	goLocal := c.registerCurrentGoLocalWithComment(
		goName,
		goType,
		fmt.Sprintf("var %s: %s", name, types.Inspect(elkType)),
	)
	goLocal.elkLocal = true

	newVar := &nativeElkLocal{
		name:    name,
		elkType: elkType,
		goLocal: goLocal,
	}
	scope.localTable[name] = newVar

	return newVar
}
