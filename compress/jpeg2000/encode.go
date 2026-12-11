package jpeg2000

import (
	"context"
	"encoding/binary"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Encoding samples to a codestream, lossless: the other half of decode.go.
//
// The stages are the decoder's in reverse. The DC level shift (G.1.2) moves
// unsigned samples to the signed range the transform works in. For three
// components the reversible component transform (G.2.1) decorrelates them.
// The forward 5/3 transform (Annex F) splits each component into subbands,
// tier-1 (Annex D) codes each code-block of each subband, and tier-2 (Annex
// B) wraps the blocks in packets. Nothing is quantized and every bit plane
// is coded, so a decoder returns the samples that went in.
//
// The codestream is the simplest shape that is one: one tile, one quality
// layer, one precinct for each resolution, code-blocks of 64 by 64, packets
// in layer-resolution-component-position order. That is what every decoder
// reads, and what DICOM asks of transfer syntax 1.2.840.10008.1.2.4.90.

// The shape of what Encode writes.
const (
	// encodeLevels is how many times an image is decomposed when it is large
	// enough: five, giving six resolutions, which is OpenJPEG's default too.
	encodeLevels = 5
	// encodeBlockExponent is the code-block size as a power of two: 64.
	encodeBlockExponent = 6
	// encodeGuardBits is how many guard bits a band has before any is added
	// for coefficients that outgrow their nominal range (E.1).
	encodeGuardBits = 2
	// maxGuardBits is the most the three bits of Sqcd can say.
	maxGuardBits = 7
)

// EncodeOptions are the choices Encode leaves to its caller.
type EncodeOptions struct {
	// NoComponentTransform codes three components each on its own. The
	// reversible component transform takes them for red, green and blue,
	// which is what makes it worth doing; components that are something
	// else, luminance and chrominance already, are better left as they are.
	NoComponentTransform bool

	// HighThroughput codes every code-block with the HT block coder of
	// ITU-T T.814 (ISO/IEC 15444-15) in place of Part 1's: one cleanup pass
	// holding the whole block, several times faster to decode, and a
	// codestream that only a decoder of Part 15 reads. It is what DICOM
	// transfer syntaxes 1.2.840.10008.1.2.4.201 and .202 hold.
	HighThroughput bool

	// RPCL writes the packets in resolution-position-component-layer order,
	// each resolution in a tile-part of its own and the tile-parts' lengths
	// in a TLM marker: a reader takes a lower resolution of the image by
	// reading the first tile-parts, and finds where each starts without
	// reading those before. With HighThroughput it is what DICOM transfer
	// syntax 1.2.840.10008.1.2.4.202 asks for.
	RPCL bool

	// Part2 declares the codestream JPEG 2000 Part 2 (ISO/IEC 15444-2) in
	// Rsiz, as DICOM transfer syntax 1.2.840.10008.1.2.4.92 asks, and codes
	// it with Part 1's tools, which Part 2 includes. No multiple component
	// transformation of Part 2's Annex J is written: for one component there
	// is nothing to decorrelate, and for three the best it can write is Part
	// 1's RCT again, at the cost of the frame to every reader without Annex
	// J. The codestream is otherwise the one written without Part2. It
	// cannot be combined with HighThroughput.
	Part2 bool
}

// Encode writes an image as a lossless JPEG 2000 codestream.
//
// Every component has the image's size, and they share one depth, from 1 to
// 16 bits, and one signedness: that is every DICOM image. Three components
// are coded with the reversible component transform, which a DICOM data set
// records as Photometric Interpretation YBR_RCT (PS3.5 8.2.4). A sample
// outside what its depth holds is an error: it could not come back.
func Encode(img *Image) ([]byte, error) {
	return EncodeWithOptions(img, EncodeOptions{})
}

// EncodeWithOptions is Encode with the choices of EncodeOptions.
func EncodeWithOptions(img *Image, options EncodeOptions) ([]byte, error) {
	return EncodeWithOptionsContext(context.Background(), img, options)
}

// EncodeWithOptionsContext is EncodeWithOptions, stopped once ctx is done:
// it returns ctx's error, as errors.Is reports it, and no codestream. It
// looks before each code-block and every 64 lines of the wavelet transform.
func EncodeWithOptionsContext(ctx context.Context, img *Image, options EncodeOptions) ([]byte, error) {
	check := ctxcheck.New(ctx)
	if err := check.Now(); err != nil {
		return nil, err
	}
	if err := checkEncodable(img); err != nil {
		return nil, err
	}
	depth, signed := img.Depths[0], img.Signed[0]
	components := len(img.Components)
	if options.Part2 && options.HighThroughput {
		return nil, errorf("a Part 2 codestream with HT code-blocks is not written")
	}

	levels := 0
	for levels < encodeLevels && minInt(img.Width, img.Height)>>uint(levels+1) >= 1 {
		levels++
	}

	// The header's own description of the image, which is also what gives
	// the geometry: the encoder cuts the image up with the functions the
	// decoder will use to put it back.
	c := &Codestream{
		Width: uint32(img.Width), Height: uint32(img.Height),
		TileWidth: uint32(img.Width), TileHeight: uint32(img.Height),
		Coding: CodingStyle{
			Progression:    ProgressionLRCP,
			Layers:         1,
			MCT:            components == 3 && !options.NoComponentTransform,
			Levels:         levels,
			CodeBlockWidth: 1 << encodeBlockExponent,
			CodeBlockHt:    1 << encodeBlockExponent,
			Wavelet:        Wavelet53Reversible,
		},
	}
	if options.RPCL {
		// With one layer and one precinct for each resolution, the packets
		// come in the same order as LRCP's: resolution, then component.
		c.Coding.Progression = ProgressionRPCL
	}
	for range img.Components {
		c.Components = append(c.Components, Component{Signed: signed, Depth: depth, DX: 1, DY: 1})
	}
	codeBlock := EncodeBlock
	if options.HighThroughput {
		codeBlock = func(q []int32, w, h, _ int) (EncodedBlock, error) { return encodeHTBlock(q, w, h) }
	}

	planes := levelShifted(img)
	if c.Coding.MCT {
		forwardComponentTransform(planes)
	}

	// Tier-1 for every block of every component, before any header is
	// written: how many bit planes the blocks need decides the guard bits.
	type component struct {
		tc     TileComponent
		blocks [][][]EncodedBlock // by resolution, band, block
	}
	coded := make([]component, components)
	overflow := 0
	for comp := range planes {
		tc, err := c.TileComponentFor(0, comp)
		if err != nil {
			return nil, err
		}
		bands, err := forwardDWTFilter(check, tc, planes[comp], false)
		if err != nil {
			return nil, err
		}
		coded[comp].tc = tc
		coded[comp].blocks = make([][][]EncodedBlock, len(tc.Resolutions))
		for r, res := range tc.Resolutions {
			coded[comp].blocks[r] = make([][]EncodedBlock, len(res.Bands))
			for b, band := range res.Bands {
				grid := bands[r][band.Type]
				nominal := nominalMagnitudeBits(depth, band.Type)
				for _, block := range band.Blocks {
					if err := check.Now(); err != nil {
						return nil, err
					}
					encoded, err := codeBlock(blockCoefficients(grid, block), block.Width(), block.Height(), band.Type)
					if err != nil {
						return nil, err
					}
					coded[comp].blocks[r][b] = append(coded[comp].blocks[r][b], encoded)
					if over := encoded.BitPlanes - nominal; over > overflow {
						overflow = over
					}
				}
			}
		}
	}

	// A band holds its exponent plus the guard bits, less one, of bit planes
	// (E-2). The transforms can carry a coefficient past the nominal range,
	// and guard bits are what the standard provides for that.
	guard := encodeGuardBits + overflow
	if guard > maxGuardBits {
		return nil, errorf("the coefficients need %d guard bits, of the %d a codestream can declare",
			guard, maxGuardBits)
	}
	for r := 0; r <= levels; r++ {
		for _, band := range coded[0].tc.Resolutions[r].Bands {
			c.Quant.Exponents = append(c.Quant.Exponents, depth+bandGain(band.Type))
		}
	}
	c.Quant.Style, c.Quant.GuardBits = QuantNone, guard

	parts := make([][]byte, 1, levels+1)
	maxBits := 0
	for r := 0; r <= levels; r++ {
		if options.RPCL && r > 0 {
			parts = append(parts, nil)
		}
		for comp := range coded {
			res := coded[comp].tc.Resolutions[r]
			bands := make([][]packetBlock, len(res.Bands))
			for b, band := range res.Bands {
				magnitudeBits := depth + bandGain(band.Type) + guard - 1
				maxBits = max(maxBits, magnitudeBits)
				for _, encoded := range coded[comp].blocks[r][b] {
					bands[b] = append(bands[b], packetBlock{
						EncodedBlock:  encoded,
						zeroBitPlanes: zeroBitPlanes(encoded, magnitudeBits, options.HighThroughput),
					})
				}
			}
			parts[len(parts)-1] = append(parts[len(parts)-1], writePacket(res, bands)...)
		}
	}
	return writeCodestreamForm(c, parts, codestreamForm{ht: options.HighThroughput, maxBits: maxBits,
		part2: options.Part2}), nil
}

// zeroBitPlanes is what a packet header declares of a block in a band of
// magnitudeBits bit planes. For a Part 1 block it is the planes above those
// its largest magnitude needs. For an HT block it is S_blk, and the cleanup
// pass gives S_blk + 1 magnitude bits ending at plane magnitudeBits - 1 -
// S_blk (T.814 7.6): magnitudeBits less one puts it at plane 0, where
// encodeHTBlock codes it.
func zeroBitPlanes(encoded EncodedBlock, magnitudeBits int, ht bool) int {
	if ht && encoded.Passes > 0 {
		return magnitudeBits - 1
	}
	return magnitudeBits - encoded.BitPlanes
}

// checkEncodable refuses what Encode cannot write as it is.
func checkEncodable(img *Image) error {
	if img == nil {
		return errorf("no image")
	}
	if img.Width <= 0 || img.Height <= 0 {
		return errorf("an image of %dx%d samples", img.Width, img.Height)
	}
	if img.Width > 1<<16 || img.Height > 1<<16 || int64(img.Width)*int64(img.Height) > 1<<28 {
		return errorf("an image of %dx%d samples is larger than this encoder accepts", img.Width, img.Height)
	}
	n := len(img.Components)
	if n == 0 || n > 16384 || len(img.Depths) != n || len(img.Signed) != n {
		return errorf("an image of %d components, %d depths and %d signs", n, len(img.Depths), len(img.Signed))
	}
	depth, signed := img.Depths[0], img.Signed[0]
	if depth < 1 || depth > 16 {
		return errorf("components of %d bits; 1 to 16 are encoded", depth)
	}
	lo, hi := sampleRange(Component{Signed: signed, Depth: depth})
	for i, plane := range img.Components {
		if img.Depths[i] != depth || img.Signed[i] != signed {
			return errorf("component %d is %d bits and the first is %d: they are encoded alike or not at all",
				i, img.Depths[i], depth)
		}
		if len(plane) != img.Width*img.Height {
			return errorf("component %d holds %d samples for an image of %dx%d", i, len(plane), img.Width, img.Height)
		}
		for _, v := range plane {
			if v < lo || v > hi {
				return errorf("component %d holds %d, outside the %d to %d its %d bits hold", i, v, lo, hi, depth)
			}
		}
	}
	return nil
}

// levelShifted returns the components as the transform takes them: unsigned
// samples moved down by half their range, so that they are centered on zero
// as signed ones already are (G.1.2).
func levelShifted(img *Image) [][]float32 {
	shift := int32(0)
	if !img.Signed[0] {
		shift = 1 << uint(img.Depths[0]-1)
	}
	planes := make([][]float32, len(img.Components))
	for i, plane := range img.Components {
		planes[i] = make([]float32, len(plane))
		for k, v := range plane {
			planes[i][k] = float32(v - shift)
		}
	}
	return planes
}

// forwardComponentTransform is the reversible component transform (G.2.1):
// three components, taken as red, green and blue, become one of luminance
// and two of difference from green. It is integer and exact, and
// inverseComponentTransform in decode.go undoes it.
func forwardComponentTransform(planes [][]float32) {
	for i := range planes[0] {
		r, g, b := int32(planes[0][i]), int32(planes[1][i]), int32(planes[2][i])
		planes[0][i] = float32(floorDiv4Int(r + 2*g + b))
		planes[1][i] = float32(b - g)
		planes[2][i] = float32(r - g)
	}
}

// bandGain is how many bits a band's coefficients gain over the samples in
// the reversible transform (Table E.1): one for each direction it is
// high-pass in.
func bandGain(bandType int) int {
	switch bandType {
	case BandHL, BandLH:
		return 1
	case BandHH:
		return 2
	}
	return 0
}

// nominalMagnitudeBits is how many bit planes a band holds with the guard
// bits Encode starts from (E-2).
func nominalMagnitudeBits(depth, bandType int) int {
	return depth + bandGain(bandType) + encodeGuardBits - 1
}

// blockCoefficients takes one code-block's coefficients out of its band.
func blockCoefficients(grid *subbandGrid, block CodeBlock) []int32 {
	out := make([]int32, block.Width()*block.Height())
	i := 0
	for y := block.Y0; y < block.Y1; y++ {
		for x := block.X0; x < block.X1; x++ {
			out[i] = int32(grid.at(x, y))
			i++
		}
	}
	return out
}

// codestreamForm is what a codestream adds to the shape writeCodestreamForm
// gives it.
type codestreamForm struct {
	// ht says every code-block is coded with the HT block coder (T.814):
	// SIZ has bit 14 of Rsiz, a CAP marker declares Part 15, and COD the HT
	// code-block style. maxBits is the most magnitude bit planes any band
	// holds, the bound CAP declares.
	ht      bool
	maxBits int

	// part2 declares Part 2 in Rsiz (writePart2Rsiz).
	part2 bool
}

// writePart2Rsiz is the Rsiz of a codestream written for DICOM's Part 2
// transfer syntaxes, 1.2.840.10008.1.2.4.92 and .93 (PS3.5 A.4.4): bit 15,
// Part 2, with no extension listed below it (T.801 A.2).
//
// The codestream is a frame, its components the frame's samples, as for .90
// and .91: each frame stays a fragment of its own, which everything that
// reads a frame by itself relies on. DICOM also lets one Part 2 codestream
// hold a volume's frames as its components with a transform running across
// them; the decoder reads that, and the encoder does not write it.
//
// A frame has one component or three, and for neither does an array-based
// transform of Annex J help: one has nothing to decorrelate, and for three
// the best Annex J can write is Part 1's own RCT or ICT again, which Part 2
// includes and the encoder uses. Writing them as Annex J arrays instead
// would gain nothing and cost every reader without Annex J the frame:
// OpenJPEG 2.5.4 refuses SGcod's transformation type 2, and Apple's ImageIO
// (Kakadu) refuses a codestream whose Rsiz lists the transformations, while
// both decode this one. The data set then describes three components as
// .90 and .91 do: YBR_RCT or YBR_ICT (PS3.5 8.2.4).
const writePart2Rsiz = rsizPart2

// htBlockStyle is the code-block style of an HT block (T.814 Table A.5).
const htBlockStyle = 0x40

// writeCodestreamForm writes the markers of Annex A around one tile's
// packets, in as many tile-parts as parts holds, each part's packets after
// its own SOT. More than one tile-part are listed in a TLM marker (A.7.1),
// so that a reader can reach any of them without reading those before.
func writeCodestreamForm(c *Codestream, parts [][]byte, form codestreamForm) []byte {
	be := binary.BigEndian
	var out []byte
	marker := func(m uint16) { out = be.AppendUint16(out, m) }
	// A segment's length counts its own two bytes and not the marker's.
	segment := func(m uint16, body []byte) {
		marker(m)
		out = be.AppendUint16(out, uint16(len(body)+2))
		out = append(out, body...)
	}

	marker(markerSOC)

	// SIZ (A.5.1): the image and the one tile that covers it, both at the
	// origin of the reference grid, and each component's depth. Rsiz says
	// no capability beyond Part 1, or bit 14 for Part 15 (T.814 A.2).
	rsiz := uint16(0)
	if form.ht {
		rsiz = 0x4000
	}
	if form.part2 {
		rsiz = writePart2Rsiz
	}
	siz := be.AppendUint16(nil, rsiz)
	for _, v := range []uint32{c.Width, c.Height, 0, 0, c.TileWidth, c.TileHeight, 0, 0} {
		siz = be.AppendUint32(siz, v)
	}
	siz = be.AppendUint16(siz, uint16(len(c.Components)))
	for _, comp := range c.Components {
		ssiz := byte(comp.Depth - 1)
		if comp.Signed {
			ssiz |= 0x80
		}
		siz = append(siz, ssiz, 1, 1)
	}
	segment(markerSIZ, siz)

	// CAP (A.5.2, T.814 A.3): Part 15 in Pcap, and its Ccap15 (T.814 Table
	// A.4): every block HT, one HT set each, no region of interest, all
	// tile-components alike, irreversible if the filter is, and the
	// magnitude bound B as its parameter P, B less 8.
	if form.ht {
		ccap := uint16(min(19, max(0, form.maxBits-8)))
		if c.Coding.Wavelet == Wavelet97Irreversible {
			ccap |= 0x0020
		}
		capBody := be.AppendUint32(nil, 1<<(32-15))
		capBody = be.AppendUint16(capBody, ccap)
		segment(markerCAP, capBody)
	}

	// COD (A.6.1): no precincts, SOP or EPH; the progression, one layer,
	// the component transform; then the levels, the code-block size as its
	// exponent less two, the code-block style, and the filter.
	mct := byte(0)
	if c.Coding.MCT {
		mct = 1
	}
	blockStyle := byte(0)
	if form.ht {
		blockStyle = htBlockStyle
	}
	cod := []byte{0, byte(c.Coding.Progression)}
	cod = be.AppendUint16(cod, uint16(c.Coding.Layers))
	cod = append(cod, mct, byte(c.Coding.Levels),
		encodeBlockExponent-2, encodeBlockExponent-2, blockStyle, byte(c.Coding.Wavelet))
	segment(markerCOD, cod)

	// QCD (A.6.4): the style and the guard bits, then for each subband an
	// exponent in the top five bits of a byte when nothing is quantized, or
	// an exponent of five bits and a mantissa of eleven in two bytes when
	// each subband has its own step.
	qcd := []byte{byte(c.Quant.GuardBits<<5 | c.Quant.Style)}
	for i, exponent := range c.Quant.Exponents {
		if c.Quant.Style == QuantExpounded {
			qcd = be.AppendUint16(qcd, uint16(exponent<<11|c.Quant.Mantissas[i]))
			continue
		}
		qcd = append(qcd, byte(exponent<<3))
	}
	segment(markerQCD, qcd)

	// A tile-part runs from its SOT marker to the end of its data.
	const sotLength, sodLength = 12, 2
	partLength := func(data []byte) uint32 { return uint32(sotLength + sodLength + len(data)) }

	// TLM (A.7.1): index 0, no tile numbers since there is one tile, and
	// each tile-part's length in 32 bits.
	if len(parts) > 1 {
		tlm := []byte{0, 0x40}
		for _, data := range parts {
			tlm = be.AppendUint32(tlm, partLength(data))
		}
		segment(markerTLM, tlm)
	}

	// SOT (A.4.2): tile 0, the tile-part's length, its index and how many
	// there are.
	for i, data := range parts {
		sot := be.AppendUint16(nil, 0)
		sot = be.AppendUint32(sot, partLength(data))
		sot = append(sot, byte(i), byte(len(parts)))
		segment(markerSOT, sot)
		marker(markerSOD)
		out = append(out, data...)
	}

	marker(markerEOC)
	return out
}
