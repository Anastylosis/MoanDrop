package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
)

// ErrSidecarExists identifies WriteSidecar's refusal to clobber an existing
// caption, so a caller (the GUI) can catch just this case via errors.Is.
var ErrSidecarExists = errors.New("sidecar already exists")

// sidecarExistsError carries the path so Error() stays byte-identical to
// what the CLI prints verbatim, while unwrapping to ErrSidecarExists for errors.Is checks.
type sidecarExistsError struct {
	path string
}

func (e *sidecarExistsError) Error() string {
	return fmt.Sprintf("caption %s already exists; pass --overwrite to replace it", e.path)
}

func (e *sidecarExistsError) Unwrap() error { return ErrSidecarExists }

// MaxTrackBytes mirrors the moansubs server's own upload cap
// (internal/subtitle.MaxBytes, 2 MiB) — a body over it here is lying about its size, not a legitimate subtitle.
const MaxTrackBytes = 2 * 1024 * 1024

// SidecarPath computes the caption path for a video file: same directory,
// same stem, `.<base>.srt` — what Plex, Jellyfin, Kodi and VLC pick up without a scan step.
func SidecarPath(videoPath string, lang CaptionLang) string {
	ext := filepath.Ext(videoPath)
	stem := strings.TrimSuffix(videoPath, ext)
	return fmt.Sprintf("%s.%s.srt", stem, lang.Base)
}

// WriteSidecar writes body next to the video file, refusing to overwrite an
// existing caption unless overwrite is set (it may be a hand-made subtitle).
// Returns the written path and whether the file is genuinely new (false
// means an existing caption was overwritten in place).
func WriteSidecar(videoPath string, lang CaptionLang, body string, overwrite bool) (path string, created bool, err error) {
	path = SidecarPath(videoPath, lang)
	if len(body) > MaxTrackBytes {
		return "", false, fmt.Errorf("track body is %d bytes, over the %d byte cap; refusing to write it", len(body), MaxTrackBytes)
	}
	if !overwrite {
		path, err = addSidecar(filepath.Dir(path), path, body)
		return path, err == nil, err
	}

	_, statErr := os.Stat(path)
	exists := statErr == nil
	if err := writeFileAtomic(path, []byte(body), 0o644); err != nil {
		return "", false, fmt.Errorf("writing sidecar: %w", err)
	}
	return path, !exists, nil
}

// addSidecar writes a caption that must not exist yet, reaching nothing
// outside root even when a folder in between is swapped for a link meanwhile.
func addSidecar(root, path, body string) (string, error) {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return "", fmt.Errorf("writing sidecar: %w", err)
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return "", fmt.Errorf("writing sidecar: %w", err)
	}
	defer func() { _ = dir.Close() }()
	err = writeNewFile(dir, rel, []byte(body), 0o644)
	if errors.Is(err, fs.ErrExist) {
		return "", &sidecarExistsError{path: path}
	}
	if err != nil {
		return "", fmt.Errorf("writing sidecar: %w", err)
	}
	return path, nil
}

// writeNewFile is writeFileAtomic for a name nothing may hold yet, a dangling
// link included: it fails with fs.ErrExist instead of replacing.
func writeNewFile(dir *os.Root, name string, data []byte, perm os.FileMode) error {
	if _, err := dir.Lstat(name); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp, err := stageFile(dir, name, data, perm)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Remove(tmp) }()
	return placeFile(dir, tmp, name)
}

// stageFile writes data in full under a passing name beside name.
func stageFile(dir *os.Root, name string, data []byte, perm os.FileMode) (tmp string, err error) {
	tmp = name + ".tmp-" + rand.Text()[:10]
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = dir.Chmod(tmp, perm)
	}
	if err != nil {
		_ = dir.Remove(tmp)
		return "", err
	}
	return tmp, nil
}

// hardLink is a variable for the tests, as few of them run where there are none.
var hardLink = (*os.Root).Link

// placeFile gives a staged file its name, unless something has it. tmp may be
// left behind for the caller to remove.
func placeFile(dir *os.Root, tmp, name string) error {
	// Unlike a rename, a link never replaces what is there.
	err := hardLink(dir, tmp, name)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	// No links on exFAT and some network shares: claim the name, then rename
	// over the claim.
	claim, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_ = claim.Close()
	if err := dir.Rename(tmp, name); err != nil {
		_ = dir.Remove(name)
		return err
	}
	return nil
}

