package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sevaho/spectrum/internal/archive"
)

var headTag = regexp.MustCompile(`(?i)<head[^>]*>`)

// Every request from a replayed page, also to other hosts, goes through this
// service worker and is answered from the recording under /__h/<host>/<path>.
const replayWorker = `
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
self.addEventListener("fetch", (e) => {
	const u = new URL(e.request.url);
	if (u.origin === location.origin) return;
	const local = location.origin + "/__h/" + u.host + u.pathname + u.search;
	if (e.request.method === "GET" || e.request.method === "HEAD") return e.respondWith(fetch(local));
	e.respondWith(e.request.arrayBuffer().then((body) => fetch(local, { method: e.request.method, body })));
});
`

// Injected first in <head>. Hides cookie banners (archive.HideConsentJS). Same-site link clicks become full page loads: pages were
// recorded that way, while a framework's client-side navigation (Next.js, Nuxt, Framer)
// needs data fetches the crawl never made and gets stuck on a miss. Absolute links to
// the original site stay inside the archive the same way. It also installs the worker,
// reloading once it controls the page; without the worker (e.g. blocked in a
// third-party iframe) the page still loads, only absolute URLs to other hosts then go to
// the live web. It removes itself so frameworks don't see it while hydrating.
const replayBootstrap = `<script>(() => {
	document.currentScript.remove();
	const hosts = __HOSTS__;
	const hideConsent = __HIDE_CONSENT__;
	hideConsent();
	for (const ms of [500, 1500, 3000, 6000]) setTimeout(hideConsent, ms);
	const bare = (h) => h.replace(/^www\./, "");
	// Cross-site iframes (YouTube, forms, maps) navigate to another origin, which the worker
	// can't intercept; point recorded ones at their archive origin under this site.
	const frameHosts = __FRAME_HOSTS__;
	const domain = __DOMAIN__;
	const archive = location.hostname.slice(0, -domain.length - 1).split(".").pop() + "." + domain;
	const frameURL = (src) => {
		try {
			const u = new URL(src, location.href);
			// Sandboxes on random subdomains (<uuid>.mdnplay.dev) differ per load; borrow a recorded sibling.
			const parent = (h) => h.split(".").slice(-2).join(".");
			const host = frameHosts.includes(u.host) ? u.host : frameHosts.find((h) => parent(h) === parent(u.host) && h.split(".").length === u.host.split(".").length);
			const label = (host || "").replaceAll(".", "--");
			if (host && label.length <= 63) return location.protocol + "//" + label + "." + archive + (location.port ? ":" + location.port : "") + u.pathname + u.search + u.hash;
		} catch {}
		return src;
	};
	// Like pywb's wombat: patch the DOM APIs so iframes are caught however they're made,
	// including inside web components' shadow roots.
	const srcProp = Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype, "src");
	Object.defineProperty(HTMLIFrameElement.prototype, "src", { ...srcProp, set(v) { srcProp.set.call(this, frameURL(v)); } });
	const setAttribute = Element.prototype.setAttribute;
	Element.prototype.setAttribute = function (name, value) {
		return setAttribute.call(this, name, this instanceof HTMLIFrameElement && name.toLowerCase() === "src" ? frameURL(value) : value);
	};
	const reframe = (f) => {
		const src = f.getAttribute("src");
		if (src && frameURL(src) !== src) setAttribute.call(f, "src", frameURL(src));
	};
	const observer = new MutationObserver((records) => {
		for (const r of records) {
			if (r.type === "attributes") reframe(r.target);
			for (const n of r.addedNodes) {
				if (n.tagName === "IFRAME") reframe(n);
				else if (n.querySelectorAll) n.querySelectorAll("iframe").forEach(reframe);
			}
		}
	});
	const watch = { subtree: true, childList: true, attributes: true, attributeFilter: ["src"] };
	observer.observe(document, watch);
	const attachShadow = Element.prototype.attachShadow;
	Element.prototype.attachShadow = function (init) {
		const root = attachShadow.call(this, init);
		observer.observe(root, watch);
		return root;
	};
	addEventListener("click", (e) => {
		const a = e.target.closest && e.target.closest("a[href]");
		if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || a.hasAttribute("download")) return;
		if (a.host !== location.host && !hosts.includes(bare(a.host))) return;
		if (a.hash && a.pathname === location.pathname && a.search === location.search) return;
		e.preventDefault();
		e.stopImmediatePropagation();
		location.href = a.pathname + a.search + a.hash;
	}, true);
	const sw = navigator.serviceWorker;
	if (!sw || sw.controller) return;
	sw.register("/__spectrum_sw.js").then(() => sw.ready).then(() => {
		try { if (sessionStorage.getItem("spectrum-sw")) return; sessionStorage.setItem("spectrum-sw", "1"); } catch { return; }
		location.reload();
	}).catch(() => {});
})()</script>`

