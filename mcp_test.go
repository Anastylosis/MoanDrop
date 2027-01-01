package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/MoanDrop/internal/core"
	"github.com/Anastylosis/MoanDrop/internal/testprobe"
	"github.com/Anastylosis/MoanSubs/client"
	"github.com/Anastylosis/MoanSubs/hash"
)

const secretToken = "tok-marker-1234"

// mcpNode is a fake node that remembers every request.
type mcpNode struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
	busy     bool
	// trackWait answers downloads of this track with a wait of so many seconds.
	trackWait map[string]string
	extra     []client.Release
	features  []string
	bodies    map[string]string // the last body of each POST path
	// answer replaces the node's answer when it returns true.
	answer func(w http.ResponseWriter, r *http.Request, body string) bool
	tracks map[string]string // texts by track id
}

func oshashFor(first byte) string { return fmt.Sprintf("%016x", int(first)*0x1111111111) }

func newMCPNode(t *testing.T) *mcpNode {
	t.Helper()
	n := &mcpNode{bodies: map[string]string{}, tracks: map[string]string{},
		features: []string{"search", "preview", "stats", "trending", "kinds", "metadata", "revisions", "authorship"}}
	rel := func(id int64, first byte, title string, tracks ...client.TrackSummary) client.Release {
		return client.Release{ID: id, OSHash: oshashFor(first), Title: title, Studio: "Studio Marker", Tracks: tracks}
	}
	releases := []client.Release{
		rel(1, 'a', "Title Marker A", client.TrackSummary{ID: 10, Lang: "en"}, client.TrackSummary{ID: 11, Lang: "pt-BR", Generated: true, GeneratedSource: "detected"}),
		rel(2, 'b', "Title Marker B", client.TrackSummary{ID: 20, Lang: "de"}),
		rel(3, 'c', "Twin one", client.TrackSummary{ID: 30, Lang: "en"}),
		rel(4, 'c', "Twin two", client.TrackSummary{ID: 40, Lang: "en"}),
	}
	n.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(raw))
		n.mu.Lock()
		n.requests = append(n.requests, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		if r.Method == http.MethodPost {
			n.bodies[r.URL.Path] = string(raw)
		}
		answer, features, text := n.answer, n.features, n.tracks[strings.TrimPrefix(r.URL.Path, "/api/v1/subtitles/")]
		busy, extra, trackWait := n.busy, n.extra, n.trackWait[strings.TrimPrefix(r.URL.Path, "/api/v1/subtitles/")]
		n.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		send := func(v any) { _ = json.NewEncoder(w).Encode(v) }
		if answer != nil && answer(w, r, string(raw)) {
			return
		}
		switch {
		case r.URL.Path == "/api/v1/version":
			send(client.ServerVersion{Version: "9.9.9", Features: features})
		case r.URL.Path == "/api/v1/trending":
			send(map[string]any{"releases": []client.TrendingRelease{{Release: releases[0], WindowDownloads: 7}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/subtitles":
			if !testprobe.Upload(w, r, nil) {
				return
			}
			w.WriteHeader(http.StatusCreated)
			send(client.UploadResult{TrackID: 77, ReleaseID: 7})
		case r.URL.Path == "/api/v1/metadata":
			send(map[string]any{"results": []client.MetadataResult{{ReleaseID: 7, Known: true, Recorded: true}}})
		case r.URL.Path == "/api/v1/lookup/exact":
			send(map[string]any{"releases": extra})
		case r.URL.Path == "/api/v1/stats":
			send(client.Stats{Tracks: 5, Releases: 4, Languages: map[string]int64{"en": 3}})
		case r.URL.Path == "/api/v1/search":
			send(client.SearchResult{Releases: releases})
		case strings.HasPrefix(r.URL.Path, "/api/v1/lookup"):
			if busy {
				w.Header().Set("Retry-After", "3000")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			var req struct {
				OshashPrefixes []string `json:"oshash_prefixes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			res := map[string][]client.Release{}
			for _, p := range req.OshashPrefixes {
				for _, rel := range append(slices.Clone(releases), extra...) {
					if strings.HasPrefix(rel.OSHash, p) {
						res["oshash:"+p] = append(res["oshash:"+p], rel)
					}
				}
			}
			send(map[string]any{"results": res})
		case strings.HasSuffix(r.URL.Path, "/preview"):
			if strings.Contains(r.URL.Path, "/404/") {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			send(client.Preview{ID: 10, Lang: "en", Cues: 1, FirstMs: 1000, LastMs: 2000,
				Sections: [][]client.PreviewCue{{{StartMs: 1000, EndMs: 2000, Text: "hello there"}}}})
		case text != "":
			send(client.Track{ID: 10, Lang: "en", Body: text})
		case trackWait != "":
			w.Header().Set("Retry-After", trackWait)
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			send(client.Track{ID: 10, Lang: "en", Body: "1\n00:00:01,000 --> 00:00:02,000\nhi\n"})
		}
	}))
	t.Cleanup(n.Close)
	return n
}

func (n *mcpNode) seen() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.requests)
}

type mcpLab struct {
	m       *mcpServer
	node    *mcpNode
	root    string
	outside string
	session *mcp.ClientSession
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeFingerprint makes a video's first byte its identity.
func fakeFingerprint(_ context.Context, path string) (core.Fingerprint, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return core.Fingerprint{}, err
	}
	if string(b) == "broken" {
		return core.Fingerprint{}, fmt.Errorf("cannot read %s", path)
	}
	if string(b) == "panic" {
		panic("reading " + path)
	}
	oh, err := hash.ParseOSHash(oshashFor(b[0]))
	return core.Fingerprint{OSHash: oh}, err
}

func newMCPLab(t *testing.T, change func(*mcpConfig)) *mcpLab {
	t.Helper()
	// Names of their own: a random id can contain the "001" of a TempDir.
	lab := &mcpLab{node: newMCPNode(t), root: filepath.Join(t.TempDir(), "rootmarker"), outside: filepath.Join(t.TempDir(), "outsidemarker")}
	put(t, filepath.Join(lab.root, "namemarker one.mp4"), "a")
	put(t, filepath.Join(lab.root, "sub", "namemarker two.mkv"), "b")
	put(t, filepath.Join(lab.root, "sub", "twins.mp4"), "c")
	put(t, filepath.Join(lab.root, "sub", "unknown.mp4"), "z")
	put(t, filepath.Join(lab.root, "notes.txt"), "a")
	put(t, filepath.Join(lab.outside, "private.mp4"), "a")
	folders, err := newMCPFolders([]string{"movies=" + lab.root})
	if err != nil {
		t.Fatal(err)
	}
	cfg := mcpConfig{server: lab.node.URL, folders: folders, fingerprint: fakeFingerprint}
	if change != nil {
		change(&cfg)
	}
	lab.session, lab.m = connectMCP(t, cfg)
	return lab
}

func connectMCP(t *testing.T, cfg mcpConfig) (*mcp.ClientSession, *mcpServer) {
	t.Helper()
	s, m, err := newMCPServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, m
}

type toolArgs = map[string]any

func (l *mcpLab) call(t *testing.T, name string, args toolArgs) (text string, isError bool) {
	t.Helper()
	res, err := l.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), res.IsError
}

func callInto[T any](t *testing.T, l *mcpLab, name string, args toolArgs) T {
	t.Helper()
	res, err := l.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out T
	if res.IsError || json.Unmarshal(b, &out) != nil {
		t.Fatalf("%s: isError=%v %+v", name, res.IsError, res.Content)
	}
	return out
}

func (l *mcpLab) wantCode(t *testing.T, code, name string, args toolArgs) {
	t.Helper()
	text, isError := l.call(t, name, args)
	if !isError || !strings.Contains(text, `\"code\":\"`+code+`\"`) {
		t.Errorf("%s %v: want error %s, got %s", name, args, code, text)
	}
}

func treeOf(t *testing.T, dirs ...string) string {
	t.Helper()
	var b strings.Builder
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// Not d.Info(): Windows lists a folder with an old time for a while.
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			body := []byte(nil)
			if info.Mode().IsRegular() {
				body, _ = os.ReadFile(p)
			}
			fmt.Fprintf(&b, "%s %v %v %q\n", p, info.Mode(), info.ModTime().UnixNano(), body)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return b.String()
}

func listTools(t *testing.T, s *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := s.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*mcp.Tool{}
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

func TestMCPToolsWithoutAFolderOrDisabled(t *testing.T) {
	none, err := newMCPFolders(nil)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := connectMCP(t, mcpConfig{server: "http://node.test", folders: none, disable: []string{toolStats}})
	tools := listTools(t, session)
	if len(tools) != 3 || tools[toolSearch] == nil || tools[toolPreview] == nil || tools[toolTrending] == nil {
		t.Errorf("got %v", tools)
	}
	if _, _, err := newMCPServer(mcpConfig{folders: none, disable: []string{"nope"}}); err == nil {
		t.Error("an unknown tool in --disable must be refused")
	}
}

func TestMCPDocsListTheTools(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("docs", "mcp.md"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\|.*\\|.*\\| (?:`([a-z]+)` )?\\|\r?$").FindAllStringSubmatch(string(doc), -1) {
		got = append(got, m[1])
		if toolGroups[m[1]] != m[2] {
			t.Errorf("docs/mcp.md has %s in the group %q", m[1], m[2])
		}
	}
	sources, _ := filepath.Glob("mcp*.go")
	for _, file := range sources {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`Code: +"([a-z_]+)"`).FindAllStringSubmatch(string(src), -1) {
			if !strings.Contains(string(doc), "`"+m[1]+"`") {
				t.Errorf("docs/mcp.md does not explain the code %s", m[1])
			}
		}
	}
	want := slices.Clone(mcpToolNames)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("docs/mcp.md lists %v, the server has %v", got, want)
	}
}

func TestMCPReadToolsChangeNothing(t *testing.T) {
	lab := newMCPLab(t, nil)
	before := treeOf(t, lab.root, lab.outside)
	lab.call(t, toolSearch, toolArgs{"query": "marker"})
	lab.call(t, toolPreview, toolArgs{"track_id": 10})
	lab.call(t, toolStats, toolArgs{})
	lab.call(t, toolTrending, toolArgs{})
	lab.call(t, toolJobStatus, toolArgs{})
	lab.call(t, toolFolder, toolArgs{"langs": []string{"en"}})
	lab.call(t, toolVideo, toolArgs{"path": "namemarker one.mp4"})
	if after := treeOf(t, lab.root, lab.outside); after != before {
		t.Errorf("files changed:\n%s\nwas:\n%s", after, before)
	}
	for _, r := range lab.node.seen() {
		if !strings.HasPrefix(r, "GET ") && !strings.HasPrefix(r, "POST /api/v1/lookup") {
			t.Errorf("a read tool sent %s", r)
		}
	}
}

func TestMCPMatchFolder(t *testing.T) {
	lab := newMCPLab(t, nil)
	out := callInto[batchOutput](t, lab, toolFolder, toolArgs{})
	if out.TotalVideos != 4 || out.NextOffset != 0 || out.Folder != "movies" {
		t.Errorf("got %+v", out)
	}
	if out.Counts[core.BatchMatched] != 2 || out.Counts[core.BatchAmbiguous] != 1 || out.Counts[core.BatchNoMatch] != 1 {
		t.Errorf("counts: %v", out.Counts)
	}
	if out.Languages["en"] != 1 || out.Languages["pt-BR"] != 1 || out.Languages["de"] != 1 {
		t.Errorf("languages: %v", out.Languages)
	}
	if out.Videos[1].Path != "sub/namemarker two.mkv" {
		t.Errorf("path: %q", out.Videos[1].Path)
	}
	part := callInto[batchOutput](t, lab, toolFolder, toolArgs{"limit": 1, "offset": 1, "subfolder": "sub"})
	if part.TotalVideos != 3 || len(part.Videos) != 1 || part.Videos[0].Path != "sub/twins.mp4" || part.NextOffset != 2 {
		t.Errorf("part: %+v", part)
	}
	past := callInto[batchOutput](t, lab, toolFolder, toolArgs{"offset": 1 << 40, "limit": 1 << 40})
	if len(past.Videos) != 0 || past.NextOffset != 0 {
		t.Errorf("past the end: %+v", past)
	}
}

func TestMCPMatchVideo(t *testing.T) {
	lab := newMCPLab(t, nil)
	out := callInto[videoOutput](t, lab, toolVideo, toolArgs{"path": "namemarker one.mp4"})
	if len(out.Candidates) != 1 || out.Candidates[0].Confidence != core.ConfidenceExact || len(out.Candidates[0].Tracks) != 2 {
		t.Fatalf("got %+v", out)
	}
	if out.Candidates[0].Tracks[0].MadeBy != "human" || out.Candidates[0].Tracks[1].MadeBy == "human" {
		t.Errorf("made_by: %+v", out.Candidates[0].Tracks)
	}
	if out = callInto[videoOutput](t, lab, toolVideo, toolArgs{"path": "namemarker one.mp4", "human_only": true}); len(out.Candidates[0].Tracks) != 1 {
		t.Errorf("human_only: %+v", out)
	}
	if out = callInto[videoOutput](t, lab, toolVideo, toolArgs{"path": "sub/unknown.mp4"}); len(out.Candidates) != 0 || len(out.Notes) == 0 {
		t.Errorf("no match is an ordinary answer: %+v", out)
	}
}

func TestMCPSaveOnlyAdds(t *testing.T) {
	lab := newMCPLab(t, nil)
	hand := filepath.Join(lab.root, "namemarker one.en.srt")
	put(t, hand, "made by hand")
	out := callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"EN", "pt-BR", "de"}})
	if out.Counts[core.BatchWritten] != 2 || out.Counts[core.BatchAmbiguous] != 1 {
		t.Errorf("counts: %v %+v", out.Counts, out.Videos)
	}
	if b, _ := os.ReadFile(hand); string(b) != "made by hand" {
		t.Errorf("the hand-made subtitle became %q", b)
	}
	for _, name := range []string{"namemarker one.pt.srt", filepath.Join("sub", "namemarker two.de.srt")} {
		if _, err := os.Stat(filepath.Join(lab.root, name)); err != nil {
			t.Error(err)
		}
	}
	before := treeOf(t, lab.root)
	callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"en", "pt", "de"}})
	callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"en"}, "path": "namemarker one.mp4"})
	if after := treeOf(t, lab.root); after != before {
		t.Error("saving again changed files")
	}
	lab.wantCode(t, "invalid_args", toolSave, toolArgs{"langs": []string{}})
	lab.wantCode(t, "invalid_args", toolSave, toolArgs{"langs": []string{"en"}, "prefer_kind": "best"})
	lab.wantCode(t, "invalid_args", toolSave, toolArgs{"langs": []string{"en"}, "path": "a.mp4", "subfolder": "sub"})
}

