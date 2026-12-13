// Package jpeg2000 decodes JPEG 2000 Part 1 codestreams in pure Go, and
// encodes them: losslessly with Encode, and lossy with EncodeLossy. It also
// decodes High-Throughput JPEG 2000 (Part 15, ITU-T T.814), whose code-blocks
// are coded by the HT block coder, and encodes it with the HighThroughput
// option of either encoder; and it decodes the multiple component
// transformations of JPEG 2000 Part 2 (ISO/IEC 15444-2 Annex J), which DICOM's
// 1.2.840.10008.1.2.4.92 and .93 carry (mct.go), and declares Part 2 with the
// Part2 option of either encoder.
//
// DICOM carries JPEG 2000 in two transfer syntaxes, 1.2.840.10008.1.2.4.90
// (lossless) and .91 (lossy), and this library bundled no decoder for either:
// an instance in those syntaxes could be stored and sent but not displayed
// (#72). The alternative was CGO against OpenJPEG, which costs the library the
// property it advertises — no hidden native dependency — on every platform it
// builds for.
//
// What is implemented is the subset Part 1 files in medical imaging actually
// use, and anything outside it is refused by name rather than guessed at. A
// decoder that quietly mis-decodes is worse than none: the image looks
// plausible while the numbers are wrong, and in an RT Dose a wrong number is a
// wrong dose.
//
// # What a codestream may cost
//
// A codestream comes from a file or a peer nobody vouches for, and every size
// in it is the sender's word. The rule the decoder keeps is this: anything it
// allocates is in proportion to bytes the codestream actually holds, or to the
// image's dimensions, and those are first held to a stated limit and to the
// data that follows them.
//
//   - Lengths, counts and lists read from a segment (components, quantization
//     values, progression order changes, tile-parts) are checked against the
//     bytes that remain before anything is made from them.
//   - The image is at most 2^16 samples on a side and 2^28 samples in all,
//     counted over every component: 1 GiB of decoded planes. Within that, a
//     tile must hold at least as many bytes as it has precincts, since each
//     precinct has a packet of at least one byte in every layer (B.9,
//     B.10.3); a resolution without samples counts as one.
//   - What the packet headers describe costs what they hold. Code-blocks are
//     not listed but found by arithmetic; a block has state only once a
//     packet includes it; and the blocks a tag tree answers for together are
//     stepped over together, so the work of reading a header follows its bits
//     and not the number of blocks in its precinct. A tile that takes more
//     than 64 steps a byte (no real file takes 3) is refused.
//   - Nothing sized by the image (the planes, the coefficients of a tile) is
//     made until every tile's packets have been read.
//
// The second rule does not make a small codestream a small image. JPEG 2000
// can describe a large image in very few bytes, and honestly: opj_compress
// writes a black image of 16384 by 16384 samples in 938 bytes. Such a
// codestream decodes, at the cost of the image it describes: under 16 bytes a
// sample allocated in all, four of them the decoded planes and the rest the
// coefficients of a tile while it is rebuilt. A caller that knows the size it
// expects, as a DICOM reader knows Rows and Columns, can compare it with the
// header ParseCodestream returns before calling Decode. The data set's pixel
// path does (compress.FrameHeaderReader).
package jpeg2000

import (
	"encoding/binary"
	"fmt"
	"math/bits"
)

// Markers delimit the segments of a codestream (PS 15444-1 Annex A).
const (
	markerSOC = 0xFF4F // start of codestream
	markerCAP = 0xFF50 // extended capabilities (Part 1 A.5.2, Part 15 A.3)
	markerSIZ = 0xFF51 // image and tile size
	markerCOD = 0xFF52 // coding style default
	markerCOC = 0xFF53 // coding style component
	markerTLM = 0xFF55 // tile-part lengths
	markerPLM = 0xFF57 // packet length, main header
	markerPLT = 0xFF58 // packet length, tile-part header
	markerQCD = 0xFF5C // quantization default
	markerQCC = 0xFF5D // quantization component
	markerRGN = 0xFF5E // region of interest
	markerPOC = 0xFF5F // progression order change
	markerPPM = 0xFF60 // packed packet headers, main header
	markerPPT = 0xFF61 // packed packet headers, tile-part header
	markerCRG = 0xFF63 // component registration
	markerCPF = 0xFF59 // corresponding profile (Part 15 A.6)
	markerCOM = 0xFF64 // comment
	markerSOT = 0xFF90 // start of tile-part
	markerSOD = 0xFF93 // start of data
	markerEOC = 0xFFD9 // end of codestream
)

// Progression orders (Annex A.6.1, Table A.16): the order the packets of a
// tile are written in, named by its loops from the outermost in (B.12.1).
const (
	ProgressionLRCP = 0 // layer, resolution, component, position
	ProgressionRLCP = 1 // resolution, layer, component, position
	ProgressionRPCL = 2 // resolution, position, component, layer
	ProgressionPCRL = 3 // position, component, resolution, layer
	ProgressionCPRL = 4 // component, position, resolution, layer
)

// Wavelet transforms (Annex A.6.1, SPcod transformation).
const (
	Wavelet97Irreversible = 0
	Wavelet53Reversible   = 1
)

// Code-block style bits (Annex A.6.1, Table A.19). Each changes how tier-1
// reads a code-block (D.5 to D.7), and bypass and termination also change how
// a packet header gives the block's lengths (B.10.7.2). Any combination may
// be set.
const (
	BlockStyleBypass       = 0x01 // selective arithmetic coding bypass
	BlockStyleReset        = 0x02 // reset context probabilities after each pass
	BlockStyleTermAll      = 0x04 // termination on each coding pass
	BlockStyleVertical     = 0x08 // vertically causal context
	BlockStylePredictable  = 0x10 // predictable termination
	BlockStyleSegmentation = 0x20 // segmentation symbols
)

// Quantization styles (Annex A.6.4, Sqcd low five bits).
const (
	QuantNone      = 0 // no quantization: reversible, exponents only
	QuantDerived   = 1 // one value derived for every subband
	QuantExpounded = 2 // a value per subband
)

