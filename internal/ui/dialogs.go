package ui

import (
	"fmt"
	"path/filepath"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"github.com/Anastylosis/MoanDrop/internal/core"
)

// ageGateText is the one-time 18+ confirmation, phrased to match the
// server's own age gate at moansubs.org.
const ageGateText = "moansubs.org indexes subtitles for adult video. By continuing you confirm you are 18 or older (or the age of majority where you live)."

// showAgeGate asks the one-time 18+ question; onDecision must quit the app
// on false — decline means exit, not a degraded mode.
func showAgeGate(win fyne.Window, onDecision func(accepted bool)) {
	d := dialog.NewConfirm("Before you continue", ageGateText, onDecision, win)
	d.SetConfirmText("I'm 18 or older")
	d.SetDismissText("Exit")
	d.Show()
}

// showFFmpegMissing surfaces the resolver's own error text — the CLI's
// guidance — and offers --no-phash as a button instead of a flag.
func showFFmpegMissing(win fyne.Window, err error, onFallback func()) {
	d := dialog.NewConfirm("ffmpeg not found", err.Error()+"\n\nYou can still match this file by its exact bytes, without ffmpeg — other encodes of the same video won't be found.", func(ok bool) {
		if ok {
			onFallback()
		}
	}, win)
	d.SetConfirmText("Match without ffmpeg")
	d.SetDismissText("Cancel")
	d.Show()
}

// showNoMatch renders the CLI's exit-2 guidance verbatim.
func showNoMatch(win fyne.Window, hadPHash bool) {
	msg := core.NoMatchMessage
	if !hadPHash {
		msg += "\n" + core.NoPhashOnlyHint
	}
	msg += "\n\n" + core.NoMatchCoverage + "\n" + core.NoMatchShareGUI
	dialog.ShowInformation("No match", msg, win)
}

// confirmOverwrite asks before an existing sidecar is replaced — the file
// may be a hand-made subtitle, so silence is never an option (core.ErrSidecarExists).
func confirmOverwrite(win fyne.Window, path string, onConfirm func()) {
	d := dialog.NewConfirm("Subtitle already exists",
		fmt.Sprintf("%s already exists.\n\nReplace it?", path),
		func(ok bool) {
			if ok {
				onConfirm()
			}
		}, win)
	d.SetConfirmText("Replace")
	d.SetDismissText("Cancel")
	d.SetConfirmImportance(widget.DangerImportance)
	d.Show()
}

// showError routes every error through core.ExplainError, so a 429 reads
// as "try again in Ns" here exactly as it does on the CLI.
func showError(win fyne.Window, err error) {
	dialog.ShowError(core.ExplainError(err), win)
}

// shareOptionsConfirm is the share-options dialog's confirm button — not
// "Share", which the sidecar rows behind the dialog already use.
const shareOptionsConfirm = "Share now"

// shareAsk is what the share-options dialog starts from: the remembered
// authorship, and the kind the file's name or the revised track suggests.
type shareAsk struct {
	path, lang      string
	authorship      string
	kind, kindLabel string
	withDetails     bool // the node stores scene details (feature "metadata")
	withKind        bool // the node records kinds
}

