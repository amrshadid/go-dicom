package bitread

import "testing"

// naive reads the bits one at a time, zero past the end.
type naive struct {
	data []byte
	pos  int
}

func (n *naive) bit() uint32 {
	var v uint32
	if n.pos>>3 < len(n.data) {
		v = uint32(n.data[n.pos>>3]>>(7-n.pos&7)) & 1
	}
	n.pos++
	return v
}

func (n *naive) u(k int) uint32 {
	var v uint32
	for range k {
		v = v<<1 | n.bit()
	}
	return v
}

func (n *naive) ue() (uint32, bool) {
	zeros := 0
	for n.bit() == 0 {
		if zeros++; zeros > 31 {
			return 0, false
		}
	}
	return uint32(uint64(1)<<zeros-1) + n.u(zeros), true
}

func TestReader(t *testing.T) {
	r := New([]byte{0b10100110, 0b01000010, 0b10000000})
	// 1 -> 0; 010 -> 1; 011 -> 2; 00100 -> 3; 00101 -> 4; then 0000000
	for i, want := range []uint32{0, 1, 2, 3, 4} {
		if got := r.UE(); got != want {
			t.Fatalf("code %d: %d, want %d", i, got, want)
		}
	}
	if r.Over() || r.MoreRBSPData() {
		t.Errorf("at %d: over %v, more %v", r.Pos(), r.Over(), r.MoreRBSPData())
	}
	if r.U(8); !r.Over() {
		t.Error("not over after reading past the end")
	}
	r = New([]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if r.UE() != 0 || !r.Over() {
		t.Error("a code of 80 zero bits is not refused")
	}
	r = New([]byte{0x00, 0x00, 0x00, 0x01, 0xff, 0xff, 0xff, 0xff, 0x80})
	if got, want := r.UE(), uint32(1<<31-1+0xffffffff>>1); got != want || r.Over() {
		t.Errorf("a code of 31 zeros: %d, want %d", got, want)
	}
}

// FuzzReader: every read gives what reading the bits one at a time gives,
// from any position.
func FuzzReader(f *testing.F) {
	f.Add([]byte{0b10100110, 0b01000010, 0b10000000}, uint8(0), []byte{0, 1, 2, 3})
	f.Add([]byte{0, 0, 0, 1, 0xff, 0xff, 0xff, 0xff, 0x80, 0x12}, uint8(3), []byte{2, 2, 0, 1})
	f.Fuzz(func(t *testing.T, data []byte, start uint8, ops []byte) {
		r := New(data)
		r.Skip(int(start))
		n := naive{data: data, pos: int(start)}
		for i, op := range ops {
			switch op % 5 {
			case 0:
				k := int(op>>3) % 33
				if a, b := r.U(k), n.u(k); a != b {
					t.Fatalf("op %d: u(%d) %x, want %x", i, k, a, b)
				}
			case 1:
				if a, b := r.Bit(), n.bit(); a != b {
					t.Fatalf("op %d: bit", i)
				}
			case 2:
				a := r.UE()
				b, ok := n.ue()
				if !ok {
					if !r.Over() && n.pos <= len(data)*8 {
						t.Fatalf("op %d: a long code not refused", i)
					}
					return
				}
				if a != b {
					t.Fatalf("op %d: ue %d, want %d", i, a, b)
				}
			case 3:
				k := int(op>>3)%32 + 1
				if a, b := r.Peek(k), (&naive{data: data, pos: n.pos}).u(k); a != b {
					t.Fatalf("op %d: peek(%d)", i, k)
				}
			case 4:
				r.Align()
				n.pos = (n.pos + 7) &^ 7
			}
			if r.Pos() != n.pos {
				t.Fatalf("op %d: at %d, want %d", i, r.Pos(), n.pos)
			}
		}
	})
}
