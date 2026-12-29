# Spectrum

Save websites fully offline, lay them out on an Excalidraw canvas and compare them side by side
in a grid. Saved sites include an `index.json` + `site.md` summary (stack, design tokens, pages)
so LLMs and agents can read them.

Stack: Go, htmx, Excalidraw, headless Chromium (chromedp). Storage is plain files, see
[adrs/001_files_as_storage.md](adrs/001_files_as_storage.md).

## Usage

```sh
nix-shell                                   # go, air, ko, chromium
make run                                    # serve with live reload on :8080
make save URLS="https://a.com https://b.com" # save sites from the CLI
make gc                                     # remove blobs no site uses
make test
```

Container: `make image && make compose` (data is mounted from `./data`).

## Configuration

Environment variables (see `internal/config/config.go`):

| Variable            | Default | Description                              |
| ------------------- | ------- | ---------------------------------------- |
| `DATA_DIR`          | `data`  | Where sites, board and blobs are stored  |
| `REPLAY_DOMAIN`     | `localhost` | Sites replay on `<slug>.<REPLAY_DOMAIN>`; needs wildcard DNS and TLS when hosted |
| `REPLAY_SCHEME`     | `http`  | `https` when served behind TLS           |
| `CHROME_PATH`       |         | Chromium binary; empty searches `PATH`   |
| `CHROME_NO_SANDBOX` | `false` | Disable Chrome sandbox (containers)      |
| `SAVE_PAGES`        | `40`    | Pages crawled per site saved from board  |
| `SAVE_PARALLEL`     | `2`     | Sites saved at once from the board       |
| `LOG_LEVEL`         | `info`  | debug, info, warn, error                 |
