// Package ctxcheck is how the reader, the writer and the codecs notice that
// the context they were given is done, at a cost too small to measure.
//
// Looking at ctx.Err() for every element or every byte would cost a mutex
// each time. A Check looks once in Elements elements and once in Bytes bytes
// copied, which bounds how long a canceled call goes on (a megabyte copied
// is well under a millisecond) while costing an increment per element. A
// context that is never done, context.Background() for one, makes no Check
// at all: New returns nil, and every method of a nil Check returns nil, so
// the calls made without a context do exactly what they did before.
package ctxcheck

import (
	"context"
	"io"
)

// Elements is how many elements pass between two looks at the context.
const Elements = 256

// Bytes is how many value bytes are copied between two looks, and the size
// of the pieces a large value is copied in so that a look comes between
// them.
const Bytes = 1 << 20

// Check counts elements and bytes since the context was last looked at. It
// is for one call at a time.
type Check struct {
	ctx      context.Context
	elements int
	bytes    int64
	err      error
}

// New returns a Check of ctx, or nil when ctx can never be done.
func New(ctx context.Context) *Check {
	if ctx == nil || ctx.Done() == nil {
		return nil
	}
	return &Check{ctx: ctx}
}

// Err is the context's error once a look has found it done, and nil until
// then. It does not look.
func (c *Check) Err() error {
	if c == nil {
		return nil
	}
	return c.err
}

// Now looks at the context, whatever has been counted.
func (c *Check) Now() error {
	if c == nil {
		return nil
	}
	if c.err == nil {
		c.err = c.ctx.Err()
	}
	return c.err
}

// Element counts one element, and looks at the context every Elements.
func (c *Check) Element() error {
	if c == nil {
		return nil
	}
	if c.err != nil {
		return c.err
	}
	c.elements++
	if c.elements%Elements == 0 {
		return c.Now()
	}
	return nil
}

// Copied counts n bytes, and looks at the context each time another Bytes
// have passed.
func (c *Check) Copied(n int) error {
	if c == nil {
		return nil
	}
	if c.err != nil {
		return c.err
	}
	c.bytes += int64(n)
	if c.bytes >= Bytes {
		c.bytes = 0
		return c.Now()
	}
	return nil
}

// Poll is ctx's error when it is done, and nil otherwise or for a context
// that can never be done. Unlike a Check it keeps no state and is safe to
// call from several goroutines at once, so the codecs that decode on several
// goroutines call it at points they reach often enough on their own, such as
// a JPEG 2000 code-block.
func Poll(ctx context.Context) error {
	if ctx == nil || ctx.Done() == nil {
		return nil
	}
	return ctx.Err()
}

// ReadBytes is how much a Reader reads between looks at its context.
const ReadBytes = 64 << 10

// Reader is r under ctx: once ctx is done a read returns ctx's error. It
// looks every ReadBytes read, so a decompressor reading from it, which
// may expand a few bytes into a gigabyte, stops within 64 KiB of the cancel
// it is reading, not at the end of its stream. For a context that can never
// be done it is r itself.
func Reader(ctx context.Context, r io.Reader) io.Reader {
	check := New(ctx)
	if check == nil {
		return r
	}
	return &reader{r: r, check: check}
}

type reader struct {
	r     io.Reader
	check *Check
	read  int
}

func (r *reader) Read(p []byte) (int, error) {
	if err := r.check.Err(); err != nil {
		return 0, err
	}
	if r.read >= ReadBytes {
		r.read = 0
		if err := r.check.Now(); err != nil {
			return 0, err
		}
	}
	n, err := r.r.Read(p)
	r.read += n
	return n, err
}
