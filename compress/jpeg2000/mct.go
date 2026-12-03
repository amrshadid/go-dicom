package jpeg2000

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
)

// The multiple component transformations of JPEG 2000 Part 2 (ISO/IEC
// 15444-2, ITU-T T.801), Annex J, and the marker segments that describe them
// (A.3.6 to A.3.9): CBD, MCT, MCC and MCO.
//
// DICOM carries Part 2 in two transfer syntaxes, 1.2.840.10008.1.2.4.92
// (lossless) and .93, and PS3.5 A.4.4 allows exactly this much of it: "Only
// the multiple component transformation extensions defined in Annex J of
// JPEG 2000 Part 2 are permitted for these two Transfer Syntaxes. Additional
// features and extensions that may be defined in other Annexes of JPEG 2000
// Part 2 shall not be included in the compressed bit stream", and "The only
// wavelet transformations that are allowed to be used as multiple component
// transformations are the reversible 5-3 wavelet transformation and the
// irreversible 9-7 wavelet transformation, as defined in Annex F of JPEG 2000
// Part 1". So the decoder implements Annex J whole, the array-based
// dependency and decorrelation transforms reversible and irreversible and the
// wavelet-based transform with Part 1's two kernels, and refuses by name
// every other Part 2 extension: arbitrary wavelet kernels (ATK), arbitrary
// decomposition (ADS, DFS), the non-linear point transform (NLT), DC offset,
// trellis and variable quantization, and the rest of Rsiz's list.
//
// Where the transform sits. Part 1 decodes each codestream component, and
// with a Part 2 transform those are not the image: they are its inputs. The
// MCO segment lists stages, each an MCC segment, applied one after another
// in reconstruction; each stage holds component collections, each a
// transform block that reads some of the stage's input components and writes
// some of its outputs; the last stage's outputs are the image, whose number,
// depths and signs the CBD segment gives. The codestream components enter
// the first stage as signed quantities, without Part 1's DC level shift: the
// stages carry their own offsets, which is how an unsigned output gets back
// to its range. A tile with no stages maps its codestream components to the
// outputs directly, level shifted as Part 1 has it.
//
// The arithmetic of each block follows the definitions Kakadu, the Part 2
// reference implementation, documents for them, which is also how its
// codestreams are read here:
//
//   - an irreversible decorrelation is a matrix of outputs by inputs, row by
//     row, applied to the inputs, and the offsets added;
//   - a reversible decorrelation is N+1 lifting steps over N components, the
//     matrix N+1 rows of N; step n updates component N-1-(n mod N), less the
//     rounded weighted sum of the others, the step's own entry being the
//     power of two it is divided by, and a negative one in the last step
//     changing the component's sign; the offsets are added at the end;
//   - a dependency transform is a lower triangle, row by row: each output is
//     its input plus its offset plus the weighted outputs before it, divided
//     and rounded in the reversible case by the row's diagonal entry;
//   - a wavelet transform takes its inputs for the subbands of a 1-D DWT
//     along the components, lowest frequency first, and synthesizes it with
//     Part 1's 5/3 or 9/7 (Annex F) from the component origin the MCC gives.
//
// OpenJPEG writes array-based irreversible decorrelation (opj_set_MCT) and
// is how the decoder is checked against another implementation; it does not
// read what it writes (its COD reader refuses a transformation type of 2).

// Part 2 marker codes (T.801 Table A.1).
const (
	markerCBD = 0xFF78 // component bit depth
	markerMCT = 0xFF74 // multiple component transformation definition
	markerMCC = 0xFF75 // multiple component transformation collection
	markerMCO = 0xFF77 // multiple component transformation ordering
)

// rsizPart2 is bit 15 of Rsiz, set when a codestream uses Part 2 (T.801
// A.2). The bits below 14 then list the extensions it uses, and
// rsizExtensionMCT is the one for Annex J.
const (
	rsizPart2        = 0x8000
	rsizCapabilities = 0x4000
	rsizExtensions   = 0x3FFF

	rsizExtensionMCT = 0x0100
)

