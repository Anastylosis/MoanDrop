# MoanDrop

[![CI](https://github.com/Anastylosis/MoanDrop/actions/workflows/ci.yml/badge.svg)](https://github.com/Anastylosis/MoanDrop/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/Anastylosis/MoanDrop/branch/master/graph/badge.svg)](https://codecov.io/gh/Anastylosis/MoanDrop)
[![Go Report Card](https://goreportcard.com/badge/github.com/Anastylosis/MoanDrop)](https://goreportcard.com/report/github.com/Anastylosis/MoanDrop)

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

## Install

Pick the one for your system. Every channel installs the same `moandrop`
binary (CLI and window in one); run it with no arguments to open the window.

**Linux**

- Arch: `yay -S moandrop` (or any AUR helper) — the
  [`moandrop`](https://aur.archlinux.org/packages/moandrop) package.
- Debian/Ubuntu: download `moandrop_<version>_amd64.deb` (or `arm64`) from the
  [releases page](https://github.com/Anastylosis/MoanDrop/releases/latest),
  then `sudo apt install ./moandrop_<version>_amd64.deb`.
- Fedora/RHEL/openSUSE: download `moandrop-<version>-1.x86_64.rpm` (or
  `aarch64`) from the releases page, then `sudo dnf install ./moandrop-*.rpm`.
- Homebrew on Linux: `brew install anastylosis/tap/moandrop`.
- Anything else: unpack `moandrop-v<version>-linux-amd64.tar.gz` (or `arm64`)
  and put `moandrop` on your `PATH`. The window needs the system GL and X11/Wayland
  libraries, which any desktop already has.

The deb, rpm and AUR packages also install the desktop entry and icon.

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

Download `moandrop-v<version>-windows-amd64.zip` from the releases page, unzip
it anywhere and double-click `moandrop.exe`. It is unsigned, so SmartScreen
will warn on first launch: click **More info → Run anyway**. For a right-click
"Find subtitles" entry see Shell integration below.

## Quick start

1. Open MoanDrop and drag a video onto the window.
2. Pick a subtitle from the candidate list. It is written beside the video as
   `<stem>.<lang>.srt`, which your player picks up on its own.

Prefer a terminal? `moandrop match --lang en --write "Some Scene.mp4"` does
the same, and `moandrop match --lang en --write ~/Videos` does a whole folder.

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

## ffmpeg

`match` and `push` use `ffmpeg`/`ffprobe` for the perceptual hash. You do
not need to install anything: if neither binary is on your `PATH`,
MoanDrop downloads a pinned build (ffmpeg 6.1 on linux/macOS, the
gyan.dev essentials build on Windows, pinned at 8.1.2 — see the note
below) into
`$XDG_CACHE_HOME/moandrop/ffmpeg/<version>/` (or the OS equivalent of
`os.UserCacheDir()`) the first time it's needed, verifies its checksum,
and reuses it on every later run. Resolution order: `--ffmpeg`/`--ffprobe`
flag, then `MOANDROP_FFMPEG`/`MOANDROP_FFPROBE`, then `PATH`, then the
cache, then the download. Set `MOANDROP_NO_DOWNLOAD=1` to disable the
download step entirely; without ffmpeg reachable any other way,
`--no-phash` still matches byte-identical files by their file hash alone.

`push --no-phash` shares with the file hash alone, but the server takes no
subtitle without the video's length, so it still needs `ffprobe`. It uses one
that is there already and never downloads it. If there is none, or the length
cannot be read, it says so and shares nothing. The window does the same when it
shares and cannot get ffmpeg.

Windows' pin trails the others because gyan.dev only mirrors its most
recent release under a fixed, versioned URL — it doesn't keep an archive
of older versions the way the linux/macOS sources do.

## Use

```sh
# What does the database have for this file?
moandrop match "Some Scene (1080p).mp4"

# Write the English subtitle of the best match beside the video
moandrop match --lang en --write "Some Scene (1080p).mp4"

# A whole folder (searched recursively); skips videos that already have an
# English sidecar, writes only confident matches
moandrop match --lang en --write ~/Videos

# Nothing matched? Search by title, studio or performer, then pick a track
moandrop search some scene --lang en
moandrop search some scene --write "Some Scene (1080p).mp4" --track 70

# Share a subtitle you already have (needs a token — create an account
# on the server, then export MOANDROP_TOKEN or pass --token)
moandrop push "Some Scene (1080p).mp4" "Some Scene (1080p).en.srt"

# Your own work: say so, and it's credited to your account name
moandrop push --authorship credited "Some Scene.mp4" "Some Scene.en.srt"
```

`push --authorship` takes `shared` (a file you're passing along, no
claim — what the server assumes when the flag is absent), `credited` (you
made it; your account name shows as "by <name>" wherever the track
appears) or `uncredited` (you made it, visible to moderators only; never
shown publicly, not even on your own uploader page). `--generated`
declares the subtitle AI-generated: it adds the "AI (declared)" label and
can never be withdrawn — the server only ever lets a declaration add the
label, never remove one detection already set, so nobody can declare
their way to "human-made". Both need a node that advertises the
`authorship` feature (moansubs 0.6.0+); an older node ignores them.

`push --kind` says what kind of subtitle it is: `default`, `sdh`, `cc`,
`forced` (only the foreign-language lines) or `other`, which needs a few words
in `--kind-label`. Without it the kind is read from names like
`<stem>.en.sdh.srt`, `.cc.srt` and `.forced.srt`. A correction (`--revises`)
gets only the kind you give it, so repeat it for an SDH track.

The subtitle has to be UTF-8 text. A file in an older encoding is refused,
because its accented letters would arrive garbled; save it as UTF-8 in a text
editor first (in Windows Notepad: Save as, Encoding: UTF-8).

`push` can also say what the scene is, so others can find it by name:
`--title`, `--date YYYY-MM-DD`, `--studio` and `--performer` (repeatable).
Anything you leave out is simply not sent, and a node that predates scene
details ignores the rest. For a video the node already knows but has no
title for, `moandrop details "Some Scene.mp4" --title "..." --studio "..."`
sends just the details (only the file's exact hash, no subtitle; needs a
token and a node with the `metadata` feature) and reports whether they
were recorded.

`push --revises <track-id>` uploads the subtitle as a corrected version of
that track instead of a new one: it must be the track's latest version, for
the same video and language. The node declines a copy whose only change is
timing, or whose text differs too much, and stores it as a separate track
(the output says which). Revised tracks show as `rev N` in `match` output.
A node without the `revisions` feature (moansubs 0.6.3+) is refused before
anything is fingerprinted.

`moandrop trending [--days N] [--limit N]` lists what people have downloaded
most lately (title, studio, languages, downloads in the window, and the
release's page on the node), and `moandrop stats` prints the node's totals.
Both are anonymous, need a node that advertises `trending` / `stats`, and
take `--json`.

`match` also takes a folder or several paths. Every video inside is
fingerprinted (`--jobs N` at a time, default 2) and looked up in chunks of
16 — one request, at most 96 of the node's 300-per-minute lookup tokens, since
each bucket entry costs one. One line per video and a summary follow
(written / already had / ambiguous / no match / errors). Videos that
already have a sidecar for `--lang` are skipped without fingerprinting;
`--overwrite` includes them, and with `--write` replaces their subtitles.
`--keep-original` keeps each replaced one beside the new one, as
`<name>.<time>.moandrop-old`: rename it back to undo, delete it when you no longer
need it. Both work for a single video and for `search --write` too. With `--write` only a confident match is
written: a single exact or high-confidence release. Offers, and ties
between equally good releases, are reported as *ambiguous* and left for
you to pick with `match` on that file. Naming a single video is different:
`match --write` then takes the best match even when it is only an offer, so
look at `match` without `--write` first, and name another track of that list with
`--track <id>`. Ctrl-C stops cleanly, and `--json`
prints one object per video. `--exact` is single-file only. When videos
matched no release and the node advertises `search`, a folder run ends with
one line per such video naming the `moandrop search ... --write` command to
try; it never searches for you, since a hit is only a guess and searches are
rate-limited per IP.

`search` is for a video that matched nothing by fingerprint (the node must
advertise the `search` feature). It lists releases whose title, studio or
performer matches, with their tracks, and notes when more matched than are
shown. With `--write <video>` it downloads one track beside the video: name
it with `--track <id>`, or give `--lang` when exactly one listed track fits.
A track found this way was timed against some other file, so its sync is
unknown and the output says so. Exit code `2` when nothing is found; with
`--json` alone it prints an empty result and exits `0`.

`--skip-generated` on `match` and `search` leaves out machine-generated
subtitles; how many were left out goes to stderr.

When a language has several kinds of subtitle, `match --write` takes the
server's first one, and a forced one only when there is nothing else;
`--prefer-kind sdh` (or another kind) changes that. A video that only has a
forced subtitle in your language does not count as done in a folder run.

Rate limits are cooperative: on a `429` lookups and downloads wait for the
`Retry-After` the server named (else a short doubling backoff) and retry, up
to 4 times, printing "server busy, retrying" to stderr (the window shows it
in its status line). A wait longer than 30 seconds, or running out of
attempts, gives up with "try again in Ns".

A folder run is more patient, since nobody is waiting in front of it: it waits
up to 2 hours for one rate limit and up to 10 minutes for a server that
stopped answering, such as during a restart. After that it stops, and running
it again picks up where it left off. If the server never answered at all, it
stops at once.

`--json` works for looking things up: `match`, `search`, `trending` and
`stats`. `push`, `details`, and `--write` on a single video or a search print
their usual text.

Exit codes: `0` success, `1` error, `2` no match — so a file-manager script
can tell "nothing found" from "something broke". For a folder: `1` if any
video failed (or the run was interrupted or stayed rate-limited), else `2` if not a
single video was written, matched or already had its subtitle, else `0` —
a few unmatched videos in an otherwise good folder are not a failure.

## GUI (desktop window)

Run `moandrop` with no arguments to open the window — a drop target and a
candidate list, not an application. Run `moandrop "Some Scene.mp4"` to open
it preloaded with that file and start matching immediately (this is the
form a file manager's "Open with" runs, `moandrop "%f"`).

- **Find a video**: drag it onto the window, or use File → Open Video….
- **Subtitle a folder**: drop a folder (or several) onto the window. It asks
  which language(s) to write (remembered), then goes through every video
  inside, listing one line per video as it resolves, with a Stop button and
  a summary at the end. It follows the same rules as `match --write` on a
  folder: videos that already have a subtitle are skipped, and only
  confident matches are written. When the run ends, each "no match" line
  gets a **Search…** button (on nodes that support search) that opens the
  search box below it; a track downloaded there is written beside that
  video.
- **Nothing matched**: when the node supports search, a search box appears
  under the "no match" message, prefilled with the file name tidied up
  (separators and quality tags dropped) and a language choice (your
  folder-language preference, else any); changing it searches again.
  Results list releases with a
  Download button per track. A track found this way was timed against some
  other file, so the window says its sync is unknown.
- **Ask for subtitles…** (nodes with the `requests` feature): the same place
  lets you put the video on the node's public list of wanted subtitles. You
  see and can edit or clear the title first, since everyone can read it. It
  sends the video's full fingerprints and duration, and needs ffmpeg and an
  account token. Your account page shows when a subtitle arrives.
- **First run**: a one-time 18+ confirmation, matching the server's own
  age gate on every human-facing page. Declining exits the app; accepting
  is remembered.
- **Privacy**: the window always shows the same claim the CLI prints
  before fingerprinting — "the video never leaves this machine" — fingerprints
  only ever leave the machine, never the file.
- **Settings**: File → Settings… holds the moansubs node to query (defaults
  to `https://moansubs.org`, same as the CLI), the account token (needed
  only for sharing and voting — finding and downloading stay anonymous),
  and what closing the window does — hide to the system tray (the
  default) or quit outright, for desktops where the tray icon doesn't
  show (see Tray, below). **Hide machine-generated subtitles** (off by
  default) applies to results, search and folder runs; the window says how
  many it hid. **Where a language has several kinds, prefer** picks between
  ordinary, SDH, CC and forced subtitles, in results and folder runs. All of it saves for next launch, and the
  close-behavior choice takes effect immediately.
- **Results**: each card is titled by the database's own display title
  when it has one (curated, or derived from a cleaned upload filename),
  else by resolution/runtime/codec, with a studio/performer byline when
  the database knows them. Each release shows the same evidence wording as `match`
  (byte-identical, a verified/estimated/unknown-sync sibling cut, and so
  on), and every track lists its language and, when its uploader chose to
  be credited, "by <name>". A generated track carries an "AI" badge — or
  "AI (declared)" when the only evidence is the uploader's own say-so;
  click either for the same explainer the CLI prints under a result list.
  Human-made tracks sort first. Once you have chosen languages for a folder
  run, tracks in those languages come before the others.
- **Download**: click a track to write its sidecar beside the video. An
  existing sidecar is never replaced silently — a confirmation dialog asks
  first, same as `--overwrite` gates it on the CLI.
- **Preview**: see a few lines from near the start, the middle and the end
  of a track before downloading it, with how many lines it has, when the
  last one ends and the longest stretch without text. Next to them are three
  frames from your own video, taken where those lines would show; the frames
  are read locally and need ffmpeg. If text and picture don't belong
  together, **Shift by** moves the subtitle earlier or later, and
  **Download** writes it shifted. The subtitle on the server stays as it is.
  A preview is not counted as a download, and needs a node with the
  `preview` feature.
- **Vote**: every track has +1/-1 buttons — voting on the best cut of a
  scene helps it rise for the next person who looks it up. Voting needs an
  account token, prompted for on the spot if Settings hasn't set one yet;
  a down-vote asks for one of five reasons first (out of sync, wrong content,
  wrong language, low quality, spam), since the server requires one so
  down-votes stay accountable, and takes an optional note. A track you've voted on this session
  shows a "remove vote" button instead — retracting is intentionally
  session-local, since lookups are anonymous and the window has no way to
  know about a vote cast in an earlier session.
- **Share**: below the results, a small "Share what you have" section lists
  any subtitle files already sitting beside the video (the same
  `<stem>.<lang>.srt` sidecar convention the window writes, read in
  reverse) with a Share button per file; a "Share a subtitle..." button is
  always there too, opening a file picker for anything discovery didn't
  catch. Dropping a video together with one or more `.srt`/`.vtt` files
  pairs them explicitly for sharing, even with unconventional filenames.
  Sharing needs an account token, the same as voting does — Settings saves
  one in Preferences; absent that, `MOANDROP_TOKEN` works too, so a CLI
  user's env just works in the window (the preference wins when both are
  set). On a node that records authorship (moansubs 0.6.0+), a small
  dialog asks who made the subtitle — shared (the default; a file you're
  passing along), credited (yours, shown as "by <name>"), or uncredited
  (yours, moderators only) — and offers the voluntary AI-generated
  declaration; the authorship answer is remembered as the next share's
  default, the declaration is per file. Same meanings as `push
  --authorship` and `--generated` above; an older node skips the question.
  The same dialog asks what kind of subtitle it is, starting from the file
  name, or from the track itself when you share a correction.
  On a node with the `metadata` feature the same dialog has optional title,
  date, studio and performers (comma-separated) fields, and a byte-identical
  match whose release has no title yet gets an **Add scene details** button
  (needs a token).
  A push that matches a subtitle already on the node reports that calmly
  ("already on the node") rather than as an error — the server never
  stores identical bytes twice. With a token set, each track row also has
  **Share a correction**: pick a subtitle file and it is pushed as
  a revision of that track (same questions as above; needs a node with the
  `revisions` feature), and revised tracks are tagged `rev N`.
- **Did it fit?**: after downloading a subtitle authored for another cut,
  the window asks whether it lined up. The verdict (never a timing value)
  is reported with your token; enough independent "fits" mark the pairing
  **sync confirmed by users** in everyone's results, and misfit reports
  reach the moderators. The answer stays on screen with an **undo** that
  withdraws your report and brings the question back. Only offered when the
  server supports it.
- **What's popular**: Help → What's popular… lists the node's most
  downloaded releases with a link to each release's page. They are
  releases on the node, not files on your machine, so there is nothing to
  download from the list. Help → About this node… shows the server and
  its totals ("N subtitles for M videos in K languages"). Each is offered
  only by a node that supports it.
- **No ffmpeg**: a dialog gives the same guidance `match` prints, with a
  button to fall back to exact-file (oshash-only) matching instead of
  installing ffmpeg — the GUI equivalent of `--no-phash`.
- **Tray**: by default, closing the window hides it to the system tray,
  keeping the drop target a click away; quit from the File menu or the
  tray entry. On GNOME the tray icon needs the AppIndicator extension —
  without it the hidden window is only reachable by running `moandrop`
  again, or by switching Settings' close behavior to quit outright.

### What the results mean

- **exact** — byte-identical file. The subtitle fits.
- **high** — same video, different encode (perceptual match, runtime within
  a second). Sync is almost always fine.
- **offer** — worth trying, not promised: a looser perceptual match, or a
  subtitle authored for *another cut* of the same video. When a timing
  shift for a cut is known, the server applies it on download; when it
  says the sync is unverified, believe it.
- **sync confirmed by users** — enough people reported this exact pairing
  plays in sync as served; a separate signal from a measured shift.
- **AI** — machine-transcribed, unreviewed: detected from the file's own
  tool marker. Human-made tracks always sort first. AI tracks are usually
  accurate but may mishear names and slang; most of the database is
  AI-transcribed, so expect the badge often.
- **AI (declared)** — the uploader said it was AI-made and nothing
  confirms it, unlike a detected one. Worth noting, weaker evidence.
- **by <name>** — the uploader made this subtitle and chose to be credited.

## With an AI app

`moandrop mcp --folder movies=/path/to/videos` lets an AI app such as Claude
Desktop look for subtitles and save the missing ones for you, only in the folders you
name. Unless you allow more with `--allow`, it only adds files. It can also replace
subtitles, keeping each old one as `<name>.<time>.moandrop-old` so that it can be
brought back, and share yours after showing you everything that would be published.
See [docs/mcp.md](docs/mcp.md) for the setup and for what the AI gets to see. For
agents with a shell there is a skill in [llm/](llm/README.md).

## Shell integration

Right-click a video → find subtitles, without opening a terminal. Files
in `contrib/`.

**Linux**

- App launcher (`Exec=moandrop %f` — opens the GUI preloaded with that
  file):
  ```sh
  cp contrib/linux/moandrop.desktop ~/.local/share/applications/
  update-desktop-database ~/.local/share/applications/
  ```
- Nautilus script (headless: fingerprints, writes the sidecar, and
  reports the result with `notify-send`; works from Nemo and Caja too):
  ```sh
  mkdir -p ~/.local/share/nautilus/scripts
  cp contrib/linux/moandrop-match.sh ~/.local/share/nautilus/scripts/
  chmod +x ~/.local/share/nautilus/scripts/moandrop-match.sh
  ```
  The desktop entry names `Icon=moandrop` — the deb/rpm/AUR packages
  install it; for a manual install copy `internal/ui/icon.png` to
  `~/.local/share/icons/hicolor/256x256/apps/moandrop.png`. Right-click
  one or more videos → Scripts → moandrop-match.sh. Set
  `MOANDROP_LANG` (e.g. in the script itself, or your shell profile
  before launching the file manager) to change the language from the
  `en` default.

**Windows**

- Run `contrib\windows\install-context-menu.ps1` (per-user, no admin
  needed) — it finds `moandrop.exe` next to itself, or pass
  `-ExePath <path>`. `uninstall-context-menu.ps1` removes it.
- Prefer not to run scripts? Edit the path placeholder in
  `contrib\windows\install-context-menu.reg` and double-click it;
  `uninstall-context-menu.reg` removes it.
- Adds "Find subtitles (MoanDrop)" for `.mp4 .m4v .mkv .avi .wmv .flv
  .mov .mpg .mpeg`, running `moandrop.exe "%1"` — the GUI, preloaded
  with that file. On Windows 11 the entry lands under **Show more
  options** — the modern top-level menu needs an MSIX-packaged app, out
  of scope here.

**macOS**

Best-effort, no installer: see `contrib/macos/README.md` for an
Automator Quick Action that wraps the CLI.

## Building

Only needed if no package above fits. Fyne's window needs cgo, so you need a
C compiler and, on Linux, the GL/X11/Wayland headers; plain `go install`
fails without them. On Debian/Ubuntu:

```sh
sudo apt install gcc libgl1-mesa-dev libx11-dev libxcursor-dev libxrandr-dev \
  libxinerama-dev libxi-dev libxxf86vm-dev libxkbcommon-dev libwayland-dev \
  wayland-protocols pkg-config
go install github.com/Anastylosis/MoanDrop@latest
```

On Windows, build with `-ldflags -H=windowsgui` to suppress the console window
behind the GUI (the release builds do). The headless CLI has none of these
requirements. The GUI cannot be cross-compiled; build on the target OS.

## Third-party notices

The window bundles Atkinson Hyperlegible Next and Atkinson Hyperlegible Mono
(Braille Institute and the Atkinson Hyperlegible Project Authors), licensed
under the SIL Open Font License 1.1; the licence text is
`internal/ui/fonts/OFL.txt`.

## Support

Linux and Windows are the supported platforms; macOS builds ship but are
best-effort. Issues and patches welcome on GitHub.

## Privacy & scope

- Lookups are anonymous; no account, no cookies, no telemetry.
- Asking for a subtitle, like sharing one, does send full fingerprints, tied
  to your account.
- The default lookup never sends full fingerprints (`--exact` opts into a
  wider server-side search that does).
- MoanDrop is a client for moansubs.org (or your own node via `--server`).
  The database is community-fed: `push` what you have.
