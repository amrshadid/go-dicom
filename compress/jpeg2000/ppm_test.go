package jpeg2000

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// Packed packet headers (ppm.go) are tested on codestreams rewritten into
// that form: every packet header of a codestream an encoder wrote in place is
// moved into PPM segments in the main header, or into PPT segments in its
// tile-part's header, the SOP markers and the bodies left in the data. The
// rewrite is exact, so the packed codestream must decode to the samples the
// original does, here and in OpenJPEG.

// rawTilePart is a tile-part as it lies in a codestream.
type rawTilePart struct {
	tile   int
	sot    []byte // the SOT segment, marker included
	header []byte // the tile-part header's segments after SOT, up to SOD
	data   []byte // after SOD, to the end of the part
}

// splitCodestream returns a codestream's main header, up to its first SOT,
// and its tile-parts, each of which must state its length in Psot.
func splitCodestream(t testing.TB, cs []byte) ([]byte, []rawTilePart) {
	t.Helper()
	pos := 2
	for binary.BigEndian.Uint16(cs[pos:]) != markerSOT {
		pos += 2 + int(binary.BigEndian.Uint16(cs[pos+2:]))
	}
	main := cs[:pos]
	var parts []rawTilePart
	for pos+2 <= len(cs) && binary.BigEndian.Uint16(cs[pos:]) == markerSOT {
		psot := int(binary.BigEndian.Uint32(cs[pos+6:]))
		if psot == 0 {
			t.Fatal("a tile-part of Psot 0")
		}
		part := rawTilePart{tile: int(binary.BigEndian.Uint16(cs[pos+4:])), sot: cs[pos : pos+12]}
		at := pos + 12
		for binary.BigEndian.Uint16(cs[at:]) != markerSOD {
			at += 2 + int(binary.BigEndian.Uint16(cs[at+2:]))
		}
		part.header = cs[pos+12 : at]
		part.data = cs[at+2 : pos+psot]
		parts = append(parts, part)
		pos += psot
	}
	return main, parts
}

// packHeaders rewrites cs with its packet headers in PPM segments (ppm) or
// PPT segments, each carrying at most chunk bytes of them, so that a
// tile-part's headers, and in PPM a header length too, are split across
// segments.
func packHeaders(t testing.TB, cs []byte, ppm bool, chunk int) []byte {
	t.Helper()
	c, err := ParseCodestream(cs)
	if err != nil {
		t.Fatal(err)
	}
	main, parts := splitCodestream(t, cs)
	if bytes.Contains(main, []byte{0xFF, byte(markerTLM & 0xFF)}) {
		t.Fatal("a TLM segment, whose lengths the rewrite would leave wrong")
	}

	// Each tile's packets, traced through its parts' data end to end, and
	// each one's header and body handed to the part its first byte is in.
	headers := make([][]byte, len(parts))
	bodies := make([][]byte, len(parts))
	for tile := 0; tile < c.NumTiles(); tile++ {
		var data []byte
		var owners, starts []int
		for i, p := range parts {
			if p.tile == tile {
				owners, starts = append(owners, i), append(starts, len(data))
				data = append(data, p.data...)
			}
		}
		if len(data) == 0 {
			continue
		}
		var spans []packetSpan
		if _, err := c.readTilePacketsTraced(context.Background(), tile, data, nil, func(s packetSpan) { spans = append(spans, s) }); err != nil {
			t.Fatal(err)
		}
		k, end := 0, 0
		for _, s := range spans {
			for k+1 < len(starts) && s.Start >= starts[k+1] {
				k++
			}
			if k+1 < len(starts) && s.End > starts[k+1] {
				t.Fatal("a packet split across tile-parts")
			}
			i := owners[k]
			headers[i] = append(nonNil(headers[i]), data[s.Header:s.HeaderEnd]...)
			bodies[i] = append(append(bodies[i], data[s.Start:s.Header]...), data[s.HeaderEnd:s.End]...)
			end = s.End
		}
		last := owners[len(owners)-1]
		bodies[last] = append(bodies[last], data[end:]...) // whatever follows the packets
	}

	// Zppt is numbered across a tile's tile-parts, which is how OpenJPEG
	// reads it; this package also takes a count from 0 in each part.
	zppt := map[int]int{}
	segments := func(marker uint16, stream []byte, z *int) []byte {
		var out []byte
		for first := true; len(stream) > 0 || first; first = false {
			n := min(chunk, len(stream))
			out = binary.BigEndian.AppendUint16(out, marker)
			out = binary.BigEndian.AppendUint16(out, uint16(n+3))
			out = append(append(out, byte(*z)), stream[:n]...)
			stream = stream[n:]
			*z++
		}
		return out
	}
	out := append([]byte(nil), main...)
	if ppm {
		var stream []byte
		for i := range parts {
			stream = binary.BigEndian.AppendUint32(stream, uint32(len(headers[i])))
			stream = append(stream, headers[i]...)
		}
		z := 0
		out = append(out, segments(markerPPM, stream, &z)...)
	}
	for i, p := range parts {
		header := p.header
		if !ppm && len(headers[i]) > 0 {
			z := zppt[p.tile]
			header = append(append([]byte(nil), header...), segments(markerPPT, headers[i], &z)...)
			zppt[p.tile] = z
		}
		sot := append([]byte(nil), p.sot...)
		binary.BigEndian.PutUint32(sot[6:], uint32(12+len(header)+2+len(bodies[i])))
		out = append(append(append(out, sot...), header...), 0xFF, 0x93)
		out = append(out, bodies[i]...)
	}
	return append(out, 0xFF, 0xD9)
}

