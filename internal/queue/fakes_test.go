package queue

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/library"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	id1 = "aaaaaaaaaaa"
	id2 = "bbbbbbbbbbb"
	id3 = "ccccccccccc"

	// what the video and its sound of the fake Videos weigh
	videoBytes = 5000
	audioBytes = 1000
)

var _ Core = (*addonkit.Client)(nil)
var _ Tool = (*downloader.Tool)(nil)
var _ Videos = (*downloader.InfoCache)(nil)

type importCall struct {
	paths []string
	ref   string
	owner int64
}

// fakeCore is the core: its movies folder, the references and what it was told.
type fakeCore struct {
	mu      sync.Mutex
	root    string
	infoErr error
	refs    map[string][]addonkit.RefFile
	refsErr error
	// onRefs runs while a question about a reference is being answered.
	onRefs  func()
	imports []importCall
	// importFn answers the call number n, from 1 (nil: it succeeds).
	importFn func(ctx context.Context, n int, c importCall) (addonkit.ImportResult, error)
	events   []any
	names    []string
}

func (c *fakeCore) Info(context.Context) (addonkit.Info, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return addonkit.Info{LibraryRoots: addonkit.LibraryRoots{Movies: c.root}}, c.infoErr
}

func (c *fakeCore) setRoot(root string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.root = root
}

func (c *fakeCore) RefFiles(_ context.Context, ref string) ([]addonkit.RefFile, error) {
	c.mu.Lock()
	files, err, hook := slices.Clone(c.refs[ref]), c.refsErr, c.onRefs
	c.mu.Unlock()
	if hook != nil {
		hook()
	}
	return files, err
}

func (c *fakeCore) setRef(ref string, item int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if item == 0 {
		delete(c.refs, ref)
		return
	}
	c.refs[ref] = []addonkit.RefFile{{FileID: 1, ItemID: item}}
}

func (c *fakeCore) Import(ctx context.Context, paths []string, ref string, owner int64) (addonkit.ImportResult, error) {
	c.mu.Lock()
	call := importCall{slices.Clone(paths), ref, owner}
	c.imports = append(c.imports, call)
	n, fn := len(c.imports), c.importFn
	c.mu.Unlock()
	if fn != nil {
		return fn(ctx, n, call)
	}
	return c.imported(call, int64(99+n)), nil
}

// imported is a successful import of call as the library item.
func (c *fakeCore) imported(call importCall, item int64) addonkit.ImportResult {
	c.setRef(call.ref, item)
	return addonkit.ImportResult{Files: []addonkit.ImportedFile{{Path: call.paths[0], FileID: 1, ItemID: item}}}
}

func (c *fakeCore) calls() []importCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.imports)
}

func (c *fakeCore) Event(_ context.Context, name string, data any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.names = append(c.names, name)
	c.events = append(c.events, data)
	return nil
}

func (c *fakeCore) eventCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

// fakeTool writes the video a download leaves.
type fakeTool struct {
	mu    sync.Mutex
	calls []downloader.DownloadRequest
	// download does the call number n, from 1 (nil: writeVideo).
	download func(ctx context.Context, n int, r downloader.DownloadRequest, on func(downloader.Progress)) error
	// ffmpeg runs when the video is about to be put together.
	ffmpeg func()
}

func (f *fakeTool) Download(ctx context.Context, r downloader.DownloadRequest, on func(downloader.Progress)) error {
	f.mu.Lock()
	f.calls = append(f.calls, r)
	n, fn := len(f.calls), f.download
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, n, r, on)
	}
	return writeVideo(r)
}

func (f *fakeTool) FFmpegCommand() func(context.Context, ...string) *exec.Cmd {
	f.mu.Lock()
	fn := f.ffmpeg
	f.mu.Unlock()
	if fn != nil {
		fn()
	}
	return nil
}

func (f *fakeTool) requests() []downloader.DownloadRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// writeVideo leaves a video that tells what was picked.
func writeVideo(r downloader.DownloadRequest) error {
	return os.WriteFile(filepath.Join(r.Dir, "video.mp4"), []byte("video "+r.Selector), 0o644)
}

// fakeVideos knows every video, in 1080p and 720p.
type fakeVideos struct {
	mu      sync.Mutex
	forgets []string
	// heights are the pictures offered; get replaces the whole answer.
	heights []int
	get     func(id string) (*video.Info, error)
}

func (v *fakeVideos) Get(_ context.Context, id string) (*video.Info, error) {
	v.mu.Lock()
	heights, get := slices.Clone(v.heights), v.get
	v.mu.Unlock()
	if get != nil {
		return get(id)
	}
	return info(id, heights...), nil
}

func (v *fakeVideos) Forget(id string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.forgets = append(v.forgets, id)
}

func (v *fakeVideos) offer(heights ...int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.heights = heights
}

func (v *fakeVideos) forgotten() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return slices.Clone(v.forgets)
}

