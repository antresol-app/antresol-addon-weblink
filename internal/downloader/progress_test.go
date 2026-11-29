package downloader

import (
	"context"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestProgressParsed(t *testing.T) {
	tool := newTool(t, func(cmd *exec.Cmd) error {
		// as the pipe delivers it: lines in pieces
		for _, piece := range []string{
			"[site] Extracting URL\n",
			"wl-dl 10 100 NA 137\n",
			"[info] writing thumbnail\nwl-dl 5 NA 5",
			"0.5 140\n",
			"wl-dl 7 NA NA 140\r\n",
			"wl-dl 8.0 200.0 300 251-drc\n",
			"wl-dl NA 100 NA 137\n",
			"wl-dl 1 100 NA\n",
			"wl-dl -1 100 NA 137\n",
			"wl-dl NaN 100 NA 137\n",
			"wl-dl 1e300 100 NA 137\n",
			"other wl-dl 1 100 NA 137\n",
			strings.Repeat("x", maxLine), "wl-dl 2 100 NA 137\n", // the end of an overlong line
			strings.Repeat("y", 3*maxLine) + "\n",
			"wl-dl 9 Inf NA 137\n",
			"wl-dl 99 100 NA 137", // cut off
		} {
			io.WriteString(cmd.Stdout, piece)
		}
		return nil
	})
	var got []Progress
	if err := download(context.Background(), tool, t.TempDir(), func(p Progress) { got = append(got, p) }); err != nil {
		t.Fatal(err)
	}
	want := []Progress{
		{Format: "137", Done: 10, Total: 100},
		{Format: "140", Done: 5, Total: 50},
		{Format: "140", Done: 7},
		{Format: "251-drc", Done: 8, Total: 200},
		{Format: "137", Done: 9},
	}
	if !slices.Equal(got, want) {
		t.Errorf("progress\n  %+v\nwant\n  %+v", got, want)
	}
}
