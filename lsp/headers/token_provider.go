package headers

import "github.com/elk-language/elk/lsp/headers/token"

type TokenProvider interface {
	Next() *token.Token
}

type LexerTokenProvider struct {
	Lexer *Lexer
}

var _ TokenProvider = &LexerTokenProvider{}

func NewLexerTokenProvider(lexer *Lexer) *LexerTokenProvider {
	return &LexerTokenProvider{
		Lexer: lexer,
	}
}

func (l *LexerTokenProvider) Next() *token.Token {
	return l.Lexer.Next()
}

type SliceTokenProvider struct {
	Tokens []*token.Token
	i      int
}

var _ TokenProvider = &SliceTokenProvider{}

func NewSliceTokenProvider(tokens []*token.Token) *SliceTokenProvider {
	return &SliceTokenProvider{
		Tokens: tokens,
	}
}

func (l *SliceTokenProvider) Next() *token.Token {
	if l.i >= len(l.Tokens) {
		return token.New(token.END_OF_FILE)
	}

	token := l.Tokens[l.i]
	l.i++
	return token
}
