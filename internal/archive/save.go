package archive

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
)

const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/156.0 Safari/537.36"

var (
	nonSlug  = regexp.MustCompile(`[^a-z0-9]+`)
	titleTag = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

// Scrolls through the page so lazy-loaded assets get requested (and recorded).
// Capped so infinite-scroll pages terminate.
const scrollJS = `(async () => {
	const root = document.scrollingElement || document.documentElement;
	if (!root) return true;
	const max = Math.min(root.scrollHeight, 20000);
	for (let y = 0; y < max; y += 700) {
		window.scrollTo(0, y);
		await new Promise((r) => setTimeout(r, 120));
	}
	window.scrollTo(0, 0);
	await new Promise((r) => setTimeout(r, 1200));
	return true;
})()`

// HideConsentJS is a function hiding cookie/consent banners, like the EasyList cookie
// filters: known consent platforms by selector (an adopted stylesheet, so no DOM node
// that could upset hydration), plus any small fixed/sticky element mentioning
// cookies, which catches hand-built banners. Undoes the scroll lock they set.
const HideConsentJS = `() => {
	if (!window.__spectrumConsent) {
		window.__spectrumConsent = true;
		try {
			const sheet = new CSSStyleSheet();
			sheet.replaceSync("#onetrust-consent-sdk,#onetrust-banner-sdk,#CybotCookiebotDialog,#CybotCookiebotDialogBodyUnderlay,#iubenda-cs-banner,#didomi-host,#usercentrics-root,#usercentrics-cmp-ui,.cky-consent-container,.cky-overlay,#cmplz-cookiebanner-container,.cmplz-cookiebanner,.osano-cm-window,#termly-code-snippet-support,.qc-cmp2-container,#qc-cmp2-container,#truste-consent-track,.truste_overlay,.klaro,#cookie-notice,#BorlabsCookieBox,#axeptio_overlay,#cookiescript_injected,#hs-eu-cookie-confirmation,#moove_gdpr_cookie_info_bar,.ch2,[fs-cc=banner],[fs-cc=manager],#cookie-law-info-bar,.cli-modal-backdrop,.cc-window,.cc-banner,.cc-revoke,#ccc,#cookieConsent,#cookie-consent,#cookie-banner,.cookie-banner,.cookie-consent,#gdpr-cookie-message,.fc-consent-root,#CookieReportsBanner,.cookiefirst-root,#cookiebanner,.cookies-banner{display:none!important}");
			document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
		} catch {}
	}
	const root = document.body;
	if (!root) return false;
	const words = /cookie|consent|gdpr|datenschutz/i;
	const seen = new Set();
	let hid = false;
	const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
	for (let n = walk.nextNode(); n; n = walk.nextNode()) {
		if (!words.test(n.data)) continue;
		for (let el = n.parentElement; el && el !== root; el = el.parentElement) {
			if (seen.has(el)) break;
			seen.add(el);
			const position = getComputedStyle(el).position;
			if (position !== "fixed" && position !== "sticky") continue;
			if (el.innerText.length < 3000) {
				el.style.setProperty("display", "none", "important");
				hid = true;
			}
			break;
		}
	}
	if (hid) {
		for (const el of [document.documentElement, root]) {
			if (getComputedStyle(el).overflow === "hidden") el.style.setProperty("overflow", "auto", "important");
		}
	}
	return hid;
}`

// Trackers are blocked while crawling: they add requests and time but nothing visible.
var trackers = []string{
	"googletagmanager.com", "google-analytics.com", "analytics.google.com", "doubleclick.net",
	"googleadservices.com", "googlesyndication.com", "connect.facebook.net", "facebook.com/tr",
	"hotjar.com", "hotjar.io", "clarity.ms", "posthog.com", "amplitude.com", "segment.io",
	"segment.com", "mixpanel.com", "mxpnl.com", "analytics.tiktok.com", "snap.licdn.com",
	"px.ads.linkedin.com", "bat.bing.com", "sentry.io", "sentry-cdn.com", "fullstory.com",
	"mouseflow.com", "plausible.io", "hs-analytics.net", "hs-banner.com", "heapanalytics.com",
	"quantserve.com", "scorecardresearch.com", "criteo.com", "taboola.com", "outbrain.com",
	"mc.yandex.ru", "static.ads-twitter.com", "leadinfo.net", "ads.reddit.com", "ct.pinterest.com",
}

func blockPatterns() []*network.BlockPattern {
	var patterns []*network.BlockPattern
	for _, t := range trackers {
		host, rest, _ := strings.Cut(t, "/")
		for _, h := range []string{host, "*." + host} {
			patterns = append(patterns, &network.BlockPattern{URLPattern: "*://" + h + "/" + rest + "*", Block: true})
		}
	}
	return patterns
}

func IsTracker(u *url.URL) bool {
	if strings.Contains(u.Host, "telemetry") {
		return true
	}
	for _, t := range trackers {
		host, rest, _ := strings.Cut(t, "/")
		if (u.Host == host || strings.HasSuffix(u.Host, "."+host)) && strings.HasPrefix(strings.TrimPrefix(u.Path, "/"), rest) {
			return true
		}
	}
	return false
}

var skipCrawl = regexp.MustCompile(`(?i)\.(pdf|zip|rar|7z|gz|tgz|dmg|exe|msi|apk|jpe?g|png|gif|webp|avif|svg|ico|mp4|mp3|wav|mov|avi|webm|docx?|xlsx?|pptx?|csv|ics|xml|rss|json|txt)$`)

// behaviorsJS opens what only loads on interaction, like Browsertrix behaviors: tabs,
// accordions, collapsed sections and carousels. Links and form buttons are left alone.
const behaviorsJS = `(async () => {
	const visible = (el) => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
	const targets = [...document.querySelectorAll('[role=tab]:not([aria-selected=true]), details:not([open]) > summary, button[aria-expanded=false], button[aria-label*=next i], [role=button][aria-label*=next i]')]
		.filter((el) => visible(el) && !el.closest("form, a[href]")).slice(0, 12);
	for (const el of targets) {
		try { el.click(); } catch {}
		await new Promise((r) => setTimeout(r, 250));
	}
	window.scrollTo(0, 0);
	return targets.length;
})()`

// hoverTargetsJS returns the centres of navigation items, hovered with real mouse
// events so CSS :hover mega menus and their images load too.
const hoverTargetsJS = `[...document.querySelectorAll("header a, header button, nav a, nav button, [aria-haspopup]")]
	.map((el) => el.getBoundingClientRect())
	.filter((r) => r.width > 0 && r.height > 0 && r.top >= 0 && r.bottom <= innerHeight)
	.slice(0, 25)
	.map((r) => [r.left + r.width / 2, r.top + r.height / 2])`

var sitemapLoc = regexp.MustCompile(`(?is)<loc>\s*(.*?)\s*</loc>`)

// sitemapURLs reads robots.txt and sitemap.xml (one level of sitemap indexes) so pages
// that aren't linked from the navigation are found too.
func sitemapURLs(origin *url.URL) []string {
	get := func(u string) string {
		req, err := http.NewRequest(http.MethodGet, u, nil)
		if err != nil {
			return ""
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return ""
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
		return string(body)
	}
	base := origin.Scheme + "://" + origin.Host
	sitemaps := []string{base + "/sitemap.xml"}
	for _, line := range strings.Split(get(base+"/robots.txt"), "\n") {
		if name, value, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(name), "sitemap") {
			sitemaps = append(sitemaps, strings.TrimSpace(value))
		}
	}
	var urls []string
	for i := 0; i < len(sitemaps) && i < 6; i++ {
		for _, m := range sitemapLoc.FindAllStringSubmatch(get(sitemaps[i]), 2000) {
			loc := html.UnescapeString(m[1])
			if strings.HasSuffix(strings.ToLower(loc), ".xml") {
				sitemaps = append(sitemaps, loc)
				continue
			}
			urls = append(urls, loc)
		}
	}
	return urls
}

// pathPattern groups pages like /blog/a and /blog/b, so a 40-page budget isn't spent on one blog.
func pathPattern(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	if len(segs) < 2 {
		return ""
	}
	return "/" + strings.Join(segs[:len(segs)-1], "/") + "/*"
}

// NewBrowser starts the one headless Chromium that all saves share, each in its own tab.
func NewBrowser(chromePath string, noSandbox bool) (context.Context, context.CancelFunc, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.WindowSize(1920, 1080), chromedp.UserAgent(userAgent),
		// Without site isolation cross-site iframes (YouTube, HubSpot forms, Calendly)
		// render in the page's process, so the tab's network listener records them too.
		chromedp.Flag("disable-features", "Translate,BlinkGenPropertyTrees,IsolateOrigins,site-per-process"),
		chromedp.Flag("disable-site-isolation-trials", true),
	)
	// Chrome's sandbox needs user namespaces a default container doesn't grant; there the container is the sandbox.
	if noSandbox {
		opts = append(opts, chromedp.NoSandbox)
	}
	if chromePath != "" {
		opts = append(opts, chromedp.ExecPath(chromePath))
	}
	allocCtx, cancelAlloc := chromedp.NewExecAllocator(context.Background(), opts...)
	ctx, cancel := chromedp.NewContext(allocCtx)
	stop := func() {
		cancel()
		cancelAlloc()
	}
	if err := chromedp.Do(ctx); err != nil {
		stop()
		return nil, nil, fmt.Errorf("start browser: %w", err)
	}
	return ctx, stop, nil
}

