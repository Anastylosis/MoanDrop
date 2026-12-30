package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Anastylosis/MoanDrop/internal/testprobe"
)

const asProgram = "MOANDROP_TEST_AS_PROGRAM"

func TestMain(m *testing.M) {
	testprobe.Main()
	if os.Getenv(asProgram) != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

// The real program, as an app starts it: stdout carries only the protocol, and
// the token from the environment turns up nowhere.
func TestMCPAsAProgram(t *testing.T) {
	lab := newMCPLab(t, nil)
	video := filepath.Join(lab.root, "Market Day.mp4")
	put(t, video, strings.Repeat("Market Day", 20_000))
	put(t, filepath.Join(lab.root, "Market Day.en.srt"), srt("hello"))
	cmd := exec.Command(os.Args[0], "mcp", "--server", lab.node.URL, "--folder", "movies="+lab.root, "--no-phash", "--allow", "choose,replace", "--allow", "share")
	cmd.Env = append(os.Environ(), asProgram+"=1", "MOANDROP_TOKEN="+secretToken)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	over := time.AfterFunc(50*time.Second, func() { _ = cmd.Process.Kill() })
	defer over.Stop()
	lines, all := bufio.NewScanner(out), ""
	lines.Buffer(nil, 1<<24)
	ask := func(id int, method, params string) map[string]any {
		t.Helper()
		msg, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": json.RawMessage(params)})
		if _, err := in.Write(append(msg, '\n')); err != nil {
			t.Fatal(err)
		}
		for lines.Scan() {
			all += lines.Text()
			var got map[string]any
			if err := json.Unmarshal(lines.Bytes(), &got); err != nil || got["jsonrpc"] != "2.0" {
				t.Fatalf("stdout has something else: %q", lines.Text())
			}
			if got["id"] == float64(id) {
				return got
			}
		}
		t.Fatalf("no answer; stderr: %s", stderr.String())
		return nil
	}
	ask(1, "initialize", `{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`)
	if _, err := in.Write([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	tools, _ := json.Marshal(ask(2, "tools/list", `{}`))
	if !strings.Contains(string(tools), `"`+toolShare+`"`) || strings.Contains(string(tools), toolExact) {
		t.Errorf("the tools: %s", tools)
	}
	ask(3, "tools/call", `{"name":"match_folder","arguments":{}}`)
	ask(4, "tools/call", `{"name":"replace_preview","arguments":{"path":"Market Day.mp4","track_ids":[10]}}`)
	ask(5, "tools/call", `{"name":"share_preview","arguments":{"what":"subtitle","path":"Market Day.mp4"}}`)
	details, _ := json.Marshal(ask(6, "tools/call", `{"name":"share_preview","arguments":{"what":"details","path":"Market Day.mp4","title":"Market Day"}}`))
	if !strings.Contains(string(details), "preview_id") {
		t.Errorf("the details: %s", details)
	}
	if runtime.GOOS == "windows" {
		_ = in.Close()
	} else if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for lines.Scan() {
		all += lines.Text()
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("ended with %v: %s", err, stderr.String())
	}
	if strings.Contains(all+stderr.String(), secretToken) {
		t.Error("the token got out")
	}
	for _, r := range lab.node.seen() {
		if strings.Contains(r, secretToken) {
			t.Errorf("the token went along with %s", r)
		}
	}
}

func TestMCPAllowFlag(t *testing.T) {
	err := runCLI("mcp", "--allow", "replace,everything")
	if err == nil || !strings.Contains(err.Error(), `--allow "everything": want one of choose, replace, share, exact`) {
		t.Errorf("got %v", err)
	}
}
