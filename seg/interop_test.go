package seg_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"math"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/seg"
)

// writeMark writes the series (in file order) and the segmentation of the mark
// on it, and returns the paths: sources first, then the segmentation.
func writeMark(t *testing.T, opts seg.WriteOptions) (dir string, sources []string, segPath string, series []*dataset.Dataset) {
	t.Helper()
	dir = t.TempDir()
	series = mrSeries(t)
	sources = writeSeries(t, dir, series)
	ds, err := seg.New(series, lPlanes(series), opts)
	if err != nil {
		t.Fatal(err)
	}
	return dir, sources, writeFile(t, dir, ds), series
}

// highdicomRead reads the segmentation with highdicom, as the criteria say:
// the mask of segment 1 on every source instance, by SOP Instance UID, and the
// source instance each frame refers to, read with pydicom.
const highdicomRead = `
import sys, json, numpy as np, pydicom, highdicom as hd
segpath, sources = sys.argv[1], sys.argv[2:]
uids = [pydicom.dcmread(p).SOPInstanceUID for p in sources]
s = hd.seg.segread(segpath)
arr = s.get_pixels_by_source_instance(source_sop_instance_uids=uids, segment_numbers=[1])
d = pydicom.dcmread(segpath)
refs = [f.DerivationImageSequence[0].SourceImageSequence[0].ReferencedSOPInstanceUID
        for f in d.PerFrameFunctionalGroupsSequence]
print(json.dumps({"shape": list(arr.shape), "dtype": str(arr.dtype),
                  "pixels": arr.astype(np.uint8).tobytes().hex(), "refs": refs, "uids": uids}))
`

// TestHighdicomReadsTheMarkBitForBit: highdicom's own reader gets, for every
// source instance, exactly the mask that was given, and each frame's Derivation
// Image names the source instance the plane was made from.
func TestHighdicomReadsTheMarkBitForBit(t *testing.T) {
	python, version := outsidetools.Python(t)
	t.Logf("highdicom %s", version)
	// pydicom 3.0.2 does not know Deflated Image Frame Compression, and
	// highdicom refuses a file in a syntax it cannot place, so that syntax is
	// checked by the other readers (this package, dcmqi's decoder when it takes
	// it, dciodvfy on the decoded copy) and not by this one.
	for name, ts := range map[string]string{"explicit": ""} {
		opts := baseOptions()
		opts.TransferSyntax = ts
		_, sources, segPath, series := writeMark(t, opts)
		out := outsidetools.RunPython(t, python, highdicomRead, append([]string{segPath}, sources...)...)
		var got struct {
			Shape  []int
			Pixels string
			Refs   []string
			Uids   []string
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%s: %v: %.200s", name, err, out)
		}
		pixels, _ := hex.DecodeString(got.Pixels)
		var want []byte
		for k := range series {
			if k >= 4 && k <= 6 {
				want = append(want, lMask(k)...)
			} else {
				want = append(want, make([]byte, mrRows*mrCols)...)
			}
		}
		if !bytes.Equal(pixels, want) {
			t.Errorf("%s: highdicom's mask stack %v is not the input", name, got.Shape)
		}
		for i, k := range []int{4, 5, 6} {
			if got.Refs[i] != sopUID(series[k]) {
				t.Errorf("%s: frame %d refers to %s, made from %s", name, i+1, got.Refs[i], sopUID(series[k]))
			}
		}
	}
}

// centroidScript computes, with pydicom and numpy and nothing of this
// package, the patient-space centroid of the set pixels of a segmentation from
// the segmentation alone: each pixel's index times Pixel Spacing along the row
// and column direction from Image Position (Patient). It also gives, for each
// frame, the patient position of the last pixel set in row-major order, the end
// of the foot of the L.
const centroidScript = `
import sys, json, numpy as np, pydicom
d = pydicom.dcmread(sys.argv[1])
shared = d.SharedFunctionalGroupsSequence[0]
iop = [float(v) for v in shared.PlaneOrientationSequence[0].ImageOrientationPatient]
ps = [float(v) for v in shared.PixelMeasuresSequence[0].PixelSpacing]
row_dir, col_dir = np.array(iop[:3]), np.array(iop[3:])
arr = d.pixel_array
if arr.ndim == 2: arr = arr[None]
total, count, feet = np.zeros(3), 0, []
for i, f in enumerate(d.PerFrameFunctionalGroupsSequence):
    ipp = np.array([float(v) for v in f.PlanePositionSequence[0].ImagePositionPatient])
    rows, cols = np.nonzero(arr[i])
    pos = ipp[None, :] + cols[:, None] * ps[1] * row_dir[None, :] + rows[:, None] * ps[0] * col_dir[None, :]
    total += pos.sum(axis=0); count += len(rows)
    flat = np.flatnonzero(arr[i].ravel())[-1]
    r, c = divmod(int(flat), arr.shape[2])
    feet.append((ipp + c * ps[1] * row_dir + r * ps[0] * col_dir).tolist())
print(json.dumps({"centroid": (total / count).tolist(), "feet": feet, "count": count}))
`

