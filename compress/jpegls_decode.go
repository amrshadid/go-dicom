package compress

import (
	"context"
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/internal/ctxcheck"
)

// maxJPEGLSTrailingSlack is how many bytes past the end of the entropy-coded
// data a valid frame may appear to need.
//
// It is larger than the equivalent for lossless JPEG because this reader keeps a
// 64-bit window: it fetches up to eight bytes beyond what it has consumed, so a
// frame that ends exactly on its last needed bit still reports an overrun. Two
// more cover the EOI marker the scan runs up against.
const maxJPEGLSTrailingSlack = 10

// maxJPEGLSUnreadBytes is how many whole bytes of a scan's entropy-coded data
// may follow the last bit its samples needed.
//
// One: an encoder whose last byte is 0xFF must follow it with a byte of
// stuffing, and that byte carries no sample. More than that means
// the decoder finished the image while the encoder was still coding it: the two
// disagreed about a parameter, and every sample after the point where they
// parted is wrong though the frame decoded. CharLS and dcmtk refuse such a scan
// too. Every JPEG-LS frame in the pydicom corpus and in CharLS's conformance
// set ends with none.
const maxJPEGLSUnreadBytes = 1

// maxJPEGLSExpansion bounds how many samples a frame of the given compressed
// size may declare.
//
// A flat region costs a few bits per run rather than per sample, so the ratio
// has to be generous — 4096 samples per byte is far past what any encoder
// achieves on real data. The floor keeps small legitimate frames from being
// refused because their headers are a large fraction of their size.
func maxJPEGLSExpansion(compressed int) int {
	const (
		ratio = 4096
		floor = 1 << 20
	)
	if compressed > maxJPEGLSSamples/ratio {
		return maxJPEGLSSamples
	}
	if n := compressed * ratio; n > floor {
		return n
	}
	return floor
}

// jpeglsScan describes one scan's coding options, from its SOS header.
type jpeglsScan struct {
	components []int // indices into the frame's component list
	near       int
	interleave int // 0 none, 1 line, 2 sample
	pointTrans int

	// tables holds, beside each entry of components, the mapping table its
	// samples are passed through (Tm in T.87 C.2.3), zero for none.
	tables []int
}

// jpeglsMappingTable is one table an LSE segment of type 2 starts and type 3
// segments continue (T.87 C.2.4.1.2 and C.2.4.1.3): width is Wt, the bytes in
// an entry, and entries the values in order of the index that selects them.
type jpeglsMappingTable struct {
	width   int
	entries []int32
}

// decodeJPEGLSContext parses a JPEG-LS stream and decodes its scans under
// ctx, looked at before each line.
func decodeJPEGLSContext(ctx context.Context, data []byte) (*jpeglsImage, error) {
	check := ctxcheck.New(ctx)
	if len(data) < 2 || data[0] != 0xFF || data[1] != markerSOI {
		return nil, fmt.Errorf("%w: missing SOI", errNotJPEGLS)
	}

	var (
		img       *jpeglsImage
		compIDs   []byte
		params    jpeglsParams
		haveFrame bool
		scans     int
		pos       = 2

		// restartInterval is Ri of the last DRI segment, in lines; zero is
		// none. A DRI holds for every scan after it until another replaces it.
		restartInterval int

		// tables are the mapping tables the LSE segments defined, by TID.
		tables map[int]*jpeglsMappingTable
	)

	for pos+1 < len(data) {
		if data[pos] != 0xFF {
			pos++
			continue
		}
		marker := data[pos+1]
		pos += 2

		switch marker {
		case 0xFF:
			pos--
			continue
		case markerSOI, markerEOI, markerTEM:
			continue
		}
		if marker >= markerRST0 && marker <= markerRST7 {
			continue
		}

		if pos+2 > len(data) {
			return nil, fmt.Errorf("jpegls: segment 0x%02X has no length", marker)
		}
		segLen := int(binary.BigEndian.Uint16(data[pos:]))
		if segLen < 2 || pos+segLen > len(data) {
			return nil, fmt.Errorf("jpegls: segment 0x%02X declares %d bytes, %d remain",
				marker, segLen, len(data)-pos)
		}
		body := data[pos+2 : pos+segLen]

		switch marker {
		case markerSOF55:
			// One frame header to an image, as in T.81 B.2. A second would
			// size the image again after its size was held to the data
			// set's (see jpegFrameHeader).
			if haveFrame {
				return nil, fmt.Errorf("jpegls: a second frame header")
			}
			var err error
			if img, compIDs, err = parseJPEGLSFrameHeader(body, data); err != nil {
				return nil, err
			}
			params.maxVal = (1 << img.precision) - 1
			haveFrame = true
			pos += segLen

		case markerSOF0, markerSOF1, markerSOF3, markerSOF5, markerSOF7:
			return nil, fmt.Errorf("%w: frame marker 0x%02X is not JPEG-LS (SOF55)", errNotJPEGLS, marker)

		case markerLSE:
			if err := parseLSE(body, &params, &tables); err != nil {
				return nil, err
			}
			pos += segLen

		case markerDRI:
			ri, err := parseJPEGLSRestartInterval(body)
			if err != nil {
				return nil, err
			}
			restartInterval = ri
			pos += segLen

		case markerSOS:
			if !haveFrame {
				return nil, fmt.Errorf("jpegls: scan before any frame header")
			}
			scan, err := parseJPEGLSScanHeader(body, compIDs)
			if err != nil {
				return nil, err
			}
			if scan.pointTrans != 0 {
				// T.87 does use Pt, but only for near-lossless coding of fewer
				// bits; the decoder would have to scale the result back, and no
				// encoder this package has met writes it.
				return nil, fmt.Errorf("jpegls: the scan has point transform %d (T.87 C.2.3), which this decoder does not apply",
					scan.pointTrans)
			}

			scanParams := params
			scanParams.near = scan.near
			if err := scanParams.computeDefaults(); err != nil {
				return nil, err
			}

			consumed, err := decodeJPEGLSScan(check, img, scan, &scanParams, data[pos+segLen:], restartInterval)
			if err != nil {
				return nil, nameLegacyThresholds(err, params, scanParams, img.precision)
			}
			if err := applyJPEGLSMappingTables(img, scan, tables); err != nil {
				return nil, err
			}
			scans++
			pos += segLen + consumed

		default:
			pos += segLen
		}
	}

	if img == nil {
		return nil, fmt.Errorf("%w: no SOF55 frame header", errNotJPEGLS)
	}
	if scans == 0 {
		return nil, fmt.Errorf("jpegls: frame carries no scan")
	}
	return img, nil
}

