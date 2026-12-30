package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/hash"
)

func (m *mcpServer) addChooseTools(s *mcp.Server, names string) {
	addSlowTool(s, m, &mcp.Tool{
		Name: toolChosen,
		Description: "Save the subtitle that the person picked beside a video, as <video name>.<language>.srt. For a video that save_subtitles calls ambiguous, or a track from search_subtitles. " +
			"Call it only for a track that the person chose after seeing how sure the match is. It never replaces an existing subtitle. " + names + untrustedNote,
		Annotations: &mcp.ToolAnnotations{Title: "Save the picked subtitle", DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(true)},
	}, m.saveChosen)
	addSlowTool(s, m, &mcp.Tool{
		Name: toolExact,
		Description: "match_video with a wider search, for a video that matched nothing. It sends the node the video's full fingerprints, which say exactly which video the person has; match_video sends only parts of them. " +
			"Ask the person first. Writes nothing. " + names + untrustedNote,
		// It changes nothing, but tells something that cannot be taken back, so
		// apps should not treat it like the ordinary lookup.
		Annotations: &mcp.ToolAnnotations{Title: "Search with full fingerprints", DestructiveHint: ptr(false), IdempotentHint: true, OpenWorldHint: ptr(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in videoInput) (videoOutput, error) {
		return m.match(ctx, req, in, true)
	})
}

// knownMatches remembers what the node said about the videos looked at last,
// so that a track picked from an answer keeps the facts it was shown with.
type knownMatches struct {
	mu   sync.Mutex
	seen map[string]knownMatch
}

type knownMatch struct {
	oshash        hash.OSHash
	usual, widely []core.Candidate // the last answers to either lookup
}

const maxKnown = 200

func (k *knownMatches) put(path string, fp core.Fingerprint, exact bool, candidates []core.Candidate) {
	k.mu.Lock()
	defer k.mu.Unlock()
	x, ok := k.seen[path]
	if k.seen == nil || (!ok && len(k.seen) >= maxKnown) {
		k.seen = map[string]knownMatch{}
	}
	if x.oshash != fp.OSHash {
		x = knownMatch{oshash: fp.OSHash}
	}
	if exact {
		x.widely = candidates
	} else {
		x.usual = candidates
	}
	k.seen[path] = x
}

func (k *knownMatches) get(path string, fp core.Fingerprint) []core.Candidate {
	k.mu.Lock()
	defer k.mu.Unlock()
	if x, ok := k.seen[path]; ok && x.oshash == fp.OSHash {
		return slices.Concat(x.usual, x.widely)
	}
	return nil
}

// pickedTrack is a downloaded track with how it relates to a video.
type pickedTrack struct {
	core.FetchedTrack
	id         int64
	confidence string
	evidence   []string
	kind       string
}

const (
	confidenceNone = "none"
	notAMatch      = "this track is not among the matches of the video, so it may be for another one; its sync is unknown"
)

// picked downloads tracks, each timed for the video if the node can do that.
// The caller has the gate.
func (m *mcpServer) picked(ctx context.Context, tell func(done, total float64, message string), v mcpVideo, ids []int64) ([]pickedTrack, error) {
	fp, err := m.fingerprint(ctx, tell, v)
	if err != nil {
		return nil, err
	}
	candidates, fresh := m.known.get(v.path, fp), false
	var out []pickedTrack
	for i, id := range ids {
		cand, t, ok := core.FindTrack(candidates, id)
		if !ok && !fresh {
			if candidates, err = m.lookup(ctx, tell, v, fp, false); err != nil {
				return nil, err
			}
			fresh = true
			cand, t, ok = core.FindTrack(candidates, id)
		}
		p := pickedTrack{id: id, confidence: confidenceNone, evidence: []string{notAMatch}}
		var forRelease int64
		if ok {
			p.confidence, p.evidence, p.kind, forRelease = cand.Confidence, evidence(cand), core.KindTag(t), core.ForRelease(cand)
		}
		tell(float64(i), float64(len(ids)), "downloading")
		err := core.WithRetry429(ctx, func(w time.Duration) { tell(0, 0, core.ServerBusyMessage(w)) }, func() (derr error) {
			p.FetchedTrack, derr = core.FetchTrack(ctx, m.client, id, forRelease, t.Lang)
			return derr
		})
		if err != nil {
			return nil, err
		}
		if len(p.Body) > core.MaxTrackBytes || !core.HasCues(p.Body) {
			return nil, &mcpError{Code: "node_error", Message: fmt.Sprintf("what the node has as track %d is no usable subtitle", id)}
		}
		out = append(out, p)
	}
	return out, nil
}

func langNote(l core.CaptionLang) string {
	if !l.Normalized {
		return ""
	}
	return fmt.Sprintf("%s is stored as %s: the names of subtitle files take bare language codes", l.Original, l.Base)
}

type chosenInput struct {
	Folder  string `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Path    string `json:"path,omitempty" jsonschema:"the video's path inside the folder"`
	ID      string `json:"id,omitempty" jsonschema:"the video's id from another result, instead of folder and path"`
	TrackID int64  `json:"track_id" jsonschema:"the track the person picked, from match_video or search_subtitles"`
}

type chosenOutput struct {
	jobField
	Video      videoRef `json:"video"`
	File       string   `json:"file,omitempty" jsonschema:"the file that was written, inside the folder"`
	Lang       string   `json:"lang,omitempty"`
	MadeBy     string   `json:"made_by,omitempty"`
	Confidence string   `json:"confidence,omitempty" jsonschema:"exact, high or offer; none when the track is not among the video's matches"`
	Evidence   []string `json:"evidence,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

func (o chosenOutput) cutShort() bool   { return false }
func (o chosenOutput) achieved() string { return "the subtitle was saved" }

func (m *mcpServer) saveChosen(ctx context.Context, req *mcp.CallToolRequest, in chosenInput) (chosenOutput, error) {
	if in.TrackID <= 0 {
		return chosenOutput{}, invalid("track_id must be the id of a track")
	}
	v, err := m.oneVideo(in.Folder, in.Path, in.ID)
	if err != nil {
		return chosenOutput{}, err
	}
	unlock, err := m.lock(ctx)
	if err != nil {
		return chosenOutput{}, err
	}
	defer unlock()
	root, err := v.folder.root()
	if err != nil {
		return chosenOutput{}, err
	}
	got, err := m.picked(ctx, progress(ctx, req), v, []int64{in.TrackID})
	if err != nil {
		return chosenOutput{}, err
	}
	t := got[0]
	path, err := core.AddSubtitle(root, v.path, t.Lang, t.Body)
	if errors.Is(err, core.ErrSidecarExists) {
		return chosenOutput{}, &mcpError{Code: "exists", Message: fmt.Sprintf("the video already has a subtitle file for %s; ", t.Lang.Base) + m.howToReplace(v)}
	}
	if err != nil {
		return chosenOutput{}, err
	}
	out := chosenOutput{Video: m.ref(v), Lang: t.Lang.Base, MadeBy: madeBy(t.Generated, t.GeneratedSource), Confidence: t.confidence, Evidence: t.evidence}
	if !m.cfg.hideNames {
		out.File = v.folder.named(root, path).rel
	}
	if n := langNote(t.Lang); n != "" {
		out.Notes = append(out.Notes, n)
	}
	return out, nil
}

type trendingInput struct {
	Days  int `json:"days,omitempty" jsonschema:"downloads of the last so many days, 1 to 90 (default: the node's)"`
	Limit int `json:"limit,omitempty" jsonschema:"most releases to return, 1 to 100 (default: the node's)"`
}

type trendingRelease struct {
	ReleaseID  int64    `json:"release_id"`
	Title      string   `json:"title,omitempty"`
	Studio     string   `json:"studio,omitempty"`
	Performers []string `json:"performers,omitempty"`
	Languages  []string `json:"languages,omitempty"`
	Downloads  int64    `json:"downloads"`
	URL        string   `json:"url"`
}

type trendingOutput struct {
	Heading  string            `json:"heading"`
	Releases []trendingRelease `json:"releases" jsonschema:"most downloaded first"`
	Notes    []string          `json:"notes,omitempty"`
}

func (m *mcpServer) trending(ctx context.Context, _ *mcp.CallToolRequest, in trendingInput) (trendingOutput, error) {
	if in.Days < 0 || in.Days > 90 || in.Limit < 0 || in.Limit > 100 {
		return trendingOutput{}, invalid("days must be 1 to 90 and limit 1 to 100")
	}
	if err := m.need(ctx, core.FeatureTrending, core.TrendingUnsupportedMessage); err != nil {
		return trendingOutput{}, err
	}
	items, err := m.client.Trending(ctx, in.Days, in.Limit)
	if err != nil {
		return trendingOutput{}, err
	}
	out := trendingOutput{Heading: core.TrendingHeading(in.Days), Releases: []trendingRelease{}}
	items = items[:min(len(items), 100)]
	for i, row := range core.TrendingRows(items) {
		r := items[i].Release
		out.Releases = append(out.Releases, trendingRelease{
			ReleaseID: r.ID, Title: clip(row.Label, maxText), Studio: clip(r.Studio, maxText),
			Performers: clipAll(r.Performers, maxListed), Languages: clipAll(row.Languages, maxListed),
			Downloads: row.Downloads, URL: core.ReleaseURL(m.serverURL(), r.ID),
		})
	}
	if len(items) == 0 {
		out.Notes = append(out.Notes, core.TrendingEmptyMessage)
	}
	return out, nil
}

// below is a path under root as os.Root takes it.
func below(root, path string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errNotFound
	}
	return rel, nil
}

// diskReason words why a file could not be read or written, without its path.
func diskReason(err error) string {
	var p *fs.PathError
	if errors.As(err, &p) {
		return p.Err.Error()
	}
	var l *os.LinkError
	if errors.As(err, &l) {
		return l.Err.Error()
	}
	return err.Error()
}
