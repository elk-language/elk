package lsp

import (
	"encoding/json/v2"

	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) handleWorkspaceDidChangeWatchedFiles(msg *schema.ReceivedMessage) {
	l.logger.Info("handling workspace/didChangeWatchedFiles notification")

	var notification schema.DidChangeWatchedFilesNotification
	err := json.Unmarshal(msg.Content, &notification)
	if err != nil {
		l.logger.Warn("could not decode workspace/didChangeWatchedFiles notification", "err", err)
		return
	}

	for _, fileChange := range notification.Params.Changes {
		filePath := l.lspURIToFilePath(fileChange.URI)
		switch fileChange.Type {
		case schema.FileChangeTypeEnum.Changed:
			l.handleFileChanged(filePath)
		case schema.FileChangeTypeEnum.Created:
			l.handleFileCreated(filePath)
		case schema.FileChangeTypeEnum.Deleted:
			l.handleFileDeleted(filePath)
		default:
			l.logger.Warn("unknown file change type", "type", fileChange.Type)
		}
	}
}
