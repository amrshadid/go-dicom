package video

import (
	"bytes"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The fuzz targets give every parser of the package bytes from anywhere: no
// input may make one panic, hang or allocate past the sizes it declares.

// seedStreams adds the test streams to a fuzz corpus.
func seedStreams(f *testing.F) {
	names, err := filepath.Glob(filepath.Join(testdataDir, "*"))
	if err != nil {
		f.Fatal(err)
	}
	for _, n := range names {
		if b, err := os.ReadFile(n); err == nil && len(b) < 1<<16 {
			f.Add(b)
		}
	}
}

// seedNALs adds the NAL units of the Annex B test streams, without their
// headers, so that the header parsers start from real payloads.
func seedNALs(f *testing.F, name string) {
	for _, n := range nalsOf(readTestdata(f, name)) {
		if len(n) > 2 {
			f.Add(n)
		}
	}
}

func FuzzScan(f *testing.F) {
	seedStreams(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := Scan(bytes.NewReader(b), int64(len(b)))
		if err == nil && len(s.Frames) > len(s.Pictures) {
			t.Fatalf("%d frames of %d pictures", len(s.Frames), len(s.Pictures))
		}
		// and as the second view of an H.264 MVC stream
		s, err = ScanAVCView(bytes.NewReader(b), int64(len(b)), 1)
		if err == nil && len(s.Frames) > len(s.Pictures) {
			t.Fatalf("view 1: %d frames of %d pictures", len(s.Frames), len(s.Pictures))
		}
	})
}

func FuzzRemuxMP4(f *testing.F) {
	seedStreams(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = RemuxMP4(io.Discard, bytes.NewReader(b), int64(len(b)))
	})
}

func FuzzWriteElementaryStream(f *testing.F) {
	seedStreams(f)
	f.Fuzz(func(t *testing.T, b []byte) {
		_ = WriteElementaryStream(io.Discard, bytes.NewReader(b), int64(len(b)))
	})
}

func FuzzTS(f *testing.F) {
	for _, n := range []string{"mpeg2.ts", "avc.ts", "hevc.ts"} {
		f.Add(readTestdata(f, n))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		l, ok := detectTS(b)
		if !ok {
			return
		}
		tables, err := readTSTables(bytes.NewReader(b), int64(len(b)), l)
		if err != nil || len(tables.streams) == 0 {
			return
		}
		sc := newStartScanner(func(unit) error { return nil })
		_, _ = demuxTS(bytes.NewReader(b), int64(len(b)), l, tables.streams[0].pid, sc)
	})
}

func FuzzPS(f *testing.F) {
	f.Add(readTestdata(f, "mpeg2.mpg"))
	f.Fuzz(func(t *testing.T, b []byte) {
		sc := newStartScanner(func(unit) error { return nil })
		_, _ = demuxPS(bytes.NewReader(b), int64(len(b)), sc, MaxUnit)
	})
}

func FuzzMP4(f *testing.F) {
	f.Add(readTestdata(f, "avc.mp4"))
	f.Add(readTestdata(f, "hevc.mp4"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = readMP4(bytes.NewReader(b), int64(len(b)))
	})
}

// FuzzAVCHeaders parses its input as each H.264 header in turn, the later
// ones against the parameter sets the earlier ones found, and as a subset
// sequence parameter set and an MVC NAL unit header.
func FuzzAVCHeaders(f *testing.F) {
	seedNALs(f, "avc.264")
	f.Add(mvcSubsetSPS)
	f.Add(mvcSliceExt)
	f.Fuzz(func(t *testing.T, nal []byte) {
		if len(nal) < 2 {
			return
		}
		rbsp := unescape(nal[1:])
		var spss [avcMaxSPS]*AVCSPS
		var ppss [avcMaxPPS]*AVCPPS
		if sps, err := parseAVCSPS(rbsp); err == nil {
			spss[sps.ID] = sps
			_, _ = AVCProfileName(sps.ProfileIDC, sps.ConstraintFlags), AVCLevelName(sps.ProfileIDC, sps.ConstraintFlags, sps.LevelIDC)
		}
		if sps, err := ParseAVCSubsetSPS(rbsp); err == nil && sps.MVC != nil {
			for _, v := range sps.MVC.ViewIDs {
				_ = sps.MVC.VOIdx(v)
			}
		}
		_, _ = ParseAVCMVCHeader(nal)
		if pps, err := parseAVCPPS(rbsp, &spss); err == nil {
			ppss[pps.ID] = pps
		}
		_, _ = parseAVCSliceHeader(rbsp, int(nal[0]&0x1F), int(nal[0]>>5&3), &spss, &ppss)
	})
}

