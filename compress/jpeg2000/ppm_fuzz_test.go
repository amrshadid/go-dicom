package jpeg2000

import (
	"context"
	"testing"
)

// FuzzPackedHeaders runs the parser, the packet reader and the decoder on
// mutations of codestreams whose packet headers are packed into PPM or PPT
// segments, with SOP and EPH markers among them: Zppm, Zppt, every Nppm and
// the headers themselves come from the fuzzer, and each can point past what
// is there or hand the packet reader a header stream and a body stream that
// disagree. Any error is fine; a panic, code-blocks claiming more bytes than
// the tile's data holds, or an image whose planes are not the size it
// claims, is not.
func FuzzPackedHeaders(f *testing.F) {
	gray, color := ppmSource(1, 8), ppmSource(3, 8)
	for _, img := range []*Image{gray, color} {
		for _, opts := range []EncodeOptions{{}, {NoComponentTransform: true}} {
			cs, err := EncodeWithOptions(img, opts)
			if err != nil {
				f.Fatal(err)
			}
			f.Add(packHeaders(f, cs, true, 50))
			f.Add(packHeaders(f, cs, false, 50))
		}
	}
	lossy, err := EncodeLossy(color, LossyOptions{Ratio: 10})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(packHeaders(f, lossy, true, 7))
	f.Add(packHeaders(f, lossy, false, 7))

	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := ParseCodestream(data)
		if err != nil {
			return
		}
		if uint64(c.Width-c.XOffset)*uint64(c.Height-c.YOffset)*uint64(len(c.Components)) > 1<<20 {
			return
		}
		data2, headers := c.tileData()
		for tile := range data2 {
			if tile >= 4 {
				break
			}
			td, err := c.readTilePackets(context.Background(), tile, data2[tile], headers[tile])
			if err != nil {
				continue
			}
			used := 0
			for _, block := range td.Blocks {
				used += len(block.Data)
			}
			if used > td.TileBytes {
				t.Fatalf("tile %d: code-blocks claim %d bytes of a %d byte tile", tile, used, td.TileBytes)
			}
		}
		img, err := Decode(c)
		if err != nil {
			return
		}
		for i, plane := range img.Components {
			if w, h := img.ComponentSize(i); len(plane) != w*h || w > img.Width || h > img.Height {
				t.Fatalf("component %d has %d samples for a %dx%d image", i, len(plane), img.Width, img.Height)
			}
		}
	})
}
