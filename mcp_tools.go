package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

// mcpTrack is a subtitle track with only what helps to choose one.
type mcpTrack struct {
	ID         int64  `json:"id"`
	Lang       string `json:"lang"`
	MadeBy     string `json:"made_by" jsonschema:"human, or how it is known to be machine-made"`
	Kind       string `json:"kind,omitempty"`
	Revision   string `json:"revision,omitempty"`
	CreditedTo string `json:"credited_to,omitempty"`
	Up         int    `json:"up"`
	Down       int    `json:"down"`
	Downloads  int64  `json:"downloads"`
}

// trackList turns tracks into results within the limits of one answer.
type trackList struct{ used, left int }

func (l *trackList) add(tracks []client.TrackSummary) []mcpTrack {
	n := min(len(tracks), maxListed, maxTracks-l.used)
	l.used += n
	l.left += len(tracks) - n
	out := make([]mcpTrack, 0, n)
	for _, t := range tracks[:n] {
		out = append(out, mcpTrack{
			ID: t.ID, Lang: clip(t.Lang, maxText), MadeBy: madeBy(t.Generated, t.GeneratedSource),
			Kind: clip(core.KindTag(t), maxText), Revision: core.RevisionLabel(t.Revision),
			CreditedTo: clip(t.CreditedTo, maxText), Up: t.Up, Down: t.Down, Downloads: t.Downloads,
		})
	}
	return out
}

func (l *trackList) note(notes []string) []string {
	if l.left == 0 {
		return notes
	}
	return append(notes, fmt.Sprintf("%d more subtitle(s) were left out to keep the answer short", l.left))
}

func madeBy(generated bool, source string) string {
	if !generated {
		return "human"
	}
	return clip(core.GeneratedLabel(generated, source), maxText)
}

func baseLangs(langs []string) ([]string, error) {
	var out []string
	for _, l := range langs {
		r, err := core.ResolveCaptionLang(strings.TrimSpace(l))
		if err != nil {
			return nil, invalid("%q is not a language code such as en or pt", l)
		}
		if !slices.Contains(out, r.Base) {
			out = append(out, r.Base)
		}
	}
	return out, nil
}

func (m *mcpServer) need(ctx context.Context, feature, message string) error {
	ok, err := core.HasFeature(ctx, m.client, feature)
	if err != nil {
		return err
	}
	if !ok {
		return &mcpError{Code: "unsupported", Message: message}
	}
	return nil
}

type searchInput struct {
	Query     string `json:"query" jsonschema:"title, studio or performer"`
	Lang      string `json:"lang,omitempty" jsonschema:"only releases with a subtitle in this language, such as en"`
	HumanOnly bool   `json:"human_only,omitempty" jsonschema:"leave out machine-generated subtitles"`
	Limit     int    `json:"limit,omitempty" jsonschema:"most releases to return, 1 to 500 (default 50)"`
	Offset    int    `json:"offset,omitempty" jsonschema:"releases to skip, for paging"`
}

type searchRelease struct {
	ReleaseID  int64      `json:"release_id"`
	Title      string     `json:"title,omitempty"`
	Studio     string     `json:"studio,omitempty"`
	Performers []string   `json:"performers,omitempty"`
	Tracks     []mcpTrack `json:"tracks"`
}

type searchOutput struct {
	Total      int             `json:"total"`
	Releases   []searchRelease `json:"releases"`
	NextOffset int             `json:"next_offset,omitempty"`
	Notes      []string        `json:"notes,omitempty"`
}

const maxQuery = 200

