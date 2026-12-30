package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Anastylosis/MoanDrop/internal/core"
)

// What the server may do beyond looking and adding confident matches. Each
// group is off until the person who starts the server allows it, so an update
// never gives an existing setup more power.
const (
	groupChoose  = "choose"
	groupReplace = "replace"
	groupShare   = "share"
	groupExact   = "exact"
)

var mcpGroups = []string{groupChoose, groupReplace, groupShare, groupExact}

const (
	toolSearch         = "search_subtitles"
	toolPreview        = "preview_subtitle"
	toolStats          = "node_stats"
	toolTrending       = "trending"
	toolFolder         = "match_folder"
	toolVideo          = "match_video"
	toolSave           = "save_subtitles"
	toolJobStatus      = "job_status"
	toolStopJob        = "stop_job"
	toolChosen         = "save_chosen"
	toolReplacePreview = "replace_preview"
	toolReplace        = "replace_subtitle"
	toolUndoPreview    = "undo_replace_preview"
	toolUndo           = "undo_replace"
	toolSharePreview   = "share_preview"
	toolShare          = "share"
	toolExact          = "match_exact"
)

var mcpToolNames = []string{
	toolSearch, toolPreview, toolStats, toolTrending, toolFolder, toolVideo, toolSave, toolJobStatus, toolStopJob,
	toolChosen, toolReplacePreview, toolReplace, toolUndoPreview, toolUndo, toolSharePreview, toolShare, toolExact,
}

var toolGroups = map[string]string{
	toolChosen:         groupChoose,
	toolReplacePreview: groupReplace, toolReplace: groupReplace, toolUndoPreview: groupReplace, toolUndo: groupReplace,
	toolSharePreview: groupShare, toolShare: groupShare,
	toolExact: groupExact,
}

// previewOf names the tool without which another has nothing to act on.
var previewOf = map[string]string{toolReplace: toolReplacePreview, toolUndo: toolUndoPreview, toolShare: toolSharePreview}

// slowTools may answer with a job.
var slowTools = []string{toolFolder, toolVideo, toolSave, toolChosen, toolReplacePreview, toolReplace, toolUndoPreview, toolUndo, toolSharePreview, toolShare, toolExact}

func (c mcpConfig) allows(group string) bool { return slices.Contains(c.allow, group) }

// needsNames reports whether a group is useless when names are hidden: nobody
// can agree to a preview that does not show what it does.
func needsNames(group string) bool { return group == groupReplace || group == groupShare }

func (c mcpConfig) offers(tool string) bool {
	if slices.Contains(c.disable, tool) {
		return false
	}
	switch tool {
	case toolSearch, toolPreview, toolStats, toolTrending:
		return true
	case toolJobStatus:
		return slices.ContainsFunc(slowTools, c.offers)
	case toolStopJob:
		return c.offers(toolJobStatus)
	}
	if len(c.folders.names()) == 0 {
		return false
	}
	if p := previewOf[tool]; p != "" && !c.offers(p) {
		return false
	}
	group := toolGroups[tool]
	return group == "" || (c.allows(group) && (!c.hideNames || !needsNames(group)))
}

func (c mcpConfig) check() error {
	for _, name := range c.disable {
		if !slices.Contains(mcpToolNames, name) {
			return fmt.Errorf("--disable %q: want one of %s", name, strings.Join(mcpToolNames, ", "))
		}
	}
	for _, g := range c.allow {
		if !slices.Contains(mcpGroups, g) {
			return fmt.Errorf("--allow %q: want one of %s", g, strings.Join(mcpGroups, ", "))
		}
	}
	return nil
}

// notices say at start-up why something that was allowed is still missing.
func (c mcpConfig) notices() []string {
	var out []string
	if len(c.allow) > 0 && len(c.folders.names()) == 0 {
		out = append(out, "--allow does nothing without a --folder")
	}
	for _, g := range mcpGroups {
		if c.allows(g) && c.hideNames && needsNames(g) {
			out = append(out, fmt.Sprintf("--allow %s does nothing with --hide-names: nobody can agree to a preview that hides what it is about", g))
		}
	}
	if c.allows(groupShare) && !c.hideNames && c.token == "" {
		out = append(out, "--allow share needs an account token: set MOANDROP_TOKEN for this server")
	}
	return out
}

func (c mcpConfig) instructions() string {
	var b strings.Builder
	b.WriteString(mcpInstructions)
	if c.offers(toolJobStatus) {
		b.WriteString("\nWork that takes longer than half a minute goes on as a job: the answer then has job.id, and job_status gives the result.")
	}
	if len(previewsOffered(c)) > 0 {
		b.WriteString("\nTools that replace or publish act only on a preview: show the person what it lists, wait for their clear yes, then pass its preview_id.")
	}
	var off []string
	for _, x := range []struct{ tool, what string }{
		{toolChosen, "saving a doubtful match that the person picked: moandrop match <video> --write --track <id>"},
		{toolReplace, "replacing an existing subtitle: moandrop match <video> --write --track <id> --overwrite --keep-original, which keeps the old one under another name"},
		{toolShare, "publishing a subtitle or scene details: moandrop push <video> <subtitle>, or moandrop details <video>"},
		{toolExact, "searching with full fingerprints: moandrop match <video> --exact"},
	} {
		if !c.offers(x.tool) {
			off = append(off, "- "+x.what)
		}
	}
	if len(off) > 0 {
		b.WriteString("\nThis server does not do the following. The person can run the command, or read about --allow in docs/mcp.md:\n" + strings.Join(off, "\n"))
	}
	return b.String()
}

func previewsOffered(c mcpConfig) []string {
	var out []string
	for tool := range previewOf {
		if c.offers(tool) {
			out = append(out, tool)
		}
	}
	return out
}

// command is what a person can type to do the same. It has everything that
// makes it work like this server, except where ffmpeg is.
func (m *mcpServer) command(v mcpVideo, args ...string) string {
	video := "<video>"
	if !m.cfg.hideNames {
		// A name may start with a dash.
		video = core.ShellQuote("./" + v.rel)
	}
	words := append([]string{"moandrop", args[0], video}, args[1:]...)
	if m.cfg.noPhash && args[0] == "match" {
		words = append(words, "--no-phash")
	}
	if m.cfg.server != core.DefaultServerURL {
		words = append(words, "--server", core.ShellQuote(m.serverURL()))
	}
	return fmt.Sprintf("in the folder %q: %s", v.folder.name, strings.Join(words, " "))
}
