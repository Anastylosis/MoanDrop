package core

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// SidecarCandidate is one subtitle file FindSidecars found sitting beside a
// video, with whatever language its name reveals.
type SidecarCandidate struct {
	Path string
	// Lang is "" for a bare <stem>.srt — the writer never produces this
	// shape itself (WriteSidecar always names a language), but a hand-made
	// subtitle commonly does, so the caller must ask rather than assume one.
	Lang string
	// Kind is KindSDH, KindCC or KindForced when the name says so, else "".
	Kind string
}

// sidecarExts are the extensions InferSidecarLang and this package's own
// writer both recognize as a subtitle sidecar.
var sidecarExts = []string{".srt", ".vtt"}

// FindSidecars lists the subtitle files already sitting next to videoPath —
// the naming rules SidecarPath writes and InferSidecarLang reads, in
// reverse: `<stem>.<lang>.srt`, `<stem>.<lang>.<kind>.srt` and bare
// `<stem>.srt`. Anything with an unrelated stem or another extra name segment
// (a year, a resolution, the rest of a longer video name) is left out rather
// than guessed at.
func FindSidecars(videoPath string) ([]SidecarCandidate, error) {
	dir := filepath.Dir(videoPath)
	videoBase := filepath.Base(videoPath)
	stem := strings.TrimSuffix(videoBase, filepath.Ext(videoBase))
	prefix := stem + "."

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var out []SidecarCandidate
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == videoBase {
			continue
		}
		ext := filepath.Ext(name)
		if !hasSidecarExt(ext) {
			continue
		}
		base := strings.TrimSuffix(name, ext)
		path := filepath.Join(dir, name)

		// Stat follows symlinks; DirEntry.IsDir above does not, so a
		// symlink to a directory named like a sidecar would slip through.
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			continue
		}

		if base == stem {
			out = append(out, SidecarCandidate{Path: path})
			continue
		}
		suffix, ok := strings.CutPrefix(base, prefix)
		if !ok {
			continue
		}
		// Nothing but a language and a kind may stand between stem and
		// extension: "scene.2.en.srt" belongs to "scene.2.mp4".
		lang, kind := splitSidecarName(name)
		known := 0
		for _, s := range []string{lang, kind} {
			if s != "" {
				known++
			}
		}
		if strings.Count(suffix, ".")+1 != known {
			continue
		}
		out = append(out, SidecarCandidate{Path: path, Lang: lang, Kind: kind})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func hasSidecarExt(ext string) bool {
	for _, e := range sidecarExts {
		if strings.EqualFold(ext, e) {
			return true
		}
	}
	return false
}