func (m *mcpServer) search(ctx context.Context, _ *mcp.CallToolRequest, in searchInput) (searchOutput, error) {
	q := strings.TrimSpace(in.Query)
	if q == "" || utf8.RuneCountInString(q) > maxQuery {
		return searchOutput{}, invalid("query must have 1 to %d characters", maxQuery)
	}
	lang := ""
	if in.Lang != "" {
		langs, err := baseLangs([]string{in.Lang})
		if err != nil {
			return searchOutput{}, err
		}
		lang = langs[0]
	}
	if err := m.need(ctx, core.FeatureSearch, core.SearchUnsupportedNotice); err != nil {
		return searchOutput{}, err
	}
	res, err := core.Search(ctx, m.client, q, lang, nil)
	if err != nil {
		return searchOutput{}, err
	}
	if in.HumanOnly {
		res = res.HideGenerated()
	}
	out := searchOutput{Total: len(res.Hits), Releases: []searchRelease{}}
	from := min(max(in.Offset, 0), len(res.Hits))
	to := min(from+page(in.Limit, 50, 500), len(res.Hits))
	var tracks trackList
	for _, h := range res.Hits[from:to] {
		out.Releases = append(out.Releases, searchRelease{
			ReleaseID: h.Release.ID, Title: clip(h.Release.Title, maxText), Studio: clip(h.Release.Studio, maxText),
			Performers: clipAll(h.Release.Performers, maxListed), Tracks: tracks.add(h.Tracks),
		})
	}
	out.Notes = tracks.note(out.Notes)
	if to < len(res.Hits) {
		out.NextOffset = to
	}
	if len(res.Hits) == 0 {
		out.Notes = append(out.Notes, core.NoSearchResultsMessage)
	} else {
		out.Notes = append(out.Notes, core.SearchSyncUnknown)
	}
	if res.Truncated {
		out.Notes = append(out.Notes, core.SearchTruncatedNote)
	}
	if res.Weak > 0 {
		out.Notes = append(out.Notes, core.SearchWeakNote(res.Weak))
	}
	if res.Hidden > 0 {
		out.Notes = append(out.Notes, core.HiddenGeneratedNote(res.Hidden))
	}
	return out, nil
}

type previewInput struct {
	TrackID    int64 `json:"track_id" jsonschema:"the id of a track from another tool"`
	ForRelease int64 `json:"for_release,omitempty" jsonschema:"for_release of the candidate the track came from, if it had one: shows the times as they would be for that video"`
}

type previewOutput struct {
	TrackID int64  `json:"track_id"`
	Lang    string `json:"lang"`
	MadeBy  string `json:"made_by"`
	Summary string `json:"summary"`
	Lines   string `json:"lines" jsonschema:"lines of the subtitle, with their times"`
}

func (m *mcpServer) preview(ctx context.Context, _ *mcp.CallToolRequest, in previewInput) (previewOutput, error) {
	if in.TrackID <= 0 || in.ForRelease < 0 {
		return previewOutput{}, invalid("track_id must be the id of a track")
	}
	if err := m.need(ctx, core.FeaturePreview, core.PreviewUnsupportedMessage); err != nil {
		return previewOutput{}, err
	}
	var p *client.Preview
	err := core.WithRetry429(ctx, nil, func() (perr error) {
		p, perr = m.client.PreviewTrack(ctx, in.TrackID, in.ForRelease)
		return perr
	})
	if err != nil {
		return previewOutput{}, err
	}
	return previewOutput{
		TrackID: in.TrackID, Lang: clip(p.Lang, maxText), MadeBy: madeBy(p.Generated, p.GeneratedSource),
		Summary: core.PreviewFacts(p, 0), Lines: clip(core.PreviewText(p, 0), 8000),
	}, nil
}

type statsOutput struct {
	Version        string           `json:"version"`
	Subtitles      int64            `json:"subtitles"`
	Videos         int64            `json:"videos"`
	DownloadsTotal int64            `json:"downloads_total"`
	GeneratedShare float64          `json:"generated_share" jsonschema:"part of the subtitles that is machine-made, 0 to 1"`
	Languages      map[string]int64 `json:"languages" jsonschema:"subtitles per language"`
}

