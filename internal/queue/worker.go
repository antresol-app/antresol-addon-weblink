package queue

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/antresol-app/antresol-addon-weblink/internal/downloader"
	"github.com/antresol-app/antresol-addon-weblink/internal/library"
	"github.com/antresol-app/antresol-addon-weblink/internal/video"
	"github.com/antresol-app/antresol/addonkit"
)

const (
	// orphanGrace is how long a download that is running at the start has to
	// end by itself: that of an instance that is being stopped.
	orphanGrace = 5 * time.Second
	// tmpKept: what is younger in the tool's temp folder may be in use by a
	// question about a video, which runs whenever somebody asks.
	tmpKept = 10 * time.Minute
)

// Run does the jobs, one at a time, until ctx ends; it returns once what it ran
// has ended. A job it was stopped in stays as it is, for the next start.
func (q *Queue) Run(ctx context.Context) {
	q.prepare(ctx)
	for ctx.Err() == nil {
		q.sweep()
		if r := q.next(ctx); r != nil {
			q.finish(r, q.process(r))
			continue
		}
		select {
		case <-ctx.Done():
		case <-q.wake:
		case <-time.After(q.d.Sweep):
		}
	}
}

// prepare ends a download an earlier instance left running, then removes what
// such runs left behind.
func (q *Queue) prepare(ctx context.Context) {
	err := ReapOrphan(ctx, q.lockPath, orphanGrace)
	var lock *os.File
	if err == nil {
		lock, err = Lock(ctx, q.lockPath)
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("weblink: download lock: %v", err)
		}
		return
	}
	defer lock.Close()
	clearGroup(lock)
	q.clearTemp()
	root, err := q.moviesRoot(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("weblink: work folders are cleaned later: %v", err)
		}
		return
	}
	q.cleanIncoming(root)
}

// next takes the job to do: one that was going into the library, else the one
// queued longest; nil when there is none.
func (q *Queue) next(ctx context.Context) *run {
	q.mu.Lock()
	defer q.mu.Unlock()
	var job *Job
	for _, j := range q.jobs {
		if j.State == StateImporting {
			job = j
			break
		}
		if j.State == StateQueued && (job == nil || j.CreatedAt.Before(job.CreatedAt)) {
			job = j
		}
	}
	if job == nil {
		return nil
	}
	r := &run{job: job, done: make(chan struct{})}
	r.ctx, r.cancel = context.WithCancel(ctx)
	q.cur = r
	return r
}

// finish lets go of the job: a cancelled one is removed, one the worker was
// stopped in stays as it is, and one that failed says why.
func (q *Queue) finish(r *run, err error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	switch {
	case r.cancelled:
		q.drop(r.job)
	case err == nil:
	case r.ctx.Err() != nil:
		q.keep()
	default:
		q.fail(r.job, err)
	}
	q.cur = nil
	r.cancel()
	close(r.done)
}

// fail records why the job failed. q.mu is held.
func (q *Queue) fail(j *Job, err error) {
	code := codeOf(err)
	log.Printf("weblink: %s: %s: %v", j.VideoID, code, err)
	// without room nothing is kept for a retry
	if code == downloader.CodeNoSpace {
		removeWork(j)
	}
	j.State, j.ErrorCode, j.ErrorReason, j.UpdatedAt = StateError, code, downloader.ReasonOf(err), q.d.Now()
	q.keep()
	q.tell()
}

// codeOf is why err stopped a job.
func codeOf(err error) downloader.Code {
	var told *downloader.Error
	switch {
	case errors.As(err, &told):
		return told.Code
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return downloader.CodeNoSpace
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return downloader.CodeNoPermission
	}
	return downloader.CodeOther
}

// process takes the job as far as it goes.
func (q *Queue) process(r *run) error {
	job := q.snapshot(r)
	if job.State != StateImporting {
		path, err := q.fetch(r)
		if err != nil || path == "" {
			return err
		}
		return q.importVideo(r, path)
	}
	// a restart cut it short
	if filepath.IsAbs(job.Root) {
		if path, ok := library.Find(job.Root, job.VideoID); ok {
			removeWork(&job)
			return q.importVideo(r, path)
		}
	}
	// the video is not in its folder: from the start, with what the work folder
	// still holds
	return q.update(r, func(j *Job) { j.State = StateQueued })
}

