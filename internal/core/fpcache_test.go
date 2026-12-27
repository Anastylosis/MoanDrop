package core

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFingerprintCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.mp4")
	when := time.Now().Add(-time.Hour)
	write := func(b byte, size int, at time.Time) {
		t.Helper()
		if err := os.WriteFile(path, bytes.Repeat([]byte{b}, size), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	calls, fail := 0, false
	var during func()
	var cache FingerprintCache
	get := cache.Wrap(func(ctx context.Context, p string) (Fingerprint, error) {
		calls++
		if fail {
			return Fingerprint{}, errors.New("unreadable")
		}
		fp, err := FingerprintFile(ctx, "", "", p)
		fp.DurationMs = int64(calls)
		if during != nil {
			during()
		}
		return fp, err
	})
	want := func(what string, n int) {
		t.Helper()
		fp, err := get(context.Background(), path)
		if (err != nil) != fail || calls != n {
			t.Errorf("%s: %d calls, want %d (%v)", what, calls, n, err)
		}
		if now, _ := FingerprintFile(context.Background(), "", "", path); !fail && during == nil && fp.OSHash != now.OSHash {
			t.Errorf("%s: the fingerprint of another file", what)
		}
	}
	const size = 200_000
	write('a', size, when)
	fail = true
	want("an error", 1)
	fail = false
	want("an error is not kept", 2)
	want("the same file", 2)
	write('b', size, when)
	want("other content, same size and time", 3)
	write('b', size, when.Add(time.Minute))
	want("another time", 4)
	write('b', size+8, when.Add(time.Minute))
	want("another size", 5)
	during = func() { write('c', size, when) }
	write('b', size, when)
	want("changed while it was read", 6)
	during = nil
	want("so it was not kept", 7)
	want("and now is", 7)

	var none *FingerprintCache
	if _, err := none.Wrap(func(context.Context, string) (Fingerprint, error) { calls++; return Fingerprint{}, nil })(context.Background(), path); err != nil || calls != 8 {
		t.Errorf("a nil cache: %d calls, %v", calls, err)
	}
}
