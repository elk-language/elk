package lsp

import (
	"bufio"
	"time"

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

type checkTask interface {
	checkTask()
}

func (l *lsp) addCheckTask(task checkTask) {
	l.checkTasksChan <- task
}

type recheckFile struct {
	file    *File
	version int
}

func (*recheckFile) checkTask() {}

type recheckFileGroupsOfFile struct {
	file    *File
	version int
}

func (*recheckFileGroupsOfFile) checkTask() {}

const checkTaskDebounce = 200 * time.Millisecond

func (l *lsp) workCheckTasks() {
	for {
		select {
		case <-l.ctx.Done():
			return
		case task := <-l.checkTasksChan:
			switch t := task.(type) {
			case *recheckFile:
				if l.recheckFile(t.file, t.version) {
					continue
				}
			case *recheckFileGroupsOfFile:
				if l.recheckAllFileGroupsOfFile(t.file, t.version) {
					continue
				}
			}
		}

		time.Sleep(checkTaskDebounce)
	}
}