// Recorded maps "host/path?query" to the file on disk (or a redirect), like a tiny WARC index.
type Recorded struct {
	File     string `json:"file,omitempty"`
	Mime     string `json:"mime,omitempty"`
	Redirect string `json:"redirect,omitempty"`
}

// Next.js fetches the same URL as HTML and, with an "RSC: 1" header, as React Server
// Components payloads that differ per router state (an HTTP Vary on these headers).
// Each payload is stored as its own variant keyed by them, so it never replaces the page
// and a navigation only ever gets the payload recorded for the same router state.
const rscMarker = " rsc-"

var rscVary = []string{"next-router-prefetch", "next-router-segment-prefetch", "next-router-state-tree", "next-url"}

func RscVariant(header func(name string) string) string {
	h := fnv.New32a()
	for _, name := range rscVary {
		fmt.Fprintf(h, "%s=%s\n", name, header(name))
	}
	return fmt.Sprintf("%s%08x", rscMarker, h.Sum32())
}

// POST responses depend on the body (GraphQL, search, forms), so they are keyed by it.
func PostVariant(body []byte) string {
	h := fnv.New32a()
	h.Write(body)
	return fmt.Sprintf(" post-%08x", h.Sum32())
}

// Variant keys carry a suffix after a space, which never occurs in a URL.
var variantSuffix = regexp.MustCompile(` (rsc|post)-[0-9a-f]{8}$`)

