# Security

## Reporting a problem

Please report security problems privately, not in a public issue: open the repository's **Security and quality** tab and click **Report a vulnerability**. Only the maintainer can see the report.

That includes:

- a way for a web page or a board's content to make Threadkeep do something it shouldn't (read or write files outside its folders, reach other sites, run anything);
- the verify scripts printing **DIFFERENT** for a release (see [Verify your download](README.md#verify-your-download)), or a release file not matching its `SHA256SUMS.txt`;
- anything in a release that wasn't built by the [release workflow](.github/workflows/release.yml).

You'll get a reply within a week. Once a fix is released, the report is published with credit to you, unless you'd rather stay anonymous.

## Supported versions

Only the [latest release](https://github.com/subaraxi/threadkeeper/releases/latest) gets fixes.

## What Threadkeep does and doesn't do

- It listens only on your own computer (`127.0.0.1`), never on your network.
- It connects only to the boards you open and their image servers, plus, once a day, `api.github.com` to check whether a newer version exists. That check downloads nothing and can be switched off in Settings ("Check for new versions").
- It sends no analytics or tracking data anywhere.
- It has no third-party dependencies: only the Go standard library.
