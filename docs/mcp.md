# For AI apps

`moandrop mcp` lets an AI app such as Claude Desktop find subtitles for you: "which
of these videos have English subtitles?", "save the missing ones". It is a
[Model Context Protocol](https://modelcontextprotocol.io) server over stdio.
Agents with a shell can use the skill in [llm/](../llm/README.md).

## What it can and cannot do

| Tool | What it does | Changes files |
|---|---|---|
| `search_subtitles` | search the node by title, studio or performer | no |
| `preview_subtitle` | a few lines of one subtitle, to judge it | no |
| `node_stats` | how many subtitles the node has, by language | no |
| `match_folder` | which videos in a folder have subtitles on the node | no |
| `match_video` | every subtitle for one video, and why it matched | no |
| `save_subtitles` | write missing subtitles beside the videos | adds only |

- It sees only the folders you name with `--folder`, and nothing a link inside
  them points to elsewhere. Without one, only the first three tools exist.
- It never replaces, moves or deletes a file, and saves only confident matches,
  as `moandrop match --write` does for a folder.
- It cannot share subtitles, vote, or ask for them, and never uses your account
  token.
- Your videos never leave your computer. As everywhere in MoanDrop, only parts of
  their fingerprints go to the node.

**What the AI sees does leave your computer** when the AI runs in the cloud: file
names, titles and subtitle lines go to the company behind it. With
`--hide-names` the AI gets made-up ids in place of your file names, and no titles
for what they matched. What you search for and the subtitle lines it previews are
still sent. This keeps names out of ordinary use; it is not a lock. An AI that
searches the node can still work out which video a subtitle it was offered belongs
to.

## Setup

Name each folder with a short word the AI can use. Use the full path to
`moandrop` if the app does not find it.

Claude Desktop, in `claude_desktop_config.json` (Settings → Developer → Edit Config),
then restart the app:

```json
{
  "mcpServers": {
    "moandrop": {
      "command": "moandrop",
      "args": ["mcp", "--folder", "movies=/home/me/Videos"]
    }
  }
}
```

On Windows, write each `\` in a path twice: `"movies=D:\\Videos"`.

Claude Code:

```sh
claude mcp add moandrop -- moandrop mcp --folder movies=/home/me/Videos
```

Other apps that run local MCP servers take the same command and arguments.

| Option | |
|---|---|
| `--folder name=path` | a folder of videos the AI may use; repeat it for more |
| `--hide-names` | keep file names and matched titles from the AI |
| `--disable tool,tool` | leave tools out, such as `save_subtitles` |
| `--no-phash` | no ffmpeg; finds only byte-identical files |
| `--server`, `--ffmpeg`, `--ffprobe` | as for the other commands |

If ffmpeg is not installed, the first look at a video downloads it once, as
described in the [README](../README.md#ffmpeg).

## Large folders

Each video takes a few seconds the first time, so a call goes through 50 videos and
returns `next_offset` for the next part. Videos that already have the wanted
languages are quick, and so is a video asked about again: its fingerprint is kept in
memory until the server stops, and made anew if the file changes. Only one such job runs at a time. If an app gives up on long calls,
ask it to do fewer videos at a time.

A call waits at most 30 seconds at a time, and 90 in all, for a busy node. Then it
ends with `incomplete` set, having kept what it saved; repeating it goes on from
there. Long lists are cut, with a note saying so.

In `match_folder`, *matched* means the node knows the video. `available` counts
those with a subtitle to save, in the languages you asked for if you named any.

## Errors

A failed call returns `{"code": "...", "message": "..."}`. The codes are
`invalid_args`, `not_found`, `folder_unavailable`, `ffmpeg_missing`, `unsupported`
(the node lacks the feature), `rate_limited`, `node_error`,
`node_unreachable`, `interrupted`,
`internal` and `failed`. Finding no subtitle is an ordinary answer, not an error.
