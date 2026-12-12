// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"errors"
	"fmt"
)

// Modular mode (ISO/IEC 18181-1 Annex H): integer channels predicted pixel by
// pixel, with the predictor and entropy context chosen by a meta-adaptive
// (MA) decision tree over local properties, and reversible transforms undone
// afterwards.

var errBadTree = errors.New("jpegxl: invalid MA tree")

// Predictors (§H.4.1, Table H.3).
const (
	predZero = iota
	predLeft
	predTop
	predAverage0
	predSelect
	predGradient
	predWeighted
	predTopRight
	predTopLeft
	predLeftLeft
	predAverage1
	predAverage2
	predAverage3
	predAverage4
	numPredictors
)

// MA tree contexts (§H.4.2).
const (
	treeCtxSplitVal = iota
	treeCtxProperty
	treeCtxPredictor
	treeCtxOffset
	treeCtxMulLog
	treeCtxMulBits
	numTreeContexts
)

// numNonrefProperties is the count of properties computed from the channel
// itself (§H.4.3); properties beyond it come from earlier channels, four each.
const numNonrefProperties = 16

// maxTreeSize caps tree nodes, a bound the format leaves to the decoder.
// libjxl allows 2^22 for a frame's global tree; 2^20 (about 40 MiB of
// nodes) is far above what encoders produce and keeps a hostile stream,
// whose symbols may cost no bits at all, from asking for more.
const maxTreeSize = 1 << 20

// maxTreeHeight bounds the depth of a decoded tree, as libjxl does; deeper
// trees are refused rather than walked.
const maxTreeHeight = 2048

// treeNode is one MA tree node. A leaf has property < 0.
type treeNode struct {
	property   int32
	splitVal   int32
	left       int32 // taken when the property exceeds splitVal
	right      int32
	predictor  uint8
	offset     int64
	multiplier int32
	context    int32 // leaf index, the entropy context
}

// readTree reads an MA tree (§H.4.2): its own entropy code over six contexts,
// then nodes breadth first.
func readTree(br *bitReader, sizeLimit int) ([]treeNode, error) {
	code, err := readEntropyCode(br, numTreeContexts)
	if err != nil {
		return nil, err
	}
	// A property histogram that can only say "split" would describe an
	// infinite tree.
	if d := code.degenerate[code.clusterMap[treeCtxProperty]]; d > 0 {
		return nil, errBadTree
	}
	r, err := newEntropyReader(br, code, 0)
	if err != nil {
		return nil, err
	}
	if sizeLimit > maxTreeSize {
		sizeLimit = maxTreeSize
	}
	var tree []treeNode
	var heights []int
	leaves := int32(0)
	toDecode := 1
	heights = append(heights, 0)
	for toDecode > 0 {
		if br.err != nil {
			return nil, br.err
		}
		if len(tree) > sizeLimit {
			return nil, fmt.Errorf("jpegxl: MA tree exceeds %d nodes", sizeLimit)
		}
		toDecode--
		h := heights[len(tree)]
		if h > maxTreeHeight {
			return nil, errBadTree
		}
		prop := r.read(treeCtxProperty)
		if prop > 256 {
			return nil, errBadTree
		}
		if prop == 0 {
			pred := r.read(treeCtxPredictor)
			if pred >= numPredictors {
				return nil, errBadTree
			}
			off := unpackSigned64(r.read(treeCtxOffset))
			mulLog := r.read(treeCtxMulLog)
			if mulLog >= 31 {
				return nil, errBadTree
			}
			mulBits := r.read(treeCtxMulBits)
			if mulBits >= (1<<(31-mulLog))-1 {
				return nil, errBadTree
			}
			tree = append(tree, treeNode{
				property: -1, predictor: uint8(pred), offset: off,
				multiplier: int32((mulBits + 1) << mulLog), context: leaves,
			})
			leaves++
			continue
		}
		split := unpackSigned(r.read(treeCtxSplitVal))
		n := int32(len(tree))
		tree = append(tree, treeNode{
			property: int32(prop) - 1, splitVal: split,
			left: n + int32(toDecode) + 1, right: n + int32(toDecode) + 2,
		})
		heights = append(heights, h+1, h+1)
		toDecode += 2
	}
	if err := r.finish(); err != nil {
		return nil, err
	}
	return tree, nil
}

