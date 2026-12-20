package lsp

import (
	"bufio"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/elk-language/elk/lsp/headers"
	"github.com/elk-language/elk/lsp/schema"
)

func (l *lsp) workRead(in *bufio.Reader) {
	for {
		msg, err := readMessage(in)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}

			l.logger.Error("failed to read LSP message", "err", err)
			continue
		}

		receivedMsg, err := decodeReceivedMessage(msg)
		if err != nil {
			l.logger.Error("failed to decode LSP message", "err", err)
			continue
		}

		kind := receivedMsg.Base.Kind()
		switch kind {
		case schema.MessageKindEnum.Notification:
			l.logger.Info("received LSP message", "kind", receivedMsg.Base.Kind(), "method", *receivedMsg.Base.Method, "bytes", len(receivedMsg.Content))
		case schema.MessageKindEnum.Request:
			l.logger.Info("received LSP message", "kind", receivedMsg.Base.Kind(), "method", *receivedMsg.Base.Method, "bytes", len(receivedMsg.Content))
		case schema.MessageKindEnum.Response:
			l.logger.Info("received LSP message", "kind", receivedMsg.Base.Kind(), "id", *receivedMsg.Base.ID, "bytes", len(receivedMsg.Content))
		default:
			l.logger.Info("received invalid LSP message", "bytes", len(receivedMsg.Content))
		}

		ok := l.Go(func() {
			l.handleMessage(receivedMsg)
		})
		if !ok {
			return
		}
	}
}

func decodeReceivedMessage(content []byte) (*schema.ReceivedMessage, error) {
	var message schema.AbstractMessage
	err := json.Unmarshal(content, &message)
	if err != nil {
		return nil, fmt.Errorf("message content decoding error: %w", err)
	}

	return schema.NewReceivedMessage(
		&message,
		content,
	), nil
}

func readMessage(in *bufio.Reader) ([]byte, error) {
	messageBuff := make([]byte, 0, 20)
	tmpBuf := make([]byte, 10)
	var headerMap *headers.Headers

headerLoop:
	for {
		bytesRead, err := in.Read(tmpBuf)
		if err != nil {
			return nil, err
		}

		messageBuff = append(messageBuff, tmpBuf[:bytesRead]...)
		lexer := headers.NewLexer(messageBuff)
		tokens := lexer.Lex()
		if lexer.ReachedEnd() {
			headerMap, err = headers.Parse(headers.NewSliceTokenProvider(tokens))
			if err != nil {
				return nil, err
			}
			messageBuff = messageBuff[lexer.Cursor():]
			break headerLoop
		}
	}

	strLength, ok := headerMap.GetOk("Content-Length")
	if !ok {
		return nil, errors.New("missing Content-Length header")
	}

	length, err := strconv.Atoi(strLength)
	if err != nil {
		return nil, err
	}

	tmpBuf = make([]byte, length-len(messageBuff))
	_, err = io.ReadFull(in, tmpBuf)
	if err != nil {
		return nil, err
	}

	contentBuf := make([]byte, 0, length)
	contentBuf = append(contentBuf, messageBuff...)
	contentBuf = append(contentBuf, tmpBuf...)
	return contentBuf, nil
}