// parseJPEGLSFrameHeader reads SOF55, which has the same shape as any SOF.
func parseJPEGLSFrameHeader(body, stream []byte) (*jpeglsImage, []byte, error) {
	if len(body) < 6 {
		return nil, nil, fmt.Errorf("jpegls: SOF55 header is %d bytes, want at least 6", len(body))
	}

	precision := int(body[0])
	height := int(binary.BigEndian.Uint16(body[1:]))
	width := int(binary.BigEndian.Uint16(body[3:]))
	numComponents := int(body[5])

	if precision < 2 || precision > 16 {
		return nil, nil, fmt.Errorf("jpegls: precision %d is outside the 2..16 the standard allows", precision)
	}
	if width == 0 || height == 0 {
		return nil, nil, fmt.Errorf("jpegls: frame is %dx%d", width, height)
	}
	if numComponents == 0 {
		return nil, nil, fmt.Errorf("jpegls: frame declares no components")
	}
	// In 64 bits: two 16-bit dimensions multiply past a 32-bit int, and the
	// product that wraps passes for a small one (#258).
	if int64(width)*int64(height) > int64(maxJPEGLSSamples/numComponents) {
		return nil, nil, fmt.Errorf("jpegls: frame of %dx%d with %d components is too large to decode",
			width, height, numComponents)
	}
	// A frame also has to be plausible for the data behind it. JPEG-LS run mode
	// compresses a flat image very hard, but not without limit, and a header is
	// attacker-controlled: without this a handful of bytes can claim millions of
	// samples, which are allocated and walked before the missing entropy data is
	// noticed. The same reasoning bounds inflation in the deflate path.
	if samples := width * height * numComponents; samples > maxJPEGLSExpansion(len(stream)) {
		return nil, nil, fmt.Errorf("jpegls: frame of %dx%d with %d components declares %d samples, "+
			"more than %d bytes of data could hold", width, height, numComponents, samples, len(stream))
	}
	if len(body) < 6+numComponents*3 {
		return nil, nil, fmt.Errorf("jpegls: SOF55 declares %d components but carries %d bytes",
			numComponents, len(body)-6)
	}

	img := &jpeglsImage{width: width, height: height, precision: precision}
	ids := make([]byte, numComponents)
	for i := 0; i < numComponents; i++ {
		off := 6 + i*3
		ids[i] = body[off]
		h := int(body[off+1] >> 4)
		v := int(body[off+1] & 0x0F)
		if h != 1 || v != 1 {
			return nil, nil, fmt.Errorf("jpegls: component %d has sampling factors %dx%d, "+
				"only 1x1 is supported", i, h, v)
		}
		img.planes = append(img.planes, make([]int32, width*height))
	}
	return img, ids, nil
}

// parseJPEGLSRestartInterval reads a DRI segment, T.87 C.2.5. JPEG-LS lets Ri
// be 16, 24 or 32 bits, told apart by the segment's length, where T.81 has
// only 16; CharLS and libjpeg read all three. An interval longer than any
// frame can be tall restarts nothing, so it is held at that, which keeps a
// 32-bit value from wrapping an int where int is 32 bits.
func parseJPEGLSRestartInterval(body []byte) (int, error) {
	if len(body) < 2 || len(body) > 4 {
		return 0, fmt.Errorf("jpegls: DRI segment carries %d bytes; T.87 C.2.5 gives Ri 2, 3 or 4", len(body))
	}
	var ri uint32
	for _, b := range body {
		ri = ri<<8 | uint32(b)
	}
	if ri > 1<<16 {
		ri = 1 << 16
	}
	return int(ri), nil
}

// parseLSE reads a preset parameters segment into params. A zero field is left
// zero, which computeDefaults reads as "use the default" (T.87 C.2.4.1.1), and
// computeDefaults is also where the values are checked, because their range
// depends on the NEAR of the scan they are used in.
func parseLSE(body []byte, params *jpeglsParams, tables *map[int]*jpeglsMappingTable) error {
	if len(body) < 1 {
		return fmt.Errorf("jpegls: empty LSE segment")
	}
	switch body[0] {
	case 1:
		// Coding parameters, below.
	case 2, 3:
		return parseLSEMappingTable(body, tables)
	default:
		// Type 4 sets the image size beyond 65535 (T.87 Amendment), which the
		// frame header check refuses anyway; other types are unknown.
		return nil
	}
	if len(body) < 11 {
		return fmt.Errorf("jpegls: LSE type 1 is %d bytes, want 11", len(body))
	}

	maxVal := int(binary.BigEndian.Uint16(body[1:]))
	t1 := int(binary.BigEndian.Uint16(body[3:]))
	t2 := int(binary.BigEndian.Uint16(body[5:]))
	t3 := int(binary.BigEndian.Uint16(body[7:]))
	reset := int(binary.BigEndian.Uint16(body[9:]))

	if maxVal > 0 {
		params.maxVal = maxVal
	}
	params.t1, params.t2, params.t3, params.reset = t1, t2, t3, reset
	return nil
}

