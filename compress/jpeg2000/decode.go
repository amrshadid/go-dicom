package jpeg2000

import (
	"context"
	"math"
	"runtime"
	"sync"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// Decoding a codestream to samples, PS 15444-1 Annexes E and G.
//
// This is where the stages meet. Tier-2 said which bytes belong to which
// code-block, tier-1 turned those bytes into coefficients, and Annex F put the
// subbands back together; what is left is the arithmetic that surrounds them.
// Dequantization (E.1) turns a quantized integer into the value it stands for.
// The component transform (G.2, G.3) undoes the decorrelation an encoder
// applies across color channels. The DC level shift (G.1.2) moves samples
// back from the signed range they were coded in to the unsigned one a picture
// is stored in.

// Image is a decoded codestream.
type Image struct {
	Width, Height int
	// Components holds one plane per component, in raster order, each already
	// level shifted and clamped to the component's declared depth. A plane is
	// Width by Height samples unless its component is subsampled.
	Components [][]int32
	Depths     []int
	Signed     []bool

	// ComponentWidths and ComponentHeights give each plane's size when a
	// component is subsampled (B.2): the samples it has on the reference
	// grid, ceil(Xsiz/XRsiz) - ceil(XOsiz/XRsiz) across. Nil means every
	// plane is the image's size, which is all an encoder here takes.
	ComponentWidths, ComponentHeights []int
}

// ComponentSize is the width and height of a component's plane.
func (img *Image) ComponentSize(c int) (width, height int) {
	if c < len(img.ComponentWidths) && c < len(img.ComponentHeights) {
		return img.ComponentWidths[c], img.ComponentHeights[c]
	}
	return img.Width, img.Height
}

// Subsampled reports whether any component's plane is smaller than the image.
func (img *Image) Subsampled() bool {
	for c := range img.Components {
		if w, h := img.ComponentSize(c); w != img.Width || h != img.Height {
			return true
		}
	}
	return false
}

// componentBounds is where a component's samples lie on its own grid (B.2):
// the image's rectangle divided by its separation, rounded up at both ends.
func (c *Codestream) componentBounds(comp int) (x0, y0, x1, y1 int) {
	dx, dy := c.Components[comp].DX, c.Components[comp].DY
	return ceilDivInt(int(c.XOffset), dx), ceilDivInt(int(c.YOffset), dy),
		ceilDivInt(int(c.Width), dx), ceilDivInt(int(c.Height), dy)
}

// Decode decodes a whole codestream to samples.
//
// Every tile is decoded independently and written into the image at the place
// its coordinates give, which is what makes a tiled file work without any
// special handling: a tile knows where it belongs.
func Decode(c *Codestream) (*Image, error) {
	return DecodeContext(context.Background(), c)
}

// DecodeContext is Decode, stopped once ctx is done: it returns ctx's error,
// as errors.Is reports it, and no image. It looks before each tile's
// packets and each packet, before each component of a tile, before each
// code-block, which several goroutines decode at once, every 64 lines of the
// inverse wavelet transform and of the write-out, and once more before it
// returns, so a large frame stops within a few milliseconds of the cancel.
func DecodeContext(ctx context.Context, c *Codestream) (*Image, error) {
	if c == nil {
		return nil, errorf("no codestream")
	}
	if err := checkImageSize(c); err != nil {
		return nil, err
	}
	width := int(c.Width) - int(c.XOffset)
	height := int(c.Height) - int(c.YOffset)

	// Every tile's packets first, and the image only after them. What the
	// packets cost is held to the bytes that carry them (ReadTilePackets);
	// the image and the coefficients are sized by the header, and are not
	// allocated until every tile has shown the data the header promised.
	tiles := make([]*TileData, c.NumTiles())
	tileBytes, tileHeaders := c.tileData()
	for tile, bytes := range tileBytes {
		data, err := c.readTilePackets(ctx, tile, bytes, tileHeaders[tile])
		if err != nil {
			return nil, err
		}
		tiles[tile] = data
	}

	if c.part2 != nil && c.part2.outputs != nil {
		return c.decodePart2(ctx, tiles, width, height)
	}

	img := &Image{Width: width, Height: height}
	subsampled := false
	for _, comp := range c.Components {
		subsampled = subsampled || comp.DX != 1 || comp.DY != 1
	}
	for i, comp := range c.Components {
		w, h := width, height
		if subsampled {
			x0, y0, x1, y1 := c.componentBounds(i)
			w, h = x1-x0, y1-y0
			img.ComponentWidths = append(img.ComponentWidths, w)
			img.ComponentHeights = append(img.ComponentHeights, h)
		}
		img.Components = append(img.Components, make([]int32, w*h))
		img.Depths = append(img.Depths, comp.Depth)
		img.Signed = append(img.Signed, comp.Signed)
	}

	for tile, data := range tiles {
		if err := c.decodeTile(ctx, tile, data, img); err != nil {
			return nil, err
		}
		tiles[tile] = nil // its coefficients are in the image now
	}
	// A cancel during the last tile's write-out still wins: the caller
	// asked for no image.
	if err := ctxcheck.Poll(ctx); err != nil {
		return nil, err
	}
	return img, nil
}

// maxImageSamples is the most samples Decode returns, counted over every
// component: 1 GiB of int32 planes. A side is held to 2^16 as well.
const maxImageSamples = 1 << 28

// checkImageSize refuses an image too large to decode. The parser applies it
// as well as Decode, because the packet reader sizes its precincts from the
// same dimensions.
//
// The samples are counted over every component, since each is a plane of its
// own. A SIZ costs three bytes a component and may declare 16384, so a limit
// on one plane let a header of 50 KB ask for 16384 of them.
func checkImageSize(c *Codestream) error {
	width := int(c.Width) - int(c.XOffset)
	height := int(c.Height) - int(c.YOffset)
	if width <= 0 || height <= 0 {
		return errorf("an image of %dx%d samples", width, height)
	}
	// The product in 64 bits: 65536 squared is 0 in a 32-bit int (#258).
	if width > 1<<16 || height > 1<<16 || int64(width)*int64(height) > maxImageSamples {
		return errorf("an image of %dx%d samples is larger than this decoder accepts",
			width, height)
	}
	if n := int64(len(c.Components)); n > 1 && int64(width)*int64(height)*n > maxImageSamples {
		return errorf("an image of %dx%d samples in %d components is larger than this decoder accepts",
			width, height, n)
	}
	return nil
}

// decodeTile decodes one tile from its packets and writes its samples into the
// image.
func (c *Codestream) decodeTile(ctx context.Context, tile int, data *TileData, img *Image) error {
	planes, err := c.tilePlanes(ctx, tile, data)
	if err != nil {
		return err
	}

	style := c.CodingForTile(tile, 0)
	if style.MCT {
		if err := inverseComponentTransform(planes, style.Wavelet == Wavelet53Reversible); err != nil {
			return err
		}
	}

	// And into the image, with the level shift each component's own depth and
	// signedness decide.
	for comp, plane := range planes {
		tc := data.Components[comp]
		shift := int32(0)
		if !c.Components[comp].Signed {
			shift = 1 << uint(c.Components[comp].Depth-1)
		}
		lo, hi := sampleRange(c.Components[comp])

		// The tile-component is on the component's own grid, and so is its
		// plane, which starts where the image does on that grid (B.2).
		ox, oy, _, _ := c.componentBounds(comp)
		pw, ph := img.ComponentSize(comp)
		for y := tc.Y0; y < tc.Y1; y++ {
			if (y-tc.Y0)%synthesisLines == 0 {
				if err := ctxcheck.Poll(ctx); err != nil {
					return err
				}
			}
			row := y - oy
			if row < 0 || row >= ph {
				continue
			}
			for x := tc.X0; x < tc.X1; x++ {
				col := x - ox
				if col < 0 || col >= pw {
					continue
				}
				v := int32(roundSample(plane[(y-tc.Y0)*tc.Width()+(x-tc.X0)])) + shift
				img.Components[comp][row*pw+col] = clampInt32(v, lo, hi)
			}
		}
	}
	return nil
}

// tilePlanes decodes each component of a tile to its samples before any
// component transform or level shift: tier-1, dequantization and the inverse
// wavelet transform.
func (c *Codestream) tilePlanes(ctx context.Context, tile int, data *TileData) ([][]float32, error) {
	planes := make([][]float32, len(c.Components))
	for comp := range c.Components {
		if err := ctxcheck.Poll(ctx); err != nil {
			return nil, err
		}
		tc := data.Components[comp]
		style := c.CodingForTile(tile, comp)
		quant := c.QuantForTile(tile, comp)
		reversible := style.Wavelet == Wavelet53Reversible

		bands, err := c.subbandsOf(ctx, tile, comp, tc, quant, style, data.Blocks)
		if err != nil {
			return nil, err
		}
		samples, err := inverseDWT(ctx, tc, bands, reversible)
		if err != nil {
			return nil, err
		}
		planes[comp] = samples
	}
	return planes, nil
}

// subbandsOf decodes every code-block of one tile-component and lays the
// dequantized coefficients out band by band.
func (c *Codestream) subbandsOf(ctx context.Context, tile, comp int, tc TileComponent, quant Quantization,
	style CodingStyle, blocks []CodeBlockData) (map[int]map[int]*subbandGrid, error) {

	bands := map[int]map[int]*subbandGrid{}
	for r, res := range tc.Resolutions {
		bands[r] = map[int]*subbandGrid{}
		for _, band := range res.Bands {
			w, h := band.Width(), band.Height()
			bands[r][band.Type] = &subbandGrid{
				x0: band.X0, y0: band.Y0, x1: band.X1, y1: band.Y1,
				values: make([]float32, maxInt(0, w*h)),
			}
		}
	}

	// Pointers, not copies: a tile can hold thousands of small blocks.
	var mine []*CodeBlockData
	for i := range blocks {
		if blocks[i].Component == comp {
			mine = append(mine, &blocks[i])
		}
	}

	// Code-blocks are coded independently (B.7), so they decode in parallel.
	// Each writes its own rectangle of its band, which the decoder computes
	// from the header rather than taking from the file, and the errors are
	// read back in block order, so the result does not depend on scheduling.
	errs := make([]error, len(mine))
	next := make(chan int)
	roiShift := c.ROIShiftForTile(tile, comp)
	var wg sync.WaitGroup
	for w := 0; w < min(runtime.GOMAXPROCS(0), len(mine)); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				// Once the context is done every block left is skipped, and
				// each reports it.
				if errs[i] = ctxcheck.Poll(ctx); errs[i] == nil {
					errs[i] = c.decodeBlockInto(bands, tc, quant, style, comp, roiShift, mine[i])
				}
			}
		}()
	}
	for i := range mine {
		next <- i
	}
	close(next)
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return bands, nil
}

