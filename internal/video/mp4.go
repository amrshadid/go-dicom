package video

import (
	"encoding/binary"
	"fmt"
	"io"
)

// The ISO base media file format (ISO/IEC 14496-12) and its AVC and HEVC
// sample entries (ISO/IEC 14496-15): read for the video track's samples and
// decoder configuration, every size bounded by the file's.

const (
	mp4MaxDepth   = 16
	mp4MaxSamples = 1 << 24
	// mp4MaxTable bounds a sample table box read into memory: 2^24 entries
	// of the widest table (ctts version 1, 8 bytes; co64, 8 bytes).
	mp4MaxTable = mp4MaxSamples*12 + 64
)

// mp4Sample is one sample of a track: where its bytes are, its decoding
// time and composition offset in the track's timescale, and whether it is a
// sync sample.
type mp4Sample struct {
	offset int64
	size   uint32
	dts    int64
	cto    int32
	sync   bool
}

// mp4Track is a track of the file.
type mp4Track struct {
	id         uint32
	handler    string // "vide", "soun", ...
	timescale  uint32
	width      int
	height     int
	format     string // the sample entry's four-character code
	codec      Codec
	lengthSize int      // bytes of the NAL unit length prefix, from avcC or hvcC
	paramSets  [][]byte // the NAL units of the decoder configuration record, in order
	samples    []mp4Sample
	// trex defaults for movie fragments.
	defaultDuration, defaultSize, defaultFlags uint32
}

// mp4File is what readMP4 finds.
type mp4File struct {
	tracks     []*mp4Track
	fragmented bool
	brand      string
}

// isMP4 reports whether head begins with a box an MP4 file can begin with.
func isMP4(head []byte) bool {
	if len(head) < 8 {
		return false
	}
	switch string(head[4:8]) {
	case "ftyp", "styp", "moov", "mdat", "free", "skip", "wide", "pdin", "sidx":
		return true
	}
	return false
}

// mp4Box walks the boxes between start and end, calling fn with each one's
// type and where its body lies.
func mp4Boxes(src io.ReaderAt, start, end int64, fn func(typ string, body, bodyEnd int64) error) error {
	var head [16]byte
	for at := start; at+8 <= end; {
		if _, err := src.ReadAt(head[:8], at); err != nil {
			return fmt.Errorf("MP4: reading a box header at %d: %w", at, err)
		}
		size := int64(binary.BigEndian.Uint32(head[:]))
		typ := string(head[4:8])
		body := at + 8
		switch size {
		case 0:
			size = end - at
		case 1:
			if at+16 > end {
				return fmt.Errorf("MP4: box %q at %d ends inside its size", typ, at)
			}
			if _, err := src.ReadAt(head[8:16], at+8); err != nil {
				return err
			}
			size = int64(binary.BigEndian.Uint64(head[8:]))
			body += 8
		}
		if size < body-at || size > end-at {
			return fmt.Errorf("MP4: box %q at %d claims %d bytes, more than the %d left", typ, at, size, end-at)
		}
		if err := fn(typ, body, at+size); err != nil {
			return err
		}
		at += size
	}
	return nil
}

// mp4Read reads a box body whole, refusing one larger than max.
func mp4Read(src io.ReaderAt, body, end int64, max int64) ([]byte, error) {
	if end-body > max {
		return nil, fmt.Errorf("MP4: a %d-byte box, more than the %d this reader holds", end-body, max)
	}
	b := make([]byte, end-body)
	if _, err := src.ReadAt(b, body); err != nil {
		return nil, err
	}
	return b, nil
}

