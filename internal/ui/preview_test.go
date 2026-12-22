package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fyne.io/fyne/v2/test"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

func previewServer(t *testing.T, features ...string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/version", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"features": features})
	})
	mux.HandleFunc("GET /api/v1/subtitles/7/preview", func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("for_release"); got != "4" {
			t.Errorf("for_release = %q", got)
		}
		_, _ = w.Write([]byte(`{"id":7,"cues":1,"first_ms":10000,"last_ms":12000,"sections":[[{"start_ms":10000,"end_ms":12000,"text":"hello there"}]]}`))
	})
	mux.HandleFunc("GET /api/v1/subtitles/7", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":7,"lang":"en","body":"1\n00:00:10,000 --> 00:00:12,000\nhello there\n\n"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// noFFmpeg hides any installed ffmpeg, so no frame goroutine runs.
func noFFmpeg(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("MOANDROP_FFMPEG", "")
	t.Setenv("MOANDROP_FFPROBE", "")
}

func TestPreview_ShiftThenDownload(t *testing.T) {
	noFFmpeg(t)
	u, doneCh := newFlowApp(t)
	setServerURL(u.app.Preferences(), previewServer(t, core.FeaturePreview, "fit").URL)
	video := filepath.Join(t.TempDir(), "a.mp4")

	u.openPreview(video, TrackRow{Track: client.TrackSummary{ID: 7, Lang: "en"}, ForRelease: 4})
	waitDo(t, doneCh) // feature probe
	waitDo(t, doneCh) // the preview itself
	texts := strings.Join(collectTexts(topOverlay(u.win)), "\n")
	for _, want := range []string{"1 line, from 00:00:10 to 00:00:12.", "00:00:10  hello there", core.PreviewNoFramesNote} {
		if !strings.Contains(texts, want) {
			t.Errorf("preview lacks %q:\n%s", want, texts)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(video), "a.en.srt")); err == nil {
		t.Error("a preview wrote the subtitle")
	}

	tapButtonOn(t, u.win, "+1")
	tapButtonOn(t, u.win, "+1")
	tapButtonOn(t, u.win, "-0.1")
	if texts := collectTexts(topOverlay(u.win)); !slices.Contains(texts, "00:00:11  hello there") {
		t.Errorf("the text did not move: %v", texts)
	}
	tapButtonOn(t, u.win, "Download")
	waitDo(t, doneCh)
	data, err := os.ReadFile(filepath.Join(filepath.Dir(video), "a.en.srt"))
	if err != nil || !strings.Contains(string(data), "00:00:11,900 --> 00:00:13,900") {
		t.Errorf("sidecar: %v\n%s", err, data)
	}
	if !strings.Contains(u.status.Text, "shifted by +1.9 s") {
		t.Errorf("status = %q", u.status.Text)
	}
	if u.fitPrompt.Visible() {
		t.Error("asked for a fit verdict on a subtitle the user shifted")
	}
}

func TestPreview_UnsupportedServer(t *testing.T) {
	noFFmpeg(t)
	u, doneCh := newFlowApp(t)
	setServerURL(u.app.Preferences(), previewServer(t, "search").URL)
	u.openPreview("a.mp4", TrackRow{Track: client.TrackSummary{ID: 7, Lang: "en"}, ForRelease: 4})
	waitDo(t, doneCh)
	if texts := collectTexts(topOverlay(u.win)); !slices.Contains(texts, core.PreviewUnsupportedMessage) {
		t.Errorf("dialog = %v", texts)
	}
}

func TestPreview_BadShiftCannotBeSaved(t *testing.T) {
	u := newTestApp(test.NewApp())
	p := &client.Preview{Cues: 1, Sections: [][]client.PreviewCue{{{StartMs: 1000, EndMs: 2000, Text: "x"}}}}
	d := u.showPreview("a.mp4", TrackRow{}, p, "")
	d.entry.SetText("1.5x")
	if !d.save.Disabled() {
		t.Error("an unreadable shift left Download enabled")
	}
	d.entry.SetText("1.5")
	if d.save.Disabled() || d.shift != 1500*time.Millisecond {
		t.Errorf("a corrected shift: disabled=%v shift=%v", d.save.Disabled(), d.shift)
	}
}
