package core

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Anastylosis/MoanSubs/client"
)

// FeatureKinds is the node feature behind PushOptions.Kind.
const FeatureKinds = "kinds"

// Kinds are the server's closed vocabulary, declared by the uploader.
const (
	KindDefault = "default"
	KindCC      = "cc"
	KindSDH     = "sdh"
	KindForced  = "forced"
	KindOther   = "other"
)

// KindOrder is the order both surfaces list the kinds in.
var KindOrder = []string{KindDefault, KindSDH, KindCC, KindForced, KindOther}

// KindDescriptions is each kind's one-line wording.
var KindDescriptions = map[string]string{
	KindDefault: "ordinary subtitles",
	KindSDH:     "SDH: for the deaf and hard of hearing",
	KindCC:      "CC: closed captions",
	KindForced:  "forced: only the foreign-language lines",
	KindOther:   "other: say what in a few words",
}

const (
	// MaxKindLabelRunes mirrors the server's cap.
	MaxKindLabelRunes = 40
	// KindsUnsupportedNote is said when a stated kind cannot be recorded.
	KindsUnsupportedNote = "this node does not record a subtitle's kind; sharing it without one"
)

// ValidateKind accepts "" (say nothing) or one of KindOrder. label belongs to
// KindOther, which needs one.
func ValidateKind(kind, label string) error {
	if kind != "" && !slices.Contains(KindOrder, kind) {
		return fmt.Errorf("kind %q: want one of %s", kind, strings.Join(KindOrder, ", "))
	}
	label = strings.TrimSpace(label)
	switch {
	case kind == KindOther && label == "":
		return fmt.Errorf("kind %q needs a few words saying what it is", KindOther)
	case kind != KindOther && label != "":
		return fmt.Errorf("a kind label only goes with kind %q", KindOther)
	case utf8.RuneCountInString(label) > MaxKindLabelRunes:
		return fmt.Errorf("the kind label can be at most %d characters", MaxKindLabelRunes)
	case strings.ContainsFunc(label, unicode.IsControl):
		return fmt.Errorf("the kind label cannot contain control characters")
	}
	return nil
}

// KindTag is what a track list shows for a track's kind, "" for ordinary ones.
func KindTag(t client.TrackSummary) string {
	switch t.Kind {
	case "", KindDefault:
		return ""
	case KindOther:
		if t.KindLabel != nil && *t.KindLabel != "" {
			return *t.KindLabel
		}
	}
	return t.Kind
}

// InferSidecarKind reads the kind out of a name like <stem>.<lang>.sdh.srt.
func InferSidecarKind(subtitlePath string) string {
	_, kind := splitSidecarName(filepath.Base(subtitlePath))
	return kind
}

// filenameKind has no "other": that one needs a label no file name carries.
func filenameKind(segment string) string {
	switch s := strings.ToLower(segment); s {
	case KindSDH, KindCC, KindForced:
		return s
	}
	return ""
}