func info(id string, heights ...int) *video.Info {
	in := &video.Info{
		ID: id, Title: "Title " + id, Channel: "Channel", UploadDate: "20240307",
		Description: "About it", Duration: 100,
		Formats: []video.Format{{ID: "140", VCodec: "none", ACodec: "mp4a.40.2", Filesize: audioBytes}},
	}
	for _, h := range heights {
		in.Formats = append(in.Formats, video.Format{
			ID: "v", VCodec: "avc1.64", ACodec: "none", Width: float64(h * 16 / 9), Height: float64(h),
			Filesize: videoBytes,
		})
	}
	return in
}

// selector is what the queue picks of the fake video for height.
func selector(t *testing.T, height int) string {
	t.Helper()
	q, ok := video.Pick(video.Qualities(info(id1, 1080, 720)), height)
	if !ok || q.Height != height {
		t.Fatalf("no %dp", height)
	}
	return q.Selector
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// film is what a movies folder holds before the addon puts anything there.
const film = "A film (2001)/A film (2001).mkv"

// moviesDir is a movies folder with a film in it.
func moviesDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	put(t, filepath.Join(root, film), "film")
	return root
}

// env is a queue's surroundings.
type env struct {
	t         *testing.T
	dir, root string
	core      *fakeCore
	tool      *fakeTool
	videos    *fakeVideos
	clock     *clock
	deps      Deps
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		t: t, dir: t.TempDir(), root: moviesDir(t),
		tool:   &fakeTool{},
		videos: &fakeVideos{heights: []int{1080, 720}},
		clock:  &clock{now: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)},
	}
	e.core = &fakeCore{root: e.root, refs: map[string][]addonkit.RefFile{}}
	e.deps = Deps{
		Core: e.core, Tool: e.tool, Videos: e.videos,
		Free:    func(string) (int64, error) { return 1 << 50, nil },
		Backoff: []time.Duration{time.Millisecond, time.Millisecond},
		Now:     e.clock.Now,
	}
	return e
}

func (e *env) open() *Queue {
	e.t.Helper()
	q, err := Open(e.dir, e.deps)
	if err != nil {
		e.t.Fatal(err)
	}
	return q
}

// run starts the worker; stop ends it and waits for it. It is stopped when the
// test ends at the latest.
func (e *env) run(q *Queue) (stop func()) {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Run(ctx)
	}()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			e.t.Error("the worker did not stop")
		}
	}
	e.t.Cleanup(stop)
	return stop
}

// add queues the video, a second after the one before.
func (e *env) add(q *Queue, id string) Job {
	e.t.Helper()
	e.clock.advance(time.Second)
	j, added, err := q.Add(request(id))
	if err != nil || !added {
		e.t.Fatalf("Add(%s): added %v, %v", id, added, err)
	}
	return j
}

func (e *env) work(id string) string { return library.WorkDir(e.root, id) }

// published is where the video with this id belongs.
func (e *env) published(id string) string {
	name := library.Name("Title "+id, id)
	return filepath.Join(e.root, "Weblink", name, name+".mp4")
}

// saved is the job as queue.json has it.
func (e *env) saved(id string) (Job, bool) {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dir, "queue.json"))
	if err != nil {
		e.t.Fatal(err)
	}
	var s struct {
		Version int
		Jobs    []Job
	}
	if err := json.Unmarshal(b, &s); err != nil || s.Version != 1 {
		e.t.Fatalf("queue.json: version %d, %v", s.Version, err)
	}
	for _, j := range s.Jobs {
		if j.VideoID == id {
			return j, true
		}
	}
	return Job{}, false
}

// store writes queue.json as an earlier run left it.
func (e *env) store(jobs ...Job) {
	e.t.Helper()
	b, err := json.Marshal(map[string]any{"version": 1, "jobs": jobs})
	if err != nil {
		e.t.Fatal(err)
	}
	put(e.t, filepath.Join(e.dir, "queue.json"), string(b))
}

func request(id string) Job {
	return Job{
		VideoID: id, Title: "asked", Channel: "someone", DurationSec: 99, Image: "img",
		Height: 1080, OwnerID: 7, OwnerUID: "u7", OwnerName: "Name", Lang: "en",
	}
}

// eventually waits for ok.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never: %s", what)
		}
	}
}

// await waits for the job to be in state.
func await(t *testing.T, q *Queue, id string, state State) Job {
	t.Helper()
	var j Job
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		var ok bool
		if j, ok = q.Get(id); ok && j.State == state {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s: never %s; it is %q %q", id, state, j.State, j.ErrorCode)
		}
	}
}

func stateOf(q *Queue, id string) State {
	j, _ := q.Get(id)
	return j.State
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || string(b) != want {
		t.Errorf("%s holds %q (%v), want %q", path, b, err, want)
	}
}

func wantGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s is there (%v)", path, err)
	}
}

func wantThere(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s: %v", path, err)
	}
}

// folders are the video folders in the movies folder, without the work folders.
func folders(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "Weblink"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	return names
}
