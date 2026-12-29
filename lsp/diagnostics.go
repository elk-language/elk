package lsp

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/elk-language/elk/ds"
	"github.com/elk-language/elk/lsp/schema"
	"github.com/elk-language/elk/position"
	"github.com/elk-language/elk/position/diagnostic"
)

func (l *lsp) publishDiagnostics() {
	for _, file := range l.snapshotFiles() {
		l.publishDiagnosticsForFile(file)
	}
}

func (l *lsp) publishDiagnosticsForFile(file *File) {
	diagnosticSet := ds.NewOrderedHashSet[*diagnostic.Diagnostic](5)
	for _, fileGroup := range l.snapshotFileGroups() {
		fileGroup.lock()

		node, ok := fileGroup.astCache.Map.Get(file.Name)
		if !ok {
			fileGroup.unlock()
			continue
		}

		for diagnostic := range node.Diagnostics.Values() {
			diagnosticSet.Add(diagnostic)
		}
		fileGroup.unlock()
	}

	file.Lock()
	defer file.Unlock()

	if file.Version == -1 && diagnosticSet.Len() == 0 {
		return
	}

	lspDiagnostics := make([]*schema.Diagnostic, 0, diagnosticSet.Len())
	for diagnostic := range diagnosticSet.Values() {
		lspDiagnostics = append(
			lspDiagnostics,
			l.diagnosticToLSP(diagnostic, file),
		)
	}

	notification := &schema.PublishDiagnosticsNotification{
		JSONRPC: "2.0",
		Method:  "textDocument/publishDiagnostics",
		Params: schema.PublishDiagnosticsParams{
			URI:         l.filePathToLSP(file.Name),
			Version:     (*schema.Integer)(&file.Version),
			Diagnostics: lspDiagnostics,
		},
	}
	l.addWriteMessageTask(notification)
}

func (l *lsp) diagnosticToLSP(diagnostic *diagnostic.Diagnostic, file *File) *schema.Diagnostic {
	result := &schema.Diagnostic{
		Range:    l.spanToLSP(diagnostic.Span, file),
		Severity: new(l.severityToLSP(diagnostic.Severity)),
		Source:   new("elk"),
		Message:  l.diagnosticMessageToLSP(diagnostic.Message),
	}

	var relatedInformation []*schema.DiagnosticRelatedInformation
	parent := diagnostic.Location.Parent
	parentIndex := 1
	for parent != nil {
		relatedInformation = append(
			relatedInformation,
			l.locationToDiagnosticRelatedInformation(parent, file, parentIndex),
		)
		parent = parent.Parent
		parentIndex++
	}
	result.RelatedInformation = relatedInformation

	return result
}

func (l *lsp) locationToDiagnosticRelatedInformation(loc *position.Location, file *File, index int) *schema.DiagnosticRelatedInformation {
	return &schema.DiagnosticRelatedInformation{
		Location: l.locationToLSP(loc, file),
		Message:  fmt.Sprintf("parent location %d", index),
	}
}

func (l *lsp) locationToLSP(loc *position.Location, file *File) *schema.Location {
	return &schema.Location{
		URI:   l.filePathToLSP(loc.FilePath),
		Range: l.spanToLSP(loc.Span, file),
	}
}

func (l *lsp) spanToLSP(span *position.Span, file *File) *schema.Range {
	return &schema.Range{
		Start: l.positionToLSP(span.StartPos, file),
		// Elk spans include the last character. LSP range ends are exclusive.
		End: l.byteOffsetToLSPPosition(span.EndPos.ByteOffset+1, file),
	}
}

func (l *lsp) byteOffsetToLSPPosition(byteOffset int, file *File) *schema.Position {
	content := file.Content
	if byteOffset < 0 {
		byteOffset = 0
	}
	if byteOffset > len(content) {
		byteOffset = len(content)
	}

	return &schema.Position{
		Line:      schema.UInteger(bytes.Count(content[:byteOffset], []byte{'\n'})),
		Character: l.byteOffsetToLSP(byteOffset, content),
	}
}

