package checker

import (
	"fmt"
	"iter"
	"os"

	"github.com/elk-language/elk/concurrent"
	"github.com/elk-language/elk/parser"
	"github.com/elk-language/elk/parser/ast"
)

// AST cache used by the typechecker to retrieve
// file contents.
// It should be thread safe and preserve the insertion order.
type ASTCache interface {
	// Get the AST for the given file path.
	// If the file was already present in the cache returns (node, false, nil).
	// If the file wasn't already present returns (node, true, nil)
	// If the file could not be read returns (nil, false, err)
	GetASTParse(sourceName string) (node *ast.ProgramNode, new bool, err error)
	// GetAST the AST for the given file path from the cache.
	GetAST(sourceName string) *ast.ProgramNode
	// Get the AST for the given file path in the cache.
	SetAST(sourceName string, node *ast.ProgramNode)
	// Iterate over all ASTs in the cache in insertion order.
	AllASTs() iter.Seq2[string, *ast.ProgramNode]
}

type DefaultASTCache struct {
	Map *concurrent.OrderedMap[string, *ast.ProgramNode]
}

var _ ASTCache = &DefaultASTCache{}

func NewDefaultASTCache() *DefaultASTCache {
	return &DefaultASTCache{
		Map: concurrent.NewOrderedMap[string, *ast.ProgramNode](),
	}
}

func (c *DefaultASTCache) GetAST(sourceName string) *ast.ProgramNode {
	node, _ := c.Map.Get(sourceName)
	return node
}

func (c *DefaultASTCache) GetASTParse(sourceName string) (*ast.ProgramNode, bool, error) {
	c.Map.Lock()
	defer c.Map.Unlock()

	node, ok := c.Map.GetUnsafe(sourceName)
	if ok {
		return node, false, nil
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

	node = parser.Parse(sourceName, string(bytes))
	c.Map.SetUnsafe(sourceName, node)
	return node, true, nil
}

func (c *DefaultASTCache) SetAST(sourceName string, node *ast.ProgramNode) {
	c.Map.Set(sourceName, node)
}

func (c *DefaultASTCache) AllASTs() iter.Seq2[string, *ast.ProgramNode] {
	return c.Map.All()
}
