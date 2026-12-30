package core

import (
	"os/exec"
	"testing"
)

func TestShellQuote(t *testing.T) {
	for _, c := range []struct{ goos, in, want string }{
		{"linux", "Market Day.mp4", `'Market Day.mp4'`},
		{"linux", "it's $(touch x).mp4", `'it'\''s $(touch x).mp4'`},
		{"darwin", "a\nb.mp4", "<file>"},
		{"linux", "a\u202eb.mp4", "<file>"},
		{"windows", "Market Day & Night.mp4", `"Market Day & Night.mp4"`},
		{"windows", "$(calc).mp4", "<file>"},
		{"windows", "%PATH%.mp4", "<file>"},
		{"windows", "a”;calc;”.mp4", "<file>"},
	} {
		if got := shellQuote(c.goos, c.in); got != c.want {
			t.Errorf("%s %q: got %s, want %s", c.goos, c.in, got, c.want)
		}
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	hostile := "a'b\"c`id`$(id)$HOME;id&&id|id\\ *.mp4"
	out, err := exec.Command(sh, "-c", "printf %s "+shellQuote("linux", hostile)).Output()
	if err != nil || string(out) != hostile {
		t.Errorf("a shell reads %q (%v)", out, err)
	}
}