func (m *mcpServer) stats(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (statsOutput, error) {
	v, err := m.client.Version(ctx)
	if err != nil {
		return statsOutput{}, err
	}
	if !slices.Contains(v.Features, core.FeatureStats) {
		return statsOutput{}, &mcpError{Code: "unsupported", Message: core.StatsUnsupportedMessage}
	}
	s, err := m.client.Stats(ctx)
	if err != nil {
		return statsOutput{}, err
	}
	out := statsOutput{
		Version: clip(v.Version, maxText), Subtitles: s.Tracks, Videos: s.Releases,
		DownloadsTotal: s.DownloadsTotal, GeneratedShare: s.GeneratedShare, Languages: commonest(s.Languages, maxTracks),
	}
	return out, nil
}

// commonest keeps the languages with the highest counts.
func commonest[N int | int64](counts map[string]N, most int) map[string]N {
	langs := slices.Collect(maps.Keys(counts))
	slices.SortFunc(langs, func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), strings.Compare(a, b))
	})
	out := map[string]N{}
	for _, l := range langs[:min(len(langs), most)] {
		out[clip(l, maxText)] = counts[l]
	}
	return out
}

// videoRef names one video: by path normally, by id under --hide-names, and
// by both when the name is not valid text, so the path would not find it.
type videoRef struct {
	Path string `json:"path,omitempty"`
	ID   string `json:"id,omitempty"`
}

func (m *mcpServer) ref(v mcpVideo) videoRef {
	if m.cfg.hideNames {
		return videoRef{ID: m.cfg.folders.id(v)}
	}
	if !utf8.ValidString(v.rel) {
		return videoRef{Path: strings.ToValidUTF8(v.rel, "\uFFFD"), ID: m.cfg.folders.id(v)}
	}
	return videoRef{Path: v.rel}
}