// decodeBlockInto decodes one code-block and writes its dequantized
// coefficients into the band it belongs to. roiShift is the component's
// region-of-interest shift, 0 when it has none.
func (c *Codestream) decodeBlockInto(bands map[int]map[int]*subbandGrid, tc TileComponent,
	quant Quantization, style CodingStyle, comp, roiShift int, block *CodeBlockData) error {

	if block.Resolution >= len(tc.Resolutions) {
		return errorf("a code-block at resolution %d of %d", block.Resolution, len(tc.Resolutions))
	}
	res := tc.Resolutions[block.Resolution]
	band := Band{}
	for _, candidate := range res.Bands {
		if candidate.Type == block.BandType {
			band = candidate
		}
	}

	magnitudeBits, err := MagnitudeBits(quant, band, block.Resolution, style.Levels)
	if err != nil {
		return err
	}
	if block.Style&BlockStyleHT != 0 && roiShift > 0 {
		// T.814 allows it (A.5, 8.4) and nothing here can check it: no
		// codestream available has one, and OpenJPEG refuses it.
		return &ErrUnsupported{Feature: "a region of interest in HT code-blocks"}
	}
	coefficients, err := DecodeBlock(*block, magnitudeBits+roiShift)
	if err != nil {
		return err
	}
	if roiShift > 0 {
		descaleRegionOfInterest(coefficients, roiShift)
	}
	step, err := stepSize(quant, band, block.Resolution, style.Levels, c.Components[comp].Depth)
	if err != nil {
		return err
	}

	grid := bands[block.Resolution][block.BandType]
	if grid == nil {
		return errorf("a code-block in a band the resolution does not have")
	}
	reversible := style.Wavelet == Wavelet53Reversible
	bw := block.Block.Width()
	for y := 0; y < block.Block.Height(); y++ {
		row := block.Block.Y0 + y
		if row < grid.y0 || row >= grid.y1 {
			continue
		}
		for x := 0; x < bw; x++ {
			col := block.Block.X0 + x
			if col < grid.x0 || col >= grid.x1 {
				continue
			}
			// The coefficients arrive in halves; the step carries the factor
			// of two that turns them back into whole ones.
			grid.values[(row-grid.y0)*grid.width()+(col-grid.x0)] =
				scaleCoefficient(coefficients[y*bw+x], step, reversible)
		}
	}
	return nil
}