// part2ExtensionNames names the other extensions of Rsiz, so a codestream
// that uses one is refused for what it uses (T.801 Table A.2).
var part2ExtensionNames = []struct {
	bit  uint16
	name string
}{
	{0x0001, "DC offset"},
	{0x0002, "variable scalar quantization"},
	{0x0004, "trellis coded quantization"},
	{0x0008, "visual masking"},
	{0x0010, "single sample overlap"},
	{0x0020, "arbitrary decomposition styles"},
	{0x0040, "arbitrary transformation kernels"},
	{0x0080, "whole-sample symmetric transformation kernels"},
	{0x0200, "the non-linear point transformation"},
	{0x0400, "Part 2 region of interest"},
	{0x0800, "precinct-dependent quantization"},
}

// checkPart2Extensions refuses a Part 2 Rsiz listing anything but the
// multiple component transformations. DICOM allows nothing else (PS3.5
// A.4.4), and each of the others changes how the samples are reconstructed.
func checkPart2Extensions(rsiz uint16) error {
	extensions := rsiz & rsizExtensions
	for _, e := range part2ExtensionNames {
		if extensions&e.bit != 0 {
			return &ErrUnsupported{Feature: "JPEG 2000 Part 2 " + e.name}
		}
	}
	if other := extensions &^ rsizExtensionMCT; other != 0 {
		return &ErrUnsupported{Feature: fmt.Sprintf("JPEG 2000 Part 2 extensions 0x%04X", other)}
	}
	return nil
}

// COD's multiple component transformation byte under Part 2 (T.801 A.2.3):
// bit 0 is Part 1's transform, bit 1 says an array-based transform is used
// and bit 2 a wavelet-based one. Part 1's cannot be combined with them.
const (
	codMCTArray   = 0x02
	codMCTWavelet = 0x04
)

// MCT array types (Imct bits 8 and 9) and element types (bits 10 and 11).
const (
	mctArrayDependency  = 0
	mctArrayDecorrelate = 1
	mctArrayOffset      = 2

	mctElementInt16   = 0
	mctElementInt32   = 1
	mctElementFloat32 = 2
	mctElementFloat64 = 3
)

// MCC transform types (Xmcc).
const (
	mccDependency  = 0
	mccDecorrelate = 1
	mccWavelet     = 3
)

// maxMCTWork is the most multiplications a codestream's multiple component
// transform may cost, over every sample it reconstructs: 2^35. A KLT over
// 128 frames of 512 by 512 costs 2^32; nothing honest comes near the limit,
// and a header of a few kilobytes can otherwise ask for days of arithmetic.
const maxMCTWork = 1 << 35

// mctKey names an MCT array: its type and its index, each type numbered on
// its own, as the MCC fields that refer to them are.
type mctKey struct{ kind, index int }

// mctSeries gathers the MCT segments of one array. A large array may take
// several segments (Zmct counts them, Ymct in the first gives the last).
type mctSeries struct {
	element int
	last    int // Ymct, -1 until the first segment is seen
	parts   map[int][]byte
	decoded []float64 // the elements, once assembled: tiles share an array
}

// mccBlock is one component collection of an MCC segment: a transform block.
type mccBlock struct {
	kind            int // mccDependency, mccDecorrelate or mccWavelet
	inputs, outputs []int
	array, offset   int // MCT indices; 0 is none
	reversible      bool
	levels, origin  int // wavelet only
	kernel          int // wavelet only: 0 the 9/7, 1 the 5/3
}

// mctScope is the Part 2 segments of the main header or of one tile.
type mctScope struct {
	arrays map[mctKey]*mctSeries
	stages map[int][]mccBlock // MCC by Imcc
	order  []int              // MCO's stages, nil when the scope has none
	hasMCO bool
}

func newMCTScope() *mctScope {
	return &mctScope{arrays: map[mctKey]*mctSeries{}, stages: map[int][]mccBlock{}}
}

// part2State is what Part 2 adds to a codestream.
type part2State struct {
	outputs []Component // CBD, nil when there is none
	main    *mctScope
	tiles   map[int]*mctScope
}

func (c *Codestream) part2Scope(tile int) *mctScope {
	if c.part2 == nil {
		c.part2 = &part2State{main: newMCTScope(), tiles: map[int]*mctScope{}}
	}
	if tile < 0 {
		return c.part2.main
	}
	s := c.part2.tiles[tile]
	if s == nil {
		s = newMCTScope()
		c.part2.tiles[tile] = s
	}
	return s
}

