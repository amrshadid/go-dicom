package jpeg2000

import "fmt"

// Packed packet headers (T.800 A.7.4 and A.7.5). An encoder may take every
// packet header out of the tile-parts and put it in the main header, in PPM
// segments, or in the tile-part's own header, in PPT segments; the
// tile-part's data then holds the packet bodies alone. The headers are read
// as they would be in place, from their own stream: the bits of a header
// and its EPH marker come from there (A.8.2), and an SOP marker stays in
// the data before the body it introduces (A.8.1).
//
// "If the PPM marker segment is used, then PPT marker segments shall not be
// used, and vice versa" (A.7.4), so a codestream with both is refused.

// parsePPM appends a PPM segment's Nppm and Ippm fields to the main header's
// packed packet headers. Zppm numbers the segments in order (A.7.4); it is
// one byte, so a codestream of more than 256 counts on from 0 again.
func parsePPM(c *Codestream, segment []byte) error {
	if len(segment) < 1 {
		return fmt.Errorf("jpeg2000: PPM segment of %d bytes", len(segment))
	}
	if int(segment[0]) != c.ppmCount%256 {
		return fmt.Errorf("jpeg2000: PPM segment %d where %d was due", segment[0], c.ppmCount%256)
	}
	c.ppmCount++
	c.ppm = append(c.ppm, segment[1:]...)
	return nil
}

// appendPPT appends the packet headers of a tile-part's PPT segment, the
// count-th of its header, to those of the segments before it.
//
// Zppt numbers PPT segments in order "relative to all other PPT marker
// segments present in the current header" (A.7.5), which reads as counting
// from 0 in each tile-part header; OpenJPEG counts on across a tile's
// tile-parts instead, and refuses a number it has seen in the tile. Either
// count is taken, since the segments are read in the order they come.
func appendPPT(c *Codestream, tile int, ppt []byte, count int, segment []byte) ([]byte, error) {
	if len(segment) < 1 {
		return nil, fmt.Errorf("jpeg2000: PPT segment of %d bytes", len(segment))
	}
	if c.pptCounts == nil {
		c.pptCounts = map[int]int{}
	}
	inTile := c.pptCounts[tile]
	if z := int(segment[0]); z != count%256 && z != inTile%256 {
		return nil, fmt.Errorf("jpeg2000: PPT segment %d where %d was due", z, count%256)
	}
	c.pptCounts[tile] = inTile + 1
	c.pptSeen = true
	if ppt == nil {
		ppt = []byte{} // packed, even if this segment carries no header bytes
	}
	return append(ppt, segment[1:]...), nil
}

// nonNil is b, or an empty slice when b is nil: a tile whose packed headers
// come to no bytes is still packed, which a nil slice would not say.
func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

// distributePPM hands each tile-part, in the order they are in the
// codestream, its packet headers from the main header's PPM segments: Nppm,
// a 32-bit count of the bytes that follow, then that many bytes of headers
// (A.7.4). Every tile-part has its Nppm, zero when it has no packets.
func distributePPM(c *Codestream) error {
	if c.ppmCount == 0 {
		return nil
	}
	if c.pptSeen {
		return fmt.Errorf("jpeg2000: a codestream with both PPM and PPT segments (A.7.4)")
	}
	pos := 0
	for i := range c.TileParts {
		if len(c.ppm)-pos < 4 {
			return fmt.Errorf("jpeg2000: the PPM segments hold no packet headers for tile-part %d", i)
		}
		// Compared before it is converted: Nppm is 32 bits, and on a 32-bit
		// platform an int is too.
		n := uint64(be32(c.ppm[pos:]))
		pos += 4
		if n > uint64(len(c.ppm)-pos) {
			return fmt.Errorf("jpeg2000: PPM gives tile-part %d %d bytes of packet headers, %d remain",
				i, n, len(c.ppm)-pos)
		}
		c.TileParts[i].Headers = c.ppm[pos : pos+int(n) : pos+int(n)]
		pos += int(n)
	}
	return nil
}