// channel is one modular channel.
type channel struct {
	w, h           int
	hshift, vshift int
	pix            []int32
}

func (c *channel) alloc() {
	if c.pix == nil {
		c.pix = make([]int32, c.w*c.h)
	}
}

// modularImage is a set of channels, the first nbMeta of them meta channels
// (palettes), with the transforms still to undo.
type modularImage struct {
	channels   []*channel
	nbMeta     int
	bitDepth   int
	transforms []transform
	wp         wpHeader
}

// transform is one Transform bundle (§H.6).
type transform struct {
	id        uint32 // 0 RCT, 1 Palette, 2 Squeeze
	beginC    int
	rctType   uint32
	numC      int
	nbColors  int
	nbDeltas  int
	predictor uint8
	squeezes  []squeezeParams
}

type squeezeParams struct {
	horizontal bool
	inPlace    bool
	beginC     int
	numC       int
}

// maxChannels bounds the channel count transforms may produce.
const maxChannels = 1 << 12

func readTransform(br *bitReader) (transform, error) {
	var t transform
	t.id = br.readU32(val(0), val(1), val(2), val(3))
	if t.id == 3 {
		return t, errors.New("jpegxl: invalid transform")
	}
	if t.id == 0 || t.id == 1 {
		t.beginC = int(br.readU32(bitsD(3), bitsOff(6, 8), bitsOff(10, 72), bitsOff(13, 1096)))
	}
	switch t.id {
	case 0:
		t.rctType = br.readU32(val(6), bitsD(2), bitsOff(4, 2), bitsOff(6, 10))
		if t.rctType >= 42 {
			return t, errors.New("jpegxl: invalid RCT type")
		}
	case 1:
		t.numC = int(br.readU32(val(1), val(3), val(4), bitsOff(13, 1)))
		t.nbColors = int(br.readU32(bitsOff(8, 0), bitsOff(10, 256), bitsOff(12, 1280), bitsOff(16, 5376)))
		t.nbDeltas = int(br.readU32(val(0), bitsOff(8, 1), bitsOff(10, 257), bitsOff(16, 1281)))
		t.predictor = uint8(br.readBits(4))
		if t.predictor >= numPredictors {
			return t, errors.New("jpegxl: invalid palette predictor")
		}
	case 2:
		n := int(br.readU32(val(0), bitsOff(4, 1), bitsOff(6, 9), bitsOff(8, 41)))
		t.squeezes = make([]squeezeParams, n)
		for i := range t.squeezes {
			s := &t.squeezes[i]
			s.horizontal = br.readBool()
			s.inPlace = br.readBool()
			s.beginC = int(br.readU32(bitsD(3), bitsOff(6, 8), bitsOff(10, 72), bitsOff(13, 1096)))
			s.numC = int(br.readU32(val(1), val(2), val(3), bitsOff(4, 4)))
		}
	}
	return t, br.err
}

// groupHeader is the ModularHeader of a stream (§H.2).
type groupHeader struct {
	useGlobalTree bool
	wp            wpHeader
	transforms    []transform
}

func readGroupHeader(br *bitReader) (*groupHeader, error) {
	g := &groupHeader{}
	g.useGlobalTree = br.readBool()
	g.wp = readWPHeader(br)
	n := br.readU32(val(0), val(1), bitsOff(4, 2), bitsOff(8, 18))
	g.transforms = make([]transform, 0, min(int(n), 64))
	for i := uint32(0); i < n; i++ {
		t, err := readTransform(br)
		if err != nil {
			return nil, err
		}
		g.transforms = append(g.transforms, t)
	}
	return g, br.err
}

// globalTree is the tree and code a frame's LfGlobal may provide for every
// stream to share.
type globalTree struct {
	tree []treeNode
	code *entropyCode
	// quantized is set once a stream of the frame is decoded with a tree
	// whose leaves multiply residuals by more than 1 (H.4): its samples
	// may not be the ones the encoder was given.
	quantized bool
}

// quantizes reports whether a tree has a leaf with a multiplier above 1.
func quantizes(tree []treeNode) bool {
	for i := range tree {
		if tree[i].property < 0 && tree[i].multiplier != 1 {
			return true
		}
	}
	return false
}

