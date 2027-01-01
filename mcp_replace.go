package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/shared/previews"
)

func (m *mcpServer) addReplaceTools(s *mcp.Server, names string) {
	addSlowTool(s, m, &mcp.Tool{
		Name: toolReplacePreview,
		Description: "Show what replacing existing subtitles of one video would change: the text there now, and the text of the tracks that would take its place. Writes nothing. " +
			"The answer has a preview_id. Show the person both sides, and only when they clearly agree pass the id to " + toolReplace + ". For more of a long text, call this again with preview_id, entry and text_offset. " + names + untrustedNote,
		Annotations: readOnlyTool("Preview replacing a subtitle"),
	}, m.replacePreview)
	addSlowTool(s, m, &mcp.Tool{
		Name: toolReplace,
		Description: "Replace the subtitles that a " + toolReplacePreview + " lists, with the text it showed." + askFirstNote +
			" The old file is kept beside the new one, and " + toolUndoPreview + " finds it. A subtitle that changed since the preview is skipped." + untrustedNote,
		Annotations: &mcp.ToolAnnotations{Title: "Replace subtitles", DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, m.replace)
	addSlowTool(s, m, &mcp.Tool{
		Name: toolUndoPreview,
		Description: "List subtitles that " + toolReplace + " replaced, and show what bringing the old ones back would change. For a folder it lists the last replacement of each subtitle, for one video all of them. Writes nothing. " +
			"The answer has a preview_id for " + toolUndo + ", which acts on what this page lists. For more of a long text, call this again with preview_id, entry and text_offset. " + names + untrustedNote,
		Annotations: &mcp.ToolAnnotations{Title: "Preview undoing a replacement", ReadOnlyHint: true, DestructiveHint: ptr(false), OpenWorldHint: ptr(false)},
	}, m.undoPreview)
	addSlowTool(s, m, &mcp.Tool{
		Name: toolUndo,
		Description: "Bring back the old subtitles that an " + toolUndoPreview + " lists." + askFirstNote +
			" What is there now is kept in its turn, so this can be undone too. A subtitle that changed since the preview is skipped." + untrustedNote,
		Annotations: &mcp.ToolAnnotations{Title: "Undo replacing subtitles", DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(false)},
	}, m.undo)
}

// howToReplace says how an existing subtitle gets replaced.
func (m *mcpServer) howToReplace(v mcpVideo) string {
	if m.cfg.offers(toolReplace) {
		return "replace_preview shows what replacing it would change"
	}
	return "existing subtitles are not replaced here; to do it, the person can run, " +
		m.command(v, "match", "--write", "--overwrite", "--keep-original", "--track", "<id>") + " (it keeps the old one under another name)"
}

const (
	maxReplaceTracks = 20
	shortText        = 1500 // characters of each text in a list
	longText         = 8000 // and when one entry is asked for
)

// textFacts is one side of a replacement.
type textFacts struct {
	Bytes    int    `json:"bytes"`
	Modified string `json:"modified,omitempty"`
	textPart
}

func factsOf(text string, modified time.Time, offset, size int) *textFacts {
	f := &textFacts{Bytes: len(text), textPart: partOf(text, offset, size)}
	if !modified.IsZero() {
		f.Modified = modified.UTC().Format(time.RFC3339)
	}
	return f
}

type replaceEntry struct {
	Entry      string     `json:"entry" jsonschema:"what only in replace_subtitle takes"`
	Status     string     `json:"status" jsonschema:"replaces; or skipped, with the reason"`
	Reason     string     `json:"reason,omitempty"`
	File       string     `json:"file" jsonschema:"the subtitle file, inside the folder"`
	TrackID    int64      `json:"track_id"`
	Lang       string     `json:"lang"`
	LangNote   string     `json:"lang_note,omitempty"`
	MadeBy     string     `json:"made_by"`
	Kind       string     `json:"kind,omitempty"`
	Confidence string     `json:"confidence" jsonschema:"how sure it is that the new subtitle is for this video: exact, high, offer or none"`
	Evidence   []string   `json:"evidence"`
	Now        *textFacts `json:"now,omitempty" jsonschema:"the subtitle that is there, which would be kept under another name"`
	New        *textFacts `json:"new,omitempty" jsonschema:"what would take its place"`
}

type replacePreviewOutput struct {
	jobField
	PreviewID string         `json:"preview_id,omitempty"`
	ExpiresAt string         `json:"expires_at,omitempty"`
	Video     *videoRef      `json:"video,omitempty"`
	Entries   []replaceEntry `json:"entries"`
	Notes     []string       `json:"notes,omitempty"`
}

type replacePreviewInput struct {
	Folder   string  `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Path     string  `json:"path,omitempty" jsonschema:"the video's path inside the folder"`
	ID       string  `json:"id,omitempty" jsonschema:"the video's id from another result, instead of folder and path"`
	TrackIDs []int64 `json:"track_ids,omitempty" jsonschema:"the tracks to put in place, one per language, at most 20"`
	moreInput
}

// moreInput asks for more of a preview that was made before.
type moreInput struct {
	PreviewID  string `json:"preview_id,omitempty" jsonschema:"show more of this earlier preview instead of making one; goes only with entry and text_offset"`
	Entry      string `json:"entry,omitempty" jsonschema:"with preview_id: the entry whose text to show"`
	TextOffset int    `json:"text_offset,omitempty" jsonschema:"with preview_id: where in the text to go on, from next_text_offset"`
}

func (i moreInput) check(others bool) error {
	switch {
	case i.PreviewID != "" && others:
		return invalid("preview_id shows a preview as it was made and goes only with entry and text_offset; leave it out to make a new one")
	case i.PreviewID == "" && (i.Entry != "" || i.TextOffset != 0):
		return invalid("entry and text_offset need the preview_id of an earlier preview")
	case i.TextOffset < 0:
		return invalid("text_offset must not be negative")
	}
	return nil
}

// plannedReplace is one entry with everything needed to do it.
type plannedReplace struct {
	replaceEntry
	target   string // below root
	old, new string
	modified time.Time
}

type replacePlan struct {
	folder  mcpFolder
	root    string
	video   mcpVideo
	entries []plannedReplace
}

const (
	statusReplaces = "replaces"
	statusRestores = "restores"
	statusSkipped  = "skipped"
)

func (m *mcpServer) replacePreview(ctx context.Context, _ *mcp.CallToolRequest, in replacePreviewInput) (replacePreviewOutput, error) {
	if err := in.check(in.Folder != "" || in.Path != "" || in.ID != "" || in.TrackIDs != nil); err != nil {
		return replacePreviewOutput{}, err
	}
	if in.PreviewID != "" {
		p, err := previews.Look[replacePlan](m.previews, toolReplacePreview, in.PreviewID)
		if err != nil {
			return replacePreviewOutput{}, noPreview(toolReplacePreview)
		}
		return m.showReplace(p, in.moreInput)
	}
	if len(in.TrackIDs) == 0 || len(in.TrackIDs) > maxReplaceTracks {
		return replacePreviewOutput{}, invalid("track_ids must name 1 to %d tracks", maxReplaceTracks)
	}
	for i, id := range in.TrackIDs {
		if id <= 0 || slices.Contains(in.TrackIDs[:i], id) {
			return replacePreviewOutput{}, invalid("track_ids: %d is no track id, or is given twice", id)
		}
	}
	v, err := m.oneVideo(in.Folder, in.Path, in.ID)
	if err != nil {
		return replacePreviewOutput{}, err
	}
	unlock, err := m.lock(ctx)
	if err != nil {
		return replacePreviewOutput{}, err
	}
	defer unlock()
	p := replacePlan{folder: v.folder, video: v}
	if p.root, err = v.folder.root(); err != nil {
		return replacePreviewOutput{}, err
	}
	tracks, err := m.picked(ctx, progress(ctx), v, in.TrackIDs)
	if err != nil {
		return replacePreviewOutput{}, err
	}
	for i, t := range tracks {
		e, err := m.planReplace(p, t)
		if err != nil {
			return replacePreviewOutput{}, err
		}
		e.Entry = fmt.Sprintf("r%d", i+1)
		for _, before := range p.entries {
			if strings.EqualFold(before.target, e.target) && before.Status == statusReplaces {
				e.Status, e.Reason = statusSkipped, "entry "+before.Entry+" is for the same file; preview one of them at a time"
			}
		}
		p.entries = append(p.entries, e)
	}
	return m.showReplace(previews.Add(m.previews, toolReplacePreview, p), moreInput{})
}

func (m *mcpServer) planReplace(p replacePlan, t pickedTrack) (plannedReplace, error) {
	path := core.SidecarPath(p.video.path, t.Lang)
	if info, err := os.Lstat(path); err == nil {
		path = spelledOnDisk(path, info)
	}
	target, err := below(p.root, path)
	if err != nil {
		return plannedReplace{}, err
	}
	e := plannedReplace{target: target, new: t.Body, replaceEntry: replaceEntry{
		Status: statusReplaces, File: p.folder.named(p.root, path).rel, TrackID: t.id, Lang: t.Lang.Base, LangNote: langNote(t.Lang),
		MadeBy: madeBy(t.Generated, t.GeneratedSource), Kind: clip(t.kind, maxText), Confidence: t.confidence, Evidence: t.evidence,
	}}
	now, err := core.ReadText(p.root, target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		e.Status, e.Reason = statusSkipped, m.nothingThere(p, t)
	case errors.Is(err, core.ErrNotPlain):
		e.Status, e.Reason = statusSkipped, "what is there is a link or no plain file, which is never replaced"
	case err != nil:
		e.Status, e.Reason = statusSkipped, "the subtitle that is there cannot be read: "+m.clean(diskReason(err))
	default:
		e.old, e.modified = string(now.Data), now.Modified
		if e.old == e.new {
			e.Status, e.Reason = statusSkipped, "the subtitle that is there is the same already"
		}
	}
	return e, nil
}

// nothingThere says what is beside the video instead of the subtitle.
func (m *mcpServer) nothingThere(p replacePlan, t pickedTrack) string {
	s := "there is no such file to replace"
	var others []string
	if found, err := core.FindSidecars(p.video.path); err == nil {
		for _, c := range found {
			others = append(others, filepath.Base(c.Path))
		}
	}
	if len(others) > 0 {
		s += "; beside the video there is " + strings.Join(others[:min(len(others), maxListed)], ", ")
	}
	if m.cfg.offers(toolChosen) {
		return s + "; save_chosen would add this track as a new file"
	}
	return s + "; save_subtitles adds a " + t.Lang.Base + " subtitle if the match is sure"
}

func (m *mcpServer) showReplace(seen previews.Preview[replacePlan], more moreInput) (replacePreviewOutput, error) {
	p := seen.Value
	ref := m.ref(p.video)
	out := replacePreviewOutput{PreviewID: seen.ID, ExpiresAt: seen.Expires.UTC().Format(time.RFC3339), Video: &ref, Entries: []replaceEntry{}}
	acts := 0
	for _, e := range p.entries {
		if e.Status == statusReplaces {
			acts++
		}
		if more.Entry != "" && e.Entry != more.Entry {
			continue
		}
		size := shortText
		if more.Entry != "" {
			size = longText
		}
		if e.old != "" || !e.modified.IsZero() {
			e.Now = factsOf(e.old, e.modified, more.TextOffset, size)
		}
		e.New = factsOf(e.new, time.Time{}, more.TextOffset, size)
		out.Entries = append(out.Entries, e.replaceEntry)
	}
	if len(out.Entries) == 0 {
		return replacePreviewOutput{}, invalid("the preview has no entry %q", clip(more.Entry, 40))
	}
	out.Notes = append(out.Notes, fmt.Sprintf("%d of %d entries would replace a file; the old one is kept beside it as <name>.<time>%s", acts, len(p.entries), core.BackupExt))
	return out, nil
}

type applyInput struct {
	PreviewID string   `json:"preview_id" jsonschema:"the preview_id of the preview the person agreed to; it works once, for an hour"`
	Only      []string `json:"only,omitempty" jsonschema:"act on these entries of the preview alone"`
}

type applyResult struct {
	Entry  string `json:"entry"`
	File   string `json:"file"`
	Status string `json:"status" jsonschema:"replaced, restored, changed (somebody changed it since the preview, so it was left alone) or failed"`
	Reason string `json:"reason,omitempty"`
	KeptAs string `json:"kept_as,omitempty" jsonschema:"the file that now has what was there before"`
}

type applyOutput struct {
	jobField
	Counts     map[string]int `json:"counts" jsonschema:"entries by status"`
	Results    []applyResult  `json:"results"`
	Incomplete bool           `json:"incomplete,omitempty" jsonschema:"it was stopped before the other entries; what is listed is done"`
	Notes      []string       `json:"notes,omitempty"`
}

func (o *applyOutput) goesOn(s *jobStatus) {
	*o = applyOutput{jobField: jobField{Job: s}, Counts: map[string]int{}, Results: []applyResult{}}
}
func (o applyOutput) cutShort() bool { return o.Incomplete }
func (o applyOutput) achieved() string {
	return fmt.Sprintf("%d subtitle(s) were dealt with; the old ones are kept", len(o.Results))
}

const (
	statusReplaced = "replaced"
	statusRestored = "restored"
	statusChanged  = "changed"
	statusFailed   = "failed"
)

// apply does the entries one after the other and says what became of each.
func (m *mcpServer) apply(ctx context.Context, f mcpFolder, ids []string, claim *previews.Claim, good string, act func(id string) (file, kept string, err error)) (applyOutput, error) {
	if ctx.Err() != nil {
		claim.Back()
		return applyOutput{}, interrupted(ctx)
	}
	tell := progress(ctx)
	out := applyOutput{Counts: map[string]int{}, Results: []applyResult{}}
	for i, id := range ids {
		if ctx.Err() != nil {
			out.Incomplete = true
			out.Notes = append(out.Notes, fmt.Sprintf("stopped before %d of the entries", len(ids)-i))
			break
		}
		r := applyResult{Entry: id, Status: good}
		var err error
		r.File, r.KeptAs, err = act(id)
		switch {
		case errors.Is(err, core.ErrChanged):
			r.Status, r.Reason = statusChanged, "it is not what the preview showed any more, so it was left alone"
		case err != nil:
			r.Status, r.Reason = statusFailed, m.clean(diskReason(err))
		}
		if err != nil && r.KeptAs != "" {
			r.Reason += "; the subtitle that was there is in the file named by kept_as"
		}
		r.File, r.KeptAs = filepath.ToSlash(r.File), filepath.ToSlash(r.KeptAs)
		out.Counts[r.Status]++
		out.Results = append(out.Results, r)
		tell(float64(i+1), float64(len(ids)), fmt.Sprintf("%d of %d subtitles", i+1, len(ids)))
	}
	if out.Counts[good] > 0 {
		out.Notes = append(out.Notes, "undo_replace_preview lists what can be brought back in the folder "+f.name)
	}
	return out, nil
}

// rootOf checks that a folder still leads to where the preview looked.
func rootOf(f mcpFolder, was string) error {
	root, err := f.root()
	if err != nil {
		return err
	}
	if root != was {
		return &mcpError{Code: "changed", Message: "the folder leads somewhere else since the preview; make a new one"}
	}
	return nil
}

func (m *mcpServer) replace(ctx context.Context, _ *mcp.CallToolRequest, in applyInput) (applyOutput, error) {
	seen, err := previews.Look[replacePlan](m.previews, toolReplacePreview, in.PreviewID)
	if err != nil {
		return applyOutput{}, noPreview(toolReplacePreview)
	}
	p := seen.Value
	entries := map[string]plannedReplace{}
	var can []string
	for _, e := range p.entries {
		if entries[e.Entry] = e; e.Status == statusReplaces {
			can = append(can, e.Entry)
		}
	}
	ids, err := pickOnly(in.Only, can, can)
	if err != nil {
		return applyOutput{}, err
	}
	if err := rootOf(p.folder, p.root); err != nil {
		return applyOutput{}, err
	}
	_, claim, err := previews.Take[replacePlan](m.previews, toolReplacePreview, in.PreviewID)
	if err != nil {
		return applyOutput{}, noPreview(toolReplacePreview)
	}
	return m.apply(ctx, p.folder, ids, claim, statusReplaced, func(id string) (string, string, error) {
		e := entries[id]
		kept, err := core.ReplaceText(p.root, e.target, core.TextHash([]byte(e.old)), []byte(e.new))
		return e.target, kept, err
	})
}

type undoEntry struct {
	Entry       string     `json:"entry" jsonschema:"what only in undo_replace takes"`
	Status      string     `json:"status" jsonschema:"restores; or skipped, with the reason"`
	Reason      string     `json:"reason,omitempty"`
	File        string     `json:"file" jsonschema:"the subtitle file, inside the folder"`
	ReplacedAt  string     `json:"replaced_at"`
	Latest      bool       `json:"latest" jsonschema:"the last replacement of this file; older ones are brought back only when named in only"`
	EditedSince bool       `json:"edited_since,omitempty" jsonschema:"somebody changed the subtitle after it was put there"`
	Now         *textFacts `json:"now,omitempty" jsonschema:"what is there, which would be kept under another name; absent when the file is gone"`
	Back        *textFacts `json:"back,omitempty" jsonschema:"what would come back"`
}

type undoPreviewOutput struct {
	jobField
	PreviewID  string      `json:"preview_id,omitempty"`
	ExpiresAt  string      `json:"expires_at,omitempty"`
	Total      int         `json:"total" jsonschema:"replacements found"`
	NextOffset int         `json:"next_offset,omitempty" jsonschema:"pass as offset for a preview of the next ones"`
	Entries    []undoEntry `json:"entries"`
	Notes      []string    `json:"notes,omitempty"`
}

type undoPreviewInput struct {
	Folder    string `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Subfolder string `json:"subfolder,omitempty" jsonschema:"only this path inside the folder"`
	Path      string `json:"path,omitempty" jsonschema:"one video, as its path inside the folder"`
	ID        string `json:"id,omitempty" jsonschema:"one video, as its id from another result"`
	Limit     int    `json:"limit,omitempty" jsonschema:"entries in this preview, 1 to 50 (default 10)"`
	Offset    int    `json:"offset,omitempty" jsonschema:"next_offset of the previous call"`
	moreInput
}

type plannedUndo struct {
	undoEntry
	backup                   core.Backup
	now, back                string
	there                    bool
	nowModified, backWritten time.Time
}

type undoPlan struct {
	folder  mcpFolder
	root    string
	total   int
	next    int
	entries []plannedUndo
}

func (m *mcpServer) undoPreview(ctx context.Context, _ *mcp.CallToolRequest, in undoPreviewInput) (undoPreviewOutput, error) {
	if err := in.check(in.Folder != "" || in.Subfolder != "" || in.Path != "" || in.ID != "" || in.Limit != 0 || in.Offset != 0); err != nil {
		return undoPreviewOutput{}, err
	}
	if in.PreviewID != "" {
		p, err := previews.Look[undoPlan](m.previews, toolUndoPreview, in.PreviewID)
		if err != nil {
			return undoPreviewOutput{}, noPreview(toolUndoPreview)
		}
		return showUndo(p, in.moreInput)
	}
	one := in.Path != "" || in.ID != ""
	if one && in.Subfolder != "" {
		return undoPreviewOutput{}, invalid("give subfolder, or one video, not both")
	}
	var f mcpFolder
	var videos []mcpVideo
	if one {
		v, err := m.oneVideo(in.Folder, in.Path, in.ID)
		if err != nil {
			return undoPreviewOutput{}, err
		}
		f, videos = v.folder, []mcpVideo{v}
	} else {
		var err error
		if f, err = m.cfg.folders.get(in.Folder); err != nil {
			return undoPreviewOutput{}, err
		}
		progress(ctx)(0, 0, "looking through the folder")
		if videos, _, err = f.list(ctx, in.Subfolder); err != nil {
			return undoPreviewOutput{}, err
		}
	}
	p := undoPlan{folder: f}
	var err error
	if p.root, err = f.root(); err != nil {
		return undoPreviewOutput{}, err
	}
	found, err := backupsOf(ctx, p.root, videos)
	if err != nil {
		return undoPreviewOutput{}, err
	}
	latest := latestOnes(found)
	if !one {
		found = slices.DeleteFunc(found, func(b core.Backup) bool { return !latest[b.Path] })
	}
	p.total = len(found)
	from := min(max(in.Offset, 0), len(found))
	to := min(from+page(in.Limit, 10, 50), len(found))
	if to < len(found) {
		p.next = to
	}
	for i, b := range found[from:to] {
		if ctx.Err() != nil {
			return undoPreviewOutput{}, ctx.Err()
		}
		e := m.planUndo(p, b)
		e.Entry, e.Latest = fmt.Sprintf("u%d", i+1), latest[b.Path]
		p.entries = append(p.entries, e)
	}
	return showUndo(previews.Add(m.previews, toolUndoPreview, p), moreInput{})
}

// backupsOf lists what was replaced beside the videos, newest first.
func backupsOf(ctx context.Context, root string, videos []mcpVideo) ([]core.Backup, error) {
	byDir, seen := map[string][]core.Backup{}, map[string]bool{}
	var out []core.Backup
	for _, v := range videos {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		rel, err := below(root, v.path)
		if err != nil {
			continue
		}
		dir := filepath.Dir(rel)
		kept, ok := byDir[dir]
		if !ok {
			// A folder that cannot be read has nothing to offer.
			kept, _ = core.ReadBackups(root, dir)
			byDir[dir] = kept
		}
		for _, b := range kept {
			if !seen[b.Path] && b.BelongsTo(rel) {
				seen[b.Path] = true
				out = append(out, b)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b core.Backup) int { return b.At.Compare(a.At) })
	return out, nil
}

// latestOnes picks the last replacement of each file from a list that has the
// newest first. Names that differ only in case are one file.
func latestOnes(found []core.Backup) map[string]bool {
	latest, files := map[string]bool{}, map[string]bool{}
	for _, b := range found {
		if file := strings.ToLower(b.Target); !files[file] {
			files[file], latest[b.Path] = true, true
		}
	}
	return latest
}

func (m *mcpServer) planUndo(p undoPlan, b core.Backup) plannedUndo {
	e := plannedUndo{backup: b, undoEntry: undoEntry{
		Status: statusRestores, File: filepath.ToSlash(b.Target), ReplacedAt: b.At.Format(time.RFC3339),
	}}
	skip := func(reason string) plannedUndo {
		e.Status, e.Reason = statusSkipped, reason
		return e
	}
	back, err := core.ReadText(p.root, b.Path)
	if err != nil {
		return skip("the kept subtitle cannot be read: " + m.clean(diskReason(err)))
	}
	e.back, e.backWritten = string(back.Data), back.Modified
	now, err := core.ReadText(p.root, b.Target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return e
	case errors.Is(err, core.ErrNotPlain):
		return skip("what is there now is a link or no plain file, which is never replaced")
	case err != nil:
		return skip("the subtitle that is there now cannot be read: " + m.clean(diskReason(err)))
	}
	e.there, e.now, e.nowModified = true, string(now.Data), now.Modified
	e.EditedSince = !b.Replaced(now.Data)
	if e.now == e.back {
		return skip("the subtitle that is there is the same already")
	}
	return e
}

func showUndo(seen previews.Preview[undoPlan], more moreInput) (undoPreviewOutput, error) {
	p := seen.Value
	out := undoPreviewOutput{PreviewID: seen.ID, ExpiresAt: seen.Expires.UTC().Format(time.RFC3339), Total: p.total, NextOffset: p.next, Entries: []undoEntry{}}
	for _, e := range p.entries {
		if more.Entry != "" && e.Entry != more.Entry {
			continue
		}
		size := shortText
		if more.Entry != "" {
			size = longText
		}
		if e.there {
			e.Now = factsOf(e.now, e.nowModified, more.TextOffset, size)
		}
		if !e.backWritten.IsZero() {
			e.Back = factsOf(e.back, e.backWritten, more.TextOffset, size)
		}
		out.Entries = append(out.Entries, e.undoEntry)
	}
	if len(out.Entries) == 0 && more.Entry != "" {
		return undoPreviewOutput{}, invalid("the preview has no entry %q", clip(more.Entry, 40))
	}
	if p.total == 0 {
		out.Notes = append(out.Notes, "nothing was replaced here; only replacements by "+toolReplace+" can be undone, and only while the video keeps its name")
	}
	return out, nil
}

func (m *mcpServer) undo(ctx context.Context, _ *mcp.CallToolRequest, in applyInput) (applyOutput, error) {
	seen, err := previews.Look[undoPlan](m.previews, toolUndoPreview, in.PreviewID)
	if err != nil {
		return applyOutput{}, noPreview(toolUndoPreview)
	}
	p := seen.Value
	entries := map[string]plannedUndo{}
	var can, latest []string
	for _, e := range p.entries {
		if entries[e.Entry] = e; e.Status != statusRestores {
			continue
		}
		can = append(can, e.Entry)
		if e.Latest {
			latest = append(latest, e.Entry)
		}
	}
	ids, err := pickOnly(in.Only, can, latest)
	if err != nil {
		return applyOutput{}, err
	}
	files := map[string]string{}
	for _, id := range ids {
		file := strings.ToLower(entries[id].backup.Target)
		if other := files[file]; other != "" {
			return applyOutput{}, invalid("only: %s and %s are for the same file; name one of them", other, id)
		}
		files[file] = id
	}
	if err := rootOf(p.folder, p.root); err != nil {
		return applyOutput{}, err
	}
	_, claim, err := previews.Take[undoPlan](m.previews, toolUndoPreview, in.PreviewID)
	if err != nil {
		return applyOutput{}, noPreview(toolUndoPreview)
	}
	return m.apply(ctx, p.folder, ids, claim, statusRestored, func(id string) (string, string, error) {
		e := entries[id]
		now := ""
		if e.there {
			now = core.TextHash([]byte(e.now))
		}
		kept, err := core.RestoreText(p.root, e.backup, core.TextHash([]byte(e.back)), now)
		return e.backup.Target, kept, err
	})
}
