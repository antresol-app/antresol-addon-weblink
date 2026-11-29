//go:build !linux

package downloader

import "syscall"

// dieWithAddon does nothing where the system has no signal for the end of the
// process that started another: a download left running is ended at the next
// start.
func dieWithAddon(*syscall.SysProcAttr) (release func()) { return func() {} }
