package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/spf13/pflag"

	"github.com/sevaho/spectrum/internal/app"
	"github.com/sevaho/spectrum/internal/archive"
	"github.com/sevaho/spectrum/internal/config"
	"github.com/sevaho/spectrum/internal/jobs"
)

func main() {
	cfg := config.New()
	var logLevel slog.Level
	logLevel.UnmarshalText([]byte(cfg.LOG_LEVEL))
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: logLevel,
	})))
	archive.DataDir = cfg.DATA_DIR
	archive.ReplayDomain = cfg.REPLAY_DOMAIN
	archive.ReplayScheme = cfg.REPLAY_SCHEME

	// parse arguments (flags)
	var (
		serve    = pflag.Bool("serve", false, "Serve the board.")
		port     = pflag.IntP("port", "p", 8080, "Which port to run on.")
		save     = pflag.Bool("save", false, "Save the websites given as arguments.")
		pages    = pflag.Int("pages", 40, "Max pages to crawl per site.")
		parallel = pflag.Int("parallel", 4, "Sites saved at once, as tabs of one browser.")
		verify   = pflag.Bool("verify", true, "After saving, replay each site offline, repair what's missing and write check.json.")
		check    = pflag.Bool("check", false, "Replay the saved sites given as arguments (slugs) offline and repair them.")
		warc     = pflag.String("warc", "", "Write the saved site with this slug as WARC to stdout.")
		gc       = pflag.Bool("gc", false, "Remove stored files no site uses any more.")
	)
	pflag.Parse()

	if *serve {
		app.Run(context.Background(), *port, jobs.New(cfg))
	} else if *save {
		Save(cfg, pflag.Args(), *pages, *parallel, *verify)
	} else if *check {
		Check(cfg, pflag.Args())
	} else if *warc != "" {
		if err := archive.ExportWARC(*warc, os.Stdout); err != nil {
			slog.Error("WARC export failed", "err", err)
			os.Exit(1)
		}
	} else if *gc {
		removed, freed, err := archive.GC()
		if err != nil {
			slog.Error("GC failed", "err", err)
			os.Exit(1)
		}
		fmt.Printf("removed %d unused blobs, freed %.1f MB\n", removed, float64(freed)/1e6)
	} else {
		slog.Warn("No flags given, exiting!")
		pflag.PrintDefaults()
	}
}

func Save(cfg *config.Config, urls []string, pages, parallel int, verify bool) {
	browser, stop, err := archive.NewBrowser(cfg.CHROME_PATH, cfg.CHROME_NO_SANDBOX)
	if err != nil {
		slog.Error("Browser failed to start", "err", err)
		os.Exit(1)
	}
	defer stop()
	replay := app.NewApp(jobs.New(cfg))

	queue := make(chan string)
	var failed atomic.Bool
	var wg sync.WaitGroup
	for range max(parallel, 1) {
		wg.Go(func() {
			for u := range queue {
				site, err := archive.Save(browser, u, pages)
				if err != nil {
					slog.Error("Save failed", "url", u, "err", err)
					failed.Store(true)
					continue
				}
				summary := ""
				if verify {
					report, err := archive.Check(browser, site.Slug, replay)
					if err != nil {
						slog.Error("Check failed", "slug", site.Slug, "err", err)
					} else {
						summary = fmt.Sprintf(", check: %d repaired, %d missing, %d js errors", len(report.Recovered), len(report.Missing), len(report.JSErrors))
					}
				}
				fmt.Printf("saved %s (%d pages%s) -> %s\n", u, site.Pages, summary, filepath.Join(archive.DataDir, "sites", site.Slug))
			}
		})
	}
	for _, u := range urls {
		queue <- u
	}
	close(queue)
	wg.Wait()
	if failed.Load() {
		stop()
		os.Exit(1)
	}
}

func Check(cfg *config.Config, slugs []string) {
	browser, stop, err := archive.NewBrowser(cfg.CHROME_PATH, cfg.CHROME_NO_SANDBOX)
	if err != nil {
		slog.Error("Browser failed to start", "err", err)
		os.Exit(1)
	}
	defer stop()
	replay := app.NewApp(jobs.New(cfg))

	for _, slug := range slugs {
		report, err := archive.Check(browser, slug, replay)
		if err != nil {
			slog.Error("Check failed", "slug", slug, "err", err)
			continue
		}
		fmt.Printf("%s: %d pages, %d repaired, %d missing, %d js errors\n", slug, report.Pages, len(report.Recovered), len(report.Missing), len(report.JSErrors))
		for _, m := range report.Missing {
			fmt.Println("  missing:", m)
		}
	}
}
