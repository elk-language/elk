package lsp

import (
	"iter"

	"github.com/elk-language/elk/parser/ast"
	"github.com/elk-language/elk/types/checker"
)

// AST Cache used by an Elk typechecker.
type ASTCache struct {
	FileCache *FileCache
	fileGroup *fileGroup
}

var _ checker.ASTCache = &ASTCache{}

func NewASTCache(fileCache *FileCache, fileGroup *fileGroup) *ASTCache {
	return &ASTCache{
		FileCache: fileCache,
		fileGroup: fileGroup,
	}
}

func (c *ASTCache) GetAST(sourceName string) *ast.ProgramNode {
	return c.FileCache.GetAST(sourceName)
}

func (c *ASTCache) GetASTParse(sourceName string) (*ast.ProgramNode, bool, error) {
	node, new, err := c.FileCache.GetASTParse(sourceName)
	if err != nil {
		return nil, false, err
	}

	c.fileGroup.lock()
	defer c.fileGroup.unlock()

	c.fileGroup.files.Add(sourceName)
	return node, new, err
}

func (c *ASTCache) SetAST(sourceName string, node *ast.ProgramNode) {
	c.FileCache.SetAST(sourceName, node)

	c.fileGroup.lock()
	defer c.fileGroup.unlock()

	c.fileGroup.files.Add(sourceName)
}

func (c *ASTCache) AllASTs() iter.Seq2[string, *ast.ProgramNode] {
	return func(yield func(string, *ast.ProgramNode) bool) {
		for name, node := range c.FileCache.AllASTs() {
			if !c.fileGroup.files.Contains(name) {
				continue
			}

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
