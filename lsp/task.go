package lsp

import (
	"bufio"

	"github.com/elk-language/elk/lsp/schema"
)

type task interface {
	task()
}

type writeMessageTask struct {
	msg schema.Type
}

func (writeMessageTask) task() {}

type initTypecheckTask struct{}

func (initTypecheckTask) task() {}

type registerFileWatcherTask struct{}

func (registerFileWatcherTask) task() {}

func (l *lsp) addTask(task task) {
	l.tasksChan <- task
}

func (l *lsp) addWriteMessageTask(msg schema.Type) {
	l.addTask(&writeMessageTask{msg: msg})
}

func (l *lsp) workTasks(out *bufio.Writer) {
	for {
		select {
		case <-l.ctx.Done():
			return
		case task := <-l.tasksChan:
			switch t := task.(type) {
			case *writeMessageTask:
				l.writeMessage(out, t.msg)
			case initTypecheckTask:
				go l.initTypecheck()
			case registerFileWatcherTask:
				l.registerFileWatcher()
			}
		}
	}
}
