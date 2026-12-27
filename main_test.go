package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestHelpNeverShowsTheToken(t *testing.T) {
	const secret = "zorblat-token-0123456789"
	t.Setenv("MOANDROP_TOKEN", secret)
	names := []string{""}
	for _, c := range newRoot().Commands() {
		names = append(names, c.Name())
	}
	for _, name := range names {
		for _, args := range [][]string{{name, "--help"}, {name, "--no-such-flag"}} {
			if name == "" {
				args = args[1:]
			}
			root := newRoot()
			root.SilenceUsage = false
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetArgs(args)
			_ = root.Execute()
			if out.Len() == 0 {
				t.Errorf("%v printed nothing", args)
			}
			if strings.Contains(out.String(), secret) {
				t.Errorf("%v shows the token", args)
			}
			if strings.Contains(out.String(), `\n`) {
				t.Errorf("%v shows a raw newline", args)
			}
		}
	}
}

func TestTokenFromFlagOrEnvironment(t *testing.T) {
	t.Cleanup(func() { flagServer, flagToken = "", "" })
	for _, tc := range []struct {
		env, want string
		args      []string
	}{
		{"from-env", "from-env", []string{"probe"}},
		{"from-env", "from-flag", []string{"probe", "--token", "from-flag"}},
		{"from-env", "", []string{"probe", "--token", ""}},
		{"", "", []string{"probe"}},
	} {
		t.Setenv("MOANDROP_TOKEN", tc.env)
		root := newRoot()
		got := "not run"
		root.AddCommand(&cobra.Command{Use: "probe", Run: func(*cobra.Command, []string) { got = flagToken }})
		root.SetArgs(tc.args)
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("env %q, %v: token %q, want %q", tc.env, tc.args, got, tc.want)
		}
	}
}