// ImageComponents returns the components of the decoded image. For a Part 1
// codestream they are its components, as SIZ declares them; with a Part 2
// multiple component transformation they are its outputs, which the CBD
// segment declares and whose number may differ from the codestream's.
func (c *Codestream) ImageComponents() []Component {
	if c.part2 != nil && c.part2.outputs != nil {
		return c.part2.outputs
	}
	return c.Components
}

// parseCBD reads a CBD segment (T.801 A.3.6): the number of output
// components, the top bit saying one depth serves all, and a depth and sign
// for each, coded as Ssiz is.
func parseCBD(c *Codestream, s []byte) error {
	if len(s) < 2 {
		return fmt.Errorf("jpeg2000: CBD is %d bytes", len(s))
	}
	n := be16(s)
	same := n&0x8000 != 0
	n &= 0x7FFF
	want := 2 + n
	if same {
		want = 3
	}
	if n == 0 || len(s) != want {
		return fmt.Errorf("jpeg2000: CBD declares %d components in %d bytes", n, len(s))
	}
	if c.part2 != nil && c.part2.outputs != nil {
		return fmt.Errorf("jpeg2000: a second CBD segment")
	}
	outputs := make([]Component, n)
	for i := range outputs {
		b := s[2]
		if !same {
			b = s[2+i]
		}
		comp := Component{Signed: b&0x80 != 0, Depth: int(b&0x7F) + 1, DX: 1, DY: 1}
		if comp.Depth > 16 {
			return &ErrUnsupported{Feature: fmt.Sprintf("%d-bit output components", comp.Depth)}
		}
		outputs[i] = comp
	}
	c.part2Scope(-1)
	c.part2.outputs = outputs
	return nil
}

// parseMCT reads an MCT segment (T.801 A.3.7): Zmct, its place in a series;
// Imct, the array's index, type and element type; Ymct, in the first segment
// of a series only, the index of its last; and the elements, big endian.
func parseMCT(scope *mctScope, s []byte) error {
	if len(s) < 4 {
		return fmt.Errorf("jpeg2000: MCT is %d bytes", len(s))
	}
	z, imct := be16(s), be16(s[2:])
	rest := s[4:]
	key := mctKey{kind: (imct >> 8) & 3, index: imct & 0xFF}
	element := (imct >> 10) & 3
	if key.kind > mctArrayOffset {
		return fmt.Errorf("jpeg2000: MCT array type %d", key.kind)
	}
	if key.index == 0 {
		// An MCC refers to no array with index 0.
		return fmt.Errorf("jpeg2000: MCT array index 0")
	}
	series := scope.arrays[key]
	if series == nil {
		series = &mctSeries{element: element, last: -1, parts: map[int][]byte{}}
		scope.arrays[key] = series
	}
	if series.element != element {
		return fmt.Errorf("jpeg2000: MCT array %d changes element type within its series", key.index)
	}
	if z == 0 {
		if len(rest) < 2 {
			return fmt.Errorf("jpeg2000: MCT is %d bytes", len(s))
		}
		series.last, rest = be16(rest), rest[2:]
	}
	if _, dup := series.parts[z]; dup {
		return fmt.Errorf("jpeg2000: MCT array %d repeats segment %d of its series", key.index, z)
	}
	series.parts[z] = rest
	return nil
}

// values assembles a series into its elements, every segment of it present.
func (s *mctSeries) values() ([]float64, error) {
	if s.decoded != nil {
		return s.decoded, nil
	}
	if s.last < 0 || len(s.parts) != s.last+1 {
		return nil, fmt.Errorf("jpeg2000: an MCT array missing segments of its series")
	}
	size := [...]int{2, 4, 4, 8}[s.element]
	total := 0
	for z := 0; z <= s.last; z++ {
		part, ok := s.parts[z]
		if !ok {
			return nil, fmt.Errorf("jpeg2000: an MCT array missing segment %d of its series", z)
		}
		total += len(part)
	}
	if total%size != 0 {
		return nil, fmt.Errorf("jpeg2000: an MCT array of %d bytes in elements of %d", total, size)
	}
	out := make([]float64, 0, total/size)
	for z := 0; z <= s.last; z++ {
		for b := s.parts[z]; len(b) > 0; b = b[size:] {
			var v float64
			switch s.element {
			case mctElementInt16:
				v = float64(int16(binary.BigEndian.Uint16(b)))
			case mctElementInt32:
				v = float64(int32(binary.BigEndian.Uint32(b)))
			case mctElementFloat32:
				v = float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
			default:
				v = math.Float64frombits(binary.BigEndian.Uint64(b))
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("jpeg2000: an MCT array holds %v", v)
			}
			out = append(out, v)
		}
	}
	s.decoded = out
	return out, nil
}

