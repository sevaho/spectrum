package archive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PageInfo is what pageInfoJS reads from a rendered page.
type PageInfo struct {
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Lang        string    `json:"lang"`
	Headings    []Heading `json:"headings"`
	Markdown    string    `json:"markdown"`
	Links       []string  `json:"links"`
	Alternates  []string  `json:"alternates"`
	Height      float64   `json:"height"`
	Tech        []string  `json:"tech"`
	Tokens      Tokens    `json:"tokens"`
	Screenshot  string    `json:"screenshot"`
}

type Heading struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

// Tokens are the design tokens actually in use, read from computed styles.
type Tokens struct {
	Colors      []string          `json:"colors"`
	Backgrounds []string          `json:"backgrounds"`
	Fonts       []string          `json:"fonts"`
	FontSizes   []string          `json:"font_sizes"`
	Radii       []string          `json:"radii"`
	CSSVars     map[string]string `json:"css_vars"`
}

// Page is one page in index.json.
type Page struct {
	URL         string    `json:"url"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Headings    []Heading `json:"headings,omitempty"`
	Screenshot  string    `json:"screenshot,omitempty"`
	Markdown    string    `json:"markdown"`
}

func (p PageInfo) Page() Page {
	return Page{URL: p.URL, Title: p.Title, Description: p.Description, Headings: p.Headings, Screenshot: p.Screenshot, Markdown: p.Markdown}
}

// Index is index.json: everything an LLM or agent needs about a site without reading its bundles.
type Index struct {
	Site   Site   `json:"site"`
	Tokens Tokens `json:"tokens"`
	Pages  []Page `json:"pages"`
}

// pageInfoJS turns the rendered page into markdown (headings, paragraphs, list items and
// leaf text; navigation, header and footer skipped as boilerplate) and reads the tech
// stack and the design tokens in use.
const pageInfoJS = `(() => {
	const clean = (t) => (t || "").replace(/\s+/g, " ").trim();
	const md = [];
	const skip = "script,style,noscript,template,svg,canvas,iframe,nav,header,footer,[aria-hidden=true]";
	const walk = (el) => {
		for (const c of el.children) {
			if (c.matches(skip)) continue;
			const cs = getComputedStyle(c);
			if (cs.display === "none" || cs.visibility === "hidden") continue;
			const tag = c.tagName;
			if (/^H[1-6]$/.test(tag)) { const t = clean(c.innerText); if (t) md.push("#".repeat(+tag[1]) + " " + t); continue; }
			if (tag === "P" || tag === "BLOCKQUOTE") { const t = clean(c.innerText); if (t) md.push(t); continue; }
			if (tag === "LI") { const t = clean(c.innerText); if (t) md.push("- " + t); continue; }
			if (c.children.length === 0) { const t = clean(c.innerText); if (t.length > 1) md.push(t); continue; }
			walk(c);
		}
	};
	if (document.body) walk(document.body);
	const markdown = md.filter((line, i) => line !== md[i - 1]).join("\n\n").slice(0, 60000);

	const has = (s) => { try { return !!document.querySelector(s); } catch { return false; } };
	const src = document.documentElement.outerHTML.slice(0, 400000);
	const tech = new Set();
	if (window.__NEXT_DATA__ || self.__next_f || has('script[src*="/_next/"]')) tech.add("Next.js");
	if (window.__NUXT__ || has("#__NUXT_DATA__") || has('script[src*="/_nuxt/"]')) tech.add("Nuxt");
	if (has("[data-framer-hydrate-v2],[data-framer-name]") || src.includes("framerusercontent.com")) tech.add("Framer");
	if (has("html[data-wf-site]")) tech.add("Webflow");
	if (src.includes("/wp-content/") || src.includes("/wp-includes/")) tech.add("WordPress");
	if (window.Shopify) tech.add("Shopify");
	if (src.includes("static.wixstatic.com")) tech.add("Wix");
	if (src.includes("squarespace")) tech.add("Squarespace");
	if (has("#___gatsby")) tech.add("Gatsby");
	if (has("astro-island") || src.includes("astro-")) tech.add("Astro");
	if (src.includes("__sveltekit")) tech.add("SvelteKit");
	if (has("[ng-version]")) tech.add("Angular");
	if (window.__VUE__ || has("[data-v-app]")) tech.add("Vue");
	if (has("[data-reactroot]") || [...document.querySelectorAll("body *")].slice(0, 200).some((e) => Object.keys(e).some((k) => k.startsWith("__react")))) tech.add("React");
	if (has('[class*="md:"],[class*="lg:"]')) tech.add("Tailwind CSS");
	if (window.jQuery) tech.add("jQuery");
	if (window.gsap) tech.add("GSAP");
	if (window.lottie || has("lottie-player,dotlottie-player")) tech.add("Lottie");
	if (window.THREE) tech.add("Three.js");
	const generator = document.querySelector("meta[name=generator]")?.content;
	if (generator) tech.add(clean(generator));

	const hex = (c) => {
		const m = c.match(/^rgba?\((\d+),\s*(\d+),\s*(\d+)(?:,\s*([\d.]+))?\)$/);
		if (!m || m[4] === "0") return null;
		return "#" + [m[1], m[2], m[3]].map((n) => (+n).toString(16).padStart(2, "0")).join("") + (m[4] && m[4] !== "1" ? " " + m[4] : "");
	};
	const counts = { colors: {}, backgrounds: {}, fonts: {}, font_sizes: {}, radii: {} };
	const bump = (map, key) => { if (key) map[key] = (map[key] || 0) + 1; };
	for (const el of [...document.querySelectorAll("body *")].slice(0, 5000)) {
		const cs = getComputedStyle(el);
		if (cs.display === "none") continue;
		if (el.childNodes.length && [...el.childNodes].some((n) => n.nodeType === 3 && n.data.trim())) {
			bump(counts.colors, hex(cs.color));
			bump(counts.fonts, cs.fontFamily.split(",")[0].replace(/["']/g, "").trim());
			bump(counts.font_sizes, cs.fontSize);
		}
		bump(counts.backgrounds, hex(cs.backgroundColor));
		if (cs.borderRadius !== "0px") bump(counts.radii, parseFloat(cs.borderRadius) >= 999 ? "pill" : cs.borderRadius);
	}
	const top = (map, n) => Object.entries(map).sort((a, b) => b[1] - a[1]).slice(0, n).map(([k]) => k);
	const rootStyle = getComputedStyle(document.documentElement);
	const cssVars = {};
	for (let i = 0; i < rootStyle.length && Object.keys(cssVars).length < 150; i++) {
		const name = rootStyle[i];
		if (name.startsWith("--")) cssVars[name] = rootStyle.getPropertyValue(name).trim().slice(0, 200);
	}

	return {
		url: location.href,
		title: clean(document.title),
		description: clean(document.querySelector('meta[name=description],meta[property="og:description"]')?.content),
		lang: document.documentElement.lang || "",
		headings: [...document.querySelectorAll("h1,h2,h3")].map((h) => ({ level: +h.tagName[1], text: clean(h.innerText) })).filter((h) => h.text).slice(0, 80),
		markdown,
		links: [...document.querySelectorAll("a[href]")].map((a) => a.href),
		alternates: [...document.querySelectorAll("link[rel=alternate][hreflang]")].filter((l) => l.hreflang !== "x-default").map((l) => l.href),
		height: (document.scrollingElement || document.documentElement).scrollHeight,
		tech: [...tech],
		tokens: {
			colors: top(counts.colors, 12), backgrounds: top(counts.backgrounds, 12), fonts: top(counts.fonts, 6),
			font_sizes: top(counts.font_sizes, 12), radii: top(counts.radii, 8), css_vars: cssVars,
		},
	};
})()`

// writeIndex writes index.json for tools and site.md, a single document an LLM can read.
func writeIndex(dir string, site Site, tokens Tokens, pages []Page) error {
	if err := writeJSON(filepath.Join(dir, "index.json"), Index{Site: site, Tokens: tokens, Pages: pages}); err != nil {
		return err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", site.Title)
	fmt.Fprintf(&b, "- URL: %s\n- Saved: %s (%d pages)\n", site.URL, site.SavedAt, len(pages))
	if len(site.Tech) > 0 {
		fmt.Fprintf(&b, "- Tech: %s\n", strings.Join(site.Tech, ", "))
	}
	fmt.Fprintf(&b, "\n## Design tokens\n\n")
	for _, row := range []struct {
		name   string
		values []string
	}{
		{"Text colors", tokens.Colors}, {"Backgrounds", tokens.Backgrounds}, {"Fonts", tokens.Fonts},
		{"Font sizes", tokens.FontSizes}, {"Border radii", tokens.Radii},
	} {
		if len(row.values) > 0 {
			fmt.Fprintf(&b, "- %s: %s\n", row.name, strings.Join(row.values, ", "))
		}
	}
	if len(tokens.CSSVars) > 0 {
		fmt.Fprintf(&b, "- CSS variables: %d (see index.json)\n", len(tokens.CSSVars))
	}
	for _, p := range pages {
		fmt.Fprintf(&b, "\n---\n\n## Page: %s\n\n%s\n", p.Title, p.URL)
		if p.Screenshot != "" {
			fmt.Fprintf(&b, "\nScreenshot: %s\n", p.Screenshot)
		}
		fmt.Fprintf(&b, "\n%s\n", p.Markdown)
	}
	return writeFile(filepath.Join(dir, "site.md"), []byte(b.String()))
}

// LoadIndex reads a site's index.json; sites saved before indexing have none.
func LoadIndex(slug string) (Index, error) {
	var idx Index
	raw, err := os.ReadFile(filepath.Join(DataDir, "sites", filepath.Base(slug), "index.json"))
	if err != nil {
		return idx, err
	}
	return idx, json.Unmarshal(raw, &idx)
}