// decodedSamples decodes a codestream to its planes.
func decodedSamples(t *testing.T, cs []byte) [][]int32 {
	t.Helper()
	return decodeStream(t, cs).Components
}

// samePackedPlanes fails the test where two decodes differ.
func samePackedPlanes(t *testing.T, label string, got, want [][]int32) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d components, want %d", label, len(got), len(want))
	}
	for c := range want {
		if len(got[c]) != len(want[c]) {
			t.Fatalf("%s: component %d has %d samples, want %d", label, c, len(got[c]), len(want[c]))
		}
		for i := range want[c] {
			if got[c][i] != want[c][i] {
				t.Fatalf("%s: component %d sample %d is %d, want %d", label, c, i, got[c][i], want[c][i])
			}
		}
	}
}

// ppmSource is a small image with something in every band.
func ppmSource(components, depth int) *Image {
	return testImage(71, 53, components, depth, false, func(c, x, y int) int32 {
		v := (math.Sin(float64(x)/6+float64(c))*math.Cos(float64(y)/9) + 1) / 2 * float64(int(1)<<depth-1)
		return int32(v) ^ int32((x*7+y*13+c)%5)
	})
}

// TestPackedHeadersOfOwnCodestreams proves codestreams this package writes,
// lossless and lossy in layers, decode to the same samples with their packet
// headers moved into PPM or PPT segments, split into segments that cut
// through headers and through PPM's lengths.
func TestPackedHeadersOfOwnCodestreams(t *testing.T) {
	gray, color := ppmSource(1, 12), ppmSource(3, 8)
	lossless, err := EncodeWithOptions(gray, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rgb, err := EncodeWithOptions(color, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	lossy, err := EncodeLossy(color, LossyOptions{Ratio: 8})
	if err != nil {
		t.Fatal(err)
	}
	for name, cs := range map[string][]byte{"12-bit gray": lossless, "8-bit color": rgb, "lossy color": lossy} {
		want := decodedSamples(t, cs)
		for _, ppm := range []bool{true, false} {
			for _, chunk := range []int{3, 41, 60000} {
				packed := packHeaders(t, cs, ppm, chunk)
				marker := []byte{0xFF, 0x61}
				if ppm {
					marker = []byte{0xFF, 0x60}
				}
				if !bytes.Contains(packed, marker) {
					t.Fatalf("%s: the rewrite has no packed headers", name)
				}
				samePackedPlanes(t, name, decodedSamples(t, packed), want)
			}
		}
	}
}

// TestPackedHeadersMatchOpenJPEG proves codestreams OpenJPEG writes, with
// SOP and EPH markers, tiles, tile-parts, layers, precincts and the bypass
// block style, decode to the same samples here and in OpenJPEG once their
// packet headers are in PPM or PPT segments, and to the same samples as
// before. OpenJPEG is an independent reader of packed headers, so it agreeing
// is what shows the rewrite, and not only this decoder, follows A.7.4 and
// A.7.5.
func TestPackedHeadersMatchOpenJPEG(t *testing.T) {
	requireOpenJPEG(t)
	cases := []struct {
		name string
		img  *Image
		args []string
	}{
		{"SOP and EPH", ppmSource(1, 8), []string{"-SOP", "-EPH"}},
		{"tiles and tile-parts", ppmSource(3, 8), []string{"-t", "32,24", "-n", "3", "-TP", "R", "-SOP", "-EPH"}},
		{"layers", ppmSource(1, 12), []string{"-r", "20,5,1", "-EPH"}},
		{"precincts in RPCL", ppmSource(3, 8), []string{"-p", "RPCL", "-c", "[32,32],[16,16]", "-b", "16,16", "-SOP"}},
		{"bypass and irreversible", ppmSource(1, 8), []string{"-M", "1", "-I", "-r", "10,3"}},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		cs := encodeWithOpenJPEG(t, dir, tc.img, tc.args)
		want := decodedSamples(t, cs)
		reference := decodeWithOpenJPEG(t, t.TempDir(), cs, len(tc.img.Components))
		for _, ppm := range []bool{true, false} {
			label := tc.name + " in PPT"
			if ppm {
				label = tc.name + " in PPM"
			}
			packed := packHeaders(t, cs, ppm, 97)
			samePackedPlanes(t, label+", decoded here", decodedSamples(t, packed), want)
			samePackedPlanes(t, label+", decoded by OpenJPEG", decodeWithOpenJPEG(t, t.TempDir(), packed, len(tc.img.Components)), reference)
		}
	}
}

// TestPackedHeadersRefusals proves malformed packed headers are refused:
// PPM and PPT together (A.7.4), PPM segments out of order, PPM lengths
// claiming more than there is, and PPM with no length for a tile-part.
func TestPackedHeadersRefusals(t *testing.T) {
	cs, err := EncodeWithOptions(ppmSource(1, 8), EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	packed := packHeaders(t, cs, true, 60000)
	main, parts := splitCodestream(t, packed)
	ppmAt := bytes.Index(main, []byte{0xFF, 0x60})

	rebuild := func(main []byte, extra []byte) []byte {
		out := append([]byte(nil), main...)
		for _, p := range parts {
			header := append(append([]byte(nil), p.header...), extra...)
			sot := append([]byte(nil), p.sot...)
			binary.BigEndian.PutUint32(sot[6:], uint32(12+len(header)+2+len(p.data)))
			out = append(append(append(append(out, sot...), header...), 0xFF, 0x93), p.data...)
		}
		return append(out, 0xFF, 0xD9)
	}
	outOfOrder := append([]byte(nil), main...)
	outOfOrder[ppmAt+4] = 1 // Zppm
	long := append([]byte(nil), main...)
	binary.BigEndian.PutUint32(long[ppmAt+5:], 1<<31) // Nppm
	short := append(append([]byte(nil), main[:ppmAt]...), 0xFF, 0x60, 0, 5, 0, 0, 0)

	for name, c := range map[string]struct {
		cs   []byte
		want string
	}{
		"PPM and PPT":   {rebuild(main, []byte{0xFF, 0x61, 0, 3, 0}), "both PPM and PPT"},
		"Zppm skipped":  {rebuild(outOfOrder, nil), "PPM segment 1"},
		"Nppm too long": {rebuild(long, nil), "bytes of packet headers"},
		"no Nppm":       {rebuild(short, nil), "no packet headers for tile-part"},
		"PPT in main":   {rebuild(append(append([]byte(nil), main...), 0xFF, 0x61, 0, 3, 0), nil), "PPT in the main header"},
	} {
		if _, err := ParseCodestream(c.cs); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
