package jpeg2000

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// A decode of a large codestream ran to its end after whoever asked for it had
// gone: a DICOMweb client that disconnects from a 16k by 16k frame left the
// server decoding it. DecodeContext looks at its context while it works.

// bigCodestream has opj_compress code an 8192 x 8192 16-bit image in one
// tile, with OpenJPEG's defaults (5/3 reversible, 6 resolutions); 2048 x 2048
// under the race detector, which makes every step ten times slower.
func bigCodestream(t *testing.T) []byte {
	t.Helper()
	if testing.Short() {
		t.Skip("codes a 128 MB image")
	}
	opj := outsidetools.OpenJPEG(t, "opj_compress")
	dir := t.TempDir()
	pgm := filepath.Join(dir, "big.pgm")
	side := 8192
	if raceEnabled {
		side = 2048
	}
	img := make([]byte, 0, 32+side*side*2)
	img = fmt.Appendf(img, "P5\n%d %d\n65535\n", side, side)
	seed := uint32(1)
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			seed = seed*1664525 + 1013904223
			v := uint16((x*3+y*5)%4096) + uint16(seed>>26)
			img = append(img, byte(v>>8), byte(v))
		}
	}
	if err := os.WriteFile(pgm, img, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "big.j2k")
	if b, err := exec.Command(opj, "-i", pgm, "-o", out).CombinedOutput(); err != nil {
		t.Fatalf("opj_compress: %v\n%s", err, b)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestDecodeContextStopsALargeFrame cancels the decode of a large
// codestream from opj_compress 50 ms after it starts, and then at points
// spread over the whole decode (packets, code-blocks, the inverse wavelet
// transform), and holds it to returning context.Canceled within 100 ms of
// each cancel, or a fiftieth of the whole decode on a slower machine (a
// second under the race detector, which slows every step tenfold), with no
// goroutine of the code-block workers left behind.
func TestDecodeContextStopsALargeFrame(t *testing.T) {
	data := bigCodestream(t)
	c, err := ParseCodestream(data)
	if err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	start := time.Now()
	if _, err := Decode(c); err != nil {
		t.Fatal(err)
	}
	whole := time.Since(start)
	// The bound follows the machine: a runner that decodes the frame five
	// times slower than a laptop also takes five times longer between two
	// checks of the context. A fiftieth of the whole decode, and never less
	// than 100 ms (on a laptop the slowest stop is about 20 ms of 3.4 s).
	bound := max(100*time.Millisecond, whole/50)
	if raceEnabled {
		bound = max(time.Second, bound)
	}
	for _, fraction := range []float64{0, 0.3, 0.6, 0.9} {
		after := 50*time.Millisecond + time.Duration(fraction*float64(whole))
		ctx, cancel := context.WithCancel(context.Background())
		canceled := make(chan time.Time, 1)
		timer := time.AfterFunc(after, func() {
			canceled <- time.Now()
			cancel()
		})
		img, err := DecodeContext(ctx, c)
		returned := time.Now()
		timer.Stop()
		cancel()
		if err == nil && len(canceled) == 0 {
			continue // finished before the cancel; a slower run decides this point
		}
		if !errors.Is(err, context.Canceled) || img != nil {
			t.Fatalf("canceled after %v: %v, %v; want context.Canceled and no image", after, img != nil, err)
		}
		if late := returned.Sub(<-canceled); late > bound {
			t.Errorf("canceled after %v of a %v decode, it returned %v later; the bound is %v", after, whole, late, bound)
		}
	}
	// The workers end with the decode: Decode waits for them.
	deadline := time.Now().Add(time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("%d goroutines after the decode, %d before", n, before)
	}
}

// TestDecodeContextMatchesDecode: under a context that is never done the
// decode is Decode's, and under one already done it is the context's error.
func TestDecodeContextMatchesDecode(t *testing.T) {
	img := &Image{Width: 70, Height: 45, Depths: []int{12}, Signed: []bool{false}}
	plane := make([]int32, 70*45)
	for i := range plane {
		plane[i] = int32(i*37) % 4096
	}
	img.Components = [][]int32{plane}
	stream, err := Encode(img)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseCodestream(stream)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Decode(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	withContext, err := DecodeContext(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	for i := range plain.Components[0] {
		if plain.Components[0][i] != withContext.Components[0][i] {
			t.Fatalf("sample %d: %d, and %d under a context", i, withContext.Components[0][i], plain.Components[0][i])
		}
	}
	cancel()
	if _, err := DecodeContext(ctx, c); !errors.Is(err, context.Canceled) {
		t.Errorf("under a canceled context: %v, want context.Canceled", err)
	}
}