// DownloadResult is the outcome of downloading and writing one track,
// shared by the CLI and GUI so success/footnote text can never diverge.
type DownloadResult struct {
	Path      string
	Created   bool // false means an existing sidecar was replaced
	Generated bool
	Lang      CaptionLang
	Shift     time.Duration // applied here, on top of any shift of the server's
	Kept      string        // where the replaced sidecar is now, with KeepOriginal
}

// DownloadTrack fetches trackID — retimed for forRelease when nonzero, the
// sibling-download path (RankCandidates' SiblingOf) — and writes it beside
// videoPath, refusing to overwrite an existing sidecar unless overwrite is set.
func DownloadTrack(ctx context.Context, c *client.Client, videoPath string, trackID, forRelease int64, langTag string, overwrite bool) (DownloadResult, error) {
	return DownloadTrackShifted(ctx, c, videoPath, trackID, forRelease, langTag, 0, overwrite)
}

// Existing says what to do with a sidecar that is there already.
type Existing int

const (
	// RefuseExisting leaves it alone and fails with ErrSidecarExists.
	RefuseExisting Existing = iota
	// ReplaceExisting keeps nothing of it.
	ReplaceExisting
	// KeepOriginal replaces it, and keeps it under another name.
	KeepOriginal
)

// SaveTrack is DownloadTrack with a third choice for an existing sidecar.
func SaveTrack(ctx context.Context, c *client.Client, videoPath string, trackID, forRelease int64, langTag string, existing Existing) (DownloadResult, error) {
	if existing != KeepOriginal {
		return DownloadTrack(ctx, c, videoPath, trackID, forRelease, langTag, existing == ReplaceExisting)
	}
	kept := ""
	res, err := downloadTrack(ctx, c, trackID, forRelease, langTag, 0, func(lang CaptionLang, body string) (path string, created bool, err error) {
		path, kept, err = replaceKeeping(videoPath, lang, body)
		return path, err == nil && kept == "", err
	})
	res.Kept = kept
	return res, err
}

// replaceKeeping writes a sidecar. One that is there is renamed first, as
// ReplaceText does; kept is its new name, "" if there was none.
func replaceKeeping(videoPath string, lang CaptionLang, body string) (path, kept string, err error) {
	path = SidecarPath(videoPath, lang)
	dir, name := filepath.Dir(path), filepath.Base(path)
	old, err := ReadText(dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		path, err = AddSubtitle(dir, videoPath, lang, body)
		return path, "", err
	}
	if errors.Is(err, ErrNotPlain) {
		return "", "", fmt.Errorf("%s is a link or no plain file, so it cannot be kept under another name; nothing was changed", path)
	}
	if err != nil {
		return "", "", fmt.Errorf("reading the sidecar to keep: %w", err)
	}
	if len(body) > MaxTrackBytes {
		return "", "", fmt.Errorf("track body is %d bytes, over the %d byte cap; refusing to write it", len(body), MaxTrackBytes)
	}
	kept, err = ReplaceText(dir, name, TextHash(old.Data), []byte(body))
	if kept != "" {
		kept = filepath.Join(dir, kept)
	}
	if err != nil {
		err = fmt.Errorf("replacing %s: %w", path, err)
		if kept != "" {
			err = fmt.Errorf("%w; the one that was there is now %s", err, kept)
		}
		return "", kept, err
	}
	return path, kept, nil
}

// DownloadTrackShifted is DownloadTrack with every line moved by shift.
func DownloadTrackShifted(ctx context.Context, c *client.Client, videoPath string, trackID, forRelease int64, langTag string, shift time.Duration, overwrite bool) (DownloadResult, error) {
	return downloadTrack(ctx, c, trackID, forRelease, langTag, shift, func(lang CaptionLang, body string) (string, bool, error) {
		return WriteSidecar(videoPath, lang, body, overwrite)
	})
}

// addTrack is DownloadTrack for a new file that must stay inside root.
func addTrack(ctx context.Context, c *client.Client, root, videoPath string, trackID, forRelease int64, langTag string) (DownloadResult, error) {
	return downloadTrack(ctx, c, trackID, forRelease, langTag, 0, func(lang CaptionLang, body string) (string, bool, error) {
		path, err := AddSubtitle(root, videoPath, lang, body)
		return path, err == nil, err
	})
}

