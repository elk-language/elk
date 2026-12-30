package lsp

import (
	"fmt"
	"iter"
	"os"
	"sync"

	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/parser"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/types/checker"
)

// Main file cache used by the LSP, shared
// between all typecheckers
type FileCache struct {
	Map *concurrent.OrderedMap[string, *File]
}

var _ checker.ASTCache = &FileCache{}

func NewFileCache() *FileCache {
	return &FileCache{
		Map: concurrent.NewOrderedMap[string, *File](),
	}
}

func (c *FileCache) GetAST(sourceName string) *ast.ProgramNode {
	file, _ := c.Map.Get(sourceName)
	return file.ParsedNode
}

func (c *FileCache) GetASTParse(sourceName string) (*ast.ProgramNode, bool, error) {
	c.Map.Lock()
	defer c.Map.Unlock()

	file, ok := c.Map.GetUnsafe(sourceName)
	if ok {
		if file.ParsedNode != nil {
			return file.ParsedNode, false, nil
		}

		node := parser.Parse(sourceName, string(file.Content))
		file.ParsedNode = node
		return node, true, nil
	}

	bytes, err := os.ReadFile(sourceName)
	if err != nil {
		return nil, false,
			fmt.Errorf(
				"cannot read file: %s (%s)",
				sourceName,
				err,
			)
	}

	node := parser.Parse(sourceName, string(bytes))
	c.Map.SetUnsafe(
		sourceName,
		NewFile(
			sourceName,
			bytes,
			node,
		),
	)
	return node, true, nil
}

func (c *FileCache) SetAST(sourceName string, node *ast.ProgramNode) {
	c.Map.Lock()
	defer c.Map.Unlock()

	file, _ := c.Map.GetUnsafe(sourceName)
	if file != nil {
		file.ParsedNode = node
		return
	}

	c.Map.SetUnsafe(
		sourceName,
		NewFile(
			sourceName,
			nil,
			node,
		),
	)
}

func (c *FileCache) AllASTs() iter.Seq2[string, *ast.ProgramNode] {
	return func(yield func(string, *ast.ProgramNode) bool) {
		for name, file := range c.Map.All() {
			if file.ParsedNode == nil {
				continue
			}

			if !yield(name, file.ParsedNode) {
				break
			}
		}
	}
}

func (c *FileCache) AllFilesForGroup(fileGroup *fileGroup) iter.Seq2[string, *File] {
	return func(yield func(string, *File) bool) {
		for name, file := range c.Map.All() {
			if !fileGroup.files.Contains(name) {
				continue
			}
			if !yield(name, file) {
				break
			}
		}
	}
}

type File struct {
	Name    string
	Version int
	Content []byte
	// Pure syntactic AST node with no type information
	ParsedNode      *ast.ProgramNode
	TypecheckCancel func()
	mu              sync.Mutex
}

func NewFile(name string, content []byte, node *ast.ProgramNode) *File {
	return &File{
		Name:       name,
		Content:    content,
		ParsedNode: node,
		Version:    -1,
	}
}

func NewFileWithVersion(name string, content []byte, node *ast.ProgramNode, version int) *File {
	return &File{
		Name:       name,
		Content:    content,
		ParsedNode: node,
		Version:    version,
	}
}

func (f *File) Lock() {
	f.mu.Lock()
}

func (f *File) Unlock() {
	f.mu.Unlock()
}

func (f *File) NodeCopy() *ast.ProgramNode {
	return ast.DeepCopyGeneric(f.ParsedNode)
}

func (l *lsp) registerFileWatcher() {
	msg := &schema.RegisterCapabilityRequest{
		JSONRPC: "2.0",
		Method:  "client/registerCapability",
		ID:      l.nextRequestId(),
		Params: schema.RegistrationParams{
			Registrations: []schema.Registration{
				{
					ID:     "1",
					Method: "workspace/didChangeWatchedFiles",
					RegisterOptions: &schema.DidChangeWatchedFilesRegistrationOptions{
						Watchers: []schema.FileSystemWatcher{
							{
								GlobPattern: "**/*.{elk,elh}",
								Kind:        new(schema.WatchKindEnum.Change | schema.WatchKindEnum.Create | schema.WatchKindEnum.Delete),
							},
							{
								GlobPattern: "**/*.elk.test",
								Kind:        new(schema.WatchKindEnum.Change | schema.WatchKindEnum.Create | schema.WatchKindEnum.Delete),
							},
						},
					},
				},
			},
		},
	}
	l.addWriteMessageTask(msg)
}
