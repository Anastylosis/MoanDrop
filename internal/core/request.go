package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Anastylosis/MoanSubs/client"
)

// FeatureRequests is the node feature behind RequestSubtitle.
const FeatureRequests = "requests"

// Wording for asking for a subtitle nobody has uploaded yet.
const (
	RequestLabel = "Ask for subtitles…"
	RequestHelp  = "Puts this video on the node's public list of wanted subtitles. " +
		"The title is shown to everyone and starts out as your file name, tidied up: " +
		"change it, or leave it empty. The video itself is never sent."
)

// CanRequest reports whether fp says enough about the video: the node wants
// its duration, which only ffmpeg provides.
func CanRequest(fp Fingerprint) bool { return fp.DurationMs > 0 }

// RequestSubtitle asks the node for a subtitle and returns the outcome line.
func RequestSubtitle(ctx context.Context, c *client.Client, fp Fingerprint, lang, title string) (string, error) {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return "", errors.New("enter a language, e.g. en")
	}
	req := client.SubtitleRequest{
		OSHash: fp.OSHash.String(), DurationMs: fp.DurationMs, Lang: lang, Title: strings.TrimSpace(title),
	}
	if fp.PHash != nil {
		req.PHash = fp.PHash.String()
	}
	res, err := c.RequestSubtitle(ctx, req)
	if err != nil {
		return "", err
	}
	switch {
	case res.Available:
		return fmt.Sprintf("a %s subtitle already exists, on release %d", res.Lang, res.ReleaseID), nil
	case res.People > 1:
		return fmt.Sprintf("asked for %s; %d people want it. Your account page shows when it arrives", res.Lang, res.People), nil
	}
	return fmt.Sprintf("asked for %s. Your account page shows when it arrives", res.Lang), nil
}
