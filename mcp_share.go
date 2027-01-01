package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/shared/previews"
)

func (m *mcpServer) addShareTools(s *mcp.Server, names string) {
	addSlowTool(s, m, &mcp.Tool{
		Name: toolSharePreview,
		Description: "Show exactly what sharing a subtitle, or only the details of a scene, would publish: every value, who can see it, and whose account it goes under. Sends nothing. " +
			"The answer has a preview_id. Show the person every value in sends and every warning, and only when they clearly agree pass the id to " + toolShare + ". Set generated, authorship and kind only as the person says. " +
			"For more of a long subtitle, call this again with preview_id and text_offset. " + names + untrustedNote,
		Annotations: readOnlyTool("Preview sharing"),
	}, m.sharePreview)
	addSlowTool(s, m, &mcp.Tool{
		Name: toolShare,
		Description: "Publish what a " + toolSharePreview + " showed, under the person's account. It cannot be taken back." + askFirstNote +
			" Nothing is sent if the video or the subtitle changed since the preview." + untrustedNote,
		// Nothing is deleted, but it is for good, so apps should ask.
		Annotations: &mcp.ToolAnnotations{Title: "Publish under your account", DestructiveHint: ptr(true), IdempotentHint: true, OpenWorldHint: ptr(true)},
	}, m.share)
}

const (
	shareSubtitle = "subtitle"
	shareDetails  = "details"
)

type sharePreviewInput struct {
	What       string   `json:"what,omitempty" jsonschema:"subtitle: publish a subtitle file; details: only say what the video is, for a video the node knows"`
	Folder     string   `json:"folder,omitempty" jsonschema:"name of the folder; may be left out when there is only one"`
	Path       string   `json:"path,omitempty" jsonschema:"the video's path inside the folder"`
	ID         string   `json:"id,omitempty" jsonschema:"the video's id from another result, instead of folder and path"`
	Subtitle   string   `json:"subtitle,omitempty" jsonschema:"the .srt or .vtt file, as its path inside the folder; may be left out when there is one beside the video"`
	Lang       string   `json:"lang,omitempty" jsonschema:"language of the subtitle, such as en (default: from its file name)"`
	Authorship string   `json:"authorship,omitempty" jsonschema:"shared: passing along a file (what the node assumes); credited: the person made it and their account name shows beside it; uncredited: they made it and want no public credit"`
	Generated  bool     `json:"generated,omitempty" jsonschema:"declare it AI-generated; this can never be withdrawn"`
	Kind       string   `json:"kind,omitempty" jsonschema:"default, sdh, cc, forced or other (default: from the file name)"`
	KindLabel  string   `json:"kind_label,omitempty" jsonschema:"with kind other: a few words saying what it is"`
	Revises    int64    `json:"revises,omitempty" jsonschema:"offer it as a corrected version of this track"`
	Title      string   `json:"title,omitempty" jsonschema:"scene title"`
	Date       string   `json:"date,omitempty" jsonschema:"release date, YYYY-MM-DD"`
	Studio     string   `json:"studio,omitempty"`
	Performers []string `json:"performers,omitempty"`
	PreviewID  string   `json:"preview_id,omitempty" jsonschema:"show more of this earlier preview instead of making one; goes only with text_offset"`
	TextOffset int      `json:"text_offset,omitempty" jsonschema:"with preview_id: where in the subtitle to go on, from next_text_offset"`
}

// sentValue is one field of the request.
type sentValue struct {
	Field string `json:"field"`
	Value any    `json:"value"`
	Seen  string `json:"seen" jsonschema:"what it is and who can see it"`
}

type sharePreviewOutput struct {
	jobField
	PreviewID string      `json:"preview_id,omitempty"`
	ExpiresAt string      `json:"expires_at,omitempty"`
	What      string      `json:"what,omitempty"`
	Video     *videoRef   `json:"video,omitempty"`
	File      string      `json:"file,omitempty" jsonschema:"the subtitle file, inside the folder"`
	SentTo    string      `json:"sent_to,omitempty"`
	Account   string      `json:"account,omitempty"`
	Sends     []sentValue `json:"sends" jsonschema:"everything that leaves the computer; the subtitle itself is in text"`
	Text      *textPart   `json:"text,omitempty" jsonschema:"the subtitle, as it would be published"`
	Warnings  []string    `json:"warnings,omitempty"`
	Notes     []string    `json:"notes,omitempty"`
}