func TestMCPStaysInsideTheFolder(t *testing.T) {
	lab := newMCPLab(t, nil)
	abs := filepath.ToSlash(filepath.Join(lab.outside, "private.mp4"))
	bad := []string{"../" + filepath.Base(lab.outside) + "/private.mp4", abs, "sub/../../x.mp4", "..", "a\x00.mp4", strings.Repeat("x", 100_000)}
	if runtime.GOOS != "windows" {
		for link, target := range map[string]string{"link.mp4": abs, "linked": lab.outside, "sub/loop": lab.root} {
			if err := os.Symlink(target, filepath.Join(lab.root, link)); err != nil {
				t.Fatal(err)
			}
		}
		bad = append(bad, "link.mp4", "linked/private.mp4", "linked")
	}
	before := treeOf(t, lab.outside)
	for _, p := range bad {
		for _, args := range []toolArgs{{"path": p, "langs": []string{"en"}}, {"subfolder": p, "langs": []string{"en"}}} {
			text, isError := lab.call(t, toolSave, args)
			if !isError {
				t.Errorf("save %.60v was accepted: %s", args, text)
			}
			if strings.Contains(text, "private") && !strings.Contains(p, "private") {
				t.Errorf("save %.60v says too much: %s", args, text)
			}
		}
		if text, isError := lab.call(t, toolVideo, toolArgs{"path": p}); !isError {
			t.Errorf("match_video %.60q was accepted: %s", p, text)
		}
	}
	out := callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"en"}})
	if out.TotalVideos != 4 {
		t.Errorf("a link out of the folder was listed: %+v", out.Videos)
	}
	if treeOf(t, lab.outside) != before {
		t.Error("something outside the folder changed")
	}
	lab.wantCode(t, "not_found", toolVideo, toolArgs{"path": "notes.txt"})
	lab.wantCode(t, "invalid_args", toolVideo, toolArgs{"folder": "other", "path": "x.mp4"})
	lab.wantCode(t, "invalid_args", toolVideo, toolArgs{})
	lab.wantCode(t, "invalid_args", toolSearch, toolArgs{"query": strings.Repeat("x", 100_000)})
	lab.wantCode(t, "invalid_args", toolSearch, toolArgs{"query": " "})
	lab.wantCode(t, "invalid_args", toolFolder, toolArgs{"langs": []string{"../../x"}})
	lab.wantCode(t, "not_found", toolPreview, toolArgs{"track_id": 404})
}