func IsVariant(key string) bool {
	return variantSuffix.MatchString(key)
}

func RecordKey(u *url.URL) string {
	p := u.Path
	if p == "" {
		p = "/"
	}
	if u.RawQuery != "" {
		return u.Host + p + "?" + u.RawQuery
	}
	return u.Host + p
}

// Save crawls up to maxPages same-site pages starting at rawURL in a tab of the shared
// browser, records every response so the site replays offline, and writes the index.
func Save(browser context.Context, rawURL string, maxPages int) (site Site, err error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Site{}, fmt.Errorf("not an http(s) url: %q", rawURL)
	}

	slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(u.Host+u.Path), "-"), "-")
	// The slug becomes a hostname label (<slug>.<ReplayDomain>), which DNS caps at 63 characters.
	if len(slug) > 48 {
		h := fnv.New32a()
		h.Write([]byte(slug))
		slug = fmt.Sprintf("%s-%08x", strings.TrimRight(slug[:39], "-"), h.Sum32())
	}
	dir := filepath.Join(DataDir, "sites", slug)
	if err := os.RemoveAll(dir); err != nil {
		return Site{}, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()

	ctx, cancel := chromedp.NewContext(browser)
	defer cancel()

	type request struct {
		headers network.Headers
		method  string
		body    []byte
		hasBody bool
	}
	var (
		mu        sync.Mutex
		inflight  int
		closed    bool
		responses = map[network.RequestID]*network.Response{}
		requests  = map[network.RequestID]request{}
		missed    = map[string]*url.URL{}
		mainFrame cdp.FrameID
		lastDoc   *network.Response
		manifest  = map[string]Recorded{}
	)

	// Record every response the browser receives, scripts included, so the
	// pages can be replayed with their own JS running.
	err = chromedp.Listen(ctx, func(ev any) {
		switch e := ev.(type) {
		case *network.EventRequestWillBeSent:
			req := request{headers: e.Request.Headers, method: e.Request.Method, hasBody: e.Request.HasPostData}
			for _, entry := range e.Request.PostDataEntries {
				req.body = append(req.body, entry.Bytes...)
			}
			mu.Lock()
			requests[e.RequestID] = req
			mu.Unlock()
			if e.RedirectResponse == nil {
				return
			}
			from, err := url.Parse(e.RedirectResponse.URL)
			if err != nil {
				return
			}
			mu.Lock()
			if _, ok := manifest[RecordKey(from)]; !ok {
				manifest[RecordKey(from)] = Recorded{Redirect: e.Request.URL}
			}
			mu.Unlock()
		case *network.EventResponseReceived:
			mu.Lock()
			defer mu.Unlock()
			if e.Type == network.ResourceTypeDocument && e.FrameID == mainFrame {
				lastDoc = e.Response
			}
			if strings.HasPrefix(e.Response.URL, "http") && e.Response.Status >= 200 && e.Response.Status < 300 {
				responses[e.RequestID] = e.Response
			}
		case *network.EventLoadingFinished:
			mu.Lock()
			defer mu.Unlock()
			resp, ok := responses[e.RequestID]
			req := requests[e.RequestID]
			delete(responses, e.RequestID)
			delete(requests, e.RequestID)
			if !ok || closed {
				return
			}
			ru, err := url.Parse(resp.URL)
			if err != nil {
				return
			}
			inflight++
			go func() {
				// Large POST bodies aren't included in the event and have to be asked for.
				if req.method == http.MethodPost && req.hasBody && len(req.body) == 0 {
					if data, err := chromedp.Call(ctx, network.GetRequestPostData, network.GetRequestPostDataParams{RequestID: e.RequestID}); err == nil {
						req.body = data.PostData
					}
				}
				key := RecordKey(ru)
				switch {
				case resp.MimeType == "text/x-component":
					key += RscVariant(func(name string) string {
						for k, v := range req.headers {
							if strings.EqualFold(k, name) {
								return fmt.Sprint(v)
							}
						}
						return ""
					})
				case req.method == http.MethodPost:
					key += PostVariant(req.body)
				}
				mu.Lock()
				// Later pages get shared assets from the memory cache, which has no body to read; the first copy is already on disk.
				recorded := manifest[key].File != ""
				mu.Unlock()
				var err error
				local := localPath(ru, resp.MimeType)
				// Variants of one URL each need their own file.
				if _, variant, ok := strings.Cut(key, " "); ok {
					local = strings.TrimSuffix(local, path.Ext(local)) + "." + variant + path.Ext(local)
				}
				if !recorded {
					var body network.GetResponseBodyResult
					body, err = chromedp.Call(ctx, network.GetResponseBody, network.GetResponseBodyParams{RequestID: e.RequestID})
					var raw []byte
					if err == nil {
						raw = body.Body
					}
					// Prefetched resources come back empty without an error; treat them as missed.
					if err == nil && len(raw) == 0 && resp.Status != http.StatusNoContent {
						err = fmt.Errorf("empty body")
					}
					if err == nil && !body.Base64encoded {
						raw, err = originalBytes(raw, resp.Charset)
					}
					if err == nil {
						err = writeFile(filepath.Join(dir, local), raw)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				inflight--
				if recorded {
					return
				}
				if err != nil {
					if req.method != http.MethodPost {
						missed[key] = ru
					}
					return
				}
				manifest[key] = Recorded{File: local, Mime: resp.MimeType}
			}()
		}
	})
	if err != nil {
		return Site{}, fmt.Errorf("open tab: %w", err)
	}
	mu.Lock()
	mainFrame = cdp.FrameID(chromedp.FromContext(ctx).Target.TargetID)
	mu.Unlock()

	big := int64(512 << 20)
	perResource := int64(64 << 20)
	if _, err := chromedp.Call(ctx, network.Enable, network.EnableParams{MaxTotalBufferSize: &big, MaxResourceBufferSize: &perResource}); err != nil {
		return Site{}, fmt.Errorf("open tab: %w", err)
	}
	if _, err := chromedp.Call(ctx, network.SetBlockedURLs, network.SetBlockedURLsParams{URLPatterns: blockPatterns()}); err != nil {
		return Site{}, fmt.Errorf("block trackers: %w", err)
	}
	if err := chromedp.Do(ctx, chromedp.EmulateViewport(1920, 1080)); err != nil {
		return Site{}, fmt.Errorf("viewport: %w", err)
	}

	// Response bodies are dropped when the tab navigates, so drain before moving on.
	drain := func() {
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			n := inflight
			mu.Unlock()
			if n == 0 {
				return
			}
		}
	}

	var pages []Page
	visit := func(target string, first bool) (*network.Response, PageInfo, error) {
		pctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		defer drain()
		// chromedp.RunResponse loses the response when a navigation redirects within
		// one loader (/pricing -> /pricing/index.html), so track the main frame's documents ourselves.
		mu.Lock()
		lastDoc = nil
		mu.Unlock()
		if err := chromedp.Do(pctx, chromedp.Navigate(target)); err != nil {
			return nil, PageInfo{}, err
		}
		mu.Lock()
		nav := lastDoc
		mu.Unlock()
		if nav == nil {
			return nil, PageInfo{}, fmt.Errorf("no document response")
		}
		if _, err := chromedp.Run(pctx, chromedp.Evaluate[bool](scrollJS, chromedp.EvalAwaitPromise)); err != nil {
			slog.Warn("scroll failed, lazy assets below the fold may be missing", "url", target, "err", err)
		}
		chromedp.Run(pctx, chromedp.Evaluate[bool]("("+HideConsentJS+")()"))
		info, err := chromedp.Run(pctx, chromedp.Evaluate[PageInfo](pageInfoJS))
		if err != nil {
			return nav, PageInfo{}, fmt.Errorf("read page: %w", err)
		}
		if strings.HasPrefix(nav.MimeType, "text/html") {
			shot := fmt.Sprintf("pages/%03d.webp", len(pages))
			if err := fullPageShot(pctx, filepath.Join(dir, shot), info.Height); err != nil {
				slog.Warn("full-page screenshot failed", "url", target, "err", err)
			} else {
				info.Screenshot = shot
			}
		}
		if first {
			hover(pctx)
		}
		if _, err := chromedp.Run(pctx, chromedp.Evaluate[int](behaviorsJS, chromedp.EvalAwaitPromise)); err != nil {
			slog.Warn("interactions failed", "url", target, "err", err)
		}
		return nav, info, nil
	}

	// The navigation response is the document after server redirects; location.href
	// can't be used because SPAs rewrite it client-side (e.g. / -> /en).
	nav, home, err := visit(rawURL, true)
	if err != nil {
		return Site{}, fmt.Errorf("render %s: %w", rawURL, err)
	}
	final, err := url.Parse(nav.URL)
	if err != nil {
		return Site{}, err
	}
	home.URL = nav.URL
	pages = append(pages, home.Page())

	// The behaviors may have navigated away; screenshots are of the homepage as it loads.
	chromedp.Do(ctx, chromedp.Navigate(nav.URL))
	chromedp.Run(ctx, chromedp.Evaluate[bool]("("+HideConsentJS+")()"))
	time.Sleep(time.Second)
	drain()
	png, err := chromedp.Run(ctx, chromedp.CaptureScreenshot())
	if err != nil {
		return Site{}, fmt.Errorf("screenshot: %w", err)
	}
	quality := int64(70)
	thumb, err := chromedp.Call(ctx, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format: page.CaptureScreenshotFormatWebp, Quality: &quality,
		Clip: &page.Viewport{Width: 1920, Height: 1080, Scale: 0.25},
	})
	if err != nil {
		return Site{}, fmt.Errorf("thumbnail: %w", err)
	}

	// Other languages of the same pages (hreflang alternates, e.g. /fr/...) would eat the
	// budget with copies; skip their path prefixes.
	homeLang := firstSegment(final.Path)
	otherLangs := map[string]bool{}
	for _, alt := range home.Alternates {
		if a, err := url.Parse(alt); err == nil && SameSite(a.Host, final.Host) {
			if seg := firstSegment(a.Path); seg != homeLang && seg != "" {
				otherLangs[seg] = true
			}
		}
	}

	// Breadth-first over same-site links so the pages closest to the homepage (the
	// navigation) come first, then the sitemap; at most 4 pages per path pattern.
	seen := map[string]bool{}
	perPattern := map[string]int{}
	norm := func(raw string) (string, bool) {
		l, err := url.Parse(raw)
		if err != nil || (l.Scheme != "http" && l.Scheme != "https") || !SameSite(l.Host, final.Host) || skipCrawl.MatchString(l.Path) || otherLangs[firstSegment(l.Path)] {
			return "", false
		}
		l.Fragment = ""
		return l.String(), true
	}
	var queue []string
	enqueue := func(links []string) {
		for _, raw := range links {
			l, ok := norm(raw)
			if !ok || seen[l] {
				continue
			}
			seen[l] = true
			parsed, _ := url.Parse(l)
			if p := pathPattern(parsed.Path); p != "" {
				if perPattern[p] >= 4 {
					continue
				}
				perPattern[p]++
			}
			queue = append(queue, l)
		}
	}
	for _, raw := range []string{rawURL, nav.URL} {
		if l, ok := norm(raw); ok {
			seen[l] = true
		}
	}
	enqueue(home.Links)
	enqueue(sitemapURLs(final))
	indexed := map[string]bool{strings.TrimSuffix(nav.URL, "/"): true}

	for len(queue) > 0 && len(pages) < maxPages {
		target := queue[0]
		queue = queue[1:]
		nav, info, err := visit(target, false)
		if err != nil {
			slog.Warn("page skipped", "slug", slug, "url", target, "err", err)
			continue
		}
		if l, ok := norm(nav.URL); ok {
			seen[l] = true
		}
		// Redirects (/nl-be/ -> /nl-be) land on pages already indexed; error pages aren't content.
		pageURL := strings.TrimSuffix(nav.URL, "/")
		if strings.HasPrefix(nav.MimeType, "text/html") && nav.Status < 400 && !indexed[pageURL] {
			indexed[pageURL] = true
			info.URL = nav.URL
			pages = append(pages, info.Page())
			enqueue(info.Links)
		}
	}

	mu.Lock()
	closed = true
	mu.Unlock()
	drain()

	// Bodies that finished loading while the tab moved on are gone from DevTools;
	// fetch those directly so the recording is still complete.
	mu.Lock()
	defer mu.Unlock()
	failed := 0
	for key, ru := range missed {
		if manifest[key].File != "" || IsVariant(key) {
			continue
		}
		rec, err := backfill(dir, ru)
		if err != nil {
			failed++
			continue
		}
		manifest[key] = rec
	}
	if failed > 0 {
		slog.Warn("responses could not be saved, pages may miss some assets", "slug", slug, "count", failed)
	}

	doc, ok := manifest[RecordKey(final)]
	if !ok || doc.File == "" {
		return Site{}, fmt.Errorf("main document %s was not recorded", nav.URL)
	}

	title := home.Title
	if title == "" {
		title = u.Host
	}
	site = Site{Slug: slug, URL: rawURL, Title: title, Host: final.Host, Path: final.RequestURI(), Entry: doc.File, Pages: len(pages), Tech: home.Tech, SavedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := writeJSON(filepath.Join(dir, "manifest.json"), manifest); err != nil {
		return Site{}, err
	}
	if err := writeIndex(dir, site, home.Tokens, pages); err != nil {
		return Site{}, err
	}
	for name, data := range map[string][]byte{"screenshot.png": png, "thumb.webp": thumb.Data} {
		if err := writeFile(filepath.Join(dir, name), data); err != nil {
			return Site{}, err
		}
	}
	if err := dedupe(dir, manifest); err != nil {
		return Site{}, fmt.Errorf("dedupe: %w", err)
	}
	return site, writeJSON(filepath.Join(dir, "meta.json"), site)
}

func firstSegment(p string) string {
	seg, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	return seg
}

// hover moves a real mouse over the navigation so :hover menus open and load their assets.
func hover(ctx context.Context) {
	points, err := chromedp.Run(ctx, chromedp.Evaluate[[][2]float64](hoverTargetsJS))
	if err != nil {
		return
	}
	for _, p := range points {
		chromedp.Call(ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved, X: p[0], Y: p[1]})
		time.Sleep(200 * time.Millisecond)
	}
	chromedp.Call(ctx, input.DispatchMouseEvent, input.DispatchMouseEventParams{Type: input.DispatchMouseEventTypeMouseMoved, X: 0, Y: 0})
}