// askShareOptions asks what the uploader wants to say about the subtitle
// beyond its language: authorship (the server's closed vocabulary, worded
// by core.AuthorshipDescriptions), the voluntary AI-generated declaration,
// and, where the node takes them, its kind and the scene's details. onShare
// is never called on cancel.
func askShareOptions(win fyne.Window, ask shareAsk, onShare func(opts core.PushOptions)) {
	labels := make([]string, 0, len(core.AuthorshipOrder))
	for _, a := range core.AuthorshipOrder {
		labels = append(labels, core.AuthorshipDescriptions[a])
	}
	group := widget.NewRadioGroup(labels, nil)
	group.Required = true
	group.SetSelected(core.AuthorshipDescriptions[ask.authorship])

	generated := widget.NewCheck(core.GeneratedDeclarationLabel, nil)

	content := container.NewVBox(
		widget.NewLabelWithStyle("Who made it?", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		group,
		generated,
	)
	var kind *kindPicker
	if ask.withKind {
		kind = newKindPicker(ask.kind, ask.kindLabel)
		content.Add(widget.NewLabelWithStyle("What kind is it?", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		content.Add(kind.choice)
		content.Add(kind.label)
	}
	var form *sceneForm
	if ask.withDetails {
		form = newSceneForm()
		content.Add(widget.NewLabelWithStyle(core.SceneDetailsHeading, fyne.TextAlignLeading, fyne.TextStyle{Bold: true}))
		for _, o := range form.objects() {
			content.Add(o)
		}
	}
	d := dialog.NewCustomConfirm(
		fmt.Sprintf("Share %s (%s)", filepath.Base(ask.path), ask.lang),
		shareOptionsConfirm, "Cancel", content, func(ok bool) {
			if !ok {
				return
			}
			opts := core.PushOptions{
				Authorship: authorshipFromLabel(group.Selected),
				Generated:  generated.Checked,
			}
			if kind != nil {
				opts.Kind, opts.KindLabel = kind.value()
				if err := core.ValidateKind(opts.Kind, opts.KindLabel); err != nil {
					showError(win, err)
					return
				}
			}
			if form != nil {
				opts.SceneDetails = form.details()
				if err := opts.Validate(); err != nil {
					showError(win, err)
					return
				}
			}
			onShare(opts)
		}, win)
	d.Show()
}

// kindPicker is the kind choice plus the label only "other" takes.
type kindPicker struct {
	choice  *widget.Select
	label   *widget.Entry
	initial string
}

const kindLabelPlaceholder = "e.g. commentary"

func newKindPicker(kind, label string) *kindPicker {
	k := &kindPicker{label: widget.NewEntry(), initial: kind}
	k.label.SetPlaceHolder(kindLabelPlaceholder)
	k.label.SetText(label)
	k.choice = widget.NewSelect(kindChoices(), func(chosen string) {
		if kindFromChoice(chosen) == core.KindOther {
			k.label.Show()
		} else {
			k.label.Hide()
		}
	})
	if kind == "" {
		kind = core.KindDefault
	}
	k.choice.SetSelected(core.KindDescriptions[kind])
	return k
}

// value says nothing when nobody did, so sharing a file again never relabels
// a track as ordinary.
func (k *kindPicker) value() (kind, label string) {
	kind = kindFromChoice(k.choice.Selected)
	if kind == core.KindDefault && k.initial == "" {
		return "", ""
	}
	if kind == core.KindOther {
		label = k.label.Text
	}
	return kind, label
}

func kindChoices() []string {
	out := make([]string, 0, len(core.KindOrder))
	for _, k := range core.KindOrder {
		out = append(out, core.KindDescriptions[k])
	}
	return out
}

func kindFromChoice(choice string) string {
	for _, k := range core.KindOrder {
		if core.KindDescriptions[k] == choice {
			return k
		}
	}
	return core.KindDefault
}

// authorshipFromLabel maps a radio label back to its vocabulary value;
// anything unexpected (there is nothing else in the group) reads as shared.
func authorshipFromLabel(label string) string {
	for _, a := range core.AuthorshipOrder {
		if core.AuthorshipDescriptions[a] == label {
			return a
		}
	}
	return core.AuthorshipShared
}

// downvoteReasonText is the one-sentence explainer shown alongside the
// entry: the server requires a reason on a down-vote (client.Vote's doc
// comment) so down-votes stay accountable rather than anonymous.
const downvoteReasonText = "A down-vote needs a reason — the server requires one so down-votes stay accountable."

// promptDownvoteReason asks for one of the reasons the server takes, plus an
// optional note. onReason is never called on cancel or without a choice.
func promptDownvoteReason(win fyne.Window, onReason func(reason, note string)) {
	msg := widget.NewLabel(downvoteReasonText)
	msg.Wrapping = fyne.TextWrapWord
	labels := make([]string, 0, len(core.VoteReasons))
	for _, r := range core.VoteReasons {
		labels = append(labels, r.Label)
	}
	group := widget.NewRadioGroup(labels, nil)
	entry := widget.NewEntry()
	entry.SetPlaceHolder("anything to add? (optional, shown with your name)")
	content := container.NewVBox(msg, group, entry)
	d := dialog.NewCustomConfirm("Down-vote reason", "Vote", "Cancel", content, func(ok bool) {
		if !ok {
			return
		}
		reason, err := core.VoteReasonFromLabel(group.Selected)
		if err != nil {
			showError(win, err)
			return
		}
		note, err := core.CheckVoteNote(entry.Text)
		if err != nil {
			showError(win, err)
			return
		}
		onReason(reason, note)
	}, win)
	d.Show()
}

// askLanguage prompts for a subtitle's language when its filename carried
// no parseable tag — the multi-file drop and manual-picker paths, where the
// name is whatever the user happened to save it as. onLang is never called
// on cancel or an empty entry.
func askLanguage(win fyne.Window, subtitlePath string, onLang func(lang string)) {
	entry := widget.NewEntry()
	entry.SetPlaceHolder("e.g. en")
	d := dialog.NewCustomConfirm(
		fmt.Sprintf("Language for %s", filepath.Base(subtitlePath)),
		"Share", "Cancel", entry, func(ok bool) {
			if !ok {
				return
			}
			lang := entry.Text
			if lang == "" {
				return
			}
			onLang(lang)
		}, win)
	d.Show()
}
