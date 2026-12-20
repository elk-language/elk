package schema

// The initialize request is sent as the first request from the client to the server
type InitializeRequest struct {
	RequestMessage
	Params InitializeParams `json:"params"`
}

type InitializeResponse struct {
	ResponseMessage
	Result InitializeResult `json:"result"`
}

type InitializeParams struct {
	WorkDoneProgressParams

	/**
	 * The process Id of the parent process that started the server. Is null if
	 * the process has not been started by another process. If the parent
	 * process is not alive then the server should exit (see exit notification)
	 * its process.
	 */
	ProcessId *int `json:"processId,omitempty"`

	/**
	 * Information about the client
	 *
	 * @since 3.15.0
	 */
	ClientInfo *ClientInfo `json:"clientInfo,omitempty"`

	/**
	 * The locale the client is currently showing the user interface
	 * in. This must not necessarily be the locale of the operating
	 * system.
	 *
	 * Uses IETF language tags as the value's syntax
	 * (See https://en.wikipedia.org/wiki/IETF_language_tag)
	 *
	 * @since 3.16.0
	 */
	Locale string `json:"locale,omitempty"`

	/**
	 * The rootPath of the workspace. Is null
	 * if no folder is open.
	 *
	 * @deprecated in favour of `rootUri`.
	 */
	RootPath *string `json:"rootPath,omitempty"`

	/**
	 * The rootUri of the workspace. Is null if no
	 * folder is open. If both `rootPath` and `rootUri` are set
	 * `rootUri` wins.
	 *
	 * @deprecated in favour of `workspaceFolders`
	 */
	RootUri *DocumentUri `json:"rootUri,omitempty"`

	/**
	 * User provided initialization options.
	 */
	InitializationOptions any `json:"initializationOptions"`

	/**
	 * The capabilities provided by the client (editor or tool)
	 */
	Capabilities ClientCapabilities `json:"capabilities"`

	/**
	 * The initial trace setting. If omitted trace is disabled ('off').
	 */
	Trace *TraceValue `json:"trace,omitempty"`

	/**
	 * The workspace folders configured in the client when the server starts.
	 * This property is only available if the client supports workspace folders.
	 * It can be `null` if the client supports workspace folders but none are
	 * configured.
	 *
	 * @since 3.6.0
	 */
	WorkspaceFolders []WorkspaceFolder `json:"workspaceFolders"`
}

/**
 * Information about the client
 *
 * @since 3.15.0
 */
type ClientInfo struct {
	/**
	 * The name of the client as defined by the client.
	 */
	Name string `json:"name"`

	/**
	 * The client's version as defined by the client.
	 */
	Version *string `json:"version,omitempty"`
}

type ClientCapabilities struct {
	/**
	 * Workspace specific client capabilities.
	 */
	Workspace *WorkspaceClientCapabilities `json:"workspace,omitempty"`

	/**
	 * Text document specific client capabilities.
	 */
	TextDocument *TextDocumentClientCapabilities `json:"textDocument,omitempty"`

	/**
	 * Capabilities specific to the notebook document support.
	 *
	 * @since 3.17.0
	 */
	NotebookDocument *NotebookDocumentClientCapabilities `json:"notebookDocument,omitempty"`

	/**
	 * Window specific client capabilities.
	 */
	Window *WindowClientCapabilities `json:"window,omitempty"`

	/**
	 * General client capabilities.
	 *
	 * @since 3.16.0
	 */
	General *GeneralClientCapabilities `json:"general,omitempty"`

	/**
	 * Experimental client capabilities.
	 */
	Experimental LSPAny `json:"experimental,omitempty"`
}

type WorkspaceClientCapabilities struct {
	/**
	 * The client supports applying batch edits
	 * to the workspace by supporting the request
	 * 'workspace/applyEdit'
	 */
	ApplyEdit *bool `json:"applyEdit,omitempty"`

	/**
	 * Capabilities specific to `WorkspaceEdit`s
	 */
	WorkspaceEdit *WorkspaceEditClientCapabilities `json:"workspaceEdit,omitempty"`

	/**
	 * Capabilities specific to the `workspace/didChangeConfiguration`
	 * notification.
	 */
	DidChangeConfiguration *DidChangeConfigurationClientCapabilities `json:"didChangeConfiguration,omitempty"`

	/**
	 * Capabilities specific to the `workspace/didChangeWatchedFiles`
	 * notification.
	 */
	DidChangeWatchedFiles *DidChangeWatchedFilesClientCapabilities `json:"didChangeWatchedFiles,omitempty"`

	/**
	 * Capabilities specific to the `workspace/symbol` request.
	 */
	Symbol *WorkspaceSymbolClientCapabilities `json:"symbol,omitempty"`

	/**
	 * Capabilities specific to the `workspace/executeCommand` request.
	 */
	ExecuteCommand *ExecuteCommandClientCapabilities `json:"executeCommand,omitempty"`

	/**
	 * The client has support for workspace folders.
	 *
	 * @since 3.6.0
	 */
	WorkspaceFolders *bool `json:"workspaceFolders,omitempty"`

	/**
	 * The client supports `workspace/configuration` requests.
	 *
	 * @since 3.6.0
	 */
	Configuration *bool `json:"configuration,omitempty"`

	/**
	 * Capabilities specific to the semantic token requests scoped to the
	 * workspace.
	 *
	 * @since 3.16.0
	 */
	SemanticTokens *SemanticTokensWorkspaceClientCapabilities `json:"semanticTokens,omitempty"`

	/**
	 * Capabilities specific to the code lens requests scoped to the
	 * workspace.
	 *
	 * @since 3.16.0
	 */
	CodeLens *CodeLensWorkspaceClientCapabilities `json:"codeLens,omitempty"`

	/**
	 * The client has support for file requests/notifications.
	 *
	 * @since 3.16.0
	 */
	FileOperations *FileOperationClientCapabilities `json:"fileOperations,omitempty"`

	/**
	 * Client workspace capabilities specific to inline values.
	 *
	 * @since 3.17.0
	 */
	InlineValue *InlineValueWorkspaceClientCapabilities `json:"inlineValue,omitempty"`

	/**
	 * Client workspace capabilities specific to inlay hints.
	 *
	 * @since 3.17.0
	 */
	InlayHint *InlayHintWorkspaceClientCapabilities `json:"inlayHint,omitempty"`

	/**
	 * Client workspace capabilities specific to diagnostics.
	 *
	 * @since 3.17.0.
	 */
	Diagnostics *DiagnosticWorkspaceClientCapabilities `json:"diagnostics,omitempty"`

	/**
	 * Capabilities specific to the folding range requests
	 * scoped to the workspace.
	 *
	 * @since 3.18.0
	 */
	FoldingRange *FoldingRangeWorkspaceClientCapabilities `json:"foldingRange,omitempty"`

	/**
	 * Capabilities specific to the `workspace/textDocumentContent`
	 * request.
	 *
	 * @since 3.18.0
	 */
	TextDocumentContent *TextDocumentContentClientCapabilities `json:"textDocumentContent,omitempty"`
}

type WorkspaceEditClientCapabilities struct {
	/**
	 * The client supports versioned document changes in `WorkspaceEdit`s.
	 */
	DocumentChanges *bool `json:"documentChanges,omitempty"`

	/**
	 * The resource operations the client supports. Clients should at least
	 * support 'create', 'rename', and 'delete' for files and folders.
	 *
	 * @since 3.13.0
	 */
	ResourceOperations []ResourceOperationKind `json:"resourceOperations,omitempty"`

	/**
	 * The failure handling strategy of a client if applying the workspace edit
	 * fails.
	 *
	 * @since 3.13.0
	 */
	FailureHandling *FailureHandlingKind `json:"failureHandling,omitempty"`

	/**
	 * Whether the client normalizes line endings to the client specific
	 * setting.
	 * If set to `true`, the client will normalize line ending characters
	 * in a workspace edit to the client specific new line character(s).
	 *
	 * @since 3.16.0
	 */
	NormalizesLineEndings *bool `json:"normalizesLineEndings,omitempty"`

	/**
	 * Whether the client in general supports change annotations on text edits,
	 * create file, rename file, and delete file changes.
	 *
	 * @since 3.16.0
	 */
	ChangeAnnotationSupport *ChangeAnnotationsSupportOptions `json:"changeAnnotationSupport,omitempty"`

	/**
	 * Whether the client supports `WorkspaceEditMetadata` in `WorkspaceEdit`s.
	 *
	 * @since 3.18.0
	 */
	MetadataSupport *bool `json:"metadataSupport,omitempty"`

	/**
	 * Whether the client supports snippets as text edits.
	 *
	 * @since 3.18.0
	 */
	SnippetEditSupport *bool `json:"snippetEditSupport,omitempty"`
}

type ChangeAnnotationsSupportOptions struct {
	/**
	 * Whether the client groups edits with equal labels into tree nodes,
	 * for instance all edits labelled with "Changes in Strings" would
	 * be a tree node.
	 */
	GroupsOnLabel *bool `json:"groupsOnLabel,omitempty"`
}

type DidChangeConfigurationClientCapabilities struct {
	/**
	 * Did change configuration notification supports dynamic registration.
	 *
	 * @since 3.6.0 to support the new pull model.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type DidChangeWatchedFilesClientCapabilities struct {
	/**
	 * Did change watched files notification supports dynamic registration.
	 * Please note that the current protocol doesn't support static
	 * configuration for file changes from the server side.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Whether the client has support for relative patterns
	 * or not.
	 *
	 * @since 3.17.0
	 */
	RelativePatternSupport *bool `json:"relativePatternSupport,omitempty"`
}

type WorkspaceSymbolClientCapabilities struct {
	/**
	 * Symbol request supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Specific capabilities for the `SymbolKind` in the `workspace/symbol`
	 * request.
	 */
	SymbolKind *ClientSymbolKindOptions `json:"symbolKind,omitempty"`

	/**
	 * The client supports tags on `SymbolInformation` and `WorkspaceSymbol`.
	 * Clients supporting tags have to handle unknown tags gracefully.
	 *
	 * @since 3.16.0
	 */
	TagSupport *ClientSymbolTagOptions `json:"tagSupport,omitempty"`

	/**
	 * The client supports partial workspace symbols. The client will send the
	 * request `workspaceSymbol/resolve` to the server to resolve additional
	 * properties.
	 *
	 * @since 3.17.0
	 */
	ResolveSupport *ClientSymbolResolveOptions `json:"resolveSupport,omitempty"`
}

type ClientSymbolKindOptions struct {
	/**
	 * The symbol kind values the client supports. When this
	 * property exists the client also guarantees that it will
	 * handle values outside its set gracefully and falls back
	 * to a default value when unknown.
	 *
	 * If this property is not present the client only supports
	 * the symbol kinds from `File` to `Array` as defined in
	 * the initial version of the protocol.
	 */
	ValueSet []SymbolKind `json:"valueSet,omitempty"`
}

type ClientSymbolTagOptions struct {
	/**
	 * The tags supported by the client.
	 */
	ValueSet []SymbolTag `json:"valueSet"`
}

type ClientSymbolResolveOptions struct {
	/**
	 * The properties that a client can resolve lazily. Usually
	 * `location.range`
	 */
	Properties []string `json:"properties"`
}

