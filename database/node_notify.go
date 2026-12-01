package database

import "sync/atomic"

var nodeTaskNotifier atomic.Pointer[func()]

// Node task notifications are hints: the transaction may not have committed.
// Consumers must also check durable due tasks periodically.
func InstallNodeTaskNotifier(notify func()) func() {
	if notify == nil {
		return func() { /* No notifier was installed. */ }
	}
	installed := &notify
	nodeTaskNotifier.Store(installed)
	return func() { nodeTaskNotifier.CompareAndSwap(installed, nil) }
}

func notifyNodeTasks() {
	if notify := nodeTaskNotifier.Load(); notify != nil {
		(*notify)()
	}
}