func TestMCPFolderOffline(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	lab := newMCPLab(t, func(c *mcpConfig) {
		f, err := newMCPFolders([]string{"nas=" + gone})
		if err != nil {
			t.Fatal(err)
		}
		c.folders = f
	})
	lab.wantCode(t, "folder_unavailable", toolFolder, toolArgs{})
}

func TestMCPHideNames(t *testing.T) {
	lab := newMCPLab(t, func(c *mcpConfig) { c.hideNames = true })
	put(t, filepath.Join(lab.root, "namemarker broken.mp4"), "broken")
	all := ""
	out := callInto[batchOutput](t, lab, toolFolder, toolArgs{})
	if len(out.Videos) != 5 || out.Videos[0].ID == "" || out.Videos[0].Path != "" {
		t.Fatalf("got %+v", out.Videos)
	}
	ids := []string{"vnope"}
	for _, v := range out.Videos {
		ids = append(ids, v.ID)
	}
	add := func(name string, args toolArgs) {
		text, _ := lab.call(t, name, args)
		all += text + "\n"
	}
	add(toolFolder, toolArgs{})
	for _, id := range ids {
		add(toolVideo, toolArgs{"id": id})
		add(toolSave, toolArgs{"id": id, "langs": []string{"en", "de"}})
	}
	add(toolSave, toolArgs{"langs": []string{"en"}})
	lab.wantCode(t, "invalid_args", toolVideo, toolArgs{"path": "namemarker one.mp4"})
	if strings.Contains(all, "release_id") || strings.Contains(all, "release 1") {
		t.Errorf("a release id leads to the title: %s", all)
	}
	low := strings.ToLower(all)
	for _, marker := range []string{"namemarker", "title marker", "studio marker", "twin", strings.ToLower(filepath.Base(lab.root))} {
		if strings.Contains(low, marker) {
			t.Errorf("%q got out: %s", marker, all)
		}
	}
	if _, err := os.Stat(filepath.Join(lab.root, "namemarker one.en.srt")); err != nil {
		t.Errorf("saving by id: %v", err)
	}
}

