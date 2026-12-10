// Package position implements a struct
// that describes where a sequence of characters
// is located in a file.
package position

import (
	"encoding/binary"
	"fmt"
	"unicode/utf8"

	"github.com/cespare/xxhash/v2"
	"github.com/elk-language/elk/ds"
)

// Represents something that can be positioned.
type Interface interface {
	Pos() *Position
	SetPos(*Position)
}

// Position describes an arbitrary source code position.
// Lines and columns must be > 0.
type Position struct {
	ByteOffset int // Index of the first byte of the source code fragment
	Line       int // Source line number where the fragment starts
	Column     int // Source column number where the fragment starts
}

var _ ds.Hashable = &Position{}

var Default = New(0, 1, 1)
var Zero = New(0, 0, 0)

// Create a new source position struct.
func New(byteOffset, line, column int) *Position {
	return &Position{
		ByteOffset: byteOffset,
		Line:       line,
		Column:     column,
	}
}

func (p *Position) HashUint64() uint64 {
	h := xxhash.New()
	b := make([]byte, 8)

	binary.LittleEndian.PutUint64(b, uint64(p.ByteOffset))
	h.Write(b)

	binary.LittleEndian.PutUint64(b, uint64(p.Line))
	h.Write(b)

	binary.LittleEndian.PutUint64(b, uint64(p.Column))
	h.Write(b)

	return h.Sum64()
}

func (p *Position) EqualAny(other any) bool {
	o, ok := other.(*Position)
	if !ok {
		return false
	}

	if p.ByteOffset != o.ByteOffset ||
		p.Line != o.Line ||
		p.Column != o.Column {
		return false
	}

	return true
}

func (p *Position) Equal(other *Position) bool {
	if p == other {
		return true
	}
	return p.ByteOffset == other.ByteOffset &&
		p.Line == other.Line &&
		p.Column == other.Column
}

func (p *Position) RuneOffset(source string) int {
	byteOffset := 0
	runeOffset := 0
	for {
		if byteOffset >= p.ByteOffset {
			return runeOffset
		}

		_, runeBytes := utf8.DecodeRuneInString(source)
		if runeBytes == 0 {
			break
		}

		byteOffset += runeBytes
		runeOffset++
	}

	return runeOffset
}

// Retrieve the position, used in interfaces.
func (p *Position) Pos() *Position {
	return p
}

func (p *Position) SetPos(pos *Position) {
	p.ByteOffset = pos.ByteOffset
	p.Line = pos.Line
	p.Column = pos.Column
}

// String returns a string formatted like that:
//
//	line:column
func (p *Position) String() string {
	return fmt.Sprintf("%d:%d", p.Line, p.Column)
}

// Check if the position is valid.
func (p *Position) Valid() bool {
	if p.ByteOffset >= 0 && p.Column > 0 && p.Line > 0 {
		return true
	}

	return false
}