// streamOptions limit which channels a stream decodes: those not larger than
// maxChanSize in either dimension, the rest being left for the groups.
type streamOptions struct {
	maxChanSize int // 0 = no limit
}

// decodeModular decodes one modular stream into img (§H.2): the header, then
// transforms' effect on the channel list, then the channel data. It returns
// the header so the caller can keep the transforms for later.
func decodeModular(br *bitReader, img *modularImage, streamID int, opt streamOptions, global *globalTree, pixelBudget uint64) (*groupHeader, error) {
	if len(img.channels) == 0 {
		return &groupHeader{wp: defaultWPHeader()}, nil
	}
	gh, err := readGroupHeader(br)
	if err != nil {
		return nil, err
	}
	img.wp = gh.wp
	for i := range gh.transforms {
		if err := metaApply(img, &gh.transforms[i]); err != nil {
			return nil, err
		}
	}
	img.transforms = gh.transforms
	// Transforms change the channel list; bound what decoding is about to
	// allocate before allocating it.
	var total uint64
	for _, c := range img.channels {
		total += uint64(c.w) * uint64(c.h)
	}
	if total > pixelBudget {
		return nil, fmt.Errorf("jpegxl: modular stream needs %d samples, more than the image allows", total)
	}
	n := len(img.channels)
	distMul := 0
	decodeCount := 0
	for i := 0; i < n; i++ {
		c := img.channels[i]
		if c.w == 0 || c.h == 0 {
			continue
		}
		if i >= img.nbMeta && opt.maxChanSize > 0 && (c.w > opt.maxChanSize || c.h > opt.maxChanSize) {
			break
		}
		if c.w > distMul {
			distMul = c.w
		}
		decodeCount++
	}
	if decodeCount == 0 {
		return gh, nil
	}
	var tree []treeNode
	var code *entropyCode
	if gh.useGlobalTree {
		if global == nil || len(global.tree) == 0 {
			return nil, errors.New("jpegxl: stream asks for a global MA tree that was not sent")
		}
		tree, code = global.tree, global.code
	} else {
		limit := uint64(1024)
		for i := 0; i < n; i++ {
			c := img.channels[i]
			if i >= img.nbMeta && opt.maxChanSize > 0 && (c.w > opt.maxChanSize || c.h > opt.maxChanSize) {
				break
			}
			limit += uint64(c.w) * uint64(c.h)
		}
		if limit > 1<<20 {
			limit = 1 << 20
		}
		if tree, err = readTree(br, int(limit)); err != nil {
			return nil, err
		}
		if code, err = readEntropyCode(br, (len(tree)+1)/2); err != nil {
			return nil, err
		}
	}
	if global != nil && quantizes(tree) {
		global.quantized = true
	}
	r, err := newEntropyReader(br, code, distMul)
	if err != nil {
		return nil, err
	}
	for i := 0; i < n; i++ {
		c := img.channels[i]
		if c.w == 0 || c.h == 0 {
			continue
		}
		if i >= img.nbMeta && opt.maxChanSize > 0 && (c.w > opt.maxChanSize || c.h > opt.maxChanSize) {
			break
		}
		if err := decodeChannel(br, r, tree, &gh.wp, img, i, streamID); err != nil {
			return nil, err
		}
		if br.err != nil {
			return nil, br.err
		}
	}
	if err := r.finish(); err != nil {
		return nil, err
	}
	return gh, nil
}

// leafFor walks the tree for the given properties.
func leafFor(tree []treeNode, props []int32) *treeNode {
	i := int32(0)
	for {
		nd := &tree[i]
		if nd.property < 0 {
			return nd
		}
		if props[nd.property] > nd.splitVal {
			i = nd.left
		} else {
			i = nd.right
		}
	}
}