func TestMCPErrorsDoNotShowWhereFoldersAre(t *testing.T) {
	lab := newMCPLab(t, nil)
	put(t, filepath.Join(lab.root, "bad.mp4"), "broken")
	for _, name := range []string{toolVideo, toolFolder} {
		args := toolArgs{}
		if name == toolVideo {
			args["path"] = "bad.mp4"
		}
		text, _ := lab.call(t, name, args)
		if !strings.Contains(text, "bad.mp4") || strings.Contains(text, filepath.Base(lab.root)) {
			t.Errorf("%s: %s", name, text)
		}
	}
}

func TestMCPNeverUsesTheToken(t *testing.T) {
	old := flagToken
	flagToken = secretToken
	defer func() { flagToken = old }()
	t.Setenv("MOANDROP_TOKEN", secretToken)
	lab := newMCPLab(t, nil)
	all := ""
	for name, args := range map[string]toolArgs{
		toolSearch: {"query": "marker"}, toolPreview: {"track_id": 10}, toolStats: {},
		toolFolder: {}, toolVideo: {"path": "namemarker one.mp4"}, toolSave: {"langs": []string{"en"}},
	} {
		text, _ := lab.call(t, name, args)
		all += text
	}
	if strings.Contains(all+strings.Join(lab.node.seen(), "\n"), secretToken) {
		t.Error("the token was used")
	}
}