// Component describes one image component from the SIZ segment.
type Component struct {
	// Signed reports whether samples are two's complement.
	Signed bool
	// Depth is the bit depth, 1 to 38 in the standard and at most 16 here.
	Depth int
	// DX and DY are the sample separations on the reference grid, XRsiz
	// and YRsiz (A.5.1): a component with a separation of 2 has a sample at
	// every other point of the grid, so its plane is half the image's size
	// in that direction (B.2). 1 is no subsampling.
	DX, DY int
}

// CodingStyle is a COD segment, or a COC override for one component.
type CodingStyle struct {
	Progression    int
	Layers         int
	MCT            bool // multiple component transform: RCT with 5/3, ICT with 9/7
	Levels         int  // decomposition levels
	CodeBlockWidth int
	CodeBlockHt    int
	BlockStyle     byte // Annex A.6.1 SPcod code-block style: the BlockStyle bits
	Wavelet        int
	// UsePrecincts says the style declares its own precinct sizes, one per
	// resolution in Precincts. Without it every precinct is 2^15 on a side,
	// which in practice is one precinct per resolution (A.6.1).
	UsePrecincts bool
	Precincts    []PrecinctSize
	SOP, EPH     bool

	// part2MCT is the Part 2 half of SGcod's transformation byte (T.801
	// A.2.3): codMCTArray, codMCTWavelet or both, saying the tile uses the
	// multiple component transformations of Annex J. MCT is Part 1's.
	part2MCT byte
}

// PrecinctSize is one resolution's precinct size as powers of two (A.6.1,
// Table A.21): a precinct is 2^PPx samples wide and 2^PPy high on the
// resolution's grid.
type PrecinctSize struct {
	PPx, PPy int
}

// defaultPrecinct is the exponent of a precinct when the coding style
// declares none (A.6.1).
const defaultPrecinct = 15

// PrecinctFor returns the precinct size in force at a resolution.
func (s CodingStyle) PrecinctFor(resolution int) PrecinctSize {
	if !s.UsePrecincts || resolution < 0 || resolution >= len(s.Precincts) {
		return PrecinctSize{PPx: defaultPrecinct, PPy: defaultPrecinct}
	}
	return s.Precincts[resolution]
}

// Quantization is a QCD segment, or a QCC override for one component.
type Quantization struct {
	Style     int
	GuardBits int
	// Exponents and Mantissas are per subband, in the order the standard
	// writes them: LL, then HL, LH, HH for each resolution level.
	Exponents []int
	Mantissas []int
}

// TilePart is one tile-part's compressed data: everything between its SOD
// marker and the start of the next segment.
type TilePart struct {
	Tile  int
	Index int // TPsot, the part's place within the tile
	Data  []byte

	// Headers are the tile-part's packet headers when the codestream packs
	// them into PPM or PPT segments (A.7.4, A.7.5), and Data then holds the
	// packet bodies alone. Nil when the headers are in Data, as usual.
	Headers []byte
}

// Comment is a COM segment (ISO/IEC 15444-1 A.9.2) of a codestream, found
// where it lies so that a caller can take it out without decoding anything.
// Offsets are into the codestream the parse was given, or into the one inside
// its JP2 container when it had one.
type Comment struct {
	// Offset is where the segment begins, at the first byte of its marker.
	Offset int
	// Length is the segment's size in bytes, the marker and Lcom included.
	Length int
	// TilePart is the offset of the SOT marker of the tile-part whose header
	// holds the segment, or -1 for the main header. The tile-part's Psot is
	// the four bytes at TilePart+6.
	TilePart int
}

// Codestream is a parsed main header plus the tile-parts that follow it.
type Codestream struct {
	// Comments are the COM segments of the main header and of every
	// tile-part header, in file order.
	Comments []Comment
	// LengthIndex is set when the codestream has a TLM, PLM or PLT segment:
	// markers that index the lengths of tile-parts or packets, which a
	// change to a tile-part's length would leave wrong.
	LengthIndex bool
	// InJP2 is set when the codestream was inside a JP2 container; the
	// container's own boxes were not read.
	InJP2 bool
	// End is the offset just after the EOC marker, or the length of the
	// data when it has none. Bytes from End on are not part of the image.
	End int

	// The image on the reference grid (Annex A.5.1). Width and Height are the
	// image's own size, XOffset and YOffset its origin on the grid.
	Width, Height   uint32
	XOffset         uint32
	YOffset         uint32
	TileWidth       uint32
	TileHeight      uint32
	TileXOffset     uint32
	TileYOffset     uint32
	Components      []Component
	Coding          CodingStyle
	ComponentCoding map[int]CodingStyle
	Quant           Quantization
	ComponentQuant  map[int]Quantization

	// Per-tile overrides. A tile-part header may restate the coding style or
	// quantization for its own tile, for every component or for one, and the
	// corpus does: SC_rgb_gdcm_KY carries a COC per component per tile.
	TileCoding          map[int]CodingStyle
	TileComponentCoding map[TileComponentKey]CodingStyle
	TileQuant           map[int]Quantization
	TileComponentQuant  map[TileComponentKey]Quantization

	// ROIShift is the Maxshift value s of a component's region of interest,
	// from an RGN segment in the main header, and TileROIShift a tile's own
	// (A.6.3, Annex H). A component without one has no region of interest.
	ROIShift     map[int]int
	TileROIShift map[TileComponentKey]int

	// ProgressionChanges are the POC segment's volumes from the main header,
	// and TileProgressionChanges a tile's own from its tile-part headers
	// (A.6.6). Either replaces the coding style's single progression.
	ProgressionChanges     []ProgressionChange
	TileProgressionChanges map[int][]ProgressionChange

	// HTCapabilities is Ccap15, the CAP segment's word for Part 15 (T.814
	// Table A.2), and HasHTCapabilities says the segment declared Part 15. A
	// codestream with HT code-blocks must declare it; the word itself states
	// constraints on the codestream that a decoder may use and need not.
	HTCapabilities    uint16
	HasHTCapabilities bool

	TileParts []TilePart

	// rsiz is SIZ's capability word. With rsizPart2 set the codestream uses
	// JPEG 2000 Part 2, and part2 holds what that adds: the CBD segment and
	// the multiple component transformation segments (mct.go).
	rsiz  uint16
	part2 *part2State

	// ppm is the main header's packed packet headers, its PPM segments'
	// Nppm and Ippm fields end to end (A.7.4), and pptSeen says a tile-part
	// header held a PPT segment (ppm.go), pptCounts how many each tile's
	// tile-part headers have held.
	ppm       []byte
	ppmCount  int
	pptSeen   bool
	pptCounts map[int]int
}

