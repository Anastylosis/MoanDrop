package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
)

// BatchLookupVideos is the videos per lookup: 6 bucket entries each, server takes 100 per request.
const BatchLookupVideos = 16

// BatchStatus is a video's outcome.
type BatchStatus string

// Batch outcomes.
const (
	BatchWritten   BatchStatus = "written"
	BatchHad       BatchStatus = "already had"
	BatchMatched   BatchStatus = "matched"
	BatchAmbiguous BatchStatus = "ambiguous"
	BatchNoMatch   BatchStatus = "no match"
	BatchError     BatchStatus = "error"
)

// BatchResult is one video's outcome.
type BatchResult struct {
	Path       string                `json:"path"`
	Status     BatchStatus           `json:"status"`
	Detail     string                `json:"detail,omitempty"`
	ReleaseID  int64                 `json:"release_id,omitempty"`
	Confidence string                `json:"confidence,omitempty"`
	Written    []string              `json:"written,omitempty"`
	Saved      []client.TrackSummary `json:"-"`              // the tracks of Written
	Kept       []string              `json:"kept,omitempty"` // replaced sidecars, with KeepOriginal
	// Langs are the languages the matched release has, for callers that list them.
	Langs []string `json:"-"`
	// Candidates are those an ambiguous video could not be decided between.
	Candidates []Candidate `json:"-"`
	Err        error       `json:"-"`
}

// Line renders the result.
func (r BatchResult) Line() string {
	s := fmt.Sprintf("%-11s %s", r.Status, r.Path)
	if r.Detail != "" {
		s += "  (" + r.Detail + ")"
	}
	return s
}

// Unmatched is true when the lookup found nothing, as opposed to a release lacking the wanted language.
func (r BatchResult) Unmatched() bool { return r.Status == BatchNoMatch && r.ReleaseID == 0 }

// BatchSummary tallies a batch.
type BatchSummary struct {
	Results []BatchResult
	Counts  map[BatchStatus]int
}

// Line renders the tally.
func (s BatchSummary) Line(write bool) string {
	order := []BatchStatus{BatchWritten, BatchHad, BatchAmbiguous, BatchNoMatch, BatchError}
	if !write {
		order = []BatchStatus{BatchMatched, BatchHad, BatchAmbiguous, BatchNoMatch, BatchError}
	}
	parts := make([]string, 0, len(order))
	for _, st := range order {
		parts = append(parts, fmt.Sprintf("%d %s", s.Counts[st], st))
	}
	return fmt.Sprintf("%d videos: %s", len(s.Results), strings.Join(parts, ", "))
}

// Unmatched lists the videos that matched no release.
func (s BatchSummary) Unmatched() []string {
	var out []string
	for _, r := range s.Results {
		if r.Unmatched() {
			out = append(out, r.Path)
		}
	}
	return out
}

// ExitCode is the process exit code.
func (s BatchSummary) ExitCode() int {
	switch {
	case s.Counts[BatchError] > 0:
		return 1
	case s.Counts[BatchWritten]+s.Counts[BatchMatched]+s.Counts[BatchHad] == 0:
		return 2
	}
	return 0
}

// BatchOptions configures RunBatch.
type BatchOptions struct {
	Langs         []string
	AllLangs      bool
	Write         bool
	Overwrite     bool
	KeepOriginal  bool // with Overwrite: what is replaced stays under another name
	HideGenerated bool
	PreferredKind string // breaks ties within a language; "" for none
	Jobs          int
	// Root, when set, is a folder no write may leave, also through a link put
	// there during the run. It only works for new files, without Overwrite.
	Root            string
	FFmpeg, FFprobe string
	Fingerprint     func(ctx context.Context, path string) (Fingerprint, error)
	Cache           *FingerprintCache // may be nil
	// Called once per video, never concurrently.
	OnResult func(BatchResult)
	// Called before each wait for the server, never concurrently.
	OnBusy func(wait time.Duration)
}

// ConfidentMatch never auto-writes offers or ties at the top tier.
func ConfidentMatch(candidates []Candidate) (Candidate, bool) {
	if len(candidates) == 0 || candidates[0].Confidence == ConfidenceOffer {
		return Candidate{}, false
	}
	if len(candidates) > 1 && candidates[1].Confidence == candidates[0].Confidence {
		return Candidate{}, false
	}
	return candidates[0], true
}