type ExecuteCommandClientCapabilities struct {
	/**
	 * Execute command supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type SemanticTokensWorkspaceClientCapabilities struct {
	/**
	 * Whether the client implementation supports a refresh request sent from
	 * the server to the client.
	 *
	 * Note that this event is global and will force the client to refresh all
	 * semantic tokens currently shown. It should be used with absolute care
	 * and is useful for situation where a server, for example, detects a project
	 * wide change that requires such a calculation.
	 */
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

type CodeLensWorkspaceClientCapabilities struct {
	/**
	 * Whether the client implementation supports a refresh request sent from the
	 * server to the client.
	 *
	 * Note that this event is global and will force the client to refresh all
	 * code lenses currently shown. It should be used with absolute care and is
	 * useful for situation where a server, for example, detects a project wide
	 * change that requires such a calculation.
	 */
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

/**
 * Capabilities relating to events from file operations by the user in the client.
 *
 * These events do not come from the file system, they come from user operations
 * like renaming a file in the UI.
 *
 * @since 3.16.0
 */
type FileOperationClientCapabilities struct {
	/**
	 * Whether the client supports dynamic registration for
	 * file requests/notifications.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client has support for sending didCreateFiles notifications.
	 */
	DidCreate *bool `json:"didCreate,omitempty"`

	/**
	 * The client has support for sending willCreateFiles requests.
	 */
	WillCreate *bool `json:"willCreate,omitempty"`

	/**
	 * The client has support for sending didRenameFiles notifications.
	 */
	DidRename *bool `json:"didRename,omitempty"`

	/**
	 * The client has support for sending willRenameFiles requests.
	 */
	WillRename *bool `json:"willRename,omitempty"`

	/**
	 * The client has support for sending didDeleteFiles notifications.
	 */
	DidDelete *bool `json:"didDelete,omitempty"`

	/**
	 * The client has support for sending willDeleteFiles requests.
	 */
	WillDelete *bool `json:"willDelete,omitempty"`
}

/**
 * Client workspace capabilities specific to inline values.
 *
 * @since 3.17.0
 */
type InlineValueWorkspaceClientCapabilities struct {
	/**
	 * Whether the client implementation supports a refresh request sent from
	 * the server to the client.
	 *
	 * Note that this event is global and will force the client to refresh all
	 * inline values currently shown. It should be used with absolute care and
	 * is useful for situations where a server, for example, detects a project
	 * wide change that requires such a calculation.
	 */
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

/**
 * Client workspace capabilities specific to inlay hints.
 *
 * @since 3.17.0
 */
type InlayHintWorkspaceClientCapabilities struct {
	/**
	 * Whether the client implementation supports a refresh request sent from
	 * the server to the client.
	 *
	 * Note that this event is global and will force the client to refresh all
	 * inlay hints currently shown. It should be used with absolute care and
	 * is useful for situations where a server, for example, detects a project wide
	 * change that requires such a calculation.
	 */
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

/**
 * Workspace client capabilities specific to diagnostic pull requests.
 *
 * @since 3.17.0
 */
type DiagnosticWorkspaceClientCapabilities struct {
	/**
	 * Whether the client implementation supports a refresh request sent from
	 * the server to the client.
	 *
	 * Note that this event is global and will force the client to refresh all
	 * pulled diagnostics currently shown. It should be used with absolute care
	 * and is useful for situation where a server, for example, detects a project
	 * wide change that requires such a calculation.
	 */
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

type FoldingRangeWorkspaceClientCapabilities struct {
	/**
	 * Whether the client implementation supports a refresh request sent from the
	 * server to the client.
	 *
	 * Note that this event is global and will force the client to refresh all
	 * folding ranges currently shown. It should be used with absolute care and is
	 * useful for situation where a server, for example, detects a project wide
	 * change that requires such a calculation.
	 *
	 * @since 3.18.0
	 */
	RefreshSupport *bool `json:"refreshSupport,omitempty"`
}

/**
 * Client capabilities for a text document content provider.
 *
 * @since 3.18.0
 */
type TextDocumentContentClientCapabilities struct {
	/**
	 * Text document content provider supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

/**
 * Text document specific client capabilities.
 */
type TextDocumentClientCapabilities struct {
	/**
	 * Defines which synchronization capabilities the client supports.
	 */
	Synchronization *TextDocumentSyncClientCapabilities `json:"synchronization,omitempty"`

	/**
	 * Defines which filters the client supports.
	 *
	 * @since 3.18.0
	 */
	Filters *TextDocumentFilterClientCapabilities `json:"filters,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/completion` request.
	 */
	Completion *CompletionClientCapabilities `json:"completion,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/hover` request.
	 */
	Hover *HoverClientCapabilities `json:"hover,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/signatureHelp` request.
	 */
	SignatureHelp *SignatureHelpClientCapabilities `json:"signatureHelp,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/declaration` request.
	 *
	 * @since 3.14.0
	 */
	Declaration *DeclarationClientCapabilities `json:"declaration,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/definition` request.
	 */
	Definition *DefinitionClientCapabilities `json:"definition,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/typeDefinition` request.
	 *
	 * @since 3.6.0
	 */
	TypeDefinition *TypeDefinitionClientCapabilities `json:"typeDefinition,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/implementation` request.
	 *
	 * @since 3.6.0
	 */
	Implementation *ImplementationClientCapabilities `json:"implementation,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/references` request.
	 */
	References *ReferenceClientCapabilities `json:"references,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/documentHighlight` request.
	 */
	DocumentHighlight *DocumentHighlightClientCapabilities `json:"documentHighlight,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/documentSymbol` request.
	 */
	DocumentSymbol *DocumentSymbolClientCapabilities `json:"documentSymbol,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/codeAction` request.
	 */
	CodeAction *CodeActionClientCapabilities `json:"codeAction,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/codeLens` request.
	 */
	CodeLens *CodeLensClientCapabilities `json:"codeLens,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/documentLink` request.
	 */
	DocumentLink *DocumentLinkClientCapabilities `json:"documentLink,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/documentColor` and the
	 * `textDocument/colorPresentation` request.
	 *
	 * @since 3.6.0
	 */
	ColorProvider *DocumentColorClientCapabilities `json:"colorProvider,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/formatting` request.
	 */
	Formatting *DocumentFormattingClientCapabilities `json:"formatting,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/rangeFormatting` and
	 * `textDocument/rangesFormatting requests.
	 */
	RangeFormatting *DocumentRangeFormattingClientCapabilities `json:"rangeFormatting,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/onTypeFormatting` request.
	 */
	OnTypeFormatting *DocumentOnTypeFormattingClientCapabilities `json:"onTypeFormatting,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/rename` request.
	 */
	Rename *RenameClientCapabilities `json:"rename,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/publishDiagnostics`
	 * notification.
	 */
	PublishDiagnostics *PublishDiagnosticsClientCapabilities `json:"publishDiagnostics,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/foldingRange` request.
	 *
	 * @since 3.10.0
	 */
	FoldingRange *FoldingRangeClientCapabilities `json:"foldingRange,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/selectionRange` request.
	 *
	 * @since 3.15.0
	 */
	SelectionRange *SelectionRangeClientCapabilities `json:"selectionRange,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/linkedEditingRange` request.
	 *
	 * @since 3.16.0
	 */
	LinkedEditingRange *LinkedEditingRangeClientCapabilities `json:"linkedEditingRange,omitempty"`

	/**
	 * Capabilities specific to the various call hierarchy requests.
	 *
	 * @since 3.16.0
	 */
	CallHierarchy *CallHierarchyClientCapabilities `json:"callHierarchy,omitempty"`

	/**
	 * Capabilities specific to the various semantic token requests.
	 *
	 * @since 3.16.0
	 */
	SemanticTokens *SemanticTokensClientCapabilities `json:"semanticTokens,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/moniker` request.
	 *
	 * @since 3.16.0
	 */
	Moniker *MonikerClientCapabilities `json:"moniker,omitempty"`

	/**
	 * Capabilities specific to the various type hierarchy requests.
	 *
	 * @since 3.17.0
	 */
	TypeHierarchy *TypeHierarchyClientCapabilities `json:"typeHierarchy,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/inlineValue` request.
	 *
	 * @since 3.17.0
	 */
	InlineValue *InlineValueClientCapabilities `json:"inlineValue,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/inlayHint` request.
	 *
	 * @since 3.17.0
	 */
	InlayHint *InlayHintClientCapabilities `json:"inlayHint,omitempty"`

	/**
	 * Capabilities specific to the diagnostic pull model.
	 *
	 * @since 3.17.0
	 */
	Diagnostic *DiagnosticClientCapabilities `json:"diagnostic,omitempty"`

	/**
	 * Capabilities specific to the `textDocument/inlineCompletion` request.
	 *
	 * @since 3.18.0
	 */
	InlineCompletion *InlineCompletionClientCapabilities `json:"inlineCompletion,omitempty"`
}

type TextDocumentFilterClientCapabilities struct {
	/**
	 * The client supports Relative Patterns.
	 *
	 * @since 3.18.0
	 */
	RelativePatternSupport *bool `json:"relativePatternSupport,omitempty"`
}

type TextDocumentSyncClientCapabilities struct {
	/**
	 * Whether text document synchronization supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports sending will save notifications.
	 */
	WillSave *bool `json:"willSave,omitempty"`

	/**
	 * The client supports sending a will save request and
	 * waits for a response providing text edits which will
	 * be applied to the document before it is saved.
	 */
	WillSaveWaitUntil *bool `json:"willSaveWaitUntil,omitempty"`

	/**
	 * The client supports did save notifications.
	 */
	DidSave *bool `json:"didSave,omitempty"`
}

type CompletionClientCapabilities struct {
	/**
	 * Whether completion supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports the following `CompletionItem` specific
	 * capabilities.
	 */
	CompletionItem *ClientCompletionItemOptions `json:"completionItem,omitempty"`

	/**
	 * The client supports the following completion item kinds.
	 */
	CompletionItemKind *ClientCompletionItemOptionsKind `json:"completionItemKind,omitempty"`

	/**
	 * The client supports sending additional context information for a
	 * `textDocument/completion` request.
	 */
	ContextSupport *bool `json:"contextSupport,omitempty"`

	/**
	 * The client's default when the completion item doesn't provide an
	 * `insertTextMode` property.
	 *
	 * @since 3.17.0
	 */
	InsertTextMode *InsertTextMode `json:"insertTextMode,omitempty"`

	/**
	 * The client supports the following `CompletionList` specific
	 * capabilities.
	 *
	 * @since 3.17.0
	 */
	CompletionList *CompletionListCapabilities `json:"completionList,omitempty"`
}

type ClientCompletionItemOptions struct {
	/**
	 * Client supports snippets as insert text.
	 *
	 * A snippet can define tab stops and placeholders with `$1`, `$2`
	 * and `${3:foo}`. `$0` defines the final tab stop, it defaults to
	 * the end of the snippet. Placeholders with equal identifiers are linked,
	 * that is typing in one will update others too.
	 */
	SnippetSupport *bool `json:"snippetSupport,omitempty"`

	/**
	 * Client supports commit characters on a completion item.
	 */
	CommitCharactersSupport *bool `json:"commitCharactersSupport,omitempty"`

	/**
	 * Client supports the following content formats for the documentation
	 * property. The order describes the preferred format of the client.
	 */
	DocumentationFormat []MarkupKind `json:"documentationFormat,omitempty"`

	/**
	 * Client supports the deprecated property on a completion item.
	 */
	DeprecatedSupport *bool `json:"deprecatedSupport,omitempty"`

	/**
	 * Client supports the preselect property on a completion item.
	 */
	PreselectSupport *bool `json:"preselectSupport,omitempty"`

	/**
	 * Client supports the tag property on a completion item. Clients supporting
	 * tags have to handle unknown tags gracefully. Clients especially need to
	 * preserve unknown tags when sending a completion item back to the server in
	 * a resolve call.
	 *
	 * @since 3.15.0
	 */
	TagSupport *CompletionItemTagOptions `json:"tagSupport,omitempty"`

	/**
	 * Client support insert replace edit to control different behavior if a
	 * completion item is inserted in the text or should replace text.
	 *
	 * @since 3.16.0
	 */
	InsertReplaceSupport *bool `json:"insertReplaceSupport,omitempty"`

	/**
	 * Indicates which properties a client can resolve lazily on a completion
	 * item. Before version 3.16.0 only the predefined properties `documentation`
	 * and `details` could be resolved lazily.
	 *
	 * @since 3.16.0
	 */
	ResolveSupport *ClientCompletionItemResolveOptions `json:"resolveSupport,omitempty"`

	/**
	 * The client supports the `insertTextMode` property on
	 * a completion item to override the whitespace handling mode
	 * as defined by the client (see `insertTextMode`).
	 *
	 * @since 3.16.0
	 */
	InsertTextModeSupport *ClientCompletionItemInsertTextModeOptions `json:"insertTextModeSupport,omitempty"`

	/**
	 * The client has support for completion item label
	 * details (see also `CompletionItemLabelDetails`).
	 *
	 * @since 3.17.0
	 */
	LabelDetailsSupport *bool `json:"labelDetailsSupport,omitempty"`
}

type CompletionItemTagOptions struct {
	/**
	 * The tags supported by the client.
	 */
	ValueSet []CompletionItemTag `json:"valueSet"`
}

type ClientCompletionItemResolveOptions struct {
	/**
	 * The properties that a client can resolve lazily.
	 */
	Properties []string `json:"properties"`
}

type ClientCompletionItemInsertTextModeOptions struct {
	ValueSet []InsertTextMode `json:"valueSet"`
}

type ClientCompletionItemOptionsKind struct {
	/**
	 * The completion item kind values the client supports. When this
	 * property exists the client also guarantees that it will
	 * handle values outside its set gracefully and falls back
	 * to a default value when unknown.
	 *
	 * If this property is not present the client only supports
	 * the completion items kinds from `Text` to `Reference` as defined in
	 * the initial version of the protocol.
	 */
	ValueSet []CompletionItemKind `json:"valueSet,omitempty"`
}

/**
 * The client supports the following `CompletionList` specific
 * capabilities.
 *
 * @since 3.17.0
 */
type CompletionListCapabilities struct {
	/**
	 * The client supports the following itemDefaults on
	 * a completion list.
	 *
	 * The value lists the supported property names of the
	 * `CompletionList.itemDefaults` object. If omitted
	 * no properties are supported.
	 *
	 * @since 3.17.0
	 */
	ItemDefaults []string `json:"itemDefaults,omitempty"`

	/**
	 * Specifies whether the client supports `CompletionList.applyKind` to
	 * indicate how supported values from `completionList.itemDefaults`
	 * and `completion` will be combined.
	 *
	 * If a client supports `applyKind` it must support it for all fields
	 * that it supports that are listed in `CompletionList.applyKind`. This
	 * means when clients add support for new/future fields in completion
	 * items the MUST also support merge for them if those fields are
	 * defined in `CompletionList.applyKind`.
	 *
	 * @since 3.18.0
	 */
	ApplyKindSupport *bool `json:"applyKindSupport,omitempty"`
}

type HoverClientCapabilities struct {
	/**
	 * Whether hover supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Client supports the following content formats if the content
	 * property refers to a `literal of type MarkupContent`.
	 * The order describes the preferred format of the client.
	 */
	ContentFormat []MarkupKind `json:"contentFormat,omitempty"`
}

type SignatureHelpClientCapabilities struct {
	/**
	 * Whether signature help supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports the following `SignatureInformation`
	 * specific properties.
	 */
	SignatureInformation *ClientSignatureInformationOptions `json:"signatureInformation,omitempty"`

	/**
	 * The client supports sending additional context information for a
	 * `textDocument/signatureHelp` request. A client that opts into
	 * contextSupport will also support the `retriggerCharacters` on
	 * `SignatureHelpOptions`.
	 *
	 * @since 3.15.0
	 */
	ContextSupport *bool `json:"contextSupport,omitempty"`
}

type ClientSignatureInformationOptions struct {
	/**
	 * Client supports the following content formats for the documentation
	 * property. The order describes the preferred format of the client.
	 */
	DocumentationFormat []MarkupKind `json:"documentationFormat,omitempty"`

	/**
	 * Client capabilities specific to parameter information.
	 */
	ParameterInformation *ClientSignatureParameterInformationOptions `json:"parameterInformation,omitempty"`

	/**
	 * The client supports the `activeParameter` property on
	 * `SignatureInformation` literal.
	 *
	 * @since 3.16.0
	 */
	ActiveParameterSupport *bool `json:"activeParameterSupport,omitempty"`

	/**
	 * The client supports the `activeParameter` property on
	 * `SignatureHelp`/`SignatureInformation` being set to `null` to
	 * indicate that no parameter should be active.
	 *
	 * @since 3.18.0
	 */
	NoActiveParameterSupport *bool `json:"noActiveParameterSupport,omitempty"`
}

type ClientSignatureParameterInformationOptions struct {
	/**
	 * The client supports processing label offsets instead of a
	 * simple label string.
	 *
	 * @since 3.14.0
	 */
	LabelOffsetSupport *bool `json:"labelOffsetSupport,omitempty"`
}

type DeclarationClientCapabilities struct {
	/**
	 * Whether declaration supports dynamic registration. If this is set to
	 * `true`, the client supports the new `DeclarationRegistrationOptions`
	 * return value for the corresponding server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports additional metadata in the form of declaration links.
	 */
	LinkSupport *bool `json:"linkSupport,omitempty"`
}

type DefinitionClientCapabilities struct {
	/**
	 * Whether definition supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports additional metadata in the form of definition links.
	 *
	 * @since 3.14.0
	 */
	LinkSupport *bool `json:"linkSupport,omitempty"`
}

type TypeDefinitionClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration. If this is set to
	 * `true`, the client supports the new `TypeDefinitionRegistrationOptions`
	 * return value for the corresponding server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports additional metadata in the form of definition links.
	 *
	 * @since 3.14.0
	 */
	LinkSupport *bool `json:"linkSupport,omitempty"`
}

type ImplementationClientCapabilities struct {
	/**
	 * Whether the implementation supports dynamic registration. If this is set to
	 * `true`, the client supports the new `ImplementationRegistrationOptions`
	 * return value for the corresponding server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports additional metadata in the form of definition links.
	 *
	 * @since 3.14.0
	 */
	LinkSupport *bool `json:"linkSupport,omitempty"`
}

type ReferenceClientCapabilities struct {
	/**
	 * Whether references supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type DocumentHighlightClientCapabilities struct {
	/**
	 * Whether document highlight supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type DocumentSymbolClientCapabilities struct {
	/**
	 * Whether document symbol supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Specific capabilities for the `SymbolKind` in the
	 * `textDocument/documentSymbol` request.
	 */
	SymbolKind *ClientSymbolKindOptions `json:"symbolKind,omitempty"`

	/**
	 * The client supports hierarchical document symbols.
	 */
	HierarchicalDocumentSymbolSupport *bool `json:"hierarchicalDocumentSymbolSupport,omitempty"`

	/**
	 * The client supports tags on `SymbolInformation`. Tags are supported on
	 * `DocumentSymbol` if `hierarchicalDocumentSymbolSupport` is set to true.
	 * Clients supporting tags have to handle unknown tags gracefully.
	 *
	 * @since 3.16.0
	 */
	TagSupport *ClientSymbolTagOptions `json:"tagSupport,omitempty"`

	/**
	 * The client supports an additional label presented in the UI when
	 * registering a document symbol provider.
	 *
	 * @since 3.16.0
	 */
	LabelSupport *bool `json:"labelSupport,omitempty"`
}

type CodeActionClientCapabilities struct {
	/**
	 * Whether code action supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports code action literals as a valid
	 * response of the `textDocument/codeAction` request.
	 *
	 * @since 3.8.0
	 */
	CodeActionLiteralSupport *ClientCodeActionLiteralOptions `json:"codeActionLiteralSupport,omitempty"`

	/**
	 * Whether code action supports the `isPreferred` property.
	 *
	 * @since 3.15.0
	 */
	IsPreferredSupport *bool `json:"isPreferredSupport,omitempty"`

	/**
	 * Whether code action supports the `disabled` property.
	 *
	 * @since 3.16.0
	 */
	DisabledSupport *bool `json:"disabledSupport,omitempty"`

	/**
	 * Whether code action supports the `data` property which is
	 * preserved between a `textDocument/codeAction` and a
	 * `codeAction/resolve` request.
	 *
	 * @since 3.16.0
	 */
	DataSupport *bool `json:"dataSupport,omitempty"`

	/**
	 * Whether the client supports resolving additional code action
	 * properties via a separate `codeAction/resolve` request.
	 *
	 * @since 3.16.0
	 */
	ResolveSupport *ClientCodeActionResolveOptions `json:"resolveSupport,omitempty"`

	/**
	 * Whether the client honors the change annotations in
	 * text edits and resource operations returned via the
	 * `CodeAction#edit` property by, for example, presenting
	 * the workspace edit in the user interface and asking
	 * for confirmation.
	 *
	 * @since 3.16.0
	 */
	HonorsChangeAnnotations *bool `json:"honorsChangeAnnotations,omitempty"`

	/**
	 * Whether the client supports documentation for a class of code actions.
	 *
	 * @since 3.18.0
	 */
	DocumentationSupport *bool `json:"documentationSupport,omitempty"`

	/**
	 * Client supports the tag property on a code action. Clients
	 * supporting tags have to handle unknown tags gracefully.
	 *
	 * @since 3.18.0
	 */
	TagSupport *CodeActionTagOptions `json:"tagSupport,omitempty"`
}

type ClientCodeActionLiteralOptions struct {
	/**
	 * The code action kind is supported with the following value
	 * set.
	 */
	CodeActionKind ClientCodeActionKindOptions `json:"codeActionKind"`
}

type ClientCodeActionKindOptions struct {
	/**
	 * The code action kind values the client supports. When this
	 * property exists the client also guarantees that it will
	 * handle values outside its set gracefully and falls back
	 * to a default value when unknown.
	 */
	ValueSet []CodeActionKind `json:"valueSet"`
}

type ClientCodeActionResolveOptions struct {
	/**
	 * The properties that a client can resolve lazily.
	 */
	Properties []string `json:"properties"`
}

type CodeActionTagOptions struct {
	/**
	 * The tags supported by the client.
	 */
	ValueSet []CodeActionTag `json:"valueSet"`
}

type CodeLensClientCapabilities struct {
	/**
	 * Whether code lens supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Whether the client supports resolving additional code lens
	 * properties via a separate `codeLens/resolve` request.
	 *
	 * @since 3.18.0
	 */
	ResolveSupport *ClientCodeLensResolveOptions `json:"resolveSupport,omitempty"`
}

/**
 * @since 3.18.0
 */
type ClientCodeLensResolveOptions struct {
	/**
	 * The properties that a client can resolve lazily.
	 */
	Properties []string `json:"properties"`
}

type DocumentLinkClientCapabilities struct {
	/**
	 * Whether document link supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Whether the client supports the `tooltip` property on `DocumentLink`.
	 *
	 * @since 3.15.0
	 */
	TooltipSupport *bool `json:"tooltipSupport,omitempty"`
}

type DocumentColorClientCapabilities struct {
	/**
	 * Whether document color supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type DocumentFormattingClientCapabilities struct {
	/**
	 * Whether formatting supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type DocumentRangeFormattingClientCapabilities struct {
	/**
	 * Whether formatting supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Whether the client supports formatting multiple ranges at once.
	 *
	 * @since 3.18.0
	 */
	RangesSupport *bool `json:"rangesSupport,omitempty"`
}

type DocumentOnTypeFormattingClientCapabilities struct {
	/**
	 * Whether on type formatting supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type RenameClientCapabilities struct {
	/**
	 * Whether rename supports dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Client supports testing for validity of rename operations
	 * before execution.
	 *
	 * @since version 3.12.0
	 */
	PrepareSupport *bool `json:"prepareSupport,omitempty"`

	/**
	 * Client supports the default behavior result
	 * (`{ defaultBehavior: boolean }`).
	 *
	 * The value indicates the default behavior used by the
	 * client.
	 *
	 * @since version 3.16.0
	 */
	PrepareSupportDefaultBehavior *PrepareSupportDefaultBehavior `json:"prepareSupportDefaultBehavior,omitempty"`

	/**
	 * Whether the client honors the change annotations in
	 * text edits and resource operations returned via the
	 * rename request's workspace edit by, for example, presenting
	 * the workspace edit in the user interface and asking
	 * for confirmation.
	 *
	 * @since 3.16.0
	 */
	HonorsChangeAnnotations *bool `json:"honorsChangeAnnotations,omitempty"`
}

type PublishDiagnosticsClientCapabilities struct {
	/**
	 * Whether the clients accepts diagnostics with related information.
	 */
	RelatedInformation *bool `json:"relatedInformation,omitempty"`

	/**
	 * Client supports the tag property to provide meta data about a diagnostic.
	 * Clients supporting tags have to handle unknown tags gracefully.
	 *
	 * @since 3.15.0
	 */
	TagSupport *ClientDiagnosticsTagOptions `json:"tagSupport,omitempty"`

	/**
	 * Whether the client interprets the version property of the
	 * `textDocument/publishDiagnostics` notification's parameter.
	 *
	 * @since 3.15.0
	 */
	VersionSupport *bool `json:"versionSupport,omitempty"`

	/**
	 * Client supports a codeDescription property.
	 *
	 * @since 3.16.0
	 */
	CodeDescriptionSupport *bool `json:"codeDescriptionSupport,omitempty"`

	/**
	 * Whether code action supports the `data` property which is
	 * preserved between a `textDocument/publishDiagnostics` and
	 * `textDocument/codeAction` request.
	 *
	 * @since 3.16.0
	 */
	DataSupport *bool `json:"dataSupport,omitempty"`
}

type ClientDiagnosticsTagOptions struct {
	/**
	 * The tags supported by the client.
	 */
	ValueSet []DiagnosticTag `json:"valueSet"`
}

type FoldingRangeClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration for folding range
	 * providers. If this is set to `true` the client supports the new
	 * `FoldingRangeRegistrationOptions` return value for the corresponding
	 * server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The maximum number of folding ranges that the client prefers to receive
	 * per document. The value serves as a hint, servers are free to follow the
	 * limit.
	 */
	RangeLimit *UInteger `json:"rangeLimit,omitempty"`

	/**
	 * If set, the client signals that it only supports folding complete lines.
	 * If set, client will ignore specified `startCharacter` and `endCharacter`
	 * properties in a FoldingRange.
	 */
	LineFoldingOnly *bool `json:"lineFoldingOnly,omitempty"`

	/**
	 * Specific options for the folding range kind.
	 *
	 * @since 3.17.0
	 */
	FoldingRangeKind *ClientFoldingRangeKindOptions `json:"foldingRangeKind,omitempty"`

	/**
	 * Specific options for the folding range.
	 *
	 * @since 3.17.0
	 */
	FoldingRange *ClientFoldingRangeOptions `json:"foldingRange,omitempty"`
}

type ClientFoldingRangeKindOptions struct {
	/**
	 * The folding range kind values the client supports. When this
	 * property exists the client also guarantees that it will
	 * handle values outside its set gracefully and falls back
	 * to a default value when unknown.
	 */
	ValueSet []FoldingRangeKind `json:"valueSet,omitempty"`
}

type ClientFoldingRangeOptions struct {
	/**
	 * If set, the client signals that it supports setting collapsedText on
	 * folding ranges to display custom labels instead of the default text.
	 *
	 * @since 3.17.0
	 */
	CollapsedText *bool `json:"collapsedText,omitempty"`
}

type SelectionRangeClientCapabilities struct {
	/**
	 * Whether the implementation supports dynamic registration for selection range
	 * providers. If this is set to `true`, the client supports the new
	 * `SelectionRangeRegistrationOptions` return value for the corresponding
	 * server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type LinkedEditingRangeClientCapabilities struct {
	/**
	 * Whether the implementation supports dynamic registration.
	 * If this is set to `true` the client supports the new
	 * `(TextDocumentRegistrationOptions & StaticRegistrationOptions)`
	 * return value for the corresponding server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type CallHierarchyClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration. If this is set to
	 * `true` the client supports the new `(TextDocumentRegistrationOptions &
	 * StaticRegistrationOptions)` return value for the corresponding server
	 * capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type SemanticTokensClientCapabilities struct {
	/**
	 * Whether the implementation supports dynamic registration. If this is set to
	 * `true`, the client supports the new `(TextDocumentRegistrationOptions &
	 * StaticRegistrationOptions)` return value for the corresponding server
	 * capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Which requests the client supports and might send to the server
	 * depending on the server's capability. Please note that clients might not
	 * show semantic tokens or degrade some of the user experience if a range
	 * or full request is advertised by the client but not provided by the
	 * server. If, for example, the client capability `requests.full` and
	 * `request.range` are both set to true but the server only provides a
	 * range provider, the client might not render a minimap correctly or might
	 * even decide to not show any semantic tokens at all.
	 */
	Requests ClientSemanticTokensRequestOptions `json:"requests"`

	/**
	 * The token types that the client supports.
	 */
	TokenTypes []string `json:"tokenTypes"`

	/**
	 * The token modifiers that the client supports.
	 */
	TokenModifiers []string `json:"tokenModifiers"`

	/**
	 * The formats the client supports.
	 */
	Formats []TokenFormat `json:"formats"`

	/**
	 * Whether the client supports tokens that can overlap each other.
	 */
	OverlappingTokenSupport *bool `json:"overlappingTokenSupport,omitempty"`

	/**
	 * Whether the client supports tokens that can span multiple lines.
	 */
	MultilineTokenSupport *bool `json:"multilineTokenSupport,omitempty"`

	/**
	 * Whether the client allows the server to actively cancel a
	 * semantic token request, e.g. supports returning
	 * ErrorCodes.ServerCancelled. If a server does so, the client
	 * needs to retrigger the request.
	 *
	 * @since 3.17.0
	 */
	ServerCancelSupport *bool `json:"serverCancelSupport,omitempty"`

	/**
	 * Whether the client uses semantic tokens to augment existing
	 * syntax tokens. If set to `true`, client side created syntax
	 * tokens and semantic tokens are both used for colorization. If
	 * set to `false`, the client only uses the returned semantic tokens
	 * for colorization.
	 *
	 * If the value is `undefined` then the client behavior is not
	 * specified.
	 *
	 * @since 3.17.0
	 */
	AugmentsSyntaxTokens *bool `json:"augmentsSyntaxTokens,omitempty"`
}

type ClientSemanticTokensRequestOptions struct {
	/**
	 * The client will send the `textDocument/semanticTokens/range` request if
	 * the server provides a corresponding handler.
	 *
	 * Union: `boolean | {}`
	 */
	Range LSPAny `json:"range,omitempty"`

	/**
	 * The client will send the `textDocument/semanticTokens/full` request if
	 * the server provides a corresponding handler.
	 *
	 * Union: `boolean | ClientSemanticTokensRequestFullDelta`
	 */
	Full LSPAny `json:"full,omitempty"`
}

type ClientSemanticTokensRequestFullDelta struct {
	/**
	 * The client will send the `textDocument/semanticTokens/full/delta` request if
	 * the server provides a corresponding handler.
	 */
	Delta *bool `json:"delta,omitempty"`
}

type MonikerClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration. If this is set to
	 * `true`, the client supports the new `(TextDocumentRegistrationOptions &
	 * StaticRegistrationOptions)` return value for the corresponding server
	 * capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

type TypeHierarchyClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration. If this is set to
	 * `true` the client supports the new `(TextDocumentRegistrationOptions &
	 * StaticRegistrationOptions)` return value for the corresponding server
	 * capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

/**
 * Client capabilities specific to inline values.
 *
 * @since 3.17.0
 */
type InlineValueClientCapabilities struct {
	/**
	 * Whether the implementation supports dynamic registration for inline
	 * value providers.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

/**
 * Inlay hint client capabilities.
 *
 * @since 3.17.0
 */
type InlayHintClientCapabilities struct {
	/**
	 * Whether inlay hints support dynamic registration.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Indicates which properties a client can resolve lazily on an inlay
	 * hint.
	 */
	ResolveSupport *ClientInlayHintResolveOptions `json:"resolveSupport,omitempty"`
}

type ClientInlayHintResolveOptions struct {
	/**
	 * The properties that a client can resolve lazily.
	 */
	Properties []string `json:"properties"`
}

/**
 * Client capabilities specific to diagnostic pull requests.
 *
 * @since 3.17.0
 */
type DiagnosticClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration. If this is set to
	 * `true`, the client supports the new
	 * `(TextDocumentRegistrationOptions & StaticRegistrationOptions)`
	 * return value for the corresponding server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * Whether the clients supports related documents for document diagnostic
	 * pulls.
	 */
	RelatedDocumentSupport *bool `json:"relatedDocumentSupport,omitempty"`

	/**
	 * Whether the clients accepts diagnostics with related information.
	 */
	RelatedInformation *bool `json:"relatedInformation,omitempty"`

	/**
	 * Client supports the tag property to provide meta data about a diagnostic.
	 * Clients supporting tags have to handle unknown tags gracefully.
	 */
	TagSupport *ClientDiagnosticsTagOptions `json:"tagSupport,omitempty"`

	/**
	 * Client supports a codeDescription property
	 */
	CodeDescriptionSupport *bool `json:"codeDescriptionSupport,omitempty"`

	/**
	 * Whether the client supports `MarkupContent` in diagnostic messages.
	 *
	 * @since 3.18.0
	 */
	MarkupMessageSupport *bool `json:"markupMessageSupport,omitempty"`

	/**
	 * Whether code action supports the `data` property which is
	 * preserved between a `textDocument/publishDiagnostics` and
	 * `textDocument/codeAction` request.
	 */
	DataSupport *bool `json:"dataSupport,omitempty"`
}

/**
 * Client capabilities specific to inline completions.
 *
 * @since 3.18.0
 */
type InlineCompletionClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration for inline
	 * completion providers.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`
}

/**
 * Capabilities specific to the notebook document support.
 *
 * @since 3.17.0
 */
type NotebookDocumentClientCapabilities struct {
	/**
	 * Capabilities specific to notebook document synchronization
	 *
	 * @since 3.17.0
	 */
	Synchronization NotebookDocumentSyncClientCapabilities `json:"synchronization"`
}

/**
 * Notebook specific client capabilities.
 *
 * @since 3.17.0
 */
type NotebookDocumentSyncClientCapabilities struct {
	/**
	 * Whether implementation supports dynamic registration. If this is
	 * set to `true`, the client supports the new
	 * `(NotebookDocumentSyncRegistrationOptions & NotebookDocumentSyncOptions)`
	 * return value for the corresponding server capability as well.
	 */
	DynamicRegistration *bool `json:"dynamicRegistration,omitempty"`

	/**
	 * The client supports sending execution summary data per cell.
	 */
	ExecutionSummarySupport *bool `json:"executionSummarySupport,omitempty"`
}

type WindowClientCapabilities struct {
	/**
	 * It indicates whether the client supports server initiated
	 * progress using the `window/workDoneProgress/create` request.
	 *
	 * The capability also controls Whether client supports handling
	 * of progress notifications. If set servers are allowed to report a
	 * `workDoneProgress` property in the request specific server
	 * capabilities.
	 *
	 * @since 3.15.0
	 */
	WorkDoneProgress *bool `json:"workDoneProgress,omitempty"`

	/**
	 * Capabilities specific to the showMessage request.
	 *
	 * @since 3.16.0
	 */
	ShowMessage *ShowMessageRequestClientCapabilities `json:"showMessage,omitempty"`

	/**
	 * Capabilities specific to the showDocument request.
	 *
	 * @since 3.16.0
	 */
	ShowDocument *ShowDocumentClientCapabilities `json:"showDocument,omitempty"`
}

/**
 * Show message request client capabilities
 */
type ShowMessageRequestClientCapabilities struct {
	/**
	 * Capabilities specific to the `MessageActionItem` type.
	 */
	MessageActionItem *ClientShowMessageActionItemOptions `json:"messageActionItem,omitempty"`
}

type ClientShowMessageActionItemOptions struct {
	/**
	 * Whether the client supports additional attributes which
	 * are preserved and send back to the server in the
	 * request's response.
	 */
	AdditionalPropertiesSupport *bool `json:"additionalPropertiesSupport,omitempty"`
}

/**
 * Client capabilities for the show document request.
 *
 * @since 3.16.0
 */
type ShowDocumentClientCapabilities struct {
	/**
	 * The client has support for the show document
	 * request.
	 */
	Support bool `json:"support"`
}

/**
 * General client capabilities.
 *
 * @since 3.16.0
 */
type GeneralClientCapabilities struct {
	/**
	 * Client capability that signals how the client
	 * handles stale requests (e.g. a request
	 * for which the client will not process the response
	 * anymore since the information is outdated).
	 *
	 * @since 3.17.0
	 */
	StaleRequestSupport *StaleRequestSupportOptions `json:"staleRequestSupport,omitempty"`

	/**
	 * Client capabilities specific to regular expressions.
	 *
	 * @since 3.16.0
	 */
	RegularExpressions *RegularExpressionsClientCapabilities `json:"regularExpressions,omitempty"`

	/**
	 * Client capabilities specific to the client's markdown parser.
	 *
	 * @since 3.16.0
	 */
	Markdown *MarkdownClientCapabilities `json:"markdown,omitempty"`

	/**
	 * The position encodings supported by the client. Client and server
	 * have to agree on the same position encoding to ensure that offsets
	 * (e.g. character position in a line) are interpreted the same on both
	 * sides.
	 *
	 * To keep the protocol backwards compatible the following applies: if
	 * the value 'utf-16' is missing from the array of position encodings
	 * servers can assume that the client supports UTF-16. UTF-16 is
	 * therefore a mandatory encoding.
	 *
	 * If omitted it defaults to ['utf-16'].
	 *
	 * Implementation considerations: since the conversion from one encoding
	 * into another requires the content of the file / line the conversion
	 * is best done where the file is read which is usually on the server
	 * side.
	 *
	 * @since 3.17.0
	 */
	PositionEncodings []PositionEncodingKind `json:"positionEncodings,omitempty"`
}

type StaleRequestSupportOptions struct {
	/**
	 * The client will actively cancel the request.
	 */
	Cancel bool `json:"cancel"`

	/**
	 * The list of requests for which the client
	 * will retry the request if it receives a
	 * response with error code `ContentModified`
	 */
	RetryOnContentModified []string `json:"retryOnContentModified"`
}

/**
 * Client capabilities specific to regular expressions.
 */
type RegularExpressionsClientCapabilities struct {
	/**
	 * The engine's name.
	 */
	Engine RegularExpressionEngineKind `json:"engine"`

	/**
	 * The engine's version.
	 */
	Version *string `json:"version,omitempty"`
}

/**
 * Client capabilities specific to the used markdown parser.
 *
 * @since 3.16.0
 */
type MarkdownClientCapabilities struct {
	/**
	 * The name of the parser.
	 */
	Parser string `json:"parser"`

	/**
	 * The version of the parser.
	 */
	Version *string `json:"version,omitempty"`

	/**
	 * A list of HTML tags that the client allows / supports in
	 * Markdown.
	 *
	 * @since 3.17.0
	 */
	AllowedTags []string `json:"allowedTags,omitempty"`
}

type InitializeResult struct {
	/**
	 * The capabilities the language server provides.
	 */
	Capabilities ServerCapabilities `json:"capabilities"`

	/**
	 * Information about the server.
	 *
	 * @since 3.15.0
	 */
	ServerInfo *ServerInfo `json:"serverInfo,omitempty"`
}

type ServerCapabilities struct {
	/**
	 * The position encoding the server picked from the encodings offered
	 * by the client via the client capability `general.positionEncodings`.
	 *
	 * If the client didn't provide any position encodings the only valid
	 * value that a server can return is 'utf-16'.
	 *
	 * If omitted it defaults to 'utf-16'.
	 *
	 * @since 3.17.0
	 */
	PositionEncoding *PositionEncodingKind `json:"positionEncoding,omitempty"`

	/**
	 * Defines how text documents are synced. Is either a detailed structure
	 * defining each notification or for backwards compatibility the
	 * TextDocumentSyncKind number. If omitted it defaults to
	 * `TextDocumentSyncKind.None`.
	 *
	 * Union: `TextDocumentSyncOptions | TextDocumentSyncKind`
	 */
	TextDocumentSync *TextDocumentSyncKind `json:"textDocumentSync,omitempty"`

	/**
	 * Defines how notebook documents are synced.
	 *
	 * @since 3.17.0
	 *
	 * Union: `NotebookDocumentSyncOptions | NotebookDocumentSyncRegistrationOptions`
	 */
	NotebookDocumentSync LSPAny `json:"notebookDocumentSync,omitempty"`

	/**
	 * The server provides completion support.
	 */
	CompletionProvider *CompletionOptions `json:"completionProvider,omitempty"`

	/**
	 * The server provides hover support.
	 *
	 * Union: `boolean | HoverOptions`
	 */
	HoverProvider *bool `json:"hoverProvider,omitempty"`

	/**
	 * The server provides signature help support.
	 */
	SignatureHelpProvider *SignatureHelpOptions `json:"signatureHelpProvider,omitempty"`

	/**
	 * The server provides go to declaration support.
	 *
	 * @since 3.14.0
	 *
	 * Union: `boolean | DeclarationOptions | DeclarationRegistrationOptions`
	 */
	DeclarationProvider *bool `json:"declarationProvider,omitempty"`

	/**
	 * The server provides goto definition support.
	 *
	 * Union: `boolean | DefinitionOptions`
	 */
	DefinitionProvider *bool `json:"definitionProvider,omitempty"`

	/**
	 * The server provides goto type definition support.
	 *
	 * @since 3.6.0
	 *
	 * Union: `boolean | TypeDefinitionOptions | TypeDefinitionRegistrationOptions`
	 */
	TypeDefinitionProvider *bool `json:"typeDefinitionProvider,omitempty"`

	/**
	 * The server provides goto implementation support.
	 *
	 * @since 3.6.0
	 *
	 * Union: `boolean | ImplementationOptions | ImplementationRegistrationOptions`
	 */
	ImplementationProvider *bool `json:"implementationProvider,omitempty"`

	/**
	 * The server provides find references support.
	 *
	 * Union: `boolean | ReferenceOptions`
	 */
	ReferencesProvider *bool `json:"referencesProvider,omitempty"`

	/**
	 * The server provides document highlight support.
	 *
	 * Union: `boolean | DocumentHighlightOptions`
	 */
	DocumentHighlightProvider *bool `json:"documentHighlightProvider,omitempty"`

	/**
	 * The server provides document symbol support.
	 *
	 * Union: `boolean | DocumentSymbolOptions`
	 */
	DocumentSymbolProvider *bool `json:"documentSymbolProvider,omitempty"`

	/**
	 * The server provides code actions. The `CodeActionOptions` return type is
	 * only valid if the client signals code action literal support via the
	 * property `textDocument.codeAction.codeActionLiteralSupport`.
	 *
	 * Union: `boolean | CodeActionOptions`
	 */
	CodeActionProvider *bool `json:"codeActionProvider,omitempty"`

	/**
	 * The server provides code lens.
	 */
	CodeLensProvider *CodeLensOptions `json:"codeLensProvider,omitempty"`

	/**
	 * The server provides document link support.
	 */
	DocumentLinkProvider *DocumentLinkOptions `json:"documentLinkProvider,omitempty"`

	/**
	 * The server provides color provider support.
	 *
	 * @since 3.6.0
	 *
	 * Union: `boolean | DocumentColorOptions | DocumentColorRegistrationOptions`
	 */
	ColorProvider LSPAny `json:"colorProvider,omitempty"`

	/**
	 * The server provides document formatting.
	 *
	 * Union: `boolean | DocumentFormattingOptions`
	 */
	DocumentFormattingProvider LSPAny `json:"documentFormattingProvider,omitempty"`

	/**
	 * The server provides document range formatting.
	 *
	 * Union: `boolean | DocumentRangeFormattingOptions`
	 */
	DocumentRangeFormattingProvider LSPAny `json:"documentRangeFormattingProvider,omitempty"`

	/**
	 * The server provides document formatting on typing.
	 */
	DocumentOnTypeFormattingProvider *DocumentOnTypeFormattingOptions `json:"documentOnTypeFormattingProvider,omitempty"`

	/**
	 * The server provides rename support. RenameOptions may only be
	 * specified if the client states that it supports
	 * `prepareSupport` in its initial `initialize` request.
	 *
	 * Union: `boolean | RenameOptions`
	 */
	RenameProvider LSPAny `json:"renameProvider,omitempty"`

	/**
	 * The server provides folding provider support.
	 *
	 * @since 3.10.0
	 *
	 * Union: `boolean | FoldingRangeOptions | FoldingRangeRegistrationOptions`
	 */
	FoldingRangeProvider LSPAny `json:"foldingRangeProvider,omitempty"`

	/**
	 * The server provides execute command support.
	 */
	ExecuteCommandProvider *ExecuteCommandOptions `json:"executeCommandProvider,omitempty"`

	/**
	 * The server provides selection range support.
	 *
	 * @since 3.15.0
	 *
	 * Union: `boolean | SelectionRangeOptions | SelectionRangeRegistrationOptions`
	 */
	SelectionRangeProvider *bool `json:"selectionRangeProvider,omitempty"`

	/**
	 * The server provides linked editing range support.
	 *
	 * @since 3.16.0
	 *
	 * Union: `boolean | LinkedEditingRangeOptions | LinkedEditingRangeRegistrationOptions`
	 */
	LinkedEditingRangeProvider LSPAny `json:"linkedEditingRangeProvider,omitempty"`

	/**
	 * The server provides call hierarchy support.
	 *
	 * @since 3.16.0
	 *
	 * Union: `boolean | CallHierarchyOptions | CallHierarchyRegistrationOptions`
	 */
	CallHierarchyProvider LSPAny `json:"callHierarchyProvider,omitempty"`

	/**
	 * The server provides semantic tokens support.
	 *
	 * @since 3.16.0
	 *
	 * Union: `SemanticTokensOptions | SemanticTokensRegistrationOptions`
	 */
	SemanticTokensProvider *SemanticTokensOptions `json:"semanticTokensProvider,omitempty"`

	/**
	 * Whether server provides moniker support.
	 *
	 * @since 3.16.0
	 *
	 * Union: `boolean | MonikerOptions | MonikerRegistrationOptions`
	 */
	MonikerProvider LSPAny `json:"monikerProvider,omitempty"`

	/**
	 * The server provides type hierarchy support.
	 *
	 * @since 3.17.0
	 *
	 * Union: `boolean | TypeHierarchyOptions | TypeHierarchyRegistrationOptions`
	 */
	TypeHierarchyProvider LSPAny `json:"typeHierarchyProvider,omitempty"`

	/**
	 * The server provides inline values.
	 *
	 * @since 3.17.0
	 *
	 * Union: `boolean | InlineValueOptions | InlineValueRegistrationOptions`
	 */
	InlineValueProvider LSPAny `json:"inlineValueProvider,omitempty"`

	/**
	 * The server provides inlay hints.
	 *
	 * @since 3.17.0
	 *
	 * Union: `boolean | InlayHintOptions | InlayHintRegistrationOptions`
	 */
	InlayHintProvider LSPAny `json:"inlayHintProvider,omitempty"`

	/**
	 * The server has support for pull model diagnostics.
	 *
	 * @since 3.17.0
	 *
	 * Union: `DiagnosticOptions | DiagnosticRegistrationOptions`
	 */
	DiagnosticProvider *DiagnosticOptions `json:"diagnosticProvider,omitempty"`

	/**
	 * The server provides workspace symbol support.
	 *
	 * Union: `boolean | WorkspaceSymbolOptions`
	 */
	WorkspaceSymbolProvider LSPAny `json:"workspaceSymbolProvider,omitempty"`

	/**
	 * The server provides inline completions.
	 *
	 * @since 3.18.0
	 *
	 * Union: `boolean | InlineCompletionOptions`
	 */
	InlineCompletionProvider LSPAny `json:"inlineCompletionProvider,omitempty"`

	/**
	 * Workspace specific server capabilities
	 */
	Workspace *WorkspaceOptions `json:"workspace,omitempty"`

	/**
	 * Experimental server capabilities.
	 */
	Experimental LSPAny `json:"experimental,omitempty"`
}

type TextDocumentSyncOptions struct {
	/**
	 * Open and close notifications are sent to the server. If omitted open
	 * close notifications should not be sent.
	 */
	OpenClose *bool `json:"openClose,omitempty"`

	/**
	 * Change notifications are sent to the server. See
	 * TextDocumentSyncKind.None, TextDocumentSyncKind.Full and
	 * TextDocumentSyncKind.Incremental. If omitted it defaults to
	 * TextDocumentSyncKind.None.
	 */
	Change *TextDocumentSyncKind `json:"change,omitempty"`
}

/**
 * Defines how the host (editor) should sync document changes to the language
 * server.
 */
type TextDocumentSyncKind int

var TextDocumentSyncKindEnum = struct {
	/**
	 * Documents should not be synced at all.
	 */
	None TextDocumentSyncKind

	/**
	 * Documents are synced by always sending the full content
	 * of the document.
	 */
	Full TextDocumentSyncKind

	/**
	 * Documents are synced by sending the full content on open.
	 * After that only incremental updates to the document are
	 * sent.
	 */
	Incremental TextDocumentSyncKind
}{
	None:        0,
	Full:        1,
	Incremental: 2,
}

/**
 * Options specific to a notebook plus its cells
 * to be synced to the server.
 *
 * If a selector provides a notebook document
 * filter but no cell selector, all cells of a
 * matching notebook document will be synced.
 *
 * If a selector provides no notebook document
 * filter but only a cell selector, all notebook
 * documents that contain at least one matching
 * cell will be synced.
 *
 * @since 3.17.0
 */
type NotebookDocumentSyncOptions struct {
	/**
	 * The notebooks to be synced
	 *
	 * Union: `NotebookDocumentFilterWithNotebook | NotebookDocumentFilterWithCells`
	 */
	NotebookSelector []LSPAny `json:"notebookSelector"`

	/**
	 * Whether save notifications should be forwarded to
	 * the server. Will only be honored if mode === `notebook`.
	 */
	Save *bool `json:"save,omitempty"`
}

type NotebookDocumentFilterWithNotebook struct {
	/**
	 * The notebook to be synced. If a string
	 * value is provided, it matches against the
	 * notebook type. '*' matches every notebook.
	 *
	 * Union: `string | NotebookDocumentFilter`
	 */
	Notebook LSPAny `json:"notebook"`

	/**
	 * The cells of the matching notebook to be synced.
	 */
	Cells []NotebookCellLanguage `json:"cells,omitempty"`
}

/**
 * A notebook document filter where `notebookType` is required field.
 *
 * @since 3.18.0
 */
type NotebookDocumentFilterNotebookType struct {
	/**
	 * The type of the enclosing notebook.
	 */
	NotebookType string `json:"notebookType"`

	/**
	 * A Uri {@link Uri.scheme scheme}, like `file` or `untitled`.
	 */
	Scheme *string `json:"scheme,omitempty"`

	/**
	 * A glob pattern.
	 */
	Pattern GlobPattern `json:"pattern,omitempty"`
}

/**
 * A notebook document filter where `scheme` is required field.
 *
 * @since 3.18.0
 */
type NotebookDocumentFilterScheme struct {
	/**
	 * The type of the enclosing notebook.
	 */
	NotebookType *string `json:"notebookType,omitempty"`

	/**
	 * A Uri {@link Uri.scheme scheme}, like `file` or `untitled`.
	 */
	Scheme string `json:"scheme"`

	/**
	 * A glob pattern.
	 */
	Pattern GlobPattern `json:"pattern,omitempty"`
}

/**
 * A notebook document filter where `pattern` is required field.
 *
 * @since 3.18.0
 */
type NotebookDocumentFilterPattern struct {
	/**
	 * The type of the enclosing notebook.
	 */
	NotebookType *string `json:"notebookType,omitempty"`

	/**
	 * A Uri {@link Uri.scheme scheme}, like `file` or `untitled`.
	 */
	Scheme *string `json:"scheme,omitempty"`

	/**
	 * A glob pattern.
	 */
	Pattern GlobPattern `json:"pattern"`
}

/**
 * A notebook document filter denotes a notebook document by
 * different properties. The properties will be match
 * against the notebook's URI (same as with documents)
 *
 * @since 3.17.0
 *
 * Union: `NotebookDocumentFilterNotebookType | NotebookDocumentFilterScheme | NotebookDocumentFilterPattern`
 */
type NotebookDocumentFilter = LSPAny

/**
 * The pattern to watch relative to the base path. Glob patterns can have
 * the following syntax:
 * - `*` to match zero or more characters in a path segment
 * - `?` to match on one character in a path segment
 * - `**` to match any number of path segments, including none
 * - `{}` to group conditions (e.g. `**​/*.{ts,js}` matches all TypeScript
 *   and JavaScript files)
 * - `[]` to declare a range of characters to match in a path segment
 *   (e.g., `example.[0-9]` to match on `example.0`, `example.1`, …)
 * - `[!...]` to negate a range of characters to match in a path segment
 *   (e.g., `example.[!0-9]` to match on `example.a`, `example.b`,
 *   but not `example.0`)
 *
 * @since 3.17.0
 */
type Pattern string

/**
 * A relative pattern is a helper to construct glob patterns that are matched
 * relatively to a base URI. The common value for a `baseUri` is a workspace
 * folder root, but it can be another absolute URI as well.
 *
 * @since 3.17.0
 */
type RelativePattern struct {
	/**
	 * A workspace folder or a base URI to which this pattern will be matched
	 * against relatively.
	 *
	 * Union: `WorkspaceFolder | URI`
	 */
	BaseUri LSPAny `json:"baseUri"`

	/**
	 * The actual pattern;
	 */
	Pattern Pattern `json:"pattern"`
}

/**
 * The glob pattern. Either a string pattern or a relative pattern.
 *
 * @since 3.17.0
 *
 * Union: `Pattern | RelativePattern`
 */
type GlobPattern = LSPAny

type NotebookCellLanguage struct {
	Language string `json:"language"`
}

type NotebookDocumentFilterWithCells struct {
	/**
	 * The notebook to be synced. If a string
	 * value is provided, it matches against the
	 * notebook type. '*' matches every notebook.
	 *
	 * Union: `string | NotebookDocumentFilter`
	 */
	Notebook LSPAny `json:"notebook,omitempty"`

	/**
	 * The cells of the matching notebook to be synced.
	 */
	Cells []NotebookCellLanguage `json:"cells"`
}

/**
 * Registration options specific to a notebook.
 *
 * @since 3.17.0
 */
type NotebookDocumentSyncRegistrationOptions struct {
	NotebookDocumentSyncOptions
	StaticRegistrationOptions
}

/**
 * Static registration options to be returned in the initialize request.
 */
type StaticRegistrationOptions struct {
	/**
	 * The id used to register the request. The id can be used to deregister
	 * the request again. See also Registration#id.
	 */
	ID *string `json:"id,omitempty"`
}

/**
 * Completion options.
 */
type CompletionOptions struct {
	WorkDoneProgressOptions

	/**
	 * Most tools trigger completion request automatically without explicitly
	 * requesting it using a keyboard shortcut (e.g., Ctrl+Space). Typically they
	 * do so when the user starts to type an identifier. For example, if the user
	 * types `c` in a JavaScript file, code complete will automatically pop up and
	 * present `console` besides others as a completion item. Characters that
	 * make up identifiers don't need to be listed here.
	 *
	 * If code complete should automatically be triggered on characters not being
	 * valid inside an identifier (for example, `.` in JavaScript), list them in
	 * `triggerCharacters`.
	 */
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`

	/**
	 * The list of all possible characters that commit a completion. This field
	 * can be used if clients don't support individual commit characters per
	 * completion item. See client capability
	 * `completion.completionItem.commitCharactersSupport`.
	 *
	 * If a server provides both `allCommitCharacters` and commit characters on
	 * an individual completion item, the ones on the completion item win.
	 *
	 * @since 3.2.0
	 */
	AllCommitCharacters []string `json:"allCommitCharacters,omitempty"`

	/**
	 * The server provides support to resolve additional
	 * information for a completion item.
	 */
	ResolveProvider *bool `json:"resolveProvider,omitempty"`

	/**
	 * The server supports the following `CompletionItem` specific
	 * capabilities.
	 *
	 * @since 3.17.0
	 */
	CompletionItem *ServerCompletionItemOptions `json:"completionItem,omitempty"`
}

type ServerCompletionItemOptions struct {
	/**
	 * The server has support for completion item label
	 * details (see also `CompletionItemLabelDetails`) when
	 * receiving a completion item in a resolve call.
	 *
	 * @since 3.17.0
	 */
	LabelDetailsSupport *bool `json:"labelDetailsSupport,omitempty"`
}

type WorkDoneProgressOptions struct {
	WorkDoneProgress *bool `json:"workDoneProgress,omitempty"`
}

type HoverOptions struct {
	WorkDoneProgressOptions
}

type SignatureHelpOptions struct {
	WorkDoneProgressOptions

	/**
	 * The characters that trigger signature help
	 * automatically.
	 */
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`

	/**
	 * List of characters that re-trigger signature help.
	 *
	 * These trigger characters are only active when signature help is already
	 * showing. All trigger characters are also counted as re-trigger
	 * characters.
	 *
	 * @since 3.15.0
	 */
	RetriggerCharacters []string `json:"retriggerCharacters,omitempty"`
}

type DeclarationOptions struct {
	WorkDoneProgressOptions
}

type DeclarationRegistrationOptions struct {
	DeclarationOptions
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
}

/**
 * General text document registration options.
 */
type TextDocumentRegistrationOptions struct {
	/**
	 * A document selector to identify the scope of the registration. If set to
	 * null, the document selector provided on the client side will be used.
	 *
	 * Union: `DocumentSelector | null`
	 */
	DocumentSelector DocumentSelector `json:"documentSelector"`
}

type DocumentSelector []DocumentFilter

/**
 * A document filter where `language` is required field.
 */
type TextDocumentFilterLanguage struct {
	/**
	 * A language id, like `typescript`.
	 */
	Language string `json:"language"`

	/**
	 * A Uri {@link Uri.scheme scheme}, like `file` or `untitled`.
	 */
	Scheme *string `json:"scheme,omitempty"`

	/**
	 * A glob pattern, like **​/*.{ts,js}. See TextDocumentFilter for examples.
	 *
	 * @since 3.18.0 - support for relative patterns. Whether clients support
	 * relative patterns depends on the client capability
	 * `textDocuments.filters.relativePatternSupport`.
	 */
	Pattern GlobPattern `json:"pattern,omitempty"`
}

/**
 * A document filter where `scheme` is required field.
 */
type TextDocumentFilterScheme struct {
	/**
	 * A language id, like `typescript`.
	 */
	Language *string `json:"language,omitempty"`

	/**
	 * A Uri {@link Uri.scheme scheme}, like `file` or `untitled`.
	 */
	Scheme string `json:"scheme"`

	/**
	 * A glob pattern, like **​/*.{ts,js}. See TextDocumentFilter for examples.
	 *
	 * @since 3.18.0 - support for relative patterns. Whether clients support
	 * relative patterns depends on the client capability
	 * `textDocuments.filters.relativePatternSupport`.
	 */
	Pattern GlobPattern `json:"pattern,omitempty"`
}

/**
 * A document filter where `pattern` is required field.
 */
type TextDocumentFilterPattern struct {
	/**
	 * A language id, like `typescript`.
	 */
	Language *string `json:"language,omitempty"`

	/**
	 * A Uri {@link Uri.scheme scheme}, like `file` or `untitled`.
	 */
	Scheme *string `json:"scheme,omitempty"`

	/**
	 * A glob pattern, like **​/*.{ts,js}. See TextDocumentFilter for examples.
	 *
	 * @since 3.18.0 - support for relative patterns. Whether clients support
	 * relative patterns depends on the client capability
	 * `textDocuments.filters.relativePatternSupport`.
	 */
	Pattern GlobPattern `json:"pattern"`
}

/**
 * A document filter denotes a document by different properties like
 * the {@link TextDocument.languageId language}, the {@link Uri.scheme scheme}
 * of its resource, or a glob-pattern that is applied to
 * the {@link TextDocument.fileName path}.
 *
 * Glob patterns can have the following syntax:
 * - `*` to match zero or more characters in a path segment
 * - `?` to match on one character in a path segment
 * - `**` to match any number of path segments, including none
 * - `{}` to group sub patterns into an OR expression. (e.g. `**​/*.{ts,js}`
 *   matches all TypeScript and JavaScript files)
 * - `[]` to declare a range of characters to match in a path segment
 *   (e.g., `example.[0-9]` to match on `example.0`, `example.1`, …)
 * - `[!...]` to negate a range of characters to match in a path segment
 *   (e.g., `example.[!0-9]` to match on `example.a`, `example.b`,
 *   but not `example.0`)
 *
 * @sample A language filter that applies to typescript files on disk:
 *   `{ language: 'typescript', scheme: 'file' }`
 * @sample A language filter that applies to all package.json paths:
 *   `{ language: 'json', pattern: '**package.json' }`
 *
 * Union: `TextDocumentFilterLanguage | TextDocumentFilterScheme | TextDocumentFilterPattern`
 */
type TextDocumentFilter = LSPAny

/**
 * A document filter describes a top level text document or
 * a notebook cell document.
 *
 * @since 3.17.0 - support for NotebookCellTextDocumentFilter.
 *
 * Union: `TextDocumentFilter | NotebookCellTextDocumentFilter`
 */
type DocumentFilter = LSPAny

/**
 * A notebook cell text document filter denotes a cell text
 * document by different properties.
 *
 * @since 3.17.0
 */
type NotebookCellTextDocumentFilter struct {
	/**
	 * A filter that matches against the notebook
	 * containing the notebook cell. If a string
	 * value is provided, it matches against the
	 * notebook type. '*' matches every notebook.
	 *
	 * Union: `string | NotebookDocumentFilter`
	 */
	Notebook LSPAny `json:"notebook"`

	/**
	 * A language ID like `python`.
	 *
	 * Will be matched against the language ID of the
	 * notebook cell document. '*' matches every language.
	 */
	Language *string `json:"language,omitempty"`
}

type DefinitionOptions struct {
	WorkDoneProgressOptions
}

type TypeDefinitionOptions struct {
	WorkDoneProgressOptions
}

type TypeDefinitionRegistrationOptions struct {
	TextDocumentRegistrationOptions
	TypeDefinitionOptions
	StaticRegistrationOptions
}

type ImplementationOptions struct {
	WorkDoneProgressOptions
}

type ImplementationRegistrationOptions struct {
	TextDocumentRegistrationOptions
	ImplementationOptions
	StaticRegistrationOptions
}

type ReferenceOptions struct {
	WorkDoneProgressOptions
}

type DocumentHighlightOptions struct {
	WorkDoneProgressOptions
}

type DocumentSymbolOptions struct {
	WorkDoneProgressOptions

	/**
	 * A human-readable string that is shown when multiple outlines trees
	 * are shown for the same document.
	 *
	 * @since 3.16.0
	 */
	Label *string `json:"label,omitempty"`
}

/**
 * Documentation for a class of code actions.
 *
 * @since 3.18.0
 */
type CodeActionKindDocumentation struct {
	/**
	 * The kind of the code action being documented.
	 *
	 * If the kind is generic, such as `CodeActionKind.Refactor`, the
	 * documentation will be shown whenever any refactorings are returned. If
	 * the kind is more specific, such as `CodeActionKind.RefactorExtract`, the
	 * documentation will only be shown when extract refactoring code actions
	 * are returned.
	 */
	Kind CodeActionKind `json:"kind"`

	/**
	 * Command that is used to display the documentation to the user.
	 *
	 * The title of this documentation code action is taken
	 * from {@linkcode Command.title}
	 */
	Command Command `json:"command"`
}

type CodeActionOptions struct {
	WorkDoneProgressOptions

	/**
	 * CodeActionKinds that this server may return.
	 *
	 * The list of kinds may be generic, such as `CodeActionKind.Refactor`,
	 * or the server may list out every specific kind they provide.
	 */
	CodeActionKinds []CodeActionKind `json:"codeActionKinds,omitempty"`

	/**
	 * Static documentation for a class of code actions.
	 *
	 * Documentation from the provider should be shown in the code actions
	 * menu if either:
	 *
	 * - Code actions of `kind` are requested by the editor. In this case,
	 *   the editor will show the documentation that most closely matches the
	 *   requested code action kind. For example, if a provider has
	 *   documentation for both `Refactor` and `RefactorExtract`, when the
	 *   user requests code actions for `RefactorExtract`, the editor will use
	 *   the documentation for `RefactorExtract` instead of the documentation
	 *   for `Refactor`.
	 *
	 * - Any code actions of `kind` are returned by the provider.
	 *
	 * At most one documentation entry should be shown per provider.
	 *
	 * @since 3.18.0
	 */
	Documentation []CodeActionKindDocumentation `json:"documentation,omitempty"`

	/**
	 * The server provides support to resolve additional
	 * information for a code action.
	 *
	 * @since 3.16.0
	 */
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

type Command struct {
	/**
	 * Title of the command, like `save`.
	 */
	Title string `json:"title"`

	/**
	 * An optional tooltip.
	 *
	 * @since 3.18.0
	 */
	Tooltip *string `json:"tooltip,omitempty"`

	/**
	 * The identifier of the actual command handler.
	 */
	Command string `json:"command"`

	/**
	 * Arguments that the command handler should be
	 * invoked with.
	 */
	Arguments []LSPAny `json:"arguments,omitempty"`
}

type CodeLensOptions struct {
	WorkDoneProgressOptions

	/**
	 * Code lens has a resolve provider as well.
	 */
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

type DocumentLinkOptions struct {
	WorkDoneProgressOptions

	/**
	 * Document links have a resolve provider as well.
	 */
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

type DocumentLinkRegistrationOptions struct {
	TextDocumentRegistrationOptions
	DocumentLinkOptions
}

type DocumentColorOptions struct {
	WorkDoneProgressOptions
}

type DocumentColorRegistrationOptions struct {
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
	DocumentColorOptions
}

type DocumentFormattingOptions struct {
	WorkDoneProgressOptions
}

type DocumentRangeFormattingOptions struct {
	WorkDoneProgressOptions

	/**
	 * Whether the server supports formatting multiple ranges at once.
	 *
	 * @since 3.18.0
	 */
	RangesSupport *bool `json:"rangesSupport,omitempty"`
}

type DocumentOnTypeFormattingOptions struct {
	/**
	 * A character on which formatting should be triggered, like `{`.
	 */
	FirstTriggerCharacter string `json:"firstTriggerCharacter"`

	/**
	 * More trigger characters.
	 */
	MoreTriggerCharacter []string `json:"moreTriggerCharacter,omitempty"`
}

type RenameOptions struct {
	WorkDoneProgressOptions

	/**
	 * Renames should be checked and tested before being executed.
	 */
	PrepareProvider *bool `json:"prepareProvider,omitempty"`
}

type FoldingRangeOptions struct {
	WorkDoneProgressOptions
}

type FoldingRangeRegistrationOptions struct {
	TextDocumentRegistrationOptions
	FoldingRangeOptions
	StaticRegistrationOptions
}

type ExecuteCommandOptions struct {
	WorkDoneProgressOptions

	/**
	 * The commands to be executed on the server.
	 */
	Commands []string `json:"commands"`
}

type SelectionRangeOptions struct {
	WorkDoneProgressOptions
}

type SelectionRangeRegistrationOptions struct {
	SelectionRangeOptions
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
}

type LinkedEditingRangeOptions struct {
	WorkDoneProgressOptions
}

type LinkedEditingRangeRegistrationOptions struct {
	TextDocumentRegistrationOptions
	LinkedEditingRangeOptions
	StaticRegistrationOptions
}

type CallHierarchyOptions struct {
	WorkDoneProgressOptions
}

type CallHierarchyRegistrationOptions struct {
	TextDocumentRegistrationOptions
	CallHierarchyOptions
	StaticRegistrationOptions
}

type SemanticTokensOptions struct {
	WorkDoneProgressOptions

	/**
	 * The legend used by the server.
	 */
	Legend SemanticTokensLegend `json:"legend"`

	/**
	 * Server supports providing semantic tokens for a specific range
	 * of a document.
	 *
	 * Union: `boolean | {}`
	 */
	Range LSPAny `json:"range,omitempty"`

	/**
	 * Server supports providing semantic tokens for a full document.
	 *
	 * Union: `boolean | SemanticTokensFullDelta`
	 */
	Full LSPAny `json:"full,omitempty"`
}

type SemanticTokensLegend struct {
	/**
	 * The token types a server uses.
	 */
	TokenTypes []string `json:"tokenTypes"`

	/**
	 * The token modifiers a server uses.
	 */
	TokenModifiers []string `json:"tokenModifiers"`
}

/**
 * Semantic tokens options to support deltas for full documents
 */
type SemanticTokensFullDelta struct {
	/**
	 * The server supports deltas for full documents.
	 */
	Delta *bool `json:"delta,omitempty"`
}

type SemanticTokensRegistrationOptions struct {
	TextDocumentRegistrationOptions
	SemanticTokensOptions
	StaticRegistrationOptions
}

type MonikerOptions struct {
	WorkDoneProgressOptions
}

type MonikerRegistrationOptions struct {
	TextDocumentRegistrationOptions
	MonikerOptions
}

type TypeHierarchyOptions struct {
	WorkDoneProgressOptions
}

type TypeHierarchyRegistrationOptions struct {
	TextDocumentRegistrationOptions
	TypeHierarchyOptions
	StaticRegistrationOptions
}

/**
 * Inline value options used during static registration.
 *
 * @since 3.17.0
 */
type InlineValueOptions struct {
	WorkDoneProgressOptions
}

/**
 * Inline value options used during static or dynamic registration.
 *
 * @since 3.17.0
 */
type InlineValueRegistrationOptions struct {
	InlineValueOptions
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
}

/**
 * Inlay hint options used during static registration.
 *
 * @since 3.17.0
 */
type InlayHintOptions struct {
	WorkDoneProgressOptions

	/**
	 * The server provides support to resolve additional
	 * information for an inlay hint item.
	 */
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

/**
 * Inlay hint options used during static or dynamic registration.
 *
 * @since 3.17.0
 */
type InlayHintRegistrationOptions struct {
	InlayHintOptions
	TextDocumentRegistrationOptions
	StaticRegistrationOptions
}

/**
 * Diagnostic options.
 *
 * @since 3.17.0
 */
type DiagnosticOptions struct {
	WorkDoneProgressOptions

	/**
	 * An optional identifier under which the diagnostics are
	 * managed by the client.
	 */
	Identifier *string `json:"identifier,omitempty"`

	/**
	 * Whether the language has inter file dependencies, meaning that
	 * editing code in one file can result in a different diagnostic
	 * set in another file. Inter file dependencies are common for
	 * most programming languages and typically uncommon for linters.
	 */
	InterFileDependencies bool `json:"interFileDependencies"`

	/**
	 * The server provides support for workspace diagnostics as well.
	 */
	WorkspaceDiagnostics bool `json:"workspaceDiagnostics"`
}

/**
 * Diagnostic registration options.
 *
 * @since 3.17.0
 */
type DiagnosticRegistrationOptions struct {
	TextDocumentRegistrationOptions
	DiagnosticOptions
	StaticRegistrationOptions
}

type WorkspaceSymbolOptions struct {
	WorkDoneProgressOptions

	/**
	 * The server provides support to resolve additional
	 * information for a workspace symbol.
	 *
	 * @since 3.17.0
	 */
	ResolveProvider *bool `json:"resolveProvider,omitempty"`
}

/**
 * Inline completion options used during static registration.
 *
 * @since 3.18.0
 */
type InlineCompletionOptions struct {
	WorkDoneProgressOptions
}

/**
 * Defines workspace specific capabilities of the server.
 */
type WorkspaceOptions struct {
	/**
	 * The server supports workspace folder.
	 *
	 * @since 3.6.0
	 */
	WorkspaceFolders *WorkspaceFoldersServerCapabilities `json:"workspaceFolders,omitempty"`

	/**
	 * The server is interested in notifications/requests for operations on files.
	 *
	 * @since 3.16.0
	 */
	FileOperations *FileOperationOptions `json:"fileOperations,omitempty"`

	/**
	 * The server supports the `workspace/textDocumentContent` request.
	 *
	 * @since 3.18.0
	 *
	 * Union: `TextDocumentContentOptions | TextDocumentContentRegistrationOptions`
	 */
	TextDocumentContent LSPAny `json:"textDocumentContent,omitempty"`
}

type WorkspaceFoldersServerCapabilities struct {
	/**
	 * The server has support for workspace folders.
	 */
	Supported *bool `json:"supported,omitempty"`

	/**
	 * Whether the server wants to receive workspace folder
	 * change notifications.
	 *
	 * If a string is provided, the string is treated as an ID
	 * under which the notification is registered on the client
	 * side. The ID can be used to unregister for these events
	 * using the `client/unregisterCapability` request.
	 *
	 * Union: `string | boolean`
	 */
	ChangeNotifications LSPAny `json:"changeNotifications,omitempty"`
}

/**
 * Options for notifications/requests for user operations on files.
 *
 * @since 3.16.0
 */
type FileOperationOptions struct {
	/**
	 * The server is interested in receiving didCreateFiles notifications.
	 */
	DidCreate *FileOperationRegistrationOptions `json:"didCreate,omitempty"`

	/**
	 * The server is interested in receiving willCreateFiles requests.
	 */
	WillCreate *FileOperationRegistrationOptions `json:"willCreate,omitempty"`

	/**
	 * The server is interested in receiving didRenameFiles notifications.
	 */
	DidRename *FileOperationRegistrationOptions `json:"didRename,omitempty"`

	/**
	 * The server is interested in receiving willRenameFiles requests.
	 */
	WillRename *FileOperationRegistrationOptions `json:"willRename,omitempty"`

	/**
	 * The server is interested in receiving didDeleteFiles file notifications.
	 */
	DidDelete *FileOperationRegistrationOptions `json:"didDelete,omitempty"`

	/**
	 * The server is interested in receiving willDeleteFiles file requests.
	 */
	WillDelete *FileOperationRegistrationOptions `json:"willDelete,omitempty"`
}

/**
 * The options to register for file operations.
 *
 * @since 3.16.0
 */
type FileOperationRegistrationOptions struct {
	/**
	 * The actual filters.
	 */
	Filters []FileOperationFilter `json:"filters"`
}

/**
 * A filter to describe in which file operation requests or notifications
 * the server is interested in.
 *
 * @since 3.16.0
 */
type FileOperationFilter struct {
	/**
	 * A URI scheme, like `file` or `untitled`.
	 */
	Scheme *string `json:"scheme,omitempty"`

	/**
	 * The actual file operation pattern.
	 */
	Pattern FileOperationPattern `json:"pattern"`
}

/**
 * A pattern to describe in which file operation requests or notifications
 * the server is interested in.
 *
 * @since 3.16.0
 */
type FileOperationPattern struct {
	/**
	 * The glob pattern to match. Glob patterns can have the following syntax:
	 * - `*` to match zero or more characters in a path segment
	 * - `?` to match on one character in a path segment
	 * - `**` to match any number of path segments, including none
	 * - `{}` to group sub patterns into an OR expression. (e.g. `**​/*.{ts,js}`
	 *   matches all TypeScript and JavaScript files)
	 * - `[]` to declare a range of characters to match in a path segment
	 *   (e.g., `example.[0-9]` to match on `example.0`, `example.1`, …)
	 * - `[!...]` to negate a range of characters to match in a path segment
	 *   (e.g., `example.[!0-9]` to match on `example.a`, `example.b`, but
	 *   not `example.0`)
	 */
	Glob string `json:"glob"`

	/**
	 * Whether to match files or folders with this pattern.
	 *
	 * Matches both if undefined.
	 */
	Matches *FileOperationPatternKind `json:"matches,omitempty"`

	/**
	 * Additional options used during matching.
	 */
	Options *FileOperationPatternOptions `json:"options,omitempty"`
}

/**
 * A pattern kind describing if a glob pattern matches a file,
 * a folder, or both.
 *
 * @since 3.16.0
 */
type FileOperationPatternKind string

var FileOperationPatternKindEnum = struct {
	/**
	 * The pattern matches a file only.
	 */
	File FileOperationPatternKind

	/**
	 * The pattern matches a folder only.
	 */
	Folder FileOperationPatternKind
}{
	File:   "file",
	Folder: "folder",
}

/**
 * Matching options for the file operation pattern.
 *
 * @since 3.16.0
 */
type FileOperationPatternOptions struct {
	/**
	 * The pattern should be matched ignoring casing.
	 */
	IgnoreCase *bool `json:"ignoreCase,omitempty"`
}

/**
 * Text document content provider options.
 *
 * @since 3.18.0
 */
type TextDocumentContentOptions struct {
	/**
	 * The schemes for which the server provides content.
	 */
	Schemes []string `json:"schemes"`
}

/**
 * Text document content provider registration options.
 *
 * @since 3.18.0
 */
type TextDocumentContentRegistrationOptions struct {
	TextDocumentContentOptions
	StaticRegistrationOptions
}

/**
 * Information about the server
 *
 * @since 3.15.0
 */
type ServerInfo struct {
	/**
	 * The name of the server as defined by the server.
	 */
	Name string `json:"name"`

	/**
	 * The server's version as defined by the server.
	 */
	Version *string `json:"version,omitempty"`
}