const notSavedPage = `<!doctype html><meta charset="utf-8"><title>Not saved</title>
<body style="font:16px system-ui;display:grid;place-items:center;height:100vh;margin:0;background:#f6f6f6;color:#333">
<div style="text-align:center"><p>This page wasn't saved offline.</p><p><a href="javascript:history.back()">← Back</a> · <a href="%s">Home</a></p></div>`

// lookup finds the recording for target. Like wayback "fuzzy matching" it tolerates
// differing query strings (cache busters, RSC ids) and trailing slashes; page
// navigations only accept HTML so a framework data payload never renders as a page.
func lookup(manifest map[string]archive.Recorded, target url.URL, wantHTML bool) (archive.Recorded, bool) {
	fits := func(key string, rec archive.Recorded) bool {
		if archive.IsVariant(key) {
			return false
		}
		return !wantHTML || rec.Redirect != "" || strings.HasPrefix(rec.Mime, "text/html")
	}
	if key := archive.RecordKey(&target); fits(key, manifest[key]) && manifest[key] != (archive.Recorded{}) {
		return manifest[key], true
	}
	paths := []string{target.Path, strings.TrimSuffix(target.Path, "/"), target.Path + "/"}
	for _, p := range paths {
		bare := url.URL{Host: target.Host, Path: p}
		if key := archive.RecordKey(&bare); manifest[key] != (archive.Recorded{}) && fits(key, manifest[key]) {
			return manifest[key], true
		}
	}
	for _, p := range paths {
		bare := url.URL{Host: target.Host, Path: p}
		prefix := archive.RecordKey(&bare) + "?"
		for key, rec := range manifest {
			if strings.HasPrefix(key, prefix) && fits(key, rec) {
				return rec, true
			}
		}
	}
	return archive.Recorded{}, false
}

