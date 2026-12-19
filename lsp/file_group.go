package lsp

import (
	"sync"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/types/checker"
)

type fileGroupKind uint8

const (
	fileGroupKindMain          fileGroupKind = iota // file group kind for files imported by the main program eg. `main.elk`
	fileGroupKindInit                               // file group kind for files imported by the library entry point eg. `init.elk`
	fileGroupKindTest                               // file group kind for tests, includes all files imported by the main test file eg. `main.elk.test`
	fileGroupKindSingleton                          // file group kind for singleton (lone) files neither used by the main program nor the tests
	fileGroupKindSingletonTest                      // file group kind for singleton (lone) test files neither used by the main program nor the tests
)

// Represents a single group of files with a root file that imports them.
// Each group has its own typechecker.
type fileGroup struct {
	checker     *checker.Checker
	astCache    *ASTCache
	root        string         // Path to the root file of this file group eg. the main.elk file of the program
	files       ds.Set[string] // Set of files which are part of this group (imported by this group)
	importGlobs ds.Set[string] // set of import globs used in this file group
	kind        fileGroupKind
	mu          sync.Mutex
}

func newFileGroup(root string, kind fileGroupKind) *fileGroup {
	return &fileGroup{
		root:        root,
		kind:        kind,
		files:       ds.MakeSet(root),
		importGlobs: ds.MakeSet[string](),
	}
}

func (g *fileGroup) lock() {
	g.mu.Lock()
}

func (g *fileGroup) unlock() {
	g.mu.Unlock()
}
