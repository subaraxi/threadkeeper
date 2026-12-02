# Threadkeep

A fast, lightweight local app for calmly browsing, filtering, and saving imageboard threads offline — **no terminal, no coding, and no browser extensions needed**.

Everything runs locally on your own computer (`http://127.0.0.1:8787/home`).

---

## Download & Run (No Coding Needed)

Download the latest ready-to-run file for your system from the **[Releases page](https://github.com/subaraxi/threadkeeper/releases/latest)**.

### Windows
1. Download **`threadkeep-windows-amd64.zip`** from [Releases](https://github.com/subaraxi/threadkeeper/releases/latest).
2. Right-click the zip file and choose **Extract All...**.
3. Open the extracted folder and double-click **`threadkeep.exe`**.
4. Your browser opens automatically to **`http://127.0.0.1:8787/home`**.

> **Windows SmartScreen note:** Because Threadkeep is a free, unsigned open-source app, Windows may show *"Windows protected your PC"* on the first launch. Click **More info** → **Run anyway**.

**To stop Threadkeep:** Open **Settings** inside Threadkeep and click **Stop threadkeep** (or close the small Threadkeep window).

### Linux
1. Download **`threadkeep-linux-amd64.tar.gz`** from [Releases](https://github.com/subaraxi/threadkeeper/releases/latest) and extract it.
2. **Run directly:** double-click **`threadkeep`** (or run `./threadkeep` in the extracted folder) — your browser opens automatically to **`http://127.0.0.1:8787/home`**.
3. **Optional — add Threadkeep to your Applications menu (no `sudo` needed):**
   ```sh
   ./install-desktop.sh
   ```
   After that, launch **Threadkeep** from your normal app menu like any desktop app. To remove it later (keeping your saved files), run `./uninstall.sh`.

### macOS
1. Download **`threadkeep-macos-arm64.tar.gz`** (Apple Silicon M1/M2/M3/M4) or **`threadkeep-macos-amd64.tar.gz`** (Intel) from [Releases](https://github.com/subaraxi/threadkeeper/releases/latest).
2. Extract it and run `./threadkeep` — your browser opens automatically.

---

## What You Can Do (All Inside the Browser)

- **Add any board or site (`/home`)**: Type any board name (`an`, `mu`, `p`, `lit`, `diy`, ...) or paste any compatible imageboard URL (`https://lainchan.org/tech/`), or pick a one-click **Starter Pack**.
- **Paste URL / Quick Open bar**: Open any board or thread — or archive a thread offline — right from the top bar.
- **Offline "Highlights Only" (`/thread`)**: Trim long threads down to the OP, most-replied posts, and most substantive posts with one click (100% offline, no external APIs).
- **Topic Radar (`/radar`)**: Save keywords and see every matching live thread across all your boards in one grid, while still honoring your blocklist.
- **Offline Time Capsule (`Keep offline`)**: Save a complete thread as a standalone offline folder (`index.html` + local `media/` files + clickable reply links) that opens in any browser forever with no internet.
- **Saved Gallery & Lightbox (`/saved`)**: Filter saved files by **Images / Videos / Threads / Capsules** or folder, search titles and post notes, and view media full-screen with keyboard arrows (`←`, `→`, `Esc`).
- **Settings (`/settings`)**: Pick your save folder, switch **Dark / Light** theme, toggle live auto-refresh, toggle video autoplay, set a gentle **Calm reading pace** break reminder, or stop the app cleanly.

---

## Build from Source (Developers)

Requires Go 1.22+ (standard library only, zero external packages).

```sh
make build
./threadkeep
```

Run hygiene audit, `go vet`, formatting check, and uncached tests:

```sh
make test
```

Cross-compile binaries for Linux, Windows, and macOS into `dist/`:

```sh
make release
```

### Optional Environment Variables (Servers / Advanced Setups)

| Variable | Default | Purpose |
|---|---|---|
| `CONTENT_BROWSE_LISTEN` | `127.0.0.1:8787` (falls back to random port) | Fixed listen address (e.g. `127.0.0.1:8090`). Disables auto-open browser and `/quit`. |
| `CONTENT_NO_OPEN` | unset | Set to `1` to skip auto-opening the browser on startup. |
| `CONTENT_BOARDS` | user `boards.json` (or `g,adv,wg`) | Comma-separated board slugs overriding `/home`. |
| `CONTENT_SAVE_ROOT` | user `settings.json` (or `~/.local/share/threadkeep`) | Override save folder for threads, capsules, and downloads. |
| `CONTENT_REQUIRE_MOUNT` | unset | Set to `1` to refuse writes when `CONTENT_SAVE_ROOT` is not a mounted filesystem (external drives or encrypted volumes). |

## License

MIT License — see [LICENSE](LICENSE).