// parseMCC reads an MCC segment (T.801 A.3.8): Zmcc and Imcc, Ymcc, the
// number of collections Qmcc, and for each its transform type Xmcc, its input
// and output component lists (Nmcc and Mmcc counting them, their top bit
// saying the indices take two bytes), Tmcc and, for a wavelet transform, its
// origin Omcc.
//
// Tmcc holds the array (or for a wavelet the kernel) in its low byte, the
// offset array in the next, and above them the reversible flag of an array
// transform or the number of levels of a wavelet one.
func parseMCC(scope *mctScope, s []byte) error {
	if len(s) < 7 {
		return fmt.Errorf("jpeg2000: MCC is %d bytes", len(s))
	}
	z, index, y := be16(s), int(s[2]), be16(s[3:])
	if z != 0 || y != 0 {
		// A collection list too large for one segment; Kakadu does not write
		// or read one either.
		return &ErrUnsupported{Feature: "an MCC segment continued in a series"}
	}
	if _, dup := scope.stages[index]; dup {
		return fmt.Errorf("jpeg2000: a second MCC segment with index %d", index)
	}
	count := be16(s[5:])
	rest := s[7:]
	// Each collection takes at least eight bytes, so the count is held to
	// the segment before anything is made from it.
	if count == 0 || count > len(rest)/8 {
		return fmt.Errorf("jpeg2000: MCC declares %d collections in %d bytes", count, len(rest))
	}
	readList := func() ([]int, error) {
		if len(rest) < 2 {
			return nil, fmt.Errorf("jpeg2000: MCC stops in a component list")
		}
		n := be16(rest)
		size := 1 + n>>15
		n &= 0x7FFF
		rest = rest[2:]
		if n == 0 || n*size > len(rest) {
			return nil, fmt.Errorf("jpeg2000: MCC lists %d components in %d bytes", n, len(rest))
		}
		list := make([]int, n)
		for i := range list {
			if size == 2 {
				list[i] = be16(rest[2*i:])
			} else {
				list[i] = int(rest[i])
			}
		}
		rest = rest[n*size:]
		return list, nil
	}
	blocks := make([]mccBlock, 0, count)
	for q := 0; q < count; q++ {
		if len(rest) < 1 {
			return fmt.Errorf("jpeg2000: MCC stops in collection %d", q)
		}
		b := mccBlock{kind: int(rest[0])}
		rest = rest[1:]
		var err error
		if b.inputs, err = readList(); err != nil {
			return err
		}
		if b.outputs, err = readList(); err != nil {
			return err
		}
		if len(rest) < 3 {
			return fmt.Errorf("jpeg2000: MCC stops in collection %d", q)
		}
		t := int(rest[0])<<16 | int(rest[1])<<8 | int(rest[2])
		rest = rest[3:]
		b.array, b.offset = t&0xFF, (t>>8)&0xFF
		switch b.kind {
		case mccDependency, mccDecorrelate:
			b.reversible = t>>16&1 != 0
		case mccWavelet:
			if len(rest) < 4 {
				return fmt.Errorf("jpeg2000: MCC stops in collection %d", q)
			}
			b.kernel, b.levels = b.array, t>>16&0x3F
			b.origin = int(int32(binary.BigEndian.Uint32(rest)))
			rest = rest[4:]
			b.array = 0
			b.reversible = b.kernel == 1
			switch {
			case b.kernel > 1:
				// An ATK kernel: PS3.5 A.4.4 allows only Part 1's two.
				return &ErrUnsupported{Feature: fmt.Sprintf(
					"a multiple component wavelet transformation with arbitrary kernel %d (PS3.5 A.4.4 allows only the 5-3 and 9-7)", b.kernel)}
			case b.levels > 32:
				return fmt.Errorf("jpeg2000: a multiple component wavelet transformation of %d levels", b.levels)
			case b.origin < -(1<<24) || b.origin > 1<<24:
				return fmt.Errorf("jpeg2000: a multiple component wavelet transformation at origin %d", b.origin)
			}
		default:
			return &ErrUnsupported{Feature: fmt.Sprintf("multiple component transformation type %d", b.kind)}
		}
		// Only an irreversible matrix, or a block with no array that passes
		// its inputs through, maps N components to M.
		matrixLike := b.kind == mccDecorrelate && (!b.reversible || b.array == 0)
		if len(b.inputs) != len(b.outputs) && !matrixLike {
			return fmt.Errorf("jpeg2000: a component collection of %d inputs and %d outputs",
				len(b.inputs), len(b.outputs))
		}
		blocks = append(blocks, b)
	}
	if len(rest) != 0 {
		return fmt.Errorf("jpeg2000: MCC has %d bytes past its collections", len(rest))
	}
	scope.stages[index] = blocks
	return nil
}

