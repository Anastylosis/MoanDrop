package ui

import (
	"context"
	"errors"
	"image"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

const (
	previewButtonText = "Preview"
	// Typing a shift should not start ffmpeg on every keystroke.
	frameDelay = 300 * time.Millisecond
)

var frameSize = fyne.NewSize(210, 119)

// openPreview fetches a track's sample and shows it, without downloading.
func (u *appUI) openPreview(videoPath string, tr TrackRow) {
	if u.previewBusy {
		return
	}
	u.withFeature(core.FeaturePreview, func(supported bool) {
		if !supported {
			dialog.ShowInformation("No preview", core.PreviewUnsupportedMessage, u.win)
			return
		}
		if u.previewBusy {
			return
		}
		u.previewBusy = true
		gen := u.matchGen
		c := client.New(serverURL(u.app.Preferences()), "")
		go func() {
			var p *client.Preview
			err := core.WithRetry429(context.Background(), u.busyNotice(gen), func() (perr error) {
				p, perr = c.PreviewTrack(context.Background(), tr.Track.ID, tr.ForRelease)
				return perr
			})
			fyne.Do(func() {
				u.previewBusy = false
				if gen != u.matchGen {
					return
				}
				if err != nil {
					showError(u.win, err)
					return
				}
				ffmpeg, _, _ := core.FindFFmpeg("", "")
				u.showPreview(videoPath, tr, p, ffmpeg)
			})
		}()
	})
}

// previewDialog is one open preview. Its fields are touched only on the UI
// goroutine; cancel stops the frames still being read for an older shift.
type previewDialog struct {
	facts, text *widget.Label
	entry       *widget.Entry
	save        *widget.Button
	frames      []*frameView
	cues        []client.PreviewCue

	preview           *client.Preview
	ffmpeg, videoPath string
	shift             time.Duration
	cancel            context.CancelFunc
}

func (u *appUI) showPreview(videoPath string, tr TrackRow, p *client.Preview, ffmpeg string) *previewDialog {
	d := &previewDialog{preview: p, ffmpeg: ffmpeg, videoPath: videoPath, cancel: func() {}}
	d.facts = widget.NewLabel("")
	d.facts.Wrapping = fyne.TextWrapWord
	d.text = widget.NewLabelWithStyle("", fyne.TextAlignLeading, fyne.TextStyle{Monospace: true})
	d.text.Wrapping = fyne.TextWrapWord

	frames := container.NewVBox()
	if ffmpeg == "" {
		frames.Add(widget.NewLabel(core.PreviewNoFramesNote))
	} else {
		note := widget.NewLabel(core.PreviewFramesNote)
		note.Wrapping = fyne.TextWrapWord
		row := container.NewGridWithColumns(3)
		d.cues = core.FrameCues(p)
		for _, c := range d.cues {
			f := newFrameView(c.Text)
			d.frames = append(d.frames, f)
			row.Add(f.Container)
		}
		frames.Add(note)
		frames.Add(row)
	}

	d.entry = widget.NewEntry()
	d.entry.SetText("0")
	d.entry.OnChanged = func(s string) {
		shift, err := core.ParseShift(s)
		if err != nil {
			d.save.Disable()
			return
		}
		d.save.Enable()
		if shift != d.shift {
			d.setShift(shift, frameDelay)
		}
	}
	step := func(label string, by time.Duration) *widget.Button {
		return widget.NewButton(label, func() {
			d.entry.SetText(trimUnit(core.FormatShift(d.shift + by)))
		})
	}
	shiftRow := container.NewHBox(
		widget.NewLabel("Shift by"),
		step("-1", -time.Second), step("-0.1", -100*time.Millisecond),
		container.NewGridWrap(fyne.NewSize(90, d.entry.MinSize().Height), d.entry),
		step("+0.1", 100*time.Millisecond), step("+1", time.Second),
		widget.NewLabel("seconds (+ shows the text later)"),
	)

	var dlg *dialog.CustomDialog
	d.save = widget.NewButtonWithIcon("Download", theme.DownloadIcon(), func() {
		tr.Shift = d.shift
		dlg.Hide()
		u.downloadTrackTo(videoPath, tr)
	})
	d.save.Importance = widget.HighImportance

	body := container.NewBorder(
		container.NewVBox(d.facts, frames, shiftRow), nil, nil, nil,
		container.NewVScroll(d.text))
	dlg = dialog.NewCustomWithoutButtons("Preview", body, u.win)
	dlg.SetButtons([]fyne.CanvasObject{widget.NewButton("Close", func() { dlg.Hide() }), d.save})
	dlg.SetOnClosed(func() { d.cancel() })
	d.setShift(0, 0)
	size := u.win.Canvas().Size()
	dlg.Resize(fyne.NewSize(size.Width*0.96, size.Height*0.96))
	dlg.Show()
	return d
}

func trimUnit(s string) string { return s[:len(s)-len(" s")] }

func (d *previewDialog) setShift(shift, delay time.Duration) {
	d.shift = shift
	d.facts.SetText(core.PreviewFacts(d.preview, shift))
	d.text.SetText(core.PreviewText(d.preview, shift))
	d.cancel()
	if len(d.frames) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	for _, f := range d.frames {
		f.setLoading()
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		for i, c := range d.cues {
			img, err := core.ExtractFrame(ctx, d.ffmpeg, d.videoPath, core.FrameTime(c, shift))
			if ctx.Err() != nil {
				return
			}
			fyne.Do(func() {
				if ctx.Err() == nil {
					d.frames[i].set(img, err)
				}
			})
		}
	}()
}

// frameView is one video frame with its subtitle line underneath.
type frameView struct {
	*fyne.Container
	img  *canvas.Image
	note *widget.Label
}

func newFrameView(text string) *frameView {
	bg := canvas.NewRectangle(screenBlack)
	bg.SetMinSize(frameSize)
	f := &frameView{img: &canvas.Image{FillMode: canvas.ImageFillContain}, note: widget.NewLabel("")}
	f.note.Alignment = fyne.TextAlignCenter
	f.note.Wrapping = fyne.TextWrapWord
	line := widget.NewLabel(text)
	line.Alignment = fyne.TextAlignCenter
	line.Truncation = fyne.TextTruncateEllipsis
	f.Container = container.NewVBox(container.NewStack(bg, f.img, container.NewCenter(f.note)), line)
	return f
}

func (f *frameView) setLoading() {
	f.note.SetText("…")
	f.note.Show()
}

func (f *frameView) set(img image.Image, err error) {
	f.img.Image = img
	f.img.Refresh()
	switch {
	case err == nil:
		f.note.Hide()
	case errors.Is(err, core.ErrNoFrame):
		f.note.SetText(core.ErrNoFrame.Error())
	default:
		f.note.SetText("couldn't read this frame")
	}
}
