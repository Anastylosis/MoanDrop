package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Anastylosis/MoanSubs/client"
)

// FeaturePreview is the node feature behind PreviewTrack.
const FeaturePreview = "preview"

// Wording of the preview window.
const (
	PreviewUnsupportedMessage = "This server doesn't offer previews yet."
	PreviewFramesNote         = "Frames from your video, each with the line shown at that moment. If they don't belong together, shift the subtitle."
	PreviewNoFramesNote       = "No frames: ffmpeg isn't available."
)

// PreviewFacts sums a preview up in one or two sentences.
func PreviewFacts(p *client.Preview, shift time.Duration) string {
	lines := "lines"
	if p.Cues == 1 {
		lines = "line"
	}
	s := fmt.Sprintf("%d %s, from %s to %s.", p.Cues, lines, previewClock(p.FirstMs, shift), previewClock(p.LastMs, shift))
	if p.LongestGapMs >= time.Minute.Milliseconds() {
		s += fmt.Sprintf(" Longest stretch without text: %s, from %s.",
			previewClock(p.LongestGapMs, 0), previewClock(p.LongestGapAtMs, shift))
	}
	return s
}

// PreviewText is the sampled lines as they would read once shifted.
func PreviewText(p *client.Preview, shift time.Duration) string {
	var b strings.Builder
	for i, section := range p.Sections {
		if i > 0 {
			b.WriteString("\n…\n\n")
		}
		for _, c := range section {
			fmt.Fprintf(&b, "%s  %s\n", previewClock(c.StartMs, shift), strings.ReplaceAll(c.Text, "\n", "\n          "))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func previewClock(ms int64, shift time.Duration) string {
	sec := int64(max(0, time.Duration(ms)*time.Millisecond+shift) / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d", sec/3600, sec/60%60, sec%60)
}

// FrameCues picks up to three lines to show against the video: the middle one
// of each section, or the first, middle and last of a single section.
func FrameCues(p *client.Preview) []client.PreviewCue {
	var out []client.PreviewCue
	if len(p.Sections) == 1 {
		s := p.Sections[0]
		if len(s) <= 3 {
			return s
		}
		return []client.PreviewCue{s[0], s[len(s)/2], s[len(s)-1]}
	}
	for _, s := range p.Sections {
		if len(s) > 0 {
			out = append(out, s[len(s)/2])
		}
	}
	return out
}

// FrameTime is the moment a line's frame is taken: halfway through it.
func FrameTime(c client.PreviewCue, shift time.Duration) time.Duration {
	return max(0, time.Duration((c.StartMs+c.EndMs)/2)*time.Millisecond+shift)
}

// ErrNoFrame means the video has no picture at that time, usually because
// the subtitle runs past its end.
var ErrNoFrame = errors.New("past the end of your video")

// ExtractFrame decodes one small frame of a local video.
func ExtractFrame(ctx context.Context, ffmpeg, videoPath string, at time.Duration) (image.Image, error) {
	cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error",
		"-ss", strconv.FormatFloat(at.Seconds(), 'f', 3, 64), "-i", videoPath,
		"-map", "0:v:0", "-frames:v", "1", "-vf", "scale=320:-2", "-c:v", "png", "-f", "image2pipe", "-")
	hideConsole(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("reading a frame: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.Len() == 0 {
		return nil, ErrNoFrame
	}
	return png.Decode(&stdout)
}

// MaxShift is far beyond any real difference between two cuts; more is a typo.
const MaxShift = time.Hour

// ParseShift reads seconds, signed, with a dot or a comma: "1.5", "-0,3".
func ParseShift(s string) (time.Duration, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || !(v >= -MaxShift.Seconds() && v <= MaxShift.Seconds()) {
		return 0, errors.New("the shift must be a number of seconds, such as 1.5 or -0.3")
	}
	return time.Duration(math.Round(v*1000)) * time.Millisecond, nil
}

// FormatShift is the signed form shown to the user: "+1.5 s".
func FormatShift(d time.Duration) string {
	s := strconv.FormatFloat(d.Seconds(), 'f', -1, 64)
	if d > 0 {
		s = "+" + s
	}
	return s + " s"
}

var srtTimes = regexp.MustCompile(`(?m)^(\d{2,}):(\d{2}):(\d{2}),(\d{3}) --> (\d{2,}):(\d{2}):(\d{2}),(\d{3})[ \t]*\r?$`)

// ShiftSRT moves every line of an SRT body, clamping at zero rather than
// dropping lines, as the server does with its own shifts.
func ShiftSRT(body string, shift time.Duration) (string, error) {
	if shift == 0 {
		return body, nil
	}
	if !srtTimes.MatchString(body) {
		return "", errors.New("can't shift this subtitle: no times found in it")
	}
	return srtTimes.ReplaceAllStringFunc(body, func(line string) string {
		m := srtTimes.FindStringSubmatch(line)
		return srtClock(m[1:5], shift) + " --> " + srtClock(m[5:9], shift)
	}), nil
}

func srtClock(f []string, shift time.Duration) string {
	var n [4]int64
	for i := range n {
		n[i], _ = strconv.ParseInt(f[i], 10, 64)
	}
	ms := max(0, ((n[0]*60+n[1])*60+n[2])*1000+n[3]+shift.Milliseconds())
	return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}