// parseLSEMappingTable reads an LSE segment of type 2, which starts mapping
// table TID with entries Wt bytes wide (T.87 C.2.4.1.2), or of type 3, which
// adds entries to a table already started (C.2.4.1.3).
//
// Entries of one or two bytes are kept. A wider entry maps one index to
// several values, such as an RGB triple for a palette image; that would change
// the number of samples a pixel has from what the data set declares, so it is
// refused rather than cut down.
func parseLSEMappingTable(body []byte, tables *map[int]*jpeglsMappingTable) error {
	id := int(body[0])
	if len(body) < 2 {
		return fmt.Errorf("jpegls: LSE type %d is %d bytes, too short for a table ID", id, len(body))
	}
	tid := int(body[1])
	if tid == 0 {
		return fmt.Errorf("jpegls: LSE type %d names mapping table 0, which T.87 C.2.4.1.2 reserves", id)
	}
	if *tables == nil {
		*tables = map[int]*jpeglsMappingTable{}
	}

	var (
		t    *jpeglsMappingTable
		data []byte
	)
	if id == 2 {
		if len(body) < 3 {
			return fmt.Errorf("jpegls: LSE type 2 for table %d has no entry width", tid)
		}
		w := int(body[2])
		if w < 1 || w > 2 {
			return fmt.Errorf("jpegls: mapping table %d has %d-byte entries; entries of one or two bytes are applied",
				tid, w)
		}
		t = &jpeglsMappingTable{width: w}
		(*tables)[tid] = t
		data = body[3:]
	} else {
		t = (*tables)[tid]
		if t == nil {
			return fmt.Errorf("jpegls: LSE type 3 continues mapping table %d, which no type 2 started", tid)
		}
		data = body[2:]
	}
	if len(data)%t.width != 0 {
		return fmt.Errorf("jpegls: mapping table %d has %d bytes of entries, not a whole number of %d-byte entries",
			tid, len(data), t.width)
	}
	for i := 0; i < len(data); i += t.width {
		if t.width == 1 {
			t.entries = append(t.entries, int32(data[i]))
		} else {
			t.entries = append(t.entries, int32(binary.BigEndian.Uint16(data[i:])))
		}
	}
	return nil
}

// applyJPEGLSMappingTables replaces each sample of a component the scan maps
// with the entry of its table that the sample selects (T.87 C.2.3, Tm), so the
// image holds the values the encoder mapped from rather than the indices.
func applyJPEGLSMappingTables(img *jpeglsImage, scan *jpeglsScan, tables map[int]*jpeglsMappingTable) error {
	for i, tid := range scan.tables {
		if tid == 0 {
			continue
		}
		t := tables[tid]
		if t == nil {
			return fmt.Errorf("jpegls: scan maps a component through table %d, which no LSE segment defined", tid)
		}
		if t.width*8 > img.precision && img.precision <= 8 {
			// The output keeps the frame's sample size; a two-byte entry in a
			// one-byte image would be cut.
			return fmt.Errorf("jpegls: mapping table %d has %d-byte entries for %d-bit samples",
				tid, t.width, img.precision)
		}
		plane := img.planes[scan.components[i]]
		for j, v := range plane {
			if int(v) >= len(t.entries) {
				return fmt.Errorf("jpegls: sample %d selects entry %d of mapping table %d, which has %d",
					j, v, tid, len(t.entries))
			}
			plane[j] = t.entries[v]
		}
	}
	return nil
}

// nameLegacyThresholds adds to a scan's decoding error the one known cause that
// is not damage: a frame coded by CharLS before 2.1, which dcmtk bundles, with
// the default thresholds that CharLS computed differently from T.87 at 6 and 7
// bits. Such a frame is a valid stream for other thresholds, so it fails here
// partway or ends with data left over, as this package's frames do in dcmtk.
// Decoding it with the old thresholds is not offered: the stream does not say
// which were used, and guessing would turn a damaged frame into a wrong picture.
//
// given holds what the LSE segments set, so a frame that named its thresholds
// is not blamed on defaults it did not use.
func nameLegacyThresholds(err error, given, used jpeglsParams, precision int) error {
	if given.t1 != 0 || given.t2 != 0 || given.t3 != 0 {
		return err
	}
	l1, l2, l3 := legacyCharLSThresholds(used.maxVal, used.near)
	if l1 == used.t1 && l2 == used.t2 && l3 == used.t3 {
		return err
	}
	return fmt.Errorf("%w; a %d-bit frame with no LSE segment fails this way when dcmtk or "+
		"another CharLS before 2.1 coded it, with thresholds %d,%d,%d where T.87 C.2.4.1.1 "+
		"gives %d,%d,%d (dcmcjpls codes a frame every decoder reads when the thresholds are "+
		"given: +t1 %d +t2 %d +t3 %d)",
		err, precision, l1, l2, l3, used.t1, used.t2, used.t3, used.t1, used.t2, used.t3)
}

