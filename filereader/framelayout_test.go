package filereader

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
)

// An archive that keeps its own index of byte ranges cannot draw or decode
// the frames of a big endian, deflated or 1-bit file from them: big endian
// samples need reversing in units counted from the start of the value, a
// deflated file has no ranges of its own bytes, and a 1-bit frame may begin
// inside a byte. LayoutOf and NativeFrame are that step, exported; FrameReader
// is built on them, so the two cannot drift apart.

// layoutOracleScript writes three files with pydicom: 1-bit, 3 x 5, 7 frames
// in little and big endian, and 8-bit in OW, 3 x 3, 5 frames, big endian, and
// prints for each frame of those and of pydicom's big endian, deflated and
// 1-bit files "<path> <frame> <sha256>" of the frame as FrameReader gives it:
// samples little endian in the file's planar layout, a 1-bit frame packed
// from bit 0.
const layoutOracleScript = `
import hashlib, os, sys
import numpy as np
import pydicom
from pydicom.data import get_testdata_file
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.pixels import pixel_array, pack_bits
from pydicom.uid import ExplicitVRLittleEndian, ExplicitVRBigEndian

out = sys.argv[1]


def base(syntax, rows, cols, frames, bits):
    ds = Dataset()
    ds.file_meta = FileMetaDataset()
    ds.file_meta.TransferSyntaxUID = syntax
    ds.file_meta.MediaStorageSOPClassUID = "1.2.840.10008.5.1.4.1.1.7.1"
    ds.file_meta.MediaStorageSOPInstanceUID = "1.2.826.0.1.3680043.10.511.9.%d.%d" % (bits, len(syntax))
    ds.SOPClassUID = ds.file_meta.MediaStorageSOPClassUID
    ds.SOPInstanceUID = ds.file_meta.MediaStorageSOPInstanceUID
    ds.Rows, ds.Columns, ds.NumberOfFrames = rows, cols, frames
    ds.SamplesPerPixel, ds.PhotometricInterpretation = 1, "MONOCHROME2"
    ds.BitsAllocated, ds.BitsStored, ds.HighBit, ds.PixelRepresentation = bits, bits, bits - 1, 0
    return ds


def save(ds, name, little, raw, vr):
    if not little:
        # OW in a big endian file holds 16-bit words, so the bytes of each
        # pair are reversed (PS3.5 A.3 in PS3.5 2016b).
        raw = bytearray(raw + (b"\0" if len(raw) % 2 else b""))
        raw[0::2], raw[1::2] = raw[1::2], raw[0::2]
        raw = bytes(raw)
    ds.add_new(0x7FE00010, vr, raw)
    path = os.path.join(out, name)
    ds.save_as(path, enforce_file_format=True, little_endian=little, implicit_vr=False)
    return path


rng = np.random.default_rng(7)
paths = []
# 1-bit, 3 x 5, 7 frames: 15 bits a frame, so every frame after the first
# begins inside a byte.
bits = rng.integers(0, 2, (7, 3, 5), dtype=np.uint8)
for little, syntax in ((True, ExplicitVRLittleEndian), (False, ExplicitVRBigEndian)):
    ds = base(syntax, 3, 5, 7, 1)
    paths.append(save(ds, "onebit_%s.dcm" % ("le" if little else "be"), little, pack_bits(bits), "OW"))
# 8-bit in OW, 3 x 3, 5 frames, big endian: 9 bytes a frame, so frames share
# the pairs the value is reversed in.
eight = rng.integers(0, 256, (5, 3, 3), dtype=np.uint8)
ds = base(ExplicitVRBigEndian, 3, 3, 5, 8)
paths.append(save(ds, "eight_ow_be.dcm", False, eight.tobytes(), "OW"))

test_files = os.path.dirname(get_testdata_file("CT_small.dcm"))
for name in ["MR_small_bigendian.dcm", "ExplVR_BigEnd.dcm", "SC_rgb_small_odd_big_endian.dcm",
             "rtdose_expb.dcm", "image_dfl.dcm", "liver_1frame.dcm", "liver_expb_1frame.dcm"]:
    paths.append(os.path.join(test_files, name))
paths.append(get_testdata_file("liver.dcm"))

for path in paths:
    ds = pydicom.dcmread(path)
    # pydicom 3.0 does not reverse the 16-bit words of a 1-bit OW value in a
    # big endian file, where DCMTK's dcm2img does; the bits are the ones the
    # little endian copy holds.
    source = path.replace("onebit_be", "onebit_le")
    arr = pixel_array(pydicom.dcmread(source), raw=True)
    frames = int(ds.get("NumberOfFrames", 1) or 1)
    if frames == 1:
        arr = arr[np.newaxis]
    for i, frame in enumerate(arr):
        if ds.BitsAllocated == 1:
            data = np.packbits(frame.astype(np.uint8).ravel(), bitorder="little").tobytes()
        else:
            if ds.SamplesPerPixel > 1 and ds.get("PlanarConfiguration", 0) == 1:
                frame = np.moveaxis(frame, -1, 0)
            data = np.ascontiguousarray(frame).astype(frame.dtype.newbyteorder("<")).tobytes()
        print(path, i, hashlib.sha256(data).hexdigest())
`

