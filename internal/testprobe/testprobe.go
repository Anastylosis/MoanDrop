// Package testprobe lets the tests share subtitles without ffmpeg: the test
// program itself plays ffprobe, on every system.
package testprobe

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"
)

const answer = "MOANDROP_TEST_FFPROBE"

// Main belongs at the start of TestMain. It ends the program if that was
// started as ffprobe.
func Main() {
	if s, ok := os.LookupEnv(answer); ok && len(os.Args) > 1 && os.Args[1] == "-v" {
		fmt.Printf(`{"format": {"duration": %q}}`, s)
		os.Exit(0)
	}
}

// Use makes the test program the ffprobe that core finds, for every video
// with this length in seconds. ffmpeg stays as it is.
func Use(t *testing.T, seconds string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(answer, seconds)
	t.Setenv("MOANDROP_FFPROBE", exe)
}

// None leaves no ffprobe and no ffmpeg to be found or downloaded.
func None(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{"PATH": t.TempDir(), "MOANDROP_FFMPEG": "", "MOANDROP_FFPROBE": "", "MOANDROP_NO_DOWNLOAD": "1"} {
		t.Setenv(k, v)
	}
}

// Upload reads an upload into got, which may be nil. Like a real node it
// refuses one without the video's length; the caller must then return.
func Upload(w http.ResponseWriter, r *http.Request, got any) bool {
	b, err := io.ReadAll(r.Body)
	var need struct {
		DurationMs int64 `json:"duration_ms"`
	}
	if err == nil {
		err = json.Unmarshal(b, &need)
	}
	if err == nil && got != nil {
		err = json.Unmarshal(b, got)
	}
	if err != nil || need.DurationMs <= 0 {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error": "duration_ms is required"}`))
		return false
	}
	return true
}