// WhyNotConfident says why ConfidentMatch decided nothing, "" if it did.
func WhyNotConfident(candidates []Candidate) string {
	if len(candidates) == 0 {
		return NoMatchMessage
	}
	if candidates[0].Confidence == ConfidenceOffer {
		return "only possible matches: subtitles made for another cut, or a looser likeness"
	}
	same := 0
	for _, c := range candidates {
		if c.Confidence == candidates[0].Confidence {
			same++
		}
	}
	if same > 1 {
		return fmt.Sprintf("%d releases match equally well (%s), so none is better than the others", same, candidates[0].Confidence)
	}
	return ""
}

// FindTrack finds a track among the candidates, in the best one that has it.
func FindTrack(candidates []Candidate, trackID int64) (Candidate, client.TrackSummary, bool) {
	for _, c := range candidates {
		for _, t := range c.Release.Tracks {
			if t.ID == trackID {
				return c, t, true
			}
		}
	}
	return Candidate{}, client.TrackSummary{}, false
}

type fpResult struct {
	idx int
	fp  Fingerprint
	err error
}

// fingerprintSafely keeps one file that panics the decoder from ending a run
// over thousands: the workers are goroutines, which nothing else recovers.
func fingerprintSafely(ctx context.Context, fn func(context.Context, string) (Fingerprint, error), path string) (fp Fingerprint, err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "moandrop: fingerprinting %s panicked: %v\n", path, r)
			fp, err = Fingerprint{}, errors.New("this video could not be fingerprinted")
		}
	}()
	return fn(ctx, path)
}

// RunBatch runs a folder batch.
func RunBatch(ctx context.Context, c *client.Client, videos []string, opts BatchOptions) BatchSummary {
	if opts.Jobs < 1 {
		opts.Jobs = 2
	}
	fingerprint := opts.Fingerprint
	if fingerprint == nil {
		fingerprint = func(ctx context.Context, p string) (Fingerprint, error) {
			// One frame at a time: Jobs videos run at once already.
			return fingerprintFile(ctx, opts.FFmpeg, opts.FFprobe, p, 1, nil)
		}
	}
	fingerprint = opts.Cache.Wrap(fingerprint)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make([]*BatchResult, len(videos))
	var abort error
	finish := func(i int, r BatchResult) {
		r.Path = videos[i]
		results[i] = &r
		if opts.OnResult != nil {
			opts.OnResult(r)
		}
	}
	fail := func(i int, err error) {
		finish(i, BatchResult{Status: BatchError, Err: ExplainError(err), Detail: ExplainError(err).Error()})
	}

	var todo []int
	for i, v := range videos {
		if !opts.Overwrite && HasSidecarFor(v, opts.Langs) {
			finish(i, BatchResult{Status: BatchHad, Detail: "sidecar already exists"})
			continue
		}
		todo = append(todo, i)
	}

	jobs := make(chan int)
	out := make(chan fpResult, opts.Jobs)
	var wg sync.WaitGroup
	for w := 0; w < opts.Jobs; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					continue
				}
				fp, err := fingerprintSafely(ctx, fingerprint, videos[i])
				out <- fpResult{idx: i, fp: fp, err: err}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, i := range todo {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(out) }()

	retry := &batchRetry{onWait: opts.OnBusy}
	var pending []fpResult
	flush := func() {
		if len(pending) == 0 {
			return
		}
		batch := pending
		pending = nil
		if abort != nil {
			return
		}
		keys := make([]client.SceneKeys, len(batch))
		for k, p := range batch {
			keys[k] = client.SceneKeys{OSHash: p.fp.OSHash, PHash: p.fp.PHash}
		}
		var perScene [][]client.Release
		err := retry.do(ctx, func() (lerr error) {
			perScene, lerr = c.LookupBucketsBatch(ctx, keys)
			return lerr
		})
		if err != nil {
			if errors.Is(err, errServerGone) || ctx.Err() != nil {
				abort = err
				cancel()
				return
			}
			for _, p := range batch {
				fail(p.idx, err)
			}
			return
		}
		for k, p := range batch {
			if abort != nil {
				return
			}
			finish(p.idx, resolveOne(ctx, c, videos[p.idx], p.fp, perScene[k], opts, retry, &abort, cancel))
		}
	}

	for r := range out {
		if r.err != nil {
			fail(r.idx, r.err)
			continue
		}
		pending = append(pending, r)
		if len(pending) >= BatchLookupVideos {
			flush()
		}
	}
	flush()

	if abort == nil && ctx.Err() != nil {
		abort = ctx.Err()
	}
	if abort == nil {
		abort = errors.New("not processed")
	}
	sum := BatchSummary{Counts: map[BatchStatus]int{}}
	for i, r := range results {
		if r == nil {
			fail(i, abort)
			r = results[i]
		}
		sum.Results = append(sum.Results, *r)
		sum.Counts[r.Status]++
	}
	return sum
}