type sharePlan struct {
	what     string
	video    mcpVideo
	oshash   string
	root     string
	file     string // the subtitle below root
	upload   client.UploadRequest
	details  core.SceneDetails
	warnings []string
	notes    []string
}

func (m *mcpServer) sharePreview(ctx context.Context, _ *mcp.CallToolRequest, in sharePreviewInput) (sharePreviewOutput, error) {
	if in.PreviewID != "" {
		others := in
		others.PreviewID, others.TextOffset = "", 0
		if b, err := json.Marshal(others); err != nil || string(b) != "{}" {
			return sharePreviewOutput{}, invalid("preview_id shows a preview as it was made and goes only with text_offset; leave it out to make a new one")
		}
		if in.TextOffset < 0 {
			return sharePreviewOutput{}, invalid("text_offset must not be negative")
		}
		p, err := previews.Look[sharePlan](m.previews, toolSharePreview, in.PreviewID)
		if err != nil {
			return sharePreviewOutput{}, noPreview(toolSharePreview)
		}
		return m.showShare(p, in.TextOffset)
	}
	if in.TextOffset != 0 {
		return sharePreviewOutput{}, invalid("text_offset needs the preview_id of an earlier preview")
	}
	if m.cfg.token == "" {
		return sharePreviewOutput{}, m.noToken()
	}
	p := sharePlan{what: in.What, details: core.SceneDetails{Title: in.Title, Date: in.Date, Studio: in.Studio, Performers: in.Performers}.Trim()}
	if err := errors.Join(p.details.Validate(), p.details.CheckLimits()); err != nil {
		return sharePreviewOutput{}, invalid("%s", err)
	}
	var err error
	if p.video, err = m.oneVideo(in.Folder, in.Path, in.ID); err != nil {
		return sharePreviewOutput{}, err
	}
	if p.root, err = p.video.folder.root(); err != nil {
		return sharePreviewOutput{}, err
	}
	unlock, err := m.lock(ctx)
	if err != nil {
		return sharePreviewOutput{}, err
	}
	defer unlock()
	tell := progress(ctx)
	switch in.What {
	case shareSubtitle:
		err = m.planUpload(ctx, tell, in, &p)
	case shareDetails:
		err = m.planDetails(ctx, in, &p)
	default:
		err = invalid("what must be %s or %s", shareSubtitle, shareDetails)
	}
	if err != nil {
		return sharePreviewOutput{}, err
	}
	if b, err := json.Marshal([]any{p.upload, p.details}); err != nil || strings.Contains(string(b), m.cfg.token) {
		return sharePreviewOutput{}, &mcpError{Code: "refused", Message: "what would be published contains the account token itself; take it out of the file or the text first"}
	}
	m.warn(&p)
	return m.showShare(previews.Add(m.previews, toolSharePreview, p), 0)
}

func (m *mcpServer) noToken() error {
	return &mcpError{Code: "no_token", Message: fmt.Sprintf(
		"sharing needs an account token, and this server has none: create an account at %s, copy the token from %s, and set it as MOANDROP_TOKEN in the app's settings for this server. Never ask for it in the chat",
		core.RegisterURL(m.serverURL()), core.AccountURL(m.serverURL()))}
}

func (m *mcpServer) planDetails(ctx context.Context, in sharePreviewInput, p *sharePlan) error {
	if in.Subtitle != "" || in.Lang != "" || in.Authorship != "" || in.Generated || in.Kind != "" || in.KindLabel != "" || in.Revises != 0 {
		return invalid("with what: details only title, date, studio and performers are sent; the other arguments are for a subtitle")
	}
	if p.details.Empty() {
		return invalid("%s", core.DetailsEmptyMessage)
	}
	if err := m.need(ctx, core.FeatureMetadata, core.DetailsUnsupportedMessage); err != nil {
		return err
	}
	oshash, err := m.oshash(ctx, p.video)
	p.oshash = oshash
	return err
}

