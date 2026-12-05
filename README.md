# Threadkeep

A small local app for reading, filtering, and saving imageboard threads offline.

## Install

Download the latest file from [Releases](https://github.com/subaraxi/threadkeeper/releases/latest).

**Windows:** unzip `threadkeep-windows-amd64.zip` and double-click `threadkeep.exe`. Your browser opens to `http://127.0.0.1:8787/home`. If Windows SmartScreen appears on first run (unsigned open-source app), click *More info* then *Run anyway*.

Or install with [Scoop](https://scoop.sh), which checks the download's hash and keeps it updated:

```
scoop bucket add threadkeep https://github.com/subaraxi/threadkeeper
scoop install threadkeep/threadkeep
```

**Linux:** extract `threadkeep-linux-amd64.tar.gz` and run `./threadkeep`. Run `./install-desktop.sh` if you want a Threadkeep icon in your app menu (no `sudo` needed; `./uninstall.sh` removes it).

**macOS:** download the `arm64` archive for Apple Silicon (M1 and later) or `amd64` for Intel, double-click it to extract, then open Terminal in the new `threadkeep-macos-…` folder and run `./threadkeep`. Your browser opens to `http://127.0.0.1:8787/home`.

The first time, macOS blocks it because the app isn't signed by Apple. To allow it once (it's open source, so you can check the code):

1. When the warning appears, click **Done** (or **Cancel**).
2. Open **System Settings → Privacy & Security**, scroll down to the message about `threadkeep`, and click **Open Anyway**.
3. Run `./threadkeep` again and click **Open Anyway** when asked.

Or, from the same folder in Terminal, clear the download flag and run it: `xattr -d com.apple.quarantine threadkeep && ./threadkeep`.

To close the app anytime, click **Stop threadkeep** on the Settings page.

## Verify your download

Every release is built by [this workflow](.github/workflows/release.yml) on GitHub's servers, straight from the public source, never on a personal computer. Two ways to check that the file you have is that build:

- **Checksum:** compare your file against `SHA256SUMS.txt` from the same release (`sha256sum <file>` on Linux, `shasum -a 256 <file>` on macOS, `Get-FileHash <file>` in PowerShell).
- **Build attestation** (from v1.1.3): with the [GitHub CLI](https://cli.github.com), run `gh attestation verify <file> --repo subaraxi/threadkeeper`. It confirms, with a signature GitHub issues, which commit and workflow produced the file. Works on the downloaded archive or the program inside it.

## What it does

Add any board (`an`, `mu`, `p`, `g`, ...) or paste a compatible board/thread URL directly from `/home`. Long threads have an offline **Highlights only** toggle, `/radar` watches your keywords across boards while respecting your blocklist, and **Keep offline** saves a full thread (HTML + local media) that works without internet. Saved files live in `/saved` with filters and a keyboard lightbox (`←`, `→`, `Esc`).

4chan's NSFW boards (`/b/`, `/r9k/`, `/pol/`, `/bant/`, `/soc/`, `/s4s/`, `/s/`, `/hc/`, `/hm/`, `/h/`, `/e/`, `/u/`, `/d/`, `/y/`, `/t/`, `/hr/`, `/gif/`, `/aco/`) are not supported, and neither are boards with the same names on any other site: they can't be added, opened, archived, or have their media loaded.

## Why an app instead of a browser extension?

Browser extensions cannot manage real local folders, build self-contained offline thread archives, or work across every browser without store permissions that can read your other tabs. Threadkeep is one small local program that reads the JSON API directly and serves a clean local page in whichever browser you already use.

## Build from source

Requires Go 1.22+ (standard library only): run `make build` then `./threadkeep`.

## License

MIT — see [LICENSE](LICENSE).
