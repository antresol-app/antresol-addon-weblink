package queue

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/library"
	"github.com/antresol-app/antresol-addon-weblink/internal/link"
)

const (
	// keepDone is how many done jobs stay in the list.
	keepDone = 50
	// keepFailed is how long a failed job's work folder waits for a retry, and
	// sweepEvery how often an idle worker looks for those that have waited so
	// long.
	keepFailed = 7 * 24 * time.Hour
	sweepEvery = time.Hour
	// saveEvery and tellEvery: how often progress at most is written down and
	// told to the app.
	saveEvery = 15 * time.Second
	tellEvery = time.Second
	// eventTimeout bounds the telling.
	eventTimeout = 5 * time.Second
)

// Queue holds the jobs, in memory and in its folder.
type Queue struct {
	d                   Deps
	dir, path, lockPath string
	wake                chan struct{} // there may be a job to take
	cleaned             bool          // the worker's: old work folders are gone

	mu          sync.Mutex
	jobs        []*Job // in the order they were queued
	cur         *run   // the job the worker is on; nil: none
	saved, told time.Time
}

// run is the work on one job.
type run struct {
	job       *Job
	ctx       context.Context // ends with the worker's, or with a cancel
	cancel    context.CancelFunc
	cancelled bool          // under Queue.mu
	done      chan struct{} // closed when the worker has let go of the job
}

// Open reads the queue of the folder dir, made when missing. Jobs that were
// being downloaded or put together are queued again, their partial files kept;
// work folders of jobs that failed long ago are removed. Nothing is written
// before Run or a change.
func Open(dir string, d Deps) (*Queue, error) {
	if d.Free == nil {
		d.Free = library.FreeBytes
	}
	if d.Backoff == nil {
		d.Backoff = []time.Duration{5 * time.Second, 15 * time.Second, time.Minute, 5 * time.Minute}
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Sweep <= 0 {
		d.Sweep = sweepEvery
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := &Queue{d: d, dir: dir, path: filepath.Join(dir, "queue.json"), lockPath: filepath.Join(dir, "download.lock"),
		wake: make(chan struct{}, 1)}
	jobs, err := load(q.path)
	if err != nil {
		return nil, fmt.Errorf("download queue: %w", err)
	}
	for _, j := range jobs {
		// an id names folders: nothing but a video id gets that far
		if j == nil || !link.ValidID(j.VideoID) || !j.State.known() || q.find(j.VideoID) != nil {
			log.Printf("weblink: leaving out a job of the saved queue")
			continue
		}
		if j.State == StateDownloading || j.State == StateProcessing {
			j.State, j.Done, j.Fraction = StateQueued, 0, 0
		}
		q.jobs = append(q.jobs, j)
	}
	q.sweep()
	q.trim()
	return q, nil
}

// Add queues the job: what is asked for and who asks; the rest the queue says.
// A video that is queued or being done stays as it is (added false); one that
// is done or has failed is replaced. A failed job's work is gone on with when
// the same quality is asked for.
func (q *Queue) Add(j Job) (job Job, added bool, err error) {
	if !link.ValidID(j.VideoID) {
		return Job{}, false, fmt.Errorf("%q is not a video id", j.VideoID)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.d.Now()
	fresh := &Job{
		VideoID: j.VideoID, Title: j.Title, Channel: j.Channel, DurationSec: j.DurationSec, Image: j.Image,
		Height: j.Height, Transcode: j.Transcode, Size: j.Size,
		OwnerID: j.OwnerID, OwnerUID: j.OwnerUID, OwnerName: j.OwnerName, Lang: j.Lang,
		State: StateQueued, CreatedAt: now, UpdatedAt: now,
	}
	old := q.find(j.VideoID)
	if old != nil {
		if old.State.active() {
			return *old, false, nil
		}
		if old.State == StateError {
			fresh.Root, fresh.Selector, fresh.Fetched = old.Root, old.Selector, old.Fetched
		}
	}
	before := slices.Clone(q.jobs)
	q.remove(old)
	q.jobs = append(q.jobs, fresh)
	if err := q.save(); err != nil {
		q.jobs = before
		return Job{}, false, fmt.Errorf("download queue: %w", err)
	}
	// before the worker can take the new job: the lock is held
	if old != nil && old.State == StateError && old.Height != fresh.Height {
		removeWork(old)
	}
	q.signal()
	q.tell()
	return *fresh, true, nil
}

// Get is the job of the video.
func (q *Queue) Get(id string) (Job, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j := q.find(id); j != nil {
		return *j, true
	}
	return Job{}, false
}

// List is the jobs, the newest first.
func (q *Queue) List() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	list := make([]Job, 0, len(q.jobs))
	for _, j := range slices.Backward(q.jobs) {
		list = append(list, *j)
	}
	slices.SortStableFunc(list, func(a, b Job) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return list
}

// Active is how many jobs have yet to end.
func (q *Queue) Active() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for _, j := range q.jobs {
		if j.State.active() {
			n++
		}
	}
	return n
}

// Cancel stops a job that has yet to end and removes it with its work; it
// returns when nothing of it runs. A job that goes into the library cannot be
// stopped (ErrBusy). A done or failed job leaves the list; the library keeps
// what it has. The job returned is the one cancelled, as it was.
func (q *Queue) Cancel(id string, a Actor) (Job, error) { return q.cancel(id, a, false) }

// CancelActive is Cancel for a job that has yet to end. One that has ended is
// left as it is, with its work (ErrEnded): whoever means to stop a download
// must not remove what is left of one that ended meanwhile.
func (q *Queue) CancelActive(id string, a Actor) (Job, error) { return q.cancel(id, a, true) }

func (q *Queue) cancel(id string, a Actor, activeOnly bool) (Job, error) {
	q.mu.Lock()
	j := q.find(id)
	var err error
	switch {
	case j == nil:
		err = ErrNotFound
	case activeOnly && !j.State.active():
		err = ErrEnded
	case !a.may(j):
		err = ErrForbidden
	case j.State == StateImporting:
		err = ErrBusy
	}
	if err != nil {
		q.mu.Unlock()
		return Job{}, err
	}
	was := *j
	if r := q.cur; r != nil && r.job == j && j.State.active() {
		// the worker removes it, once what it runs has ended
		r.cancelled = true
		r.cancel()
		q.mu.Unlock()
		<-r.done
		return was, nil
	}
	defer q.mu.Unlock()
	q.drop(j)
	return was, nil
}

// Retry queues a failed job again, at the end.
func (q *Queue) Retry(id string, a Actor) (Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := q.find(id)
	switch {
	case j == nil:
		return Job{}, ErrNotFound
	case !a.may(j):
		return Job{}, ErrForbidden
	case j.State != StateError:
		return Job{}, ErrBusy
	}
	was, before := *j, slices.Clone(q.jobs)
	now := q.d.Now()
	j.State, j.ErrorCode, j.ErrorReason, j.Done, j.Fraction = StateQueued, "", "", 0, 0
	j.CreatedAt, j.UpdatedAt = now, now
	q.remove(j)
	q.jobs = append(q.jobs, j)
	if err := q.save(); err != nil {
		*j, q.jobs = was, before
		return Job{}, fmt.Errorf("download queue: %w", err)
	}
	q.signal()
	q.tell()
	return *j, nil
}

// InLibrary is the library item of the video, when the library has it. A done
// job of a video the library has no more leaves the list.
func (q *Queue) InLibrary(ctx context.Context, id string) (itemID int64, ok bool, err error) {
	if !link.ValidID(id) {
		return 0, false, nil
	}
	// only a job that was done before the question: its answer may be older
	// than a job that ends meanwhile
	q.mu.Lock()
	done := q.find(id)
	if done != nil && done.State != StateDone {
		done = nil
	}
	q.mu.Unlock()
	files, err := q.d.Core.RefFiles(ctx, Ref(id))
	if err != nil {
		return 0, false, err
	}
	for _, f := range files {
		if f.ItemID > 0 {
			return f.ItemID, true, nil
		}
	}
	if done != nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.find(id) == done {
			q.drop(done)
		}
	}
	return 0, false, nil
}

// sweep removes the work folders of the jobs that failed more than keepFailed
// ago. Open calls it, and the worker between its jobs: never while a download
// runs.
func (q *Queue) sweep() {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.State == StateError && q.d.Now().Sub(j.UpdatedAt) > keepFailed {
			removeWork(j)
		}
	}
}

