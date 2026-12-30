package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Replacing a subtitle so that the old one can be brought back. The old file
// is renamed, never copied or written over, so at every moment it is on disk
// in full under one of two names. Its new name is the whole record of what
// happened, so there is no journal that could be lost or disagree.

// BackupExt ends the name of a kept subtitle. No player reads it.
const BackupExt = ".moandrop-old"

// maxLocalText is more than any subtitle; it keeps a wrong file out of memory.
const maxLocalText = 16 << 20

// ErrChanged means that a file is not the one that was looked at before.
var ErrChanged = errors.New("the file has changed since")

// ErrNotPlain means a link, a folder or another thing that is no plain file.
var ErrNotPlain = errors.New("not a plain file")

// Backup is a subtitle that was replaced.
type Backup struct {
	// Path is the kept file, Target the subtitle it was; both below the root.
	Path, Target string
	At           time.Time
	// wrote identifies the text that took its place.
	wrote string
}

// Replaced reports whether data is what took the place of the backup.
func (b Backup) Replaced(data []byte) bool { return TextHash(data)[:len(b.wrote)] == b.wrote }

// TextHash identifies a file's content.
func TextHash(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

const backupTime = "20060102-150405.000000"

var backupName = regexp.MustCompile(`^(.+\.(?i:srt|vtt))\.(\d{8}-\d{6})-(\d{6})-([0-9a-f]{16})-[a-z2-7]{6}\` + BackupExt + `$`)

func newBackupPath(target string, wrote []byte) string {
	at := strings.Replace(time.Now().UTC().Format(backupTime), ".", "-", 1)
	return fmt.Sprintf("%s.%s-%s-%s%s", target, at, TextHash(wrote)[:16], strings.ToLower(rand.Text()[:6]), BackupExt)
}

// ParseBackup reads the name of a kept subtitle.
func ParseBackup(path string) (Backup, bool) {
	dir, base := filepath.Split(path)
	m := backupName.FindStringSubmatch(base)
	if m == nil {
		return Backup{}, false
	}
	at, err := time.Parse(backupTime, m[2]+"."+m[3])
	if err != nil {
		return Backup{}, false
	}
	return Backup{Path: path, Target: dir + m[1], At: at, wrote: m[4]}, true
}

// ReadBackups lists the kept subtitles in one folder below root, newest first.
func ReadBackups(root, dir string) ([]Backup, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	entries, err := fs.ReadDir(r.FS(), filepath.ToSlash(filepath.Clean(dir)))
	if err != nil {
		return nil, err
	}
	var out []Backup
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), BackupExt) || !e.Type().IsRegular() {
			continue
		}
		if b, ok := ParseBackup(filepath.Join(dir, e.Name())); ok {
			out = append(out, b)
		}
	}
	slices.SortStableFunc(out, func(a, b Backup) int { return b.At.Compare(a.At) })
	return out, nil
}

// BelongsTo reports whether the backup was a subtitle of the video.
func (b Backup) BelongsTo(videoPath string) bool {
	base := filepath.Base(videoPath)
	return sidecarOf(filepath.Base(b.Target), strings.TrimSuffix(base, filepath.Ext(base)))
}

// sidecarOf reports whether name is stem with a language or kind behind it:
// "scene.2.en.srt" belongs to "scene.2.mp4", not to "scene.mp4".
func sidecarOf(name, stem string) bool {
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if strings.EqualFold(base, stem) {
		return true
	}
	if len(base) <= len(stem) || !strings.EqualFold(base[:len(stem)], stem) || base[len(stem)] != '.' {
		return false
	}
	lang, kind := splitSidecarName(name)
	known := 0
	for _, s := range []string{lang, kind} {
		if s != "" {
			known++
		}
	}
	return strings.Count(base[len(stem)+1:], ".")+1 == known
}

// LocalText is a subtitle on disk.
type LocalText struct {
	Data     []byte
	Modified time.Time
	mode     fs.FileMode
}

// ReadText reads a plain file below root. It follows no link.
func ReadText(root, path string) (LocalText, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return LocalText{}, err
	}
	defer func() { _ = r.Close() }()
	return readText(r, path)
}

func readText(r *os.Root, path string) (LocalText, error) {
	before, err := r.Lstat(path)
	if err != nil {
		return LocalText{}, err
	}
	if !before.Mode().IsRegular() {
		return LocalText{}, ErrNotPlain
	}
	f, err := r.Open(path)
	if err != nil {
		return LocalText{}, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return LocalText{}, err
	}
	if !os.SameFile(before, info) {
		return LocalText{}, ErrChanged
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLocalText+1))
	if err != nil {
		return LocalText{}, err
	}
	if len(data) > maxLocalText {
		return LocalText{}, fmt.Errorf("the file is larger than %d MiB, so it is no subtitle", maxLocalText>>20)
	}
	return LocalText{Data: data, Modified: info.ModTime(), mode: info.Mode().Perm()}, nil
}

// replaceStep lets tests look, meddle or fail between two steps.
var replaceStep = func(string) error { return nil }

// ReplaceText puts data in the place of the subtitle at path below root, if
// that still has the content old (a TextHash). kept is where the old one is
// now; it is "" when the old one is still, or again, in its place.
func ReplaceText(root, path, old string, data []byte) (kept string, err error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	now, err := readText(r, path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotPlain) {
		return "", ErrChanged
	}
	if err != nil {
		return "", err
	}
	if TextHash(now.Data) != old {
		return "", ErrChanged
	}
	// In full on disk before the old one moves: a full disk stops here.
	tmp, err := stageFile(r, path, data, now.mode|0o200)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Remove(tmp) }()
	if err := replaceStep("staged"); err != nil {
		return "", err
	}
	if kept, err = setAside(r, path, old, data); err != nil {
		return kept, err
	}
	err = replaceStep("set aside")
	if err == nil {
		err = placeFile(r, tmp, path)
	}
	if errors.Is(err, fs.ErrExist) {
		err = ErrChanged
	}
	if err != nil {
		return putBack(r, kept, path), err
	}
	_ = replaceStep("placed")
	return kept, nil
}

// setAside renames a subtitle to a backup, and back when it turns out that
// somebody changed it in the last moment.
func setAside(r *os.Root, path, old string, wrote []byte) (kept string, err error) {
	kept = newBackupPath(path, wrote)
	if err := r.Rename(path, kept); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			err = ErrChanged
		}
		return "", err
	}
	moved, err := readText(r, kept)
	if err == nil && TextHash(moved.Data) != old {
		err = ErrChanged
	}
	if err != nil {
		return putBack(r, kept, path), err
	}
	return kept, nil
}

// putBack undoes setAside. It returns kept if the file has to stay there,
// because something else has its name by now.
func putBack(r *os.Root, kept, path string) string {
	switch err := hardLink(r, kept, path); {
	case err == nil:
		_ = r.Remove(kept)
		return ""
	case errors.Is(err, fs.ErrExist):
		return kept
	}
	if _, err := r.Lstat(path); !errors.Is(err, fs.ErrNotExist) || r.Rename(kept, path) != nil {
		return kept
	}
	return ""
}

// RestoreText puts a kept subtitle back in its place. backup and now are the
// contents (TextHash) that were looked at; now is "" when nothing was there.
// What is there is kept in its turn, so this too can be undone.
func RestoreText(root string, b Backup, backup, now string) (kept string, err error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	old, err := readText(r, b.Path)
	if err != nil || TextHash(old.Data) != backup {
		return "", ErrChanged
	}
	if now != "" {
		if kept, err = setAside(r, b.Target, now, old.Data); err != nil {
			return kept, err
		}
	}
	err = replaceStep("set aside")
	if err == nil {
		err = hardLink(r, b.Path, b.Target)
		if err == nil {
			_ = replaceStep("linked")
			_ = r.Remove(b.Path)
		} else if !errors.Is(err, fs.ErrExist) {
			// No links here. The backup itself moves only if the name is free.
			err = placeFile(r, b.Path, b.Target)
		}
	}
	if errors.Is(err, fs.ErrExist) {
		err = ErrChanged
	}
	if err != nil {
		if kept != "" {
			kept = putBack(r, kept, b.Target)
		}
		return kept, err
	}
	_ = replaceStep("placed")
	return kept, nil
}
