package main

import (
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// the platforms a release is built for (the Makefile's PLATFORMS)
var platforms = []string{"linux/amd64", "linux/arm64", "darwin/arm64"}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile("antresol-addon.json")
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		ID          string            `json:"id"`
		Name        map[string]string `json:"name"`
		Description map[string]string `json:"description"`
		Contract    int               `json:"contract"`
		MinCore     string            `json:"minCore"`
		Access      string            `json:"access"`
		Permissions []string          `json:"permissions"`
		Hooks       json.RawMessage   `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "weblink" {
		t.Errorf("id = %q, want weblink", m.ID)
	}
	if m.Access != "adults" {
		t.Errorf("access = %q, want adults", m.Access)
	}
	want := []string{"events", "images", "library.read", "library.write"}
	if got := slices.Sorted(slices.Values(m.Permissions)); !slices.Equal(got, want) {
		t.Errorf("permissions = %q, want %q", got, want)
	}
	if m.Contract != 1 {
		t.Errorf("contract = %d, want 1", m.Contract)
	}
	name := map[string]string{"ru": "По ссылке", "en": "From a link"}
	if !maps.Equal(m.Name, name) {
		t.Errorf("name = %q, want %q", m.Name, name)
	}
	description := map[string]string{
		"ru": "Сохраняет в медиатеку видео по ссылке, вставленной в поиск",
		"en": "Saves a video to the library from a link pasted into Search",
	}
	if !maps.Equal(m.Description, description) {
		t.Errorf("description = %q, want %q", m.Description, description)
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(m.MinCore) {
		t.Errorf("minCore = %q, want X.Y.Z", m.MinCore)
	}
	if m.Hooks != nil {
		t.Errorf("hooks = %s, want none", m.Hooks)
	}
}

func TestToolsLock(t *testing.T) {
	raw, err := os.ReadFile("tools/tools.lock")
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	sums := map[string][]string{} // "<tool> <os>/<arch>" -> its lines' sha256
	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			versions[key] = value
			continue
		}
		f := strings.Fields(line)
		if len(f) != 4 {
			t.Errorf("line %q: want <tool> <os>/<arch> <asset> <sha256>", line)
			continue
		}
		sums[f[0]+" "+f[1]] = append(sums[f[0]+" "+f[1]], f[3])
	}
	sha256Re := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, tool := range []string{"yt-dlp", "deno"} {
		for _, p := range platforms {
			key := tool + " " + p
			if got := sums[key]; len(got) != 1 || !sha256Re.MatchString(got[0]) {
				t.Errorf("%s: sha256 lines %q, want exactly one of 64 hex digits", key, got)
			}
		}
	}
	for _, key := range []string{"YTDLP_VERSION", "DENO_VERSION"} {
		if versions[key] == "" {
			t.Errorf("%s is not set", key)
		}
	}
	// the download tool runs the site's scripts with Deno 2.3 or newer
	m := regexp.MustCompile(`^v(\d+)\.(\d+)\.\d+$`).FindStringSubmatch(versions["DENO_VERSION"])
	if m == nil {
		t.Fatalf("DENO_VERSION = %q, want vX.Y.Z", versions["DENO_VERSION"])
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 2 || major == 2 && minor < 3 {
		t.Errorf("DENO_VERSION = %s, want v2.3 or newer", versions["DENO_VERSION"])
	}
}
