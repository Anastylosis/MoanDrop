package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

// dialogWindow returns a fresh window with a shown dialog attached to it —
// each case gets its own so a tapped/dismissed dialog from one case can
// never leak an overlay into the next.
func dialogWindow() fyne.Window {
	return test.NewWindow(widget.NewLabel(""))
}

func TestShowAgeGate_Accept(t *testing.T) {
	win := dialogWindow()
	var got *bool
	showAgeGate(win, func(accepted bool) { got = &accepted })

	tapButtonOn(t, win, "I'm 18 or older")
	if got == nil || !*got {
		t.Fatalf("onDecision = %v, want true", got)
	}
}

func TestShowAgeGate_Decline(t *testing.T) {
	win := dialogWindow()
	var got *bool
	showAgeGate(win, func(accepted bool) { got = &accepted })

	tapButtonOn(t, win, "Exit")
	if got == nil || *got {
		t.Fatalf("onDecision = %v, want false — decline must exit, not degrade", got)
	}
}

func TestConfirmOverwrite_Confirm(t *testing.T) {
	win := dialogWindow()
	called := false
	confirmOverwrite(win, "/videos/scene.en.srt", func() { called = true })

	if !strings.Contains(strings.Join(collectTexts(topOverlay(win)), "\n"), "/videos/scene.en.srt") {
		t.Error("confirm dialog never shows the sidecar path")
	}

	tapButtonOn(t, win, "Replace")
	if !called {
		t.Error("onConfirm was not called after tapping Replace")
	}
}

func TestConfirmOverwrite_Cancel(t *testing.T) {
	win := dialogWindow()
	called := false
	confirmOverwrite(win, "/videos/scene.en.srt", func() { called = true })

	tapButtonOn(t, win, "Cancel")
	if called {
		t.Error("onConfirm was called after tapping Cancel, want no callback")
	}
}

func TestShowNoMatch_WithPHashOmitsHint(t *testing.T) {
	win := dialogWindow()
	showNoMatch(win, true)

	all := strings.Join(collectTexts(topOverlay(win)), "\n")
	if !strings.Contains(all, core.NoMatchMessage) {
		t.Errorf("dialog text = %q, want core.NoMatchMessage", all)
	}
	if !strings.Contains(all, core.NoMatchCoverage) || !strings.Contains(all, core.NoMatchShareGUI) {
		t.Errorf("dialog text = %q, want the coverage note and the share invitation", all)
	}
	if strings.Contains(all, core.NoPhashOnlyHint) {
		t.Errorf("dialog text = %q, a phash search must not show the oshash-only hint", all)
	}
}

func TestShowNoMatch_WithoutPHashAddsHint(t *testing.T) {
	win := dialogWindow()
	showNoMatch(win, false)

	all := strings.Join(collectTexts(topOverlay(win)), "\n")
	if !strings.Contains(all, core.NoMatchMessage) || !strings.Contains(all, core.NoPhashOnlyHint) {
		t.Errorf("dialog text = %q, want both the message and the oshash-only hint", all)
	}
}

func TestShowFFmpegMissing_FallbackAndWording(t *testing.T) {
	win := dialogWindow()
	wantErr := errors.New("ffmpeg not found: install it")
	called := false
	showFFmpegMissing(win, wantErr, func() { called = true })

	if !strings.Contains(strings.Join(collectTexts(topOverlay(win)), "\n"), wantErr.Error()) {
		t.Errorf("dialog does not render the resolver's own error text %q", wantErr.Error())
	}

	tapButtonOn(t, win, "Match without ffmpeg")
	if !called {
		t.Error("onFallback was not called after tapping Match without ffmpeg")
	}
}

func TestShowFFmpegMissing_Cancel(t *testing.T) {
	win := dialogWindow()
	called := false
	showFFmpegMissing(win, errors.New("nope"), func() { called = true })

	tapButtonOn(t, win, "Cancel")
	if called {
		t.Error("onFallback was called after Cancel, want no callback")
	}
}

func TestPromptDownvoteReason_NoChoiceSendsNothing(t *testing.T) {
	win := dialogWindow()
	called := false
	promptDownvoteReason(win, func(string, string) { called = true })

	if !strings.Contains(strings.Join(collectTexts(topOverlay(win)), "\n"), downvoteReasonText) {
		t.Error("dialog does not explain why a reason is required")
	}
	tapButtonOn(t, win, "Vote")
	if called {
		t.Error("onReason was called without a reason, want it blocked client-side")
	}
}

