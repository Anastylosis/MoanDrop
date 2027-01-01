package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func allowAll(c *mcpConfig) { c.allow, c.token = mcpGroups, secretToken }

// What an AI app sees: names, descriptions, arguments and annotations. The
// first file is what every existing setup gets, so a group's tools must never
// turn up in it. Write them anew with UPDATE_GOLDEN=1, and read the diff.
func TestMCPToolListsAreAsAgreed(t *testing.T) {
	for file, change := range map[string]func(*mcpConfig){"mcp_tools.golden.json": nil, "mcp_tools_all.golden.json": allowAll} {
		res, err := newMCPLab(t, change).session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range res.Tools {
			// Too long to read, and the hide rules pin the fields.
			tool.OutputSchema = nil
		}
		b, err := json.MarshalIndent(res.Tools, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		path, got := filepath.Join("testdata", file), string(b)+"\n"
		if os.Getenv("UPDATE_GOLDEN") != "" {
			if err := errorsOf(os.MkdirAll("testdata", 0o755), os.WriteFile(path, []byte(got), 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ReplaceAll(string(want), "\r\n", "\n") != got {
			t.Errorf("%s: the tools are now\n%s", file, got)
		}
	}
}

func errorsOf(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestMCPAnnotations(t *testing.T) {
	tools := listTools(t, newMCPLab(t, allowAll).session)
	if len(tools) != len(mcpToolNames) {
		t.Errorf("%d tools, want %d", len(tools), len(mcpToolNames))
	}
	changes := map[string]bool{ // and whether it is destructive
		toolSave: false, toolStopJob: false, toolChosen: false, toolExact: false,
		toolReplace: true, toolUndo: true, toolShare: true,
	}
	for name, tool := range tools {
		destructive, writes := changes[name]
		if a := tool.Annotations; a.ReadOnlyHint == writes || a.DestructiveHint == nil || *a.DestructiveHint != destructive || a.OpenWorldHint == nil {
			t.Errorf("%s: wrong annotations %+v", name, a)
		}
	}
}

func TestMCPGroupsAreOffByDefault(t *testing.T) {
	tools := listTools(t, newMCPLab(t, func(c *mcpConfig) { c.token = secretToken }).session)
	for tool := range toolGroups {
		if tools[tool] != nil {
			t.Errorf("%s is there without its group", tool)
		}
	}
	for _, group := range mcpGroups {
		tools := listTools(t, newMCPLab(t, func(c *mcpConfig) { c.allow = []string{group} }).session)
		for tool, of := range toolGroups {
			if (tools[tool] != nil) != (of == group) {
				t.Errorf("group %s: %s is there: %v", group, tool, tools[tool] != nil)
			}
		}
	}
	if _, _, err := newMCPServer(mcpConfig{allow: []string{"everything"}}); err == nil || !strings.Contains(err.Error(), "choose, replace, share, exact") {
		t.Errorf("an unknown group: %v", err)
	}
	tools = listTools(t, newMCPLab(t, func(c *mcpConfig) {
		allowAll(c)
		c.disable = []string{toolReplacePreview, toolUndoPreview, toolSharePreview, toolJobStatus}
	}).session)
	for _, name := range []string{toolReplace, toolUndo, toolShare, toolStopJob} {
		if tools[name] != nil {
			t.Errorf("%s is there without the tool it needs", name)
		}
	}
}

func TestMCPHiddenNamesLeaveOutWhatNeedsThem(t *testing.T) {
	cfg := mcpConfig{hideNames: true, folders: mustFolders(t, t.TempDir()), allow: mcpGroups, token: secretToken}
	for _, tool := range mcpToolNames {
		_, decided := hideRules[tool]
		if cfg.offers(tool) != decided {
			t.Errorf("%s: offered %v, has a rule %v", tool, cfg.offers(tool), decided)
		}
	}
	if n := cfg.notices(); len(n) != 2 {
		t.Errorf("notices: %v", n)
	}
	cfg.hideNames, cfg.token = false, ""
	if n := cfg.notices(); len(n) != 1 || !strings.Contains(n[0], "MOANDROP_TOKEN") {
		t.Errorf("notices: %v", n)
	}
}

// fieldsOf lists the JSON paths of a type, without the lists' brackets.
func fieldsOf(t reflect.Type, prefix string) []string {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice:
		return fieldsOf(t.Elem(), prefix)
	case reflect.Map:
		return []string{prefix + ".*"}
	case reflect.Struct:
		var out []string
		for i := range t.NumField() {
			f := t.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if f.Anonymous && name == "" {
				out = append(out, fieldsOf(f.Type, prefix)...)
				continue
			}
			out = append(out, fieldsOf(f.Type, strings.TrimPrefix(prefix+"."+name, "."))...)
		}
		return out
	}
	return []string{prefix}
}

// A field that is in neither list of its tool stays here, but somebody has to
// decide.
func TestMCPHideRulesAreComplete(t *testing.T) {
	for tool, out := range map[string]any{
		toolSearch: searchOutput{}, toolPreview: previewOutput{}, toolStats: statsOutput{}, toolTrending: trendingOutput{},
		toolFolder: batchOutput{}, toolSave: batchOutput{}, toolVideo: videoOutput{}, toolExact: videoOutput{},
		toolChosen: chosenOutput{}, toolJobStatus: jobStatusOutput{}, toolStopJob: stopJobOutput{},
	} {
		fields := fieldsOf(reflect.TypeOf(out), "")
		rule := hideRules[tool]
		shown, hidden := strings.Fields(rule.shown), strings.Fields(rule.hidden)
		for _, f := range fields {
			if slices.Contains(shown, f) == slices.Contains(hidden, f) {
				t.Errorf("%s: %s has to be either shown or hidden", tool, f)
			}
		}
		for _, f := range append(shown, hidden...) {
			if !slices.Contains(fields, f) && f != "job.result.*" {
				t.Errorf("%s: there is no field %s", tool, f)
			}
		}
	}
}

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"a\u2800b\u034f\U000E0101": "a[U+2800]b[U+034F][U+E0101]",
		"Al\u200dbum\r\tone":       "Al[U+200D]bum[U+000D]\tone",
		"❤️ 👩\u200d💻 日本\n":         "❤️ 👩\u200d💻 日本\n",
	} {
		if got := (&mcpServer{}).say(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestMCPPolish(t *testing.T) {
	m := &mcpServer{cfg: mcpConfig{token: secretToken}}
	in := searchOutput{Total: 1 << 62, Releases: []searchRelease{{ReleaseID: 1<<62 + 1, Title: "a\u202eb\u200b\x1b[2J \U000E0041 👩\u200d💻\tc\nd", Studio: "x" + secretToken + "y"}}}
	out, err := polish(m, toolSearch, in)
	if err != nil {
		t.Fatal(err)
	}
	r := out.Releases[0]
	if r.Title != "a[U+202E]b[U+200B][U+001B][2J [U+E0041] 👩\u200d💻\tc\nd" || r.Studio != "x[account token]y" || r.ReleaseID != 1<<62+1 || out.Total != 1<<62 {
		t.Errorf("got %+v", out)
	}
	m.cfg.hideNames = true
	if out, err := polish(m, toolFolder, batchOutput{Folder: "movies", Videos: []batchRow{{videoRef: videoRef{Path: "p", ID: "i"}}}}); err != nil || out.Videos[0].Path != "" || out.Videos[0].ID != "i" || out.Folder != "movies" {
		t.Errorf("hidden: %+v %v", out, err)
	}
	if out, err := polish(m, "undecided", batchOutput{Folder: "movies"}); err != nil || out.Folder != "" {
		t.Errorf("a tool without a rule: %+v %v", out, err)
	}
}

func TestMCPInstructionsNameTheCommands(t *testing.T) {
	folders := mustFolders(t, t.TempDir())
	off := mcpConfig{folders: folders}.instructions()
	for _, want := range []string{"moandrop match <video> --write --track <id>", "--overwrite", "moandrop push", "moandrop details", "--exact", "--allow"} {
		if !strings.Contains(off, want) {
			t.Errorf("without groups nothing says %q", want)
		}
	}
	on := mcpConfig{folders: folders, allow: mcpGroups, token: secretToken}.instructions()
	if strings.Contains(on, "does not do") || strings.Contains(on, secretToken) || !strings.Contains(on, "preview_id") {
		t.Errorf("with every group: %s", on)
	}
}
