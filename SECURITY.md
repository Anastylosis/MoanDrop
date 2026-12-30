# Security Policy

## Untrusted input

MoanDrop's inputs are video files the user names (treated as untrusted —
they typically arrive from downloads) and responses from the configured
moansubs server. Fingerprinting hands the video to ffmpeg with the path
passed as an argument vector, never a shell; the security boundary for
decoding hostile video is ffmpeg's, and the pinned builds are
auto-downloaded over HTTPS and verified against compiled-in sha256
checksums before a byte of them runs. Set `MOANDROP_NO_DOWNLOAD=1` to
forbid the download path entirely and use only a locally installed
ffmpeg.

Subtitle bodies from the server are size-capped and written atomically
next to the video as plain text; an existing sidecar is never replaced
without explicit confirmation. Lookups are anonymous and send hashes,
not the file.

`moandrop mcp` treats the AI on the other end as untrusted too, and the names,
titles and subtitle lines it passes on as text from strangers. It reaches only
the folders given on the command line, after resolving links. By default it can add
a missing subtitle and change nothing else. More is possible only when the person
who starts it names a group with `--allow`:

- `choose`: add a subtitle whose match is not certain.
- `replace`: replace a subtitle. The old file is renamed and kept.
- `share`: publish under the account. Only this group uses the token, only for the
  request itself, and it follows no redirect.
- `exact`: send full fingerprints to the node.

Replacing and publishing take the id of a preview, which works once, and do only what
that preview showed. The server cannot tell whether a person really saw it: that is up
to the AI app, which should ask before each use of a tool marked as destructive. The
token is taken out of every answer and log line, even if the node sends it back.

## Reporting a vulnerability

If you find a security issue, please open a GitHub issue or email the
maintainer directly. There is no bug bounty program.
