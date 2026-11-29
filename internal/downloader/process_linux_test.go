package downloader

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// An addon that is killed outright cannot stop its download: the kernel asks
// the process it started to end, and that one, as the standalone tool's launcher
// does, passes it on to its worker. A killed launcher would pass nothing on.
func TestKilledAddonKillsTool(t *testing.T) {
	const standIn = "TOOL_TEST_ADDON"
	if dir := os.Getenv(standIn); dir != "" {
		// this process stands for the addon, and downloads until it is killed
		tool := &Tool{Bundled: filepath.Join(dir, "yt-dlp"), TmpDir: filepath.Join(dir, "tmp")}
		t.Error(download(context.Background(), tool, dir, nil))
		return
	}
	dir := t.TempDir()
	launcherFile, workerFile := filepath.Join(dir, "launcher"), filepath.Join(dir, "worker")
	executable(t, filepath.Join(dir, "yt-dlp"), "sleep 60 &\nworker=$!\ntrap 'kill $worker' TERM\n"+
		"echo $$ > '"+launcherFile+"'\necho $worker > '"+workerFile+"'\nwait $worker")
	addon := exec.Command(os.Args[0], "-test.run=^TestKilledAddonKillsTool$")
	addon.Env = append(os.Environ(), standIn+"="+dir)
	if err := addon.Start(); err != nil {
		t.Fatal(err)
	}
	defer addon.Wait()
	defer addon.Process.Kill()
	worker := pidIn(t, workerFile)
	launcher := pidIn(t, launcherFile)
	if err := addon.Process.Kill(); err != nil { // SIGKILL
		t.Fatal(err)
	}
	wantGone(t, launcher)
	wantGone(t, worker)
}