func TestMCPBusyNodeEndsTheCall(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.node.busy = true
	start := time.Now()
	out := callInto[batchOutput](t, lab, toolFolder, toolArgs{"limit": 2})
	if time.Since(start) > 5*time.Second || out.NextOffset != 0 || len(out.Videos) != 0 || len(out.Notes) != 1 || !out.Incomplete {
		t.Errorf("got %+v", out)
	}
	lab.wantCode(t, "rate_limited", toolVideo, toolArgs{"path": "namemarker one.mp4"})
}

// A node that is down is no fault of the videos, and naming it names no file.
func TestMCPNodeDown(t *testing.T) {
	for _, hide := range []bool{false, true} {
		lab := newMCPLab(t, func(c *mcpConfig) { c.server, c.hideNames = "http://127.0.0.1:1", hide })
		out := callInto[batchOutput](t, lab, toolFolder, toolArgs{})
		if len(out.Videos) != 4 || out.Counts[core.BatchError] != 4 {
			t.Fatalf("hide %v: %+v", hide, out)
		}
		for _, v := range out.Videos {
			if v.Detail != noNode {
				t.Errorf("hide %v: %q", hide, v.Detail)
			}
		}
		lab.wantCode(t, "node_unreachable", toolStats, toolArgs{})
	}
	lab := newMCPLab(t, func(c *mcpConfig) { c.hideNames = true })
	put(t, filepath.Join(lab.root, "p.mp4"), "broken")
	for _, v := range callInto[batchOutput](t, lab, toolFolder, toolArgs{}).Videos {
		if v.Status == core.BatchError && v.Detail != "could not be processed" {
			t.Errorf("a broken file: %q", v.Detail)
		}
	}
}

