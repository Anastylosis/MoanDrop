package core

import (
	"context"
	"os"
	"sync"
	"time"
)

const maxCached = 100_000

// FingerprintCache remembers fingerprints in memory, so that a long-running
// program decodes each video once. A nil one remembers nothing. Safe for
// concurrent use.
type FingerprintCache struct {
	mu   sync.Mutex
	seen map[string]cachedFingerprint
}

type cachedFingerprint struct {
	size  int64
	mtime time.Time
	fp    Fingerprint
}

// Wrap is fn, asked only for files that are new or have changed.
func (c *FingerprintCache) Wrap(fn func(context.Context, string) (Fingerprint, error)) func(context.Context, string) (Fingerprint, error) {
	if c == nil {
		return fn
	}
	return func(ctx context.Context, path string) (Fingerprint, error) {
		before, err := os.Stat(path)
		if err != nil {
			return fn(ctx, path)
		}
		c.mu.Lock()
		old, ok := c.seen[path]
		c.mu.Unlock()
		if ok && old.size == before.Size() && old.mtime.Equal(before.ModTime()) {
			// A copy can keep the size and time of the file it replaces; the
			// oshash costs two small reads.
			if now, err := FingerprintFile(ctx, "", "", path); err == nil && now.OSHash == old.fp.OSHash {
				return old.fp, nil
			}
		}
		fp, err := fn(ctx, path)
		if err != nil {
			return fp, err
		}
		// Still being written: what was read may be neither version.
		after, err := os.Stat(path)
		if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
			return fp, nil
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.seen == nil || len(c.seen) >= maxCached {
			c.seen = map[string]cachedFingerprint{}
		}
		c.seen[path] = cachedFingerprint{size: before.Size(), mtime: before.ModTime(), fp: fp}
		return fp, nil
	}
}