type videoInput struct {
	Folder    string `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Path      string `json:"path,omitempty" jsonschema:"the video's path inside the folder"`
	ID        string `json:"id,omitempty" jsonschema:"the video's id from another result, instead of folder and path"`
	HumanOnly bool   `json:"human_only,omitempty" jsonschema:"leave out machine-generated subtitles"`
}

type candidateOutput struct {
	ReleaseID  int64    `json:"release_id,omitempty"`
	Title      string   `json:"title,omitempty"`
	Studio     string   `json:"studio,omitempty"`
	Performers []string `json:"performers,omitempty"`
	Confidence string   `json:"confidence" jsonschema:"exact, high or offer; an offer is never saved automatically"`
	Evidence   []string `json:"evidence"`
	// ForRelease is what preview_subtitle needs to show a sibling's shifted times.
	ForRelease int64      `json:"for_release,omitempty"`
	Tracks     []mcpTrack `json:"tracks"`
}

const (
	decisionSure = "sure"
	decisionPick = "ambiguous"
	decisionNone = "nothing"
)

type videoOutput struct {
	jobField
	Video      videoRef          `json:"video"`
	Decision   string            `json:"decision,omitempty" jsonschema:"sure: save_subtitles would take the first candidate; ambiguous: the person has to pick; nothing: there is no subtitle to take"`
	Reason     string            `json:"reason,omitempty" jsonschema:"why it is not sure"`
	Candidates []candidateOutput `json:"candidates"`
	Notes      []string          `json:"notes,omitempty"`
}

// oneVideo refuses paths under --hide-names, or they could be tried out.
func (m *mcpServer) oneVideo(folder, path, id string) (mcpVideo, error) {
	if m.cfg.hideNames && path != "" {
		return mcpVideo{}, invalid("file names are hidden (--hide-names): use the id from match_folder instead of path")
	}
	return m.cfg.folders.video(folder, path, id)
}

func (m *mcpServer) matchVideo(ctx context.Context, req *mcp.CallToolRequest, in videoInput) (videoOutput, error) {
	return m.match(ctx, req, in, false)
}

func (m *mcpServer) match(ctx context.Context, req *mcp.CallToolRequest, in videoInput, exact bool) (videoOutput, error) {
	v, err := m.oneVideo(in.Folder, in.Path, in.ID)
	if err != nil {
		return videoOutput{}, err
	}
	unlock, err := m.lock(ctx)
	if err != nil {
		return videoOutput{}, err
	}
	defer unlock()

	tell := progress(ctx, req)
	fp, err := m.fingerprint(ctx, tell, v)
	if err != nil {
		return videoOutput{}, err
	}
	candidates, err := m.lookup(ctx, tell, v, fp, exact)
	if err != nil {
		return videoOutput{}, err
	}

	out := videoOutput{Video: m.ref(v), Candidates: []candidateOutput{}}
	if in.HumanOnly {
		var hidden int
		if candidates, hidden = core.HideGenerated(candidates); hidden > 0 {
			out.Notes = append(out.Notes, core.HiddenGeneratedNote(hidden))
		}
	}
	var tracks trackList
	for i, c := range candidates {
		if i == maxListed {
			out.Notes = append(out.Notes, fmt.Sprintf("only the best %d of %d candidates are shown", i, len(candidates)))
			break
		}
		o := candidateOutput{
			Confidence: c.Confidence, Evidence: evidence(c),
			ForRelease: core.ForRelease(c), Tracks: tracks.add(c.Release.Tracks),
		}
		// What the video is says as much as its name does.
		if !m.cfg.hideNames {
			o.ReleaseID, o.Title, o.Studio = c.Release.ID, clip(c.Release.Title, maxText), clip(c.Release.Studio, maxText)
			o.Performers = clipAll(c.Release.Performers, maxListed)
		}
		out.Candidates = append(out.Candidates, o)
	}
	out.Notes = tracks.note(out.Notes)
	switch _, sure := core.ConfidentMatch(candidates); {
	case len(candidates) == 0:
		out.Decision, out.Notes = decisionNone, append(out.Notes, core.NoMatchMessage, core.NoMatchCoverage)
		if fp.PHash == nil {
			out.Notes = append(out.Notes, core.NoPhashOnlyHint)
		}
		out.Notes = append(out.Notes, m.whereElse(v, fp, exact)...)
	case sure && len(candidates[0].Release.Tracks) > 0:
		out.Decision = decisionSure
	case sure && !slices.ContainsFunc(candidates, func(c core.Candidate) bool { return len(c.Release.Tracks) > 0 }):
		out.Decision, out.Reason = decisionNone, "the node knows this video, but has no subtitle for it"
	case sure:
		out.Decision, out.Reason = decisionPick, "the node has no subtitle for this exact video, only for other cuts of it"
		out.Notes = append(out.Notes, m.howToPick(v))
	default:
		out.Decision, out.Reason = decisionPick, core.WhyNotConfident(candidates)
		out.Notes = append(out.Notes, m.howToPick(v))
	}
	return out, nil
}

func evidence(c core.Candidate) []string {
	if e := core.EvidenceParts(c); e != nil {
		return e
	}
	return []string{}
}

// howToPick says how a doubtful match gets saved.
func (m *mcpServer) howToPick(v mcpVideo) string {
	if m.cfg.offers(toolChosen) {
		return "show the person the candidates; once they have picked a track, save_chosen saves it"
	}
	return "show the person the candidates; to save the track they pick, they can run, " + m.command(v, "match", "--write", "--track", "<id>")
}

// whereElse says where to look when nothing matched.
func (m *mcpServer) whereElse(v mcpVideo, fp core.Fingerprint, exact bool) []string {
	var out []string
	if m.cfg.offers(toolSearch) {
		out = append(out, "search_subtitles may find it by title, studio or performer")
	}
	switch {
	case exact || fp.PHash == nil:
	case m.cfg.offers(toolExact):
		out = append(out, "match_exact looks further, but tells the node the video's full fingerprints: ask the person first")
	default:
		out = append(out, "a wider search tells the node the video's full fingerprints; if the person wants that, they can run, "+m.command(v, "match", "--exact"))
	}
	return out
}

// fingerprint reads one video, or remembers it. The caller has the gate.
func (m *mcpServer) fingerprint(ctx context.Context, tell func(done, total float64, message string), v mcpVideo) (core.Fingerprint, error) {
	ffmpeg, ffprobe, err := m.tools(ctx, tell)
	if err != nil {
		return core.Fingerprint{}, err
	}
	tell(0, 0, core.FingerprintingMessage)
	fingerprint := m.cfg.fingerprint
	if fingerprint == nil {
		fingerprint = func(ctx context.Context, p string) (core.Fingerprint, error) {
			return core.FingerprintFile(ctx, ffmpeg, ffprobe, p)
		}
	}
	return m.cache.Wrap(fingerprint)(ctx, v.path)
}

func (m *mcpServer) lookup(ctx context.Context, tell func(done, total float64, message string), v mcpVideo, fp core.Fingerprint, exact bool) ([]core.Candidate, error) {
	var releases []client.Release
	err := core.WithRetry429(ctx, func(w time.Duration) { tell(0, 0, core.ServerBusyMessage(w)) }, func() (lerr error) {
		if exact {
			releases, lerr = m.client.LookupExact(ctx, fp.OSHash, fp.PHash, 8)
		} else {
			releases, lerr = m.client.LookupBuckets(ctx, fp.OSHash, fp.PHash)
		}
		return lerr
	})
	if err != nil {
		return nil, err
	}
	candidates := core.RankCandidates(releases, fp, exact)
	m.known.put(v.path, fp, exact, candidates)
	return candidates, nil
}

// tools resolves ffmpeg, saying so before a download that takes a while.
func (m *mcpServer) tools(ctx context.Context, tell func(done, total float64, message string)) (ffmpeg, ffprobe string, err error) {
	if m.cfg.noPhash || m.cfg.fingerprint != nil {
		return "", "", nil
	}
	if ffmpeg, ffprobe, err = core.FindFFmpeg(m.cfg.ffmpeg, m.cfg.ffprobe); err == nil {
		// A path the operator gave is taken as it is; check it here, or every
		// video fails on it one by one.
		for _, p := range []string{ffmpeg, ffprobe} {
			if _, err := exec.LookPath(p); err != nil {
				fmt.Fprintln(os.Stderr, "moandrop mcp:", err)
				return "", "", &mcpError{Code: "ffmpeg_missing", Message: "the ffmpeg or ffprobe this server was told to use cannot be run; check --ffmpeg and --ffprobe"}
			}
		}
		return ffmpeg, ffprobe, nil
	}
	tell(0, 0, "getting ffmpeg, which is downloaded once")
	ffmpeg, ffprobe, err = core.EnsureFFmpeg(ctx, m.cfg.ffmpeg, m.cfg.ffprobe)
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "moandrop mcp:", err)
		return "", "", &mcpError{Code: "ffmpeg_missing", Message: "ffmpeg is not installed and could not be downloaded; install it, or start the server with --no-phash for byte-identical matches only"}
	}
	return ffmpeg, ffprobe, err
}

type folderInput struct {
	Folder    string   `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Subfolder string   `json:"subfolder,omitempty" jsonschema:"only this path inside the folder"`
	Langs     []string `json:"langs,omitempty" jsonschema:"language codes; videos that already have subtitles in all of them are reported as already had and not examined"`
	HumanOnly bool     `json:"human_only,omitempty" jsonschema:"leave out machine-generated subtitles"`
	Limit     int      `json:"limit,omitempty" jsonschema:"videos to go through in this call, 1 to 500 (default 50)"`
	Offset    int      `json:"offset,omitempty" jsonschema:"next_offset of the previous call"`
}

