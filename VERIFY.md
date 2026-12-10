# Check that your download is genuine

Every Threadkeep release is built by [this workflow](.github/workflows/release.yml) on GitHub's servers, straight from the public source code, never on a personal computer. You can check that the file you downloaded is exactly that build, in three ways, from quickest to most thorough.

The one-line install commands in the [README](README.md#install) already do the first check for you.

## 1. Checksum

Each release has a file called `SHA256SUMS.txt`. It lists a fingerprint (SHA-256) for every download. Make the fingerprint of your file and compare it with the list:

- Windows (PowerShell): `Get-FileHash threadkeep-windows-amd64.zip`
- macOS: `shasum -a 256 threadkeep-macos-arm64.tar.gz`
- Linux: `sha256sum threadkeep-linux-amd64.tar.gz`

The two must be the same. Capital or small letters don't matter.

## 2. Build attestation (from v1.1.3)

GitHub signs a record of which commit and which workflow produced each file. With the [GitHub CLI](https://cli.github.com) installed, run:

```
gh attestation verify <file> --repo subaraxi/threadkeeper
```

It works on the downloaded archive or on the program inside it.

## 3. Rebuild it yourself

[`scripts/verify.sh`](scripts/verify.sh) (macOS, Linux) and [`scripts/verify.bat`](scripts/verify.bat) (Windows) download a release and its source code, build the source the same way the release was built, and print **MATCH** if your build is byte-for-byte identical to the released program.

They work in a temporary folder that they delete afterwards, and install nothing. Download one and run it:

```
sh verify.sh
```

```
verify.bat
```

Add a version, such as `sh verify.sh v1.1.4`, to check an older release. Releases before v1.1.3 also need `git`.

The same scripts run on GitHub's Windows, macOS and Linux machines after every release ([results](https://github.com/subaraxi/threadkeeper/actions/workflows/verify.yml)).

If a check fails, please report it as described in [SECURITY.md](SECURITY.md).
