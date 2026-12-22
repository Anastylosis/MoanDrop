package core

import (
	"fmt"

	"github.com/Anastylosis/MoanSubs/client"
)

// HumanMade returns the tracks not marked machine-generated, and how many
// were left out.
func HumanMade(tracks []client.TrackSummary) ([]client.TrackSummary, int) {
	var out []client.TrackSummary
	for _, t := range tracks {
		if !t.Generated {
			out = append(out, t)
		}
	}
	return out, len(tracks) - len(out)
}

// HideGenerated drops machine-generated tracks from candidates, and every
// candidate that leaves empty. hidden counts distinct tracks.
func HideGenerated(candidates []Candidate) (kept []Candidate, hidden int) {
	seen := map[int64]bool{}
	for _, c := range candidates {
		for _, t := range c.Release.Tracks {
			if t.Generated {
				seen[t.ID] = true
			}
		}
		human, n := HumanMade(c.Release.Tracks)
		if n > 0 && len(human) == 0 {
			continue
		}
		c.Release.Tracks = human
		kept = append(kept, c)
	}
	return kept, len(seen)
}

// HideGenerated is the same for search results, counted in Hidden.
func (o SearchOutcome) HideGenerated() SearchOutcome {
	hits := o.Hits
	o.Hits = nil
	for _, h := range hits {
		human, n := HumanMade(h.Tracks)
		o.Hidden += n
		if len(human) == 0 {
			continue
		}
		h.Tracks, h.Release.Tracks = human, human
		o.Hits = append(o.Hits, h)
	}
	return o
}

// Wording for the hide-machine-generated setting.
const (
	HideGeneratedLabel = "Hide machine-generated subtitles"
	OnlyGeneratedNote  = "only machine-generated subtitles, which are hidden"
)

// HiddenGeneratedNote says how many subtitles were hidden, "" for none.
func HiddenGeneratedNote(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return "1 machine-generated subtitle hidden"
	}
	return fmt.Sprintf("%d machine-generated subtitles hidden", n)
}
