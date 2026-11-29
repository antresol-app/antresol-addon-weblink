package downloader

import (
	"context"
	"sync"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/video"
)

const (
	// infoFresh and errorFresh: how long an answer and a failure are served.
	infoFresh  = 10 * time.Minute
	errorFresh = 30 * time.Second
	// lookups at once; the others wait their turn.
	lookups = 2
	// maxEntries bounds the videos remembered, those being asked about too.
	maxEntries = 100
)

var errBusy = &Error{Code: CodeOther, Line: "too many videos being looked up"}

// InfoCache remembers what was found about videos, so that one question is
// asked once however many wait for its answer.
type InfoCache struct {
	fetch func(context.Context, string) (*video.Info, error)
	slots chan struct{}

	mu      sync.Mutex
	entries map[string]*entry
}

// entry is a video being asked about, then the answer: done is closed once the
// other fields are set (expires under mu).
type entry struct {
	done    chan struct{}
	info    *video.Info
	err     error
	expires time.Time // zero while being asked about
}

// NewInfoCache is a cache over fetch, which bounds its own time: the context it
// gets does not end.
func NewInfoCache(fetch func(context.Context, string) (*video.Info, error)) *InfoCache {
	return &InfoCache{fetch: fetch, slots: make(chan struct{}, lookups), entries: map[string]*entry{}}
}

// Get is what is known about the video, asking when nothing fresh is. When ctx
// ends first the error is its error, and the question goes on for the next one
// who asks. The Info is shared: nobody changes it.
func (c *InfoCache) Get(ctx context.Context, id string) (*video.Info, error) {
	e, err := c.entry(ctx, id)
	if err != nil {
		return nil, err
	}
	select {
	case <-e.done: // an answer at hand needs no time
	default:
		select {
		case <-e.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return e.info, e.err
}

// Forget drops what is known about the video.
func (c *InfoCache) Forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, id)
}

// entry is the video's entry, a new one with its question started when there
// is none that is fresh.
func (c *InfoCache) entry(ctx context.Context, id string) (*entry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[id]; e != nil {
		if e.expires.IsZero() || time.Now().Before(e.expires) {
			return e, nil
		}
		delete(c.entries, id)
	}
	if len(c.entries) >= maxEntries && !c.evict() {
		return nil, errBusy
	}
	e := &entry{done: make(chan struct{})}
	c.entries[id] = e
	go c.load(context.WithoutCancel(ctx), id, e)
	return e, nil
}

// evict drops the answer that expires first; false when every entry is still
// being asked about. c.mu is held.
func (c *InfoCache) evict() bool {
	oldest := ""
	var first time.Time
	for id, e := range c.entries {
		if !e.expires.IsZero() && (first.IsZero() || e.expires.Before(first)) {
			oldest, first = id, e.expires
		}
	}
	if first.IsZero() {
		return false
	}
	delete(c.entries, oldest)
	return true
}

func (c *InfoCache) load(ctx context.Context, id string, e *entry) {
	c.slots <- struct{}{}
	info, err := c.fetch(ctx, id)
	<-c.slots
	fresh := infoFresh
	if err != nil {
		fresh = errorFresh
	}
	c.mu.Lock()
	e.info, e.err, e.expires = info, err, time.Now().Add(fresh)
	c.mu.Unlock()
	close(e.done)
}
