package lsp

import (
	"iter"

	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/types/checker"
)

// AST Cache used by an Elk typechecker.
type ASTCache struct {
	FileCache *FileCache
	fileGroup *fileGroup
	// Map that stores typed AST nodes modified by the typechecker
	Map *concurrent.OrderedMap[string, *ast.ProgramNode]
}

var _ checker.ASTCache = &ASTCache{}

func NewASTCache(fileCache *FileCache, fileGroup *fileGroup) *ASTCache {
	return &ASTCache{
		FileCache: fileCache,
		fileGroup: fileGroup,
		Map:       concurrent.NewOrderedMap[string, *ast.ProgramNode](),
	}
}

func (c *ASTCache) GetAST(sourceName string) *ast.ProgramNode {
	c.Map.Lock()
	defer c.Map.Unlock()

	node, ok := c.Map.GetUnsafe(sourceName)
	if ok {
		return node
	}

	node = c.FileCache.GetAST(sourceName)
	node = ast.DeepCopyGeneric(node)
	c.Map.SetUnsafe(sourceName, node)
	return node
}

func (c *ASTCache) GetASTParse(sourceName string) (*ast.ProgramNode, bool, error) {
	c.Map.Lock()
	defer c.Map.Unlock()

	node, ok := c.Map.GetUnsafe(sourceName)
	if ok {
		return node, false, nil
	}

	node, new, err := c.FileCache.GetASTParse(sourceName)
	if err != nil {
		return nil, false, err
	}

	nodeCopy := ast.DeepCopyGeneric(node)
	c.fileGroup.lock()
	defer c.fileGroup.unlock()

	c.fileGroup.files.Add(sourceName)
	c.Map.SetUnsafe(sourceName, nodeCopy)

	return nodeCopy, new, err
}

func (c *ASTCache) SetAST(sourceName string, node *ast.ProgramNode) {
	nodeCopy := ast.DeepCopyGeneric(node)
	c.Map.Set(sourceName, node)
	c.FileCache.SetAST(sourceName, nodeCopy)

	c.fileGroup.lock()
	defer c.fileGroup.unlock()

	c.fileGroup.files.Add(sourceName)
}

func (c *ASTCache) AllASTs() iter.Seq2[string, *ast.ProgramNode] {
	return func(yield func(string, *ast.ProgramNode) bool) {
		for name, node := range c.Map.All() {
			if !yield(name, node) {
				break
			}
		}
	}
}

func (c *ASTCache) AllFiles() iter.Seq2[string, *File] {
	return func(yield func(string, *File) bool) {
		for name, file := range c.FileCache.Map.All() {
			if !c.fileGroup.files.Contains(name) {
				continue
			}

			if !yield(name, file) {
				break
			}
		}
	}
}
