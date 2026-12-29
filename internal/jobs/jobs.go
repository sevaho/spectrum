package jobs

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	"github.com/sevaho/spectrum/internal/archive"
	"github.com/sevaho/spectrum/internal/config"
)

// Job is a save started from the board.
type Job struct {
	ID     int    `json:"id"`
	URL    string `json:"url"`
	Status string `json:"status"` // queued, saving, checking, done, failed
	Slug   string `json:"slug,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Queue saves sites in the background, as tabs of one browser that lives as long as the server.
// ponytail: jobs live in memory; one interrupted by a restart is simply submitted again.
type Queue struct {
	// App replays saved sites for the offline check; set once the app's routes exist.
	App http.Handler

	cfg     *config.Config
	slots   chan struct{}
	mu      sync.Mutex
	list    []*Job
	browser context.Context
}

func New(cfg *config.Config) *Queue {
	return &Queue{cfg: cfg, slots: make(chan struct{}, max(cfg.SAVE_PARALLEL, 1))}
}

func (q *Queue) Submit(url string) Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	job := &Job{ID: len(q.list) + 1, URL: url, Status: "queued"}
	q.list = append(q.list, job)

	go func() {
		q.slots <- struct{}{}
		defer func() { <-q.slots }()
		update := func(f func()) {
			q.mu.Lock()
			defer q.mu.Unlock()
			f()
		}

		q.mu.Lock()
		// Started on first use and restarted if it crashed.
		if q.browser == nil || q.browser.Err() != nil {
			browser, _, err := archive.NewBrowser(q.cfg.CHROME_PATH, q.cfg.CHROME_NO_SANDBOX)
			if err != nil {
				job.Status, job.Error = "failed", err.Error()
				q.mu.Unlock()
				return
			}
			q.browser = browser
		}
		browser := q.browser
		job.Status = "saving"
		q.mu.Unlock()

		site, err := archive.Save(browser, job.URL, q.cfg.SAVE_PAGES)
		if err != nil {
			slog.Error("Save failed", "url", job.URL, "err", err)
			update(func() { job.Status, job.Error = "failed", err.Error() })
			return
		}
		update(func() { job.Status, job.Slug = "checking", site.Slug })
		if _, err := archive.Check(browser, site.Slug, q.App); err != nil {
			slog.Error("Check failed", "slug", site.Slug, "err", err)
		}
		update(func() { job.Status = "done" })
		slog.Info("Site saved", "url", job.URL, "slug", site.Slug, "pages", site.Pages)
	}()

	return *job
}

// List returns the latest 50 jobs.
func (q *Queue) List() []Job {
	q.mu.Lock()
	defer q.mu.Unlock()
	jobs := []Job{}
	for _, job := range q.list[max(len(q.list)-50, 0):] {
		jobs = append(jobs, *job)
	}
	return jobs
}
