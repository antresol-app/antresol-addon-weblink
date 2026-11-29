package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/antresol-app/antresol/addonkit"
)

// config is where the programs the addon runs are.
type config struct {
	Tool, Deno string // the download tool and Deno, absolute paths
	FFmpeg     string // "": the server's, as its /info names it
}

// loadConfig reads the ANTRESOL_WEBLINK_YTDLP, _DENO and _FFMPEG overrides.
// Without them the download tool and Deno are the ones the release puts beside
// the addon.
func loadConfig(env addonkit.Env) (config, error) {
	exe, err := os.Executable()
	if err != nil {
		return config{}, fmt.Errorf("the addon's own folder: %w", err)
	}
	dir := filepath.Dir(exe)
	c := config{Tool: filepath.Join(dir, "yt-dlp"), Deno: filepath.Join(dir, "deno")}
	for name, path := range map[string]*string{"YTDLP": &c.Tool, "DENO": &c.Deno, "FFMPEG": &c.FFmpeg} {
		if v := env.Var(name); v != "" {
			if *path, err = program(v); err != nil {
				return config{}, fmt.Errorf("%s%s: %w", env.Prefix(), name, err)
			}
		}
	}
	return c, nil
}

// program is the absolute path of what an override names: a file, or a program
// on PATH. A download runs in a folder of its own, where a relative path would
// name something else.
func program(v string) (string, error) {
	if !strings.ContainsRune(v, filepath.Separator) {
		if found, err := exec.LookPath(v); err == nil {
			v = found
		}
	}
	return filepath.Abs(v)
}