// TestMarkLiesWhereItWasMarkedInPatientSpace: a script that knows nothing of
// this package places the mark from the segmentation alone, and its centroid is
// the one computed from the source series' geometry and the original masks,
// within 0.01 mm, as is the end of the L's foot on each slice. A transposed,
// flipped or shifted overlay fails both.
func TestMarkLiesWhereItWasMarkedInPatientSpace(t *testing.T) {
	python, _ := outsidetools.Python(t)
	_, _, segPath, _ := writeMark(t, baseOptions())
	out := outsidetools.RunPython(t, python, centroidScript, segPath)
	var got struct {
		Centroid [3]float64
		Feet     [][3]float64
		Count    int
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var sum [3]float64
	count := 0
	for _, k := range []int{4, 5, 6} {
		m := lMask(k)
		for i, v := range m {
			if v == 0 {
				continue
			}
			p := voxel(k, i/mrCols, i%mrCols)
			for c := range sum {
				sum[c] += p[c]
			}
			count++
		}
	}
	if got.Count != count {
		t.Fatalf("%d pixels set, want %d", got.Count, count)
	}
	for c := range sum {
		if want := sum[c] / float64(count); math.Abs(got.Centroid[c]-want) > 0.01 {
			t.Errorf("centroid %v, want %v from the source geometry", got.Centroid, [3]float64{sum[0] / float64(count), sum[1] / float64(count), sum[2] / float64(count)})
			break
		}
	}
	for i, k := range []int{4, 5, 6} {
		r, c := lFoot(k)
		want := voxel(k, r, c)
		for a := range want {
			if math.Abs(got.Feet[i][a]-want[a]) > 0.01 {
				t.Errorf("slice %d: the end of the foot is at %v, want %v", k, got.Feet[i], want)
				break
			}
		}
	}
}

// TestDciodvfyAcceptsTheSegmentation: David Clunie's verifier finds no error in
// the BINARY segmentation, in either syntax. What it finds that validate does
// not is listed in the log of the test, for the record.
func TestDciodvfyAcceptsTheSegmentation(t *testing.T) {
	for name, ts := range map[string]string{"explicit": "", "deflated": compress.DeflatedImageFrameCompression} {
		opts := baseOptions()
		opts.TransferSyntax = ts
		_, _, segPath, _ := writeMark(t, opts)
		if ts != "" {
			// The verifier of this snapshot does not know Deflated Image Frame
			// Compression (PS3.5 8.2.7): it reads the pixel data as native and
			// stops at the encapsulation. The frames are checked as decoded,
			// the other attributes as they are; the object is the same.
			df, err := filereader.ReadFile(context.Background(), segPath, filereader.ReadOptions{})
			if err != nil {
				t.Fatal(err)
			}
			native := df.GetDataset()
			if err := native.DecompressInPlace(); err != nil {
				t.Fatal(err)
			}
			segPath = writeFile(t, t.TempDir(), native)
		}
		result := outsidetools.Verify(t, segPath)
		t.Logf("%s: dciodvfy %d errors, %d warnings", name, len(result.Errors), len(result.Warnings))
		for _, line := range result.Errors {
			t.Errorf("%s: dciodvfy: %s", name, line)
		}
		for _, line := range result.Warnings {
			t.Logf("%s: warning: %s", name, line)
		}
		if !result.Known {
			t.Errorf("%s: dciodvfy does not know the Segmentation IOD: %s", name, result.Output)
		}
	}
}

// nrrdScript reads the voxels of the NRRD dcmqi writes, with numpy and the
// standard library: a header of key: value lines, a blank line, then the data,
// raw or gzipped.
const nrrdScript = `
import sys, json, gzip, numpy as np
raw = open(sys.argv[1], 'rb').read()
head, _, body = raw.partition(b'\n\n')
fields = {}
for line in head.decode().split('\n')[1:]:
    if ': ' in line:
        k, v = line.split(': ', 1); fields[k] = v
sizes = [int(v) for v in fields['sizes'].split()]
if fields.get('encoding') in ('gzip', 'gz'): body = gzip.decompress(body)
types = {'unsigned char': 'u1', 'uchar': 'u1', 'uint8': 'u1', 'unsigned short': '<u2', 'ushort': '<u2', 'short': '<i2', 'int16': '<i2'}
arr = np.frombuffer(body, dtype=types[fields['type']]).reshape(sizes[::-1])
print(json.dumps({"sizes": sizes, "space": fields.get('space'), "dirs": fields.get('space directions'),
                  "origin": fields.get('space origin'), "pixels": (arr != 0).astype(np.uint8).tobytes().hex()}))
`

// TestDcmqiReadsTheMark: dcmqi's segimage2itkimage reads the segmentation into
// a volume whose set voxels are the mask, slice for slice.
func TestDcmqiReadsTheMark(t *testing.T) {
	python, _ := outsidetools.Python(t)
	tool := outsidetools.Dcmqi(t, "segimage2itkimage")
	_, _, segPath, _ := writeMark(t, baseOptions())
	outDir := t.TempDir()
	if out, err := execCommand(tool, "--inputDICOM", segPath, "--outputDirectory", outDir, "--outputType", "nrrd"); err != nil {
		t.Fatalf("segimage2itkimage: %v: %s", err, out)
	}
	files, _ := filepath.Glob(filepath.Join(outDir, "*.nrrd"))
	if len(files) != 1 {
		t.Fatalf("dcmqi wrote %v", files)
	}
	out := outsidetools.RunPython(t, python, nrrdScript, files[0])
	var got struct {
		Sizes  []int
		Pixels string
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	pixels, _ := hex.DecodeString(got.Pixels)
	var want []byte
	for _, k := range []int{4, 5, 6} {
		want = append(want, lMask(k)...)
	}
	if len(got.Sizes) != 3 || got.Sizes[0] != mrCols || got.Sizes[1] != mrRows || got.Sizes[2] != 3 {
		t.Fatalf("dcmqi's volume is %v, want [%d %d 3]", got.Sizes, mrCols, mrRows)
	}
	if !bytes.Equal(pixels, want) {
		t.Errorf("dcmqi's voxels are not the mask (%d set, want %d)", countSet(pixels), countSet(want))
	}
}

func countSet(b []byte) int {
	n := 0
	for _, v := range b {
		if v != 0 {
			n++
		}
	}
	return n
}

func execCommand(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
