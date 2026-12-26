package core

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// VoteReason is one of the reasons the server accepts for a down-vote; it
// refuses any other value.
type VoteReason struct{ Value, Label string }

// VoteReasons lists them in the order they are offered.
var VoteReasons = []VoteReason{
	{"out_of_sync", "Out of sync"},
	{"wrong_content", "Wrong content"},
	{"wrong_language", "Wrong language"},
	{"low_quality", "Low quality"},
	{"spam", "Spam"},
}

// MaxVoteNoteRunes mirrors the server's cap.
const MaxVoteNoteRunes = 300

// VoteReasonFromLabel maps an offered label back to its value.
func VoteReasonFromLabel(label string) (string, error) {
	for _, r := range VoteReasons {
		if r.Label == label {
			return r.Value, nil
		}
	}
	return "", errors.New("choose a reason for the down-vote")
}

// CheckVoteNote trims a down-vote's optional note and checks its length.
func CheckVoteNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if n := utf8.RuneCountInString(note); n > MaxVoteNoteRunes {
		return "", fmt.Errorf("the note is %d characters long; the server takes at most %d", n, MaxVoteNoteRunes)
	}
	return note, nil
}