// fetch brings the video of a queued job into its folder in the library and
// returns it; "" when the library has the video already and the job is done. It
// holds the download lock for as long as it uses the work folder.
func (q *Queue) fetch(r *run) (string, error) {
	lock, err := Lock(r.ctx, q.lockPath)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	clearGroup(lock)

	root, err := q.moviesRoot(r.ctx)
	if err != nil {
		return "", err
	}
	q.cleanIncoming(root)
	// work begun in another movies folder stays behind
	err = q.update(r, func(j *Job) {
		if j.Root != root {
			removeWork(j)
			j.Root, j.Selector, j.Fetched = root, "", false
		}
	})
	if err != nil {
		return "", err
	}
	id := q.snapshot(r).VideoID
	work := library.WorkDir(root, id)

	item, ok, err := q.InLibrary(r.ctx, id)
	if err != nil {
		return "", err
	}
	if ok {
		removeDir(work)
		return "", q.done(r, item)
	}
	// also what an earlier try has published
	if path, ok := library.Find(root, id); ok {
		if err := q.commit(r, filepath.Base(filepath.Dir(path))); err != nil {
			return "", err
		}
		removeDir(work)
		return path, nil
	}

	info, err := q.download(r, root, lock)
	if err != nil {
		return "", err
	}
	if err := q.update(r, func(j *Job) { j.State = StateProcessing }); err != nil {
		return "", err
	}
	name := library.Name(info.Title, id)
	meta := library.Meta{
		ID: id, Title: info.Title, Channel: info.ChannelName(),
		UploadDate: info.UploadDate, Description: info.Description,
		Width: int(info.Width), Height: int(info.Height),
		ServerLang: q.d.Locale,
	}
	// also when an earlier try got this far: it may have been stopped halfway
	if err := library.Assemble(r.ctx, q.d.Tool.FFmpegCommand(), work, name, meta, q.snapshot(r).Lang); err != nil {
		return "", err
	}
	// nor may it have left during the download
	if err := q.checkDisk(root); err != nil {
		return "", err
	}
	if err := q.commit(r, name); err != nil {
		return "", err
	}
	path, err := library.Publish(work, root, name)
	if err == nil {
		q.rememberDisk(root)
	}
	return path, err
}

// download makes the work folder hold the whole video, in the quality the job
// gets now, and returns what is known about it. lock is the held download lock.
func (q *Queue) download(r *run, root string, lock *os.File) (*video.Info, error) {
	id := q.snapshot(r).VideoID
	work := library.WorkDir(root, id)
	for again := false; ; again = true {
		info, quality, err := q.look(r)
		if err != nil {
			return nil, err
		}
		switch job := q.snapshot(r); {
		case job.Selector != quality.Selector:
			// of another format, or nobody knows of which: neither published
			// nor gone on with
			if err := os.RemoveAll(work); err != nil {
				return nil, err
			}
		case job.Fetched && library.Downloaded(work):
			return info, nil
		}
		// a video nobody saw finished: the tool would take it for done
		if err := library.DropDownloaded(work); err != nil {
			return nil, err
		}
		q.clearTemp()
		// the disk may have left while the site was asked
		if err := q.checkDisk(root); err != nil {
			return nil, err
		}
		free, err := q.d.Free(root)
		if err != nil {
			return nil, err
		}
		if have := library.DirSize(work); !library.Enough(free, quality.Size, have) {
			return nil, &downloader.Error{Code: downloader.CodeNoSpace,
				Line: fmt.Sprintf("%d bytes free, the video takes %d and %d are there", free, quality.Size, have)}
		}
		// written down before the first file: what is there is of this format
		err = q.update(r, func(j *Job) {
			j.State, j.Selector, j.Fetched, j.Done, j.Fraction = StateDownloading, quality.Selector, false, 0, 0
		})
		if err != nil {
			return nil, err
		}
		if err := library.MakeWorkDir(root, id); err != nil {
			return nil, err
		}
		err = q.d.Tool.Download(r.ctx, downloader.DownloadRequest{
			ID: id, Selector: quality.Selector, Dir: work, Lock: lock,
			Started: func(pgid int) { writeGroup(lock, pgid) },
		}, q.progress(r))
		clearGroup(lock)
		if err == nil {
			return info, q.update(r, func(j *Job) { j.Fetched = true })
		}
		if again || r.ctx.Err() != nil || downloader.CodeOf(err) != downloader.CodeFormat {
			return nil, err
		}
		// what was known is out of date: ask anew
		q.d.Videos.Forget(id)
	}
}

// look asks what is offered of the job's video and picks its quality.
func (q *Queue) look(r *run) (*video.Info, video.Quality, error) {
	job := q.snapshot(r)
	info, err := q.d.Videos.Get(r.ctx, job.VideoID)
	if err != nil {
		return nil, video.Quality{}, err
	}
	quality, ok := video.Pick(video.Qualities(info), job.Height)
	if !ok {
		return nil, quality, &downloader.Error{Code: downloader.CodeFormat, Line: "no quality is offered"}
	}
	err = q.update(r, func(j *Job) {
		j.Title, j.Channel, j.DurationSec = info.Title, info.ChannelName(), int(info.Duration)
		j.Size, j.Transcode = quality.Size, quality.Transcode
	})
	return info, quality, err
}

