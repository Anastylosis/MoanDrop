package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/MoanSubs/hash"
)

func TestRequestSubtitle(t *testing.T) {
	reply := client.SubtitleRequestResult{ID: 1, Lang: "de", People: 3}
	var got client.SubtitleRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(reply)
	}))
	defer srv.Close()
	c := client.New(srv.URL, "tok")
	ph := hash.PHash(0xf00d)
	fp := Fingerprint{OSHash: "0123456789abcdef", PHash: &ph, DurationMs: 9000}

	msg, err := RequestSubtitle(context.Background(), c, fp, " de ", " A Title ")
	if err != nil || !strings.Contains(msg, "3 people") {
		t.Errorf("message = %q, %v", msg, err)
	}
	if got.OSHash != "0123456789abcdef" || got.PHash != ph.String() || got.DurationMs != 9000 || got.Lang != "de" || got.Title != "A Title" {
		t.Errorf("sent %+v", got)
	}
	reply = client.SubtitleRequestResult{Lang: "de", Available: true, ReleaseID: 8}
	if msg, _ := RequestSubtitle(context.Background(), c, fp, "de", ""); !strings.Contains(msg, "already exists, on release 8") {
		t.Errorf("message = %q", msg)
	}
	if _, err := RequestSubtitle(context.Background(), c, fp, " ", ""); err == nil {
		t.Error("no language: want an error")
	}
	if CanRequest(Fingerprint{OSHash: "0123456789abcdef"}) {
		t.Error("a request needs the duration")
	}
}