// AddSubtitle writes body beside a video inside root. It never replaces a file
// (ErrSidecarExists) and never writes outside root.
func AddSubtitle(root, videoPath string, lang CaptionLang, body string) (string, error) {
	if len(body) > MaxTrackBytes {
		return "", fmt.Errorf("track body is %d bytes, over the %d byte cap; refusing to write it", len(body), MaxTrackBytes)
	}
	return addSidecar(root, SidecarPath(videoPath, lang), body)
}

func downloadTrack(ctx context.Context, c *client.Client, trackID, forRelease int64, langTag string, shift time.Duration, write func(CaptionLang, string) (string, bool, error)) (DownloadResult, error) {
	// Before the download, which the node counts.
	if _, err := ResolveCaptionLang(langTag); err != nil {
		return DownloadResult{}, err
	}
	track, err := FetchTrack(ctx, c, trackID, forRelease, langTag)
	if err != nil {
		return DownloadResult{}, err
	}
	body, err := ShiftSRT(track.Body, shift)
	if err != nil {
		return DownloadResult{}, err
	}
	path, created, err := write(track.Lang, body)
	if err != nil {
		return DownloadResult{}, err
	}
	return DownloadResult{Path: path, Created: created, Generated: track.Generated, Lang: track.Lang, Shift: shift}, nil
}

// FetchedTrack is a downloaded subtitle that is not written anywhere yet.
type FetchedTrack struct {
	Lang            CaptionLang
	Body            string
	Generated       bool
	GeneratedSource string
}

// FetchTrack downloads a track, retimed for forRelease when nonzero. An empty
// langTag takes the language the node has for it.
func FetchTrack(ctx context.Context, c *client.Client, trackID, forRelease int64, langTag string) (FetchedTrack, error) {
	track, err := c.GetTrackFor(ctx, trackID, forRelease)
	if err != nil {
		return FetchedTrack{}, fmt.Errorf("downloading track %d: %w", trackID, err)
	}
	if langTag == "" {
		langTag = track.Lang
	}
	lang, err := ResolveCaptionLang(langTag)
	if err != nil {
		return FetchedTrack{}, err
	}
	return FetchedTrack{Lang: lang, Body: track.Body, Generated: track.Generated, GeneratedSource: track.GeneratedSource}, nil
}

// HasCues reports whether text has at least one line with times, as every
// subtitle file does.
func HasCues(text string) bool { return strings.Contains(text, "-->") }

// Verb is the CLI's "wrote"/"replaced" choice, exposed so the GUI's success
// state uses the same word for the same outcome.
func (r DownloadResult) Verb() string {
	if r.Created {
		return "wrote"
	}
	return "replaced"
}

// Note is the footnote after a successful download — AI-generated and/or
// normalized-language caveats — so the GUI can't phrase either differently.
func (r DownloadResult) Note() string {
	note := ""
	if r.Generated {
		note = "  (AI-generated subtitle)"
	}
	if r.Shift != 0 {
		note += fmt.Sprintf("  (shifted by %s)", FormatShift(r.Shift))
	}
	if r.Kept != "" {
		note += fmt.Sprintf("  (the old one is kept as %s)", filepath.Base(r.Kept))
	}
	if r.Lang.Normalized {
		note += fmt.Sprintf("  (%s stored as %s — sidecar names take bare language codes)", r.Lang.Original, r.Lang.Base)
	}
	return note
}

// writeFileAtomic writes data to a temp file in target's directory, fsyncs
// it, then renames it into place. A partial write must never land at
// target: WriteSidecar's never-overwrite guard only checks the final name,
// so a half-written file there would be "protected" as a real caption forever after.
func writeFileAtomic(target string, data []byte, perm os.FileMode) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, werr := tmp.Write(data); werr != nil {
		_ = tmp.Close()
		err = werr
		return err
	}
	if serr := tmp.Sync(); serr != nil {
		_ = tmp.Close()
		err = serr
		return err
	}
	if cerr := tmp.Close(); cerr != nil {
		err = cerr
		return err
	}
	if cherr := os.Chmod(tmpPath, perm); cherr != nil {
		err = cherr
		return err
	}
	if rerr := os.Rename(tmpPath, target); rerr != nil {
		err = rerr
		return err
	}
	return nil
}
