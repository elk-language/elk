package lsp

import (
	"github.com/elk-language/elk/lsp/schema"
)

func buildErrorResponse(reqId string, method string, code schema.ErrorCodes, message string) *schema.ResponseMessage {
	return &schema.ResponseMessage{
		JSONRPC: "2.0",
		ID:      new(reqId),
		Error: &schema.ResponseError{
			Code:    code,
			Message: message,
		},
	}
}
