package core

import (
	"strings"
	"testing"
)

func TestCheckVoteNote(t *testing.T) {
	if n, err := CheckVoteNote("  late  "); err != nil || n != "late" {
		t.Errorf("got %q, %v", n, err)
	}
	if _, err := CheckVoteNote(strings.Repeat("\u017c", MaxVoteNoteRunes+1)); err == nil {
		t.Error("an over-long note must be refused")
	}
}
