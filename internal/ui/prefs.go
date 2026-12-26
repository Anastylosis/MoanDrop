package ui

import (
	"os"
	"slices"

	"fyne.io/fyne/v2"

	"github.com/Anastylosis/MoanDrop/internal/core"
)

// appID namespaces Fyne's Preferences storage on disk; changing it would
// orphan every existing user's saved server URL and age-gate acceptance.
const appID = "org.moansubs.moandrop"

const (
	prefServerURL     = "server-url"
	prefAgeAccepted   = "age-gate-accepted"
	prefToken         = "account-token"
	prefCloseBehavior = "close-behavior"
	prefAuthorship    = "share-authorship"
	prefBatchLangs    = "batch-langs"
	prefHideGenerated = "hide-generated"
	prefKind          = "preferred-kind"
)

// closeBehaviorHide/closeBehaviorQuit are the two SetCloseIntercept
// strategies Settings offers. Hide is the long-standing default, so an
// install with nothing saved yet (or an unrecognized value) keeps behaving
// exactly as before.
const (
	closeBehaviorHide = "hide"
	closeBehaviorQuit = "quit"
)

func closeBehavior(p fyne.Preferences) string {
	if p.StringWithFallback(prefCloseBehavior, closeBehaviorHide) == closeBehaviorQuit {
		return closeBehaviorQuit
	}
	return closeBehaviorHide
}

func setCloseBehavior(p fyne.Preferences, v string) {
	p.SetString(prefCloseBehavior, v)
}

// serverURL falls back to the CLI's own default so the two never diverge.
func serverURL(p fyne.Preferences) string {
	v := p.StringWithFallback(prefServerURL, core.DefaultServerURL)
	if v == "" {
		return core.DefaultServerURL
	}
	return v
}

func setServerURL(p fyne.Preferences, url string) {
	p.SetString(prefServerURL, url)
}

// ageGateAccepted reports whether this install already passed the one-time
// 18+ confirmation (see showAgeGate).
func ageGateAccepted(p fyne.Preferences) bool {
	return p.Bool(prefAgeAccepted)
}

func acceptAgeGate(p fyne.Preferences) {
	p.SetBool(prefAgeAccepted, true)
}

// token resolves the GUI's account token: the saved preference first, then
// MOANDROP_TOKEN as a fallback so a CLI user's env just works in the window
// too. Finding and downloading never call this — only sharing needs one.
func token(p fyne.Preferences) string {
	if v := p.String(prefToken); v != "" {
		return v
	}
	return os.Getenv("MOANDROP_TOKEN")
}

func setToken(p fyne.Preferences, tok string) {
	p.SetString(prefToken, tok)
}

// authorship is the share dialog's remembered authorship choice — someone
// who shares their own work shares it repeatedly, so the last answer is
// the best default. Anything unrecognized (or nothing saved yet) falls
// back to the server's own default, shared.
func authorship(p fyne.Preferences) string {
	v := p.String(prefAuthorship)
	if core.ValidateAuthorship(v) != nil || v == "" {
		return core.AuthorshipShared
	}
	return v
}

func setAuthorship(p fyne.Preferences, v string) {
	p.SetString(prefAuthorship, v)
}

func batchLangs(p fyne.Preferences) string {
	return p.StringWithFallback(prefBatchLangs, "en")
}

func setBatchLangs(p fyne.Preferences, v string) {
	p.SetString(prefBatchLangs, v)
}

// preferredLangs is the folder dialog's languages once somebody has set them;
// nil until then, so results keep the server's order.
func preferredLangs(p fyne.Preferences) []string {
	langs, err := parseLangs(p.String(prefBatchLangs))
	if err != nil {
		return nil
	}
	return langs
}

// preferredKind is "" for no preference.
func preferredKind(p fyne.Preferences) string {
	if v := p.String(prefKind); slices.Contains(core.KindOrder, v) {
		return v
	}
	return ""
}

func setPreferredKind(p fyne.Preferences, v string) {
	p.SetString(prefKind, v)
}
