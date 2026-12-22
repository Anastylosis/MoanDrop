package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
)

func TestParseShift(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"": 0, "0": 0, "1.5": 1500 * time.Millisecond, "-0,3": -300 * time.Millisecond,
		" +2.3 ": 2300 * time.Millisecond, "3600": time.Hour,
	} {
		got, err := ParseShift(in)
		if err != nil || got != want {
			t.Errorf("ParseShift(%q) = %v, %v; want %v", in, got, err, want)
		}
		if back, err := ParseShift(strings.TrimSuffix(FormatShift(got), " s")); err != nil || back != want {
			t.Errorf("FormatShift(%v) does not read back: %v, %v", got, back, err)
		}
	}
	for _, in := range []string{"abc", "1:30", "NaN", "Inf", "-Inf", "3601", "1e9"} {
		if got, err := ParseShift(in); err == nil {
			t.Errorf("ParseShift(%q) = %v, want an error", in, got)
		}
	}
}

func TestShiftSRT(t *testing.T) {
	body := "1\n00:00:01,000 --> 00:00:02,500\nleave 00:00:01,000 --> 00:00:02,000 alone\n\n2\n00:59:59,900 --> 01:00:01,000\nb\n\n"
	got, err := ShiftSRT(body, 1200*time.Millisecond)
	want := "1\n00:00:02,200 --> 00:00:03,700\nleave 00:00:01,000 --> 00:00:02,000 alone\n\n2\n01:00:01,100 --> 01:00:02,200\nb\n\n"
	if err != nil || got != want {
		t.Errorf("shifted later: %v\n%s", err, got)
	}
	got, err = ShiftSRT(body, -2*time.Second)
	if err != nil || !strings.Contains(got, "00:00:00,000 --> 00:00:00,500") || !strings.Contains(got, "00:59:57,900") {
		t.Errorf("shifted earlier: %v\n%s", err, got)
	}
	if got, err := ShiftSRT("not an srt", 0); err != nil || got != "not an srt" {
		t.Errorf("no shift must leave the body alone: %q, %v", got, err)
	}
	if _, err := ShiftSRT("not an srt", time.Second); err == nil {
		t.Error("a body without times was reported as shifted")
	}
}

func TestDownloadTrackShifted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":7,"lang":"en","body":"1\n00:00:01,000 --> 00:00:02,000\nhi\n\n"}`))
	}))
	defer srv.Close()
	video := filepath.Join(t.TempDir(), "a.mp4")
	res, err := DownloadTrackShifted(context.Background(), client.New(srv.URL, ""), video, 7, 0, "en", 1500*time.Millisecond, false)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(res.Path)
	if err != nil || !strings.Contains(string(data), "00:00:02,500 --> 00:00:03,500") {
		t.Errorf("sidecar: %v\n%s", err, data)
	}
	if !strings.Contains(res.Note(), "shifted by +1.5 s") {
		t.Errorf("note = %q", res.Note())
	}
}

func TestPreviewWording(t *testing.T) {
	p := &client.Preview{Cues: 200, FirstMs: 5000, LastMs: 600_000, LongestGapMs: 90_000, LongestGapAtMs: 100_000,
		Sections: [][]client.PreviewCue{{{StartMs: 5000, Text: "a\nb"}}, {{StartMs: 300_000, Text: "c"}}}}
	if got, want := PreviewFacts(p, 0), "200 lines, from 00:00:05 to 00:10:00. Longest stretch without text: 00:01:30, from 00:01:40."; got != want {
		t.Errorf("facts = %q", got)
	}
	// Moving the subtitle moves its times, not the length of the gap.
	if got := PreviewFacts(p, 10*time.Second); !strings.Contains(got, "00:00:15 to 00:10:10") || !strings.Contains(got, "00:01:30, from 00:01:50") {
		t.Errorf("shifted facts = %q", got)
	}
	if got, want := PreviewText(p, -10*time.Second), "00:00:00  a\n          b\n\n…\n\n00:04:50  c"; got != want {
		t.Errorf("text = %q", got)
	}
}

func TestFrameCues(t *testing.T) {
	line := func(ms ...int64) (out []client.PreviewCue) {
		for _, m := range ms {
			out = append(out, client.PreviewCue{StartMs: m, EndMs: m + 100})
		}
		return out
	}
	for _, tc := range []struct {
		sections [][]client.PreviewCue
		want     []int64
	}{
		{nil, nil},
		{[][]client.PreviewCue{line(1, 2)}, []int64{1, 2}},
		{[][]client.PreviewCue{line(1, 2, 3, 4, 5)}, []int64{1, 3, 5}},
		{[][]client.PreviewCue{line(1, 2, 3), {}, line(7, 8, 9)}, []int64{2, 8}},
	} {
		var got []int64
		for _, c := range FrameCues(&client.Preview{Sections: tc.sections}) {
			got = append(got, c.StartMs)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("got %v, want %v", got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		}
	}
	if got := FrameTime(client.PreviewCue{StartMs: 1000, EndMs: 2000}, -5*time.Second); got != 0 {
		t.Errorf("frame before the start: %v", got)
	}
}

func TestExtractFrame(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	video := filepath.Join(t.TempDir(), "it's a clip.mp4")
	// Red for two seconds, then blue.
	out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=red:s=640x360:d=2", "-f", "lavfi", "-i", "color=blue:s=640x360:d=2",
		"-filter_complex", "[0][1]concat=n=2", video).CombinedOutput()
	if err != nil {
		t.Skipf("this ffmpeg can't make the test clip: %v: %s", err, out)
	}
	for at, wantRed := range map[time.Duration]bool{time.Second: true, 3 * time.Second: false} {
		img, err := ExtractFrame(context.Background(), ffmpeg, video, at)
		if err != nil {
			t.Fatal(err)
		}
		if b := img.Bounds(); b.Dx() != 320 || b.Dy() != 180 {
			t.Errorf("frame is %v", b)
		}
		r, _, b, _ := img.At(100, 100).RGBA()
		if (r > b) != wantRed {
			t.Errorf("wrong frame at %v: r=%d b=%d", at, r, b)
		}
	}
	if _, err := ExtractFrame(context.Background(), ffmpeg, video, time.Minute); !errors.Is(err, ErrNoFrame) {
		t.Errorf("past the end: %v", err)
	}
	if _, err := ExtractFrame(context.Background(), ffmpeg, filepath.Join(t.TempDir(), "missing.mp4"), 0); err == nil || errors.Is(err, ErrNoFrame) {
		t.Errorf("missing file: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ExtractFrame(ctx, ffmpeg, video, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}