// ProgressionChange is one entry of a POC segment (A.6.6, B.12.2): a volume
// of a tile's packets, written in its own progression order. It holds the
// resolutions from ResolutionStart up to but not including ResolutionEnd, the
// components likewise, and the layers below LayerEnd, less any packet a
// volume before it already holds.
type ProgressionChange struct {
	ResolutionStart, ResolutionEnd int
	ComponentStart, ComponentEnd   int
	LayerEnd                       int
	Progression                    int
}

// ProgressionChangesForTile returns the progression order changes in force
// for a tile: its own, then the main header's. None means the coding style's
// progression orders the whole tile.
func (c *Codestream) ProgressionChangesForTile(tile int) []ProgressionChange {
	if changes, ok := c.TileProgressionChanges[tile]; ok {
		return changes
	}
	return c.ProgressionChanges
}

// ROIShiftForTile returns the region-of-interest shift in force for a
// component of a tile: the tile's own RGN, then the main header's, then 0.
func (c *Codestream) ROIShiftForTile(tile, component int) int {
	if s, ok := c.TileROIShift[TileComponentKey{Tile: tile, Component: component}]; ok {
		return s
	}
	return c.ROIShift[component]
}

// TileComponentKey names one component of one tile, for the override maps.
type TileComponentKey struct {
	Tile      int
	Component int
}

// TilesAcross is how many columns the tile grid has (Annex B.3).
func (c *Codestream) TilesAcross() int {
	return ceilDiv(c.Width-c.TileXOffset, c.TileWidth)
}

// NumTiles is how many tiles the image is divided into.
func (c *Codestream) NumTiles() int {
	across := ceilDiv(c.Width-c.TileXOffset, c.TileWidth)
	down := ceilDiv(c.Height-c.TileYOffset, c.TileHeight)
	return across * down
}

// CodingForTile returns the coding style in force for a component of a tile,
// which is the component override, then the tile's, then the main header's.
func (c *Codestream) CodingForTile(tile, component int) CodingStyle {
	if style, ok := c.TileComponentCoding[TileComponentKey{Tile: tile, Component: component}]; ok {
		return style
	}
	if style, ok := c.TileCoding[tile]; ok {
		return style
	}
	return c.CodingFor(component)
}

// QuantForTile returns the quantization in force for a component of a tile.
func (c *Codestream) QuantForTile(tile, component int) Quantization {
	if q, ok := c.TileComponentQuant[TileComponentKey{Tile: tile, Component: component}]; ok {
		return q
	}
	if q, ok := c.TileQuant[tile]; ok {
		return q
	}
	return c.QuantFor(component)
}

// Part2 reports whether the codestream declares JPEG 2000 Part 2 in Rsiz
// (ISO/IEC 15444-2 A.2), as DICOM's 1.2.840.10008.1.2.4.92 and .93 carry.
func (c *Codestream) Part2() bool {
	return c.rsiz&rsizPart2 != 0
}

// HighThroughput reports whether any coding style of the codestream codes
// its blocks with the HT block coder of Part 15 (T.814), as HTJ2K is.
func (c *Codestream) HighThroughput() bool {
	return usesHT(c)
}

// Irreversible reports whether any coding style of the codestream, in the
// main header or a tile-part header, uses the 9-7 irreversible wavelet
// (Annex A.6.1), which cannot give the samples back exactly.
func (c *Codestream) Irreversible() bool {
	styles := []CodingStyle{c.Coding}
	for _, style := range c.ComponentCoding {
		styles = append(styles, style)
	}
	for _, style := range c.TileCoding {
		styles = append(styles, style)
	}
	for _, style := range c.TileComponentCoding {
		styles = append(styles, style)
	}
	for _, style := range styles {
		if style.Wavelet == Wavelet97Irreversible {
			return true
		}
	}
	return false
}

// BareCodestream is the codestream of data: data itself when it is one, and
// the contiguous codestream box when it is a JP2 file (Annex I), which a
// DICOM fragment does not carry (PS3.5 A.4.4).
func BareCodestream(data []byte) ([]byte, error) {
	box, err := codestreamFromJP2(data)
	if err != nil || box == nil {
		return data, err
	}
	return box, nil
}

// CodingFor returns the coding style in force for a component.
func (c *Codestream) CodingFor(component int) CodingStyle {
	if style, ok := c.ComponentCoding[component]; ok {
		return style
	}
	return c.Coding
}

// QuantFor returns the quantization in force for a component.
func (c *Codestream) QuantFor(component int) Quantization {
	if q, ok := c.ComponentQuant[component]; ok {
		return q
	}
	return c.Quant
}

func ceilDiv(a, b uint32) int {
	if b == 0 {
		return 0
	}
	// In 64 bits, since a+b-1 can pass 2^32.
	return int((uint64(a) + uint64(b) - 1) / uint64(b))
}

// ErrUnsupported reports a codestream feature this decoder does not implement.
// It names the feature: a caller seeing it can tell "this file needs something
// we do not have" from "this file is broken", and can register an external
// decoder for it.
type ErrUnsupported struct {
	Feature string
}

func (e *ErrUnsupported) Error() string {
	return "jpeg2000: unsupported: " + e.Feature
}

