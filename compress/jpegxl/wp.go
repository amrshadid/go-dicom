// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

// The self-correcting ("weighted") predictor of ISO/IEC 18181-1 §H.3: four
// sub-predictors whose recent errors set their weights. Its arithmetic is
// integer and normative, down to the rounding, because the encoder ran the
// same computation to produce the residuals.

// wpHeader is the WPHeader bundle (§H.3.1).
type wpHeader struct {
	p1C, p2C, p3Ca, p3Cb, p3Cc, p3Cd, p3Ce int64
	w                                      [4]uint32
}

func defaultWPHeader() wpHeader {
	return wpHeader{p1C: 16, p2C: 10, p3Ca: 7, p3Cb: 7, p3Cc: 7, w: [4]uint32{13, 12, 12, 12}}
}

func readWPHeader(br *bitReader) wpHeader {
	if br.readBool() {
		return defaultWPHeader()
	}
	var h wpHeader
	for _, p := range []*int64{&h.p1C, &h.p2C, &h.p3Ca, &h.p3Cb, &h.p3Cc, &h.p3Cd, &h.p3Ce} {
		*p = int64(br.readBits(5))
	}
	for i := range h.w {
		h.w[i] = br.readBits(4)
	}
	return h
}

// wpDivLookup[i] is 2^24 / (i+1), rounded down.
var wpDivLookup = func() [64]uint32 {
	var t [64]uint32
	for i := range t {
		t[i] = (1 << 24) / uint32(i+1)
	}
	return t
}()

const wpExtraBits = 3
const wpRound = (1<<wpExtraBits)>>1 - 1

// wpState carries the per-channel state: two rows of errors for each
// sub-predictor and of the overall error.
type wpState struct {
	h          *wpHeader
	xsize      int
	predErrors [4][]uint32
	errors     []int32
	prediction [4]int64
	pred       int64
}

func newWPState(h *wpHeader, xsize int) *wpState {
	s := &wpState{h: h, xsize: xsize}
	for i := range s.predErrors {
		s.predErrors[i] = make([]uint32, (xsize+2)*2)
	}
	s.errors = make([]int32, (xsize+2)*2)
	return s
}

func floorLog2(x uint64) int {
	n := -1
	for x != 0 {
		x >>= 1
		n++
	}
	return n
}

func wpErrorWeight(x uint64, maxweight uint32) uint32 {
	shift := floorLog2(x+1) - 5
	if shift < 0 {
		shift = 0
	}
	return 4 + ((maxweight * wpDivLookup[x>>uint(shift)]) >> uint(shift))
}

func wpWeightedAverage(p *[4]int64, w [4]uint32) int64 {
	var sum uint32
	for _, v := range w {
		sum += v
	}
	logw := floorLog2(uint64(sum))
	sum = 0
	for i := range w {
		w[i] >>= uint(logw - 4)
		sum += w[i]
	}
	acc := int64(sum>>1) - 1
	for i := range w {
		acc += p[i] * int64(w[i])
	}
	return (acc * int64(wpDivLookup[sum-1])) >> 24
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// predict returns the prediction for (x, y) and, through maxErr, the
// property §H.3 defines from the neighboring errors.
func (s *wpState) predict(x, y int, n, w, ne, nw, nn int64) (pred int64, maxErr int64) {
	xsize := s.xsize
	cur, prev := xsize+2, 0
	if y&1 != 0 {
		cur, prev = 0, xsize+2
	}
	posN := prev + x
	posNE, posNW := posN, posN
	if x < xsize-1 {
		posNE = posN + 1
	}
	if x > 0 {
		posNW = posN - 1
	}
	var weights [4]uint32
	for i := range weights {
		e := uint64(s.predErrors[i][posN] + s.predErrors[i][posNE] + s.predErrors[i][posNW])
		weights[i] = wpErrorWeight(e, s.h.w[i])
	}
	n <<= wpExtraBits
	w <<= wpExtraBits
	ne <<= wpExtraBits
	nw <<= wpExtraBits
	nn <<= wpExtraBits
	var teW int64
	if x > 0 {
		teW = int64(s.errors[cur+x-1])
	}
	teN := int64(s.errors[posN])
	teNW := int64(s.errors[posNW])
	teNE := int64(s.errors[posNE])
	sumWN := teN + teW
	maxErr = teW
	if abs64(teN) > abs64(maxErr) {
		maxErr = teN
	}
	if abs64(teNW) > abs64(maxErr) {
		maxErr = teNW
	}
	if abs64(teNE) > abs64(maxErr) {
		maxErr = teNE
	}
	h := s.h
	s.prediction[0] = w + ne - n
	s.prediction[1] = n - (((sumWN + teNE) * h.p1C) >> 5)
	s.prediction[2] = w - (((sumWN + teNW) * h.p2C) >> 5)
	s.prediction[3] = n - ((teNW*h.p3Ca + teN*h.p3Cb + teNE*h.p3Cc + (nn-n)*h.p3Cd + (nw-w)*h.p3Ce) >> 5)
	s.pred = wpWeightedAverage(&s.prediction, weights)
	// When the neighboring errors disagree in sign the prediction is used
	// as is; otherwise it is clamped to the range of W, NE and N.
	if ((teN ^ teW) | (teN ^ teNW)) > 0 {
		return (s.pred + wpRound) >> wpExtraBits, maxErr
	}
	mx := max(w, ne, n)
	mn := min(w, ne, n)
	s.pred = max(mn, min(mx, s.pred))
	return (s.pred + wpRound) >> wpExtraBits, maxErr
}

// update records the decoded value's errors.
func (s *wpState) update(v int32, x, y int) {
	xsize := s.xsize
	cur, prev := xsize+2, 0
	if y&1 != 0 {
		cur, prev = 0, xsize+2
	}
	val := int64(v) << wpExtraBits
	s.errors[cur+x] = int32(s.pred - val)
	for i := range s.prediction {
		e := uint32((abs64(s.prediction[i]-val) + wpRound) >> wpExtraBits)
		s.predErrors[i][cur+x] = e
		s.predErrors[i][prev+x+1] += e
	}
}