func (l *lsp) byteOffsetToLSP(byteOffset int, fileContent []byte) schema.UInteger {
	if byteOffset > len(fileContent) {
		byteOffset = len(fileContent)
	}
	lineStart := bytes.LastIndexByte(fileContent[:byteOffset], '\n') + 1
	line := fileContent[lineStart:byteOffset]
	switch l.positionEncoding {
	case schema.PositionEncodingKindEnum.UTF8:
		return schema.UInteger(len(line))
	case schema.PositionEncodingKindEnum.UTF32:
		return schema.UInteger(utf8.RuneCount(line))
	default:
		return schema.UInteger(utf16CodeUnits(line))
	}
}

func utf16CodeUnits(b []byte) int {
	n := 0
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		n += utf16.RuneLen(r)
	}
	return n
}

func (l *lsp) positionToLSP(pos *position.Position, file *File) *schema.Position {
	return &schema.Position{
		Line:      schema.UInteger(pos.Line - 1),
		Character: l.byteOffsetToLSP(pos.ByteOffset, file.Content),
	}
}

func (l *lsp) lspRangeToByteOffsets(rng *schema.Range, file *File) (start int, end int) {
	return l.lspPositionToByteOffset(rng.Start, file.Content),
		l.lspPositionToByteOffset(rng.End, file.Content)
}

func (l *lsp) lspPositionToByteOffset(pos *schema.Position, fileContent []byte) int {
	lineStart := 0
	for range int(pos.Line) {
		nl := bytes.IndexByte(fileContent[lineStart:], '\n')
		if nl < 0 {
			return len(fileContent)
		}
		lineStart += nl + 1
	}

	lineEnd := len(fileContent)
	if nl := bytes.IndexByte(fileContent[lineStart:], '\n'); nl >= 0 {
		lineEnd = lineStart + nl
	}

	return lineStart + l.lspCharacterToByteOffset(fileContent[lineStart:lineEnd], int(pos.Character))
}

func (l *lsp) lspCharacterToByteOffset(line []byte, character int) int {
	if character <= 0 {
		return 0
	}

	switch l.positionEncoding {
	case schema.PositionEncodingKindEnum.UTF8:
		if character > len(line) {
			return len(line)
		}
		return character
	case schema.PositionEncodingKindEnum.UTF32:
		offset := 0
		for i := 0; i < character && offset < len(line); i++ {
			_, size := utf8.DecodeRune(line[offset:])
			offset += size
		}
		return offset
	default:
		offset := 0
		remaining := character
		for remaining > 0 && offset < len(line) {
			r, size := utf8.DecodeRune(line[offset:])
			units := utf16.RuneLen(r)
			if units < 1 {
				units = 1
			}
			if units > remaining {
				break
			}
			remaining -= units
			offset += size
		}
		return offset
	}
}

const URIFilePrefix = "file://"

func (l *lsp) filePathToLSP(filePath string) schema.DocumentUri {
	return schema.DocumentUri(fmt.Sprintf("%s%s", URIFilePrefix, filepath.ToSlash(filePath)))
}

func (l *lsp) lspURIToFilePath(uri schema.DocumentUri) string {
	trimmed := strings.TrimPrefix(string(uri), URIFilePrefix)
	return filepath.FromSlash(trimmed)
}

func (l *lsp) diagnosticMessageToLSP(message string) schema.LSPAny {
	if !l.diagnosticsMarkupMessageSupported {
		return message
	}

	return &schema.MarkupContent{
		Kind:  schema.MarkupKindEnum.Markdown,
		Value: message,
	}
}

func (l *lsp) severityToLSP(severity diagnostic.Severity) schema.DiagnosticSeverity {
	switch severity {
	case diagnostic.WARN:
		return schema.DiagnosticSeverityEnum.Warning
	case diagnostic.INFO:
		return schema.DiagnosticSeverityEnum.Information
	default:
		return schema.DiagnosticSeverityEnum.Error
	}
}