// fullPageShot stores a half-scale WebP of the whole page (capped at 12000px tall).
func fullPageShot(ctx context.Context, file string, height float64) error {
	quality := int64(50)
	beyond := true
	shot, err := chromedp.Call(ctx, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format: page.CaptureScreenshotFormatWebp, Quality: &quality, CaptureBeyondViewport: &beyond,
		Clip: &page.Viewport{Width: 1920, Height: min(max(height, 1080), 12000), Scale: 0.5},
	})
	if err != nil {
		return err
	}
	return writeFile(file, shot.Data)
}

func writeJSON(file string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(file, data)
}

// SameSite treats www.example.com and example.com as one site; sites link to both.
func SameSite(a, b string) bool {
	return strings.TrimPrefix(a, "www.") == strings.TrimPrefix(b, "www.")
}

func backfill(dir string, u *url.URL) (Recorded, error) {
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return Recorded{}, err
	}
	req.Header.Set("User-Agent", userAgent)
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Recorded{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return Recorded{}, fmt.Errorf("%s: %s", u, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 50<<20))
	if err != nil {
		return Recorded{}, err
	}
	mimeType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	local := localPath(u, mimeType)
	return Recorded{File: local, Mime: mimeType}, writeFile(filepath.Join(dir, local), body)
}