// parseMCO reads an MCO segment (T.801 A.3.9): the number of stages and the
// MCC index of each, in the order reconstruction applies them.
func parseMCO(scope *mctScope, s []byte) error {
	if len(s) < 1 || len(s) != 1+int(s[0]) {
		return fmt.Errorf("jpeg2000: MCO of %d bytes", len(s))
	}
	if scope.hasMCO {
		return fmt.Errorf("jpeg2000: a second MCO segment")
	}
	scope.hasMCO = true
	scope.order = make([]int, s[0])
	for i := range scope.order {
		scope.order[i] = int(s[1+i])
	}
	return nil
}

// mctBlock is a transform block with its arrays found and checked.
type mctBlock struct {
	mccBlock
	matrix  []float64 // dependency or decorrelation coefficients; nil for a null block
	offsets []float64 // one per output, or nil
	steps   []int     // reversible decorrelation and dependency: integer coefficients
}

// mctStage is one stage of the transform, ready to apply.
type mctStage struct {
	inputs, outputs int // how many components the stage reads and writes
	blocks          []mctBlock
}

// tileStages resolves the transform in force for a tile: its own MCO, else
// the main header's, each MCC and MCT looked up in the tile first and then
// in the main header (T.801 A.3.7 to A.3.9 allow all three in either). It
// returns nil when the tile has no stages.
func (c *Codestream) tileStages(tile int) ([]mctStage, error) {
	if c.part2 == nil {
		return nil, nil
	}
	main, own := c.part2.main, c.part2.tiles[tile]
	scope := main
	if own != nil && own.hasMCO {
		scope = own
	}
	if !scope.hasMCO || len(scope.order) == 0 {
		return nil, nil
	}
	if c.part2.outputs == nil {
		return nil, fmt.Errorf("jpeg2000: a multiple component transformation with no CBD segment to declare its outputs")
	}
	findStage := func(index int) ([]mccBlock, bool) {
		if own != nil {
			if b, ok := own.stages[index]; ok {
				return b, true
			}
		}
		b, ok := main.stages[index]
		return b, ok
	}
	findArray := func(kind, index int) ([]float64, error) {
		key := mctKey{kind: kind, index: index}
		if own != nil {
			if s, ok := own.arrays[key]; ok {
				return s.values()
			}
		}
		if s, ok := main.arrays[key]; ok {
			return s.values()
		}
		return nil, fmt.Errorf("jpeg2000: an MCC refers to MCT array %d of type %d, which no segment defines", index, kind)
	}

	inputs := len(c.Components)
	stages := make([]mctStage, len(scope.order))
	for si, index := range scope.order {
		blocks, ok := findStage(index)
		if !ok {
			return nil, fmt.Errorf("jpeg2000: MCO names MCC %d, which no segment defines", index)
		}
		stage := mctStage{inputs: inputs}
		written := map[int]bool{}
		for _, b := range blocks {
			for _, in := range b.inputs {
				if in >= inputs {
					return nil, fmt.Errorf("jpeg2000: a stage reads component %d of %d", in, inputs)
				}
			}
			for _, out := range b.outputs {
				if written[out] {
					return nil, fmt.Errorf("jpeg2000: two blocks of a stage write component %d", out)
				}
				written[out] = true
				stage.outputs = max(stage.outputs, out+1)
			}
			block, err := resolveBlock(b, findArray)
			if err != nil {
				return nil, err
			}
			stage.blocks = append(stage.blocks, block)
		}
		if si == len(scope.order)-1 {
			// The last stage writes the image (T.801 J.2): CBD's count of
			// components, any it does not write being zero.
			if stage.outputs > len(c.part2.outputs) {
				return nil, fmt.Errorf("jpeg2000: the last stage writes component %d of the %d CBD declares",
					stage.outputs-1, len(c.part2.outputs))
			}
			stage.outputs = len(c.part2.outputs)
		}
		stages[si] = stage
		inputs = stage.outputs
	}
	return stages, nil
}

