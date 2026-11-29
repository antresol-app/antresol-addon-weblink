package downloader

import (
	"runtime"
	"syscall"
)

// dieWithAddon has the kernel ask the process a command starts to end should the
// addon be killed before it. SIGTERM, not SIGKILL: the standalone tool is a
// launcher whose worker does the download, and the launcher passes on only a
// signal it can catch. What the worker has started itself, ffmpeg among it, gets
// none and goes on until it ends by itself. The signal comes when the thread that
// started the process ends, not only the addon: so the goroutine keeps its
// thread, which nothing else can then end, until it calls release, once the
// command has ended.
func dieWithAddon(attr *syscall.SysProcAttr) (release func()) {
	runtime.LockOSThread()
	attr.Pdeathsig = syscall.SIGTERM
	return runtime.UnlockOSThread
}