// The methods below are called with q.mu held.

func (q *Queue) find(id string) *Job {
	for _, j := range q.jobs {
		if j.VideoID == id {
			return j
		}
	}
	return nil
}

func (q *Queue) remove(job *Job) {
	q.jobs = slices.DeleteFunc(q.jobs, func(j *Job) bool { return j == job })
}

// drop removes a job nothing works on, with its work folder.
func (q *Queue) drop(j *Job) {
	// a done job has no work, and its video is the library's
	if j.State != StateDone {
		removeWork(j)
	}
	q.remove(j)
	q.keep()
	q.tell()
}

// trim keeps the keepDone jobs that were done last.
func (q *Queue) trim() {
	var done []*Job
	for _, j := range q.jobs {
		if j.State == StateDone {
			done = append(done, j)
		}
	}
	if len(done) <= keepDone {
		return
	}
	slices.SortStableFunc(done, func(a, b *Job) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
	for _, j := range done[:len(done)-keepDone] {
		q.remove(j)
	}
}

func (q *Queue) save() error {
	if err := store(q.path, q.jobs); err != nil {
		return err
	}
	q.saved = q.d.Now()
	return nil
}

// keep saves a change that stands whether or not it can be written down.
func (q *Queue) keep() {
	if err := q.save(); err != nil {
		log.Printf("weblink: download queue: %v", err)
	}
}

func (q *Queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// tell tells the app that the queue has changed: it asks what is new. Nobody
// waits for that.
func (q *Queue) tell() {
	q.told = q.d.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), eventTimeout)
		defer cancel()
		if err := q.d.Core.Event(ctx, "progress", map[string]any{}); err != nil {
			log.Printf("weblink: event: %v", err)
		}
	}()
}

// removeWork removes the work folder of the job, if it has one.
func removeWork(j *Job) {
	// a root that is not absolute would be taken against the working folder
	if !filepath.IsAbs(j.Root) || !link.ValidID(j.VideoID) {
		return
	}
	removeDir(library.WorkDir(j.Root, j.VideoID))
}
