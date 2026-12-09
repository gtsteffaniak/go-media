package media

import (
	"bytes"
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// countingLimiter records Acquire/Release calls and tracks slots in use.
type countingLimiter struct {
	inner    Limiter
	acquires atomic.Int64
	releases atomic.Int64
	inUse    atomic.Int64
	maxInUse atomic.Int64
	failWith error
}

func newCountingLimiter(slots int) *countingLimiter {
	return &countingLimiter{inner: NewLimiter(slots)}
}

func (c *countingLimiter) Acquire(ctx context.Context) error {
	if c.failWith != nil {
		return c.failWith
	}
	if err := c.inner.Acquire(ctx); err != nil {
		return err
	}
	c.acquires.Add(1)
	n := c.inUse.Add(1)
	for {
		m := c.maxInUse.Load()
		if n <= m || c.maxInUse.CompareAndSwap(m, n) {
			break
		}
	}
	return nil
}

func (c *countingLimiter) Release() {
	c.releases.Add(1)
	c.inUse.Add(-1)
	c.inner.Release()
}

func resetLimiters(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { injectedLimiters.Store(nil) })
	injectedLimiters.Store(nil)
}

func fixture(t *testing.T, name string) ([]byte, int64) {
	t.Helper()
	b, err := os.ReadFile("../../testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b, int64(len(b))
}

func TestDefaultLimiterHasEightSlots(t *testing.T) {
	resetLimiters(t)
	l := currentLimiter(limitProbe)
	if l != currentLimiter(limitDecode) {
		t.Fatal("probe and decode should share the built-in limiter")
	}
	ctx := context.Background()
	for i := 0; i < DefaultReadConcurrency; i++ {
		if err := l.Acquire(ctx); err != nil {
			t.Fatalf("slot %d: %v", i, err)
		}
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := l.Acquire(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("9th acquire: got %v, want deadline exceeded", err)
	}
	for i := 0; i < DefaultReadConcurrency; i++ {
		l.Release()
	}
}

func TestInjectedSharedLimiterIsUsed(t *testing.T) {
	resetLimiters(t)
	c := newCountingLimiter(2)
	SetLimiters(Limiters{Shared: c})
	b, size := fixture(t, "testsrc_96x64.mp4")
	if _, err := Probe(bytes.NewReader(b), size); err != nil {
		t.Fatal(err)
	}
	if _, err := Duration(bytes.NewReader(b), size); err != nil {
		t.Fatal(err)
	}
	if _, err := Thumbnail(bytes.NewReader(b), size, ThumbnailOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := c.acquires.Load(); got != 3 {
		t.Fatalf("acquires = %d, want 3", got)
	}
	if c.acquires.Load() != c.releases.Load() || c.inUse.Load() != 0 {
		t.Fatalf("unbalanced: acquires=%d releases=%d inUse=%d", c.acquires.Load(), c.releases.Load(), c.inUse.Load())
	}
}

func TestSeparateProbeAndDecodeLimiters(t *testing.T) {
	resetLimiters(t)
	probe := newCountingLimiter(1)
	decode := newCountingLimiter(1)
	SetLimiters(Limiters{Probe: probe, Decode: decode})
	b, size := fixture(t, "testsrc_96x64.mp4")
	if _, err := Probe(bytes.NewReader(b), size); err != nil {
		t.Fatal(err)
	}
	if _, err := ThumbnailSmall(bytes.NewReader(b), size, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := ThumbnailLarge(bytes.NewReader(b), size, 10); err != nil {
		t.Fatal(err)
	}
	if probe.acquires.Load() != 1 || decode.acquires.Load() != 2 {
		t.Fatalf("probe=%d decode=%d, want 1 and 2", probe.acquires.Load(), decode.acquires.Load())
	}
}

func TestSpecificLimiterOverridesShared(t *testing.T) {
	resetLimiters(t)
	shared := newCountingLimiter(1)
	decode := newCountingLimiter(1)
	SetLimiters(Limiters{Shared: shared, Decode: decode})
	b, size := fixture(t, "testsrc_96x64.mp4")
	if _, err := Probe(bytes.NewReader(b), size); err != nil {
		t.Fatal(err)
	}
	if _, err := Thumbnail(bytes.NewReader(b), size, ThumbnailOptions{}); err != nil {
		t.Fatal(err)
	}
	if shared.acquires.Load() != 1 || decode.acquires.Load() != 1 {
		t.Fatalf("shared=%d decode=%d, want 1 and 1", shared.acquires.Load(), decode.acquires.Load())
	}
}

func TestNilFieldsRestoreDefault(t *testing.T) {
	resetLimiters(t)
	SetLimiters(Limiters{Shared: UnlimitedLimiter{}})
	SetLimiters(Limiters{})
	if currentLimiter(limitProbe) != defaultLimiter || currentLimiter(limitDecode) != defaultLimiter {
		t.Fatal("zero Limiters should restore the built-in default")
	}
}

func TestContextCancellationWhileWaiting(t *testing.T) {
	resetLimiters(t)
	l := NewLimiter(1)
	SetLimiters(Limiters{Shared: l})
	if err := l.Acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	b, size := fixture(t, "testsrc_96x64.mp4")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 2)
	go func() {
		_, err := Probe(WithContext(ctx, bytes.NewReader(b)), size)
		done <- err
	}()
	go func() {
		_, err := Thumbnail(bytes.NewReader(b), size, ThumbnailOptions{Context: ctx})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("call returned %v while all slots were held", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cancelled wait did not return")
		}
	}
}

func TestReleaseOnErrorAndPanicPaths(t *testing.T) {
	resetLimiters(t)
	c := newCountingLimiter(1)
	SetLimiters(Limiters{Shared: c})

	if _, err := Probe(bytes.NewReader(nil), 0); err == nil {
		t.Fatal("expected error for empty input")
	}
	junk := bytes.Repeat([]byte{0xAB}, 4096)
	_, _ = Probe(bytes.NewReader(junk), int64(len(junk)))
	_, _ = Thumbnail(bytes.NewReader(junk), int64(len(junk)), ThumbnailOptions{})
	_, _ = Duration(bytes.NewReader(junk), int64(len(junk)))
	_, _ = KeyframeTimes(bytes.NewReader(junk), int64(len(junk)))

	// Readers that panic are recovered by these entry points; the slot must
	// still be released.
	_, _ = KeyframeTimes(panicReader{}, 100)
	_, _ = HEIFTransform(panicReader{}, 100)
	_, _ = Thumbnail(panicReader{}, 100, ThumbnailOptions{})

	if c.inUse.Load() != 0 || c.acquires.Load() != c.releases.Load() {
		t.Fatalf("slot leaked: acquires=%d releases=%d inUse=%d", c.acquires.Load(), c.releases.Load(), c.inUse.Load())
	}
	if c.acquires.Load() < 8 {
		t.Fatalf("expected every call to take a slot, got %d", c.acquires.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.Acquire(ctx); err != nil {
		t.Fatalf("slot not released: %v", err)
	}
	c.Release()
}

type panicReader struct{}

func (panicReader) ReadAt([]byte, int64) (int, error) { panic("boom") }

func TestAcquireFailureDoesNotRelease(t *testing.T) {
	resetLimiters(t)
	want := errors.New("limiter says no")
	c := &countingLimiter{inner: NewLimiter(1), failWith: want}
	SetLimiters(Limiters{Shared: c})
	b, size := fixture(t, "testsrc_96x64.mp4")
	if _, err := Probe(bytes.NewReader(b), size); !errors.Is(err, want) {
		t.Fatalf("Probe err = %v, want %v", err, want)
	}
	if _, err := Thumbnail(bytes.NewReader(b), size, ThumbnailOptions{}); !errors.Is(err, want) {
		t.Fatalf("Thumbnail err = %v, want %v", err, want)
	}
	if c.releases.Load() != 0 {
		t.Fatalf("released %d times without a successful acquire", c.releases.Load())
	}
}

func TestDefaultBoundsConcurrentReads(t *testing.T) {
	resetLimiters(t)
	// Delegate to the built-in default through a counter so the test observes
	// the default's slot count.
	c := &countingLimiter{inner: defaultLimiter}
	SetLimiters(Limiters{Shared: c})
	b, size := fixture(t, "testsrc_96x64.mp4")
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = Probe(bytes.NewReader(b), size)
			_, _ = Thumbnail(bytes.NewReader(b), size, ThumbnailOptions{})
		}()
	}
	wg.Wait()
	if m := c.maxInUse.Load(); m > DefaultReadConcurrency {
		t.Fatalf("max in use %d exceeds default %d", m, DefaultReadConcurrency)
	}
	if c.inUse.Load() != 0 {
		t.Fatalf("slots still held: %d", c.inUse.Load())
	}
}

func TestSetLimitersConcurrentWithReads(t *testing.T) {
	resetLimiters(t)
	b, size := fixture(t, "testsrc_96x64.mp4")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			SetLimiters(Limiters{Shared: NewLimiter(4)})
			SetLimiters(Limiters{})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_, _ = Probe(bytes.NewReader(b), size)
		}
	}()
	wg.Wait()
}

// Probe calls Duration and ListSubtitleTracks internally for non-MP4
// containers. Those internal calls must not take a second probe slot, or a
// one-slot limiter (or eight concurrent Probes on the default) deadlocks.
func TestProbeDoesNotReacquireProbeSlot(t *testing.T) {
	resetLimiters(t)
	SetLimiters(Limiters{Probe: NewLimiter(1)})
	for _, name := range []string{"silence.wav", "tone.mp3", "tone.flac", "mpeg4_asp_176x144.mkv", "blue.webm", "testsrc_96x64.mp4"} {
		b, size := fixture(t, name)
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = Probe(bytes.NewReader(b), size)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatalf("Probe(%s) blocked on a nested probe-slot acquire", name)
		}
	}
}