// ParseCodestream reads a JPEG 2000 codestream, or the codestream inside a JP2
// container, and returns its header parameters and tile-parts.
//
// Every length is treated as peer-controlled: it is checked against the bytes
// that remain before it is used, so a truncated or hostile file is an error
// rather than a panic or an allocation.
func ParseCodestream(data []byte) (*Codestream, error) {
	inJP2 := false
	if box, err := codestreamFromJP2(data); err != nil {
		return nil, err
	} else if box != nil {
		data = box
		inJP2 = true
	}

	if len(data) < 4 || be16(data) != markerSOC {
		return nil, fmt.Errorf("jpeg2000: not a codestream: it does not begin with SOC")
	}

	c := &Codestream{
		ComponentCoding:     map[int]CodingStyle{},
		ComponentQuant:      map[int]Quantization{},
		TileCoding:          map[int]CodingStyle{},
		TileComponentCoding: map[TileComponentKey]CodingStyle{},
		TileQuant:           map[int]Quantization{},
		TileComponentQuant:  map[TileComponentKey]Quantization{},
		ROIShift:            map[int]int{},
		TileROIShift:        map[TileComponentKey]int{},

		TileProgressionChanges: map[int][]ProgressionChange{},
		InJP2:                  inJP2,
	}
	pos := 2
	seenSIZ, seenCOD, seenQCD := false, false, false

	for pos+1 < len(data) {
		marker := be16(data[pos:])
		pos += 2

		switch marker {
		case markerEOC:
			c.End = pos
			return c, validate(c, seenSIZ, seenCOD, seenQCD)

		case markerSOD:
			return nil, fmt.Errorf("jpeg2000: SOD outside a tile-part at offset %d", pos-2)

		case markerSOT:
			next, err := parseTilePart(c, data, pos)
			if err != nil {
				return nil, err
			}
			pos = next
			continue
		}

		// Every other marker in the main header carries a length that counts
		// itself, so a zero or oversized one would leave the parser in place or
		// past the end.
		if pos+2 > len(data) {
			return nil, fmt.Errorf("jpeg2000: truncated segment length for marker %04X", marker)
		}
		length := int(be16(data[pos:]))
		if length < 2 || pos+length > len(data) {
			return nil, fmt.Errorf("jpeg2000: marker %04X declares %d bytes, %d remain",
				marker, length, len(data)-pos)
		}
		segment := data[pos+2 : pos+length]

		var err error
		switch marker {
		case markerSIZ:
			err = parseSIZ(c, segment)
			seenSIZ = true
		case markerCAP:
			err = parseCAP(c, segment)
		case markerCOD:
			c.Coding, err = parseCOD(segment)
			seenCOD = true
		case markerCOC:
			err = parseCOC(c, segment)
		case markerQCD:
			c.Quant, err = parseQuantization(segment, 0)
			seenQCD = true
		case markerQCC:
			err = parseQCC(c, segment)
		case markerCOM, markerTLM, markerPLM, markerPLT, markerCRG, markerCPF:
			switch marker {
			case markerCOM:
				c.Comments = append(c.Comments, Comment{Offset: pos - 2, Length: 2 + length, TilePart: -1})
			case markerTLM, markerPLM, markerPLT:
				c.LengthIndex = true
			}
			// Comments and length indexes say nothing about how to decode;
			// skipping them is what the standard expects of a reader that does
			// not use them. CPF names the Part 1 profile an HTJ2K codestream
			// can be transcoded back to, which decoding does not need either.
		case markerPPM:
			err = parsePPM(c, segment)
		case markerPPT:
			err = fmt.Errorf("jpeg2000: PPT in the main header")
		case markerCBD:
			err = parseCBD(c, segment)
		case markerMCT:
			err = parseMCT(c.part2Scope(-1), segment)
		case markerMCC:
			err = parseMCC(c.part2Scope(-1), segment)
		case markerMCO:
			err = parseMCO(c.part2Scope(-1), segment)
		case markerPOC:
			var changes []ProgressionChange
			if changes, err = parsePOC(c, segment); err == nil {
				c.ProgressionChanges = append(c.ProgressionChanges, changes...)
			}
		case markerRGN:
			var index, shift int
			if index, shift, err = parseRGN(c, segment); err == nil {
				c.ROIShift[index] = shift
			}
		default:
			err = fmt.Errorf("jpeg2000: unexpected marker %04X at offset %d", marker, pos-2)
		}
		if err != nil {
			return nil, err
		}
		pos += length
	}

	c.End = len(data)
	return c, validate(c, seenSIZ, seenCOD, seenQCD)
}

// codestreamFromJP2 returns the contiguous codestream inside a JP2 container,
// or nil when the data is a bare codestream. DICOM allows either.
func codestreamFromJP2(data []byte) ([]byte, error) {
	const jp2Signature = 0x6A502020 // "jP  "
	if len(data) < 12 || be32(data[4:]) != jp2Signature {
		return nil, nil
	}
	for pos := 0; pos+8 <= len(data); {
		length := int(be32(data[pos:]))
		boxType := be32(data[pos+4:])
		body := pos + 8
		if length == 1 {
			// I.4: the length is in the eight bytes after the type, XLBox, and
			// counts them. It is compared before it is converted, since a
			// 64-bit value does not fit an int everywhere this builds.
			if pos+16 > len(data) {
				return nil, fmt.Errorf("jpeg2000: JP2 box with a 64-bit length stops in its header")
			}
			xl := binary.BigEndian.Uint64(data[pos+8:])
			if xl < 16 || xl > uint64(len(data)-pos) {
				return nil, fmt.Errorf("jpeg2000: JP2 box declares %d bytes, %d remain", xl, len(data)-pos)
			}
			length, body = int(xl), pos+16
		}
		switch {
		case length == 0:
			length = len(data) - pos // to the end of the file
		case length < 8 || pos+length > len(data):
			return nil, fmt.Errorf("jpeg2000: JP2 box declares %d bytes, %d remain",
				length, len(data)-pos)
		}
		if boxType == 0x6A703263 { // "jp2c", the contiguous codestream
			return data[body : pos+length], nil
		}
		pos += length
	}
	return nil, fmt.Errorf("jpeg2000: JP2 container holds no codestream box")
}

