# moandrop for LLM agents

This directory lets an AI assistant run moandrop for you: see which videos have
subtitles, save the missing ones, share one of your own.

It holds one skill, [`skills/moandrop/`](skills/moandrop/SKILL.md), in the
[Agent Skills](https://agentskills.io) format: a `SKILL.md` file with a short header,
which Claude, OpenAI Codex, Grok Build and most open-source coding agents read.

The assistant needs a shell on a machine where `moandrop` is
[installed](../README.md#install). The skill makes it ask you before it
replaces a subtitle (`--overwrite`), saves an uncertain match, publishes something
(`push`, `details`) or sends full fingerprints (`--exact`).

Apps that support local MCP servers can use `moandrop mcp`, with or without the
skill. Unless you allow more, it only adds subtitles, and only in the folders you
name. See [mcp.md](../docs/mcp.md).

## Installing the skill

Run these in a copy of this repository, and start a new session afterwards.

| Assistant | Command |
|---|---|
| Claude Code | `mkdir -p ~/.claude/skills && cp -r llm/skills/moandrop ~/.claude/skills/` |
| OpenAI Codex | `mkdir -p ~/.agents/skills && cp -r llm/skills/moandrop ~/.agents/skills/` |
| Grok Build | `mkdir -p ~/.grok/skills && cp -r llm/skills/moandrop ~/.grok/skills/` |
| OpenCode | nothing more if it is installed for Claude Code or Codex, since it reads both folders; else `mkdir -p ~/.config/opencode/skills && cp -r llm/skills/moandrop ~/.config/opencode/skills/` |

Other agents that read `SKILL.md` folders take the same folder in their own place. For
one project only, use `.claude/skills` or `.agents/skills` inside it. The assistant
picks the skill up when you ask about its subject. To call it by name, type
`/moandrop` in Claude Code and Grok Build, or `$moandrop` in Codex.

**Claude desktop and claude.ai.** Zip the folder
(`cd llm/skills && zip -r moandrop.zip moandrop`) and upload it under Customize → Skills.
There it cannot run a program on your computer; it can only explain output that you
paste. In Claude desktop, the MCP server above does work.

## Local models

A model without an agent around it (Ollama, llama.cpp, vLLM, LM Studio) needs two things
from you:

1. A system prompt: the body of [`SKILL.md`](skills/moandrop/SKILL.md), everything
   below the second `---`.
2. A tool to call: [`tools.json`](tools.json) defines one function, `run_moandrop`, in
   OpenAI's function-calling format. Your program runs `moandrop` with the arguments
   the model asks for, as a list and never through a shell, and sends back stdout,
   stderr and the exit code.

Before running a call, check the arguments yourself: accept only a first argument that
is one of the commands, since anything else opens the window, and refuse `push`,
`details`, `--overwrite`, `--exact`, `--server` and `--token` unless you have confirmed
them with the person. Small models follow the skill's "ask first" rules less reliably
than large ones. Use a model trained for tool calling.

A test (`TestLLMDocs`) fails when something named in this directory stops existing.
