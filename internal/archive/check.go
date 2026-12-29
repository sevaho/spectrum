package archive

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Report is check.json: how well a site replays offline.
type Report struct {
	CheckedAt      string   `json:"checked_at"`
	Pages          int      `json:"pages"`
	Recovered      []string `json:"recovered"`
	Missing        []string `json:"missing"`
	JSErrors       []string `json:"js_errors"`
	MissingOnFirst int      `json:"missing_on_first_pass"`
}

// misses collects replay misses per slug while a check runs.
var misses = struct {
	sync.Mutex
	bySlug map[string]map[string]bool
}{bySlug: map[string]map[string]bool{}}

func RecordMiss(slug string, target url.URL) {
	misses.Lock()
	defer misses.Unlock()
	if m, ok := misses.bySlug[slug]; ok {
		m[target.String()] = true
	}
}

// Check replays every saved page of a site offline in a browser tab, the way the board
// shows it, and records what the replay couldn't answer and which JS errors happened.
// Missing responses are fetched from the live site and added, then the pages are
// replayed again, so the report lists only what is still missing after the repair.
func Check(browser context.Context, slug string, app http.Handler) (Report, error) {
	dir := filepath.Join(DataDir, "sites", filepath.Base(slug))
	var site Site
	if err := ReadJSON(filepath.Join(dir, "meta.json"), &site); err != nil {
		return Report{}, err
	}
	idx, err := LoadIndex(slug)
	if err != nil {
		return Report{}, err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Report{}, err
	}
	srv := &http.Server{Handler: app}
	go srv.Serve(ln)
	defer srv.Close()
	origin := fmt.Sprintf("http://%s.localhost:%d", slug, ln.Addr().(*net.TCPAddr).Port)

	replayPages := func() (map[string]bool, []string, error) {
		misses.Lock()
		misses.bySlug[slug] = map[string]bool{}
		misses.Unlock()
		defer func() {
			misses.Lock()
			delete(misses.bySlug, slug)
			misses.Unlock()
		}()

		ctx, cancel := chromedp.NewContext(browser)
		defer cancel()
		var mu sync.Mutex
		jsErrors := map[string]bool{}
		chromedp.Listen(ctx, func(ev any) {
			if e, ok := ev.(*runtime.EventExceptionThrown); ok {
				msg := e.ExceptionDetails.Text
				if e.ExceptionDetails.Exception != nil {
					msg += " " + strings.SplitN(e.ExceptionDetails.Exception.Description, "\n", 2)[0]
				}
				mu.Lock()
				jsErrors[msg] = true
				mu.Unlock()
			}
		})
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(1920, 1080)); err != nil {
			return nil, nil, err
		}
		for _, p := range idx.Pages {
			u, err := url.Parse(p.URL)
			if err != nil {
				continue
			}
			pctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			if err := chromedp.Do(pctx, chromedp.Navigate(origin+u.RequestURI())); err == nil {
				chromedp.Run(pctx, chromedp.Evaluate[bool](scrollJS, chromedp.EvalAwaitPromise))
			}
			cancel()
		}

		misses.Lock()
		found := misses.bySlug[slug]
		misses.Unlock()
		var errs []string
		for msg := range jsErrors {
			errs = append(errs, msg)
		}
		sort.Strings(errs)
		return found, errs, nil
	}

	found, _, err := replayPages()
	if err != nil {
		return Report{}, err
	}
	report := Report{Pages: len(idx.Pages), MissingOnFirst: len(found)}

	var manifest map[string]Recorded
	if err := ReadJSON(filepath.Join(dir, "manifest.json"), &manifest); err != nil {
		return Report{}, err
	}
	for raw := range found {
		u, err := url.Parse(raw)
		if err != nil || IsTracker(u) {
			continue
		}
		u.Scheme = "https"
		rec, err := backfill(dir, u)
		if err != nil {
			continue
		}
		manifest[RecordKey(u)] = rec
		report.Recovered = append(report.Recovered, u.String())
	}
	if len(report.Recovered) > 0 {
		if err := writeJSON(filepath.Join(dir, "manifest.json"), manifest); err != nil {
			return Report{}, err
		}
		if err := dedupe(dir, manifest); err != nil {
			return Report{}, err
		}
	}

	// Second pass: what is still missing after the repair, and the JS errors offline.
	found, report.JSErrors, err = replayPages()
	if err != nil {
		return Report{}, err
	}
	for raw := range found {
		if u, err := url.Parse(raw); err == nil && !IsTracker(u) {
			report.Missing = append(report.Missing, raw)
		}
	}
	sort.Strings(report.Missing)
	sort.Strings(report.Recovered)
	report.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	return report, writeJSON(filepath.Join(dir, "check.json"), report)
}

func ReadJSON(file string, v any) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}