// descaleRegionOfInterest undoes the Maxshift scaling (Annex H.1): the
// encoder raised the region's coefficients by s bit planes, past every
// coefficient of the background, so any coefficient of magnitude 2^s or more
// is in the region and is scaled back down, and the rest are background and
// stay as they are. The band's bit planes were counted s higher to read them
// (decodeBlockInto), which is the other half of the method.
//
// The values are in halves (DecodeBlock), so the threshold is 2^(s+1) of
// them; shifting a value in halves right by s keeps it in halves.
func descaleRegionOfInterest(values []int32, shift int) {
	if shift >= 31 {
		// Nothing a block can hold reaches the threshold: all background.
		return
	}
	threshold := int32(1) << uint(shift+1)
	for i, v := range values {
		switch {
		case v >= threshold:
			values[i] = v >> uint(shift)
		case v <= -threshold:
			values[i] = -((-v) >> uint(shift))
		}
	}
}

// scaleCoefficient turns one code-block value, which is in halves, into the
// coefficient the wavelet filter wants.
//
// The reversible path must divide exactly and round towards zero, because
// lossless depends on it: the half is below the last bit a lossless decode
// reaches, and dropping it is what makes the result the encoder's own integer.
// The lossy path keeps the half through the multiplication, where it is worth
// a real part of a quantization step.
func scaleCoefficient(value int32, step float32, reversible bool) float32 {
	if reversible {
		return float32(value / 2)
	}
	return float32(value) * step / 2
}

