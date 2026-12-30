package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanSubs/client"
)

func TestIsBatchArgs(t *testing.T) {
	dir := t.TempDir()
	if !isBatchArgs([]string{dir}) || !isBatchArgs([]string{"a.mp4", "b.mp4"}) {
		t.Error("a folder or several paths must be a batch")
	}
	if isBatchArgs([]string{"missing.mp4"}) {
		t.Error("a single non-directory must stay on the single-file path")
	}
}

func runCLI(args ...string) error {
	root := newRoot()
	root.SetArgs(args)
	return root.Execute()
}

// An ambiguous video is settled by naming a track, and only one of its own.
func TestMatchWritesTheNamedTrack(t *testing.T) {
	video := filepath.Join(t.TempDir(), "scene.mp4")
	if err := os.WriteFile(video, []byte(strings.Repeat("Market Day", 20_000)), 0o600); err != nil {
		t.Fatal(err)
	}
	fp, err := core.FingerprintFile(t.Context(), "", "", video)
	if err != nil {
		t.Fatal(err)
	}
	node := newMCPNode(t)
	node.extra = []client.Release{
		{ID: 1, OSHash: fp.OSHash.String(), Tracks: []client.TrackSummary{{ID: 10, Lang: "en"}}},
		{ID: 2, OSHash: fp.OSHash.String(), Tracks: []client.TrackSummary{{ID: 20, Lang: "en"}}},
	}
	node.tracks["10"], node.tracks["20"] = srt("track 10"), srt("track 20")
	t.Cleanup(func() { flagServer, flagToken = "", "" })
	run := func(args ...string) error {
		return runCLI(append([]string{"match", video, "--no-phash", "--server", node.URL}, args...)...)
	}
	for _, args := range [][]string{
		{"--track", "20"}, {"--write", "--track", "0"}, {"--write", "--track", "20", "--lang", "en"},
		{"--write", "--track", "20", "--skip-generated"}, {"--write", "--track", "20", filepath.Dir(video)}, {"--write", "--track", "30"},
	} {
		if err := run(args...); err == nil || !strings.Contains(err.Error(), "track") {
			t.Errorf("%v: %v", args, err)
		}
	}
	saved := filepath.Join(filepath.Dir(video), "scene.en.srt")
	for _, c := range []struct{ id, more string }{{"20", ""}, {"10", "--overwrite"}} {
		if _, err := os.Stat(saved); (err == nil) != (c.more != "") {
			t.Fatalf("before track %s: %v", c.id, err)
		}
		if err := run(append([]string{"--write", "--track", c.id}, strings.Fields(c.more)...)...); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(saved); err != nil || !strings.Contains(string(b), "track "+c.id) {
			t.Errorf("got %q %v", b, err)
		}
	}
	if err := run("--write", "--track", "20"); err == nil {
		t.Error("replaced a subtitle without --overwrite")
	}
	kept := func() (out []core.Backup) {
		out, err := core.ReadBackups(filepath.Dir(video), ".")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, args := range [][]string{{"--keep-original"}, {"--write", "--track", "20", "--keep-original"}, {"--overwrite", "--keep-original"}} {
		if err := run(args...); err == nil || !strings.Contains(err.Error(), "--keep-original goes with") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if len(kept()) != 0 {
		t.Error("--overwrite alone kept a file")
	}
	if err := run("--write", "--track", "20", "--overwrite", "--keep-original"); err != nil {
		t.Fatal(err)
	}
	now, _ := os.ReadFile(saved)
	if k := kept(); len(k) != 1 || !k[0].Replaced(now) || !k[0].BelongsTo(video) || !strings.Contains(string(now), "track 20") {
		t.Fatalf("kept %+v, now %q", k, now)
	} else if b, err := os.ReadFile(filepath.Join(filepath.Dir(video), k[0].Path)); err != nil || !strings.Contains(string(b), "track 10") {
		t.Errorf("the old one is %q %v", b, err)
	}
}
