package archive

import (
	"compress/gzip"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// ExportWARC writes a site as WARC/1.1 (one gzip member per record), the standard web
// archive format that ReplayWeb.page, pywb and the Wayback Machine tools read. Original
// headers aren't stored, so each response gets a minimal status line and Content-Type.
func ExportWARC(slug string, out io.Writer) error {
	dir := filepath.Join(DataDir, "sites", filepath.Base(slug))
	var site Site
	var manifest map[string]Recorded
	for file, v := range map[string]any{"meta.json": &site, "manifest.json": &manifest} {
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, v); err != nil {
			return err
		}
	}

	record := func(headers [][2]string, block []byte) error {
		gz := gzip.NewWriter(out)
		fmt.Fprintf(gz, "WARC/1.1\r\n")
		for _, h := range headers {
			fmt.Fprintf(gz, "%s: %s\r\n", h[0], h[1])
		}
		fmt.Fprintf(gz, "WARC-Record-ID: <urn:uuid:%s>\r\nWARC-Date: %s\r\nContent-Length: %d\r\n\r\n", uuid(), site.SavedAt, len(block))
		gz.Write(block)
		fmt.Fprintf(gz, "\r\n\r\n")
		return gz.Close()
	}

	info := fmt.Appendf(nil, "software: spectrum\r\nformat: WARC File Format 1.1\r\nisPartOf: %s\r\n", site.URL)
	if err := record([][2]string{{"WARC-Type", "warcinfo"}, {"Content-Type", "application/warc-fields"}}, info); err != nil {
		return err
	}

	keys := make([]string, 0, len(manifest))
	for key := range manifest {
		// Variants (RSC router states, POST bodies) can't be told apart by URL in a WARC.
		if !IsVariant(key) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		rec := manifest[key]
		var block []byte
		if rec.Redirect != "" {
			block = fmt.Appendf(nil, "HTTP/1.1 302 Found\r\nLocation: %s\r\nContent-Length: 0\r\n\r\n", rec.Redirect)
		} else {
			body, err := os.ReadFile(filepath.Join(dir, rec.File))
			if err != nil {
				return err
			}
			block = fmt.Appendf(nil, "HTTP/1.1 200 OK\r\nContent-Type: %s\r\nContent-Length: %d\r\n\r\n", rec.Mime, len(body))
			block = append(block, body...)
		}
		headers := [][2]string{{"WARC-Type", "response"}, {"WARC-Target-URI", "https://" + key}, {"Content-Type", "application/http;msgtype=response"}}
		if err := record(headers, block); err != nil {
			return err
		}
	}
	return nil
}

func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