// originalBytes undoes DevTools' text decoding: text bodies come back decoded with the
// charset Chrome picked, so re-encode with that charset to get the bytes the server sent.
// Without a declared charset Chrome reports none but decodes as windows-1252; UTF-8
// content then arrives double-encoded ("EÃ©n"), which also breaks length-prefixed
// formats like RSC. Encoding back to windows-1252 recovers it, and only counts when
// the result is valid UTF-8, so correctly decoded text is left alone.
func originalBytes(text []byte, charset string) ([]byte, error) {
	if charset == "" {
		// Runes up to U+00FF are Latin-1 bytes; windows-1252 adds a few (€, —, “) for 0x80-0x9F.
		raw := make([]byte, 0, len(text))
		for _, r := range string(text) {
			b, ok := byte(r), r <= 0xFF
			if !ok {
				b, ok = charmap.Windows1252.EncodeRune(r)
			}
			if !ok {
				return text, nil
			}
			raw = append(raw, b)
		}
		if utf8.Valid(raw) && !bytes.Equal(raw, text) {
			return raw, nil
		}
		return text, nil
	}
	enc, err := htmlindex.Get(charset)
	if err != nil {
		return text, nil
	}
	if name, _ := htmlindex.Name(enc); name == "utf-8" {
		return text, nil
	}
	return enc.NewEncoder().Bytes(text)
}

