package core

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/MoanSubs/hash"
)

// TestSharedVectors runs the matching cases the Stash plugin and the Cove
// extension have to pass, from the MoanSubs version go.mod names.
func TestSharedVectors(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Anastylosis/MoanSubs").Output()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "testdata", "matching", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Language []struct {
			In   string
			Base *string
		}
		Rank struct {
			OSHash     string
			PHash      string
			DurationMs int64 `json:"duration_ms"`
			Releases   []client.Release
			Bucketed   []string
			ExactMode  []string `json:"exact_mode"`
			NoPHash    []string `json:"no_phash"`
		}
		Sidecar struct {
			Video        string
			Files, Found []string
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Language) == 0 || len(v.Rank.Releases) == 0 || len(v.Sidecar.Files) == 0 {
		t.Fatal("the shared cases are empty or have changed shape")
	}

	for _, c := range v.Language {
		got, err := ResolveCaptionLang(c.In)
		if (err == nil) != (c.Base != nil) || (err == nil && got.Base != *c.Base) {
			t.Errorf("language %q = %q, %v", c.In, got.Base, err)
		}
	}

	videos := t.TempDir()
	writeFiles(t, videos, v.Sidecar.Files...)
	sidecars, err := FindSidecars(filepath.Join(videos, v.Sidecar.Video))
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, s := range sidecars {
		if s.Lang == "" {
			continue // offered here with a question for the language; the plugin cannot ask
		}
		kind := s.Kind
		if kind == "" {
			kind = KindDefault
		}
		name := strings.TrimPrefix(filepath.Base(s.Path), strings.TrimSuffix(v.Sidecar.Video, "mp4"))
		found = append(found, fmt.Sprintf("%s %s %s", name, s.Lang, kind))
	}
	slices.Sort(found)
	slices.Sort(v.Sidecar.Found)
	if !slices.Equal(found, v.Sidecar.Found) {
		t.Errorf("sidecars = %q, want %q", found, v.Sidecar.Found)
	}

	fp := Fingerprint{DurationMs: v.Rank.DurationMs}
	if fp.OSHash, err = hash.ParseOSHash(v.Rank.OSHash); err != nil {
		t.Fatal(err)
	}
	rank := func(fp Fingerprint, exact bool) []string {
		var out []string
		for _, c := range RankCandidates(v.Rank.Releases, fp, exact) {
			s := fmt.Sprintf("%d %s %d", c.Release.ID, c.Confidence, c.HammingDistance)
			if c.SiblingOf != 0 {
				shift := "unknown"
				if c.SiblingSyncKnown {
					shift = fmt.Sprint(c.SiblingOffsetMs)
				}
				s += fmt.Sprintf(" sibling %d shift %s", c.SiblingOf, shift)
			}
			out = append(out, s)
		}
		return out
	}
	check := func(what string, got, want []string) {
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", what, got, want)
		}
	}
	check("without a phash", rank(fp, false), v.Rank.NoPHash)
	ph, err := hash.ParsePHash(v.Rank.PHash)
	if err != nil {
		t.Fatal(err)
	}
	fp.PHash = &ph
	check("bucketed", rank(fp, false), v.Rank.Bucketed)
	check("exact mode", rank(fp, true), v.Rank.ExactMode)
}
