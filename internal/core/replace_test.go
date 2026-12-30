package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	oldText = "1\n00:00:01,000 --> 00:00:02,000\nmade by hand\n"
	newText = "1\n00:00:01,000 --> 00:00:02,000\nfrom the node\n"
)

func atStep(t *testing.T, fn func(step string) error) {
	t.Helper()
	before := replaceStep
	replaceStep = fn
	t.Cleanup(func() { replaceStep = before })
}

func replaceLab(t *testing.T) (root, path string) {
	t.Helper()
	root = t.TempDir()
	path = filepath.Join("sub", "clip.en.srt")
	write(t, filepath.Join(root, "sub", "clip.mp4"), "v")
	write(t, filepath.Join(root, path), oldText)
	return root, path
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func textOf(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func backups(t *testing.T, root string) []Backup {
	t.Helper()
	all, err := ReadBackups(root, "sub")
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		if !b.BelongsTo("clip.mp4") || b.BelongsTo("other.mp4") {
			t.Errorf("%s belongs to the wrong video", b.Path)
		}
	}
	return all
}

func noLeftovers(t *testing.T, root string) {
	t.Helper()
	left, _ := filepath.Glob(filepath.Join(root, "sub", "*.tmp-*"))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestReplaceAndRestore(t *testing.T) {
	root, path := replaceLab(t)
	when := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(root, path), when, when); err != nil {
		t.Fatal(err)
	}
	kept, err := ReplaceText(root, path, TextHash([]byte(oldText)), []byte(newText))
	if err != nil {
		t.Fatal(err)
	}
	if textOf(t, filepath.Join(root, path)) != newText || textOf(t, filepath.Join(root, kept)) != oldText {
		t.Error("the new text or the backup is wrong")
	}
	found := backups(t, root)
	if len(found) != 1 || found[0].Path != kept || found[0].Target != path || !found[0].Replaced([]byte(newText)) || found[0].Replaced([]byte("x")) {
		t.Fatalf("got %+v", found)
	}
	if d := time.Since(found[0].At); d < 0 || d > time.Minute {
		t.Errorf("the backup is dated %s", found[0].At)
	}
	if subs, _ := FindSidecars(filepath.Join(root, "sub", "clip.mp4")); len(subs) != 1 {
		t.Errorf("the backup counts as a subtitle: %+v", subs)
	}

	// What is there now is kept too, so the undo can be undone.
	kept, err = RestoreText(root, found[0], TextHash([]byte(oldText)), TextHash([]byte(newText)))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, path))
	if err != nil || !info.ModTime().Equal(when) {
		t.Errorf("the restored file has another date: %v %v", info, err)
	}
	if textOf(t, filepath.Join(root, path)) != oldText || textOf(t, filepath.Join(root, kept)) != newText {
		t.Error("restoring lost something")
	}
	if found = backups(t, root); len(found) != 1 || found[0].Path != kept {
		t.Errorf("got %+v", found)
	}
	noLeftovers(t, root)
}

// A kill leaves the folder as it is between two steps. In each of those states
// the old text must be there, and restoring must work.
func TestReplaceKilledAnywhere(t *testing.T) {
	root, path := replaceLab(t)
	states := map[string]string{}
	snapshot := func(step string) error {
		to := t.TempDir()
		if err := os.CopyFS(to, os.DirFS(root)); err != nil {
			t.Fatal(err)
		}
		states[step] = to
		return nil
	}
	atStep(t, snapshot)
	if _, err := ReplaceText(root, path, TextHash([]byte(oldText)), []byte(newText)); err != nil {
		t.Fatal(err)
	}
	replaceStep = func(string) error { return nil }
	if len(states) != 3 {
		t.Fatalf("steps: %v", states)
	}
	for step, dir := range states {
		if textOf(t, filepath.Join(dir, path)) == oldText {
			continue
		}
		found := backups(t, dir)
		if len(found) != 1 {
			t.Errorf("%s: %d backups", step, len(found))
			continue
		}
		now := textOf(t, filepath.Join(dir, path))
		hash := ""
		if now != "" {
			hash = TextHash([]byte(now))
		}
		if _, err := RestoreText(dir, found[0], TextHash([]byte(oldText)), hash); err != nil || textOf(t, filepath.Join(dir, path)) != oldText {
			t.Errorf("%s: %v", step, err)
		}
	}
	// The same for the undo.
	states = map[string]string{}
	atStep(t, snapshot)
	if _, err := RestoreText(root, backups(t, root)[0], TextHash([]byte(oldText)), TextHash([]byte(newText))); err != nil {
		t.Fatal(err)
	}
	if len(states) != 3 {
		t.Fatalf("steps: %v", states)
	}
	for step, dir := range states {
		var all []string
		for _, b := range backups(t, dir) {
			all = append(all, textOf(t, filepath.Join(dir, b.Path)))
		}
		all = append(all, textOf(t, filepath.Join(dir, path)))
		if s := strings.Join(all, ""); !strings.Contains(s, "made by hand") || !strings.Contains(s, "from the node") {
			t.Errorf("%s: only %q is left", step, all)
		}
	}
}

