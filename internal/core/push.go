package core

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/mediahash/videophash"
)

// Authorship values are the server's closed upload-time vocabulary (feature
// "authorship"): declared, never enforced.
const (
	AuthorshipShared     = "shared"
	AuthorshipCredited   = "credited"
	AuthorshipUncredited = "uncredited"
)

// AuthorshipOrder is the order both surfaces present the choices in — the
// server's default first.
var AuthorshipOrder = []string{AuthorshipShared, AuthorshipCredited, AuthorshipUncredited}

// AuthorshipDescriptions is each choice's one-line wording, shared so the
// CLI's flag help and the GUI's radio labels read the same.
var AuthorshipDescriptions = map[string]string{
	AuthorshipShared:     "shared: passing along a file you found (no claim)",
	AuthorshipCredited:   "credited: you made it, and your account name shows beside it",
	AuthorshipUncredited: "uncredited: you made it, but want no public credit",
}

// ValidateAuthorship accepts the empty string (say nothing; the server keeps
// its default or, on a re-upload, the stored value) or one of the closed
// vocabulary, so a typo fails before any fingerprinting or network.
func ValidateAuthorship(v string) error {
	if v == "" || AuthorshipDescriptions[v] != "" {
		return nil
	}
	return fmt.Errorf("authorship %q: want one of %s", v, strings.Join(AuthorshipOrder, ", "))
}

// GeneratedDeclarationLabel is the voluntary AI-generated declaration's
// wording, shown beside the GUI's checkbox and in the CLI's flag help. It
// only ever adds the label: the server ORs it with its own detection and no
// later upload can clear it, so the wording says so up front.
const GeneratedDeclarationLabel = "this subtitle is AI-generated (adds the AI label; a declaration can't be withdrawn later)"

// PushOptions is what an uploader says about a subtitle beyond its language:
// both fields are omitted from the request when zero, so a server predating
// the authorship feature sees exactly the request it always did.
type PushOptions struct {
	// Authorship is "" (say nothing) or one of AuthorshipOrder.
	Authorship string
	// Generated is the voluntary AI-generated declaration.
	Generated  bool
	Supersedes int64
	// Kind is "" (say nothing: a re-upload then keeps the stored kind) or one
	// of KindOrder; only for a node with FeatureKinds. KindLabel goes with
	// KindOther.
	Kind      string
	KindLabel string
	// SceneDetails ride the same request (feature "metadata"); zero fields are omitted.
	SceneDetails
}

// PushResult mirrors the server's upload outcome, worded once here so the
// CLI and GUI can never phrase the same event differently.
type PushResult struct {
	TrackID   int64
	ReleaseID int64
	Generated bool
	// GeneratedSource is GeneratedSourceProvenance or GeneratedSourceDeclared
	// when Generated is set; empty on a server predating the distinction.
	GeneratedSource string
	// Duplicate means a byte-identical track already existed server-side —
	// not an error, and not new sharing (the server never duplicates
	// identical bytes).
	Duplicate        bool
	Revision         int64
	Supersedes       int64
	RevisionDeclined string
	RevisionHint     string
}

// Message is the one-line outcome both surfaces print/show verbatim.
func (r PushResult) Message() string {
	msg := r.uploadMessage()
	switch {
	case r.Revision > 0:
		return fmt.Sprintf("%s — revision %d of track %d", msg, r.Revision, r.Supersedes)
	case r.RevisionDeclined != "":
		return msg + " — " + r.declinedMessage()
	}
	return msg
}

func (r PushResult) declinedMessage() string {
	var why string
	switch r.RevisionDeclined {
	case RevisionDeclinedRetime:
		why = fmt.Sprintf("not a revision of track %d: only the timing changed, and a retimed copy is kept as its own track", r.Supersedes)
	case RevisionDeclinedTooDifferent:
		why = fmt.Sprintf("not a revision of track %d: the text differs too much from it, so it is kept as its own track", r.Supersedes)
	default:
		why = fmt.Sprintf("not accepted as a revision of track %d (%s), kept as its own track", r.Supersedes, r.RevisionDeclined)
	}
	if r.RevisionHint != "" {
		why += " (" + r.RevisionHint + ")"
	}
	return why
}

