package h264

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/refpic"
	"github.com/amrshadid/go-dicom/internal/video"
)

// interSeeds are the streams in testdata that the inter fuzz targets start
// from: P and B slices of every partition size, CAVLC and CABAC, and the
// Extended profile's data partitions, SI and switching SP slices.
var interSeeds = []string{"inter-cavlc.264", "inter-cabac.264", "inter-mbaff.264", "inter-mbaff-cavlc.264",
	"inter-high10.264", "inter-high422.264", "inter-high422-cavlc.264", "inter-high444.264", "inter-lossless.264",
	"inter-separate.264", "mvc.264", "extended-dp.264", "extended-dpfield.264", "extended-si.264",
	"extended-sicip.264", "extended-spsw.264"}

// nalUnits splits an Annex B stream into its NAL units, without start
// codes.
func nalUnits(b []byte) [][]byte {
	var out [][]byte
	for {
		at := bytes.Index(b, []byte{0, 0, 1})
		if at < 0 {
			return out
		}
		b = b[at+3:]
		end := bytes.Index(b, []byte{0, 0, 1})
		if end < 0 {
			return append(out, b)
		}
		out = append(out, bytes.TrimRight(b[:end], "\x00"))
		b = b[end:]
	}
}

// escape adds the emulation prevention bytes an RBSP needs in a NAL unit
// (7.4.1).
func escape(rbsp []byte) []byte {
	var out []byte
	zeros := 0
	for _, c := range rbsp {
		if zeros >= 2 && c <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		out = append(out, c)
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// sliceWithData is the NAL unit of slice nal, its header kept and its slice
// data replaced by data.
func sliceWithData(nal []byte, sps *[video.AVCMaxSPS]*video.AVCSPS, pps *[video.AVCMaxPPS]*video.AVCPPS,
	data []byte) []byte {
	rbsp := video.Unescape(nal[1:])
	h, err := video.ParseAVCSlice(rbsp, int(nal[0]&31), int(nal[0]>>5&3), sps, pps)
	if err != nil {
		return nil
	}
	// The header's bits, then data's from the bit the slice data began at.
	out := make([]byte, (h.DataBit+7)/8, (h.DataBit+7)/8+len(data)+1)
	copy(out, rbsp[:len(out)])
	if k := h.DataBit % 8; k != 0 {
		out[len(out)-1] &= byte(0xFF << (8 - k))
		carry := byte(0)
		for i, c := range data {
			if i == 0 {
				out[len(out)-1] |= c >> k
			} else {
				out = append(out, carry|c>>k)
			}
			carry = c << (8 - k)
		}
		out = append(out, carry)
	} else {
		out = append(out, data...)
	}
	return append([]byte{nal[0]}, escape(out)...)
}

// FuzzInterSlice: the slice data of P and B slices, CAVLC and CABAC, never
// makes the decoder panic or give a frame whose planes are not the size it
// says, whatever its bits: mb_skip_run and mb_skip_flag, the P and B
// mb_type and sub_mb_type, ref_idx, mvd, the inter coded_block_pattern and
// residual, and the prediction they lead to. The headers are a real
// stream's; the data of one slice is the fuzzer's.
func FuzzInterSlice(f *testing.F) {
	streams := make([][][]byte, len(interSeeds))
	for i, name := range interSeeds {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		streams[i] = nalUnits(b)
		f.Add(uint8(i), uint8(3), []byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0})
		f.Add(uint8(i), uint8(5), bytes.Repeat([]byte{0xa5}, 64))
		f.Add(uint8(i), uint8(6), []byte{0x80})
	}
	f.Fuzz(func(t *testing.T, which, slice uint8, data []byte) {
		nals := streams[int(which)%len(streams)]
		var spss [video.AVCMaxSPS]*video.AVCSPS
		var ppss [video.AVCMaxPPS]*video.AVCPPS
		var slices []int
		for i, n := range nals {
			switch n[0] & 31 {
			case 7:
				if s, err := video.ParseAVCSPS(video.Unescape(n[1:])); err == nil {
					spss[s.ID] = s
				}
			case 8:
				if p, err := video.ParseAVCPPS(video.Unescape(n[1:]), &spss); err == nil {
					ppss[p.ID] = p
				}
			case 1:
				slices = append(slices, i)
			}
		}
		if len(slices) == 0 {
			t.Skip()
		}
		k := slices[int(slice)%len(slices)]
		var stream []byte
		for i, n := range nals {
			if i == k {
				if n = sliceWithData(n, &spss, &ppss, data); n == nil {
					return
				}
			}
			stream = append(append(stream, 0, 0, 0, 1), n...)
		}
		_ = decode(context.Background(), bytes.NewReader(stream), int64(len(stream)),
			options{maxSamples: fuzzMaxSamples}, func(fr *Frame) error {
				checkPlanes(t, fr)
				return nil
			})
	})
}

// checkPlanes fails t when a decoded frame's planes are smaller than its
// size and strides say.
func checkPlanes(t *testing.T, fr *Frame) {
	t.Helper()
	if fr.Inter != nil {
		return
	}
	if len(fr.Y) < (fr.Height-1)*fr.YStride+fr.Width {
		t.Fatalf("frame %d: a luma plane of %d for %dx%d", fr.Index, len(fr.Y), fr.Width, fr.Height)
	}
	cw, ch := (fr.Width+1)/2, (fr.Height+1)/2
	if fr.ChromaFormat == 1 && (len(fr.Cb) < (ch-1)*fr.CStride+cw || len(fr.Cr) < (ch-1)*fr.CStride+cw) {
		t.Fatalf("frame %d: chroma planes of %d and %d for %dx%d", fr.Index, len(fr.Cb), len(fr.Cr), cw, ch)
	}
}

// lumaReference is a luma sample of 8.4.2.2.1 as the standard writes it,
// one sample at a time: the integer sample at (xInt, yInt) of ref and the
// fraction (xFrac, yFrac) in quarter samples.
func lumaReference(ref *refpic.Plane[uint16], xInt, yInt, xFrac, yFrac int, hi int32) uint16 {
	at := func(x, y int) int32 {
		x = min(max(x, 0), ref.Width-1)
		y = min(max(y, 0), ref.Height-1)
		return int32(ref.Pix[y*ref.Stride+x])
	}
	tap := func(e, f, g, h, i, j int32) int32 { return e - 5*f + 20*g + 20*h - 5*i + j }
	clip := func(v int32) int32 { return min(max(v, 0), hi) }
	b1 := func(x, y int) int32 { // between (x, y) and (x+1, y)
		return tap(at(x-2, y), at(x-1, y), at(x, y), at(x+1, y), at(x+2, y), at(x+3, y))
	}
	h1 := func(x, y int) int32 { // between (x, y) and (x, y+1)
		return tap(at(x, y-2), at(x, y-1), at(x, y), at(x, y+1), at(x, y+2), at(x, y+3))
	}
	x, y := xInt, yInt
	G, H, M := at(x, y), at(x+1, y), at(x, y+1)
	b := clip((b1(x, y) + 16) >> 5)
	h := clip((h1(x, y) + 16) >> 5)
	s := clip((b1(x, y+1) + 16) >> 5)
	m := clip((h1(x+1, y) + 16) >> 5)
	j1 := tap(b1(x, y-2), b1(x, y-1), b1(x, y), b1(x, y+1), b1(x, y+2), b1(x, y+3))
	j := clip((j1 + 512) >> 10)
	avg := func(p, q int32) uint16 { return uint16((p + q + 1) >> 1) }
	switch [2]int{xFrac, yFrac} {
	case [2]int{0, 0}:
		return uint16(G)
	case [2]int{0, 1}:
		return avg(G, h)
	case [2]int{0, 2}:
		return uint16(h)
	case [2]int{0, 3}:
		return avg(M, h)
	case [2]int{1, 0}:
		return avg(G, b)
	case [2]int{1, 1}:
		return avg(b, h)
	case [2]int{1, 2}:
		return avg(h, j)
	case [2]int{1, 3}:
		return avg(h, s)
	case [2]int{2, 0}:
		return uint16(b)
	case [2]int{2, 1}:
		return avg(b, j)
	case [2]int{2, 2}:
		return uint16(j)
	case [2]int{2, 3}:
		return avg(j, s)
	case [2]int{3, 0}:
		return avg(H, b)
	case [2]int{3, 1}:
		return avg(b, m)
	case [2]int{3, 2}:
		return avg(j, m)
	}
	return avg(m, s)
}

// FuzzInterpolation: the luma and chroma prediction of every block size,
// at every position and fraction, inside the reference picture or far
// outside it, at bit depths 8 to 14, is what 8.4.2.2.1 and 8.4.2.2.2 give
// sample by sample.
func FuzzInterpolation(f *testing.F) {
	f.Add(uint8(20), uint8(12), int16(5), int16(-3), int16(13), int16(-7), uint8(0), int64(1))
	f.Add(uint8(3), uint8(40), int16(-40), int16(90), int16(-1), int16(2), uint8(5), int64(7))
	f.Add(uint8(33), uint8(1), int16(30), int16(0), int16(511), int16(-512), uint8(8), int64(3))
	f.Fuzz(func(t *testing.T, pw, ph uint8, x, y, mvx, mvy int16, size uint8, seed int64) {
		w8, h8 := 1+int(pw)%48, 1+int(ph)%48
		sizes := [][2]int{{16, 16}, {16, 8}, {8, 16}, {8, 8}, {8, 4}, {4, 8}, {4, 4}}
		bw, bh := sizes[int(size)%len(sizes)][0], sizes[int(size)%len(sizes)][1]
		bx, by := int(x)%80, int(y)%80
		mv := refpicMV{X: mvx % 1024, Y: mvy % 1024}
		plane := refpic.Plane[uint16]{Pix: make([]uint16, (w8+2)*h8), Width: w8, Height: h8, Stride: w8 + 2}
		bd := 8 + int(size>>4)%7
		hi := int32(1)<<bd - 1
		v := uint64(seed)
		for i := range plane.Pix {
			v = v*6364136223846793005 + 1442695040888963407
			plane.Pix[i] = uint16(v>>48) & uint16(hi)
		}
		var pb predBuf
		var got [256]uint16
		pb.lumaBlock(got[:], 16, &plane, bx, by, bw, bh, mv, hi)
		for j := 0; j < bh; j++ {
			for i := 0; i < bw; i++ {
				want := lumaReference(&plane, bx+i+int(mv.X>>2), by+j+int(mv.Y>>2), int(mv.X&3), int(mv.Y&3), hi)
				if got[j*16+i] != want {
					t.Fatalf("luma (%d, %d) of a %dx%d block at (%d, %d), vector %v: %d, want %d",
						i, j, bw, bh, bx, by, mv, got[j*16+i], want)
				}
			}
		}
		// Chroma of 4:2:0: an eighth-sample bilinear filter.
		cw, ch := bw/2, bh/2
		var gotC [64]uint16
		pb.chromaBlock(gotC[:], 8, &plane, bx/2, by/2, cw, ch, int(mv.X), int(mv.Y))
		at := func(x, y int) int32 {
			return int32(plane.Pix[min(max(y, 0), h8-1)*plane.Stride+min(max(x, 0), w8-1)])
		}
		xf, yf := int32(mv.X&7), int32(mv.Y&7)
		for j := 0; j < ch; j++ {
			for i := 0; i < cw; i++ {
				xi, yi := bx/2+i+int(mv.X>>3), by/2+j+int(mv.Y>>3)
				want := uint16(((8-xf)*(8-yf)*at(xi, yi) + xf*(8-yf)*at(xi+1, yi) +
					(8-xf)*yf*at(xi, yi+1) + xf*yf*at(xi+1, yi+1) + 32) >> 6)
				if gotC[j*8+i] != want {
					t.Fatalf("chroma (%d, %d) of a %dx%d block, vector %v: %d, want %d", i, j, cw, ch, mv, gotC[j*8+i], want)
				}
			}
		}
	})
}

// FuzzSP: the decoding of an inter macroblock of an SP slice (8.6.1), and
// of a switching SP slice (8.6.2) when the seed's bit 16 is set, never
// panics whatever its prediction, levels, QP and QS, and its
// forward transform is the matrix product Cf X Cf^T.
func FuzzSP(f *testing.F) {
	f.Add(uint8(28), uint8(30), int64(1), []byte{1, 0, 0xff, 3})
	f.Add(uint8(51), uint8(0), int64(9), bytes.Repeat([]byte{0x80}, 40))
	f.Add(uint8(0), uint8(51), int64(4), []byte{0x7f, 0x7f, 0x81})
	f.Fuzz(func(t *testing.T, qp, qs uint8, seed int64, levels []byte) {
		sps := &video.AVCSPS{PicWidthInMbs: 1, FrameHeightInMbs: 1, ChromaFormatIDC: 1, BitDepthLuma: 8, BitDepthChroma: 8}
		pic := &refpic.Picture[uint16]{Y: refpic.Plane[uint16]{Pix: make([]uint16, 256), Width: 16, Height: 16, Stride: 16},
			Cb: refpic.Plane[uint16]{Pix: make([]uint16, 64), Width: 8, Height: 8, Stride: 8},
			Cr: refpic.Plane[uint16]{Pix: make([]uint16, 64), Width: 8, Height: 8, Stride: 8}}
		pic.Data = &frameData{mbs: make([]mbInfo, 1)}
		h := &video.AVCSlice{SPS: sps, PPS: &video.AVCPPS{ChromaQPIndexOffset: int(int8(seed)) % 13,
			SecondChromaQPIndexOffset: int(int8(seed>>8)) % 13}}
		p := newPicture(pic, h, 0, 0)
		v := uint64(seed)
		for _, plane := range [][]uint16{p.y, p.cb, p.cr} {
			for i := range plane {
				v = v*6364136223846793005 + 1442695040888963407
				plane[i] = uint16(v >> 56)
			}
		}
		var s sliceDecoder
		s.p, s.h, s.qs, s.spSwitch = p, h, int(qs)%52, seed>>16&1 == 1
		m := &p.mbs[0]
		m.qp = int8(int(qp) % 52)
		for i, l := range levels {
			lev := int32(int8(l)) << (i % 16)
			switch i / 16 % 4 {
			case 0:
				s.coef[0][i%16][(i/64)%16] = lev
			case 1:
				s.coef[1+i%2][i/2%4][1+i%15] = lev
			default:
				s.dc[1+i%2][i%4] = lev
			}
		}
		want := naiveForward(p.y, 0, 16)
		if got := forward4(p.y, 0, 16); got != want {
			t.Fatalf("forward transform %v, want %v", got, want)
		}
		s.spReconstruct(0, m)
	})
}

// naiveForward is Cf X Cf^T of the 4x4 block at src[off:] by the matrix
// product.
func naiveForward(src []uint16, off, pitch int) [16]int32 {
	cf := [4][4]int32{{1, 1, 1, 1}, {2, 1, -1, -2}, {1, -1, -1, 1}, {1, -2, 2, -1}}
	var out [16]int32
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			var sum int32
			for k := 0; k < 4; k++ {
				for l := 0; l < 4; l++ {
					sum += cf[i][k] * int32(src[off+k*pitch+l]) * cf[j][l]
				}
			}
			out[4*i+j] = sum
		}
	}
	return out
}