// FuzzHEVCHeaders parses its inputs as an H.265 sequence parameter set, a
// picture parameter set and a slice segment header, the slice against the
// sets when they parse: so the fuzzer reaches the header of a P or B slice,
// its reference picture lists and pred_weight_table(), which need both.
// Each input is also parsed as every header on its own. The seeds include
// the slices of hevc-444.265 against its parameter sets with the screen
// content extensions added (internal/hevc's withRangeExtensions writes
// them): the current picture as a reference, whole sample vectors, palette
// predictors and the adaptive color transform.
func FuzzHEVCHeaders(f *testing.F) {
	sccSPS, _ := hex.DecodeString("4201010408000003009c0800000300001e900410626cb2b2dc995e02d010000003001000000301919000624b40016a30a2c612eee000")
	sccPPS, _ := hex.DecodeString("4401c077183108b2084b56cd8005a8c28b184bbc00")
	for _, n := range nalsOf(readTestdata(f, "hevc-444.265")) {
		if len(n) > 2 && int(n[0]>>1&0x3F) < 32 {
			f.Add([]byte(nil), sccSPS, sccPPS, n)
		}
	}
	for _, name := range []string{"hevc.265", "hevc-inter.265", "hevc-444.265", "hevc-layers.265"} {
		var vps, sps, pps []byte
		for _, n := range nalsOf(readTestdata(f, name)) {
			if len(n) < 3 {
				continue
			}
			switch int(n[0] >> 1 & 0x3F) {
			case hevcVPS:
				vps = n
			case hevcSPS:
				sps = n
			case hevcPPS:
				pps = n
			default:
				if sps != nil && pps != nil {
					f.Add(vps, sps, pps, n)
				}
			}
		}
	}
	f.Fuzz(func(t *testing.T, vpsNAL, spsNAL, ppsNAL, nal []byte) {
		var spss [hevcMaxSPS]*HEVCSPS
		var ppss [hevcMaxPPS]*HEVCPPS
		var vps *HEVCVPS
		if len(vpsNAL) > 2 {
			if v, err := ParseHEVCVPS(unescape(vpsNAL[2:])); err == nil {
				vps = v
				for _, l := range v.Layers {
					if v.Layer(l.ID) == nil {
						t.Fatalf("layer %d is not found", l.ID)
					}
					if l.RepFormat >= len(v.RepFormats) && len(v.RepFormats) > 0 {
						t.Fatalf("layer %d has rep format %d of %d", l.ID, l.RepFormat, len(v.RepFormats))
					}
				}
			}
		}
		layer := 0
		if len(nal) > 1 {
			layer = int(nal[0]&1)<<5 | int(nal[1]>>3)
		}
		for _, n := range [][]byte{spsNAL, ppsNAL, nal} {
			if len(n) < 3 {
				continue
			}
			rbsp := unescape(n[2:])
			if sps, err := parseHEVCSPS(rbsp); err == nil {
				spss[sps.ID] = sps
				_, _ = HEVCProfileName(sps.PTL), HEVCLevelName(sps.PTL.LevelIDC)
			}
			if layer > 0 {
				if sps, err := ParseHEVCSPSLayer(rbsp, layer, vps); err == nil {
					spss[sps.ID] = sps
				}
			}
			if pps, err := parseHEVCPPS(rbsp); err == nil {
				ppss[pps.ID] = pps
			}
		}
		if len(nal) < 3 {
			return
		}
		s, err := ParseHEVCLayerSlice(unescape(nal[2:]), int(nal[0]>>1&0x3F), int(nal[1]&7)-1, layer, vps,
			&spss, &ppss)
		if err != nil || s == nil {
			return
		}
		if len(s.RefLayers) > 0 {
			l := vps.Layer(layer)
			for _, id := range s.RefLayers {
				if l == nil || !slices.Contains(l.RefLayers, id) {
					t.Fatalf("inter-layer reference %d of layer %d is not a reference layer", id, layer)
				}
			}
		}
		if s.Dependent || s.Intra() {
			return
		}
		// What a decoder indexes by the header's own counts.
		for l := range 2 {
			if s.NumRefIdx[l] > 15 || s.ListEntry[l] != nil && len(s.ListEntry[l]) != s.NumRefIdx[l] {
				t.Fatalf("list %d: %d references, %d entries", l, s.NumRefIdx[l], len(s.ListEntry[l]))
			}
			for _, e := range s.ListEntry[l] {
				if e < 0 || e >= s.NumPicTotalCurr {
					t.Fatalf("list_entry_l%d %d of %d pictures", l, e, s.NumPicTotalCurr)
				}
			}
		}
		if s.MaxNumMergeCand < 1 || s.MaxNumMergeCand > 5 {
			t.Fatalf("MaxNumMergeCand %d", s.MaxNumMergeCand)
		}
	})
}

// FuzzMPEG2Headers parses its input as each MPEG-2 header and extension.
func FuzzMPEG2Headers(f *testing.F) {
	for _, u := range bytes.Split(readTestdata(f, "mpeg2.mpg"), []byte{0, 0, 1}) {
		if len(u) > 1 && len(u) < 256 {
			f.Add(u[1:])
		}
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		if s, err := ParseMPEG2Sequence(payload); err == nil {
			_ = s.Extend(payload)
			_, _ = s.FrameRate()
			_, _ = s.CodedSize()
			_, _ = s.Profile(), s.Level()
		}
		if p, err := ParseMPEG2Picture(payload); err == nil {
			_ = p.Extend(payload)
		}
	})
}
