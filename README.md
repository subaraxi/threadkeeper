# Threadkeep

Read, filter and save imageboard threads on your own computer. Saved threads keep working without internet.

Free and open source. No account, no tracking, nothing to configure.

## Install

Pick your system. Each has a one-line command (fastest) and a normal download.

### Windows

**One command.** Open the Start menu, type `PowerShell`, open it, then paste this and press Enter:

```powershell
irm https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.ps1 | iex
```

Threadkeep is added to your Start menu and opens in your browser.

**Or download it.**

1. Download [threadkeep-windows-amd64.zip](https://github.com/subaraxi/threadkeeper/releases/latest/download/threadkeep-windows-amd64.zip).
2. Right-click the file and choose **Extract All**.
3. Open the new folder and double-click `threadkeep.exe`.

If Windows says "Windows protected your PC", click **More info**, then **Run anyway**. This appears for apps that are not paid-signed. It only appears the first time.

**Or with [Scoop](https://scoop.sh):**

```powershell
scoop bucket add threadkeep https://github.com/subaraxi/threadkeeper
```

```powershell
scoop install threadkeep/threadkeep
```

### macOS

**One command (recommended on Mac, because it avoids the security warning).** Open **Terminal** (press Cmd+Space, type `Terminal`), then paste this and press Enter:

```sh
curl -fsSL https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.sh | sh
```

Threadkeep opens in your browser. To open it again later, paste `~/.local/bin/threadkeep` in Terminal.

**Or download it.** First check your Mac: Apple menu → **About This Mac**. If it says **Chip: Apple M…**, you need Apple Silicon. If it says **Processor: Intel**, you need Intel.

1. Download the [Apple Silicon version](https://github.com/subaraxi/threadkeeper/releases/latest/download/threadkeep-macos-arm64.tar.gz) or the [Intel version](https://github.com/subaraxi/threadkeeper/releases/latest/download/threadkeep-macos-amd64.tar.gz).
2. Double-click the file to extract it.
3. Open the new `threadkeep-macos-…` folder and double-click `threadkeep`.

The first time, macOS blocks it because it isn't signed by Apple. To allow it once:

1. When the warning appears, click **Done** (or **Cancel**).
2. Open **System Settings → Privacy & Security**, scroll down to the message about `threadkeep`, and click **Open Anyway**.
3. Open `threadkeep` again and click **Open Anyway** when asked.

### Linux

**One command.** Open a terminal, paste this and press Enter:

```sh
curl -fsSL https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.sh | sh
```

Threadkeep is added to your app menu and opens in your browser. No `sudo` needed.

**Or download it.**

1. Download [threadkeep-linux-amd64.tar.gz](https://github.com/subaraxi/threadkeeper/releases/latest/download/threadkeep-linux-amd64.tar.gz) and extract it.
2. In the new folder, run `./threadkeep`.
3. Optional: run `./install-desktop.sh` to add Threadkeep to your app menu.

## Using it

Threadkeep opens in your browser at `http://127.0.0.1:8787/home`. It runs only on your computer.

- **Add boards:** type a board (`an`, `mu`, `p`, `g`, ...) or paste a board or thread link on the home page.
- **Long threads:** use **Highlights only** to see the best posts.
- **Radar:** `/radar` watches for your keywords across boards and respects your blocklist.
- **Keep offline:** saves a full thread, with its pictures, so it works without internet.
- **Saved:** `/saved` shows everything you kept. Use `←`, `→` and `Esc` to look through pictures.
- **Stop it:** click **Stop threadkeep** on the Settings page.

## Updating

- **In the app:** once a day Threadkeep asks GitHub if there is a newer version. If there is, the home page shows a notice with a link. It never downloads or installs anything by itself. You can switch this off in Settings.
- **Installed with a one-line command?** Run the same command again.
- **Installed with Scoop?** Run `scoop update threadkeep`.
- **Get an email:** on this page, click **Watch → Custom → Releases**.
- **Feed reader:** subscribe to `https://github.com/subaraxi/threadkeeper/releases.atom`.

## Uninstall

Your saved threads and settings are kept. Delete them yourself if you want them gone.

- **Windows (one-command install):** paste in PowerShell:

  ```powershell
  Remove-Item -Recurse "$env:LOCALAPPDATA\Programs\Threadkeep", "$([Environment]::GetFolderPath('Programs'))\Threadkeep.lnk"
  ```

- **Windows (Scoop):** `scoop uninstall threadkeep`
- **macOS (one-command install):** `rm ~/.local/bin/threadkeep`
- **Linux (one-command install or `install-desktop.sh`):**

  ```sh
  rm -f ~/.local/bin/threadkeep ~/.local/share/applications/threadkeep.desktop ~/.local/share/icons/hicolor/scalable/apps/threadkeep.svg
  ```

- **Downloaded only:** delete the folder.

## Is it safe?

- It runs only on your computer (`127.0.0.1`) and can't be reached from your network.
- It connects only to the boards you open, and once a day to GitHub to check for a new version.
- It sends no analytics or tracking data.
- It uses no third-party code: only Go's standard library.
- Every release is built on GitHub's servers from this public code. You can check your download: see [VERIFY.md](VERIFY.md). The install commands check it for you.
- Want to read the install commands first? They are [install.ps1](scripts/install.ps1) and [install.sh](scripts/install.sh).

Found a security problem? Please report it privately: see [SECURITY.md](SECURITY.md).

## Not supported

4chan's NSFW boards (`/b/`, `/r9k/`, `/pol/`, `/bant/`, `/soc/`, `/s4s/`, `/s/`, `/hc/`, `/hm/`, `/h/`, `/e/`, `/u/`, `/d/`, `/y/`, `/t/`, `/hr/`, `/gif/`, `/aco/`) are not supported, and neither are boards with the same names on any other site. They can't be added, opened, saved, or have their pictures loaded.

## For developers

**Build from source:** needs Go 1.22 or newer. Run `make build`, then `./threadkeep`.

**Why an app and not a browser extension?** Extensions can't manage real folders on your computer or build offline copies of threads, and they need store permissions that can read your other tabs. Threadkeep is one small program that reads the boards' JSON API and shows a clean page in whichever browser you already use.

## License

MIT. See [LICENSE](LICENSE).