// resolveBlock finds a block's arrays and holds them to its shape.
func resolveBlock(b mccBlock, findArray func(kind, index int) ([]float64, error)) (mctBlock, error) {
	block := mctBlock{mccBlock: b}
	n, m := len(b.inputs), len(b.outputs)
	if b.offset != 0 {
		offsets, err := findArray(mctArrayOffset, b.offset)
		if err != nil {
			return block, err
		}
		if len(offsets) != m {
			return block, fmt.Errorf("jpeg2000: an offset array of %d values for %d components", len(offsets), m)
		}
		block.offsets = offsets
		if b.reversible {
			for _, v := range offsets {
				if v != math.Trunc(v) {
					return block, fmt.Errorf("jpeg2000: a reversible transform with an offset of %v", v)
				}
			}
		}
	}
	if b.kind == mccWavelet || b.array == 0 {
		return block, nil // the coefficients are the kernel's, or none at all
	}
	kind := mctArrayDecorrelate
	if b.kind == mccDependency {
		kind = mctArrayDependency
	}
	matrix, err := findArray(kind, b.array)
	if err != nil {
		return block, err
	}
	var want int
	switch {
	case b.kind == mccDecorrelate && !b.reversible:
		want = m * n
	case b.kind == mccDecorrelate:
		want = (n + 1) * n
	case !b.reversible:
		want = n * (n - 1) / 2
	default:
		want = n*(n+1)/2 - 1
	}
	if len(matrix) != want {
		return block, fmt.Errorf("jpeg2000: a transform array of %d values where the collection needs %d",
			len(matrix), want)
	}
	block.matrix = matrix
	if !b.reversible {
		return block, nil
	}
	block.steps = make([]int, len(matrix))
	for i, v := range matrix {
		if v != math.Trunc(v) || math.Abs(v) > 1<<30 {
			return block, fmt.Errorf("jpeg2000: a reversible transform with a coefficient of %v", v)
		}
		block.steps[i] = int(v)
	}
	// The divisors must be powers of two: the rounding below is defined
	// for them, and a reversible step divides by nothing else.
	divisorOK := func(d int, mayBeNegative bool) bool {
		if d < 0 && mayBeNegative {
			d = -d
		}
		return d > 0 && bits.OnesCount(uint(d)) == 1
	}
	if b.kind == mccDecorrelate {
		for step := 0; step <= n; step++ {
			target := n - 1 - step%n
			if !divisorOK(block.steps[step*n+target], step == n) {
				return block, fmt.Errorf("jpeg2000: a reversible decorrelation step divides by %d", block.steps[step*n+target])
			}
		}
		return block, nil
	}
	at := 0
	for row := 1; row < n; row++ {
		at += row // the row's coefficients, then its diagonal entry
		if !divisorOK(block.steps[at], false) {
			return block, fmt.Errorf("jpeg2000: a reversible dependency transform divides by %d", block.steps[at])
		}
		at++
	}
	return block, nil
}

// mctWork is what applying the stages costs for one sample position.
func mctWork(stages []mctStage) int64 {
	var work int64
	for _, s := range stages {
		for _, b := range s.blocks {
			n, m := int64(len(b.inputs)), int64(len(b.outputs))
			switch {
			case b.kind == mccWavelet:
				work += 8 * n * int64(max(1, b.levels))
			default:
				work += (n + 1) * (m + 1)
			}
		}
	}
	return work
}

// applyStages runs the transform's stages over one tile, sample position by
// sample position: in holds the codestream components, the result the
// image's.
func applyStages(stages []mctStage, in [][]float32, samples int) ([][]float32, error) {
	current := in
	for _, stage := range stages {
		out := make([][]float32, stage.outputs)
		for i := range out {
			out[i] = make([]float32, samples)
		}
		for _, b := range stage.blocks {
			if err := applyBlock(b, current, out, samples); err != nil {
				return nil, err
			}
		}
		current = out
	}
	return current, nil
}