// TestNativeFrameEqualsFrameReaderAndPydicom: for every frame of each file,
// the stored bytes LayoutOf names, read from the file (or from the inflated
// data set of a deflated one) and put through NativeFrame, equal
// FrameReader.ReadFrame, and both equal the frame pydicom's pixel_array
// gives.
func TestNativeFrameEqualsFrameReaderAndPydicom(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	out := outsidetools.RunPython(t, python, layoutOracleScript, t.TempDir())
	want := map[string][]string{}
	var order []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			t.Fatalf("pydicom printed %q", line)
		}
		if _, ok := want[fields[0]]; !ok {
			order = append(order, fields[0])
		}
		want[fields[0]] = append(want[fields[0]], fields[2])
	}
	if len(order) != 11 {
		t.Fatalf("pydicom gave %d files, want 11", len(order))
	}
	for _, path := range order {
		name := path[strings.LastIndex(path, "/")+1:]
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		df := wholeFileWith(t, data, ReadOptions{SkipBulkData: true})
		src := df.ValueSource(bytes.NewReader(data))
		reader, err := df.FrameReader(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if reader.Frames() != len(want[path]) {
			t.Fatalf("%s: %d frames, pydicom %d", name, reader.Frames(), len(want[path]))
		}
		for i := range want[path] {
			l, err := df.LayoutOf(i)
			if err != nil {
				t.Fatalf("%s frame %d: %v", name, i, err)
			}
			if l.Inflated != df.Deflated || l.Encapsulated {
				t.Errorf("%s frame %d: layout %+v", name, i, l)
			}
			stored := make([]byte, l.Length)
			if _, err := src.ReadAt(stored, l.Offset); err != nil && err != io.EOF {
				t.Fatalf("%s frame %d: %v", name, i, err)
			}
			kept := append([]byte(nil), stored...)
			native, err := NativeFrame(stored, l)
			if err != nil {
				t.Fatalf("%s frame %d: %v", name, i, err)
			}
			if !bytes.Equal(stored, kept) {
				t.Errorf("%s frame %d: NativeFrame changed the bytes it was given", name, i)
			}
			read, err := reader.ReadFrame(i)
			if err != nil {
				t.Fatalf("%s frame %d: %v", name, i, err)
			}
			if !bytes.Equal(native, read) {
				t.Errorf("%s frame %d: NativeFrame and ReadFrame differ", name, i)
			}
			sum := sha256.Sum256(native)
			if got := hex.EncodeToString(sum[:]); got != want[path][i] {
				t.Errorf("%s frame %d: not the frame pydicom gives (layout %+v)", name, i, l)
			}
		}
	}
}

// laidOutFrames is a dataset.FrameReader that reads each frame the way an
// archive with its own index would: by the layout LayoutOf gave, through
// NativeFrame, with no FrameReader.
type laidOutFrames struct {
	src     io.ReaderAt
	layouts []FrameLayout
}

func (r laidOutFrames) ReadFrame(i int) ([]byte, error) {
	l := r.layouts[i]
	stored := make([]byte, l.Length)
	if _, err := r.src.ReadAt(stored, l.Offset); err != nil && err != io.EOF {
		return nil, err
	}
	return NativeFrame(stored, l)
}

func (r laidOutFrames) ReadFrameBytes(i int, offset int64, p []byte) error {
	frame, err := r.ReadFrame(i)
	if err != nil {
		return err
	}
	copy(p, frame[offset:])
	return nil
}