func TestMCPFingerprintsOnce(t *testing.T) {
	var made atomic.Int32
	lab := newMCPLab(t, func(c *mcpConfig) {
		c.fingerprint = func(ctx context.Context, p string) (core.Fingerprint, error) {
			made.Add(1)
			return core.FingerprintFile(ctx, "", "", p)
		}
	})
	for _, name := range []string{"namemarker one.mp4", "sub/namemarker two.mkv", "sub/twins.mp4", "sub/unknown.mp4"} {
		put(t, filepath.Join(lab.root, filepath.FromSlash(name)), strings.Repeat(name, 10_000))
	}
	for range 2 {
		callInto[batchOutput](t, lab, toolFolder, toolArgs{})
		callInto[videoOutput](t, lab, toolVideo, toolArgs{"path": "namemarker one.mp4"})
	}
	if n := made.Load(); n != 4 {
		t.Errorf("4 videos were fingerprinted %d times", n)
	}
}

func TestMCPPanicIsAnError(t *testing.T) {
	lab := newMCPLab(t, nil)
	put(t, filepath.Join(lab.root, "p.mp4"), "panic")
	lab.wantCode(t, "internal", toolVideo, toolArgs{"path": "p.mp4"})
	out := callInto[batchOutput](t, lab, toolFolder, toolArgs{})
	if out.Counts[core.BatchError] != 1 || out.Counts[core.BatchMatched] != 2 {
		t.Errorf("one bad video must cost only itself: %v", out.Counts)
	}
	callInto[videoOutput](t, lab, toolVideo, toolArgs{"path": "namemarker one.mp4"})
}

func TestMCPOneJobAtATimeAndCancelling(t *testing.T) {
	started, running, most := make(chan struct{}, 10), 0, 0
	var mu sync.Mutex
	release := make(chan struct{})
	lab := newMCPLab(t, func(c *mcpConfig) {
		c.fingerprint = func(ctx context.Context, p string) (core.Fingerprint, error) {
			mu.Lock()
			running++
			most = max(most, running)
			mu.Unlock()
			defer func() { mu.Lock(); running--; mu.Unlock() }()
			started <- struct{}{}
			select {
			case <-release:
				return fakeFingerprint(ctx, p)
			case <-ctx.Done():
				return core.Fingerprint{}, ctx.Err()
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := lab.session.CallTool(ctx, &mcp.CallToolParams{Name: toolVideo, Arguments: toolArgs{"path": "namemarker one.mp4"}})
		first <- err
	}()
	<-started
	second := make(chan bool, 1)
	go func() {
		res, err := lab.session.CallTool(context.Background(), &mcp.CallToolParams{Name: toolVideo, Arguments: toolArgs{"path": "sub/twins.mp4"}})
		second <- err == nil && !res.IsError
	}()
	// A quick tool is not held up by the long one.
	callInto[statsOutput](t, lab, toolStats, toolArgs{})
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled call: %v", err)
	}
	<-started
	close(release)
	if !<-second {
		t.Error("the waiting call failed")
	}
	if most != 1 {
		t.Errorf("%d jobs ran at once", most)
	}
}

func TestMCPProgressNamesNoFile(t *testing.T) {
	lab := newMCPLab(t, nil)
	var mu sync.Mutex
	var messages []string
	s, _, err := newMCPServer(mcpConfig{server: lab.node.URL, folders: mustFolders(t, lab.root), fingerprint: fakeFingerprint})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) {
			mu.Lock()
			defer mu.Unlock()
			messages = append(messages, r.Params.Message)
		},
	}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	p := &mcp.CallToolParams{Name: toolFolder, Arguments: toolArgs{}}
	p.SetProgressToken("x")
	if _, err := cs.CallTool(ctx, p); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(messages) == 0 || strings.Contains(strings.Join(messages, " "), "marker") {
		t.Errorf("messages: %v", messages)
	}
}