func (r PushResult) uploadMessage() string {
	switch {
	case r.Duplicate:
		return fmt.Sprintf("already on the node: track %d (release %d) — nothing new to share", r.TrackID, r.ReleaseID)
	case r.Generated && r.GeneratedSource == GeneratedSourceDeclared:
		return fmt.Sprintf("uploaded as track %d (release %d), labelled AI-generated as you declared", r.TrackID, r.ReleaseID)
	case r.Generated:
		return fmt.Sprintf("uploaded as track %d (release %d), detected as AI-generated", r.TrackID, r.ReleaseID)
	default:
		return fmt.Sprintf("uploaded as track %d (release %d)", r.TrackID, r.ReleaseID)
	}
}

// ReadSubtitle reads a subtitle file and enforces the server's size cap and
// encoding. The encoding has to be checked here: JSON would replace the bad
// bytes, and the server would store garbled text it should have refused.
// Callers run it BEFORE resolving ffmpeg so an oversized file fails with
// its own error instead of hiding behind an unrelated fingerprinting one.
func ReadSubtitle(subPath string) ([]byte, error) {
	info, err := os.Stat(subPath)
	if err != nil {
		return nil, err
	}
	if info.Size() > MaxTrackBytes {
		return nil, fmt.Errorf("%s is %d bytes, over the server's %d byte cap for a subtitle", subPath, info.Size(), MaxTrackBytes)
	}
	body, err := os.ReadFile(subPath)
	if err != nil {
		return nil, err
	}
	if err := CheckSubtitle(subPath, body); err != nil {
		return nil, err
	}
	return body, nil
}

// CheckSubtitle is ReadSubtitle's check for a file that was read already.
func CheckSubtitle(name string, body []byte) error {
	if len(body) > MaxTrackBytes {
		return fmt.Errorf("%s is %d bytes, over the server's %d byte cap for a subtitle", name, len(body), MaxTrackBytes)
	}
	if !utf8.Valid(body) {
		return fmt.Errorf("%s is not UTF-8 text, so its accented letters would be uploaded garbled; save it as UTF-8 in a text editor and try again", name)
	}
	return nil
}

// PushSidecar fingerprints videoPath and uploads body (a subtitle read via
// ReadSubtitle) as a track for it. lang must already be resolved (the
// CLI's InferSidecarLang-or-flag choice, the GUI's inferred-or-asked
// choice) — callers own that decision because only they know how to ask
// the user for one; PushSidecar just refuses to guess with an empty tag.
// ffmpegPath empty uploads with the exact file hash only; the length still
// comes from ffprobe, see VideoLength. opts is the uploader's authorship/declaration,
// validated here so no surface can send a value the server would refuse.
func PushSidecar(ctx context.Context, c *client.Client, videoPath, lang string, body []byte, ffmpegPath, ffprobePath string, opts PushOptions) (PushResult, error) {
	if lang == "" {
		return PushResult{}, fmt.Errorf("no language given for the subtitle")
	}
	if err := ValidateAuthorship(opts.Authorship); err != nil {
		return PushResult{}, err
	}
	if err := ValidateKind(opts.Kind, opts.KindLabel); err != nil {
		return PushResult{}, err
	}
	if opts.Supersedes < 0 {
		return PushResult{}, fmt.Errorf("invalid track id %d to revise", opts.Supersedes)
	}
	opts.SceneDetails = opts.Trim()
	if err := opts.Validate(); err != nil {
		return PushResult{}, err
	}

	// Without ffmpeg there is no phash, but the length is needed all the same.
	hashWith := ffprobePath
	if ffmpegPath == "" {
		hashWith = ""
	}
	fp, err := FingerprintFile(ctx, ffmpegPath, hashWith, videoPath)
	if errors.Is(err, videophash.ErrNoDuration) {
		return PushResult{}, fmt.Errorf("%w (%w)", ErrNoLength, err)
	}
	if err != nil {
		return PushResult{}, err
	}
	if fp.DurationMs <= 0 {
		if fp.DurationMs, err = VideoLength(ctx, ffprobePath, videoPath); err != nil {
			return PushResult{}, err
		}
	}

	return SendUpload(ctx, c, BuildUpload(videoPath, lang, fp, body, opts))
}