// parseCAP reads a CAP segment (Part 1 A.5.2): Pcap, a bit for each part of
// ISO/IEC 15444 whose capabilities the codestream uses, the most significant
// bit being Part 1, and a 16-bit Ccap word for each bit set, in order.
//
// Part 15 is the only part this decoder has. A codestream that needs another
// part's capabilities is refused by name: decoding it as if they were not
// there would quietly produce the wrong samples.
func parseCAP(c *Codestream, s []byte) error {
	if len(s) < 4 {
		return fmt.Errorf("jpeg2000: CAP is %d bytes, want at least 4", len(s))
	}
	pcap := be32(s)
	if words := bits.OnesCount32(pcap); len(s) != 4+2*words {
		return fmt.Errorf("jpeg2000: CAP declares %d capability words in %d bytes", words, len(s))
	}
	const part15 = 1 << (32 - 15) // Pcap15, the 15th most significant bit (T.814 A.3.1)
	// Pcap2 says the codestream uses Part 2, whose extensions Rsiz lists
	// and the decoder holds to what it implements (checkPart2Extensions);
	// its Ccap2 word restates them and is not needed to decode.
	const part2 = 1 << (32 - 2)
	if other := pcap &^ (part15 | part2); other != 0 {
		return &ErrUnsupported{Feature: fmt.Sprintf("the capabilities of Part %d", bits.LeadingZeros32(other)+1)}
	}
	if pcap&part2 != 0 && c.rsiz&rsizPart2 == 0 {
		// Part 2's extensions are listed in Rsiz, which this codestream says
		// is Part 1's: what Ccap2 would add is not known here.
		return &ErrUnsupported{Feature: "the capabilities of Part 2 in a codestream whose Rsiz is Part 1's"}
	}
	if pcap&part15 != 0 {
		// The words come in the order of their bits, Part 2's first.
		at := 4
		if pcap&part2 != 0 {
			at += 2
		}
		c.HTCapabilities = uint16(be16(s[at:]))
		c.HasHTCapabilities = true
	}
	return nil
}

func parseSIZ(c *Codestream, s []byte) error {
	if len(s) < 36 {
		return fmt.Errorf("jpeg2000: SIZ is %d bytes, want at least 36", len(s))
	}
	// s[0:2] is Rsiz. Part 1 profiles say nothing a decoder needs, but bit
	// 15 says the codestream uses Part 2 and lists its extensions below bit
	// 14 (T.801 A.2), and those it uses change what the samples are.
	c.rsiz = uint16(be16(s))
	if c.rsiz&rsizPart2 != 0 {
		if err := checkPart2Extensions(c.rsiz); err != nil {
			return err
		}
	}
	c.Width = be32(s[2:])
	c.Height = be32(s[6:])
	c.XOffset = be32(s[10:])
	c.YOffset = be32(s[14:])
	c.TileWidth = be32(s[18:])
	c.TileHeight = be32(s[22:])
	c.TileXOffset = be32(s[26:])
	c.TileYOffset = be32(s[30:])
	count := int(be16(s[34:]))

	if c.Width <= c.XOffset || c.Height <= c.YOffset {
		return fmt.Errorf("jpeg2000: SIZ image is %dx%d with origin (%d,%d)",
			c.Width, c.Height, c.XOffset, c.YOffset)
	}
	if c.TileWidth == 0 || c.TileHeight == 0 {
		return fmt.Errorf("jpeg2000: SIZ declares a zero-sized tile")
	}
	// A.5.1: the tile grid starts at or before the image, and its first tile
	// reaches into it. Tile bounds are computed unsigned from these, so a grid
	// past the image would wrap.
	if c.TileXOffset > c.XOffset || c.TileYOffset > c.YOffset ||
		uint64(c.TileXOffset)+uint64(c.TileWidth) <= uint64(c.XOffset) ||
		uint64(c.TileYOffset)+uint64(c.TileHeight) <= uint64(c.YOffset) {
		return fmt.Errorf("jpeg2000: SIZ tile grid at (%d,%d) of %dx%d does not cover an image at (%d,%d)",
			c.TileXOffset, c.TileYOffset, c.TileWidth, c.TileHeight, c.XOffset, c.YOffset)
	}
	if err := checkImageSize(c); err != nil {
		return err
	}
	// A tile-part names its tile in 16 bits (A.4.2).
	if tiles := c.NumTiles(); tiles > maxTiles {
		return fmt.Errorf("jpeg2000: SIZ divides the image into %d tiles, more than %d",
			tiles, maxTiles)
	}
	if count == 0 || len(s) < 36+count*3 {
		return fmt.Errorf("jpeg2000: SIZ declares %d components, segment holds %d bytes",
			count, len(s))
	}

	c.Components = make([]Component, count)
	for i := 0; i < count; i++ {
		ssiz := s[36+i*3]
		comp := Component{
			Signed: ssiz&0x80 != 0,
			Depth:  int(ssiz&0x7F) + 1,
			DX:     int(s[37+i*3]),
			DY:     int(s[38+i*3]),
		}
		if comp.Depth > 16 {
			return &ErrUnsupported{Feature: fmt.Sprintf("%d-bit components", comp.Depth)}
		}
		if comp.DX == 0 || comp.DY == 0 {
			// A.5.1: XRsiz and YRsiz are 1 to 255; a separation of 0 would
			// divide every coordinate of the component by zero.
			return fmt.Errorf("jpeg2000: SIZ gives component %d a separation of %dx%d", i, comp.DX, comp.DY)
		}
		c.Components[i] = comp
	}
	// Again with the components, which the limit counts.
	return checkImageSize(c)
}

func parseCOD(s []byte) (CodingStyle, error) {
	if len(s) < 10 {
		return CodingStyle{}, fmt.Errorf("jpeg2000: COD is %d bytes, want at least 10", len(s))
	}
	scod := s[0]
	style := CodingStyle{
		UsePrecincts: scod&0x01 != 0,
		SOP:          scod&0x02 != 0,
		EPH:          scod&0x04 != 0,
		Progression:  int(s[1]),
		Layers:       int(be16(s[2:])),
	}
	// SGcod's transformation byte: 1 is Part 1's component transform, and
	// Part 2 adds a bit for array-based and one for wavelet-based multiple
	// component transformations (T.801 A.2.3), which cannot go with it.
	switch mct := s[4]; {
	case mct == 1:
		style.MCT = true
	case mct&^(codMCTArray|codMCTWavelet) == 0:
		style.part2MCT = mct
	default:
		return CodingStyle{}, &ErrUnsupported{
			Feature: fmt.Sprintf("multiple component transformation type %d", mct)}
	}
	if err := parseCodingParameters(&style, s[5:]); err != nil {
		return CodingStyle{}, err
	}
	if style.Layers == 0 {
		return CodingStyle{}, fmt.Errorf("jpeg2000: COD declares zero layers")
	}
	if style.Progression < ProgressionLRCP || style.Progression > ProgressionCPRL {
		return CodingStyle{}, &ErrUnsupported{
			Feature: fmt.Sprintf("progression order %d", style.Progression)}
	}
	return style, nil
}

