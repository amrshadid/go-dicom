package refpic

import (
	"errors"
	"testing"
)

func testPlane(w, h int) *Plane[uint8] {
	p := &Plane[uint8]{Pix: make([]uint8, (w+3)*h), Width: w, Height: h, Stride: w + 3}
	for i := range p.Pix {
		p.Pix[i] = uint8(i*7 + i/5)
	}
	return p
}

// FuzzBlock: Block gives, at every position and size, the samples at
// gives one at a time, however far outside the plane the block lies.
func FuzzBlock(f *testing.F) {
	f.Add(8, 6, -3, -2, 5, 4)
	f.Add(16, 16, 14, 15, 8, 8)
	f.Add(1, 1, -100, 100, 3, 3)
	f.Fuzz(func(t *testing.T, pw, ph, x, y, w, h int) {
		pw, ph = 1+abs(pw)%40, 1+abs(ph)%40
		w, h = 1+abs(w)%24, 1+abs(h)%24
		x, y = x%200, y%200
		p := testPlane(pw, ph)
		dst := make([]uint8, w*h)
		p.Block(dst, w, x, y, w, h)
		for j := range h {
			for i := range w {
				if got, want := dst[j*w+i], p.at(x+i, y+j); got != want {
					t.Fatalf("(%d, %d) of a %dx%d block at (%d, %d): %d, want %d", i, j, w, h, x, y, got, want)
				}
			}
		}
	})
}

func TestDPB(t *testing.T) {
	var d DPB[uint16]
	d.MaxSamples = 10 * (16*8 + 2*8*4)
	if err := d.Reset(Format{Width: 16, Height: 8, ChromaWidth: 8, ChromaHeight: 4}, 10); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("11 pictures within a bound of 10: %v", err)
	}
	if err := d.Reset(Format{Width: 16, Height: 8, ChromaWidth: 8, ChromaHeight: 4}, 3); err != nil {
		t.Fatal(err)
	}
	var pics []*Picture[uint16]
	for i, poc := range []int64{0, 8, 4} {
		p, err := d.New()
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Y.Pix) != 128 || len(p.Cb.Pix) != 32 {
			t.Fatalf("planes of %d and %d samples", len(p.Y.Pix), len(p.Cb.Pix))
		}
		p.POC, p.ID, p.Output, p.Marking = poc, i, true, ShortTerm
		if err := d.Store(p); err != nil {
			t.Fatal(err)
		}
		pics = append(pics, p)
	}
	if !d.Full() || d.Store(pics[0]) == nil {
		t.Fatal("a full buffer took a fourth picture")
	}
	if _, err := d.New(); err != nil {
		t.Fatalf("the picture being decoded: %v", err)
	}
	if _, err := d.New(); err == nil {
		t.Fatal("a fifth picture out of a buffer of three")
	}
	if d.Waiting() != 3 {
		t.Fatalf("%d waiting", d.Waiting())
	}
	for _, want := range []int64{0, 4, 8} {
		p := d.Bump()
		if p == nil || p.POC != want {
			t.Fatalf("bumped %v, want POC %d", p, want)
		}
		d.Release(p) // still a reference: kept
	}
	if d.Bump() != nil || len(d.Pics) != 3 {
		t.Fatalf("%d pictures after bumping all", len(d.Pics))
	}
	pics[1].Marking = Unused
	d.RemoveUnused()
	if len(d.Pics) != 2 {
		t.Fatalf("%d pictures kept", len(d.Pics))
	}
	d.MarkAllUnused()
	d.RemoveUnused()
	if len(d.Pics) != 0 || len(d.free) != 3 {
		t.Fatalf("%d pictures kept, %d free", len(d.Pics), len(d.free))
	}
	p, _ := d.New()
	if p.Ref() || p.Output || p.POC != 0 || len(p.Y.Pix) != 128 {
		t.Fatal("a reused picture keeps its old state")
	}
}

// TestDistScaleFactor: H.264 8-196 to 8-198 and H.265 8-180 to 8-182.
func TestDistScaleFactor(t *testing.T) {
	for _, c := range []struct{ tb, td, want int }{
		{1, 2, 128}, {2, 2, 256}, {1, 1, 256}, {-1, 2, -128}, {3, -2, -384},
		{200, 1, 1023}, {-200, 1, -1024}, {1, 300, 2},
	} {
		if got := DistScaleFactor(c.tb, c.td); got != c.want {
			t.Errorf("DistScaleFactor(%d, %d) = %d, want %d", c.tb, c.td, got, c.want)
		}
	}
}
