package lsp

import (
	"bufio"
	"encoding/json/v2"

	"github.com/elk-language/elk/lsp/types"
)

func (l *lsp) handleInitializeRequest(content []byte, out *bufio.Writer) error {
	var request types.InitializeRequest
	err := json.Unmarshal(content, &request)
	if err != nil {
		return err
	}

	clientCapabilities := request.Params.Capabilities

	window := clientCapabilities.Window
	if window != nil {
		if window.WorkDoneProgress != nil {
			l.workDoneProgressSupported = *window.WorkDoneProgress
		}
		if showDocument := window.ShowDocument; showDocument != nil {
			l.showDocumentSupported = showDocument.Support
		}

		if showMessage := window.ShowMessage; showMessage != nil {
			if actionItem := showMessage.MessageActionItem; actionItem != nil {
				if actionItem.AdditionalPropertiesSupport != nil {
					l.additionalPropertiesSupported = *actionItem.AdditionalPropertiesSupport
				}
			}
		}
	}

	if workspace := clientCapabilities.Workspace; workspace != nil {
		if applyEdit := workspace.ApplyEdit; applyEdit != nil {
			l.workspaceApplyEditSupported = *applyEdit
		}
		if edit := workspace.WorkspaceEdit; edit != nil {
			if edit.SnippetEditSupport != nil {
				l.snippetTextEditSupported = *edit.SnippetEditSupport
			}
			if edit.DocumentChanges != nil {
				l.documentChangesSupported = *edit.DocumentChanges
			}
		}
		if didChangeWatchedFiles := workspace.DidChangeWatchedFiles; didChangeWatchedFiles != nil {
			if didChangeWatchedFiles.RelativePatternSupport != nil {
				l.didChangeWatchedFilesRelativePatternSupported = *didChangeWatchedFiles.RelativePatternSupport
			}
		}
		if workspace.Configuration != nil {
			l.workspaceConfigurationSupported = *workspace.Configuration
		}
		if semanticTokens := workspace.SemanticTokens; semanticTokens != nil {
			l.semanticTokensRefreshSupported = *semanticTokens.RefreshSupport
		}
		if codeLens := workspace.CodeLens; codeLens != nil {
			l.codeLensRefreshSupported = *codeLens.RefreshSupport
		}
		if inlayHints := workspace.InlayHint; inlayHints != nil {
			l.inlayHintsRefreshSupported = *inlayHints.RefreshSupport
		}
		if diagnostics := workspace.Diagnostics; diagnostics != nil {
			l.diagnosticsRefreshSupported = *diagnostics.RefreshSupport
		}
		if foldingRange := workspace.FoldingRange; foldingRange != nil {
			l.foldingRangeRefreshSupported = *foldingRange.RefreshSupport
		}
	}

	if text := clientCapabilities.TextDocument; text != nil {
		if completion := text.Completion; completion != nil {
			if completionItem := completion.CompletionItem; completionItem != nil {
				if completionItem.SnippetSupport != nil {
					l.completionSnippetsSupported = *completionItem.SnippetSupport
				}
				if completionItem.CommitCharactersSupport != nil {
					l.completionCommitCharactersSupported = *completionItem.CommitCharactersSupport
				}
				if completionItem.PreselectSupport != nil {
					l.completionPreselectSupported = *completionItem.PreselectSupport
				}
				if completionItem.TagSupport != nil {
					l.completionTagsSupported = true
				}
				if completionItem.InsertReplaceSupport != nil {
					l.completionInsertReplaceSupported = *completionItem.InsertReplaceSupport
				}
				if completionItem.LabelDetailsSupport != nil {
					l.completionLabelDetailsSupported = *completionItem.LabelDetailsSupport
				}
			}
		}
		if signatureHelp := text.SignatureHelp; signatureHelp != nil {
			if signatureInfo := signatureHelp.SignatureInformation; signatureInfo != nil {
				if signatureInfo.ActiveParameterSupport != nil {
					l.signatureHelpActiveParameterSupported = *signatureInfo.ActiveParameterSupport
				}
				if signatureInfo.NoActiveParameterSupport != nil {
					l.signatureHelpNoActiveParameterSupported = *signatureInfo.NoActiveParameterSupport
				}
			}
		}
		if docSymbol := text.DocumentSymbol; docSymbol != nil {
			if hierarchySupport := docSymbol.HierarchicalDocumentSymbolSupport; hierarchySupport != nil {
				l.documentSymbolHierarchySupported = *hierarchySupport
			}
		}
		if codeAction := text.CodeAction; codeAction != nil {
			if codeActionLiteralSupport := codeAction.CodeActionLiteralSupport; codeActionLiteralSupport != nil {
				l.codeActionLiteralSupported = true
			}
		}
		if publishDiagnostics := text.PublishDiagnostics; publishDiagnostics != nil {
			if relatedInformationSupport := publishDiagnostics.RelatedInformation; relatedInformationSupport != nil {
				l.publishDiagnosticsRelatedInformationSupported = *relatedInformationSupport
			}
		}
		if semanticTokens := text.SemanticTokens; semanticTokens != nil {
			if augmentsSyntaxTokens := semanticTokens.AugmentsSyntaxTokens; augmentsSyntaxTokens != nil {
				l.semanticTokensAugmentSyntaxTokens = *augmentsSyntaxTokens
			}
		}
		if diagnostics := text.Diagnostic; diagnostics != nil {
			if relatedInfo := diagnostics.RelatedInformation; relatedInfo != nil {
				l.diagnosticsRelatedInformationSupported = *relatedInfo
			}
			if markupMessageSupport := diagnostics.MarkupMessageSupport; markupMessageSupport != nil {
				l.diagnosticsMarkupMessageSupported = *markupMessageSupport
			}
		}
	}

	return nil
}

func (l *lsp) buildInitializeResponse() {

}