// parseJPEGLSScanHeader reads SOS. NEAR sits where a DCT process puts Ss, and
// the interleave mode where it puts Se.
func parseJPEGLSScanHeader(body []byte, compIDs []byte) (*jpeglsScan, error) {
	if len(body) < 1 {
		return nil, fmt.Errorf("jpegls: empty SOS header")
	}
	ns := int(body[0])
	if ns < 1 || ns > len(compIDs) {
		return nil, fmt.Errorf("jpegls: scan names %d components, frame has %d", ns, len(compIDs))
	}
	if len(body) < 1+ns*2+3 {
		return nil, fmt.Errorf("jpegls: SOS header is %d bytes, too short for %d components",
			len(body), ns)
	}

	scan := &jpeglsScan{
		near:       int(body[1+ns*2]),
		interleave: int(body[1+ns*2+1]),
		pointTrans: int(body[1+ns*2+2] & 0x0F),
	}
	if scan.interleave > 2 {
		return nil, fmt.Errorf("jpegls: interleave mode %d is outside the 0..2 the standard defines",
			scan.interleave)
	}
	if scan.interleave != 0 && ns == 1 {
		// One component cannot be interleaved with anything; treat it as a plain
		// scan rather than refusing a file that is merely over-specified.
		scan.interleave = 0
	}
	if scan.interleave == 0 && ns != 1 {
		return nil, fmt.Errorf("jpegls: a non-interleaved scan must name one component, not %d", ns)
	}

	for i := 0; i < ns; i++ {
		id := body[1+i*2]
		idx := -1
		for j, cid := range compIDs {
			if cid == id {
				idx = j
				break
			}
		}
		if idx < 0 {
			return nil, fmt.Errorf("jpegls: scan names component %d, which the frame does not declare", id)
		}
		scan.components = append(scan.components, idx)
		scan.tables = append(scan.tables, int(body[1+i*2+1]))
	}
	return scan, nil
}

// jpeglsDecoder holds the state one scan decodes with.
type jpeglsDecoder struct {
	// check is the context of the decode, looked at before each line.
	check *ctxcheck.Check

	img    *jpeglsImage
	params *jpeglsParams
	reader *jpeglsBitReader

	contexts [contextCount]jpeglsContext

	// buckets is quantize as a table, for the parameters of this scan.
	buckets gradientBuckets

	// runIndex is the position in the run-length order table, carried between
	// runs so a flat image keeps coding longer runs per symbol.
	//
	// Line-interleaved scans keep one per component in runIndexes and swap the
	// right one in around each line: the components are coded as independent
	// lines that happen to share a scan, so a flat green channel must not lend
	// its run length to a busy red one. Sample-interleaved scans have a single
	// index, because there a run is one run across all components at once.
	runIndex int

	// runIndexes holds one run index per component of a line-interleaved scan.
	// The components are coded as independent lines that happen to share a
	// scan, so a flat green channel must not lend its run length to a busy red
	// one. A sample-interleaved scan has a single index, because there a run
	// covers every component at once.
	runIndexes []int

	// One previous and current line per component in the scan, each with a
	// guard element at either end so the edge rules in T.87 A.2 fall out of the
	// indexing instead of needing a branch per sample.
	prev [][]int32
	cur  [][]int32

	// entropy is the data from the end of the scan header on, and start the
	// offset in it of the restart interval being decoded: zero until the first
	// restart marker. reader reads entropy[start:].
	entropy []byte
	start   int

	// restartInterval is the number of lines (MCUs) in a restart interval,
	// zero for none, and restarts counts the markers passed in this scan,
	// which says which RSTm comes next.
	restartInterval int
	restarts        int

	// restartFailed records that the error being returned came from a
	// restart marker, which already says what was wrong with it.
	restartFailed bool
}

// decodeJPEGLSScan decodes one scan and reports the bytes it consumed.
// restartInterval is Ri from the DRI segment in force, zero for none.
func decodeJPEGLSScan(check *ctxcheck.Check, img *jpeglsImage, scan *jpeglsScan, params *jpeglsParams,
	entropy []byte, restartInterval int) (int, error) {

	d := &jpeglsDecoder{
		check:           check,
		img:             img,
		params:          params,
		reader:          &jpeglsBitReader{data: entropy},
		entropy:         entropy,
		restartInterval: restartInterval,
		buckets:         params.buckets(),
	}
	d.resetContexts()

	n := len(scan.components)
	d.prev = make([][]int32, n)
	d.cur = make([][]int32, n)
	for i := range d.prev {
		d.prev[i] = make([]int32, img.width+2)
		d.cur[i] = make([]int32, img.width+2)
	}

	var err error
	switch scan.interleave {
	case 0:
		err = d.decodePlane(scan.components[0])
	case 1:
		err = d.decodeLineInterleaved(scan)
	case 2:
		err = d.decodeSampleInterleaved(scan)
	}
	if err != nil {
		if d.restartFailed || check.Err() != nil {
			return 0, err
		}
		return 0, d.nameStrayRestart(err)
	}

	end, err := d.endInterval("scan")
	if err != nil {
		return 0, err
	}
	return d.start + end, nil
}

// endInterval checks that the data of the interval just decoded, the whole
// scan or one restart interval, was all read and not run past, and returns
// its length in bytes from d.start. what names it in an error.
func (d *jpeglsDecoder) endInterval(what string) (int, error) {
	if d.reader.overrun > maxJPEGLSTrailingSlack {
		return 0, fmt.Errorf("jpegls: entropy-coded data ends %d bytes early; the frame is "+
			"truncated and the samples past that point would be invented", d.reader.overrun)
	}

	// The reader's position is not where the scan ends: fill reads up to eight
	// bytes ahead of the bits actually consumed, so pos overshoots. A
	// single-scan frame does not notice, because nothing after the scan but EOI
	// is read — which is why this went unseen. A frame with one scan per
	// component does: the caller advances by what is returned, so an overshoot
	// lands inside the next scan's header and the byte there is read as a marker.
	//
	// The end of an entropy segment is the first 0xFF followed by a byte with its
	// top bit set. Stuffing guarantees a 0xFF inside the segment is followed by
	// seven data bits with that bit clear, so the two cannot be confused — the
	// bit reader relies on the same rule to stop.
	end := entropyLength(d.entropy[d.start:])
	if unread := d.reader.unreadBytes(end); unread > maxJPEGLSUnreadBytes {
		if what == "restart interval" {
			// Within a scan with restart markers the likelier cause is a
			// marker that is missing, so the next interval's data follows on.
			return 0, fmt.Errorf("jpegls: every sample of the restart interval of %d lines is "+
				"decoded with %d bytes of its entropy-coded data unread: a restart marker is "+
				"missing, or the interval was coded with other parameters than this decoder used",
				d.restartInterval, unread)
		}
		return 0, fmt.Errorf("jpegls: every sample of the %s is decoded with %d bytes of its "+
			"entropy-coded data unread, so it was coded with other parameters than this decoder "+
			"used and the image would be wrong", what, unread)
	}
	return end, nil
}