// localPath maps a URL to <host>/<path>; queries get hashed into the name and a
// missing extension is derived from the mime type so the files are readable on disk.
func localPath(u *url.URL, mimeType string) string {
	p := path.Clean("/" + u.Path)
	if strings.HasSuffix(u.Path, "/") || p == "/" {
		p = path.Join(p, "index")
	}
	ext := path.Ext(p)
	base := strings.TrimSuffix(p, ext)
	if u.RawQuery != "" {
		h := fnv.New32a()
		h.Write([]byte(u.RawQuery))
		base += fmt.Sprintf("-%08x", h.Sum32())
	}
	if exts, _ := mime.ExtensionsByType(mimeType); ext == "" || (len(exts) > 0 && !strings.Contains(strings.Join(exts, " "), ext)) {
		ext = ""
		if len(exts) > 0 {
			ext = exts[0]
		}
		if mimeType == "text/html" {
			ext = ".html"
		}
	}
	// Without an extension a file like "/blog" would collide with the directory of "/blog/post".
	switch {
	case mimeType == "text/x-component":
		ext = ".rsc"
	case ext == "":
		ext = ".data"
	}
	return u.Host + base + ext
}

// writeFile replaces p with a new file. Removing first matters: p may be a hard link
// into the shared blob store, and writing through it would change other sites' copies.
func writeFile(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}
