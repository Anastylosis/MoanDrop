# MoanDrop

[![CI](https://github.com/Anastylosis/MoanDrop/actions/workflows/ci.yml/badge.svg)](https://github.com/Anastylosis/MoanDrop/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/Anastylosis/MoanDrop/branch/master/graph/badge.svg)](https://codecov.io/gh/Anastylosis/MoanDrop)
[![Release](https://img.shields.io/github/v/release/Anastylosis/MoanDrop)](https://github.com/Anastylosis/MoanDrop/releases/latest)
[![License](https://img.shields.io/github/license/Anastylosis/MoanDrop)](LICENSE)

Subtitles for your videos, found by what the file *is* instead of what it's
called. MoanDrop fingerprints a video the same way [Stash](https://stashapp.cc)
does, asks the [moansubs](https://moansubs.org) database, and writes the
subtitle beside the video as `<stem>.<lang>.srt` — the sidecar convention
Plex, Jellyfin, Kodi and VLC all pick up with no extra step.

You do **not** need Stash, an account, or an API key. Finding and
downloading subtitles is anonymous by design; only sharing your own
subtitles (`push`) needs a free account token.

**Your videos never leave your machine.** Fingerprinting is local; by
default the lookup sends bucketed hash prefixes, and which candidate
actually matched is decided on your side — the server can't tell.

## Features

- **Finds by content**, so a renamed or re-encoded video still matches, and says how
  sure each match is.
- **Whole folders**: skips videos that already have a subtitle and writes only
  confident matches.
- **Search** by title, studio or performer when nothing matches.
- **Preview** a subtitle next to frames of your own video, and shift its timing,
  before you download it.
- **Share and vote**: upload what you have, correct a track, or ask for a missing one.
- **Window, command line and AI apps**, in one program.

## Install

Pick the one for your system. Every channel installs the same `moandrop`
binary (CLI and window in one); run it with no arguments to open the window.

**Linux**

- Arch: `yay -S moandrop` (or any AUR helper) — the
  [`moandrop`](https://aur.archlinux.org/packages/moandrop) package.
- Debian 13 and Ubuntu 24.04 or newer, from
  [our repository](https://github.com/Anastylosis/packages), so that `apt upgrade` updates it:

  ```sh
  sudo mkdir -p /etc/apt/keyrings
  sudo curl -fsSL https://packages.anastylosis.org/anastylosis.asc -o /etc/apt/keyrings/anastylosis.asc
  sudo curl -fsSL https://packages.anastylosis.org/anastylosis.sources -o /etc/apt/sources.list.d/anastylosis.sources
  sudo apt update
  sudo apt install moandrop
  ```

- Fedora and RHEL 10 or newer, from the same repository:

  ```sh
  sudo curl -fsSL https://packages.anastylosis.org/anastylosis.repo -o /etc/yum.repos.d/anastylosis.repo
  sudo dnf install moandrop
  ```

- openSUSE, or without the repository: the `.deb` and `.rpm` files are on the
  [releases page](https://github.com/Anastylosis/MoanDrop/releases/latest).
- Homebrew on Linux: `brew install anastylosis/tap/moandrop`.
- Anything else: unpack `moandrop-v<version>-linux-amd64.tar.gz` (or `arm64`)
  and put `moandrop` on your `PATH`. The window needs the system GL and X11/Wayland
  libraries, which any desktop already has.

The deb, rpm and AUR packages also install the desktop entry and icon. To build it
yourself, see [CONTRIBUTING.md](CONTRIBUTING.md#building).

**macOS**

- Homebrew: `brew install anastylosis/tap/moandrop`. Homebrew does not
  quarantine formula downloads, so this route should open without a warning.
- Or unpack `moandrop-v<version>-darwin-arm64.tar.gz` (Apple silicon) or
  `-darwin-amd64.tar.gz` (Intel) from the releases page.

The binary is unsigned, so a downloaded copy is blocked the first time. Either
clear the quarantine flag once — `xattr -d com.apple.quarantine /path/to/moandrop`
— or try to open it, then go to System Settings → Privacy & Security and click
**Open Anyway**.

**Windows**

With [Scoop](https://scoop.sh), which also adds it to the Start menu:

```powershell
scoop bucket add anastylosis https://github.com/Anastylosis/packages
scoop install anastylosis/moandrop
```

Or download `moandrop-v<version>-windows-amd64.zip` from the releases page, unzip
it anywhere and double-click `moandrop.exe`. It is unsigned, so SmartScreen
will warn on first launch: click **More info → Run anyway**. For a right-click
"Find subtitles" entry see [shell integration](docs/shell-integration.md).

## Quick start

1. Open MoanDrop and drag a video onto the window.
2. Pick a subtitle from the candidate list. It is written beside the video as
   `<stem>.<lang>.srt`, which your player picks up on its own.

Prefer a terminal? `moandrop match --lang en --write "Some Scene.mp4"` does
the same, and `moandrop match --lang en --write ~/Videos` does a whole folder.

You do not need to install ffmpeg: if it is missing, MoanDrop downloads a pinned
build the first time and checks it ([details](docs/usage.md#ffmpeg)).

### First run

MoanDrop asks you to confirm you are 18 or older (moansubs.org indexes adult
video); declining exits, and the answer is remembered. It queries
`https://moansubs.org` by default. Finding and downloading subtitles needs no
account.

To share subtitles or vote you need a free account. Sign up in a browser at
[moansubs.org/register](https://moansubs.org/register) — a name and a password,
no email (the site sits behind a Cloudflare challenge, which is why this
cannot happen inside the app). Your account page, `/me`, shows your API token.
Paste it into **File → Settings… → Token** (or set `MOANDROP_TOKEN`, or pass
`--token` on the CLI). Settings has **Create account** and **My account / get
token** buttons that open those two pages on your configured server; `push`
without a token tells you the same address.

## Commands

| Command | What it does |
|---|---|
| `match` | look up a video or a folder; `--write` saves the subtitles |
| `search` | search by title, studio or performer |
| `push` | share a subtitle you have |
| `details` | tell the server what a scene is, without a subtitle |
| `trending`, `stats` | what is popular on the server, and its totals |
| `mcp` | let an AI app use MoanDrop |

```sh
moandrop match "Some Scene (1080p).mp4"               # what does the database have?
moandrop match --lang en --write ~/Videos             # a whole folder
moandrop search some scene --lang en                  # nothing matched? search by name
moandrop push "Some Scene.mp4" "Some Scene.en.srt"    # share one; needs a token
```

[docs/usage.md](docs/usage.md) has every command in detail, and
[docs/gui.md](docs/gui.md) everything the window does.

## With an AI app

`moandrop mcp --folder movies=/path/to/videos` lets an AI app such as Claude
Desktop look for subtitles and save the missing ones for you, only in the folders you
name. Unless you allow more with `--allow`, it only adds files. See
[docs/mcp.md](docs/mcp.md) for the setup and for what the AI gets to see.

## Privacy

- Lookups are anonymous; no account, no cookies, no telemetry.
- Asking for a subtitle, like sharing one, does send full fingerprints, tied
  to your account.
- The default lookup never sends full fingerprints (`--exact` opts into a
  wider server-side search that does).
- MoanDrop is a client for moansubs.org (or your own node via `--server`).
  The database is community-fed: `push` what you have.

## Documentation

- [Command line](docs/usage.md): every command, what the results mean, exit codes, ffmpeg
- [The window](docs/gui.md): everything it can do
- [Shell integration](docs/shell-integration.md): right-click a video to find subtitles
- [For AI apps](docs/mcp.md): use MoanDrop from Claude Desktop and the like
- [For LLM agents](llm/README.md): a skill so Claude, Codex, Grok or a local model can run
  MoanDrop for you
- [Security](SECURITY.md) · [Contributing](CONTRIBUTING.md)

## Support

Linux and Windows are the supported platforms; macOS builds ship but are
best-effort. Issues and patches welcome on GitHub.

## License

Copyright (C) 2026 Wasylq

Licensed under [GPL-3.0-only](LICENSE).

The window bundles Atkinson Hyperlegible Next and Atkinson Hyperlegible Mono
(Braille Institute and the Atkinson Hyperlegible Project Authors), licensed
under the SIL Open Font License 1.1; the licence text is
`internal/ui/fonts/OFL.txt`.