func isRateLimited(err error) bool {
	status, ok := client.StatusCode(err)
	return ok && status == http.StatusTooManyRequests
}

func trackLangs(tracks []client.TrackSummary) []string {
	var out []string
	for _, t := range tracks {
		if !slices.Contains(out, t.Lang) {
			out = append(out, t.Lang)
		}
	}
	slices.Sort(out)
	return out
}

func (o BatchOptions) existing() Existing {
	switch {
	case !o.Overwrite:
		return RefuseExisting
	case o.KeepOriginal:
		return KeepOriginal
	}
	return ReplaceExisting
}

func resolveOne(ctx context.Context, c *client.Client, video string, fp Fingerprint, releases []client.Release, opts BatchOptions, retry *batchRetry, abort *error, cancel context.CancelFunc) BatchResult {
	candidates := RankCandidates(releases, fp, false)
	if len(candidates) == 0 {
		return BatchResult{Status: BatchNoMatch}
	}
	if opts.HideGenerated {
		first := candidates[0].Release.ID
		if candidates, _ = HideGenerated(candidates); len(candidates) == 0 {
			return BatchResult{Status: BatchNoMatch, ReleaseID: first, Detail: OnlyGeneratedNote}
		}
	}
	top, ok := ConfidentMatch(candidates)
	if !ok {
		return BatchResult{Status: BatchAmbiguous, Detail: fmt.Sprintf("%d candidates; run match on this file to choose", len(candidates)), Candidates: candidates}
	}
	res := BatchResult{ReleaseID: top.Release.ID, Confidence: top.Confidence, Langs: trackLangs(top.Release.Tracks)}
	if !opts.Write {
		res.Status = BatchMatched
		res.Detail = fmt.Sprintf("release %d, %s", top.Release.ID, top.Confidence)
		return res
	}

	tracks := append([]client.TrackSummary(nil), top.Release.Tracks...)
	SortTracksByPreference(tracks, opts.Langs, opts.PreferredKind)
	selected := SelectTracks(tracks, opts.Langs, opts.AllLangs)
	if len(selected) == 0 {
		res.Status = BatchNoMatch
		res.Detail = fmt.Sprintf("release %d has no track in %s", top.Release.ID, strings.Join(opts.Langs, ", "))
		return res
	}
	forRelease := ForRelease(top)
	had := 0
	for _, t := range selected {
		var d DownloadResult
		err := retry.do(ctx, func() (derr error) {
			if opts.Root != "" && !opts.Overwrite {
				d, derr = addTrack(ctx, c, opts.Root, video, t.ID, forRelease, t.Lang)
				return derr
			}
			d, derr = SaveTrack(ctx, c, video, t.ID, forRelease, t.Lang, opts.existing())
			return derr
		})
		switch {
		case errors.Is(err, ErrSidecarExists):
			had++
		case err != nil:
			if errors.Is(err, errServerGone) {
				*abort = err
				cancel()
			}
			res.Status = BatchError
			res.Err = ExplainError(err)
			res.Detail = res.Err.Error()
			return res
		default:
			res.Written = append(res.Written, d.Path)
			res.Saved = append(res.Saved, t)
			if d.Kept != "" {
				res.Kept = append(res.Kept, d.Kept)
			}
		}
	}
	switch {
	case len(res.Written) > 0:
		res.Status = BatchWritten
		res.Detail = strings.Join(res.Written, ", ")
		if len(res.Kept) > 0 {
			res.Detail += "; old kept as " + strings.Join(res.Kept, ", ")
		}
	case had > 0:
		res.Status = BatchHad
		res.Detail = "sidecar already exists"
	}
	return res
}