// readMP4 reads the tracks and sample tables of an MP4 file, fragmented or
// not.
func readMP4(src io.ReaderAt, size int64) (*mp4File, error) {
	f := &mp4File{}
	byID := map[uint32]*mp4Track{}
	err := mp4Boxes(src, 0, size, func(typ string, body, end int64) error {
		switch typ {
		case "ftyp":
			if b, err := mp4Read(src, body, end, 4096); err == nil && len(b) >= 4 {
				f.brand = string(b[:4])
			}
		case "moov":
			return mp4Boxes(src, body, end, func(typ string, body, end int64) error {
				switch typ {
				case "trak":
					t, err := readTrak(src, body, end)
					if err != nil {
						return err
					}
					f.tracks = append(f.tracks, t)
					byID[t.id] = t
				case "mvex":
					f.fragmented = true
					return mp4Boxes(src, body, end, func(typ string, body, end int64) error {
						if typ != "trex" {
							return nil
						}
						b, err := mp4Read(src, body, end, 64)
						if err != nil || len(b) < 24 {
							return err
						}
						if t := byID[binary.BigEndian.Uint32(b[4:])]; t != nil {
							t.defaultDuration = binary.BigEndian.Uint32(b[12:])
							t.defaultSize = binary.BigEndian.Uint32(b[16:])
							t.defaultFlags = binary.BigEndian.Uint32(b[20:])
						}
						return nil
					})
				}
				return nil
			})
		case "moof":
			f.fragmented = true
			return readMoof(src, body-8, body, end, byID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return f, nil
}

// readTrak reads a trak box.
func readTrak(src io.ReaderAt, start, end int64) (*mp4Track, error) {
	t := &mp4Track{}
	var sizes []uint32
	var chunks []int64
	var stsc []byte
	var stts, ctts, stss []byte
	var walk func(depth int) func(typ string, body, end int64) error
	walk = func(depth int) func(typ string, body, end int64) error {
		return func(typ string, body, end int64) error {
			if depth > mp4MaxDepth {
				return fmt.Errorf("MP4: boxes nested deeper than %d", mp4MaxDepth)
			}
			var err error
			switch typ {
			case "mdia", "minf", "stbl":
				return mp4Boxes(src, body, end, walk(depth+1))
			case "tkhd":
				b, err := mp4Read(src, body, end, 256)
				if err != nil || len(b) < 84 {
					return err
				}
				if b[0] == 1 {
					if len(b) < 96 {
						return nil
					}
					t.id = binary.BigEndian.Uint32(b[20:])
					t.width, t.height = int(binary.BigEndian.Uint32(b[88:])>>16), int(binary.BigEndian.Uint32(b[92:])>>16)
				} else {
					t.id = binary.BigEndian.Uint32(b[12:])
					t.width, t.height = int(binary.BigEndian.Uint32(b[76:])>>16), int(binary.BigEndian.Uint32(b[80:])>>16)
				}
			case "mdhd":
				b, err := mp4Read(src, body, end, 256)
				if err != nil || len(b) < 24 {
					return err
				}
				if b[0] == 1 {
					t.timescale = binary.BigEndian.Uint32(b[20:])
				} else {
					t.timescale = binary.BigEndian.Uint32(b[12:])
				}
			case "hdlr":
				b, err := mp4Read(src, body, end, 4096)
				if err != nil || len(b) < 12 {
					return err
				}
				t.handler = string(b[8:12])
			case "stsd":
				return readStsd(src, body, end, t)
			case "stsz", "stz2":
				sizes, err = readSizes(src, typ, body, end)
			case "stco", "co64":
				chunks, err = readChunkOffsets(src, typ, body, end)
			case "stsc":
				stsc, err = mp4Read(src, body, end, mp4MaxTable)
			case "stts":
				stts, err = mp4Read(src, body, end, mp4MaxTable)
			case "ctts":
				ctts, err = mp4Read(src, body, end, mp4MaxTable)
			case "stss":
				stss, err = mp4Read(src, body, end, mp4MaxTable)
			}
			return err
		}
	}
	if err := mp4Boxes(src, start, end, walk(1)); err != nil {
		return nil, err
	}
	if len(sizes) == 0 {
		return t, nil
	}
	samples, err := buildSamples(sizes, chunks, stsc, stts, ctts, stss)
	if err != nil {
		return nil, fmt.Errorf("MP4 track %d: %w", t.id, err)
	}
	t.samples = samples
	return t, nil
}

// readSizes reads stsz or stz2.
func readSizes(src io.ReaderAt, typ string, body, end int64) ([]uint32, error) {
	b, err := mp4Read(src, body, end, mp4MaxTable)
	if err != nil {
		return nil, err
	}
	if len(b) < 12 {
		return nil, fmt.Errorf("MP4: a short %s box", typ)
	}
	count := binary.BigEndian.Uint32(b[8:])
	if count > mp4MaxSamples {
		return nil, fmt.Errorf("MP4: %d samples, more than the %d this reader takes", count, mp4MaxSamples)
	}
	sizes := make([]uint32, count)
	if typ == "stsz" {
		if fixed := binary.BigEndian.Uint32(b[4:]); fixed != 0 {
			for i := range sizes {
				sizes[i] = fixed
			}
			return sizes, nil
		}
		if len(b) < 12+4*int(count) {
			return nil, fmt.Errorf("MP4: stsz lists %d samples and holds fewer", count)
		}
		for i := range sizes {
			sizes[i] = binary.BigEndian.Uint32(b[12+4*i:])
		}
		return sizes, nil
	}
	field := int(b[7])
	if field != 4 && field != 8 && field != 16 {
		return nil, fmt.Errorf("MP4: stz2 field size %d", field)
	}
	if len(b) < 12+(field*int(count)+7)/8 {
		return nil, fmt.Errorf("MP4: stz2 lists %d samples and holds fewer", count)
	}
	for i := range sizes {
		switch field {
		case 4:
			v := b[12+i/2]
			if i%2 == 0 {
				v >>= 4
			}
			sizes[i] = uint32(v & 0xF)
		case 8:
			sizes[i] = uint32(b[12+i])
		case 16:
			sizes[i] = uint32(binary.BigEndian.Uint16(b[12+2*i:]))
		}
	}
	return sizes, nil
}

// readChunkOffsets reads stco or co64.
func readChunkOffsets(src io.ReaderAt, typ string, body, end int64) ([]int64, error) {
	b, err := mp4Read(src, body, end, mp4MaxTable)
	if err != nil {
		return nil, err
	}
	if len(b) < 8 {
		return nil, fmt.Errorf("MP4: a short %s box", typ)
	}
	count := int(binary.BigEndian.Uint32(b[4:]))
	width := 4
	if typ == "co64" {
		width = 8
	}
	if count > mp4MaxSamples || len(b) < 8+width*count {
		return nil, fmt.Errorf("MP4: %s lists %d chunks and holds fewer", typ, count)
	}
	out := make([]int64, count)
	for i := range out {
		if width == 4 {
			out[i] = int64(binary.BigEndian.Uint32(b[8+4*i:]))
		} else {
			out[i] = int64(binary.BigEndian.Uint64(b[8+8*i:]))
		}
	}
	return out, nil
}

// buildSamples joins the sample tables of a track (14496-12 8.6 and 8.7).
func buildSamples(sizes []uint32, chunks []int64, stsc, stts, ctts, stss []byte) ([]mp4Sample, error) {
	samples := make([]mp4Sample, len(sizes))
	for i := range samples {
		samples[i].size = sizes[i]
		samples[i].sync = stss == nil
	}
	// Where each sample is: stsc runs of chunks with as many samples each.
	if len(stsc) < 8 {
		return nil, fmt.Errorf("no sample-to-chunk table")
	}
	entries := int(binary.BigEndian.Uint32(stsc[4:]))
	if len(stsc) < 8+12*entries {
		return nil, fmt.Errorf("stsc lists %d entries and holds fewer", entries)
	}
	n := 0
	for e := 0; e < entries && n < len(samples); e++ {
		first := int(binary.BigEndian.Uint32(stsc[8+12*e:])) - 1
		per := int(binary.BigEndian.Uint32(stsc[12+12*e:]))
		last := len(chunks)
		if e+1 < entries {
			last = int(binary.BigEndian.Uint32(stsc[8+12*(e+1):])) - 1
		}
		if first < 0 || last > len(chunks) || first > last || per > mp4MaxSamples {
			return nil, fmt.Errorf("stsc entry %d names chunks %d to %d of %d", e, first+1, last, len(chunks))
		}
		for c := first; c < last && n < len(samples); c++ {
			at := chunks[c]
			for k := 0; k < per && n < len(samples); k++ {
				samples[n].offset = at
				at += int64(samples[n].size)
				n++
			}
		}
	}
	if n < len(samples) {
		return nil, fmt.Errorf("the chunks hold %d of %d samples", n, len(samples))
	}
	// Decoding times: stts runs of samples with one duration each.
	if len(stts) >= 8 {
		entries := int(binary.BigEndian.Uint32(stts[4:]))
		if len(stts) < 8+8*entries {
			return nil, fmt.Errorf("stts lists %d entries and holds fewer", entries)
		}
		var t int64
		n := 0
		for e := 0; e < entries && n < len(samples); e++ {
			count := int(binary.BigEndian.Uint32(stts[8+8*e:]))
			delta := int64(binary.BigEndian.Uint32(stts[12+8*e:]))
			for k := 0; k < count && n < len(samples); k++ {
				samples[n].dts = t
				t += delta
				n++
			}
		}
	}
	if len(ctts) >= 8 {
		entries := int(binary.BigEndian.Uint32(ctts[4:]))
		if len(ctts) < 8+8*entries {
			return nil, fmt.Errorf("ctts lists %d entries and holds fewer", entries)
		}
		n := 0
		for e := 0; e < entries && n < len(samples); e++ {
			count := int(binary.BigEndian.Uint32(ctts[8+8*e:]))
			offset := int32(binary.BigEndian.Uint32(ctts[12+8*e:]))
			for k := 0; k < count && n < len(samples); k++ {
				samples[n].cto = offset
				n++
			}
		}
	}
	if len(stss) >= 8 {
		entries := int(binary.BigEndian.Uint32(stss[4:]))
		if len(stss) < 8+4*entries {
			return nil, fmt.Errorf("stss lists %d entries and holds fewer", entries)
		}
		for e := 0; e < entries; e++ {
			if k := int(binary.BigEndian.Uint32(stss[8+4*e:])) - 1; k >= 0 && k < len(samples) {
				samples[k].sync = true
			}
		}
	}
	return samples, nil
}

// readStsd reads the first sample entry of a sample description box: its
// format and, for AVC and HEVC, the decoder configuration record.
func readStsd(src io.ReaderAt, body, end int64, t *mp4Track) error {
	b, err := mp4Read(src, body, end, 1<<20)
	if err != nil {
		return err
	}
	if len(b) < 16 || binary.BigEndian.Uint32(b[4:]) == 0 {
		return nil
	}
	entry := b[8:]
	size := int(binary.BigEndian.Uint32(entry))
	if size < 8 || size > len(entry) {
		return fmt.Errorf("MP4: a sample entry of %d bytes in a %d-byte box", size, len(entry))
	}
	entry = entry[:size]
	t.format = string(entry[4:8])
	switch t.format {
	case "avc1", "avc2", "avc3", "avc4":
		t.codec = AVC
	case "hvc1", "hev1":
		t.codec = HEVC
	case "mp4v", "mp2v", "m2v1":
		t.codec = MPEG2
	}
	if t.handler != "vide" && t.codec == UnknownCodec {
		return nil
	}
	// A VisualSampleEntry is 78 bytes after its 8-byte header, then boxes.
	const visual = 8 + 78
	if len(entry) < visual {
		return nil
	}
	return mp4Boxes(bytesReaderAt(entry), visual, int64(len(entry)), func(typ string, body, end int64) error {
		record := entry[body:end]
		switch typ {
		case "avcC":
			return t.readAVCConfig(record)
		case "hvcC":
			return t.readHEVCConfig(record)
		case "esds":
			// An MPEG-4 elementary stream descriptor naming MPEG-2 video
			// (objectTypeIndication 0x60 to 0x65, ISO/IEC 14496-1 Table 5)
			// or MPEG-1 video (0x6A).
			for i := 4; i+2 < len(record); i++ {
				if record[i] == 0x04 { // DecoderConfigDescriptor tag
					for j := i + 1; j < len(record) && j < i+5; j++ {
						if record[j]&0x80 == 0 {
							if j+1 < len(record) {
								if oti := record[j+1]; (oti >= 0x60 && oti <= 0x65) || oti == 0x6A {
									t.codec = MPEG2
								}
							}
							break
						}
					}
					break
				}
			}
		}
		return nil
	})
}

// readAVCConfig reads an AVCDecoderConfigurationRecord (14496-15 5.3.3.1).
func (t *mp4Track) readAVCConfig(r []byte) error {
	if len(r) < 7 {
		return fmt.Errorf("MP4: a short avcC")
	}
	t.lengthSize = int(r[4]&3) + 1
	i := 5
	n := int(r[i] & 0x1F)
	i++
	for k := 0; k < n; k++ {
		nal, next, err := configNAL(r, i)
		if err != nil {
			return err
		}
		t.paramSets = append(t.paramSets, nal)
		i = next
	}
	if i >= len(r) {
		return fmt.Errorf("MP4: avcC ends before its picture parameter sets")
	}
	n = int(r[i])
	i++
	for k := 0; k < n; k++ {
		nal, next, err := configNAL(r, i)
		if err != nil {
			return err
		}
		t.paramSets = append(t.paramSets, nal)
		i = next
	}
	return nil
}

// readHEVCConfig reads an HEVCDecoderConfigurationRecord (14496-15 8.3.3.1).
func (t *mp4Track) readHEVCConfig(r []byte) error {
	if len(r) < 23 {
		return fmt.Errorf("MP4: a short hvcC")
	}
	t.lengthSize = int(r[21]&3) + 1
	arrays := int(r[22])
	i := 23
	for a := 0; a < arrays; a++ {
		if i+3 > len(r) {
			return fmt.Errorf("MP4: hvcC ends inside its arrays")
		}
		n := int(binary.BigEndian.Uint16(r[i+1:]))
		i += 3
		for k := 0; k < n; k++ {
			nal, next, err := configNAL(r, i)
			if err != nil {
				return err
			}
			t.paramSets = append(t.paramSets, nal)
			i = next
		}
	}
	return nil
}

// configNAL reads a 16-bit length and the NAL unit after it.
func configNAL(r []byte, i int) ([]byte, int, error) {
	if i+2 > len(r) {
		return nil, 0, fmt.Errorf("MP4: a decoder configuration record ends inside a length")
	}
	n := int(binary.BigEndian.Uint16(r[i:]))
	if i+2+n > len(r) {
		return nil, 0, fmt.Errorf("MP4: a decoder configuration record ends inside a NAL unit")
	}
	return r[i+2 : i+2+n], i + 2 + n, nil
}

// readMoof reads the track fragments of a movie fragment (14496-12 8.8).
func readMoof(src io.ReaderAt, moof, body, end int64, byID map[uint32]*mp4Track) error {
	return mp4Boxes(src, body, end, func(typ string, body, end int64) error {
		if typ != "traf" {
			return nil
		}
		var t *mp4Track
		base := moof
		var duration, size, flags uint32
		var decodeTime int64 = -1
		return mp4Boxes(src, body, end, func(typ string, body, end int64) error {
			b, err := mp4Read(src, body, end, mp4MaxTable)
			if err != nil {
				return err
			}
			switch typ {
			case "tfhd":
				if len(b) < 8 {
					return fmt.Errorf("MP4: a short tfhd")
				}
				tf := binary.BigEndian.Uint32(b) & 0xFFFFFF
				if t = byID[binary.BigEndian.Uint32(b[4:])]; t == nil {
					return nil
				}
				duration, size, flags = t.defaultDuration, t.defaultSize, t.defaultFlags
				i := 8
				read := func(n int) uint64 {
					if i+n > len(b) {
						i = len(b) + 1
						return 0
					}
					var v uint64
					for k := 0; k < n; k++ {
						v = v<<8 | uint64(b[i+k])
					}
					i += n
					return v
				}
				if tf&0x1 != 0 {
					base = int64(read(8))
				}
				if tf&0x2 != 0 {
					read(4)
				}
				if tf&0x8 != 0 {
					duration = uint32(read(4))
				}
				if tf&0x10 != 0 {
					size = uint32(read(4))
				}
				if tf&0x20 != 0 {
					flags = uint32(read(4))
				}
				if i > len(b) {
					return fmt.Errorf("MP4: a short tfhd")
				}
			case "tfdt":
				if t == nil || len(b) < 8 {
					return nil
				}
				if b[0] == 1 && len(b) >= 12 {
					decodeTime = int64(binary.BigEndian.Uint64(b[4:]))
				} else {
					decodeTime = int64(binary.BigEndian.Uint32(b[4:]))
				}
			case "trun":
				if t == nil {
					return nil
				}
				return t.readTrun(b, base, decodeTime, duration, size, flags)
			}
			return nil
		})
	})
}

// readTrun adds the samples of a track run.
func (t *mp4Track) readTrun(b []byte, base, decodeTime int64, duration, size, flags uint32) error {
	if len(b) < 8 {
		return fmt.Errorf("MP4: a short trun")
	}
	tf := binary.BigEndian.Uint32(b) & 0xFFFFFF
	count := int(binary.BigEndian.Uint32(b[4:]))
	if len(t.samples)+count > mp4MaxSamples {
		return fmt.Errorf("MP4: more than %d samples", mp4MaxSamples)
	}
	i := 8
	at := base
	if tf&0x1 != 0 {
		if i+4 > len(b) {
			return fmt.Errorf("MP4: a short trun")
		}
		at = base + int64(int32(binary.BigEndian.Uint32(b[i:])))
		i += 4
	}
	firstFlags, hasFirst := uint32(0), false
	if tf&0x4 != 0 {
		if i+4 > len(b) {
			return fmt.Errorf("MP4: a short trun")
		}
		firstFlags, hasFirst = binary.BigEndian.Uint32(b[i:]), true
		i += 4
	}
	per := 0
	for _, bit := range []uint32{0x100, 0x200, 0x400, 0x800} {
		if tf&bit != 0 {
			per += 4
		}
	}
	if len(b) < i+per*count {
		return fmt.Errorf("MP4: trun lists %d samples and holds fewer", count)
	}
	dts := decodeTime
	if dts < 0 && len(t.samples) > 0 {
		last := t.samples[len(t.samples)-1]
		dts = last.dts + int64(duration)
	}
	if dts < 0 {
		dts = 0
	}
	for k := 0; k < count; k++ {
		d, s, f := duration, size, flags
		if k == 0 && hasFirst {
			f = firstFlags
		}
		var cto int32
		if tf&0x100 != 0 {
			d = binary.BigEndian.Uint32(b[i:])
			i += 4
		}
		if tf&0x200 != 0 {
			s = binary.BigEndian.Uint32(b[i:])
			i += 4
		}
		if tf&0x400 != 0 {
			f = binary.BigEndian.Uint32(b[i:])
			if k == 0 && hasFirst {
				f = firstFlags
			}
			i += 4
		}
		if tf&0x800 != 0 {
			cto = int32(binary.BigEndian.Uint32(b[i:]))
			i += 4
		}
		t.samples = append(t.samples, mp4Sample{offset: at, size: s, dts: dts, cto: cto,
			sync: f&0x10000 == 0})
		at += int64(s)
		dts += int64(d)
	}
	return nil
}

// bytesReaderAt reads a byte slice by offset.
type bytesReaderAt []byte

func (b bytesReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off >= int64(len(b)) {
		return 0, io.EOF
	}
	n := copy(p, b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