func parseCOC(c *Codestream, s []byte) error {
	if len(c.Components) == 0 {
		return fmt.Errorf("jpeg2000: COC before SIZ")
	}
	index, rest, err := componentIndex(c, s)
	if err != nil {
		return err
	}
	if len(rest) < 6 {
		return fmt.Errorf("jpeg2000: COC is too short")
	}
	// A COC inherits everything in SGcod — progression, layers, MCT — from the
	// COD it overrides, and carries only the SPcoc parameters.
	style := c.Coding
	style.UsePrecincts = rest[0]&0x01 != 0
	if err := parseCodingParameters(&style, rest[1:]); err != nil {
		return err
	}
	c.ComponentCoding[index] = style
	return nil
}

// parseTileCOC records a coding style that applies to one component of one tile.
func parseTileCOC(c *Codestream, tile int, s []byte) error {
	index, rest, err := componentIndex(c, s)
	if err != nil {
		return err
	}
	if len(rest) < 6 {
		return fmt.Errorf("jpeg2000: COC in tile %d is too short", tile)
	}
	style := c.CodingFor(index)
	if tileStyle, ok := c.TileCoding[tile]; ok {
		style = tileStyle
	}
	style.UsePrecincts = rest[0]&0x01 != 0
	if err := parseCodingParameters(&style, rest[1:]); err != nil {
		return err
	}
	c.TileComponentCoding[TileComponentKey{Tile: tile, Component: index}] = style
	return nil
}

// parseRGN reads an RGN segment (A.6.3): the component it applies to, and the
// shift of its region of interest.
//
// Part 1 defines one method, Maxshift (Annex H, Srgn 0). The encoder scales
// the region's coefficients up by 2^s, past every coefficient of the
// background, and says nothing else about where the region is: the decoder
// finds it again by magnitude. Any other Srgn is Part 2's and is refused by
// name.
func parseRGN(c *Codestream, s []byte) (index, shift int, err error) {
	if len(c.Components) == 0 {
		return 0, 0, fmt.Errorf("jpeg2000: RGN before SIZ")
	}
	index, rest, err := componentIndex(c, s)
	if err != nil {
		return 0, 0, err
	}
	if index >= len(c.Components) {
		return 0, 0, fmt.Errorf("jpeg2000: RGN for component %d of %d", index, len(c.Components))
	}
	if len(rest) < 2 {
		return 0, 0, fmt.Errorf("jpeg2000: RGN is too short")
	}
	if rest[0] != 0 {
		return 0, 0, &ErrUnsupported{Feature: fmt.Sprintf("region of interest style %d", rest[0])}
	}
	return index, int(rest[1]), nil
}

