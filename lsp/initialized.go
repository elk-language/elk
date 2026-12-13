package lsp

func (l *lsp) handleInitializedNotification() {
	l.logger.Info("handling initialized notification")

	l.mu.Lock()
	defer l.mu.Unlock()

	switch l.state {
	case lspStateInitialize:
	case lspStateShutdown:
		return
	default:
		l.logger.Error("unexpected LSP server state", "expected", "initialize", "got", l.state)
		return
	}

	l.state = lspStateInitialized
}
