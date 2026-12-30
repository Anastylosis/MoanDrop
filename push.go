package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

func pushCmd() *cobra.Command {
	var (
		lang       string
		noPhash    bool
		authorship string
		generated  bool
		revises    int64
		kind       string
		kindLabel  string
		scene      core.SceneDetails
	)
	cmd := &cobra.Command{
		Use:   "push <video> <subtitle>",
		Short: "Share a subtitle you already have: fingerprint the video and upload the subtitle",
		Long: `Fingerprints the video locally (the video itself is never uploaded — only
its hashes and the subtitle file), then pushes the subtitle to the server so
everyone else with the same video can find it. Needs an account token
(--token or MOANDROP_TOKEN); create an account at <server>/register and
copy the token from <server>/me.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPush(cmd.Context(), args[0], args[1], lang, noPhash, core.PushOptions{Authorship: authorship, Generated: generated, Supersedes: revises, Kind: kind, KindLabel: kindLabel, SceneDetails: scene})
		},
	}
	cmd.Flags().StringVar(&lang, "lang", "", "subtitle language (default: read from a <stem>.<lang>.srt filename)")
	cmd.Flags().BoolVar(&noPhash, "no-phash", false, "skip the perceptual hash and upload with the exact file hash only; needs ffprobe for the video's length, and downloads nothing")
	cmd.Flags().StringVar(&authorship, "authorship", "", "who made it: "+strings.Join(authorshipHelp(), "; ")+" (default: say nothing — the server assumes shared)")
	cmd.Flags().BoolVar(&generated, "generated", false, "declare "+core.GeneratedDeclarationLabel)
	cmd.Flags().Int64Var(&revises, "revises", 0, "upload as a corrected version of this track id (must be the latest version, same video and language)")
	cmd.Flags().StringVar(&kind, "kind", "", "what kind of subtitle it is: "+strings.Join(core.KindOrder, ", ")+" (default: read from a <stem>.<lang>.sdh.srt, .cc or .forced filename)")
	cmd.Flags().StringVar(&kindLabel, "kind-label", "", "with --kind other: a few words saying what it is")
	addSceneFlags(cmd, &scene)
	return cmd
}

func authorshipHelp() []string {
	out := make([]string, 0, len(core.AuthorshipOrder))
	for _, a := range core.AuthorshipOrder {
		out = append(out, core.AuthorshipDescriptions[a])
	}
	return out
}

func runPush(ctx context.Context, videoPath, subPath, lang string, noPhash bool, opts core.PushOptions) error {
	// Before anything slow: a typo here must not cost a fingerprint.
	if err := core.ValidateAuthorship(opts.Authorship); err != nil {
		return err
	}
	if err := opts.Validate(); err != nil {
		return fmt.Errorf("--date: %w", err)
	}
	if err := core.ValidateKind(opts.Kind, opts.KindLabel); err != nil {
		return err
	}
	if opts.Supersedes < 0 {
		return fmt.Errorf("--revises %d: want a track id", opts.Supersedes)
	}
	if lang == "" {
		lang = core.InferSidecarLang(subPath)
		if lang == "" {
			return fmt.Errorf("cannot tell the subtitle's language from %q — pass --lang (e.g. --lang en)", filepath.Base(subPath))
		}
		fmt.Fprintf(os.Stderr, "language %s (from the filename; --lang overrides)\n", lang)
	}

	stated := opts.Kind != ""
	if !stated {
		opts.Kind = core.InferSidecarKind(subPath)
	}

	body, err := core.ReadSubtitle(subPath)
	if err != nil {
		return err
	}

	if flagToken == "" {
		return errors.New(core.NoTokenMessage(flagServer))
	}

	if opts.Supersedes != 0 {
		ok, err := core.HasFeature(ctx, client.New(flagServer, ""), core.FeatureRevisions)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New(core.RevisionsUnsupportedMessage)
		}
	}

	if opts.Kind != "" {
		ok, err := core.HasFeature(ctx, client.New(flagServer, ""), core.FeatureKinds)
		if err != nil {
			return err
		}
		if !ok {
			if stated {
				fmt.Fprintln(os.Stderr, core.KindsUnsupportedNote)
			}
			opts.Kind, opts.KindLabel = "", ""
		} else if !stated {
			fmt.Fprintf(os.Stderr, "kind %s (from the filename; --kind overrides)\n", opts.Kind)
		}
	}

	ffmpeg, ffprobe := "", flagFFprobe
	if !noPhash {
		ffmpeg, ffprobe, err = core.EnsureFFmpeg(ctx, flagFFmpeg, flagFFprobe)
		if err != nil {
			return fmt.Errorf("%w (--no-phash uploads with the exact file hash only, which needs just ffprobe)", err)
		}
	}
	fmt.Fprintln(os.Stderr, core.FingerprintingMessage)

	res, err := core.PushSidecar(ctx, client.New(flagServer, flagToken), videoPath, lang, body, ffmpeg, ffprobe, opts)
	if noPhash && errors.Is(err, core.ErrNoFFprobe) {
		return fmt.Errorf("%w; or leave out --no-phash, and MoanDrop can download it", err)
	}
	if err != nil {
		return err
	}
	fmt.Println(res.Message())
	return nil
}