// filteredTree resolves the decisions on the two static properties (channel
// and stream) once per channel, and reports what the remaining tree uses.
// It returns the subtree as a fresh slice so walking it per pixel is cheap.
func filterTree(tree []treeNode, chanIdx, streamID int32) (out []treeNode, numProps int, usesWP bool) {
	static := [2]int32{chanIdx, streamID}
	numProps = numNonrefProperties
	resolve := func(i int32) int32 {
		for tree[i].property >= 0 && tree[i].property < 2 {
			if static[tree[i].property] > tree[i].splitVal {
				i = tree[i].left
			} else {
				i = tree[i].right
			}
		}
		return i
	}
	// Breadth-first copy so children keep consecutive positions.
	queue := []int32{resolve(0)}
	for qi := 0; qi < len(queue); qi++ {
		nd := tree[queue[qi]]
		if nd.property < 0 {
			if nd.predictor == predWeighted {
				usesWP = true
			}
			out = append(out, nd)
			continue
		}
		if nd.property == 15 {
			usesWP = true
		}
		if int(nd.property)+1 > numProps {
			numProps = int(nd.property) + 1
		}
		l := resolve(nd.left)
		rr := resolve(nd.right)
		nd.left = int32(len(queue))
		queue = append(queue, l)
		nd.right = int32(len(queue))
		queue = append(queue, rr)
		out = append(out, nd)
	}
	if numProps > numNonrefProperties {
		numProps = (numProps-numNonrefProperties+3)/4*4 + numNonrefProperties
	}
	return out, numProps, usesWP
}

func clampedGradient(left, top, topleft int64) int64 {
	mn, mx := min(left, top), max(left, top)
	g := left + top - topleft
	if g < mn {
		return mn
	}
	if g > mx {
		return mx
	}
	return g
}

// predictOne evaluates a predictor (§H.4.1).
func predictOne(p uint8, left, top, toptop, topleft, topright, leftleft, toprightright, wp int64) int64 {
	switch p {
	case predZero:
		return 0
	case predLeft:
		return left
	case predTop:
		return top
	case predSelect:
		g := left + top - topleft
		if abs64(g-left) < abs64(g-top) {
			return left
		}
		return top
	case predGradient:
		return clampedGradient(left, top, topleft)
	case predWeighted:
		return wp
	case predTopRight:
		return topright
	case predTopLeft:
		return topleft
	case predLeftLeft:
		return leftleft
	case predAverage0:
		return (left + top) / 2
	case predAverage1:
		return (left + topleft) / 2
	case predAverage2:
		return (topleft + top) / 2
	case predAverage3:
		return (top + topright) / 2
	case predAverage4:
		return (6*top - 2*toptop + 7*left + leftleft + toprightright + 3*topright + 8) / 16
	}
	return 0
}

// neighbors returns the causal neighborhood of (x, y) with the edge rules of
// §H.4.1: missing neighbors fall back to ones that exist.
func neighbors(pix []int32, w, x, y int) (left, top, toptop, topleft, topright, leftleft, toprightright int64) {
	row := pix[y*w:]
	switch {
	case x > 0:
		left = int64(row[x-1])
	case y > 0:
		left = int64(pix[(y-1)*w+x])
	}
	if y > 0 {
		prev := pix[(y-1)*w:]
		top = int64(prev[x])
		if x > 0 {
			topleft = int64(prev[x-1])
		} else {
			topleft = left
		}
		if x+1 < w {
			topright = int64(prev[x+1])
		} else {
			topright = top
		}
		if x+2 < w {
			toprightright = int64(prev[x+2])
		} else {
			toprightright = topright
		}
	} else {
		top, topleft, topright, toprightright = left, left, left, left
	}
	if x > 1 {
		leftleft = int64(row[x-2])
	} else {
		leftleft = left
	}
	if y > 1 {
		toptop = int64(pix[(y-2)*w+x])
	} else {
		toptop = top
	}
	return
}