// HandleReplay answers requests on a site's own origin (<slug>.<ReplayDomain>), and on the origin
// of each recorded cross-site iframe host below it (www--youtube--com.<slug>.<ReplayDomain>), from
// the recording, so the site's JS can use root-relative URLs as if it were live. Recorded
// bytes are served untouched (rewriting breaks length-prefixed payloads like Next.js RSC);
// only HTML gets the bootstrap.
func HandleReplay() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := strings.Cut(r.Host, ":")
		domain := "localhost"
		if strings.HasSuffix(host, "."+archive.ReplayDomain) {
			domain = archive.ReplayDomain
		}
		sub := strings.TrimSuffix(host, "."+domain)
		frame, slug, isFrame := strings.Cut(sub, ".")
		if !isFrame {
			slug, frame = sub, ""
		}
		frameHost := strings.ReplaceAll(frame, "--", ".")

		if r.URL.Path == "/__spectrum_sw.js" {
			w.Header().Set("Content-Type", "text/javascript")
			w.Write([]byte(replayWorker))
			return
		}

		dir := filepath.Join(archive.DataDir, "sites", filepath.Base(slug))
		var site archive.Site
		var manifest map[string]archive.Recorded
		for file, v := range map[string]any{"meta.json": &site, "manifest.json": &manifest} {
			raw, err := os.ReadFile(filepath.Join(dir, file))
			if err != nil {
				http.NotFound(w, r)
				return
			}
			if err := json.Unmarshal(raw, v); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}

		target := url.URL{Host: site.Host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
		if frameHost != "" {
			target.Host = frameHost
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, "/__h/"); ok {
			target.Host, target.Path, _ = strings.Cut(rest, "/")
			target.Path = "/" + target.Path
		}
		dest := r.Header.Get("Sec-Fetch-Dest")
		navigation := dest == "document" || dest == "iframe"
		rec, ok := archive.Recorded{}, false
		switch {
		// Only the payload recorded for the same URL and router state is right.
		case r.Header.Get("RSC") == "1":
			rec, ok = manifest[archive.RecordKey(&target)+archive.RscVariant(r.Header.Get)]
		// POST responses are keyed by body; any recorded POST to the URL beats a 404.
		case r.Method == http.MethodPost:
			body, _ := io.ReadAll(io.LimitReader(r.Body, 10<<20))
			if rec, ok = manifest[archive.RecordKey(&target)+archive.PostVariant(body)]; !ok {
				prefix := archive.RecordKey(&target) + " post-"
				for key, candidate := range manifest {
					if strings.HasPrefix(key, prefix) {
						rec, ok = candidate, true
						break
					}
				}
			}
		}
		if !ok {
			// An RSC request answered with HTML makes Next.js fall back to a full page load, which replays fine.
			rec, ok = lookup(manifest, target, navigation)
		}
		if !ok && target.Host == site.Host {
			// Pages linked as www.example.com are recorded under that host.
			alt := target
			alt.Host = "www." + site.Host
			if bare, isWWW := strings.CutPrefix(site.Host, "www."); isWWW {
				alt.Host = bare
			}
			rec, ok = lookup(manifest, alt, navigation)
		}
		if !ok && archive.IsTracker(&target) {
			// Trackers were blocked while crawling; answer quietly so pages don't retry or log.
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !ok {
			slog.Debug("Not recorded", "slug", slug, "url", target.String())
			archive.RecordMiss(slug, target)
			if navigation {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprintf(w, notSavedPage, site.Path)
				return
			}
			http.NotFound(w, r)
			return
		}

		if rec.Redirect != "" {
			to, err := url.Parse(rec.Redirect)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			local := to.RequestURI()
			if !archive.SameSite(to.Host, site.Host) {
				local = "/__h/" + to.Host + local
			}
			http.Redirect(w, r, local, http.StatusFound)
			return
		}

		body, err := os.ReadFile(filepath.Join(dir, rec.File))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if strings.HasPrefix(rec.Mime, "text/html") {
			hosts := []string{strings.TrimPrefix(site.Host, "www.")}
			if orig, err := url.Parse(site.URL); err == nil {
				hosts = append(hosts, strings.TrimPrefix(orig.Host, "www."))
			}
			if frameHost != "" {
				hosts = []string{strings.TrimPrefix(frameHost, "www.")}
			}
			frameHosts := map[string]bool{}
			for key, rec := range manifest {
				if host, _, _ := strings.Cut(key, "/"); strings.HasPrefix(rec.Mime, "text/html") && !archive.SameSite(host, site.Host) {
					frameHosts[host] = true
				}
			}
			hostsJSON, _ := json.Marshal(hosts)
			framesJSON, _ := json.Marshal(slices.Sorted(maps.Keys(frameHosts)))
			bootstrap := []byte(strings.NewReplacer("__HOSTS__", string(hostsJSON), "__FRAME_HOSTS__", string(framesJSON), "__HIDE_CONSENT__", archive.HideConsentJS, "__DOMAIN__", strconv.Quote(domain)).Replace(replayBootstrap))
			if loc := headTag.FindIndex(body); loc != nil {
				body = slices.Concat(body[:loc[1]], bootstrap, body[loc[1]:])
			} else {
				body = append(bootstrap, body...)
			}
		}
		// Recorded responses are cross-origin from the page's point of view (fonts, CORS fetches).
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", rec.Mime)
		w.Write(body)
	}
}