// stepSize is the quantization step a subband's coefficients are multiplied by
// (E-3). A codestream that is not quantized at all has a step of one: the
// coefficient tier-1 produced is already the value.
//
// The nominal range Rb is the component's depth alone. Table E.1's subband
// gains belong to the reversible filter, which is never quantized; the
// irreversible filter carries its normalization in its own coefficients, so
// adding a gain here would scale every detail band by two or four.
func stepSize(q Quantization, band Band, resolution, levels, depth int) (float32, error) {
	if q.Style == QuantNone {
		return 1, nil
	}

	index := SubbandIndex(resolution, band.Type)
	var exponent, mantissa int
	switch q.Style {
	case QuantDerived:
		if len(q.Exponents) == 0 || len(q.Mantissas) == 0 {
			return 0, errorf("a derived quantization with no values")
		}
		exponent = q.Exponents[0] + band.Level - levels
		mantissa = q.Mantissas[0]
	default:
		if index < 0 || index >= len(q.Exponents) || index >= len(q.Mantissas) {
			return 0, errorf("subband %d has no quantization step, of %d given",
				index, len(q.Exponents))
		}
		exponent = q.Exponents[index]
		mantissa = q.Mantissas[index]
	}

	power := depth - exponent
	if power < -31 || power > 31 {
		return 0, errorf("a quantization step of 2^%d", power)
	}
	return float32(math.Ldexp(1+float64(mantissa)/2048, power)), nil
}

// inverseComponentTransform undoes the decorrelation across three components
// (G.2, G.3). The reversible transform is integer and exact; the irreversible
// one is the familiar YCbCr matrix.
func inverseComponentTransform(planes [][]float32, reversible bool) error {
	if len(planes) < 3 {
		return errorf("a component transform needs three components, not %d", len(planes))
	}
	n := len(planes[0])
	if len(planes[1]) != n || len(planes[2]) != n {
		return errorf("the three transformed components are different sizes")
	}

	for i := 0; i < n; i++ {
		y0, y1, y2 := planes[0][i], planes[1][i], planes[2][i]
		if reversible {
			// RCT (G.2.2). The green channel is recovered first, because the
			// other two were coded as differences from it.
			g := int32(y0) - floorDiv4Int(int32(y1)+int32(y2))
			planes[0][i] = float32(int32(y2) + g)
			planes[1][i] = float32(g)
			planes[2][i] = float32(int32(y1) + g)
			continue
		}
		// ICT (T.800 Annex G, G.3.2). The coefficients are YBR_FULL's, but
		// this is not internal/pixelcodec.YBRFullToRGB and must not call
		// it: it runs in float32 on samples still centered on 0 (the DC
		// level shift of G.1.2 comes after it, so there is no 128 to take
		// off), and rounding (roundSample, to even) and clamping
		// (sampleRange, to the component's depth) are later steps, not
		// this one's. In float64 a sample on a half could round the other way.
		planes[0][i] = y0 + 1.402*y2
		planes[1][i] = y0 - 0.344136*y1 - 0.714136*y2
		planes[2][i] = y0 + 1.772*y1
	}
	return nil
}

