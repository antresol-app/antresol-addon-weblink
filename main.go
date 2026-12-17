// The «weblink» addon (contract 1, docs/addons/contract.md in the core): it
// saves a video, named by a link pasted into Search, to the movie library.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/api"
	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/queue"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	// stopWithin bounds a stop: the server kills the addon 10 s after SIGTERM.
	stopWithin = 8 * time.Second
	// requestsEnd is how long the requests in flight have to end.
	requestsEnd = 3 * time.Second
	// orphanGrace is how long a download left running has to end by itself.
	orphanGrace = 5 * time.Second
	// infoWait bounds a question about the server.
	infoWait = 5 * time.Second
)

func main() {
	env, err := addonkit.FromEnv()
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := loadConfig(env)
	if err != nil {
		log.Fatal(err)
	}
	// the core stops an addon with SIGTERM
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := serve(ctx, env, cfg); err != nil {
		log.Fatal(err)
	}
}

// serve runs the addon until ctx ends: it listens at once and starts the work
// behind the socket as soon as it may.
func serve(ctx context.Context, env addonkit.Env, cfg config) error {
	// the tools get paths in the data folder, and run elsewhere
	data, err := filepath.Abs(env.DataDir)
	if err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	os.Remove(env.Socket) // a stale socket of an earlier run
	ln, err := net.Listen("unix", env.Socket)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	ready, routes := &addonkit.Ready{}, &late{locale: env.Locale}
	srv := &http.Server{Handler: newHandler(ready, routes), ReadHeaderTimeout: 10 * time.Second}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	served := make(chan error, 1)
	go func() {
		served <- srv.Serve(ln)
		cancel() // without a socket there is nothing to run for
	}()
	log.Printf("%s: serving on %s", env.ID, env.Socket)

	a := &addon{}
	if err = a.start(ctx, env, data, cfg, routes); err == nil {
		ready.Set()
		<-ctx.Done()
	}
	if ctx.Err() != nil {
		err = nil // a stop during the start is not a failure of it
	}
	cancel()
	a.stop(srv)
	if serveErr := <-served; !errors.Is(serveErr, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", serveErr)
	}
	return err
}

// newHandler is what the addon serves on its socket.
func newHandler(ready *addonkit.Ready, routes http.Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", ready.Health)
	mux.Handle("/api/", routes)
	return mux
}

// late is the API, which is there once the addon has started.
type late struct {
	locale  string
	handler atomic.Pointer[http.Handler]
}

func (l *late) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h := l.handler.Load(); h != nil {
		(*h).ServeHTTP(w, r)
		return
	}
	// in the language of the profile that asks, else the server's
	lang := l.locale
	if u, ok := addonkit.UserFrom(r); ok && u.Lang != "" {
		lang = u.Lang
	}
	text := "Расширение запускается"
	if lang == "en" {
		text = "The addon is starting"
	}
	addonkit.WriteError(w, http.StatusServiceUnavailable, text)
}

// addon is what runs behind the socket.
type addon struct {
	// lock says that this instance alone works on the data folder.
	lock    *os.File
	lookups *lookups
	running sync.WaitGroup
}

