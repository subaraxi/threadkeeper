# Threadkeep

Read, filter and save imageboard threads on your own computer. Saved threads keep working without internet.

Free, with public source code. No account, no tracking, nothing to configure.

## Install

Paste one line and press Enter. It downloads the newest version, checks that the file is genuine, and opens Threadkeep in your browser. No administrator password needed.

**Windows:** open the Start menu, type `PowerShell` and open it.

```powershell
irm https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.ps1 | iex
```

**macOS and Linux:** open Terminal (on a Mac, press Cmd+Space and type `Terminal`).

```sh
curl -fsSL https://raw.githubusercontent.com/subaraxi/threadkeeper/main/scripts/install.sh | sh
```

Next time, open Threadkeep from the Start menu (Windows) or your app menu (Linux). On macOS, paste `~/.local/bin/threadkeep` in Terminal.

## Using it

Threadkeep opens in your browser at `http://127.0.0.1:8787/home`. It runs only on your computer.

- **Add boards:** type a board (`an`, `mu`, `p`, `g`, ...) or paste a board or thread link on the home page.
- **Long threads:** use **Highlights only** to see the best posts.
- **Radar:** `/radar` watches for your keywords across boards and respects your blocklist.
- **Keep offline:** saves a full thread, with its pictures, so it works without internet.
- **Saved:** `/saved` shows everything you kept. Use `←`, `→` and `Esc` to look through pictures. Drag a box over pictures to select them, then copy them to your Pictures folder with one button.
- **Stop it:** click **Stop threadkeep** on the Settings page.

## Updating

Threadkeep checks once a day whether a newer version exists and, if so, shows a notice on its home page. It never installs anything by itself. To update, run the install line again. You can switch the check off in Settings.

To hear about new versions on GitHub instead, click **Watch → Custom → Releases** on this page, or follow `https://github.com/subaraxi/threadkeeper/releases.atom` in a feed reader.

## Uninstall

Paste the line for your system. Your saved threads and settings are kept.

**Windows** (PowerShell):

```powershell
Remove-Item -Recurse "$env:LOCALAPPDATA\Programs\Threadkeep", "$([Environment]::GetFolderPath('Programs'))\Threadkeep.lnk"
```

**macOS:**

```sh
rm ~/.local/bin/threadkeep
```

**Linux:**

```sh
rm -f ~/.local/bin/threadkeep ~/.local/share/applications/threadkeep.desktop ~/.local/share/icons/hicolor/scalable/apps/threadkeep.svg
```

## Is it safe?

- It runs only on your computer (`127.0.0.1`) and can't be reached from your network.
- It connects only to the boards you open, and once a day to GitHub to check for a new version.
- It sends no analytics or tracking data.
- It uses no third-party code: only Go's standard library.
- Every release is built on GitHub's servers from this public code, and the install line checks the download against the release's checksums. To check it yourself, see [VERIFY.md](VERIFY.md).
- You can read what the install line runs before you use it: [install.ps1](scripts/install.ps1) (Windows) and [install.sh](scripts/install.sh) (macOS, Linux).

Found a security problem? Please report it privately: see [SECURITY.md](SECURITY.md).

## Not supported

4chan's NSFW boards (`/b/`, `/r9k/`, `/pol/`, `/bant/`, `/soc/`, `/s4s/`, `/s/`, `/hc/`, `/hm/`, `/h/`, `/e/`, `/u/`, `/d/`, `/y/`, `/t/`, `/hr/`, `/gif/`, `/aco/`) are not supported, and neither are boards with the same names on any other site. They can't be added, opened, saved, or have their pictures loaded.

## For developers

**Build from source:** needs Go 1.22 or newer. Run `make build`, then `./threadkeep`.

**Scripts, CI and AI assistants:** please build from source instead of downloading a release, so the download numbers show people.

**Why an app and not a browser extension?** Extensions can't manage real folders on your computer or build offline copies of threads, and they need store permissions that can read your other tabs. Threadkeep is one small program that reads the boards' JSON API and shows a clean page in whichever browser you already use.

## License

MITNC-1.0 (MIT + No Claude). See [LICENSE](LICENSE).
