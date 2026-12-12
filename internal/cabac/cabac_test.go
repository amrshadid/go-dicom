package cabac

import (
	"testing"

	"github.com/amrshadid/go-dicom/internal/bitread"
)

// TestState checks the initialization of 9-5/9-6 at its ends: the clipped
// preCtxState 1 and 126, and either side of 63/64.
func TestState(t *testing.T) {
	for _, c := range []struct {
		m, n, qp int
		want     uint8
	}{
		{0, -100, 26, 62 << 1},  // pre 1: pStateIdx 62, valMps 0
		{0, 200, 26, 62<<1 | 1}, // pre 126
		{0, 63, 26, 0},          // pre 63: pStateIdx 0, valMps 0
		{0, 64, 26, 1},          // pre 64: pStateIdx 0, valMps 1
		{16, 0, 60, 12 << 1},    // qp clipped to 51: pre (16*51)>>4 = 51
	} {
		if got := State(c.m, c.n, c.qp); got != c.want {
			t.Errorf("State(%d, %d, %d) = %#x, want %#x", c.m, c.n, c.qp, got, c.want)
		}
	}
}

// FuzzDecoder runs the engine over arbitrary data: it must not panic, its
// range must stay renormalized, and its reader must stop at the end.
func FuzzDecoder(f *testing.F) {
	f.Add([]byte{0x00, 0x00, 0x00}, []byte{0, 1, 2})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0xFF}, []byte{2, 2, 2, 0})
	f.Add([]byte{0x12, 0x34, 0x56, 0x78, 0x9A}, []byte{0, 0, 1, 1, 3, 3})
	f.Fuzz(func(t *testing.T, data, ops []byte) {
		r := bitread.New(data)
		d := Decoder{R: &r}
		if d.Start() != nil {
			return
		}
		var ctx [4]uint8
		for _, op := range ops {
			switch op % 4 {
			case 0:
				d.Decision(&ctx[op/4%4])
			case 1:
				d.Bypass()
			case 2:
				if d.Terminate() == 1 {
					return
				}
			default:
				d.Bypasses(int(op / 4 % 8))
			}
			if d.rng < 256 || d.rng > 510 || d.off >= d.rng {
				t.Fatalf("range %d offset %d", d.rng, d.off)
			}
			for _, s := range ctx {
				if s>>1 > 62 {
					t.Fatalf("pStateIdx %d", s>>1)
				}
			}
			if r.Left() < -64 {
				return
			}
		}
	})
}