func TestPromptDownvoteReason_SendsServerValueAndNote(t *testing.T) {
	win := dialogWindow()
	var gotReason, gotNote string
	promptDownvoteReason(win, func(reason, note string) { gotReason, gotNote = reason, note })

	findRadioGroup(topOverlay(win)).SetSelected("Out of sync")
	test.Type(findEntry(topOverlay(win)), " two seconds late ")
	tapButtonOn(t, win, "Vote")
	if gotReason != "out_of_sync" || gotNote != "two seconds late" {
		t.Errorf("reason = %q note = %q", gotReason, gotNote)
	}
}

func TestPromptDownvoteReason_Cancel(t *testing.T) {
	win := dialogWindow()
	called := false
	promptDownvoteReason(win, func(string, string) { called = true })

	tapButtonOn(t, win, "Cancel")
	if called {
		t.Error("onReason was called after Cancel, want no callback")
	}
}

func TestAskShareOptions_Kind(t *testing.T) {
	ask := func(kind, label, choose, typed string) *core.PushOptions {
		t.Helper()
		win := dialogWindow()
		var got *core.PushOptions
		askShareOptions(win, shareAsk{path: "/v/s.en.srt", lang: "en", authorship: core.AuthorshipShared, withKind: true, kind: kind, kindLabel: label},
			func(o core.PushOptions) { got = &o })
		if choose != "" {
			findSelect(topOverlay(win)).SetSelected(core.KindDescriptions[choose])
		}
		if typed != "" {
			findEntryByPlaceholder(topOverlay(win), kindLabelPlaceholder).SetText(typed)
		}
		tapButtonOn(t, win, shareOptionsConfirm)
		return got
	}
	for _, c := range []struct{ kind, label, choose, typed, want, wantLabel string }{
		{want: ""}, // nobody said anything
		{kind: core.KindSDH, want: core.KindSDH},
		{kind: core.KindSDH, choose: core.KindDefault, want: core.KindDefault},
		{choose: core.KindForced, want: core.KindForced},
		{kind: core.KindOther, label: "commentary", want: core.KindOther, wantLabel: "commentary"},
		{kind: core.KindOther, label: "commentary", choose: core.KindCC, want: core.KindCC},
		{choose: core.KindOther, typed: "songs", want: core.KindOther, wantLabel: "songs"},
	} {
		got := ask(c.kind, c.label, c.choose, c.typed)
		if got == nil || got.Kind != c.want || got.KindLabel != c.wantLabel {
			t.Errorf("%+v: got %+v", c, got)
		}
	}
	if ask("", "", core.KindOther, "") != nil {
		t.Error("kind other without a label must not be shared")
	}
}

func TestAskShareOptions_DefaultsToRememberedAuthorshipAndNoDeclaration(t *testing.T) {
	win := dialogWindow()
	var got *core.PushOptions
	askShareOptions(win, shareAsk{path: "/videos/scene.en.srt", lang: "en", authorship: core.AuthorshipUncredited}, func(opts core.PushOptions) { got = &opts })

	ov := topOverlay(win)
	if all := strings.Join(collectTexts(ov), "\n"); !strings.Contains(all, "scene.en.srt") {
		t.Errorf("dialog text = %q, want the file name", all)
	}
	// Radio options and a check's text are widget state, not labels, so the
	// text walker can't see them — read the widgets themselves.
	group := findRadioGroup(ov)
	if group == nil {
		t.Fatal("dialog has no authorship choice")
	}
	for _, a := range core.AuthorshipOrder {
		if !slices.Contains(group.Options, core.AuthorshipDescriptions[a]) {
			t.Errorf("dialog never offers %q", a)
		}
	}
	if check := findCheck(ov); check == nil || check.Text != core.GeneratedDeclarationLabel {
		t.Errorf("declaration checkbox = %v, want %q", check, core.GeneratedDeclarationLabel)
	}

	tapButtonOn(t, win, shareOptionsConfirm)
	if got == nil {
		t.Fatal("onShare was not called after confirming")
	}
	if got.Authorship != core.AuthorshipUncredited || got.Generated {
		t.Errorf("opts = %+v, want the remembered authorship and no declaration", *got)
	}
}

func TestAskShareOptions_Cancel(t *testing.T) {
	win := dialogWindow()
	called := false
	askShareOptions(win, shareAsk{path: "/videos/scene.en.srt", lang: "en", authorship: core.AuthorshipShared}, func(core.PushOptions) { called = true })

	tapButtonOn(t, win, "Cancel")
	if called {
		t.Error("onShare was called after Cancel, want no callback")
	}
}

func TestShowError_RewordsRateLimit(t *testing.T) {
	win := dialogWindow()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	_, err := client.New(srv.URL, "").Version(context.Background())
	if err == nil {
		t.Fatal("want a 429 error")
	}

	showError(win, err)
	all := strings.Join(collectTexts(topOverlay(win)), "\n")
	if !strings.Contains(all, "30s") {
		t.Errorf("dialog text = %q, want the server's Retry-After wait", all)
	}
}