func TestReplaceFailsAnywhere(t *testing.T) {
	full := errors.New("no space left on device")
	for _, step := range []string{"staged", "set aside"} {
		root, path := replaceLab(t)
		atStep(t, func(s string) error {
			if s == step {
				return full
			}
			return nil
		})
		kept, err := ReplaceText(root, path, TextHash([]byte(oldText)), []byte(newText))
		if !errors.Is(err, full) || kept != "" || textOf(t, filepath.Join(root, path)) != oldText || len(backups(t, root)) != 0 {
			t.Errorf("%s: kept %q, %v, the file has %q", step, kept, err, textOf(t, filepath.Join(root, path)))
		}
		noLeftovers(t, root)
	}
	root, path := replaceLab(t)
	replaceStep = func(string) error { return nil }
	if _, err := ReplaceText(root, path, TextHash([]byte(oldText)), []byte(newText)); err != nil {
		t.Fatal(err)
	}
	b := backups(t, root)[0]
	replaceStep = func(string) error { return full }
	kept, err := RestoreText(root, b, TextHash([]byte(oldText)), TextHash([]byte(newText)))
	if !errors.Is(err, full) || kept != "" || textOf(t, filepath.Join(root, path)) != newText || textOf(t, filepath.Join(root, b.Path)) != oldText {
		t.Errorf("a failed undo: kept %q, %v", kept, err)
	}
}

// Somebody saves the subtitle while it is being replaced, in each of the ways
// an editor does that.
func TestReplaceRaces(t *testing.T) {
	const edited = "edited at the last moment"
	for name, meddle := range map[string]func(path string) error{
		"written in place": func(p string) error { return os.WriteFile(p, []byte(edited), 0o600) },
		"renamed over": func(p string) error {
			if err := os.WriteFile(p+".new", []byte(edited), 0o600); err != nil {
				return err
			}
			return os.Rename(p+".new", p)
		},
	} {
		for _, step := range []string{"staged", "set aside"} {
			root, path := replaceLab(t)
			atStep(t, func(s string) error {
				if s == step {
					return meddle(filepath.Join(root, path))
				}
				return nil
			})
			kept, err := ReplaceText(root, path, TextHash([]byte(oldText)), []byte(newText))
			if !errors.Is(err, ErrChanged) || textOf(t, filepath.Join(root, path)) != edited {
				t.Errorf("%s, %s: %v, the file has %q", name, step, err, textOf(t, filepath.Join(root, path)))
			}
			if step == "set aside" && textOf(t, filepath.Join(root, kept)) != oldText {
				t.Errorf("%s, %s: the old text is gone", name, step)
			}
			noLeftovers(t, root)
		}
	}
}

func TestReplaceRefuses(t *testing.T) {
	root, path := replaceLab(t)
	if _, err := ReplaceText(root, path, TextHash([]byte("other")), []byte(newText)); !errors.Is(err, ErrChanged) {
		t.Errorf("changed before: %v", err)
	}
	if _, err := ReplaceText(root, filepath.Join("sub", "none.srt"), "", []byte(newText)); !errors.Is(err, ErrChanged) {
		t.Errorf("gone: %v", err)
	}
	if _, err := ReplaceText(root, filepath.Join("..", "x.srt"), "", []byte(newText)); err == nil {
		t.Error("outside the root")
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := filepath.Join(t.TempDir(), "x.srt")
	write(t, outside, oldText)
	link := filepath.Join("sub", "clip.de.srt")
	if err := os.Symlink(outside, filepath.Join(root, link)); err != nil {
		t.Fatal(err)
	}
	if _, err := ReplaceText(root, link, TextHash([]byte(oldText)), []byte(newText)); !errors.Is(err, ErrChanged) || textOf(t, outside) != oldText {
		t.Errorf("a link: %v", err)
	}
	if _, err := ReadText(root, link); !errors.Is(err, ErrNotPlain) {
		t.Errorf("reading a link: %v", err)
	}
}

// exFAT and some network shares have no hard links.
func TestReplaceWithoutHardLinks(t *testing.T) {
	before := hardLink
	hardLink = func(*os.Root, string, string) error { return errors.ErrUnsupported }
	t.Cleanup(func() { hardLink = before })
	t.Run("replace and restore", TestReplaceAndRestore)
	t.Run("failures", TestReplaceFailsAnywhere)
	t.Run("races", TestReplaceRaces)
}

func TestParseBackup(t *testing.T) {
	name := newBackupPath(filepath.Join("a", "clip.2.pt.sdh.srt"), []byte(newText))
	b, ok := ParseBackup(name)
	if !ok || b.Target != filepath.Join("a", "clip.2.pt.sdh.srt") {
		t.Errorf("%s: %+v %v", name, b, ok)
	}
	for _, bad := range []string{"clip.en.srt", "clip.en.srt" + BackupExt, strings.Replace(name, ".srt.", ".mp4.", 1), name + ".srt", ".srt" + strings.TrimPrefix(name, filepath.Join("a", "clip.2.pt.sdh.srt"))} {
		if b, ok := ParseBackup(bad); ok {
			t.Errorf("%s was read as %+v", bad, b)
		}
	}
	for stem, want := range map[string]bool{"clip.2": true, "clip": false, "clip.2.pt": false, "other": false} {
		if got := sidecarOf("clip.2.pt.sdh.srt", stem); got != want {
			t.Errorf("%s: %v", stem, got)
		}
	}
}
