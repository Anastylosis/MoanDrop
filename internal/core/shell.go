package core

import (
	"runtime"
	"strings"
	"unicode"
)

// ShellQuote quotes one word of a command that a person will paste into a
// terminal. File names come from downloads: one like `$(…).mp4` must stay a
// name. What cannot be quoted safely becomes the placeholder "<file>".
func ShellQuote(s string) string { return shellQuote(runtime.GOOS, s) }

func shellQuote(goos, s string) string {
	if strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "<file>"
	}
	if goos != "windows" {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	// cmd and PowerShell agree on double quotes only, and both look into them.
	// The curly ones end a string in PowerShell.
	if strings.ContainsAny(s, "%$`\"!^“”„") {
		return "<file>"
	}
	return `"` + s + `"`
}
