# 001 Files as storage

## Context

Spectrum stores saved websites, the board and the jobs to save new ones. It runs as one
container on one machine, and both the replay server and agents/LLMs read the saved sites.

## Decision

Everything lives as plain files on one volume (`DATA_DIR`, `/data` in the container):

- `sites/<slug>/`: the recorded responses as `<host>/<path>` files, `manifest.json` (URL → file,
  like a WARC index), `meta.json`, `index.json` + `site.md` for agents, `check.json`, screenshots.
- `blobs/`: every recorded file hard-linked by SHA-256, so libraries and fonts shared between
  sites are stored once. Hard links need one filesystem, hence one volume.
- `board.json`: the Excalidraw scene, written atomically (write, then rename).

Save jobs started from the board are kept in memory.

## Why not a database

The replay serves recorded bytes straight from disk, and agents read `site.md` and the
screenshots by path. A database would only hold blobs that are files already. The board is
one JSON document. A job interrupted by a restart is simply submitted again.

## Consequences

- Backup is copying `data/`. `--warc <slug>` exports a site to the standard archive format.
- Search scans every `index.json` per query; fine for hundreds of sites, SQLite FTS if it gets slow.
- One writer for the board: two tabs editing at once means the last save wins.
