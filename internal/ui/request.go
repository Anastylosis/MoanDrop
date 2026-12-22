package ui

import (
	"context"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

// offerRequest adds the "Ask for subtitles" button after a no-match.
func (u *appUI) offerRequest(videoPath string, fp core.Fingerprint) {
	if !core.CanRequest(fp) {
		return
	}
	u.withFeature(core.FeatureRequests, func(supported bool) {
		if !supported {
			return
		}
		btn := widget.NewButtonWithIcon(core.RequestLabel, theme.MailComposeIcon(), func() { u.askRequest(videoPath, fp) })
		u.list.Add(container.NewHBox(btn))
		u.list.Refresh()
	})
}

func (u *appUI) askRequest(videoPath string, fp core.Fingerprint) {
	p := u.app.Preferences()
	if token(p) == "" {
		u.promptToken(func() { u.askRequest(videoPath, fp) })
		return
	}
	help := widget.NewLabel(core.RequestHelp)
	help.Wrapping = fyne.TextWrapWord
	title := widget.NewEntry()
	title.SetText(core.CleanStem(videoPath))
	title.SetPlaceHolder("title (optional)")
	lang := widget.NewEntry()
	lang.SetPlaceHolder("language, e.g. en")
	if langs, err := parseLangs(batchLangs(p)); err == nil {
		lang.SetText(langs[0])
	}
	d := dialog.NewCustomConfirm("Ask for subtitles", "Ask", "Cancel", container.NewVBox(help, title, lang), func(ok bool) {
		if ok {
			u.sendRequest(fp, lang.Text, title.Text)
		}
	}, u.win)
	d.Resize(fyne.NewSize(460, 0))
	d.Show()
}

func (u *appUI) sendRequest(fp core.Fingerprint, lang, title string) {
	if u.requestBusy {
		return
	}
	u.requestBusy = true
	gen := u.matchGen
	p := u.app.Preferences()
	c := client.New(serverURL(p), token(p))
	go func() {
		msg, err := core.RequestSubtitle(context.Background(), c, fp, lang, title)
		fyne.Do(func() {
			u.requestBusy = false
			if gen != u.matchGen {
				return
			}
			if err != nil {
				showError(u.win, err)
				return
			}
			u.setStatus(msg)
		})
	}()
}
