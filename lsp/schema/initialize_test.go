package schema

import (
	"encoding/json/v2"
	"testing"
)

func TestInitializeRequestVSCodeSemanticTokens(t *testing.T) {
	payload := []byte(`{
		"jsonrpc":"2.0",
		"id":0,
		"method":"initialize",
		"params":{
			"processId":123,
			"capabilities":{
				"workspace":{
					"semanticTokens":{"refreshSupport":true}
				},
				"textDocument":{
					"semanticTokens":{
						"dynamicRegistration":true,
						"requests":{
							"range":true,
							"full":{"delta":true}
						},
						"tokenTypes":["keyword"],
						"tokenModifiers":["declaration"],
						"formats":["relative"],
						"overlappingTokenSupport":false,
						"multilineTokenSupport":false,
						"serverCancelSupport":true,
						"augmentsSyntaxTokens":true
					}
				},
				"general":{
					"positionEncodings":["utf-16"]
				}
			}
		}
	}`)

	var req InitializeRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		t.Fatalf("unmarshal VSCode initialize request: %v", err)
	}

	full, ok := req.Params.Capabilities.TextDocument.SemanticTokens.Requests.Full.(map[string]any)
	if !ok {
		t.Fatalf("full = %#v, want object", req.Params.Capabilities.TextDocument.SemanticTokens.Requests.Full)
	}
	if full["delta"] != true {
		t.Fatalf("full.delta = %#v, want true", full["delta"])
	}
}

func TestInitializeRequestSemanticTokensBooleanFull(t *testing.T) {
	payload := []byte(`{
		"jsonrpc":"2.0",
		"id":0,
		"method":"initialize",
		"params":{
			"capabilities":{
				"textDocument":{
					"semanticTokens":{
						"requests":{
							"range":{},
							"full":true
						},
						"tokenTypes":[],
						"tokenModifiers":[],
						"formats":["relative"]
					}
				}
			}
		}
	}`)

	var req InitializeRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		t.Fatalf("unmarshal boolean/object semantic tokens request: %v", err)
	}
	if req.Params.Capabilities.TextDocument.SemanticTokens.Requests.Full != true {
		t.Fatalf("full = %#v, want true", req.Params.Capabilities.TextDocument.SemanticTokens.Requests.Full)
	}
}