// oshash reads two small pieces of the video, without ffmpeg.
func (m *mcpServer) oshash(ctx context.Context, v mcpVideo) (string, error) {
	read := core.FingerprintFile
	if m.cfg.fingerprint != nil {
		read = func(ctx context.Context, _, _, path string) (core.Fingerprint, error) {
			return m.cfg.fingerprint(ctx, path)
		}
	}
	fp, err := read(ctx, "", "", v.path)
	if err != nil {
		return "", err
	}
	return fp.OSHash.String(), nil
}

func (m *mcpServer) planUpload(ctx context.Context, tell func(done, total float64, message string), in sharePreviewInput, p *sharePlan) error {
	opts := core.PushOptions{Authorship: in.Authorship, Generated: in.Generated, Supersedes: in.Revises,
		Kind: in.Kind, KindLabel: strings.TrimSpace(in.KindLabel), SceneDetails: p.details}
	if err := errors.Join(core.ValidateAuthorship(opts.Authorship), core.ValidateKind(opts.Kind, opts.KindLabel)); err != nil {
		return invalid("%s", err)
	}
	if in.Revises < 0 {
		return invalid("revises must be the id of a track")
	}
	sub, err := m.subtitleFile(p, in.Subtitle)
	if err != nil {
		return err
	}
	if p.file, err = below(p.root, sub); err != nil {
		return err
	}
	lang := strings.TrimSpace(in.Lang)
	if lang == "" {
		if lang = core.InferSidecarLang(sub); lang == "" {
			return invalid("the subtitle's file name does not say its language: ask the person and give lang")
		}
		p.notes = append(p.notes, "the language was read from the file name")
	}
	if _, err := core.ResolveCaptionLang(lang); err != nil {
		return invalid("lang: %q is not a language code such as en or pt-BR", clip(lang, 40))
	}
	body, err := m.subtitleText(p)
	if err != nil {
		return err
	}

	v, err := m.client.Version(ctx)
	if err != nil {
		return err
	}
	has := func(feature string) bool { return slices.Contains(v.Features, feature) }
	if in.Revises != 0 {
		if !has(core.FeatureRevisions) {
			return &mcpError{Code: "unsupported", Message: core.RevisionsUnsupportedMessage}
		}
		if err := m.describeRevised(ctx, has(core.FeaturePreview), p, in.Revises, lang); err != nil {
			return err
		}
	}
	if opts.Kind == "" {
		if opts.Kind = core.InferSidecarKind(sub); opts.Kind != "" && has(core.FeatureKinds) {
			p.notes = append(p.notes, "the kind was read from the file name")
		}
	}
	if opts.Authorship == "" {
		p.notes = append(p.notes, "authorship was not given, so the node records it as shared: a file the person passes along")
	}
	if opts.Kind != "" && !has(core.FeatureKinds) {
		opts.Kind, opts.KindLabel = "", ""
		p.notes = append(p.notes, core.KindsUnsupportedNote)
	}
	if (opts.Authorship != "" || opts.Generated) && !has("authorship") {
		p.notes = append(p.notes, "this node does not say that it records authorship or an AI declaration, so it may ignore them")
	}
	if !p.details.Empty() && !has(core.FeatureMetadata) {
		p.notes = append(p.notes, "this node does not say that it records scene details, so it may ignore them")
	}

	fp, err := m.fingerprint(ctx, tell, p.video)
	if err != nil {
		return err
	}
	if fp.DurationMs <= 0 {
		if fp.DurationMs, err = m.length(ctx, p.video); err != nil {
			return err
		}
	}
	p.oshash = fp.OSHash.String()
	p.upload = core.BuildUpload(p.video.path, lang, fp, []byte(body), opts)
	return nil
}

// length reads what the fingerprint lacks with --no-phash.
func (m *mcpServer) length(ctx context.Context, v mcpVideo) (int64, error) {
	ms, err := core.VideoLength(ctx, m.cfg.ffprobe, v.path)
	for _, known := range []struct {
		err       error
		code, add string
	}{
		{core.ErrNoFFprobe, "ffmpeg_missing", "; or start this server without --no-phash, and it can download one"},
		{core.ErrNoLength, "refused", ""},
	} {
		if errors.Is(err, known.err) {
			// The cause names paths on this computer.
			fmt.Fprintln(os.Stderr, m.redact("moandrop mcp: "+err.Error()))
			return 0, &mcpError{Code: known.code, Message: known.err.Error() + known.add}
		}
	}
	return ms, err
}

