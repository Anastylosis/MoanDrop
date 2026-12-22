package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

func TestSettings_HideGeneratedAppliesToSearch(t *testing.T) {
	u, _ := newFlowApp(t)
	u.promptSettings()
	check := findCheck(topOverlay(u.win))
	if check == nil || check.Checked {
		t.Fatalf("hide check = %+v, want off by default", check)
	}
	check.SetChecked(true)
	tapButtonOn(t, u.win, "Save")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(client.SearchResult{Releases: []client.Release{{
			ID: 9, Title: "Some Scene", Tracks: []client.TrackSummary{{ID: 5, Lang: "en", Generated: true}, {ID: 6, Lang: "fr"}},
		}}})
	}))
	defer srv.Close()
	u2, doneCh := newFlowApp(t)
	setServerURL(u2.app.Preferences(), srv.URL)
	u2.app.Preferences().SetBool(prefHideGenerated, u.app.Preferences().Bool(prefHideGenerated))
	u2.list.Add(u2.searchPanel("/videos/Some.Scene.mp4"))
	tapButtonOn(t, u2.win, "Search")
	waitDo(t, doneCh)
	if n := strings.Count(strings.Join(collectTexts(u2.list), "\n"), "Download"); n != 1 {
		t.Errorf("%d tracks offered, want 1", n)
	}
	if u2.status.Text != core.HiddenGeneratedNote(1) {
		t.Errorf("status = %q", u2.status.Text)
	}
}
