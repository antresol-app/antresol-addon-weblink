package downloader

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/video"
)

// source counts the lookups of a cache; each takes wait, or lasts until
// release is closed, and fails with err.
type source struct {
	mu      sync.Mutex
	calls   map[string]int
	running int
	most    int
	wait    time.Duration
	release chan struct{}
	err     error
}

func (s *source) fetch(ctx context.Context, id string) (*video.Info, error) {
	s.mu.Lock()
	if s.calls == nil {
		s.calls = map[string]int{}
	}
	s.calls[id]++
	s.running++
	s.most = max(s.most, s.running)
	s.mu.Unlock()
	if s.release != nil {
		<-s.release
	}
	time.Sleep(s.wait)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	if err := cmpErr(ctx.Err(), s.err); err != nil {
		return nil, err
	}
	return &video.Info{ID: id}, nil
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (s *source) count(id string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[id]
}

func get(t *testing.T, c *InfoCache, id string) {
	t.Helper()
	info, err := c.Get(context.Background(), id)
	if err != nil || info == nil || info.ID != id {
		t.Errorf("Get(%s) = %+v, %v", id, info, err)
	}
}

func TestInfoCache(t *testing.T) {
	t.Run("one fetch for two asking", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{wait: time.Second}
			c := NewInfoCache(s.fetch)
			var wg sync.WaitGroup
			wg.Go(func() { get(t, c, "a") })
			wg.Go(func() { get(t, c, "a") })
			wg.Wait()
			if n := s.count("a"); n != 1 {
				t.Errorf("%d fetches", n)
			}
		})
	})

	t.Run("a success for ten minutes", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{wait: time.Minute} // counted from the answer
			c := NewInfoCache(s.fetch)
			get(t, c, "a")
			time.Sleep(10*time.Minute - time.Second)
			get(t, c, "a")
			if n := s.count("a"); n != 1 {
				t.Errorf("within 10 minutes: %d fetches", n)
			}
			time.Sleep(time.Second)
			get(t, c, "a")
			if n := s.count("a"); n != 2 {
				t.Errorf("after 10 minutes: %d fetches", n)
			}
		})
	})

	t.Run("an error for half a minute", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			fail := &Error{Code: CodeBotCheck, Line: "ERROR: x"}
			s := &source{err: fail}
			c := NewInfoCache(s.fetch)
			ask := func(fetches int) {
				t.Helper()
				if info, err := c.Get(t.Context(), "a"); info != nil || !errors.Is(err, fail) {
					t.Errorf("%v, %v", info, err)
				}
				if n := s.count("a"); n != fetches {
					t.Errorf("%d fetches, want %d", n, fetches)
				}
			}
			ask(1)
			time.Sleep(30*time.Second - time.Millisecond)
			ask(1)
			time.Sleep(time.Millisecond)
			ask(2)
		})
	})

	t.Run("forgotten", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{}
			c := NewInfoCache(s.fetch)
			get(t, c, "a")
			c.Forget("a")
			c.Forget("never asked")
			get(t, c, "a")
			if n := s.count("a"); n != 2 {
				t.Errorf("%d fetches", n)
			}
		})
	})

	t.Run("forgotten while being fetched", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{release: make(chan struct{})}
			c := NewInfoCache(s.fetch)
			var wg sync.WaitGroup
			wg.Go(func() { get(t, c, "a") })
			synctest.Wait()
			c.Forget("a")
			wg.Go(func() { get(t, c, "a") })
			synctest.Wait()
			close(s.release)
			wg.Wait()
			get(t, c, "a")
			if n := s.count("a"); n != 2 {
				t.Errorf("%d fetches", n)
			}
		})
	})

	t.Run("two fetches at once", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{release: make(chan struct{})}
			c := NewInfoCache(s.fetch)
			var wg sync.WaitGroup
			for i := range 5 {
				wg.Go(func() { get(t, c, fmt.Sprint(i)) })
			}
			synctest.Wait()
			s.mu.Lock()
			running := s.running
			s.mu.Unlock()
			if running != 2 {
				t.Errorf("%d running", running)
			}
			close(s.release)
			wg.Wait()
			if s.most != 2 || len(s.calls) != 5 {
				t.Errorf("at most %d at once, %d fetched", s.most, len(s.calls))
			}
		})
	})

	t.Run("a hundred entries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{}
			c := NewInfoCache(s.fetch)
			for i := range 150 {
				get(t, c, fmt.Sprint(i))
				time.Sleep(time.Millisecond)
				if n := len(c.entries); n > 100 {
					t.Fatalf("%d entries", n)
				}
			}
			// the newest stayed, the oldest went
			get(t, c, "149")
			get(t, c, "50")
			get(t, c, "49")
			if s.count("149") != 1 || s.count("50") != 1 || s.count("49") != 2 {
				t.Errorf("fetches: 149 %d, 50 %d, 49 %d", s.count("149"), s.count("50"), s.count("49"))
			}
		})
	})

	t.Run("a hundred being fetched", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{release: make(chan struct{})}
			c := NewInfoCache(s.fetch)
			var wg sync.WaitGroup
			for i := range 100 {
				wg.Go(func() { get(t, c, fmt.Sprint(i)) })
			}
			synctest.Wait()
			// no room, and none of those running is thrown out
			if info, err := c.Get(t.Context(), "one more"); info != nil || CodeOf(err) != CodeOther {
				t.Errorf("%v, %v", info, err)
			}
			if n := len(c.entries); n != 100 {
				t.Errorf("%d entries", n)
			}
			close(s.release)
			wg.Wait()
			get(t, c, "one more")
		})
	})

	t.Run("the caller leaves", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := &source{wait: time.Minute}
			c := NewInfoCache(s.fetch)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			start := time.Now()
			if info, err := c.Get(ctx, "a"); info != nil || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%v, %v", info, err)
			}
			if d := time.Since(start); d != time.Second {
				t.Errorf("answered after %v", d)
			}
			// the lookup went on, not stopped with the caller
			get(t, c, "a")
			if n := s.count("a"); n != 1 {
				t.Errorf("%d fetches", n)
			}
			// what is there needs no waiting
			if info, err := c.Get(ctx, "a"); info == nil || err != nil {
				t.Errorf("cached, the caller's time over: %v, %v", info, err)
			}
		})
	})
}