func mustFolders(t *testing.T, root string) *mcpFolders {
	t.Helper()
	f, err := newMCPFolders([]string{"movies=" + root})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestMCPFolderFlags(t *testing.T) {
	for _, bad := range [][]string{{"nopath"}, {"=x"}, {"a="}, {"a b=x"}, {"../x=y"}, {"a=x", "a=y"}} {
		if _, err := newMCPFolders(bad); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
	f, err := newMCPFolders([]string{"m=/a,b=c"})
	if err != nil || filepath.Base(f.folders[0].path) != "a,b=c" {
		t.Errorf("%+v %v", f, err)
	}
}

func TestMCPSaveLeavesADanglingLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks")
	}
	lab := newMCPLab(t, nil)
	link := filepath.Join(lab.root, "namemarker one.en.srt")
	if err := os.Symlink(filepath.Join(lab.outside, "offline.srt"), link); err != nil {
		t.Fatal(err)
	}
	lab.call(t, toolSave, toolArgs{"langs": []string{"en"}, "path": "namemarker one.mp4"})
	if _, err := os.Readlink(link); err != nil {
		t.Errorf("the link was replaced: %v", err)
	}
	if _, err := os.Stat(filepath.Join(lab.outside, "offline.srt")); err == nil {
		t.Error("written through the link, outside the folder")
	}
}

func TestMCPFolderSwappedForALinkMeanwhile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs symlinks")
	}
	var lab *mcpLab
	lab = newMCPLab(t, func(c *mcpConfig) {
		c.fingerprint = func(ctx context.Context, p string) (core.Fingerprint, error) {
			fp, err := fakeFingerprint(ctx, p)
			sub := filepath.Join(lab.root, "sub")
			if rerr := os.Rename(sub, sub+".old"); rerr != nil {
				return fp, rerr
			}
			return fp, errors.Join(err, os.Symlink(lab.outside, sub))
		}
	})
	before := treeOf(t, lab.outside)
	text, _ := lab.call(t, toolSave, toolArgs{"langs": []string{"de"}, "path": "sub/namemarker two.mkv"})
	if treeOf(t, lab.outside) != before {
		t.Errorf("written outside the folder: %s", text)
	}
}

func TestMCPReportsWhatWasSavedBeforeStopping(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.node.extra = []client.Release{{ID: 9, OSHash: oshashFor('q'), Tracks: []client.TrackSummary{{ID: 90, Lang: "en"}, {ID: 91, Lang: "de"}}}}
	lab.node.trackWait = map[string]string{"91": "60"}
	put(t, filepath.Join(lab.root, "two langs.mp4"), "q")
	out := callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"en", "de"}, "path": "two langs.mp4"})
	if !out.Incomplete || len(out.Videos) != 1 || out.Videos[0].Written != 1 || out.Counts[core.BatchWritten] != 1 {
		t.Errorf("got %+v", out)
	}
}

func TestMCPSaysWhoMadeWhatItSaved(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.node.extra = []client.Release{{ID: 9, OSHash: oshashFor('q'), Tracks: []client.TrackSummary{{ID: 90, Lang: "en"}, {ID: 91, Lang: "de", Generated: true, GeneratedSource: "detected"}}}}
	put(t, filepath.Join(lab.root, "two langs.mp4"), "q")
	out := callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"en", "de"}, "path": "two langs.mp4"})
	want := []savedTrack{{"en", madeBy(false, "")}, {"de", madeBy(true, "detected")}}
	if len(out.Videos) != 1 || !slices.Equal(out.Videos[0].Saved, want) {
		t.Errorf("got %+v, want %+v", out.Videos, want)
	}
}

