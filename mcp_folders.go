package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/Anastylosis/MoanDrop/internal/core"
)

// mcpFolders are the folders the operator opened to the AI, by short name.
type mcpFolders struct {
	folders []mcpFolder
	key     []byte
	mu      sync.Mutex
	byID    map[string]mcpVideo
}

type mcpFolder struct{ name, path string }

// mcpVideo is a video inside a folder: path is real (no symlinks left), rel is
// what the AI sees, with forward slashes on every system.
type mcpVideo struct {
	folder    mcpFolder
	path, rel string
}

var folderName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)

func newMCPFolders(args []string) (*mcpFolders, error) {
	f := &mcpFolders{key: make([]byte, 32), byID: map[string]mcpVideo{}}
	if _, err := rand.Read(f.key); err != nil {
		return nil, err
	}
	for _, a := range args {
		name, path, ok := strings.Cut(a, "=")
		if !ok || !folderName.MatchString(name) || path == "" {
			return nil, fmt.Errorf("--folder %q: want name=path, the name in letters, digits, - and _", a)
		}
		if slices.Contains(f.names(), name) {
			return nil, fmt.Errorf("--folder %s is given twice", name)
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		f.folders = append(f.folders, mcpFolder{name: name, path: abs})
	}
	return f, nil
}

func (f *mcpFolders) names() []string {
	if f == nil {
		return nil
	}
	out := make([]string, len(f.folders))
	for i, x := range f.folders {
		out[i] = x.name
	}
	return out
}

func (f *mcpFolders) get(name string) (mcpFolder, error) {
	if name == "" && len(f.folders) == 1 {
		return f.folders[0], nil
	}
	for _, x := range f.folders {
		if x.name == name {
			return x, nil
		}
	}
	return mcpFolder{}, invalid("folder must be one of: %s", strings.Join(f.names(), ", "))
}

// root is the folder's real path. It is looked up on each call, since a
// network folder may be offline when the server starts.
func (f mcpFolder) root() (string, error) {
	root, err := filepath.EvalSymlinks(f.path)
	if err == nil {
		var info os.FileInfo
		if info, err = os.Stat(root); err == nil && !info.IsDir() {
			err = fs.ErrInvalid
		}
	}
	if err != nil {
		return "", &mcpError{Code: "folder_unavailable", Message: fmt.Sprintf("the folder %q cannot be opened right now; it may be offline or moved", f.name)}
	}
	return root, nil
}

// resolve turns a path from the AI into a real one inside the folder.
func (f mcpFolder) resolve(rel string) (root, target string, err error) {
	if root, err = f.root(); err != nil {
		return "", "", err
	}
	local, lerr := filepath.Localize(rel)
	if lerr != nil {
		return "", "", invalid("the path must be inside the folder, written with /")
	}
	target, err = filepath.EvalSymlinks(filepath.Join(root, local))
	if err != nil || !within(root, target) {
		return "", "", errNotFound
	}
	return root, target, nil
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func (f mcpFolder) named(root, path string) mcpVideo {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		rel = filepath.Base(path)
	}
	return mcpVideo{folder: f, path: path, rel: filepath.ToSlash(rel)}
}

// video finds one video, by id or by path inside a folder.
func (f *mcpFolders) video(folder, rel, id string) (mcpVideo, error) {
	if (rel == "") == (id == "") {
		return mcpVideo{}, invalid("name one video: either path or id")
	}
	var x mcpFolder
	var root, target string
	var err error
	if id != "" {
		f.mu.Lock()
		v, ok := f.byID[id]
		f.mu.Unlock()
		if !ok || (folder != "" && folder != v.folder.name) {
			return mcpVideo{}, &mcpError{Code: "not_found", Message: "no video has that id; ids last until the server restarts"}
		}
		// Checked again, as the file may have changed since, but by its real
		// path: a name that is not valid text cannot come back as rel.
		x = v.folder
		if root, err = x.root(); err != nil {
			return mcpVideo{}, err
		}
		if target, err = filepath.EvalSymlinks(v.path); err != nil || !within(root, target) {
			return mcpVideo{}, errNotFound
		}
	} else {
		if x, err = f.get(folder); err != nil {
			return mcpVideo{}, err
		}
		if root, target, err = x.resolve(rel); err != nil {
			return mcpVideo{}, err
		}
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || !core.IsVideoFile(target) {
		return mcpVideo{}, errNotFound
	}
	return x.named(root, spelledOnDisk(target, info)), nil
}

// The same answer for a missing file, one outside the folder and one that is
// no video, so that the tools cannot be used to feel around the disk.
var errNotFound = &mcpError{Code: "not_found", Message: "no video by that name in the folder"}

// spelledOnDisk corrects a name typed in another letter case, which macOS and
// Windows accept: the subtitle is named after it, and players compare exactly.
func spelledOnDisk(path string, info fs.FileInfo) string {
	dir, base := filepath.Split(path)
	entries, err := os.ReadDir(dir)
	if err != nil || slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == base }) {
		return path
	}
	for _, e := range entries {
		if i, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && os.SameFile(i, info) {
			return filepath.Join(dir, e.Name())
		}
	}
	return path
}

// list walks the folder like core.CollectVideos, but can be cancelled, keeps
// out links that lead outside, and goes on past a folder it cannot read.
func (f mcpFolder) list(ctx context.Context, sub string) (videos []mcpVideo, unreadable int, err error) {
	if sub == "" {
		sub = "."
	}
	root, start, err := f.resolve(sub)
	if err != nil {
		return nil, 0, err
	}
	seen := map[string]bool{}
	err = filepath.WalkDir(start, func(p string, d fs.DirEntry, werr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if werr != nil {
			if d == nil || d.IsDir() {
				unreadable++
			}
			return nil
		}
		if d.IsDir() || !core.IsVideoFile(p) {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			if p, werr = filepath.EvalSymlinks(p); werr != nil || !within(root, p) || !core.IsVideoFile(p) {
				return nil
			}
		}
		if info, serr := os.Stat(p); serr != nil || !info.Mode().IsRegular() || seen[p] {
			return nil
		}
		seen[p] = true
		videos = append(videos, f.named(root, p))
		return nil
	})
	slices.SortFunc(videos, func(a, b mcpVideo) int { return strings.Compare(a.rel, b.rel) })
	return videos, unreadable, err
}

// id names a video without saying its name. The key is new on every start, so
// a likely file name cannot be hashed and compared.
func (f *mcpFolders) id(v mcpVideo) string {
	h := hmac.New(sha256.New, f.key)
	h.Write([]byte(v.folder.name + "\x00" + v.rel))
	id := "v" + hex.EncodeToString(h.Sum(nil))[:16]
	f.mu.Lock()
	f.byID[id] = v
	f.mu.Unlock()
	return id
}

// withoutRoots removes where the folders are on this computer from a message.
func (f *mcpFolders) withoutRoots(s string) string {
	if f == nil {
		return s
	}
	for _, x := range f.folders {
		roots := []string{x.path}
		if target, err := filepath.EvalSymlinks(x.path); err == nil && target != x.path {
			roots = append(roots, target)
		}
		for _, r := range roots {
			s = strings.ReplaceAll(s, r, x.name+":")
		}
	}
	return s
}