// decodeChannel decodes channel ci of img.
func decodeChannel(br *bitReader, r *entropyReader, fullTree []treeNode, wph *wpHeader, img *modularImage, ci, streamID int) error {
	c := img.channels[ci]
	c.alloc()
	w, h := c.w, c.h
	tree, numProps, usesWP := filterTree(fullTree, int32(ci), int32(streamID))
	pix := c.pix

	// The common single-leaf cases need no properties.
	if len(tree) == 1 {
		lf := &tree[0]
		ctx := int(lf.context)
		mul := int64(lf.multiplier)
		switch lf.predictor {
		case predZero:
			if v, ok := r.singleValue(ctx); ok {
				p := int32(unpackSigned64(v)*mul + lf.offset)
				for i := range pix {
					pix[i] = p
				}
				return nil
			}
			for i := range pix {
				pix[i] = int32(unpackSigned64(r.read(ctx))*mul + lf.offset)
			}
			return br.err
		case predGradient:
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					var left, top, topleft int64
					switch {
					case x > 0:
						left = int64(pix[y*w+x-1])
					case y > 0:
						left = int64(pix[(y-1)*w+x])
					}
					if y > 0 {
						top = int64(pix[(y-1)*w+x])
						if x > 0 {
							topleft = int64(pix[(y-1)*w+x-1])
						} else {
							topleft = left
						}
					} else {
						top, topleft = left, left
					}
					g := clampedGradient(left, top, topleft)
					pix[y*w+x] = int32(unpackSigned64(r.read(ctx))*mul + lf.offset + g)
				}
				if br.err != nil {
					return br.err
				}
			}
			return nil
		}
	}

	props := make([]int32, numProps)
	props[0] = int32(ci)
	props[1] = int32(streamID)
	numRef := numProps - numNonrefProperties
	var refs []int32 // per x, numRef values
	var refChans []*channel
	if numRef > 0 {
		refs = make([]int32, w*numRef)
		// Earlier channels of the same size and shift, nearest first.
		for j := ci - 1; j >= 0 && len(refChans)*4 < numRef; j-- {
			o := img.channels[j]
			if o.w != c.w || o.h != c.h || o.hshift != c.hshift || o.vshift != c.vshift {
				continue
			}
			refChans = append(refChans, o)
		}
	}
	var wp *wpState
	if usesWP {
		wp = newWPState(wph, w)
	}
	for y := 0; y < h; y++ {
		props[2] = int32(y)
		props[9] = 0
		if numRef > 0 {
			for i := range refs {
				refs[i] = 0
			}
			for k, o := range refChans {
				for x := 0; x < w; x++ {
					v := int64(o.pix[y*w+x])
					var vleft, vtop, vtopleft int64
					if x > 0 {
						vleft = int64(o.pix[y*w+x-1])
					}
					if y > 0 {
						vtop = int64(o.pix[(y-1)*w+x])
					} else {
						vtop = vleft
					}
					if x > 0 && y > 0 {
						vtopleft = int64(o.pix[(y-1)*w+x-1])
					} else {
						vtopleft = vleft
					}
					pred := clampedGradient(vleft, vtop, vtopleft)
					base := x*numRef + k*4
					refs[base] = int32(abs64(v))
					refs[base+1] = int32(v)
					refs[base+2] = int32(abs64(v - pred))
					refs[base+3] = int32(v - pred)
				}
			}
		}
		for x := 0; x < w; x++ {
			left, top, toptop, topleft, topright, leftleft, toprightright := neighbors(pix, w, x, y)
			props[3] = int32(x)
			props[4] = int32(abs64(top))
			props[5] = int32(abs64(left))
			props[6] = int32(top)
			props[7] = int32(left)
			// Property 8 is left less the previous pixel's gradient
			// estimate, which is property 9 still holding its old value.
			props[8] = int32(left - int64(props[9]))
			props[9] = int32(left + top - topleft)
			props[10] = int32(left - topleft)
			props[11] = int32(topleft - top)
			props[12] = int32(top - topright)
			props[13] = int32(top - toptop)
			props[14] = int32(left - leftleft)
			var wpPred int64
			if wp != nil {
				var maxErr int64
				wpPred, maxErr = wp.predict(x, y, top, left, topright, topleft, toptop)
				props[15] = int32(maxErr)
			}
			if numRef > 0 {
				copy(props[numNonrefProperties:], refs[x*numRef:(x+1)*numRef])
			}
			lf := leafFor(tree, props)
			guess := lf.offset + predictOne(lf.predictor, left, top, toptop, topleft, topright, leftleft, toprightright, wpPred)
			v := int32(unpackSigned64(r.read(int(lf.context)))*int64(lf.multiplier) + guess)
			pix[y*w+x] = v
			if wp != nil {
				wp.update(v, x, y)
			}
		}
		if br.err != nil {
			return br.err
		}
	}
	return nil
}