// progress hears how the job's download goes: the video and its sound one after
// the other, each counted from nothing.
func (q *Queue) progress(r *run) func(downloader.Progress) {
	formats := map[string]downloader.Progress{}
	return func(p downloader.Progress) {
		q.mu.Lock()
		defer q.mu.Unlock()
		j := r.job
		if r.cancelled || j.State != StateDownloading {
			return
		}
		formats[p.Format] = p
		var done, total int64
		for _, f := range formats {
			done += f.Done
			total += f.Total
		}
		j.Done = max(j.Done, done)
		if size := max(j.Size, total); size > 0 {
			// all is there only once the tool has ended
			j.Fraction = max(j.Fraction, min(float64(j.Done)/float64(size), 0.99))
		}
		now := q.d.Now()
		j.UpdatedAt = now
		if now.Sub(q.saved) >= saveEvery {
			q.keep()
		}
		if now.Sub(q.told) >= tellEvery {
			q.tell()
		}
	}
}

// importVideo takes the video at path into the library; the job is done once the
// library lists it.
func (q *Queue) importVideo(r *run, path string) error {
	job := q.snapshot(r)
	owner, waits := job.OwnerID, q.d.Backoff
	for {
		res, err := q.d.Core.Import(r.ctx, []string{path}, Ref(job.VideoID), owner)
		if err == nil {
			if slices.Contains(res.Missing, path) || slices.Contains(res.Taken, path) {
				return fmt.Errorf("the library does not take %s: missing %q, taken %q", path, res.Missing, res.Taken)
			}
			if item := itemOf(res, path); item > 0 {
				return q.done(r, item)
			}
			err = errors.New("the library lists no item for the video")
		}
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		var refused *addonkit.APIError
		if owner != 0 && errors.As(err, &refused) && refused.Status == http.StatusBadRequest {
			owner = 0 // the profile that asked may be gone
			continue
		}
		if len(waits) == 0 {
			return fmt.Errorf("import: %w", err)
		}
		log.Printf("weblink: %s: import: %v; again in %s", job.VideoID, err, waits[0])
		select {
		case <-r.ctx.Done():
			return r.ctx.Err()
		case <-time.After(waits[0]):
		}
		waits = waits[1:]
	}
}

// itemOf is the library item of the file at path, or of the first file listed,
// which the library may spell its own way; 0 when there is none.
func itemOf(res addonkit.ImportResult, path string) int64 {
	if len(res.Files) == 0 {
		return 0
	}
	i := slices.IndexFunc(res.Files, func(f addonkit.ImportedFile) bool { return f.Path == path })
	return res.Files[max(i, 0)].ItemID
}

// snapshot is the job the worker is on, as it is now.
func (q *Queue) snapshot(r *run) Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	return *r.job
}

// update changes the job the worker is on and writes it down; a cancelled one is
// left as it is.
func (q *Queue) update(r *run, change func(*Job)) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if r.cancelled {
		return context.Canceled
	}
	state := r.job.State
	change(r.job)
	r.job.UpdatedAt = q.d.Now()
	if r.job.State == StateDone {
		q.trim()
	}
	q.keep()
	if r.job.State != state {
		q.tell()
	}
	return nil
}

// commit starts what puts the video into the library: from here the job cannot
// be cancelled, and a cancelled one, or a stopped worker, gets no further.
func (q *Queue) commit(r *run, folder string) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return q.update(r, func(j *Job) { j.State, j.Folder = StateImporting, folder })
}

func (q *Queue) done(r *run, item int64) error {
	return q.update(r, func(j *Job) {
		j.State, j.LibraryItemID, j.ErrorCode, j.ErrorReason, j.Fraction = StateDone, item, "", "", 1
	})
}

// cleanIncoming removes, once, the work folders no job has. The caller holds the
// download lock.
func (q *Queue) cleanIncoming(root string) {
	if q.cleaned {
		return
	}
	q.cleaned = true
	keep := map[string]bool{}
	q.mu.Lock()
	for _, j := range q.jobs {
		keep[j.VideoID] = true
	}
	q.mu.Unlock()
	library.CleanIncoming(root, keep)
}

// clearTemp removes what stopped runs of the tool left in its temp folder. The
// caller holds the download lock: no download runs.
func (q *Queue) clearTemp() {
	dir := q.d.TmpDir
	if !filepath.IsAbs(dir) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Printf("weblink: temp folder: %v", err)
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) >= tmpKept {
			removeDir(filepath.Join(dir, e.Name()))
		}
	}
}

func removeDir(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		log.Printf("weblink: %v", err)
	}
}