// subtitleFile finds the subtitle to share: the one named, or the only one.
func (m *mcpServer) subtitleFile(p *sharePlan, rel string) (string, error) {
	if rel != "" {
		_, target, err := p.video.folder.resolve(rel)
		if err == nil && isSubtitle(rel) && isSubtitle(target) {
			if info, serr := os.Stat(target); serr == nil && info.Mode().IsRegular() {
				return target, nil
			}
		}
		if e := (*mcpError)(nil); errors.As(err, &e) && e.Code != "not_found" {
			return "", err
		}
		return "", &mcpError{Code: "not_found", Message: "no .srt or .vtt file by that name in the folder"}
	}
	found, err := core.FindSidecars(p.video.path)
	if err != nil {
		return "", err
	}
	var names []string
	for _, c := range found {
		names = append(names, p.video.folder.named(p.root, c.Path).rel)
	}
	switch len(found) {
	case 0:
		return "", &mcpError{Code: "not_found", Message: "there is no subtitle beside the video; name one with subtitle"}
	case 1:
		// Resolved like a named one, since it may be a link.
		return m.subtitleFile(p, names[0])
	}
	return "", invalid("there are several subtitles beside the video; ask the person which one and name it with subtitle: %s", strings.Join(names[:min(len(names), maxListed)], ", "))
}

func isSubtitle(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".srt" || ext == ".vtt"
}

func (m *mcpServer) subtitleText(p *sharePlan) (string, error) {
	t, err := core.ReadText(p.root, p.file)
	if err != nil {
		return "", &mcpError{Code: "failed", Message: "the subtitle cannot be read: " + m.clean(diskReason(err))}
	}
	if err := core.CheckSubtitle(filepath.Base(p.file), t.Data); err != nil {
		return "", &mcpError{Code: "refused", Message: err.Error()}
	}
	if !core.HasCues(string(t.Data)) {
		return "", &mcpError{Code: "refused", Message: "the file has no line with times, so it is no subtitle"}
	}
	return string(t.Data), nil
}

// describeRevised looks up the track that would be revised, which may be
// somebody else's.
func (m *mcpServer) describeRevised(ctx context.Context, canLook bool, p *sharePlan, id int64, lang string) error {
	if !canLook {
		return nil
	}
	old, err := m.client.PreviewTrack(ctx, id, 0)
	if status, ok := client.StatusCode(err); ok && status == http.StatusNotFound {
		return &mcpError{Code: "not_found", Message: fmt.Sprintf("revises: the node has no track %d", id)}
	}
	if err != nil {
		return err
	}
	p.notes = append(p.notes, fmt.Sprintf("track %d, which this would revise, is in %s, made by %s: %s", id, clip(old.Lang, 40), madeBy(old.Generated, old.GeneratedSource), core.PreviewFacts(old, 0)))
	a, aerr := core.ResolveCaptionLang(old.Lang)
	b, berr := core.ResolveCaptionLang(lang)
	if aerr == nil && berr == nil && a.Base != b.Base {
		p.warnings = append(p.warnings, fmt.Sprintf("track %d is in another language, so the node will refuse this", id))
	}
	return nil
}

// fieldMeaning explains the fields of both requests.
var fieldMeaning = map[string]string{
	"oshash":      "fingerprint of this exact file; public",
	"phash":       "fingerprint of the picture, which names the video in any encoding; public",
	"duration_ms": "length of the video; public",
	"lang":        "public",
	"body":        "the subtitle itself, in text below; public, for anyone to download and use (CC0)",
	"stem":        "the video's file name; shown to everybody, tidied up, as the title while there is no better one",
	"title":       "public",
	"date":        "public",
	"studio":      "public",
	"performers":  "public",
	"kind":        "public",
	"kind_label":  "public",
	"generated":   "public label that it is AI-made; it can never be withdrawn",
	"supersedes":  "offers this as the new version of that track, to everybody who looks it up",
}

func authorshipMeaning(v string) string {
	switch v {
	case core.AuthorshipCredited:
		return "says that you made it; your account name shows beside it for everybody"
	case core.AuthorshipUncredited:
		return "says that you made it; only the node's moderators see that"
	}
	return "says that you pass along a file you found"
}

