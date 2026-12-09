package lsp

import (
	"github.com/elk-language/elk/lsp/types"
)

func buildErrorResponse(reqId string, method string, code types.ErrorCodes, message string) *types.ResponseMessage {
	return &types.ResponseMessage{
		JSONRPC: "2.0",
		ID:      new(reqId),
		Error: &types.ResponseError{
			Code:    code,
			Message: message,
		},
	}
}
