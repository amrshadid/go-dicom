package video

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// conformanceVar names a directory holding ITU-T H.264.1 conformance
// bitstreams, the zips below unpacked there each into a directory of its
// own name. They are too large to commit (2 to 18 MB each), so they are
// pinned by the SHA-256 of the bitstream and fetched by hand:
//
//	https://www.itu.int/wftp3/av-arch/jvt-site/draft_conformance/AVCv1/<zip>
//	https://www.itu.int/wftp3/av-arch/jvt-site/draft_conformance/FRExt/<zip>
const conformanceVar = "GODICOM_VIDEO_CONFORMANCE"

// conformanceStreams are the field-coded streams of H.264.1: field pictures
// paired into frames (PAFF), MBAFF frames among field pairs, memory
// management of fields, and SEI.
var conformanceStreams = []struct {
	zip, path, sha256 string
}{
	{"AVCv1/Sharp_MP_PAFF_1r2.zip", "Sharp_MP_PAFF_1r2/Sharp_MP_PAFF_1r2.jvt", "541df810a033d64a2706d25cc335b80d562041af586f3f622d2d1d79566bd588"},
	{"AVCv1/CVSE3_Sony_H.zip", "CVSE3_Sony_H/CVSE3_Sony_H.jsv", "abe5743d9ee4e94fed9f203b6eaec147a0654c865407dd1b27a18917f141f827"},
	{"AVCv1/CAPAMA3_Sand_F.zip", "CAPAMA3_Sand_F/CAPAMA3_Sand_F.264", "a6490cfa63b5a3a8ce7e0a9d64af5dc2b32a1e66d2f0630bbcb182dceeef336c"},
	{"AVCv1/MR9_BT_B.zip", "MR9_BT_B/MR9_BT_B.h264", "dd2712e64c602bfd5b79b1eff6ac9ed5826bd3619b0d70653850768ab95c4817"},
	{"FRExt/HCAFF1_HHI_B.zip", "HCAFF1_HHI_B/HCAFF1_HHI.264", "752efafeb176bbf622565e5b3853c82e35bb50143e7175239802576b18e9f22c"},
	{"FRExt/HCAMFF1_HHI_B.zip", "HCAMFF1_HHI_B/HCAMFF1_HHI.264", "329608bd31d8f56a8250e69b17d2add59faeff86815d135761e227d491d774fc"},
}

// TestProbeAgreesOnConformanceStreams: on the field-coded conformance
// streams, Probe counts the frames ffprobe counts, and finds the same key
// and intra frames in output order.
func TestProbeAgreesOnConformanceStreams(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.264.1 conformance streams to run this", conformanceVar)
	}
	for _, c := range conformanceStreams {
		path := filepath.Join(dir, c.path)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Logf("%s: not there (%v); fetch %s", c.path, err, c.zip)
			continue
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != c.sha256 {
			t.Errorf("%s: not the pinned stream", c.path)
			continue
		}
		t.Run(filepath.Base(c.path), func(t *testing.T) {
			info, err := Probe(bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			streams := ffprobe(t, path)
			if len(streams) == 0 {
				t.Fatal("ffprobe found no stream")
			}
			want, _ := strconv.Atoi(streams[0].ReadFrames)
			if info.Frames != want || info.Width != streams[0].Width || info.Height != streams[0].Height {
				t.Errorf("Probe: %v; ffprobe: %dx%d, %d frames", info, streams[0].Width, streams[0].Height, want)
			}
			if len(info.Warnings) != 0 {
				t.Errorf("warnings: %q", info.Warnings)
			}
			types, keys := ffprobeFrameTypes(t, path)
			var intra []int
			for i, typ := range types {
				if typ == "I" {
					intra = append(intra, i)
				}
			}
			if !equalInts(info.RandomAccess, keys) {
				t.Errorf("key frames %v, ffprobe %v", info.RandomAccess, keys)
			}
			// ffprobe types a field pair by its first field, so an I field
			// paired with a P field is an I frame to it; Probe counts such
			// a frame intra only when the I field is IDR, as the P field
			// may otherwise refer to other frames.
			for _, i := range info.IntraFrames {
				if !slices.Contains(intra, i) {
					t.Errorf("frame %d is intra, and ffprobe types it %s", i, types[i])
				}
			}
			for _, k := range keys {
				if !slices.Contains(info.IntraFrames, k) {
					t.Errorf("key frame %d is not intra", k)
				}
			}
		})
	}
}