// TestRenderingFromLaidOutFramesEqualsFrameReader: a picture rendered from
// frames read through layouts is the picture rendered from FrameReader, for
// the generated 1-bit and big endian images, whose frames begin inside a
// byte or share a reversed pair with the frame before.
func TestRenderingFromLaidOutFramesEqualsFrameReader(t *testing.T) {
	python := outsidetools.PythonWith(t, "pydicom", "numpy")
	dir := t.TempDir()
	outsidetools.RunPython(t, python, layoutOracleScript, dir)
	for _, name := range []string{"onebit_le.dcm", "onebit_be.dcm", "eight_ow_be.dcm"} {
		data, err := os.ReadFile(dir + "/" + name)
		if err != nil {
			t.Fatal(err)
		}
		df := wholeFileWith(t, data, ReadOptions{SkipBulkData: true})
		reader, err := df.FrameReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		laid := laidOutFrames{src: bytes.NewReader(data)}
		list := make([]int, reader.Frames())
		for i := range list {
			list[i] = i
			l, err := df.LayoutOf(i)
			if err != nil {
				t.Fatal(err)
			}
			laid.layouts = append(laid.layouts, l)
		}
		render := func(frames dataset.FrameReader) [][]byte {
			var out [][]byte
			err := df.GetDataset().RenderFramesFrom(frames, list, nil, func(_ int, img image.Image) error {
				b := img.Bounds()
				pix := make([]byte, 0, b.Dx()*b.Dy())
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						r, _, _, _ := img.At(x, y).RGBA()
						pix = append(pix, byte(r>>8))
					}
				}
				out = append(out, pix)
				return nil
			})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			return out
		}
		if a, b := render(reader), render(laid); !reflect.DeepEqual(a, b) {
			t.Errorf("%s: the pictures from laid-out frames differ from FrameReader's", name)
		}
	}
}

// TestLayoutOfOnePackedFrame works one layout by hand: frame 1 of three 5 x 5
// 1-bit frames is bits 25 to 49, so bytes 3 to 6 of the value from bit 1.
func TestLayoutOfOnePackedFrame(t *testing.T) {
	var ds bytes.Buffer
	for _, attribute := range [][]byte{
		{0x28, 0x00, 0x02, 0x00, 'U', 'S', 2, 0, 1, 0},
		{0x28, 0x00, 0x08, 0x00, 'I', 'S', 2, 0, '3', ' '},
		{0x28, 0x00, 0x10, 0x00, 'U', 'S', 2, 0, 5, 0},
		{0x28, 0x00, 0x11, 0x00, 'U', 'S', 2, 0, 5, 0},
		{0x28, 0x00, 0x00, 0x01, 'U', 'S', 2, 0, 1, 0},
		{0xE0, 0x7F, 0x10, 0x00, 'O', 'B', 0, 0, 10, 0, 0, 0},
		{0x00, 0x00, 0x00, 0xFE, 0xFF, 0xFF, 0x03, 0x00, 0x00, 0x00}, // frame 1 is all ones
	} {
		ds.Write(attribute)
	}
	data := part10("1.2.840.10008.1.2.1", ds.Bytes())
	df := wholeFileWith(t, data, ReadOptions{SkipBulkData: true})
	l, err := df.LayoutOf(1)
	if err != nil {
		t.Fatal(err)
	}
	start := elementAt(df, 0x7FE0, 0x0010).Position.ValueOffset
	want := FrameLayout{Offset: start + 3, Length: 4, FrameLength: 4, FirstBit: 1, PackedBits: 25}
	if l != want {
		t.Fatalf("layout %+v, want %+v", l, want)
	}
	frame, err := NativeFrame(data[l.Offset:l.Offset+l.Length], l)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(frame); got != "ffffff01" {
		t.Errorf("frame 1 is % x, want 25 ones from bit 0: ff ff ff 01", frame)
	}
	if _, err := df.LayoutOf(3); err == nil || !strings.Contains(err.Error(), strconv.Itoa(3)) {
		t.Errorf("frame 3 of 3: %v, want a refusal", err)
	}
	if _, err := NativeFrame(data[:2], l); err == nil {
		t.Error("NativeFrame took 2 bytes for a layout of 4")
	}
}