// applyBlock applies one transform block at every sample position.
func applyBlock(b mctBlock, in, out [][]float32, samples int) error {
	n, m := len(b.inputs), len(b.outputs)
	vin := make([]float64, n)
	vout := make([]float64, max(n, m))
	ints := make([]int64, max(n, m))
	var s scratch
	dwt := make([]float32, n)
	for p := 0; p < samples; p++ {
		for i, c := range b.inputs {
			vin[i] = float64(in[c][p])
		}
		if b.reversible {
			// A reversible block works on integers. Its inputs are whole
			// numbers already when the spatial transform was the 5/3.
			for i := range vin {
				vin[i] = math.RoundToEven(vin[i])
			}
		}
		switch {
		case b.kind == mccWavelet:
			float32s(vin, dwt)
			componentSynthesis(dwt, b.origin, b.levels, b.reversible, &s)
			for i := range dwt {
				vout[i] = float64(dwt[i])
			}
		case b.matrix == nil:
			// A null block passes its inputs through, any outputs beyond them
			// being zero.
			for i := 0; i < m; i++ {
				vout[i] = 0
				if i < n {
					vout[i] = vin[i]
				}
			}
		case b.kind == mccDecorrelate && !b.reversible:
			for i := 0; i < m; i++ {
				sum := 0.0
				row := b.matrix[i*n : (i+1)*n]
				for j, v := range vin {
					sum += row[j] * v
				}
				vout[i] = sum
			}
		case b.kind == mccDecorrelate:
			for i, v := range vin {
				ints[i] = int64(v)
			}
			reversibleDecorrelation(b.steps, ints[:n])
			for i := 0; i < n; i++ {
				vout[i] = float64(ints[i])
			}
		case !b.reversible:
			// Each output is its input and offset plus the outputs before it,
			// weighted: the offset belongs to the prediction, so it is added
			// before the output is used for the next.
			at := 0
			for i := 0; i < n; i++ {
				sum := vin[i] + offsetAt(b.offsets, i)
				for j := 0; j < i; j++ {
					sum += b.matrix[at] * vout[j]
					at++
				}
				vout[i] = sum
			}
		default:
			at := 0
			for i := 0; i < n; i++ {
				v := int64(vin[i]) + int64(offsetAt(b.offsets, i))
				if i > 0 {
					var sum int64
					for j := 0; j < i; j++ {
						sum += int64(b.steps[at]) * ints[j]
						at++
					}
					d := int64(b.steps[at])
					at++
					v += floorDivByPow2(sum+d/2, d)
				}
				ints[i] = v
				vout[i] = float64(v)
			}
		}
		for i, c := range b.outputs {
			v := vout[i]
			if b.kind != mccDependency {
				v += offsetAt(b.offsets, i)
			}
			out[c][p] = float32(v)
		}
	}
	return nil
}

func offsetAt(offsets []float64, i int) float64 {
	if offsets == nil {
		return 0
	}
	return offsets[i]
}

func float32s(v []float64, dst []float32) []float32 {
	for i := range v {
		dst[i] = float32(v[i])
	}
	return dst
}

// reversibleDecorrelation is the inverse of a reversible decorrelation: the
// matrix has N+1 rows of N, one for each lifting step, and step k updates
// component N-1-(k mod N) by the weighted sum of the others, divided by the
// step's own entry with rounding to nearest, floor((sum + d/2) / d). In the
// last step a negative entry divides by its magnitude and then changes the
// component's sign.
func reversibleDecorrelation(steps []int, x []int64) {
	n := len(x)
	for k := 0; k <= n; k++ {
		target := n - 1 - k%n
		row := steps[k*n : (k+1)*n]
		d := int64(row[target])
		negate := d < 0
		if negate {
			d = -d
		}
		var sum int64
		for j, w := range row {
			if j != target {
				sum += int64(w) * x[j]
			}
		}
		x[target] -= floorDivByPow2(sum+d/2, d)
		if negate {
			x[target] = -x[target]
		}
	}
}

