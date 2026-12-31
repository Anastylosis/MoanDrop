# The window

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
  --authorship` and `--generated`
  ([sharing](usage.md#sharing)); an older node skips the question.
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

What *exact*, *high*, *offer* and the badges mean is in
[What the results mean](usage.md#what-the-results-mean).
