package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Anastylosis/MoanDrop/internal/testprobe"
	"github.com/Anastylosis/MoanSubs/client"
)

// uploadServer answers POST /api/v1/subtitles with result, recording the
// request body the client actually sent.
func uploadServer(t *testing.T, result client.UploadResult) (*httptest.Server, *client.UploadRequest) {
	t.Helper()
	testprobe.Use(t, "60")
	var got client.UploadRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !testprobe.Upload(w, r, &got) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func writeSub(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPushSidecar_SendsFingerprintAndBody(t *testing.T) {
	srv, gotReq := uploadServer(t, client.UploadResult{TrackID: 5, ReleaseID: 9})
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	if err := os.WriteFile(video, []byte("video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := writeSub(t, dir, "scene.en.srt", "1\n00:00:01,000 --> 00:00:02,000\nhi\n")
	c := client.New(srv.URL, "tok")

	res, err := PushSidecar(context.Background(), c, video, "en", mustReadSubtitle(t, sub), "", "", PushOptions{})
	if err != nil {
		t.Fatalf("PushSidecar: %v", err)
	}
	if res.TrackID != 5 || res.ReleaseID != 9 {
		t.Fatalf("res = %+v", res)
	}
	if gotReq.Lang != "en" || gotReq.Body != "1\n00:00:01,000 --> 00:00:02,000\nhi\n" {
		t.Fatalf("server saw req = %+v", gotReq)
	}
	if gotReq.Stem != "scene" {
		t.Errorf("Stem = %q, want %q", gotReq.Stem, "scene")
	}
	if gotReq.OSHash == "" {
		t.Error("server saw no oshash")
	}
}

func TestPushSidecar_EmptyLangRejectedBeforeNetworkCall(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	_ = os.WriteFile(video, []byte("v"), 0o644)
	sub := writeSub(t, dir, "scene.srt", "body")
	c := client.New(srv.URL, "tok")

	if _, err := PushSidecar(context.Background(), c, video, "", mustReadSubtitle(t, sub), "", "", PushOptions{}); err == nil {
		t.Fatal("want error for an empty language")
	}
	if hit {
		t.Error("an unresolved language must fail before ever reaching the network")
	}
}

func TestReadSubtitle_OversizeBodyRejected(t *testing.T) {
	dir := t.TempDir()
	sub := writeSub(t, dir, "scene.en.srt", strings.Repeat("x", MaxTrackBytes+1))

	if _, err := ReadSubtitle(sub); err == nil {
		t.Fatal("want error for an oversize body")
	}
}

func TestPushSidecar_NoTokenSurfacesClientError(t *testing.T) {
	testprobe.Use(t, "60")
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	_ = os.WriteFile(video, []byte("v"), 0o644)
	sub := writeSub(t, dir, "scene.en.srt", "body")
	c := client.New("http://127.0.0.1:0", "") // no token, never actually dialed

	if _, err := PushSidecar(context.Background(), c, video, "en", mustReadSubtitle(t, sub), "", "", PushOptions{}); err == nil || errors.Is(err, ErrNoFFprobe) || errors.Is(err, ErrNoLength) {
		t.Fatal("want the client's own no-token error")
	}
}

func TestPushResult_Message(t *testing.T) {
	cases := []struct {
		res  PushResult
		want string
	}{
		{PushResult{TrackID: 1, ReleaseID: 2}, "uploaded as track 1 (release 2)"},
		{PushResult{TrackID: 1, ReleaseID: 2, Generated: true}, "uploaded as track 1 (release 2), detected as AI-generated"},
		{PushResult{TrackID: 1, ReleaseID: 2, Generated: true, GeneratedSource: GeneratedSourceProvenance}, "uploaded as track 1 (release 2), detected as AI-generated"},
		{PushResult{TrackID: 1, ReleaseID: 2, Generated: true, GeneratedSource: GeneratedSourceDeclared}, "uploaded as track 1 (release 2), labelled AI-generated as you declared"},
		// A duplicate stays a duplicate whatever the server says about generation.
		{PushResult{TrackID: 1, ReleaseID: 2, Generated: true, GeneratedSource: GeneratedSourceDeclared, Duplicate: true}, "already on the node: track 1 (release 2) — nothing new to share"},
		{PushResult{TrackID: 1, ReleaseID: 2, Duplicate: true}, "already on the node: track 1 (release 2) — nothing new to share"},
	}
	for _, c := range cases {
		if got := c.res.Message(); got != c.want {
			t.Errorf("Message() = %q, want %q", got, c.want)
		}
	}
}

func mustReadSubtitle(t *testing.T, path string) []byte {
	t.Helper()
	body, err := ReadSubtitle(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestPushSidecar_SendsAuthorshipAndDeclaration(t *testing.T) {
	srv, gotReq := uploadServer(t, client.UploadResult{TrackID: 5, ReleaseID: 9, Generated: true, GeneratedSource: GeneratedSourceDeclared})
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	if err := os.WriteFile(video, []byte("video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := writeSub(t, dir, "scene.en.srt", "body")
	c := client.New(srv.URL, "tok")

	res, err := PushSidecar(context.Background(), c, video, "en", mustReadSubtitle(t, sub), "", "", PushOptions{Authorship: AuthorshipCredited, Generated: true})
	if err != nil {
		t.Fatalf("PushSidecar: %v", err)
	}
	if gotReq.Authorship != AuthorshipCredited || !gotReq.Generated {
		t.Fatalf("server saw authorship=%q generated=%v, want credited/true", gotReq.Authorship, gotReq.Generated)
	}
	if res.GeneratedSource != GeneratedSourceDeclared {
		t.Errorf("GeneratedSource = %q, want the server's declared answer carried through", res.GeneratedSource)
	}
}

// TestPushSidecar_ZeroOptionsSendNoFields freezes the compatibility rule:
// a server predating the authorship feature must see the request it always
// did — no authorship key, no generated key.
func TestPushSidecar_ZeroOptionsSendNoFields(t *testing.T) {
	testprobe.Use(t, "60")
	var raw map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !testprobe.Upload(w, r, &raw) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(client.UploadResult{TrackID: 1, ReleaseID: 2})
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	if err := os.WriteFile(video, []byte("video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := writeSub(t, dir, "scene.en.srt", "body")

	if _, err := PushSidecar(context.Background(), client.New(srv.URL, "tok"), video, "en", mustReadSubtitle(t, sub), "", "", PushOptions{}); err != nil {
		t.Fatalf("PushSidecar: %v", err)
	}
	for _, key := range []string{"authorship", "generated"} {
		if _, present := raw[key]; present {
			t.Errorf("request carried %q with zero options; an older server must see no such field", key)
		}
	}
}

func TestPushSidecar_BadAuthorshipRejectedBeforeNetworkCall(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	if err := os.WriteFile(video, []byte("video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := writeSub(t, dir, "scene.en.srt", "body")

	_, err := PushSidecar(context.Background(), client.New(srv.URL, "tok"), video, "en", mustReadSubtitle(t, sub), "", "", PushOptions{Authorship: "mine"})
	if err == nil || !strings.Contains(err.Error(), "authorship") {
		t.Fatalf("err = %v, want the authorship vocabulary error", err)
	}
	if hit {
		t.Error("a bad authorship value must fail before reaching the network")
	}
}

func TestValidateAuthorship(t *testing.T) {
	for _, ok := range append([]string{""}, AuthorshipOrder...) {
		if err := ValidateAuthorship(ok); err != nil {
			t.Errorf("ValidateAuthorship(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"Shared", "mine", "credited "} {
		if err := ValidateAuthorship(bad); err == nil {
			t.Errorf("ValidateAuthorship(%q) = nil, want an error", bad)
		}
	}
	for _, a := range AuthorshipOrder {
		if AuthorshipDescriptions[a] == "" {
			t.Errorf("no description for %q", a)
		}
	}
}

func TestPushSidecar_SupersedesSentAndReported(t *testing.T) {
	srv, gotReq := uploadServer(t, client.UploadResult{TrackID: 9, ReleaseID: 4, Revision: 2, Supersedes: 5, RootID: 5})
	dir := t.TempDir()
	video := filepath.Join(dir, "scene.mp4")
	if err := os.WriteFile(video, []byte("video bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := writeSub(t, dir, "scene.en.srt", "body")

	res, err := PushSidecar(context.Background(), client.New(srv.URL, "tok"), video, "en", mustReadSubtitle(t, sub), "", "", PushOptions{Supersedes: 5})
	if err != nil {
		t.Fatalf("PushSidecar: %v", err)
	}
	if gotReq.Supersedes != 5 {
		t.Errorf("server saw supersedes=%d, want 5", gotReq.Supersedes)
	}
	if got, want := res.Message(), "uploaded as track 9 (release 4) — revision 2 of track 5"; got != want {
		t.Errorf("Message = %q, want %q", got, want)
	}
}

func TestPushResult_DeclinedRevisionMessages(t *testing.T) {
	retime := PushResult{TrackID: 9, ReleaseID: 4, Supersedes: 5, RevisionDeclined: RevisionDeclinedRetime, RevisionHint: "use the offset feature"}
	if got := retime.Message(); !strings.Contains(got, "only the timing changed") || !strings.Contains(got, "(use the offset feature)") || !strings.HasPrefix(got, "uploaded as track 9") {
		t.Errorf("retime message = %q", got)
	}
	diff := PushResult{TrackID: 9, ReleaseID: 4, Supersedes: 5, RevisionDeclined: RevisionDeclinedTooDifferent}
	if got := diff.Message(); !strings.Contains(got, "differs too much") {
		t.Errorf("too_different message = %q", got)
	}
}

func TestRevisionLabel(t *testing.T) {
	for rev, want := range map[int]string{0: "", 1: "", 2: "rev 2"} {
		if got := RevisionLabel(rev); got != want {
			t.Errorf("RevisionLabel(%d) = %q, want %q", rev, got, want)
		}
	}
}

func TestReadSubtitle_OnlyUTF8(t *testing.T) {
	dir := t.TempDir()
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{
		"utf8.srt":   {"za\u017c\u00f3\u0142\u0107", true},
		"bom.srt":    {"\ufeffza\u017c\u00f3\u0142\u0107", true},
		"cp1250.srt": {"za\xbf\xf3\xb3\xe6", false},
		"utf16.srt":  {"\xff\xfe1\x00", false},
	} {
		_, err := ReadSubtitle(writeSub(t, dir, name, c.body))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok=%v", name, err, c.ok)
		}
		if err != nil && !strings.Contains(err.Error(), "UTF-8") {
			t.Errorf("%s: %v does not say what is wrong", name, err)
		}
	}
}

func TestPushSidecar_SendsKind(t *testing.T) {
	srv, got := uploadServer(t, client.UploadResult{TrackID: 1, ReleaseID: 2})
	dir := t.TempDir()
	video := filepath.Join(dir, "v.mp4")
	if err := os.WriteFile(video, make([]byte, 200_000), 0o644); err != nil {
		t.Fatal(err)
	}
	c := client.New(srv.URL, "tok")
	if _, err := PushSidecar(context.Background(), c, video, "en", []byte("b"), "", "", PushOptions{Kind: KindOther, KindLabel: " songs "}); err != nil {
		t.Fatal(err)
	}
	if got.Kind != KindOther || got.KindLabel != "songs" {
		t.Errorf("server saw %q %q", got.Kind, got.KindLabel)
	}
}

func TestValidateKind(t *testing.T) {
	for _, c := range []struct {
		kind, label string
		ok          bool
	}{
		{"", "", true}, {KindSDH, "", true}, {KindOther, "songs", true}, {KindDefault, "", true},
		{"SDH", "", false}, {KindOther, " ", false}, {KindCC, "songs", false}, {"", "songs", false},
		{KindOther, strings.Repeat("x", 41), false}, {KindOther, "a\nb", false},
	} {
		if err := ValidateKind(c.kind, c.label); (err == nil) != c.ok {
			t.Errorf("ValidateKind(%q, %q) = %v, want ok=%v", c.kind, c.label, err, c.ok)
		}
	}
}

func TestMain(m *testing.M) {
	testprobe.Main()
	os.Exit(m.Run())
}

// The node refuses an upload without the video's length, so sharing by the
// exact file hash alone still has to read it, and to stop before the network
// when it cannot.
func TestPushSidecar_WithoutFFmpegStillSendsTheLength(t *testing.T) {
	srv, got := uploadServer(t, client.UploadResult{TrackID: 1, ReleaseID: 2})
	testprobe.None(t)
	testprobe.Use(t, "61.504")
	video := writeSub(t, t.TempDir(), "scene.mp4", "video bytes")
	push := func(ffprobe string) error {
		_, err := PushSidecar(context.Background(), client.New(srv.URL, "tok"), video, "en", []byte("b"), "", ffprobe, PushOptions{})
		return err
	}
	if err := push(""); err != nil {
		t.Fatal(err)
	}
	if got.DurationMs != 61_500 || got.PHash != "" || got.OSHash == "" {
		t.Errorf("sent %+v", got)
	}

	*got = client.UploadRequest{}
	for _, seconds := range []string{"", "N/A", "0", "-3", "0.0001"} {
		testprobe.Use(t, seconds)
		if err := push(""); !errors.Is(err, ErrNoLength) {
			t.Errorf("length %q: %v", seconds, err)
		}
	}
	testprobe.Use(t, "60")
	if err := push(filepath.Join(t.TempDir(), "nothing")); !errors.Is(err, ErrNoFFprobe) {
		t.Errorf("an ffprobe that is not there: %v", err)
	}
	t.Setenv("MOANDROP_FFPROBE", "")
	if err := push(""); !errors.Is(err, ErrNoFFprobe) || !strings.Contains(err.Error(), "Install ffmpeg") {
		t.Errorf("no ffprobe: %v", err)
	}
	if got.OSHash != "" {
		t.Errorf("something was sent: %+v", got)
	}
}

// One that an earlier run downloaded is used, but none is fetched.
func TestFindFFprobe_UsesTheCacheAndNeverDownloads(t *testing.T) {
	testprobe.None(t)
	t.Setenv("MOANDROP_NO_DOWNLOAD", "")
	setTempCache(t, t.TempDir())
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	t.Cleanup(srv.Close)
	build := ffBuild{version: "1", ffmpegName: "ffmpeg.exe", ffprobeName: "ffprobe.exe", ffmpegURL: srv.URL, ffprobeURL: srv.URL}
	if p, err := findFFprobe("", build); err == nil {
		t.Errorf("found %s", p)
	}
	dir, err := ffmpegCacheDir("1")
	if err != nil {
		t.Fatal(err)
	}
	cached := filepath.Join(dir, "ffprobe.exe")
	if err := os.WriteFile(cached, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if p, err := findFFprobe("", build); err != nil || p != cached {
		t.Errorf("got %q %v, want the cached one", p, err)
	}
	t.Setenv("MOANDROP_NO_DOWNLOAD", "1")
	if _, err := findFFprobe("", build); err == nil {
		t.Error("used the cache although that is turned off")
	}
	if hit {
		t.Error("asked for a download")
	}
}