// parsePOC reads a POC segment's volumes (A.6.6): for each, the first
// resolution and component, the layer, resolution and component it ends
// before, and its progression order. Components are named in one byte below
// 257 components and in two above, and an end of 0 in one byte means 256.
func parsePOC(c *Codestream, s []byte) ([]ProgressionChange, error) {
	if len(c.Components) == 0 {
		return nil, fmt.Errorf("jpeg2000: POC before SIZ")
	}
	wide := len(c.Components) >= 257
	size := 7
	if wide {
		size = 9
	}
	if len(s) == 0 || len(s)%size != 0 {
		return nil, fmt.Errorf("jpeg2000: POC of %d bytes is not a whole number of %d-byte entries", len(s), size)
	}
	changes := make([]ProgressionChange, 0, len(s)/size)
	for ; len(s) > 0; s = s[size:] {
		var change ProgressionChange
		change.ResolutionStart = int(s[0])
		rest := s[1:]
		if wide {
			change.ComponentStart, rest = be16(rest), rest[2:]
		} else {
			change.ComponentStart, rest = int(rest[0]), rest[1:]
		}
		change.LayerEnd, rest = be16(rest), rest[2:]
		change.ResolutionEnd, rest = int(rest[0]), rest[1:]
		if wide {
			change.ComponentEnd, rest = be16(rest), rest[2:]
		} else {
			change.ComponentEnd, rest = int(rest[0]), rest[1:]
			if change.ComponentEnd == 0 {
				change.ComponentEnd = 256
			}
		}
		change.Progression = int(rest[0])
		if change.Progression > ProgressionCPRL {
			return nil, &ErrUnsupported{Feature: fmt.Sprintf("progression order %d", change.Progression)}
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// parseTileQCC records quantization for one component of one tile.
func parseTileQCC(c *Codestream, tile int, s []byte) error {
	index, rest, err := componentIndex(c, s)
	if err != nil {
		return err
	}
	q, err := parseQuantization(rest, 0)
	if err != nil {
		return err
	}
	c.TileComponentQuant[TileComponentKey{Tile: tile, Component: index}] = q
	return nil
}

// parseCodingParameters reads SPcod/SPcoc: levels, code-block size, style,
// wavelet and, when style.UsePrecincts is set, the precinct sizes, which COD
// and COC share.
func parseCodingParameters(style *CodingStyle, s []byte) error {
	if len(s) < 5 {
		return fmt.Errorf("jpeg2000: coding parameters are %d bytes, want 5", len(s))
	}
	style.Levels = int(s[0])
	style.CodeBlockWidth = 1 << (int(s[1]&0x0F) + 2)
	style.CodeBlockHt = 1 << (int(s[2]&0x0F) + 2)
	style.BlockStyle = s[3]
	style.Wavelet = int(s[4])

	// A COC that inherits a COD's style also inherits its precincts unless it
	// says otherwise, and a COC without precincts says otherwise: its own flag
	// is the whole answer, so the inherited list is dropped first.
	style.Precincts = nil
	if style.UsePrecincts && style.Levels <= 32 {
		// Table A.21: one byte per resolution, lowest first, the width's
		// exponent in the low four bits and the height's in the high four.
		resolutions := style.Levels + 1
		if len(s) < 5+resolutions {
			return fmt.Errorf("jpeg2000: coding parameters declare precincts for %d resolutions and hold %d",
				resolutions, len(s)-5)
		}
		style.Precincts = make([]PrecinctSize, resolutions)
		for r := range style.Precincts {
			size := PrecinctSize{PPx: int(s[5+r] & 0x0F), PPy: int(s[5+r] >> 4)}
			// A.6.1: a size of 1 is allowed only at the lowest resolution. Above
			// it the precinct is halved on its way into the subbands (B.6), and
			// half of one sample is not a precinct.
			if r > 0 && (size.PPx == 0 || size.PPy == 0) {
				return fmt.Errorf("jpeg2000: a precinct of 2^%d by 2^%d at resolution %d",
					size.PPx, size.PPy, r)
			}
			style.Precincts[r] = size
		}
	}

	switch {
	case style.Levels > 32:
		return fmt.Errorf("jpeg2000: %d decomposition levels", style.Levels)
	case style.CodeBlockWidth*style.CodeBlockHt > 4096:
		return fmt.Errorf("jpeg2000: code-block %dx%d exceeds 4096 samples",
			style.CodeBlockWidth, style.CodeBlockHt)
	case style.BlockStyle&blockStyleHTMixed != 0:
		// The six low bits are Part 1's and bit 6 is Part 15's High-Throughput
		// block coder. Bit 7 alone is reserved; with bit 6 it lets HT and Part
		// 1 code-blocks mix within a tile-component, told apart only by trying
		// to decode a block as one and falling back to the other (T.814 A.4).
		// No codestream to check that against exists here, and OpenJPEG does
		// not decode it either.
		return &ErrUnsupported{
			Feature: fmt.Sprintf("code-block style 0x%02X", style.BlockStyle)}
	case style.BlockStyle&BlockStyleHT != 0 && style.BlockStyle&^(BlockStyleHT|BlockStyleVertical) != 0:
		// T.814 Table A.3: beside bit 6, only the vertically causal bit has a
		// meaning, and the rest are reserved.
		return &ErrUnsupported{
			Feature: fmt.Sprintf("code-block style 0x%02X", style.BlockStyle)}
	case style.Wavelet != Wavelet53Reversible && style.Wavelet != Wavelet97Irreversible:
		return &ErrUnsupported{Feature: fmt.Sprintf("wavelet transform %d", style.Wavelet)}
	}
	return nil
}

func parseQCC(c *Codestream, s []byte) error {
	if len(c.Components) == 0 {
		return fmt.Errorf("jpeg2000: QCC before SIZ")
	}
	index, rest, err := componentIndex(c, s)
	if err != nil {
		return err
	}
	q, err := parseQuantization(rest, 0)
	if err != nil {
		return err
	}
	c.ComponentQuant[index] = q
	return nil
}

// parseQuantization reads a QCD or the tail of a QCC (Annex A.6.4).
func parseQuantization(s []byte, _ int) (Quantization, error) {
	if len(s) < 1 {
		return Quantization{}, fmt.Errorf("jpeg2000: quantization segment is empty")
	}
	q := Quantization{
		Style:     int(s[0] & 0x1F),
		GuardBits: int(s[0] >> 5),
	}
	values := s[1:]

	switch q.Style {
	case QuantNone:
		// One byte per subband: the exponent in the top five bits.
		for _, b := range values {
			q.Exponents = append(q.Exponents, int(b>>3))
			q.Mantissas = append(q.Mantissas, 0)
		}
	case QuantDerived, QuantExpounded:
		// Two bytes per subband: five bits of exponent, eleven of mantissa.
		for i := 0; i+1 < len(values); i += 2 {
			v := be16(values[i:])
			q.Exponents = append(q.Exponents, int(v>>11))
			q.Mantissas = append(q.Mantissas, int(v&0x07FF))
		}
	default:
		return Quantization{}, &ErrUnsupported{
			Feature: fmt.Sprintf("quantization style %d", q.Style)}
	}
	if len(q.Exponents) == 0 {
		return Quantization{}, fmt.Errorf("jpeg2000: quantization segment carries no values")
	}
	return q, nil
}

// componentIndex reads the component number that prefixes a COC or QCC, which
// is one byte when there are fewer than 257 components and two above that.
func componentIndex(c *Codestream, s []byte) (int, []byte, error) {
	if len(c.Components) < 257 {
		if len(s) < 1 {
			return 0, nil, fmt.Errorf("jpeg2000: component index is missing")
		}
		return int(s[0]), s[1:], nil
	}
	if len(s) < 2 {
		return 0, nil, fmt.Errorf("jpeg2000: component index is missing")
	}
	return int(be16(s)), s[2:], nil
}

// parseTilePart reads one SOT segment and the data after its SOD, returning the
// offset of the marker that follows.
func parseTilePart(c *Codestream, data []byte, pos int) (int, error) {
	if pos+10 > len(data) {
		return 0, fmt.Errorf("jpeg2000: truncated SOT segment")
	}
	sotLength := int(be16(data[pos:]))
	if sotLength != 10 {
		return 0, fmt.Errorf("jpeg2000: SOT is %d bytes, want 10", sotLength)
	}
	tile := int(be16(data[pos+2:]))
	psot := int(be32(data[pos+4:]))
	partIndex := int(data[pos+8])

	start := pos - 2 // where the SOT marker itself began
	end := len(data)
	if psot != 0 {
		// Psot counts from the SOT marker to the end of the tile-part. Zero
		// means "the rest of the codestream", which the standard allows for the
		// last tile-part. The smallest honest tile-part is the SOT segment (12
		// bytes with its marker) and an SOD marker; anything less would place
		// the end of the part before its own header, which a fuzzed Psot of 1
		// did.
		const smallestTilePart = 2 + 10 + 2
		if psot < smallestTilePart {
			return 0, fmt.Errorf("jpeg2000: tile-part %d declares %d bytes, too few to hold its header",
				tile, psot)
		}
		if start+psot > len(data) {
			return 0, fmt.Errorf("jpeg2000: tile-part %d declares %d bytes, %d remain",
				tile, psot, len(data)-start)
		}
		end = start + psot
	}

	// Between the SOT segment and SOD there may be tile-part header segments.
	cursor := pos + sotLength
	var ppt []byte // this tile-part's packed packet headers, from its PPT segments
	pptCount := 0
	for cursor+1 < end {
		marker := be16(data[cursor:])
		if marker == markerSOD {
			cursor += 2
			break
		}
		if cursor+4 > end {
			return 0, fmt.Errorf("jpeg2000: truncated tile-part header in tile %d", tile)
		}
		length := int(be16(data[cursor+2:]))
		if length < 2 || cursor+2+length > end {
			return 0, fmt.Errorf("jpeg2000: tile-part header segment %04X declares %d bytes",
				marker, length)
		}
		segment := data[cursor+4 : cursor+2+length]

		var err error
		switch marker {
		case markerCOD:
			// A tile-part may restate the coding style for its own tile, and
			// the tile's components inherit it.
			var style CodingStyle
			if style, err = parseCOD(segment); err == nil {
				c.TileCoding[tile] = style
			}
		case markerCOC:
			err = parseTileCOC(c, tile, segment)
		case markerQCD:
			var q Quantization
			if q, err = parseQuantization(segment, 0); err == nil {
				c.TileQuant[tile] = q
			}
		case markerQCC:
			err = parseTileQCC(c, tile, segment)
		case markerRGN:
			var index, shift int
			if index, shift, err = parseRGN(c, segment); err == nil {
				c.TileROIShift[TileComponentKey{Tile: tile, Component: index}] = shift
			}
		case markerPPT:
			ppt, err = appendPPT(c, tile, ppt, pptCount, segment)
			pptCount++
		case markerMCT, markerMCC, markerMCO:
			// A tile's own transform is stated in its first tile-part
			// header (T.801 A.3.7 to A.3.9).
			if partIndex != 0 {
				err = fmt.Errorf("jpeg2000: marker %04X in tile-part %d of tile %d", marker, partIndex, tile)
				break
			}
			scope := c.part2Scope(tile)
			switch marker {
			case markerMCT:
				err = parseMCT(scope, segment)
			case markerMCC:
				err = parseMCC(scope, segment)
			default:
				err = parseMCO(scope, segment)
			}
		case markerPOC:
			// A tile's progression may continue in its later tile-parts, each
			// adding volumes after those before it (A.6.6).
			var changes []ProgressionChange
			if changes, err = parsePOC(c, segment); err == nil {
				c.TileProgressionChanges[tile] = append(c.TileProgressionChanges[tile], changes...)
			}
		case markerCOM:
			// Nothing to decode.
			c.Comments = append(c.Comments, Comment{Offset: cursor, Length: 2 + length, TilePart: start})
		case markerPLT:
			// Nothing to decode.
			c.LengthIndex = true
		default:
			err = fmt.Errorf("jpeg2000: unexpected marker %04X in tile-part %d", marker, tile)
		}
		if err != nil {
			return 0, err
		}
		cursor += 2 + length
	}

	if tile >= maxTiles {
		return 0, fmt.Errorf("jpeg2000: tile index %d", tile)
	}
	// The header scan above stops at SOD or at the end of the part. If it ran
	// past the end, the part declared less than its own header occupies.
	if cursor > end {
		return 0, fmt.Errorf("jpeg2000: tile-part %d ends before its header does", tile)
	}
	c.TileParts = append(c.TileParts, TilePart{
		Tile:    tile,
		Index:   partIndex,
		Data:    data[cursor:end],
		Headers: ppt,
	})
	return end, nil
}

// maxTiles bounds the tile index a file may name, so a corrupt index cannot
// drive an allocation. 65535 is the standard's own limit.
const maxTiles = 65535

// validate checks that the header carried what a decoder needs.
func validate(c *Codestream, seenSIZ, seenCOD, seenQCD bool) error {
	switch {
	case !seenSIZ:
		return fmt.Errorf("jpeg2000: codestream has no SIZ segment")
	case !seenCOD:
		return fmt.Errorf("jpeg2000: codestream has no COD segment")
	case !seenQCD:
		return fmt.Errorf("jpeg2000: codestream has no QCD segment")
	case len(c.TileParts) == 0:
		return fmt.Errorf("jpeg2000: codestream has no tile-parts")
	}
	if usesHT(c) && !c.HasHTCapabilities {
		// T.814 A.3.1: an HTJ2K codestream declares Part 15 in a CAP segment.
		return fmt.Errorf("jpeg2000: HT code-blocks in a codestream whose CAP segment does not declare Part 15")
	}
	if c.Coding.MCT && len(c.Components) < 3 {
		return fmt.Errorf("jpeg2000: the multiple component transform needs three components, not %d",
			len(c.Components))
	}
	if err := distributePPM(c); err != nil {
		return err
	}
	return validatePart2(c)
}

// usesHT reports whether any coding style of the codestream, in the main
// header or a tile-part header, codes its blocks with the HT block coder.
func usesHT(c *Codestream) bool {
	if c.Coding.BlockStyle&BlockStyleHT != 0 {
		return true
	}
	for _, style := range c.ComponentCoding {
		if style.BlockStyle&BlockStyleHT != 0 {
			return true
		}
	}
	for _, style := range c.TileCoding {
		if style.BlockStyle&BlockStyleHT != 0 {
			return true
		}
	}
	for _, style := range c.TileComponentCoding {
		if style.BlockStyle&BlockStyleHT != 0 {
			return true
		}
	}
	return false
}

// errorf builds a package error with the package's prefix.
func errorf(format string, args ...any) error {
	return fmt.Errorf("jpeg2000: "+format, args...)
}

func be16(b []byte) int {
	return int(binary.BigEndian.Uint16(b))
}

func be32(b []byte) uint32 {
	return binary.BigEndian.Uint32(b)
}
