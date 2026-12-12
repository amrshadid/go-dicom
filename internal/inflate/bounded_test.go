package inflate

import (
	"bytes"
	"compress/flate"
	"io"
	"runtime"
	"testing"
)

// zeros is the raw DEFLATE stream of n zero bytes.
func zeros(t *testing.T, n int) []byte {
	t.Helper()
	var z bytes.Buffer
	w, _ := flate.NewWriter(&z, flate.BestCompression)
	chunk := make([]byte, 1<<20)
	for written := 0; written < n; written += len(chunk) {
		if _, err := w.Write(chunk[:min(len(chunk), n-written)]); err != nil {
			t.Fatal(err)
		}
	}
	_ = w.Close()
	return z.Bytes()
}

// TestMeasuredAndCapped: both give the data when it fits the limit, exactly
// at the limit too, and refuse one byte more; Measured refuses a bomb
// without holding it, and Capped holds no more than the limit.
func TestMeasuredAndCapped(t *testing.T) {
	data, stream := deflated(t, 300<<10)
	open := func(s []byte) func() (io.ReadCloser, error) {
		return func() (io.ReadCloser, error) { return flate.NewReader(bytes.NewReader(s)), nil }
	}
	for _, c := range []struct {
		limit    int64
		tooLarge bool
	}{{int64(len(data)), false}, {int64(len(data)) - 1, true}, {1 << 30, false}} {
		out, over, err := Measured(open(stream), c.limit)
		if err != nil || over != c.tooLarge || (!over && !bytes.Equal(out, data)) {
			t.Errorf("Measured limit %d: %d bytes, tooLarge %v, %v", c.limit, len(out), over, err)
		}
		out, over, err = Capped(flate.NewReader(bytes.NewReader(stream)), c.limit)
		if err != nil || over != c.tooLarge || (!over && !bytes.Equal(out, data)) {
			t.Errorf("Capped limit %d: %d bytes, tooLarge %v, %v", c.limit, len(out), over, err)
		}
	}

	bomb := zeros(t, 200<<20)
	measure := func(f func()) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		f()
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	if got := measure(func() {
		if _, over, _ := Measured(open(bomb), 100<<20); !over {
			t.Error("Measured took a 200 MiB stream under a 100 MiB limit")
		}
	}); got > 8<<20 {
		t.Errorf("Measured held %d MiB refusing it", got>>20)
	}
	if got := measure(func() {
		if _, over, _ := Capped(flate.NewReader(bytes.NewReader(bomb)), 100<<20); !over {
			t.Error("Capped took a 200 MiB stream under a 100 MiB limit")
		}
	}); got > 240<<20 {
		// Counted over the run: the buffers 64 KiB doubling to 64 MiB and
		// the last of 100 MiB, about 228 MiB, of which at most the last two
		// are held at once. Uncapped, it doubled on to 256 MiB.
		t.Errorf("Capped allocated %d MiB refusing it under a 100 MiB limit", got>>20)
	}
}