func TestMCPManyShortWaitsEnd(t *testing.T) {
	lab := newMCPLab(t, nil)
	// Overflows into a fraction of a second.
	lab.node.trackWait = map[string]string{"10": "18446744074"}
	start := time.Now()
	out := callInto[batchOutput](t, lab, toolSave, toolArgs{"langs": []string{"en"}, "path": "namemarker one.mp4"})
	if !out.Incomplete || time.Since(start) > 15*time.Second {
		t.Errorf("after %s: %+v", time.Since(start), out)
	}
}

func TestMCPMatchedIsNotAvailable(t *testing.T) {
	lab := newMCPLab(t, nil)
	lab.node.extra = []client.Release{{ID: 9, OSHash: oshashFor('q'), Siblings: []client.Sibling{{ID: 90, ReleaseID: 8, Lang: "en"}}}}
	put(t, filepath.Join(lab.root, "other cut.mp4"), "q")
	for _, c := range []struct {
		args      toolArgs
		available int
	}{{toolArgs{}, 2}, {toolArgs{"langs": []string{"pt"}}, 1}, {toolArgs{"langs": []string{"fr"}}, 0}} {
		out := callInto[batchOutput](t, lab, toolFolder, c.args)
		if out.Available == nil || *out.Available != c.available {
			t.Errorf("%v: want %d available, got %+v", c.args, c.available, out)
		}
	}
}

func TestMCPAnswersStayShort(t *testing.T) {
	lab := newMCPLab(t, nil)
	big := client.Release{ID: 9, OSHash: oshashFor('q'), Title: strings.Repeat("ü", 50_000)}
	for i := range 3000 {
		big.Siblings = append(big.Siblings, client.Sibling{ID: int64(1000 + i), ReleaseID: 8, Lang: "en"})
		big.Tracks = append(big.Tracks, client.TrackSummary{ID: int64(5000 + i), Lang: fmt.Sprintf("x%d", i), CreditedTo: strings.Repeat("c", 100)})
		big.Performers = append(big.Performers, "Somebody")
	}
	lab.node.extra = []client.Release{big}
	put(t, filepath.Join(lab.root, "big.mp4"), "q")
	for name, args := range map[string]toolArgs{toolVideo: {"path": "big.mp4"}, toolFolder: {}} {
		text, isError := lab.call(t, name, args)
		if isError || len(text) > 300_000 {
			t.Errorf("%s: isError=%v, %d bytes", name, isError, len(text))
		}
	}
}

func TestMCPUnusableFFmpeg(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "secret-place", "ffprobe")
	lab := newMCPLab(t, func(c *mcpConfig) { c.fingerprint, c.ffmpeg, c.ffprobe = nil, missing, missing })
	for name, args := range map[string]toolArgs{toolVideo: {"path": "namemarker one.mp4"}, toolFolder: {}} {
		lab.wantCode(t, "ffmpeg_missing", name, args)
		if text, _ := lab.call(t, name, args); strings.Contains(text, "secret-place") {
			t.Errorf("%s: %s", name, text)
		}
	}
}

func TestMCPNameThatIsNotText(t *testing.T) {
	lab := newMCPLab(t, nil)
	if runtime.GOOS != "linux" || os.WriteFile(filepath.Join(lab.root, "caf\xe9.mp4"), []byte("a"), 0o600) != nil {
		t.Skip("this system has no such names")
	}
	for _, v := range callInto[batchOutput](t, lab, toolFolder, toolArgs{}).Videos {
		if v.ID != "" {
			if out := callInto[videoOutput](t, lab, toolVideo, toolArgs{"id": v.ID}); len(out.Candidates) != 1 {
				t.Errorf("got %+v", out)
			}
			return
		}
	}
	t.Error("no id for a name that is not text")
}

func TestSpelledOnDisk(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "Movie.mp4"), "a")
	info, err := os.Stat(filepath.Join(dir, "Movie.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if got := spelledOnDisk(filepath.Join(dir, "MOVIE.mp4"), info); filepath.Base(got) != "Movie.mp4" {
		t.Errorf("got %q", got)
	}
}