// start brings the work up and puts the API behind routes. It waits until no
// earlier instance works on the data: an update starts the new version while
// the old one still runs, and stops that one once this one answers /health.
func (a *addon) start(ctx context.Context, env addonkit.Env, data string, cfg config, routes *late) error {
	lock, err := queue.Lock(ctx, filepath.Join(data, "queue.lock"))
	if err != nil {
		return fmt.Errorf("queue lock: %w", err)
	}
	a.lock = lock

	tool := &downloader.Tool{
		Bundled: cfg.Tool, Deno: cfg.Deno,
		ToolsDir: filepath.Join(data, "tools"),
		CacheDir: filepath.Join(data, "cache"),
		TmpDir:   filepath.Join(data, "tmp"),
	}
	if err := emptyTemp(ctx, filepath.Join(data, "download.lock"), tool.TmpDir); err != nil {
		return fmt.Errorf("temp folder: %w", err)
	}
	core := addonkit.NewClient(env)
	tool.FFmpeg = ffmpeg(ctx, core, cfg.FFmpeg)
	a.lookups = newLookups(tool.Info)
	videos := downloader.NewInfoCache(a.lookups.get)
	// the queue removes what is old in TmpDir: the tool's own folder
	q, err := queue.Open(data, queue.Deps{Core: core, Tool: tool, Videos: videos, TmpDir: tool.TmpDir, Locale: env.Locale})
	if err != nil {
		return err
	}
	h := api.New(api.Deps{Queue: q, Videos: videos, Core: core, Locale: env.Locale})
	routes.handler.Store(&h)
	a.running.Go(func() { tool.Loop(ctx) })
	a.running.Go(func() { q.Run(ctx) })
	return nil
}

// stop ends the requests and the work, whose context has ended, within
// stopWithin.
func (a *addon) stop(srv *http.Server) {
	deadline := time.After(stopWithin)
	// first: requests and the worker may be waiting for a lookup
	if a.lookups != nil {
		a.lookups.end()
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		a.running.Wait()
		if a.lookups != nil {
			a.lookups.running.Wait()
		}
	}()
	limited, cancel := context.WithTimeout(context.Background(), requestsEnd)
	defer cancel()
	if err := srv.Shutdown(limited); err != nil {
		srv.Close()
	}
	select {
	case <-ended:
		if a.lock != nil {
			a.lock.Close()
		}
	case <-deadline:
		// the lock stays held until the process is gone
		log.Printf("weblink: still busy after %s: leaving", stopWithin)
	}
}

// emptyTemp empties the download tool's temp folder. A download that an
// instance which is gone has left running is ended first, and the download
// lock held meanwhile.
func emptyTemp(ctx context.Context, lockPath, dir string) error {
	if err := queue.ReapOrphan(ctx, lockPath, orphanGrace); err != nil {
		return err
	}
	lock, err := queue.Lock(ctx, lockPath)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("weblink: temp folder: %v", err)
	}
	return os.MkdirAll(dir, 0o700)
}

// ffmpeg names the ffmpeg to use: the one set for the addon, else the one the
// server's /info names, asked now and, as long as none is known, again whenever
// one is wanted: no download starts without it only because an earlier question
// got no answer.
func ffmpeg(ctx context.Context, core interface {
	Info(context.Context) (addonkit.Info, error)
}, set string) func() string {
	if set != "" {
		return func() string { return set }
	}
	var path atomic.Value
	named := func() string {
		if p, _ := path.Load().(string); p != "" {
			return p
		}
		limited, cancel := context.WithTimeout(ctx, infoWait)
		defer cancel()
		info, err := core.Info(limited)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("weblink: the server's ffmpeg: %v", err)
			}
			return ""
		}
		path.Store(info.FFmpeg)
		return info.FFmpeg
	}
	named()
	return named
}

// lookups are the questions about videos. The cache in front of them gives them
// a context that does not end: these end with the addon.
type lookups struct {
	ask     func(context.Context, string) (*video.Info, error)
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex // no question is counted once ctx has ended
	running sync.WaitGroup
}

func newLookups(ask func(context.Context, string) (*video.Info, error)) *lookups {
	ctx, cancel := context.WithCancel(context.Background())
	return &lookups{ask: ask, ctx: ctx, cancel: cancel}
}

func (l *lookups) get(_ context.Context, id string) (*video.Info, error) {
	l.mu.Lock()
	if err := l.ctx.Err(); err != nil {
		l.mu.Unlock()
		return nil, err
	}
	l.running.Add(1)
	l.mu.Unlock()
	defer l.running.Done()
	return l.ask(l.ctx, id)
}

// end stops the questions being asked and refuses the later ones; running tells
// when the former have ended.
func (l *lookups) end() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cancel()
}