// nameStrayRestart adds the cause to an error from decoding lines when the
// data being read ended at a restart marker: the markers do not fall where
// the DRI in force puts them, or there is none in force. The bit reader stops
// at any marker and the decoder then fails on invented bits, which by itself
// reads as damage.
func (d *jpeglsDecoder) nameStrayRestart(err error) error {
	seg := d.entropy[d.start:]
	end := entropyLength(seg)
	if end+1 >= len(seg) || seg[end+1] < markerRST0 || seg[end+1] > markerRST7 {
		return err
	}
	m := seg[end+1] - markerRST0
	if d.restartInterval == 0 {
		return fmt.Errorf("%w; the data runs into RST%d in a scan with no restart interval "+
			"(no DRI segment, or Ri 0)", err, m)
	}
	return fmt.Errorf("%w; the data runs into RST%d before the %d lines of the restart "+
		"interval are decoded", err, m, d.restartInterval)
}

// endOfLine is called after each MCU of a scan, line counting from zero, and
// restarts the decoder when a restart interval ends there and lines remain.
//
// A JPEG-LS MCU is a line: of the one component of a non-interleaved scan, of
// every component of a line-interleaved one, of interleaved samples otherwise.
// So Ri counts lines, and a frame coded one scan per component has its own
// intervals, and its own RST0, in each scan.
func (d *jpeglsDecoder) endOfLine(line int) error {
	if d.restartInterval == 0 || (line+1)%d.restartInterval != 0 || line+1 == d.img.height {
		return nil
	}
	if err := d.restart(); err != nil {
		d.restartFailed = true
		return fmt.Errorf("after row %d: %w", line, err)
	}
	return nil
}

// restart moves the decoder past a restart marker, T.87 C.2.5 with T.81
// E.2.4 as T.87 applies it. The coder starts again as it did at the top of
// the scan: the contexts and the run index initialized (T.87 A.2.1), the line
// above taken to be zeros, and the bits read from the byte after the marker,
// the interval before it having been padded out to a byte. That is why each
// interval decodes exactly as the same lines coded as an image of their own,
// which is how CharLS's restart test files are made.
//
// The interval before the marker is held to the same checks as the end of a
// scan, so data left over or missing is refused at the interval where it
// happens, not carried into the next.
func (d *jpeglsDecoder) restart() error {
	end, err := d.endInterval("restart interval")
	if err != nil {
		return err
	}

	want := byte(markerRST0 + d.restarts%8)
	pos := d.start + end
	if pos >= len(d.entropy) {
		return fmt.Errorf("jpegls: the entropy-coded data ends where RST%d was due", d.restarts%8)
	}
	// Any number of 0xFF fill bytes may come before a marker (T.81 B.1.1.2).
	for pos < len(d.entropy) && d.entropy[pos] == 0xFF {
		pos++
	}
	if pos >= len(d.entropy) {
		return fmt.Errorf("jpegls: the entropy-coded data ends where RST%d was due", d.restarts%8)
	}
	if got := d.entropy[pos]; got != want {
		return fmt.Errorf("jpegls: marker 0x%02X where the restart interval of %d lines ends, "+
			"not RST%d", got, d.restartInterval, d.restarts%8)
	}

	d.start = pos + 1
	d.restarts++
	d.reader = &jpeglsBitReader{data: d.entropy[d.start:]}
	d.resetContexts()
	clear(d.runIndexes)
	for i := range d.prev {
		clear(d.prev[i])
		clear(d.cur[i])
	}
	return nil
}

// entropyLength returns the number of bytes of entropy-coded data before the next
// marker, or all of them when there is no marker left.
func entropyLength(entropy []byte) int {
	for i := 0; i+1 < len(entropy); i++ {
		if entropy[i] == 0xFF && entropy[i+1]&0x80 != 0 {
			return i
		}
	}
	return len(entropy)
}

// resetContexts sets the adaptive state T.87 A.8 starts each scan from.
func (d *jpeglsDecoder) resetContexts() {
	// A starts at a value derived from the range so the first Golomb parameter
	// is sane before any statistics exist.
	initA := int32(maxInt(2, (d.params.rangeVal+32)/64))
	for i := range d.contexts {
		d.contexts[i] = jpeglsContext{a: initA, b: 0, c: 0, n: 1, nn: 0}
	}
	d.runIndex = 0
}

// decodePlane decodes a scan carrying a single component.
func (d *jpeglsDecoder) decodePlane(comp int) error {
	width, height := d.img.width, d.img.height
	plane := d.img.planes[comp]

	for y := 0; y < height; y++ {
		if err := d.check.Now(); err != nil {
			return err
		}
		d.startLine(0)
		if err := d.decodeRow(0, y); err != nil {
			return err
		}

		if err := d.checkNotExhausted(y, height); err != nil {
			return err
		}

		copy(plane[y*width:(y+1)*width], d.cur[0][1:width+1])
		d.prev[0], d.cur[0] = d.cur[0], d.prev[0]
		if err := d.endOfLine(y); err != nil {
			return err
		}
	}
	return nil
}