// sends lists the request field by field, from the very JSON that goes out,
// so that no value can be missing.
func (p sharePlan) sends() ([]sentValue, error) {
	var request any = p.upload
	if p.what == shareDetails {
		request = p.entry()
	}
	b, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(&fields); err != nil {
		return nil, err
	}
	order := []string{"title", "date", "studio", "performers", "stem", "lang", "kind", "kind_label", "authorship", "generated", "supersedes", "body", "oshash", "phash", "duration_ms"}
	for name := range fields {
		if !slices.Contains(order, name) {
			order = append(order, name)
		}
	}
	var out []sentValue
	for _, name := range order {
		v, ok := fields[name]
		if !ok {
			continue
		}
		seen := fieldMeaning[name]
		switch name {
		case "body":
			v = fmt.Sprintf("%d bytes", len(p.upload.Body))
		case "authorship":
			seen = authorshipMeaning(p.upload.Authorship)
		}
		if seen == "" {
			seen = "public"
		}
		out = append(out, sentValue{Field: name, Value: v, Seen: seen})
	}
	return out, nil
}

func (p sharePlan) entry() client.MetadataEntry {
	return client.MetadataEntry{OSHash: p.oshash, Title: p.details.Title, Date: p.details.Date, Studio: p.details.Studio, Performers: p.details.Performers}
}

func (m *mcpServer) warn(p *sharePlan) {
	w := []string{"this is public and cannot be taken back from here; only the node's operator can remove it"}
	if p.what == shareSubtitle {
		w = append(w, "the video's file name is published with it: "+p.upload.Stem)
		if p.upload.Generated {
			w = append(w, "the AI-generated label can never be withdrawn, not even by a later upload")
		}
		if p.upload.Authorship == core.AuthorshipCredited {
			w = append(w, "your account name will show beside the subtitle")
		}
	}
	if u, err := url.Parse(m.cfg.server); err == nil && u.Scheme == "http" && !isLocal(u.Hostname()) {
		w = append(w, "the address of the node starts with http, so all of this and the account token travel unencrypted")
	}
	p.warnings = append(w, p.warnings...)
}

