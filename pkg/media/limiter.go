package media

import (
	"context"
	"io"
	"sync/atomic"
)

// DefaultReadConcurrency is the number of slots in the built-in limiter that
// bounds concurrent go-media reads (probes, duration, tags, subtitles,
// keyframe indexes, and thumbnail decodes) when no limiter is injected.
const DefaultReadConcurrency = 8

// Limiter bounds how many go-media reads run at the same time.
//
// Acquire blocks until a slot is free or ctx is done, and returns ctx.Err()
// when ctx is done first. A successful Acquire must be paired with exactly one
// Release, which frees the slot. A Limiter passed to SetLimiters should not
// call back into go-media, and it must be safe for concurrent use.
//
// The built-in limiter is not reentrant: go-media takes at most one slot per
// public call, but a custom Limiter shared with code that already holds a slot
// on the same goroutine can deadlock if it has no free slot left.
type Limiter interface {
	// Acquire reserves one slot, waiting until one is free or ctx is done.
	Acquire(ctx context.Context) error
	// Release frees a slot reserved by a successful Acquire.
	Release()
}

// Limiters selects the limiters go-media uses. A nil field means "fall back":
// Probe and Decode fall back to Shared, and Shared falls back to the built-in
// limiter with DefaultReadConcurrency slots. The zero Limiters restores the
// built-in default.
type Limiters struct {
	// Shared, when non-nil, replaces the built-in limiter for every limited
	// operation that has no more specific limiter.
	Shared Limiter
	// Probe, when non-nil, limits probe and metadata reads (Probe, Duration,
	// tags, artwork, lyrics, subtitles, keyframe indexes, HEIF transform, and
	// MPEG-TS elementary stream extraction) instead of Shared.
	Probe Limiter
	// Decode, when non-nil, limits thumbnail and keyframe decodes (Thumbnail,
	// ThumbnailSmall, ThumbnailLarge, ThumbnailRasterPNG, and
	// H264KeyframeYUV420) instead of Shared.
	Decode Limiter
}

// UnlimitedLimiter is a Limiter that never blocks. Inject it to turn the
// default read limit off.
type UnlimitedLimiter struct{}

// Acquire returns nil immediately.
func (UnlimitedLimiter) Acquire(context.Context) error { return nil }

// Release does nothing.
func (UnlimitedLimiter) Release() {}

// slotLimiter is the built-in counting semaphore.
type slotLimiter struct {
	slots chan struct{}
}

// NewLimiter returns a Limiter with n slots, like the built-in default.
// n <= 0 uses DefaultReadConcurrency. Consumers can create one and pass it to
// SetLimiters, or share it with their own code so both draw on one budget.
func NewLimiter(n int) Limiter {
	if n <= 0 {
		n = DefaultReadConcurrency
	}
	return &slotLimiter{slots: make(chan struct{}, n)}
}

func (l *slotLimiter) Acquire(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	// Prefer an already-cancelled context over a free slot.
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case l.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *slotLimiter) Release() {
	<-l.slots
}

// defaultLimiter is the built-in shared limiter, created once.
var defaultLimiter = NewLimiter(DefaultReadConcurrency)

// injectedLimiters holds the Limiters installed by SetLimiters. A nil pointer
// means nothing was injected.
var injectedLimiters atomic.Pointer[Limiters]

// SetLimiters installs consumer-provided limiters, replacing any earlier
// setting. Nil fields fall back as documented on Limiters; SetLimiters(Limiters{})
// restores the built-in default. It is safe for concurrent use: each operation
// reads the setting once, when it takes its slot, and releases the same limiter
// it acquired.
func SetLimiters(l Limiters) {
	injectedLimiters.Store(&l)
}

type limitKind int

const (
	limitProbe limitKind = iota
	limitDecode
)

func currentLimiter(kind limitKind) Limiter {
	if cfg := injectedLimiters.Load(); cfg != nil {
		if kind == limitDecode && cfg.Decode != nil {
			return cfg.Decode
		}
		if kind == limitProbe && cfg.Probe != nil {
			return cfg.Probe
		}
		if cfg.Shared != nil {
			return cfg.Shared
		}
	}
	return defaultLimiter
}

// contextReaderAt is implemented by readers that carry a context for limiter waits.
type contextReaderAt interface {
	readContext() context.Context
}

type contextReader struct {
	io.ReaderAt
	ctx context.Context
}

func (c contextReader) readContext() context.Context { return c.ctx }

// WithContext returns an io.ReaderAt that forwards reads to r and carries ctx.
// When it is passed to a limited go-media call (Probe, Duration, Thumbnail,
// and the others listed on Limiters), a wait for a limiter slot returns
// ctx.Err() once ctx is done. It does not interrupt work after the slot is
// taken. A nil ctx is treated as context.Background(). Passing the result of
// WithContext again replaces the earlier context.
func WithContext(ctx context.Context, r io.ReaderAt) io.ReaderAt {
	if ctx == nil {
		ctx = context.Background()
	}
	if c, ok := r.(contextReader); ok {
		c.ctx = ctx
		return c
	}
	return contextReader{ReaderAt: r, ctx: ctx}
}

func contextOf(ctx context.Context, r io.ReaderAt) context.Context {
	if ctx != nil {
		return ctx
	}
	if c, ok := r.(contextReaderAt); ok {
		if rc := c.readContext(); rc != nil {
			return rc
		}
	}
	return context.Background()
}

// acquireSlot takes one slot from the limiter for kind. On success it returns
// a release func that frees that slot exactly once. On failure release is nil.
func acquireSlot(kind limitKind, ctx context.Context, r io.ReaderAt) (release func(), err error) {
	l := currentLimiter(kind)
	if err := l.Acquire(contextOf(ctx, r)); err != nil {
		return nil, err
	}
	var released atomic.Bool
	return func() {
		if released.CompareAndSwap(false, true) {
			l.Release()
		}
	}, nil
}