// ErrNoFFprobe and ErrNoLength say why a subtitle cannot be shared: the node
// refuses one that comes without the length of its video.
var (
	ErrNoFFprobe = errors.New("nothing was shared: the node wants the length of the video, and reading it needs ffprobe, which was not found or cannot be run. Install ffmpeg, which has ffprobe with it, or name one in MOANDROP_FFPROBE")
	ErrNoLength  = errors.New("nothing was shared: the node wants the length of the video, and ffprobe finds none in this file. It may be damaged or not fully downloaded: check that it plays to the end")
)

// VideoLength reads the length of a video in milliseconds, always more than 0.
// explicit is as for FindFFprobe: nothing is ever downloaded for this.
func VideoLength(ctx context.Context, explicit, videoPath string) (int64, error) {
	ffprobe, err := FindFFprobe(explicit)
	if err != nil {
		if explicit == "" && os.Getenv("MOANDROP_FFPROBE") == "" {
			return 0, ErrNoFFprobe
		}
		return 0, fmt.Errorf("%w (%w)", ErrNoFFprobe, err)
	}
	seconds, err := videophash.Duration(ctx, ffprobe, videoPath)
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if err != nil {
		return 0, fmt.Errorf("%w (%w)", ErrNoLength, err)
	}
	ms := int64(math.Round(seconds * 1000))
	if ms <= 0 {
		return 0, ErrNoLength
	}
	return ms, nil
}

// BuildUpload is the request that shares body: every value in it leaves the
// computer, and nothing else does but the account token. opts must be valid.
func BuildUpload(videoPath, lang string, fp Fingerprint, body []byte, opts PushOptions) client.UploadRequest {
	opts.SceneDetails = opts.Trim()
	req := client.UploadRequest{
		OSHash:     fp.OSHash.String(),
		DurationMs: fp.DurationMs,
		Lang:       lang,
		Body:       string(body),
		// The filename stem feeds the server's name-based fallback matching;
		// it is the one piece of metadata a non-Stash user reliably has.
		Stem:       cutRunes(strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath)), MaxStemRunes),
		Authorship: opts.Authorship,
		Generated:  opts.Generated,
		Supersedes: opts.Supersedes,
		Kind:       opts.Kind,
		KindLabel:  strings.TrimSpace(opts.KindLabel),
		Title:      opts.Title,
		Date:       opts.Date,
		Studio:     opts.Studio,
		Performers: opts.Performers,
	}
	if fp.PHash != nil {
		req.PHash = fp.PHash.String()
	}
	return req
}

// MaxStemRunes is where the client library cuts a file name.
const MaxStemRunes = 255

func cutRunes(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most])
	}
	return s
}

// SendUpload sends what BuildUpload made.
func SendUpload(ctx context.Context, c *client.Client, req client.UploadRequest) (PushResult, error) {
	res, err := c.Upload(ctx, req)
	if err != nil {
		return PushResult{}, err
	}
	return PushResult{
		TrackID: res.TrackID, ReleaseID: res.ReleaseID,
		Generated: res.Generated, GeneratedSource: res.GeneratedSource,
		Duplicate: res.Duplicate,
		Revision:  res.Revision, Supersedes: req.Supersedes,
		RevisionDeclined: res.RevisionDeclined, RevisionHint: res.RevisionHint,
	}, nil
}

// HasFeature reports whether the node advertises name.
func HasFeature(ctx context.Context, c *client.Client, name string) (bool, error) {
	v, err := c.Version(ctx)
	if err != nil {
		return false, err
	}
	return slices.Contains(v.Features, name), nil
}
