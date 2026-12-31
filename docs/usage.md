# Command line

`moandrop` with no arguments opens [the window](gui.md). With a command it works in a terminal.

- [Examples](#examples)
- [Sharing](#sharing)
- [Popular subtitles and totals](#popular-subtitles-and-totals)
- [Folders](#folders)
- [Searching](#searching)
- [Which subtitle is taken](#which-subtitle-is-taken)
- [Rate limits](#rate-limits)
- [JSON and exit codes](#json-and-exit-codes)
- [What the results mean](#what-the-results-mean)
- [ffmpeg](#ffmpeg)

## Examples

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

## Sharing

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

## Popular subtitles and totals

`moandrop trending [--days N] [--limit N]` lists what people have downloaded
most lately (title, studio, languages, downloads in the window, and the
release's page on the node), and `moandrop stats` prints the node's totals.
Both are anonymous, need a node that advertises `trending` / `stats`, and
take `--json`.

## Folders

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

## Searching

`search` is for a video that matched nothing by fingerprint (the node must
advertise the `search` feature). It lists releases whose title, studio or
performer matches, with their tracks, and notes when more matched than are
shown. With `--write <video>` it downloads one track beside the video: name
it with `--track <id>`, or give `--lang` when exactly one listed track fits.
A track found this way was timed against some other file, so its sync is
unknown and the output says so. Exit code `2` when nothing is found; with
`--json` alone it prints an empty result and exits `0`.

## Which subtitle is taken

`--skip-generated` on `match` and `search` leaves out machine-generated
subtitles; how many were left out goes to stderr.

When a language has several kinds of subtitle, `match --write` takes the
server's first one, and a forced one only when there is nothing else;
`--prefer-kind sdh` (or another kind) changes that. A video that only has a
forced subtitle in your language does not count as done in a folder run.

## Rate limits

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

## JSON and exit codes

`--json` works for looking things up: `match`, `search`, `trending` and
`stats`. `push`, `details`, and `--write` on a single video or a search print
their usual text.

Exit codes: `0` success, `1` error, `2` no match — so a file-manager script
can tell "nothing found" from "something broke". For a folder: `1` if any
video failed (or the run was interrupted or stayed rate-limited), else `2` if not a
single video was written, matched or already had its subtitle, else `0` —
a few unmatched videos in an otherwise good folder are not a failure.

## What the results mean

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
