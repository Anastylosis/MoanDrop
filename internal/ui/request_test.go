package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fyne.io/fyne/v2/test"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

func TestOfferRequest(t *testing.T) {
	var got client.SubtitleRequest
	features := []string{core.FeatureRequests}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/version" {
			_ = json.NewEncoder(w).Encode(map[string]any{"features": features})
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"id":1,"lang":"en","people":1}`))
	}))
	defer srv.Close()
	fp := core.Fingerprint{OSHash: "0123456789abcdef", DurationMs: 60000}

	u, doneCh := newFlowApp(t)
	setServerURL(u.app.Preferences(), srv.URL)
	setToken(u.app.Preferences(), "tok")
	u.offerSearch("/videos/Some.Scene.1080p.mp4", fp)
	waitDo(t, doneCh)
	if findButton(u.list, "Search") != nil {
		t.Error("search offered on a node without it")
	}
	tapButtonOn(t, u.win, core.RequestLabel)
	if e := findEntry(topOverlay(u.win)); e == nil || e.Text != "Some Scene" {
		t.Fatalf("title entry = %+v, want the cleaned stem", e)
	}
	test.Tap(findButton(topOverlay(u.win), "Ask"))
	waitDo(t, doneCh)
	if got.OSHash != "0123456789abcdef" || got.Lang != "en" || got.Title != "Some Scene" {
		t.Errorf("sent %+v", got)
	}
	if !strings.Contains(u.status.Text, "asked for en") {
		t.Errorf("status = %q", u.status.Text)
	}

	for name, c := range map[string]struct {
		features []string
		fp       core.Fingerprint
	}{
		"old node":    {nil, fp},
		"no duration": {[]string{core.FeatureRequests}, core.Fingerprint{OSHash: "0123456789abcdef"}},
	} {
		features = c.features
		u, doneCh := newFlowApp(t)
		setServerURL(u.app.Preferences(), srv.URL)
		u.offerSearch("/videos/a.mp4", c.fp)
		waitDo(t, doneCh)
		if findButton(u.list, core.RequestLabel) != nil {
			t.Errorf("%s: request offered", name)
		}
	}
}