func isLocal(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

func (m *mcpServer) showShare(seen previews.Preview[sharePlan], offset int) (sharePreviewOutput, error) {
	p := seen.Value
	sends, err := p.sends()
	if err != nil {
		return sharePreviewOutput{}, err
	}
	ref := m.ref(p.video)
	out := sharePreviewOutput{
		PreviewID: seen.ID, ExpiresAt: seen.Expires.UTC().Format(time.RFC3339), What: p.what, Video: &ref, Sends: sends, Warnings: p.warnings,
		SentTo:  m.serverURL(),
		Account: "the one whose token this server was started with; the token goes along to prove it and is not shown here. The node has no way to ask for the account's name, but keeps with the entry who sent it",
		Notes:   append(slices.Clone(p.notes), "the node also sees your network address, as with every request"),
	}
	if p.what == shareSubtitle {
		out.File = filepath.ToSlash(p.file)
		text := partOf(p.upload.Body, offset, longText)
		out.Text = &text
		if text.NextOffset > 0 {
			out.Notes = append(out.Notes, "only a part of the subtitle is shown; the rest can be asked for with text_offset")
		}
	}
	return out, nil
}

type shareInput struct {
	PreviewID string `json:"preview_id" jsonschema:"the preview_id of the preview the person agreed to; it works once, for an hour"`
}

type shareOutput struct {
	jobField
	What      string `json:"what,omitempty"`
	Message   string `json:"message,omitempty" jsonschema:"what came of it"`
	TrackID   int64  `json:"track_id,omitempty"`
	ReleaseID int64  `json:"release_id,omitempty"`
	URL       string `json:"url,omitempty" jsonschema:"the release's page"`
	Duplicate bool   `json:"duplicate,omitempty" jsonschema:"the node had this subtitle already"`
}

func (o shareOutput) cutShort() bool   { return false }
func (o shareOutput) achieved() string { return o.Message }

// publisher is the only client that has the token.
func (m *mcpServer) publisher() *client.Client {
	c := client.New(m.cfg.server, m.cfg.token)
	// The person agreed to this address and no other.
	c.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func (m *mcpServer) share(ctx context.Context, _ *mcp.CallToolRequest, in shareInput) (shareOutput, error) {
	seen, claim, err := previews.Take[sharePlan](m.previews, toolSharePreview, in.PreviewID)
	if err != nil {
		return shareOutput{}, noPreview(toolSharePreview)
	}
	p := seen.Value
	if err := m.unchanged(ctx, p); err != nil {
		if ctx.Err() != nil {
			claim.Back()
		}
		return shareOutput{}, err
	}
	// Reading the video again may have taken a while.
	if claim.Expired() != nil {
		return shareOutput{}, noPreview(toolSharePreview)
	}
	tell := progress(ctx)
	tell(0, 0, "publishing")
	out := shareOutput{What: p.what}
	sent := false
	err = core.WithRetry429(ctx, func(w time.Duration) { tell(0, 0, core.ServerBusyMessage(w)) }, func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sent = true
		serr := m.send(ctx, p, &out)
		if status, ok := client.StatusCode(serr); ok && status == http.StatusTooManyRequests {
			sent = false
		}
		return serr
	})
	if err == nil {
		return out, nil
	}
	if !sent {
		claim.Back()
		return shareOutput{}, err
	}
	return shareOutput{}, m.shareError(err)
}

func (m *mcpServer) send(ctx context.Context, p sharePlan, out *shareOutput) error {
	if p.what == shareDetails {
		res, err := core.ContributeDetailsFor(ctx, m.publisher(), p.oshash, p.details)
		if err != nil {
			return err
		}
		if res.Error != "" {
			return &mcpError{Code: "refused", Message: "the node refused the details: " + clip(m.redact(res.Error), 300)}
		}
		out.Message, out.ReleaseID = res.Message(), res.ReleaseID
	} else {
		res, err := core.SendUpload(ctx, m.publisher(), p.upload)
		if err != nil {
			return err
		}
		out.Message, out.TrackID, out.ReleaseID, out.Duplicate = clip(res.Message(), 500), res.TrackID, res.ReleaseID, res.Duplicate
	}
	if out.ReleaseID > 0 {
		out.URL = core.ReleaseURL(m.serverURL(), out.ReleaseID)
	}
	return nil
}

// unchanged compares the files with what the preview showed.
func (m *mcpServer) unchanged(ctx context.Context, p sharePlan) error {
	changed := func(what string) error {
		return &mcpError{Code: "changed", Message: what + " changed since the preview, so nothing was sent; make a new preview and show it to the person"}
	}
	if err := rootOf(p.video.folder, p.root); err != nil {
		return err
	}
	if oshash, err := m.oshash(ctx, p.video); ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil || oshash != p.oshash {
		return changed("the video")
	}
	if p.what == shareSubtitle {
		if now, err := core.ReadText(p.root, p.file); err != nil || string(now.Data) != p.upload.Body {
			return changed("the subtitle")
		}
	}
	return nil
}

// shareError words a failure after the request went out.
func (m *mcpServer) shareError(err error) error {
	var known *mcpError
	if errors.As(err, &known) {
		return known
	}
	const again = "; to try again, make a new preview: the node never stores the same subtitle twice"
	status, answered := client.StatusCode(err)
	switch {
	case !answered:
		return &mcpError{Code: "uncertain", Message: "the node gave no usable answer, so it is not known whether this was published" + again}
	case status == http.StatusUnauthorized:
		return &mcpError{Code: "no_token", Message: "the node does not accept the account token; nothing was published. The person can copy the current one from " + core.AccountURL(m.serverURL()) + " into the app's settings for this server"}
	case status >= 500:
		return &mcpError{Code: "uncertain", Message: fmt.Sprintf("the node answered with HTTP %d, so it is not known whether this was published", status) + again}
	case status < 400:
		return &mcpError{Code: "refused", Message: "the node sent this on to another address, which was not followed; nothing was published there. --server may need the node's current address"}
	}
	reason := m.nodeReason(err)
	for _, e := range []error{client.ErrSupersedeNotFound, client.ErrSupersedeConflict, client.ErrSupersedeLocked} {
		if errors.Is(err, e) {
			reason = core.ExplainError(err).Error()
		}
	}
	if reason == "" {
		reason = "it gave no reason"
	}
	return &mcpError{Code: "refused", Message: fmt.Sprintf("the node refused it (HTTP %d) and published nothing: %s", status, reason)}
}
