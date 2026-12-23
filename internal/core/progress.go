package core

import (
	"context"

	"github.com/Anastylosis/mediahash/videophash"
)

// PhashFrames is how many frames a phash samples.
const PhashFrames = videophash.FrameCount

// hashVideo gives the phash and the duration it was sampled by. onFrame may be
// nil.
func hashVideo(ctx context.Context, ffmpegPath, ffprobePath, videoPath string, workers int, onFrame func(done int)) (videophash.Result, error) {
	h := &videophash.Hasher{
		FFmpeg:  ffmpegPath,
		FFprobe: ffprobePath,
		Workers: workers,
	}
	if onFrame != nil {
		h.OnFrame = func(done, _ int) { onFrame(done) }
	}
	return h.File(ctx, videoPath)
}