// decodeLineInterleaved decodes a scan whose components take turns by line.
//
// Every context is shared across the components — the 365 regular ones and both
// run-interruption ones. The run index is not: the components are coded as
// independent lines that happen to share a scan, so a flat green channel must
// not lend its run length to a busy red one.
//
// Both were settled by measuring where a real image first diverges rather than
// where it crashes. Crash position is a poor signal: a configuration that
// diverges at row 1 can run further before the stream desynchronizes enough to
// fail, and picking by that had me keep the wrong arrangement for a while.
func (d *jpeglsDecoder) decodeLineInterleaved(scan *jpeglsScan) error {
	width, height := d.img.width, d.img.height
	d.runIndexes = make([]int, len(scan.components))

	for y := 0; y < height; y++ {
		if err := d.check.Now(); err != nil {
			return err
		}
		for i, comp := range scan.components {
			d.runIndex = d.runIndexes[i]
			d.startLine(i)
			if err := d.decodeRow(i, y); err != nil {
				return err
			}
			d.runIndexes[i] = d.runIndex
			copy(d.img.planes[comp][y*width:(y+1)*width], d.cur[i][1:width+1])
			d.prev[i], d.cur[i] = d.cur[i], d.prev[i]
		}
		if err := d.checkNotExhausted(y, height); err != nil {
			return err
		}
		if err := d.endOfLine(y); err != nil {
			return err
		}
	}
	return nil
}

// decodeSampleInterleaved decodes a scan whose components take turns by sample.
//
// The components share one context model and one run, so a run only continues
// while every component stays flat — which is what makes the mode worth using
// on correlated color planes.
func (d *jpeglsDecoder) decodeSampleInterleaved(scan *jpeglsScan) error {
	width, height := d.img.width, d.img.height
	n := len(scan.components)

	for y := 0; y < height; y++ {
		if err := d.check.Now(); err != nil {
			return err
		}
		for i := range scan.components {
			d.startLine(i)
		}
		if err := d.decodeInterleavedRow(y, n); err != nil {
			return err
		}
		for i, comp := range scan.components {
			copy(d.img.planes[comp][y*width:(y+1)*width], d.cur[i][1:width+1])
			d.prev[i], d.cur[i] = d.cur[i], d.prev[i]
		}
		if err := d.checkNotExhausted(y, height); err != nil {
			return err
		}
		if err := d.endOfLine(y); err != nil {
			return err
		}
	}
	return nil
}

// decodeInterleavedRow decodes one row with the components interleaved by
// sample.
func (d *jpeglsDecoder) decodeInterleavedRow(y, n int) error {
	width := d.img.width

	x := 1
	for x <= width {
		// A run needs every component flat at this position.
		flat := true
		for i := 0; i < n; i++ {
			prev, cur := d.prev[i], d.cur[i]
			ra, rb, rc, rd := cur[x-1], prev[x], prev[x-1], prev[x+1]
			if !d.isFlat(rd-rb, rb-rc, rc-ra) {
				flat = false
				break
			}
		}

		if flat {
			consumed, err := d.decodeInterleavedRun(x, width, n)
			if err != nil {
				return fmt.Errorf("at row %d column %d: %w", y, x-1, err)
			}
			x += consumed
			continue
		}

		for i := 0; i < n; i++ {
			prev, cur := d.prev[i], d.cur[i]
			ra, rb, rc, rd := cur[x-1], prev[x], prev[x-1], prev[x+1]
			value, err := d.decodeRegular(ra, rb, rc, rd-rb, rb-rc, rc-ra)
			if err != nil {
				return fmt.Errorf("at row %d column %d component %d: %w", y, x-1, i, err)
			}
			cur[x] = value
		}
		x++
	}
	return nil
}

// decodeInterleavedRun decodes a run covering every component at once.
func (d *jpeglsDecoder) decodeInterleavedRun(x, width, n int) (int, error) {
	remaining := width - x + 1

	count, hitEndOfLine, err := d.decodeRunLength(remaining)
	if err != nil {
		return 0, err
	}

	for i := 0; i < n; i++ {
		ra := d.cur[i][x-1]
		for j := 0; j < count && x+j <= width; j++ {
			d.cur[i][x+j] = ra
		}
	}
	if hitEndOfLine || x+count > width {
		return maxInt(count, 1), nil
	}

	for i := 0; i < n; i++ {
		value, err := d.decodeRunInterruption(d.cur[i][x-1], d.prev[i][x+count], true)
		if err != nil {
			return 0, err
		}
		d.cur[i][x+count] = value
	}
	d.decrementRunIndex()
	return count + 1, nil
}

// checkNotExhausted stops a scan whose entropy-coded data has run out.
//
// Checked per row rather than once at the end. A header can claim a frame of any
// size, and without this a few bytes of data are decoded into a whole image out
// of fabricated zero bits before anything notices — slow enough to be worth
// doing to a server, and wrong in a way that still looks like a picture.
func (d *jpeglsDecoder) checkNotExhausted(y, height int) error {
	if d.reader.overrun <= maxJPEGLSTrailingSlack {
		return nil
	}
	return fmt.Errorf("entropy-coded data ran out at row %d of %d; the frame is "+
		"truncated and the samples past that point would be invented", y, height)
}

func (d *jpeglsDecoder) startLine(i int) {
	width := d.img.width
	d.cur[i][0] = d.prev[i][1]
	d.prev[i][width+1] = d.prev[i][width]
}

