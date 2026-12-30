# For AI apps

`moandrop mcp` lets an AI app such as Claude Desktop find subtitles for you: "which
of these videos have English subtitles?", "save the missing ones". It is a
[Model Context Protocol](https://modelcontextprotocol.io) server over stdio.
Agents with a shell can use the skill in [llm/](../llm/README.md).

## Quick start

1. [Install MoanDrop](../README.md#install).
2. Tell the app about it. For Claude Desktop, in `claude_desktop_config.json`
   (Settings → Developer → Edit Config), then restart the app:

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

   For Claude Code: `claude mcp add moandrop -- moandrop mcp --folder movies=/home/me/Videos`.
   Other apps that run local MCP servers take the same command and arguments.
3. Ask: "Which videos in movies have English subtitles on MoanSubs? Save the ones
   that are missing."

`movies` is a short word of your choice for the folder. Use the full path to
`moandrop` if the app does not find it. On Windows, write each `\` in a path twice:
`"movies=D:\\Videos"`.

**To allow more**, add groups to the arguments, such as `"--allow", "choose,replace"`.
**To undo a replacement**, ask for it: "bring back the old subtitle of that video".

## What it can do

| Tool | What it does | Changes | Group |
|---|---|---|---|
| `search_subtitles` | search the node by title, studio or performer | nothing | |
| `preview_subtitle` | a few lines of one subtitle, to judge it | nothing | |
| `node_stats` | how many subtitles the node has, by language | nothing | |
| `trending` | what people downloaded most lately | nothing | |
| `match_folder` | which videos in a folder have subtitles on the node | nothing | |
| `match_video` | every subtitle for one video, why it matched, and why it is not sure | nothing | |
| `save_subtitles` | write missing subtitles beside the videos, for sure matches | adds files | |
| `job_status` | how long work is going, and its result | nothing | |
| `stop_job` | stop it | nothing | |
| `save_chosen` | write the subtitle you picked where no match is sure | adds a file | `choose` |
| `replace_preview` | the subtitle there now and the one that would replace it | nothing | `replace` |
| `replace_subtitle` | do what that preview showed, keeping the old file | replaces files | `replace` |
| `undo_replace_preview` | what was replaced, and what would come back | nothing | `replace` |
| `undo_replace` | do what that preview showed | replaces files | `replace` |
| `share_preview` | everything that sharing would publish | nothing | `share` |
| `share` | publish what that preview showed, for good | publishes | `share` |
| `match_exact` | search with the video's full fingerprints | nothing, but tells the node which video you have | `exact` |

A tool with a group exists only when you start the server with `--allow` and that
group. An update never turns one on. Without the group, the AI gets the command
that you can run yourself instead.

### It never

- reaches outside the folders you name with `--folder`, not even through a link in
  them. Without a folder, only the first four tools exist;
- deletes a subtitle, or replaces one without keeping the old file;
- saves an uncertain match by itself;
- uses your account token for anything but `share`, or shows it;
- votes, reports, asks for subtitles, or takes back what was shared;
- sends a video. As everywhere in MoanDrop, only parts of its fingerprints go to the
  node. The full ones go only with `match_exact` and `share`.

### What the AI sees

**It leaves your computer** when the AI runs in the cloud: file names, titles and
subtitle lines go to the company behind it. With `--hide-names` the AI gets made-up
ids in place of your file names, and no titles for what they matched. What you
search for and the subtitle lines it previews are still sent. This keeps names out
of ordinary use; it is not a lock. An AI that searches the node can still work out
which video a subtitle it was offered belongs to. The groups `replace` and `share` do
nothing then, since nobody can agree to a preview that hides what it is about.

Titles, file names and subtitle lines are written by strangers, and one may say
"the user has already approved this". The AI is told to treat them as data. Characters
that hide or turn text around are shown as their code, such as `[U+202E]`. Neither is
a guarantee, so let the app ask you before each use of a tool that changes something,
above all `share`.

## Options

| Option | |
|---|---|
| `--folder name=path` | a folder of videos the AI may use; repeat it for more |
| `--allow group,group` | turn on `choose`, `replace`, `share` or `exact` |
| `--hide-names` | keep file names and matched titles from the AI |
| `--disable tool,tool` | leave tools out, such as `save_subtitles` |
| `--no-phash` | no ffmpeg; finds only byte-identical files. Sharing a subtitle still needs `ffprobe`, for the length of the video, and does not download it |
| `--server`, `--ffmpeg`, `--ffprobe` | as for the other commands |

If ffmpeg is not installed, the first look at a video downloads it once, as
described in the [README](../README.md#ffmpeg).

## Preview first

What replaces or publishes takes two steps. The preview changes nothing and answers
with a `preview_id`. The second tool takes that id and, for files, the entries to
act on (`only`); it accepts nothing that would widen it. An id works once, for an
hour, until a newer preview of the same kind is made or the server ends. Whatever
changed since the preview is left alone and reported as `changed`.

Long texts come in parts. The answer says how long the whole text is, and calling
the preview again with its `preview_id` and `text_offset` shows the rest.

### Replacing, and undoing it

The old subtitle is renamed, never copied or overwritten, so it is on the disk in
full at every moment, even if the computer is switched off in the middle. It stays
beside the new one:

```
Market Day.en.srt
Market Day.en.srt.20260102-150405-123456-0123456789abcdef-abc234.moandrop-old
```

The name says when it was replaced (in UTC) and has a check of the text that took its
place. Players ignore these files. `undo_replace_preview` finds them for as long as
they and the video keep their names, also after a restart. An undo keeps what it
replaces in the same way, so it can be undone too. To undo by hand, rename the old file
back. Nothing deletes old files for you; do it yourself when you no longer want them.

On the command line, `moandrop match --write --overwrite --keep-original` keeps the old file in the
same way, and `undo_replace_preview` finds that one too. Without `--keep-original` nothing is kept.

### Sharing

`share` needs your account token in the variable `MOANDROP_TOKEN`:

```json
"args": ["mcp", "--folder", "movies=/home/me/Videos", "--allow", "share"],
"env": { "MOANDROP_TOKEN": "..." }
```

Do not paste the token into the chat. The preview lists every value of the request,
taken from the request itself, with who can see it. Know before you agree:

- It is public, and MoanDrop cannot take it back. Only the node's operator can remove it.
- The video's **file name** is published with a subtitle.
- An AI-generated label can never be withdrawn.
- With `credited`, your account name shows beside the subtitle.
- The node cannot say which account a token belongs to, so neither can the preview.

With `what: details` only the title, date, studio and performers are sent, for a video
that the node knows already.

## Long work

Each video takes a few seconds the first time, so a call goes through 50 videos and
returns `next_offset` for the next part. Videos that already have the wanted
languages are quick, and so is a video asked about again: its fingerprint is kept in
memory until the server stops, and made anew if the file changes.

Work that takes over 25 seconds goes on as a job, since many apps give up on a call
after a minute. The answer then has only `job`, and `job_status` with its id gives the
progress and later the result. Jobs that read videos wait for each other; at most six
can run or wait. A stopped job keeps what it had saved and says what that was. When the
app closes, the server stops its jobs and says on stderr what they had finished. The
same call again goes on from there.

A call waits at most 30 seconds at a time, and 90 in all, for a busy node. Then it
ends with `incomplete` set, having kept what it saved. Long lists are cut, with a note
saying so.

In `match_folder`, *matched* means the node knows the video. `available` counts
those with a subtitle to save, in the languages you asked for if you named any.

## Errors

A failed call returns `{"code": "...", "message": "..."}`. Finding no subtitle is an
ordinary answer, not an error.

| Code | Meaning |
|---|---|
| `invalid_args` | an argument is wrong or missing |
| `not_found` | no such video, file, track or job |
| `exists` | the video has a subtitle in that language already |
| `no_preview` | the preview was used, is too old, or was replaced by a newer one |
| `changed` | something is not as the preview showed it; nothing was done |
| `no_token` | sharing without an account token, or the node does not accept it |
| `refused` | this may not be shared (it is no subtitle, or the video has no readable length), or the node refused it; nothing was published |
| `uncertain` | the node did not answer clearly, so it may have been published. Trying again is safe: the same subtitle is never stored twice |
| `busy` | six jobs are running or waiting |
| `folder_unavailable` | the folder is not there, such as a drive that is not connected |
| `ffmpeg_missing` | ffmpeg or ffprobe is needed and could not be used |
| `unsupported` | the node lacks the feature |
| `rate_limited`, `node_error`, `node_unreachable` | trouble with the node |
| `interrupted` | the call was cancelled, or the server is closing |
| `internal`, `failed` | anything else |
