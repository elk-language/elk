package headers

import (
	"fmt"
	"strings"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lsp/headers/token"
)

// Error is the list of errors found while parsing headers.
type Error []string

// Error concatenates every message, one per line.
func (e Error) Error() string {
	return strings.Join([]string(e), "; ")
}

// Parsing mode.
type parserMode uint8

const (
	zeroParserMode   parserMode = iota // initial zero value mode
	normalParserMode                   // regular parsing mode
	errorParserMode                    // error parsing mode
)

// Holds the current state of the header parsing process.
type Parser struct {
	tokenProvider TokenProvider
	lookahead     *token.Token // next token used for predicting productions
	errors        []string
	headerMap     *Headers
	mode          parserMode
}

// Instantiate a new header parser.
func NewParser(tokenProvider TokenProvider) *Parser {
	return &Parser{
		tokenProvider: tokenProvider,
		headerMap:     ds.NewOrderedMap[string, string](),
	}
}
func NewParserWithSource(source []byte) *Parser {
	return &Parser{
		tokenProvider: NewLexerTokenProvider(NewLexer(source)),
		headerMap:     ds.NewOrderedMap[string, string](),
	}
}

// Parse using the given token provider
func Parse(tokenProvider TokenProvider) (*Headers, error) {
	return NewParser(tokenProvider).Parse()
}

// Parse the given source code.
func ParseWithSource(source []byte) (*Headers, error) {
	return NewParserWithSource(source).Parse()
}

// Start the parsing process from the top.
func (p *Parser) Parse() (*Headers, error) {
	p.mode = normalParserMode

	p.advance() // populate lookahead
	p.headers()

	if p.mode == errorParserMode {
		return nil, Error(p.errors)
	}
	return p.headerMap, nil
}

// Adds an error with a custom message.
func (p *Parser) errorMessage(message string) {
	p.mode = errorParserMode
	p.errors = append(p.errors, message)
}

// Adds an error which tells the user that another type of token
// was expected.
func (p *Parser) errorExpected(expected string) {
	p.errorMessage(fmt.Sprintf("unexpected %s, expected %s", p.lookahead.Type.String(), expected))
}

// Add the content of an error token to the syntax error list.
func (p *Parser) errorToken(err *token.Token) {
	p.errorMessage(err.Value)
}

// Attempt to consume the specified token type.
// If the next token doesn't match an error is added.
func (p *Parser) consume(tokenType token.Type) (*token.Token, bool) {
	return p.consumeExpected(tokenType, tokenType.String())
}

// Same as [consume] but lets you specify a custom expected error message.
func (p *Parser) consumeExpected(tokenType token.Type, expected string) (*token.Token, bool) {
	if p.lookahead.Type == token.ERROR {
		return p.advance(), false
	}

	if p.lookahead.Type != tokenType {
		p.errorExpected(expected)
		return p.advance(), false
	}

	return p.advance(), true
}

// Move over to the next token.
func (p *Parser) advance() *token.Token {
	previous := p.lookahead
	if previous != nil && previous.Type == token.ERROR {
		p.errorToken(previous)
	}

	p.lookahead = p.tokenProvider.Next()
	return previous
}

// ==== Productions ====

func (p *Parser) headers() {
	for {
		switch p.lookahead.Type {
		case token.END_OF_FILE, token.NEWLINE:
			return
		case token.STRING:
			p.header()
		default:
			p.errorToken(p.lookahead)
			p.advance()
		}

		if p.mode == errorParserMode {
			return
		}
	}
}

func (p *Parser) header() {
	name := p.advance()
	_, ok := p.consume(token.COLON)
	if !ok {
		return
	}

	value, ok := p.consume(token.STRING)
	if !ok {
		return
	}

	_, ok = p.consume(token.NEWLINE)
	if !ok {
		return
	}

	p.headerMap.Set(name.Value, value.Value)
}
