# threadkeep

A lightweight, zero-dependency Go desktop/local-web app for calmly browsing, filtering, and archiving imageboard threads offline.

No terminal needed for daily use: launch `threadkeep` (or double-click `threadkeep.exe` on Windows) and your browser opens automatically to a clean local dashboard.

## Features

- **Add any board or site URL (`/home`)**: Add any board slug (`an`, `mu`, `p`, `lit`, `diy`, ...) or paste any compatible imageboard URL (`https://lainchan.org/tech/`), or start from one-click **Starter Packs**.
- **Paste URL / Quick Open bar**: Jump directly to any board/thread or save a thread offline in one click.
- **Offline "Highlights Only" mode (`/thread`)**: Filter long threads down to the OP, most-replied posts, and highest-centrality posts using built-in offline reply-tree + TextRank scoring (zero external APIs).
- **Topic Radar (`/radar`)**: Watch favorite keywords across all your active boards in one unified catalog grid while respecting your blocklist.
- **Offline Time Capsule (`Keep offline`)**: Save any thread as a complete self-contained offline folder (`index.html` + relative `media/` files + clickable reply tree) that opens forever in any browser with no internet.
- **Saved Gallery with Lightbox & Filters (`/saved`)**: Browse saved images, videos, threads, and offline capsules with type chips, folder pills, live search, and a full-screen keyboard lightbox (`←`, `→`, `Esc`).
- **In-browser Settings (`/settings`)**: Configure save folder, Dark/Light theme, live auto-refresh, video autoplay, and an optional **Calm reading pace** break reminder.
- **CLI power tools**: `threadkeep archive`, `threadkeep review`, `threadkeep stats`, and `threadkeep cluster` (offline TF-IDF + TextRank transcript clustering).

## Quick Start

Double-click the binary for your OS, or run:

```sh
./threadkeep
```

Your browser opens to `http://127.0.0.1:<port>/home`. Press `Ctrl+C` (or close the window) to stop.

## Build & Release

Requires Go 1.22+ (standard library only, no external dependencies).

```sh
make build
```

Run leak audit, `go vet`, formatting check, and full uncached tests:

```sh
make test
```

Build cross-platform single-file binaries (`dist/` for Linux, Windows, and macOS):

```sh
make release
```

## Optional Environment Variables

Everything above works from the browser UI. For headless servers or managed setups, environment variables take precedence:

| Variable | Default | Purpose |
|---|---|---|
| `CONTENT_BROWSE_LISTEN` | `127.0.0.1:0` | Fixed listen address (e.g. `127.0.0.1:8090`). Disables auto-opening a browser. |
| `CONTENT_NO_OPEN` | unset | Set to `1` to skip auto-opening the browser on startup. |
| `CONTENT_BOARDS` | user `boards.json` (or `g,adv,wg`) | Comma-separated board slugs overriding the `/home` board list. |
| `CONTENT_SAVE_ROOT` | user `settings.json` (or `~/.local/share/threadkeep`) | Directory where saved threads, capsules, images, and logs are stored. |
| `CONTENT_REQUIRE_MOUNT` | unset | Set to `1` to refuse writes when `CONTENT_SAVE_ROOT` is not a mounted filesystem (useful for external drives or encrypted volumes). |
