// Package inflate holds the bound on how far a deflated stream may expand,
// which the file parser and compress share. See compress.MaxInflateRatio,
// MinInflateAllowance and InflateLimitFor for why it is shaped this way;
// they are these. It lives here so that the parser, which inflates a
// Deflated Explicit VR Little Endian data set (PS3.5 A.5), does not link
// the image codecs compress brings with it.
package inflate

import "io"

// MaxRatio is compress.MaxInflateRatio.
const MaxRatio int64 = 1000

// MinAllowance is compress.MinInflateAllowance.
const MinAllowance int64 = 8 << 20

// LimitFor is compress.InflateLimitFor: how many bytes a deflated stream of
// compressedSize bytes may produce, given an absolute ceiling. A
// non-positive compressedSize, unknown, gets the ceiling.
func LimitFor(compressedSize, absoluteMax int64) int64 {
	// Short-circuit before multiplying, so a large compressedSize cannot
	// overflow into a small or negative limit.
	if compressedSize <= 0 || compressedSize > absoluteMax/MaxRatio {
		return absoluteMax
	}

	limit := compressedSize * MaxRatio
	if limit < MinAllowance {
		limit = MinAllowance
	}
	if limit > absoluteMax {
		limit = absoluteMax
	}
	return limit
}

// Measured inflates the stream open returns, twice: once to count what it
// produces, keeping nothing, and once into a buffer of exactly that size.
// A stream that produces more than limit bytes gives tooLarge, having cost
// no memory, where reading it into a growing buffer held up to twice the
// limit before the refusal. open is called once for each pass and must
// return the stream from its start.
func Measured(open func() (io.ReadCloser, error), limit int64) (out []byte, tooLarge bool, err error) {
	counted, err := open()
	if err != nil {
		return nil, false, err
	}
	n, err := io.Copy(io.Discard, io.LimitReader(counted, limit+1))
	_ = counted.Close()
	if err != nil {
		return nil, false, err
	}
	if n > limit {
		return nil, true, nil
	}
	read, err := open()
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = read.Close() }()
	out = make([]byte, n)
	if _, err := io.ReadFull(read, out); err != nil {
		return nil, false, err
	}
	return out, false, nil
}

// Capped reads r into memory, at most limit bytes, for a stream that cannot
// be read twice (Measured). The buffer grows by doubling but never past
// limit+1, so a stream that runs past the limit is refused having held at
// most that much.
func Capped(r io.Reader, limit int64) (out []byte, tooLarge bool, err error) {
	size := int64(64 << 10)
	if size > limit+1 {
		size = limit + 1
	}
	buf := make([]byte, 0, size)
	for {
		if int64(len(buf)) == int64(cap(buf)) {
			if int64(cap(buf)) > limit {
				return nil, true, nil
			}
			grown := 2 * int64(cap(buf))
			if grown > limit+1 {
				grown = limit + 1
			}
			buf = append(make([]byte, 0, grown), buf...)
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			if int64(len(buf)) > limit {
				return nil, true, nil
			}
			return buf, false, nil
		}
		if err != nil {
			return nil, false, err
		}
	}
}