// decodeRow decodes one row of one component.
func (d *jpeglsDecoder) decodeRow(buf, y int) error {
	width := d.img.width
	prev, cur := d.prev[buf], d.cur[buf]

	x := 1
	for x <= width {
		ra, rb, rc, rd := cur[x-1], prev[x], prev[x-1], prev[x+1]

		d1, d2, d3 := rd-rb, rb-rc, rc-ra
		if d.isFlat(d1, d2, d3) {
			consumed, err := d.decodeRun(prev, cur, x, width, ra, rb)
			if err != nil {
				return fmt.Errorf("at row %d column %d: %w", y, x-1, err)
			}
			x += consumed
			continue
		}

		value, err := d.decodeRegular(ra, rb, rc, d1, d2, d3)
		if err != nil {
			return fmt.Errorf("at row %d column %d: %w", y, x-1, err)
		}
		cur[x] = value
		x++
	}
	return nil
}

func (d *jpeglsDecoder) isFlat(d1, d2, d3 int32) bool {
	near := int32(d.params.near)
	return abs32(d1) <= near && abs32(d2) <= near && abs32(d3) <= near
}

// decodeRegular decodes one sample in regular mode, T.87 A.4 through A.6.
func (d *jpeglsDecoder) decodeRegular(ra, rb, rc, d1, d2, d3 int32) (int32, error) {
	q1, q2, q3 := d.buckets.of(d.params, d1), d.buckets.of(d.params, d2), d.buckets.of(d.params, d3)

	// The 365 contexts are the 729 sign-bearing combinations folded in half:
	// a context and its negation share statistics, with sign applied to the
	// correction and the error rather than doubling the table.
	q := q1*81 + q2*9 + q3
	sign := int32(1)
	if q < 0 {
		q = -q
		sign = -1
	}
	if q >= runContextBase {
		return 0, fmt.Errorf("jpegls: context %d is outside the %d the standard defines", q, runContextBase)
	}
	ctx := &d.contexts[q]

	px := medianPredict(ra, rb, rc)
	px = clamp32(px+sign*ctx.c, 0, int32(d.params.maxVal))

	k := golombK(ctx.a, ctx.n)
	mErrval, err := d.decodeGolomb(k, d.params.limit, d.params.qbpp)
	if err != nil {
		return 0, err
	}

	// Undo the mapping that folded signed errors onto non-negative integers.
	// Which of the two mappings was used depends on the bias state, so the
	// decoder has to reproduce the same test the encoder made.
	// The bias-driven alternative mapping applies only to lossless coding.
	var errval int32
	if d.params.near == 0 && k == 0 && 2*ctx.b <= -ctx.n {
		if mErrval%2 == 1 {
			errval = (mErrval - 1) / 2
		} else {
			errval = -mErrval/2 - 1
		}
	} else {
		if mErrval%2 == 0 {
			errval = mErrval / 2
		} else {
			errval = -(mErrval + 1) / 2
		}
	}

	d.updateContext(ctx, errval)

	value := px + sign*errval*int32(2*d.params.near+1)
	return d.reconstruct(value), nil
}

// reconstruct folds a value back into range, T.87 A.4.5. A prediction error can
// legitimately carry a sample past the ends, and the encoder relies on the
// decoder wrapping rather than clamping.
func (d *jpeglsDecoder) reconstruct(value int32) int32 {
	maxVal := int32(d.params.maxVal)
	span := int32(d.params.rangeVal * (2*d.params.near + 1))

	// The window that wraps is [-NEAR, MAXVAL+NEAR], not [0, MAXVAL]: a
	// near-lossless reconstruction is allowed to land just outside the range
	// before it is clamped, and folding it early would wrap values that should
	// merely have been clipped. The two are the same test when NEAR is 0, which
	// is why lossless frames decode correctly either way.
	near := int32(d.params.near)
	if value < -near {
		value += span
	} else if value > maxVal+near {
		value -= span
	}
	return clamp32(value, 0, maxVal)
}

// updateContext folds one prediction error into a context's statistics,
// T.87 A.6.1, including the bias correction that keeps the predictor centered.
func (d *jpeglsDecoder) updateContext(ctx *jpeglsContext, errval int32) {
	ctx.b += errval * int32(2*d.params.near+1)
	ctx.a += abs32(errval)

	if ctx.n == int32(d.params.reset) {
		ctx.a >>= 1
		ctx.b >>= 1
		ctx.n >>= 1
	}
	ctx.n++

	switch {
	case ctx.b <= -ctx.n:
		ctx.b += ctx.n
		if ctx.c > minC {
			ctx.c--
		}
		if ctx.b <= -ctx.n {
			ctx.b = -ctx.n + 1
		}
	case ctx.b > 0:
		ctx.b -= ctx.n
		if ctx.c < maxC {
			ctx.c++
		}
		if ctx.b > 0 {
			ctx.b = 0
		}
	}
}

// medianPredict is the median edge detector, T.87 A.4.2: it predicts the edge
// when the neighbors suggest one and falls back to a planar estimate otherwise.
func medianPredict(ra, rb, rc int32) int32 {
	if rc >= maxInt32(ra, rb) {
		return minInt32(ra, rb)
	}
	if rc <= minInt32(ra, rb) {
		return maxInt32(ra, rb)
	}
	return ra + rb - rc
}

// golombK picks the Golomb parameter from the running statistics, T.87 A.5.1:
// the smallest k for which n<<k reaches a.
func golombK(a, n int32) int {
	k := 0
	for (n << k) < a {
		k++
		if k > 31 {
			break
		}
	}
	return k
}

