package h264

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"hash"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// mvcView is a view other than the base of an MVC stream of
// conformanceStreams: the stream, the view's view_id, and the MD5 of its
// output, every picture in output order as JMVC writes the view's file,
// Y then Cb then Cr. jm is set when JM's decoder gives the same: it
// decodes two views (Stereo High), and the others only JMVC does.
type mvcView struct {
	path   string
	viewID int
	md5    string
	jm     bool
}

// mvcViews are the views other than the base of the MVC streams, checked
// against JMVC 8.5 (https://vcgit.hhi.fraunhofer.de/jvet/jmvc, commit
// 0d7ff39), the reference decoder of Annex H, and, for those it decodes,
// JM 19.1 (https://vcgit.hhi.fraunhofer.de/jvet/JM, commit 8b34eee); see
// testdata/MANIFEST for how they were built and run. The two agree on
// every view both decode.
var mvcViews = []mvcView{
	{"MVC/MVCDS-4.264", 2, "10eb62af1d466c19193cd886b5ef4177", true},
	{"MVC/MVCDS-5.264", 2, "e076cb77e0e944c93c49590abe163199", true},
	{"MVC/MVCDS-6.264", 2, "26cbdf1d13c0c1aade8007fc3d3cdc93", true},
	{"MVC/MVCDS1.264", 1, "ee492e7c6b28fa8cee019ddca4f2c5a9", true},
	{"MVC/MVCDS2.264", 1, "db290c34b0fa061e595f35ea55840d40", true},
	{"MVC/MVCDS3.264", 1, "86c5b96ff60ecf09b80bdb42754478f2", true},
	{"MVC/MVCICT-1.264", 1, "6f69a2819678202ce57336bd1f62e347", true},
	{"MVC/MVCICT-2.264", 1, "b11a91ee32705ca15ab52404ea3dcf18", true},
	{"MVC/MVCNV-2.264", 1, "c662647223762c4e61881200f93588ee", false},
	{"MVC/MVCNV-2.264", 2, "d9b7e827ec22e6494e0d1eadac6785a7", false},
	{"MVC/MVCNV-2.264", 3, "207c22445bee9339928d34bb0a3f02f7", false},
	{"MVC/MVCNV-2.264", 4, "9750e406f20525443a9c064a073b5faf", false},
	{"MVC/MVCNV-2.264", 5, "3af6f5c76731b3478d0aa7692c050890", false},
	{"MVC/MVCNV-2.264", 6, "6e2fca576cf2f7559c5997a44636b212", false},
	{"MVC/MVCNV-2.264", 7, "3f99300f35156d399845e758392eba7c", false},
	{"MVC/MVCNV-3.264", 1, "2d5cb50b6f84a1cb631a7c6d77aa7a10", false},
	{"MVC/MVCNV-3.264", 2, "a348cd5779387dca8156ea1f64583963", false},
	{"MVC/MVCNV1.264", 1, "adbba5e0825d77389d906c46becd6555", false},
	{"MVC/MVCNV1.264", 2, "d27943f945109b0b495d5832c58dbdf9", false},
	{"MVC/MVCNV4.264", 1, "5931c52e82b9429530b8fb6c17398c1e", false},
	{"MVC/MVCNV4.264", 2, "1e47385fea2c64b9f7c97355236beefc", false},
	{"MVC/MVCNV4.264", 3, "eccb59448b034ded1289f2201fc1ce5c", false},
	{"MVC/MVCRP_1.264", 1, "111b96d6caf8678dcdc597e9e3e5608c", true},
	{"MVC/MVCRP_2.264", 1, "5dc61db7e682982679042ef554968245", true},
	{"MVC/MVCRP_3.264", 1, "7d57344b40186e0a9253faade0f2aa4c", true},
	{"MVC/MVCRP_4.264", 1, "bbde66c44cec2854b4f5401ec03442c0", true},
	{"MVC/MVCRP_5.264", 1, "bbde66c44cec2854b4f5401ec03442c0", true},
	{"MVC/MVCRP_6.264", 1, "7d57344b40186e0a9253faade0f2aa4c", true},
	{"MVC/MVCSPS-1.264", 2, "39f8caa97dfd72e858893a83f41091f7", true},
	{"MVC/MVCSPS-2.264", 1, "850d60138ad2c757a7061e7df68d598b", false},
}

// TestConformanceMVCViews: every view of the MVC streams decodes as the
// reference decoders give it, every picture.
func TestConformanceMVCViews(t *testing.T) {
	dir := os.Getenv(conformanceVar)
	if dir == "" {
		t.Skipf("set %s to a directory of the H.264.1 conformance zips to run this", conformanceVar)
	}
	sums := map[string]string{}
	for _, c := range conformanceStreams {
		sums[c.path] = c.sha256
	}
	var views, pictures, refused, jmvcOnly int
	streams := map[string]bool{}
	for _, v := range mvcViews {
		streams[v.path] = true
	}
	for _, path := range slices.Sorted(maps.Keys(streams)) {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, _ := conformanceFiles(t, filepath.Join(dir, path), "", "", sums[path])
			ls, err := Layers(context.Background(), bytes.NewReader(data), int64(len(data)))
			if err != nil {
				t.Fatal(err)
			}
			byView := map[int]int{}
			ids := make([]int, len(ls))
			for i, l := range ls {
				byView[l.ViewID], ids[i] = l.ID, l.ID
			}
			hs := map[int]hash.Hash{}
			count := map[int]int{}
			err = DecodeLayers(context.Background(), bytes.NewReader(data), int64(len(data)), ids, func(f *LayerFrame) error {
				if f.Inter != nil {
					return f.Inter
				}
				if hs[f.Layer] == nil {
					hs[f.Layer] = md5.New()
				}
				writeFrame(hs[f.Layer], &f.Frame)
				count[f.Layer]++
				return nil
			})
			if errors.Is(err, ErrUnsupported) {
				refused++
				t.Skipf("%v", err)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range mvcViews {
				if v.path != path {
					continue
				}
				id, ok := byView[v.viewID]
				switch {
				case !ok || hs[id] == nil:
					t.Errorf("view %d: not decoded", v.viewID)
				case hex.EncodeToString(hs[id].Sum(nil)) != v.md5:
					t.Errorf("view %d: the MD5 of %d pictures is %x, want %s", v.viewID, count[id], hs[id].Sum(nil), v.md5)
				default:
					views++
					pictures += count[id]
					if !v.jm {
						jmvcOnly++
					}
				}
			}
		})
	}
	// CI checks this line, so that a skipped run does not pass.
	t.Logf("%d MVC streams: %d views, %d pictures match the reference decoders' (%d views JMVC's alone); %d streams refused",
		len(streams), views, pictures, jmvcOnly, refused)
}