// sampleRange is what a component's samples may be after the level shift.
// Clamping is part of the standard (G.1.2), not a safety net: an irreversible
// transform can overshoot, and a lossy file is allowed to.
func sampleRange(comp Component) (int32, int32) {
	if comp.Signed {
		return -(1 << uint(comp.Depth-1)), 1<<uint(comp.Depth-1) - 1
	}
	return 0, 1<<uint(comp.Depth) - 1
}

func clampInt32(v, lo, hi int32) int32 {
	switch {
	case v < lo:
		return lo
	case v > hi:
		return hi
	}
	return v
}

// roundSample rounds a reconstructed sample to the nearest integer, with ties
// going to the even one. A reversible decode produces whole numbers already, so
// this only matters for the irreversible path — but there it matters a lot:
// rounding halves upwards instead moved 497 of a 1024 sample test image by one.
func roundSample(v float32) float64 {
	return math.RoundToEven(float64(v))
}

func floorDiv4Int(x int32) int32 { return x >> 2 }

// decodePart2 is Decode for a codestream with a Part 2 multiple component
// transformation (mct.go): the image is the transform's outputs, which the
// CBD segment declares, and not the codestream components.
func (c *Codestream) decodePart2(ctx context.Context, tiles []*TileData, width, height int) (*Image, error) {
	// The stages of every tile, and what applying them costs, before the
	// image is made: the arithmetic is the sender's to ask for, and held to
	// a limit like everything else it may cost.
	stages := make([][]mctStage, len(tiles))
	var work int64
	for tile, data := range tiles {
		s, err := c.tileStages(tile)
		if err != nil {
			return nil, err
		}
		if s != nil && c.CodingForTile(tile, 0).MCT {
			return nil, errorf("tile %d has both Part 1's component transform and a Part 2 one", tile)
		}
		stages[tile] = s
		tc := data.Components[0]
		work += mctWork(s) * int64(tc.Width()) * int64(tc.Height())
		if work > maxMCTWork {
			return nil, errorf("the multiple component transformation costs more than %d operations, more than this decoder spends", int64(maxMCTWork))
		}
	}

	img := &Image{Width: width, Height: height}
	for _, comp := range c.part2.outputs {
		img.Components = append(img.Components, make([]int32, width*height))
		img.Depths = append(img.Depths, comp.Depth)
		img.Signed = append(img.Signed, comp.Signed)
	}
	for tile, data := range tiles {
		planes, err := c.tilePlanes(ctx, tile, data)
		if err != nil {
			return nil, err
		}
		tc := data.Components[0]
		samples := tc.Width() * tc.Height()
		var outputs [][]float32
		if stages[tile] == nil {
			outputs = c.unstagedOutputs(planes, samples)
		} else if outputs, err = applyStages(stages[tile], planes, samples); err != nil {
			return nil, err
		}
		tiles[tile] = nil

		// The offsets of the last stage already put each output in its range;
		// what is left is rounding and the clamp (G.1.2 for Part 1).
		ox, oy, _, _ := c.componentBounds(0)
		for comp, plane := range outputs {
			lo, hi := sampleRange(c.part2.outputs[comp])
			for y := tc.Y0; y < tc.Y1; y++ {
				if (y-tc.Y0)%synthesisLines == 0 {
					if err := ctxcheck.Poll(ctx); err != nil {
						return nil, err
					}
				}
				row := y - oy
				if row < 0 || row >= height {
					continue
				}
				for x := tc.X0; x < tc.X1; x++ {
					col := x - ox
					if col < 0 || col >= width {
						continue
					}
					v := roundSample(plane[(y-tc.Y0)*tc.Width()+(x-tc.X0)])
					v = math.Max(math.MinInt32, math.Min(math.MaxInt32, v))
					img.Components[comp][row*width+col] = clampInt32(int32(v), lo, hi)
				}
			}
		}
	}
	if err := ctxcheck.Poll(ctx); err != nil {
		return nil, err
	}
	return img, nil
}

// unstagedOutputs maps a tile without stages to the outputs as Part 1 would:
// each codestream component level shifted, any output beyond them zero
// (T.801 J.2).
func (c *Codestream) unstagedOutputs(planes [][]float32, samples int) [][]float32 {
	outputs := make([][]float32, len(c.part2.outputs))
	for i := range outputs {
		outputs[i] = make([]float32, samples)
		if i >= len(planes) {
			continue
		}
		shift := float32(0)
		if !c.Components[i].Signed {
			shift = float32(int32(1) << uint(c.Components[i].Depth-1))
		}
		for k, v := range planes[i] {
			outputs[i][k] = v + shift
		}
	}
	return outputs
}