// decodeGolomb reads one limited-length Golomb-Rice code, T.87 A.5.3.
//
// The limit matters: without it a corrupt or adversarial stream could ask for an
// unbounded unary prefix. Past the limit the value is sent as a plain binary
// number instead, which is also what keeps the worst case bounded for real data.
func (d *jpeglsDecoder) decodeGolomb(k, limit, qbpp int) (int32, error) {
	prefix, err := d.reader.readUnary(limit)
	if err != nil {
		return 0, err
	}

	if prefix < limit-qbpp-1 {
		value := int32(prefix) << k
		if k > 0 {
			value |= d.reader.readBits(k)
		}
		return value, nil
	}
	// Escape: the remainder is qbpp bits, biased by one.
	return d.reader.readBits(qbpp) + 1, nil
}

// decodeRun decodes a run of samples equal to Ra, and the sample that
// interrupted it. Returns how many columns it filled.
func (d *jpeglsDecoder) decodeRun(prev, cur []int32, x, width int, ra, rb int32) (int, error) {
	remaining := width - x + 1

	count, hitEndOfLine, err := d.decodeRunLength(remaining)
	if err != nil {
		return 0, err
	}

	for i := 0; i < count && x+i <= width; i++ {
		cur[x+i] = ra
	}
	if hitEndOfLine || x+count > width {
		return maxInt(count, 1), nil
	}

	// The run ended because a sample differed; decode it in one of the two
	// contexts reserved for interrupted runs.
	value, err := d.decodeRunInterruption(ra, prev[x+count], false)
	if err != nil {
		return 0, err
	}
	cur[x+count] = value
	d.decrementRunIndex()
	return count + 1, nil
}

func (d *jpeglsDecoder) decodeRunLength(remaining int) (count int, hitEndOfLine bool, err error) {
	for d.reader.readBit() == 1 {
		block := 1 << runLengthOrder[d.runIndex]
		if block > remaining-count {
			block = remaining - count
		}
		count += block

		// The index advances only when a whole block fit. A block cut short by
		// the end of the line does not earn a longer code next time.
		if block == 1<<runLengthOrder[d.runIndex] && d.runIndex < 31 {
			d.runIndex++
		}
		if count >= remaining {
			// The line ended inside the run, so no interrupting sample follows.
			return remaining, true, nil
		}
	}

	if j := runLengthOrder[d.runIndex]; j > 0 {
		count += int(d.reader.readBits(j))
	}
	if count > remaining {
		return 0, false, fmt.Errorf("jpegls: run of %d samples overruns the %d left in the line",
			count, remaining)
	}
	return count, false, nil
}

// decodeRunInterruption decodes the sample that ended a run, T.87 A.7.2.
//
// It uses one of two contexts depending on whether the run's value matched the
// sample above, because those two cases have very different error statistics.
func (d *jpeglsDecoder) decodeRunInterruption(ra, rb int32, joint bool) (int32, error) {
	// A sample-interleaved run covered every component at once, so whether the
	// run value matched the sample above was decided for the pixel as a whole.
	// Asking it again per component would pick a context the encoder did not
	// use: those interruptions always take the first one, predicting from Rb.
	riType := 0
	if !joint && abs32(ra-rb) <= int32(d.params.near) {
		riType = 1
	}

	px := rb
	if riType == 1 {
		px = ra
	}

	ctx := &d.contexts[runContextBase+riType]

	// The second context is offset by half its count, so its Golomb parameter
	// reflects that a run ending where the sample above matched is a rarer,
	// larger error than one ending where it did not.
	temp := ctx.a
	if riType == 1 {
		temp += ctx.n >> 1
	}
	k := golombK(temp, ctx.n)

	eMErrval, err := d.decodeGolomb(k, d.params.limit-runLengthOrder[d.runIndex]-1, d.params.qbpp)
	if err != nil {
		return 0, err
	}

	// The encoder wrote 2|Errval| - RItype - map, where map records which of two
	// sign conventions it used. Adding RItype back leaves 2|Errval| - map, whose
	// low bit is map, since 2|Errval| is even. Everything else follows.
	e := eMErrval + int32(riType)
	mapBit := e & 1
	absErr := (e + mapBit) >> 1

	// Which convention was in force depends on the same test the encoder made.
	//
	// The encoder uses the alternative mapping when k is zero and negatives are
	// still in the minority; this is its negation, so both halves invert. Writing
	// the second half as 2*nn < nn's count instead of >= decodes grayscale
	// perfectly and diverges on color at the ninth row: the two differ only when
	// k is zero at a run interruption, which a frame with few runs almost never
	// reaches, and a frame with three components reaches constantly.
	negative := k != 0 || 2*ctx.nn >= ctx.n
	var errval int32
	if negative == (mapBit == 1) {
		errval = -absErr
	} else {
		errval = absErr
	}

	// Counted before the orientation is undone: nn tracks the error in the same
	// frame of reference the mapping used.
	if errval < 0 {
		ctx.nn++
	}
	ctx.a += (eMErrval + 1 - int32(riType)) >> 1
	if ctx.n == int32(d.params.reset) {
		ctx.a >>= 1
		ctx.nn >>= 1
		ctx.n >>= 1
	}
	ctx.n++

	// A run interrupted against a smaller neighbor was coded with its error
	// negated, so that both directions share one set of statistics.
	if riType == 0 && ra > rb {
		errval = -errval
	}

	return d.reconstruct(px + errval*int32(2*d.params.near+1)), nil
}

// decrementRunIndex steps back down the run-length order after a run ends.
//
// Once per run, not once per sample: an interleaved run is interrupted by one
// sample of each component, and every one of them derives its Golomb limit from
// the index, so it has to hold still until they are all decoded.
func (d *jpeglsDecoder) decrementRunIndex() {
	if d.runIndex > 0 {
		d.runIndex--
	}
}

func clamp32(v, lo, hi int32) int32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt32(a, b int32) int32 {
	if a < b {
		return a
	}
	return b
}

func maxInt32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