// floorDivByPow2 divides by a positive power of two, rounding towards negative
// infinity as the standard's division bars do.
func floorDivByPow2(v, d int64) int64 {
	return v >> uint(bits.TrailingZeros64(uint64(d)))
}

// componentSynthesis undoes a 1-D wavelet transform along the components
// (T.801 J.3): the values are its subbands, the low-pass band of the deepest
// level first, then each level's high-pass band from the deepest to the
// first. The components it rebuilds sit at origin to origin+len on the
// component axis, which decides, as a tile's position does on the image
// grid, which of them are low-pass.
//
// The 9/7 here is Part 1's with the normalization the standard gives it, the
// high-pass band carrying a gain of two (F.3.8.2). The spatial synthesis of
// this package scales a high-pass sample by 2/K to meet OpenJPEG's step
// sizes (synthesize1D); a codestream component is a decoded sample and not a
// coefficient, so the factor is taken back out here.
func componentSynthesis(v []float32, origin, levels int, reversible bool, s *scratch) {
	n := len(v)
	if levels == 0 || n == 0 {
		return
	}
	e, f := origin, origin+n
	bounds := func(level int) (int, int) {
		d := 1 << uint(level)
		return ceilDivFloor(e, d), ceilDivFloor(f, d)
	}
	lo0, lo1 := bounds(levels)
	current := append([]float32(nil), v[:lo1-lo0]...)
	at := lo1 - lo0
	for level := levels; level >= 1; level-- {
		a, b := bounds(level - 1)
		l0, _ := bounds(level)
		h0, h1 := floorDivInt(a, 2), floorDivInt(b, 2)
		high := v[at : at+(h1-h0)]
		at += h1 - h0
		y := make([]float32, b-a)
		for i, x := range current {
			if k := 2*(l0+i) - a; k >= 0 && k < len(y) {
				y[k] = x
			}
		}
		for i, x := range high {
			if !reversible {
				x /= 2
			}
			if k := 2*(h0+i) + 1 - a; k >= 0 && k < len(y) {
				y[k] = x
			}
		}
		synthesize1D(y, a, b, reversible, s)
		current = y
	}
	copy(v, current)
}

// ceilDivFloor is ceil(a/d) for a positive d and any a.
func ceilDivFloor(a, d int) int {
	return -floorDivInt(-a, d)
}

// floorDivInt is floor(a/d) for a positive d and any a.
func floorDivInt(a, d int) int {
	q := a / d
	if a%d != 0 && a < 0 {
		q--
	}
	return q
}

// validatePart2 holds the Part 2 segments to the codestream around them.
func validatePart2(c *Codestream) error {
	part2 := c.rsiz&rsizPart2 != 0
	usesMCT := c.part2 != nil
	for _, style := range allCodingStyles(c) {
		usesMCT = usesMCT || style.part2MCT != 0
	}
	if !usesMCT {
		return nil
	}
	if !part2 || c.rsiz&rsizExtensionMCT == 0 {
		// T.801 A.2: a codestream lists the Part 2 extensions it uses.
		return fmt.Errorf("jpeg2000: multiple component transformation segments in a codestream whose Rsiz (0x%04X) does not declare them", c.rsiz)
	}
	if c.part2 == nil || c.part2.outputs == nil {
		return nil
	}
	for i, comp := range c.Components {
		if comp.DX != 1 || comp.DY != 1 {
			return &ErrUnsupported{Feature: fmt.Sprintf(
				"a multiple component transformation over component %d subsampled %dx%d", i, comp.DX, comp.DY)}
		}
	}
	width := int64(c.Width) - int64(c.XOffset)
	height := int64(c.Height) - int64(c.YOffset)
	if n := int64(len(c.part2.outputs)); width*height*n > maxImageSamples {
		return errorf("an image of %dx%d samples in %d output components is larger than this decoder accepts",
			width, height, n)
	}
	return nil
}

// allCodingStyles lists every coding style of the codestream.
func allCodingStyles(c *Codestream) []CodingStyle {
	styles := []CodingStyle{c.Coding}
	for _, s := range c.ComponentCoding {
		styles = append(styles, s)
	}
	for _, s := range c.TileCoding {
		styles = append(styles, s)
	}
	for _, s := range c.TileComponentCoding {
		styles = append(styles, s)
	}
	return styles
}
