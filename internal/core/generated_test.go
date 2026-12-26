package core

import (
	"context"
	"testing"

	"github.com/Anastylosis/MoanSubs/client"
)

func TestHideGenerated(t *testing.T) {
	ai, human := client.TrackSummary{ID: 1, Generated: true}, client.TrackSummary{ID: 2}
	in := []Candidate{
		{Release: client.Release{ID: 10, Tracks: []client.TrackSummary{human, ai}}},
		{Release: client.Release{ID: 11, Tracks: []client.TrackSummary{ai}}},
	}
	kept, hidden := HideGenerated(in)
	if len(kept) != 1 || kept[0].Release.ID != 10 || len(kept[0].Release.Tracks) != 1 || hidden != 1 {
		t.Errorf("kept %+v, hidden %d; want release 10 with one track and 1 distinct track hidden", kept, hidden)
	}
	if len(in[0].Release.Tracks) != 2 {
		t.Error("the input was changed")
	}

	out := SearchOutcome{Hits: []SearchHit{{Tracks: []client.TrackSummary{human, ai}}, {Tracks: []client.TrackSummary{ai}}}}.HideGenerated()
	if len(out.Hits) != 1 || len(out.Hits[0].Tracks) != 1 || out.Hidden != 2 {
		t.Errorf("search outcome = %+v", out)
	}
}

func TestBatch_HideGenerated(t *testing.T) {
	fp := Fingerprint{OSHash: "0123456789abcdef"}
	rel := client.Release{ID: 3, OSHash: "0123456789abcdef", Tracks: []client.TrackSummary{{ID: 1, Lang: "en", Generated: true}}}
	var abort error
	opts := BatchOptions{Langs: []string{"en"}, Write: true, HideGenerated: true}
	r := resolveOne(context.Background(), client.New("http://unused.invalid", ""), "a.mp4", fp, []client.Release{rel}, opts, &batchRetry{}, &abort, func() {})
	if r.Status != BatchNoMatch || r.Detail != OnlyGeneratedNote || r.Unmatched() {
		t.Errorf("result = %+v", r)
	}
}
