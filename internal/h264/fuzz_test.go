package h264

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/internal/bitread"
)

// fuzzMaxSamples keeps the frames a fuzzed parameter set declares small,
// so that the fuzzer spends its time in the slices and not in clearing
// buffers.
const fuzzMaxSamples = 256 * 256

// FuzzDecode: no stream makes the decoder panic, run past a frame buffer or
// give a frame whose planes are not the size it says.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"avc.264", "avc.ts", "avc.mp4"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "video", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
		f.Add(b[:len(b)/2])
	}
	for _, name := range interSeeds {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = decode(context.Background(), bytes.NewReader(b), int64(len(b)), options{maxSamples: fuzzMaxSamples},
			func(fr *Frame) error {
				checkPlanes(t, fr)
				return nil
			})
	})
}

// FuzzDecodeLayers: no stream makes the decoding of its views panic; a
// picture of a view other than the base comes with Err and no samples.
func FuzzDecodeLayers(f *testing.F) {
	for _, name := range interSeeds {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = decodeLayers(context.Background(), bytes.NewReader(b), int64(len(b)), []int{0, 1},
			options{maxSamples: fuzzMaxSamples}, func(fr *LayerFrame) error {
				if fr.Layer != 0 && (fr.Err == nil || fr.Y != nil) {
					t.Fatalf("view %d handed out: %+v", fr.Layer, fr.Err)
				}
				if fr.Err == nil {
					checkPlanes(t, &fr.Frame)
				}
				return nil
			})
	})
}

// fuzzBlocks are the kinds of residual block the entropy fuzzers read: the
// largest coefficient count, the first and last coefficient, and the
// ctxBlockCat (CABAC).
var fuzzBlocks = []struct{ maxNum, start, end, cat int }{
	{16, 0, 15, catLumaDC},
	{15, 0, 14, catLumaAC},
	{16, 0, 15, catLuma4x4},
	{4, 0, 3, catChromaDC},
	{15, 0, 14, catChromaAC},
	{8, 0, 7, catChromaDC}, // of 4:2:2
	{16, 0, 15, catCbDC},   // and the Cb and Cr blocks of 4:4:4
	{15, 0, 14, catCrAC},
	{16, 0, 15, catCb4x4},
	{64, 0, 63, catCr8x8},
	{64, 0, 63, catLuma8x8},
}

// FuzzCAVLC: residual_block_cavlc() never panics, never places a
// coefficient outside its block and never gives more coefficients than the
// block holds, whatever the bits and nC.
func FuzzCAVLC(f *testing.F) {
	f.Add([]byte{0x01, 0x00}, int8(0), uint8(2))
	f.Add([]byte{0xff, 0xff, 0xff, 0xff}, int8(-1), uint8(3))
	f.Add([]byte{0x00, 0x00, 0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}, int8(8), uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, nC int8, kind uint8) {
		k := fuzzBlocks[int(kind)%len(fuzzBlocks)]
		if k.maxNum == 64 {
			return // CAVLC codes 8x8 blocks as four 4x4
		}
		n := int(nC)
		if k.cat == catChromaDC {
			n = -k.maxNum / 4
		} else if n < 0 {
			n = -n
		}
		var pos [16]uint8
		for i := range pos {
			pos[i] = uint8(i)
		}
		r := bitread.New(b)
		for range 64 {
			var out [16]int32
			got, err := cavlcBlock(&r, n%17, out[:], pos[:], k.start, k.end, k.maxNum)
			if err != nil || r.Over() {
				return
			}
			if got < 0 || got > k.maxNum {
				t.Fatalf("TotalCoeff %d of a block of %d", got, k.maxNum)
			}
		}
	})
}

// FuzzCABAC: residual_block_cabac() never panics, never places a
// coefficient outside its block and never gives more coefficients than the
// block holds, whatever the bits, the slice QP and the field coding.
func FuzzCABAC(f *testing.F) {
	f.Add([]byte{0x00, 0x00, 0x01, 0x23, 0x45, 0x67}, uint8(26), uint8(2), false)
	f.Add([]byte{0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, uint8(51), uint8(5), true)
	f.Add([]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0}, uint8(0), uint8(3), false)
	f.Fuzz(func(t *testing.T, b []byte, qp, kind uint8, field bool) {
		k := fuzzBlocks[int(kind)%len(fuzzBlocks)]
		var s sliceDecoder
		r := bitread.New(b)
		s.c.R = &r
		s.field = field
		s.p = &picture{cblk: 4, comps: 1 + 2*int(kind>>3&1)} // with comps 3, 8x8 blocks have coded_block_flag
		if k.cat == catChromaDC {
			s.p.cblk = k.maxNum
		}
		s.c.initContexts(int(kind>>4)%3, int(kind>>6)%3, int(qp)%52) // an I, P or B table
		if s.c.start() != nil {
			return
		}
		var pos [64]uint8
		for i := range pos {
			pos[i] = uint8(i)
		}
		for range 64 {
			var out [64]int32
			got, err := s.cabacBlock(k.cat, int(qp)&3, out[:k.maxNum], pos[:k.maxNum], k.maxNum)
			if err != nil || r.Over() {
				return
			}
			if got < 0 || got > k.maxNum {
				t.Fatalf("%d coefficients of a block of %d", got, k.maxNum)
			}
		}
	})
}
