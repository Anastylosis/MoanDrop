package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

// exit code 2 means "worked, but no match" — distinct from 1 (error) so a
// shell integration can tell "nothing found" from "something broke".
const exitNoMatch = 2

func matchCmd() *cobra.Command {
	var (
		langs     []string
		write     bool
		overwrite bool
		keep      bool
		allLangs  bool
		exact     bool
		noPhash   bool
		jobs      int
		skipGen   bool
		kind      string
		track     int64
	)
	cmd := &cobra.Command{
		Use:   "match <video|folder>...",
		Short: "Look a video up on the node and list (or write) matching subtitles",
		Long: `Fingerprints the video (oshash, duration, perceptual hash — computed
locally, the file itself is never uploaded), queries the server's bucketed
lookup, and ranks candidates client-side, so the server never learns which
candidate matched. With --write, the best track per requested language is
downloaded and written beside the video as <stem>.<lang>.srt. To choose
another one, name it with --track <id>.

Given a folder (or several paths), every video inside is matched in one
run: folders are searched recursively, videos that already have a sidecar
for --lang are skipped (unless --overwrite), and one line per video plus a
summary are printed. With --write only confident matches are written;
ambiguous ones are reported and left alone. Exit codes for a batch: 0 if
at least one video was written, matched or already had its subtitle and
nothing failed, 1 if any video failed (or the run was interrupted or
rate-limited), 2 if no video could be resolved.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if kind != "" && !slices.Contains(core.KindOrder, kind) {
				return fmt.Errorf("--prefer-kind %q: want one of %s", kind, strings.Join(core.KindOrder, ", "))
			}
			if track < 0 || (cmd.Flags().Changed("track") && track == 0) {
				return fmt.Errorf("--track %d: want a track id", track)
			}
			if track != 0 && (!write || len(langs) > 0 || allLangs || skipGen || isBatchArgs(args)) {
				return fmt.Errorf("--track goes with --write on a single video, and without the options that choose a subtitle")
			}
			existing, err := existingChoice(write, overwrite, keep)
			if err != nil {
				return err
			}
			if isBatchArgs(args) {
				return runBatch(cmd.Context(), args, langs, write, existing, allLangs, exact, noPhash, skipGen, kind, jobs)
			}
			if len(args) != 1 {
				return fmt.Errorf("expected one video")
			}
			return runMatch(cmd.Context(), args[0], langs, write, existing, allLangs, exact, noPhash, skipGen, kind, track)
		},
	}
	cmd.Flags().StringSliceVar(&langs, "lang", nil, "language(s) to download, in preference order (e.g. --lang en,de)")
	cmd.Flags().BoolVar(&write, "write", false, "write the best matching subtitle(s) beside the video")
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "replace an existing sidecar (default: refuse)")
	cmd.Flags().BoolVar(&keep, "keep-original", false, keepOriginalHelp)
	cmd.Flags().BoolVar(&allLangs, "all-languages", false, "with --write: write every language the match has")
	cmd.Flags().BoolVar(&exact, "exact", false, "send full fingerprints for a wider fuzzy search (trades the private bucketed lookup for more reach)")
	cmd.Flags().BoolVar(&noPhash, "no-phash", false, "skip ffmpeg entirely; byte-identical (oshash) matches only")
	cmd.Flags().BoolVar(&skipGen, "skip-generated", false, "leave out machine-generated subtitles")
	cmd.Flags().StringVar(&kind, "prefer-kind", "", "with --write: pick this kind where a language has several: "+strings.Join(core.KindOrder, ", "))
	cmd.Flags().Int64Var(&track, "track", 0, "with --write on a single video: write this track of the matches instead of the best one")
	cmd.Flags().IntVar(&jobs, "jobs", 2, "folders: how many videos to fingerprint at once")
	return cmd
}

const keepOriginalHelp = "with --overwrite: keep the subtitle that is replaced, as <name>.<time>" + core.BackupExt

// existingChoice reads --overwrite and --keep-original.
func existingChoice(write, overwrite, keep bool) (core.Existing, error) {
	switch {
	case keep && (!overwrite || !write):
		return core.RefuseExisting, fmt.Errorf("--keep-original goes with --write and --overwrite")
	case keep:
		return core.KeepOriginal, nil
	case overwrite:
		return core.ReplaceExisting, nil
	}
	return core.RefuseExisting, nil
}

// printSearchHints names the search to run per unmatched video; it never searches itself (rate limits, and a hit is only a guess).
func printSearchHints(ctx context.Context, c *client.Client, missed, langs []string) {
	if len(missed) == 0 {
		return
	}
	if ok, err := core.HasFeature(ctx, c, core.FeatureSearch); err != nil || !ok {
		return
	}
	lang := ""
	if len(langs) > 0 {
		lang = langs[0]
	}
	for _, p := range missed {
		fmt.Println(core.SearchHint(p, lang))
	}
}

func printBusy(wait time.Duration) {
	fmt.Fprintln(os.Stderr, core.ServerBusyMessage(wait))
}

func isBatchArgs(args []string) bool {
	if len(args) > 1 {
		return true
	}
	info, err := os.Stat(args[0])
	return err == nil && info.IsDir()
}

func runBatch(ctx context.Context, args, langs []string, write bool, existing core.Existing, allLangs, exact, noPhash, skipGen bool, kind string, jobs int) error {
	if exact {
		return fmt.Errorf("--exact works on a single file, not a folder")
	}
	if write && len(langs) == 0 && !allLangs {
		return fmt.Errorf("--write needs --lang (e.g. --lang en) or --all-languages")
	}
	if jobs < 1 {
		return fmt.Errorf("--jobs must be at least 1")
	}
	videos, err := core.CollectVideos(args)
	if err != nil {
		return err
	}
	if len(videos) == 0 {
		return fmt.Errorf("no video files found")
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()

	var ffmpeg, ffprobe string
	if !noPhash {
		ffmpeg, ffprobe, err = core.EnsureFFmpeg(ctx, flagFFmpeg, flagFFprobe)
		if err != nil {
			return fmt.Errorf("%w (or pass --no-phash for exact-file matches only)", err)
		}
	}

	fmt.Fprintf(os.Stderr, "%d videos; %s\n", len(videos), core.FingerprintingMessage)
	sum := core.RunBatch(ctx, client.New(flagServer, flagToken), videos, core.BatchOptions{
		Langs: langs, AllLangs: allLangs, Write: write,
		Overwrite: existing != core.RefuseExisting, KeepOriginal: existing == core.KeepOriginal,
		Jobs: jobs, FFmpeg: ffmpeg, FFprobe: ffprobe,
		HideGenerated: skipGen, PreferredKind: kind, OnBusy: printBusy,
		OnResult: func(r core.BatchResult) {
			if !flagJSON {
				fmt.Println(r.Line())
			}
		},
	})

	if flagJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(sum.Results); err != nil {
			return err
		}
	} else {
		fmt.Println(sum.Line(write))
		printSearchHints(ctx, client.New(flagServer, flagToken), sum.Unmatched(), langs)
	}
	if code := sum.ExitCode(); code != 0 {
		os.Exit(code)
	}
	return nil
}

func runMatch(ctx context.Context, videoPath string, langs []string, write bool, existing core.Existing, allLangs, exact, noPhash, skipGen bool, kind string, trackID int64) error {
	var ffmpeg, ffprobe string
	if !noPhash {
		var err error
		ffmpeg, ffprobe, err = core.EnsureFFmpeg(ctx, flagFFmpeg, flagFFprobe)
		if err != nil {
			return fmt.Errorf("%w (or pass --no-phash for exact-file matches only)", err)
		}
	}

	fmt.Fprintln(os.Stderr, core.FingerprintingMessage)
	fp, err := core.FingerprintFile(ctx, ffmpeg, ffprobe, videoPath)
	if err != nil {
		return err
	}

	c := client.New(flagServer, flagToken)
	var releases []client.Release
	err = core.WithRetry429(ctx, printBusy, func() (lerr error) {
		if exact {
			releases, lerr = c.LookupExact(ctx, fp.OSHash, fp.PHash, 8)
		} else {
			releases, lerr = c.LookupBuckets(ctx, fp.OSHash, fp.PHash)
		}
		return lerr
	})
	if err != nil {
		return err
	}

	candidates := core.RankCandidates(releases, fp, exact)
	if skipGen {
		var hidden int
		candidates, hidden = core.HideGenerated(candidates)
		if hidden > 0 {
			fmt.Fprintln(os.Stderr, core.HiddenGeneratedNote(hidden))
		}
	}
	if len(candidates) == 0 {
		if flagJSON {
			fmt.Println("[]")
		} else {
			fmt.Println(core.NoMatchMessage)
			if fp.PHash == nil {
				fmt.Println(core.NoPhashOnlyHint)
			}
			fmt.Println(core.NoMatchCoverage)
			fmt.Println(core.NoMatchShareCLI)
			printSearchHints(ctx, c, []string{videoPath}, langs)
		}
		os.Exit(exitNoMatch)
	}

	if flagJSON && !write {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(candidates)
	}

	if !write {
		printCandidates(candidates)
		return nil
	}

	if trackID != 0 {
		cand, t, ok := core.FindTrack(candidates, trackID)
		if !ok {
			return fmt.Errorf("track %d is not among the matches of this video; run match without --write to see them", trackID)
		}
		return writeTrack(ctx, c, videoPath, cand, t, existing)
	}
	if len(langs) == 0 && !allLangs {
		return fmt.Errorf("--write needs --lang (e.g. --lang en), --all-languages or --track")
	}
	return writeMatches(ctx, c, videoPath, candidates, langs, kind, allLangs, existing)
}

func printCandidates(candidates []core.Candidate) {
	sawGenerated := false
	for _, cand := range candidates {
		fmt.Printf("release %d  %s%s\n", cand.Release.ID, cand.Confidence, evidenceNote(cand))
		for _, t := range cand.Release.Tracks {
			if t.Generated {
				sawGenerated = true
			}
			fmt.Println(trackLine(t))
		}
	}
	if sawGenerated {
		fmt.Println("\n" + core.GeneratedExplainer)
	}
}

func evidenceNote(c core.Candidate) string {
	parts := core.EvidenceParts(c)
	if len(parts) == 0 {
		return ""
	}
	return "  (" + strings.Join(parts, "; ") + ")"
}

func writeMatches(ctx context.Context, c *client.Client, videoPath string, candidates []core.Candidate, langs []string, kind string, allLangs bool, existing core.Existing) error {
	top := candidates[0]
	tracks := append([]client.TrackSummary(nil), top.Release.Tracks...)
	core.SortTracksByPreference(tracks, langs, kind)
	selected := core.SelectTracks(tracks, langs, allLangs)
	if len(selected) == 0 {
		fmt.Printf("matched release %d, but it has no track in %s\n", top.Release.ID, strings.Join(langs, ", "))
		os.Exit(exitNoMatch)
	}

	for _, t := range selected {
		if err := writeTrack(ctx, c, videoPath, top, t, existing); err != nil {
			return err
		}
	}
	return nil
}

func writeTrack(ctx context.Context, c *client.Client, videoPath string, cand core.Candidate, t client.TrackSummary, existing core.Existing) error {
	var res core.DownloadResult
	err := core.WithRetry429(ctx, printBusy, func() (derr error) {
		res, derr = core.SaveTrack(ctx, c, videoPath, t.ID, core.ForRelease(cand), t.Lang, existing)
		return derr
	})
	if err != nil {
		return err
	}
	fmt.Printf("%s %s%s\n", res.Verb(), res.Path, res.Note())
	return nil
}

func trackLine(t client.TrackSummary) string {
	madeBy := core.GeneratedLabel(t.Generated, t.GeneratedSource)
	kind := ""
	if tag := core.KindTag(t); tag != "" {
		kind = " " + tag
	}
	if rev := core.RevisionLabel(t.Revision); rev != "" {
		kind += " " + rev
	}
	credit := ""
	if line := core.CreditLine(t.CreditedTo); line != "" {
		credit = "  " + line
	}
	return fmt.Sprintf("  track %-6d %-4s %-13s%s  ↑%d ↓%d  %d downloads%s",
		t.ID, t.Lang, madeBy, kind, t.Up, t.Down, t.Downloads, credit)
}
