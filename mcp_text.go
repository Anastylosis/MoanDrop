package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Everything the server says passes here on its way out.

// hiddenRunes change what a person sees without being seen: they turn text
// around, take no space or move the cursor. Joiners and the common emoji
// selectors stay, since some scripts and emoji need them.
var hiddenRunes = regexp.MustCompile(`[\x{00}-\x{08}\x{0B}-\x{1F}\x{7F}-\x{9F}\x{AD}\x{034F}\x{061C}\x{115F}\x{1160}\x{17B4}\x{17B5}\x{180E}\x{200B}\x{200E}\x{200F}\x{2028}-\x{202E}\x{2060}-\x{206F}\x{2800}\x{3164}\x{FEFF}\x{FFA0}\x{FFF9}-\x{FFFB}\x{1D173}-\x{1D17A}\x{E0000}-\x{E0FFF}]`)

func visible(s string) string {
	return hiddenRunes.ReplaceAllStringFunc(s, func(r string) string { return fmt.Sprintf("[U+%04X]", []rune(r)[0]) })
}

// redact takes the account token out of a text. No tool puts it there, but a
// node knows it and could send it back.
func (m *mcpServer) redact(s string) string {
	if len(m.cfg.token) < 4 {
		return s
	}
	return strings.ReplaceAll(s, m.cfg.token, "[account token]")
}

func (m *mcpServer) say(s string) string { return visible(m.redact(s)) }

// polish is a result as it may leave: without the token, with nothing unseen
// in its texts and, under --hide-names, with only the fields that hideRules
// lets out.
func polish[Out any](m *mcpServer, tool string, out Out) (Out, error) {
	var clean Out
	b, err := json.Marshal(out)
	if err != nil {
		return clean, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber() // ids may be longer than a float keeps
	var v any
	if err := d.Decode(&v); err != nil {
		return clean, err
	}
	keep := func(string) bool { return true }
	if m.cfg.hideNames {
		keep = hideRules[tool].keeps
	}
	if b, err = json.Marshal(m.walk(v, "", keep)); err != nil {
		return clean, err
	}
	return clean, json.Unmarshal(b, &clean)
}

func (m *mcpServer) walk(v any, path string, keep func(path string) bool) any {
	switch v := v.(type) {
	case string:
		return m.say(v)
	case []any:
		for i := range v {
			v[i] = m.walk(v[i], path, keep)
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			p := strings.TrimPrefix(path+"."+k, ".")
			if keep(p) {
				out[m.say(k)] = m.walk(x, p, keep)
			}
		}
		return out
	}
	return v
}

// hideRule says for every field of a tool's answer whether it leaves under
// --hide-names. "a.*" is everything in a. What is in neither list stays here,
// and TestMCPHideRulesAreComplete fails for it.
type hideRule struct{ shown, hidden string }

func (r hideRule) keeps(path string) bool {
	for _, f := range strings.Fields(r.shown) {
		if in, all := strings.CutSuffix(f, ".*"); f == path || strings.HasPrefix(f, path+".") || (all && strings.HasPrefix(path, in+".")) {
			return true
		}
	}
	return false
}

const (
	hideJob    = " job.id job.tool job.state job.message job.done job.total job.started_at job.elapsed_seconds"
	hideTracks = "tracks.id tracks.lang tracks.made_by tracks.kind tracks.revision tracks.credited_to tracks.up tracks.down tracks.downloads"
	hideJobMid = " job.result job.error.code job.error.message"
)

var (
	// The node's catalogue says nothing about the person's files.
	hideReleases = under("releases", "release_id title studio performers "+hideTracks) + " total next_offset notes"
	hideMatch    = hideRule{
		shown: "video.id decision reason notes " + under("candidates", "confidence evidence for_release "+hideTracks) + hideJob,
		// What the video is says as much as its name does.
		hidden: "video.path " + under("candidates", "release_id title studio performers") + hideJobMid,
	}
	hideBatch = hideRule{
		shown: "folder total_videos counts.* available languages.* next_offset incomplete notes " +
			under("videos", "id status detail confidence languages written saved.lang saved.made_by candidates.confidence candidates.evidence candidates.languages") + hideJob,
		hidden: under("videos", "path release_id candidates.release_id candidates.title") + hideJobMid,
	}
)

// hideRules has no entry for the tools that are not offered then.
var hideRules = map[string]hideRule{
	toolSearch:   {shown: hideReleases},
	toolPreview:  {shown: "track_id lang made_by summary lines"},
	toolStats:    {shown: "version subtitles videos downloads_total generated_share languages.*"},
	toolTrending: {shown: under("releases", "release_id title studio performers languages downloads url") + " heading notes"},
	toolFolder:   hideBatch,
	toolSave:     hideBatch,
	toolVideo:    hideMatch,
	toolExact:    hideMatch,
	toolChosen: {
		shown:  "video.id lang made_by confidence evidence notes" + hideJob,
		hidden: "video.path file" + hideJobMid,
	},
	// A result in here has been through the rules of its own tool.
	toolJobStatus: {shown: strings.TrimSpace(hideJob+" job.result job.result.* job.error.code job.error.message") + strings.ReplaceAll(hideJob+" job.error.code job.error.message", "job.", "jobs."), hidden: "jobs.result"},
	toolStopJob:   {shown: strings.TrimSpace(hideJob + " job.error.code job.error.message"), hidden: "job.result"},
}

func under(object, fields string) string {
	words := strings.Fields(fields)
	for i, f := range words {
		words[i] = object + "." + f
	}
	return strings.Join(words, " ")
}

// textPart is a piece of a long text. A person agrees to all of it, so what is
// left out is said, and can be asked for.
type textPart struct {
	Text       string `json:"text"`
	Characters int    `json:"characters" jsonschema:"length of the whole text"`
	NextOffset int    `json:"next_text_offset,omitempty" jsonschema:"there is more: call the preview again with preview_id, entry if there is one, and this as text_offset"`
}

func partOf(text string, offset, size int) textPart {
	r := []rune(strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\r\n", "\n"))
	from := min(max(offset, 0), len(r))
	to := min(from+size, len(r))
	p := textPart{Text: string(r[from:to]), Characters: len(r)}
	if to < len(r) {
		p.NextOffset = to
	}
	return p
}

// serverURL is the node's address without a password that may be in it.
func (m *mcpServer) serverURL() string {
	u, err := url.Parse(m.cfg.server)
	if err != nil {
		return "the node this server was told to use"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return strings.TrimRight(u.String(), "/")
}

// nodeReason is what the node wrote about a refusal, or "".
func (m *mcpServer) nodeReason(err error) string {
	for e := err; e != nil; e = errors.Unwrap(e) {
		if _, body, ok := strings.Cut(e.Error(), ": HTTP "); ok {
			_, body, _ = strings.Cut(body, ": ")
			var j struct {
				Error string `json:"error"`
			}
			if json.Unmarshal([]byte(body), &j) == nil {
				return clip(m.redact(j.Error), 300)
			}
			return ""
		}
	}
	return ""
}