type saveInput struct {
	Folder     string   `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Subfolder  string   `json:"subfolder,omitempty" jsonschema:"only this path inside the folder"`
	Path       string   `json:"path,omitempty" jsonschema:"one video, as its path inside the folder"`
	ID         string   `json:"id,omitempty" jsonschema:"one video, as its id from another result"`
	Langs      []string `json:"langs" jsonschema:"language codes to save, such as en"`
	HumanOnly  bool     `json:"human_only,omitempty" jsonschema:"leave out machine-generated subtitles"`
	PreferKind string   `json:"prefer_kind,omitempty" jsonschema:"when a language has several kinds: default, sdh, cc, forced or other"`
	Limit      int      `json:"limit,omitempty" jsonschema:"videos to go through in this call, 1 to 500 (default 50)"`
	Offset     int      `json:"offset,omitempty" jsonschema:"next_offset of the previous call"`
}

type batchRow struct {
	videoRef
	Status     core.BatchStatus `json:"status" jsonschema:"matched, written, already had, ambiguous, no match or error"`
	Detail     string           `json:"detail,omitempty"`
	ReleaseID  int64            `json:"release_id,omitempty"`
	Confidence string           `json:"confidence,omitempty"`
	Languages  []string         `json:"languages,omitempty" jsonschema:"languages the matched release has"`
	Written    int              `json:"written,omitempty" jsonschema:"subtitle files written"`
	Saved      []savedTrack     `json:"saved,omitempty" jsonschema:"what was written"`
	Candidates []batchCandidate `json:"candidates,omitempty" jsonschema:"when ambiguous: what it could not decide between; match_video has all of it"`
}

type savedTrack struct {
	Lang   string `json:"lang"`
	MadeBy string `json:"made_by" jsonschema:"human, or how it is known to be machine-made"`
}

// maxRowCandidates keeps a folder of doubtful videos readable.
const maxRowCandidates = 5

type batchCandidate struct {
	ReleaseID  int64    `json:"release_id,omitempty"`
	Title      string   `json:"title,omitempty"`
	Confidence string   `json:"confidence"`
	Evidence   []string `json:"evidence,omitempty"`
	Languages  []string `json:"languages,omitempty"`
}

func (m *mcpServer) rowCandidates(candidates []core.Candidate) []batchCandidate {
	var out []batchCandidate
	for _, c := range candidates[:min(len(candidates), maxRowCandidates)] {
		b := batchCandidate{Confidence: c.Confidence, Evidence: core.EvidenceParts(c)}
		for _, t := range c.Release.Tracks {
			if l := clip(t.Lang, maxText); !slices.Contains(b.Languages, l) && len(b.Languages) < maxListed {
				b.Languages = append(b.Languages, l)
			}
		}
		if !m.cfg.hideNames {
			b.ReleaseID, b.Title = c.Release.ID, clip(c.Release.Title, maxText)
		}
		out = append(out, b)
	}
	return out
}

type batchOutput struct {
	jobField
	Folder      string                   `json:"folder"`
	TotalVideos int                      `json:"total_videos"`
	Counts      map[core.BatchStatus]int `json:"counts" jsonschema:"videos of this call by status; matched means the node knows the video, which may still have no subtitle you want"`
	Available   *int                     `json:"available,omitempty" jsonschema:"match_folder: matched videos of this call with a subtitle to save, in one of langs if those were given"`
	Languages   map[string]int           `json:"languages" jsonschema:"videos of this call the node has subtitles for, by language"`
	Videos      []batchRow               `json:"videos"`
	NextOffset  int                      `json:"next_offset,omitempty" jsonschema:"pass as offset to go on; absent at the end, and when incomplete is true"`
	Incomplete  bool                     `json:"incomplete,omitempty" jsonschema:"the call stopped early: repeat it with the same offset"`
	Notes       []string                 `json:"notes,omitempty"`
}

func (o *batchOutput) goesOn(s *jobStatus) {
	*o = batchOutput{jobField: jobField{Job: s}, Counts: map[core.BatchStatus]int{}, Languages: map[string]int{}, Videos: []batchRow{}}
}

func (o batchOutput) cutShort() bool { return o.Incomplete }

func (o batchOutput) achieved() string {
	files := 0
	for _, r := range o.Videos {
		files += r.Written
	}
	return fmt.Sprintf("%d video(s) were done and %d subtitle(s) saved, which stay", len(o.Videos), files)
}

func (m *mcpServer) matchFolder(ctx context.Context, req *mcp.CallToolRequest, in folderInput) (batchOutput, error) {
	langs, err := baseLangs(in.Langs)
	if err != nil {
		return batchOutput{}, err
	}
	f, err := m.cfg.folders.get(in.Folder)
	if err != nil {
		return batchOutput{}, err
	}
	return m.batch(ctx, req, f, in.Subfolder, nil, in.Offset, in.Limit, core.BatchOptions{Langs: langs, HideGenerated: in.HumanOnly})
}

func (m *mcpServer) save(ctx context.Context, req *mcp.CallToolRequest, in saveInput) (batchOutput, error) {
	langs, err := baseLangs(in.Langs)
	if err != nil {
		return batchOutput{}, err
	}
	if len(langs) == 0 {
		return batchOutput{}, invalid("langs must name at least one language, such as en")
	}
	if in.PreferKind != "" && !slices.Contains(core.KindOrder, in.PreferKind) {
		return batchOutput{}, invalid("prefer_kind must be one of %s", strings.Join(core.KindOrder, ", "))
	}
	opts := core.BatchOptions{Langs: langs, HideGenerated: in.HumanOnly, PreferredKind: in.PreferKind, Write: true}
	if in.Path == "" && in.ID == "" {
		f, err := m.cfg.folders.get(in.Folder)
		if err != nil {
			return batchOutput{}, err
		}
		return m.batch(ctx, req, f, in.Subfolder, nil, in.Offset, in.Limit, opts)
	}
	if in.Subfolder != "" {
		return batchOutput{}, invalid("give subfolder, or one video, not both")
	}
	v, err := m.oneVideo(in.Folder, in.Path, in.ID)
	if err != nil {
		return batchOutput{}, err
	}
	return m.batch(ctx, req, v.folder, "", []mcpVideo{v}, 0, 1, opts)
}

// How long one call waits for a busy node: at a time, in total, and how often.
// A folder run in a terminal waits for hours; an app would have given up.
const (
	longWait  = 30 * time.Second
	totalWait = 90 * time.Second
	maxWaits  = 10
)

// batch goes through one part of a folder, or the given videos.
func (m *mcpServer) batch(ctx context.Context, req *mcp.CallToolRequest, f mcpFolder, sub string, videos []mcpVideo, offset, limit int, opts core.BatchOptions) (batchOutput, error) {
	unlock, err := m.lock(ctx)
	if err != nil {
		return batchOutput{}, err
	}
	defer unlock()

	out := batchOutput{
		Folder: f.name, Counts: map[core.BatchStatus]int{}, Languages: map[string]int{}, Videos: []batchRow{},
	}
	if videos == nil {
		var unreadable int
		if videos, unreadable, err = f.list(ctx, sub); err != nil {
			return batchOutput{}, err
		}
		if unreadable > 0 {
			out.Notes = append(out.Notes, fmt.Sprintf("%d folder(s) inside could not be read and were left out", unreadable))
		}
	}
	out.TotalVideos = len(videos)
	from := min(max(offset, 0), len(videos))
	to := min(from+page(limit, 50, 500), len(videos))
	part := videos[from:to]
	if to < len(videos) {
		out.NextOffset = to
	}
	if len(part) == 0 {
		return out, nil
	}

	tell := progress(ctx, req)
	ffmpeg, ffprobe, err := m.tools(ctx, tell)
	if err != nil {
		return batchOutput{}, err
	}
	paths := make([]string, len(part))
	for i, v := range part {
		paths[i] = v.path
	}
	busy := errors.New("the node is busy")
	bctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	done := 0
	if opts.Root, err = f.root(); err != nil {
		return batchOutput{}, err
	}
	opts.FFmpeg, opts.FFprobe, opts.Fingerprint, opts.Cache = ffmpeg, ffprobe, m.cfg.fingerprint, &m.cache
	opts.OnResult = func(core.BatchResult) {
		done++
		tell(float64(done), float64(len(part)), fmt.Sprintf("%d of %d videos", done, len(part)))
	}
	var waited time.Duration
	waits := 0
	opts.OnBusy = func(w time.Duration) {
		waited += w
		waits++
		if w > longWait || waited > totalWait || waits > maxWaits {
			cancel(busy)
			return
		}
		tell(float64(done), float64(len(part)), core.ServerBusyMessage(w))
	}
	sum := core.RunBatch(bctx, m.client, paths, opts)
	stopped := errors.Is(context.Cause(bctx), busy) || ctx.Err() != nil

	skipped := m.batchRows(&out, part, sum.Results, opts, stopped)
	if stopped {
		out.NextOffset, out.Incomplete = 0, true
		note := "stopped before %d video(s) were finished; the same call again skips what was saved"
		if ctx.Err() == nil {
			note = "the node asked to wait, so %d video(s) were not finished; try the same call again in a few minutes"
		}
		out.Notes = append(out.Notes, fmt.Sprintf(note, skipped))
	}
	return out, nil
}

// batchRows turns what became of the videos into rows, counts and notes. It
// returns how many were not finished.
func (m *mcpServer) batchRows(out *batchOutput, part []mcpVideo, results []core.BatchResult, opts core.BatchOptions, stopped bool) (skipped int) {
	available := 0
	ambiguous, had := -1, -1 // the last such video
	for i, r := range results {
		detail := m.detail(r)
		if stopped && errors.Is(r.Err, context.Canceled) {
			skipped++
			if len(r.Written) == 0 {
				continue
			}
			r.Status, detail = core.BatchWritten, "stopped before the other languages"
		}
		if r.Status == core.BatchAmbiguous {
			ambiguous = i
			detail = core.WhyNotConfident(r.Candidates)
		}
		if r.Status == core.BatchHad && opts.Write {
			had = i
		}
		if r.Status == core.BatchMatched {
			switch {
			case len(r.Langs) == 0:
				detail = "known, but only with subtitles for another cut; see match_video"
			case !hasAny(r.Langs, opts.Langs):
				detail = "known, but with no subtitle in the languages asked for"
			default:
				available++
			}
		}
		out.Counts[r.Status]++
		for _, l := range r.Langs {
			out.Languages[l]++
		}
		row := batchRow{
			videoRef: m.ref(part[i]), Status: r.Status, Detail: detail,
			Confidence: r.Confidence, Languages: clipAll(r.Langs, maxListed), Written: len(r.Written),
			Candidates: m.rowCandidates(r.Candidates),
		}
		for _, t := range r.Saved[:min(len(r.Saved), maxListed)] {
			row.Saved = append(row.Saved, savedTrack{Lang: clip(t.Lang, maxText), MadeBy: madeBy(t.Generated, t.GeneratedSource)})
		}
		if !m.cfg.hideNames {
			row.ReleaseID = r.ReleaseID
		}
		out.Videos = append(out.Videos, row)
	}
	out.Languages = commonest(out.Languages, maxListed)
	if !opts.Write {
		out.Available = &available
	}
	if ambiguous >= 0 {
		out.Notes = append(out.Notes, "ambiguous videos need the person's choice: match_video lists all candidates of one with their tracks; "+m.howToPick(part[ambiguous]))
	}
	if had >= 0 {
		out.Notes = append(out.Notes, m.howToReplace(part[had]))
	}
	return skipped
}

// hasAny reports whether the tags hold one of the wanted base languages; with
// none wanted, any will do.
func hasAny(tags, wanted []string) bool {
	return len(wanted) == 0 || slices.ContainsFunc(tags, func(tag string) bool {
		r, err := core.ResolveCaptionLang(tag)
		return err == nil && slices.Contains(wanted, r.Base)
	})
}

// detail is a row's explanation without this computer's paths.
func (m *mcpServer) detail(r core.BatchResult) string {
	switch {
	case r.Status == core.BatchWritten || r.Status == core.BatchMatched:
		return ""
	case m.cfg.hideNames && r.ReleaseID != 0 && r.Status == core.BatchNoMatch && r.Detail != core.OnlyGeneratedNote:
		return "known, but with no subtitle in the languages asked for"
	case r.Status == core.BatchError && unreachable(r.Err):
		return noNode
	case r.Status == core.BatchError && m.cfg.hideNames:
		if status, answered := client.StatusCode(r.Err); answered {
			return fmt.Sprintf("the node answered with HTTP %d", status)
		}
		return "could not be processed"
	}
	return m.clean(r.Detail)
}
