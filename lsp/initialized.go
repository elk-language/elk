package lsp

func (l *lsp) handleInitializedNotification() {
	if l.state != lspStateInitialize {
		l.logger.Error("unexpected LSP server state", "expected", "initialize", "got", l.state)
		return
	}

	l.state = lspStateInitialized
}
