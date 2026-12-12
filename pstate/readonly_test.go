package pstate_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/pstate"
)

// readonlyScript builds with pydicom a Blending, an XA/XRF, a Variable
// Modality LUT, an Advanced Blending and a Grayscale Planar MPR
// presentation state, to the five paths given.
const readonlyScript = `
import struct, sys
from pydicom.dataset import Dataset, FileMetaDataset
from pydicom.sequence import Sequence
from pydicom.uid import ExplicitVRLittleEndian, generate_uid

STUDY = "1.2.3.4"
CT = "1.2.840.10008.5.1.4.1.1.2"
PT = "1.2.840.10008.5.1.4.1.1.128"
XA = "1.2.840.10008.5.1.4.1.1.12.1"
REG = "1.2.840.10008.5.1.4.1.1.66.1"

def img(cls, uid, frames=None):
    d = Dataset(); d.ReferencedSOPClassUID = cls; d.ReferencedSOPInstanceUID = uid
    if frames: d.ReferencedFrameNumber = frames
    return d

def series(uid, imgs):
    d = Dataset(); d.SeriesInstanceUID = uid; d.ReferencedImageSequence = Sequence(imgs); return d

def base(cls, path_label):
    ds = Dataset()
    ds.file_meta = FileMetaDataset()
    ds.file_meta.TransferSyntaxUID = ExplicitVRLittleEndian
    ds.file_meta.MediaStorageSOPClassUID = cls
    ds.file_meta.MediaStorageSOPInstanceUID = generate_uid()
    ds.SOPClassUID = cls
    ds.SOPInstanceUID = ds.file_meta.MediaStorageSOPInstanceUID
    ds.StudyInstanceUID = STUDY; ds.SeriesInstanceUID = generate_uid()
    ds.Modality = "PR"; ds.PatientName = "A^B"; ds.PatientID = "1"
    ds.ContentLabel = path_label; ds.ContentDescription = "d"; ds.ContentCreatorName = "C^D"
    ds.InstanceNumber = 1
    return ds

# Blending: a CT underlying and a PET superimposed, a registration, opacity .4.
ds = base("1.2.840.10008.5.1.4.1.1.11.4", "BLEND")
ct = Dataset(); ct.StudyInstanceUID = STUDY; ct.BlendingPosition = "UNDERLYING"
ct.ReferencedSeriesSequence = Sequence([series("1.9.1", [img(CT, "1.9.1.1")])])
w = Dataset(); w.WindowCenter = "40"; w.WindowWidth = "400"; w.VOILUTFunction = "LINEAR"
ct.SoftcopyVOILUTSequence = Sequence([w])
pt = Dataset(); pt.StudyInstanceUID = STUDY; pt.BlendingPosition = "SUPERIMPOSED"
pt.ReferencedSeriesSequence = Sequence([series("1.9.2", [img(PT, "1.9.2.1")])])
ds.BlendingSequence = Sequence([ct, pt])
ds.add_new(0x00700403, "FD", 0.4)
ds.add_new(0x00700404, "SQ", [img(REG, "1.9.3.1")])
ds.save_as(sys.argv[1], enforce_file_format=True)

# XA/XRF: a frame shutter, a mask.
ds = base("1.2.840.10008.5.1.4.1.1.11.5", "XAXRF")
ds.ReferencedSeriesSequence = Sequence([series("1.8.1", [img(XA, "1.8.1.1")])])
fs = Dataset(); fs.ReferencedImageSequence = Sequence([img(XA, "1.8.1.1", [2, 3])])
fs.ShutterShape = "RECTANGULAR"
fs.ShutterLeftVerticalEdge = 10; fs.ShutterRightVerticalEdge = 90
fs.ShutterUpperHorizontalEdge = 5; fs.ShutterLowerHorizontalEdge = 80
fs.ShutterPresentationValue = 0
ds.add_new(0x00189472, "SQ", [fs])
mk = Dataset(); mk.ReferencedImageSequence = Sequence([img(XA, "1.8.1.1")])
mk.add_new(0x00286101, "CS", "AVG_SUB"); mk.add_new(0x00286102, "UL", [2, 10]); mk.add_new(0x00286110, "US", [1])
mk.add_new(0x00286112, "US", 2)
rg = Dataset(); rg.add_new(0x00286114, "FL", [0.5, -1.25]); rg.add_new(0x00289503, "SS", [1, 1, 1, 50, 40, 50, 40, 1])
sh = Dataset(); sh.add_new(0x00289506, "US", [2, 10]); sh.add_new(0x00289502, "SQ", [rg])
mk.add_new(0x00289501, "SQ", [sh])
tid = Dataset(); tid.add_new(0x00286101, "CS", "TID"); tid.add_new(0x00286120, "SS", None)
lut = Dataset(); lut.add_new(0x00289507, "US", [11, 20]); lut.LUTDescriptor = [256, 0, 16]
lut.add_new(0x00283006, "US", list(range(256))); lut.add_new(0x00289474, "CS", "TO_LOG")
tid.add_new(0x00289422, "SQ", [lut])
ds.add_new(0x00286100, "SQ", [mk, tid])
ds.save_as(sys.argv[2], enforce_file_format=True)

# Variable Modality LUT: a rescale for one image.
ds = base("1.2.840.10008.5.1.4.1.1.11.12", "VARMOD")
ds.ReferencedSeriesSequence = Sequence([series("1.7.1", [img(CT, "1.7.1.1"), img(CT, "1.7.1.2")])])
v = Dataset(); v.ReferencedImageSequence = Sequence([img(CT, "1.7.1.2")])
v.RescaleIntercept = "-1000"; v.RescaleSlope = "1"; v.RescaleType = "HU"
ds.add_new(0x00283001, "SQ", [v])
ds.save_as(sys.argv[3], enforce_file_format=True)

# Advanced Blending: two inputs, the second registered, with a palette and
# a threshold; a FOREGROUND step whose result an EQUAL step shows.
ds = base("1.2.840.10008.5.1.4.1.1.11.8", "ADVANCED")
ds.FrameOfReferenceUID = "1.9.9"; ds.PixelPresentation = "TRUE_COLOR"
a = Dataset(); a.BlendingInputNumber = 1; a.StudyInstanceUID = STUDY; a.SeriesInstanceUID = "1.9.1"
a.GeometryForDisplay = "TRUE"; a.ReferencedImageSequence = Sequence([img(CT, "1.9.1.1", [2])])
w = Dataset(); w.WindowCenter = "40"; w.WindowWidth = "400"
a.SoftcopyVOILUTSequence = Sequence([w])
b = Dataset(); b.BlendingInputNumber = 2; b.StudyInstanceUID = STUDY; b.SeriesInstanceUID = "1.9.2"
b.ReferencedSpatialRegistrationSequence = Sequence([img(REG, "1.9.3.1")])
p = Dataset()
for c in ("Red", "Green", "Blue"):
    setattr(p, c + "PaletteColorLookupTableDescriptor", [4, 0, 8])
    setattr(p, c + "PaletteColorLookupTableData", struct.pack("<4H", 0, 85, 170, 255))
b.PaletteColorLookupTableSequence = Sequence([p])
th = Dataset(); th.ThresholdType = "RANGE_INCL"
tv = Dataset(); tv.ThresholdValue = [10.0, 20.0]; th.ThresholdValueSequence = Sequence([tv])
b.ThresholdSequence = Sequence([th])
ds.AdvancedBlendingSequence = Sequence([a, b])
def numbered(n):
    d = Dataset(); d.BlendingInputNumber = n; return d
s1 = Dataset(); s1.BlendingMode = "FOREGROUND"; s1.RelativeOpacity = 0.3; s1.BlendingInputNumber = 3
s1.BlendingDisplayInputSequence = Sequence([numbered(2), numbered(1)])
s2 = Dataset(); s2.BlendingMode = "EQUAL"; s2.BlendingDisplayInputSequence = Sequence([numbered(3)])
ds.BlendingDisplaySequence = Sequence([s1, s2])
ds.save_as(sys.argv[4], enforce_file_format=True)

# Grayscale Planar MPR: one input of two CT images, registered, windowed;
# a THIN plane; the Common Instance Reference names their series.
ds = base("1.2.840.10008.5.1.4.1.1.11.6", "MPR")
ds.FrameOfReferenceUID = "1.9.9"
s = Dataset(); s.VolumetricPresentationInputSetUID = "1.9.8"; s.PresentationInputType = "VOLUME"
s.ReferencedImageSequence = Sequence([img(CT, "1.9.1.1"), img(CT, "1.9.1.2")])
s.ReferencedSpatialRegistrationSequence = Sequence([img(REG, "1.9.3.1")])
ds.VolumetricPresentationInputSetSequence = Sequence([s])
i = Dataset(); i.VolumetricPresentationInputNumber = 1; i.VolumetricPresentationInputSetUID = "1.9.8"
i.WindowCenter = "40"; i.WindowWidth = "400"; i.Crop = "NO"
ds.VolumetricPresentationStateInputSequence = Sequence([i])
ds.GlobalCrop = "NO"; ds.MultiPlanarReconstructionStyle = "PLANAR"; ds.MPRThicknessType = "THIN"
ds.MPRTopLeftHandCorner = [1.0, 2.0, 3.0]; ds.MPRViewWidthDirection = [1.0, 0.0, 0.0]; ds.MPRViewWidth = 100.0
ds.MPRViewHeightDirection = [0.0, 1.0, 0.0]; ds.MPRViewHeight = 80.0
ds.PixelPresentation = "MONOCHROME"; ds.PresentationLUTShape = "INVERSE"
r = Dataset(); r.SeriesInstanceUID = "1.9.1"; r.ReferencedInstanceSequence = Sequence([img(CT, "1.9.1.1"), img(CT, "1.9.1.2")])
ds.ReferencedSeriesSequence = Sequence([r])
ds.save_as(sys.argv[5], enforce_file_format=True)
`

func readFile(t *testing.T, path string) *pstate.PresentationState {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	p, err := pstate.Read(df.GetDataset())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestReadTheOtherKinds: a blending state, an XA/XRF state and a state with a
// variable modality LUT, as pydicom writes them, are read.
func TestReadTheOtherKinds(t *testing.T) {
	python, _ := outsidetools.Python(t)
	dir := t.TempDir()
	a, b, c := filepath.Join(dir, "blend.dcm"), filepath.Join(dir, "xa.dcm"), filepath.Join(dir, "var.dcm")
	d, e := filepath.Join(dir, "advanced.dcm"), filepath.Join(dir, "mpr.dcm")
	outsidetools.RunPython(t, python, readonlyScript, a, b, c, d, e)

	bl := readFile(t, a)
	if bl.Kind != pstate.Blending || bl.Blending == nil || len(bl.Blending.Inputs) != 2 {
		t.Fatalf("blending: %+v", bl)
	}
	if bl.Blending.RelativeOpacity != 0.4 || len(bl.Blending.Registrations) != 1 || bl.Blending.Registrations[0].SOPInstanceUID != "1.9.3.1" {
		t.Errorf("blending details: %+v", bl.Blending)
	}
	under, over := bl.Blending.Inputs[0], bl.Blending.Inputs[1]
	if under.Position != "UNDERLYING" || len(under.References) != 1 || under.References[0].SOPInstanceUID != "1.9.1.1" || under.References[0].SeriesUID != "1.9.1" {
		t.Errorf("underlying input: %+v", under)
	}
	if len(under.VOIs) != 1 || under.VOIs[0].Window == nil || under.VOIs[0].Window.Center != 40 || under.VOIs[0].Window.Width != 400 {
		t.Errorf("underlying VOI: %+v", under.VOIs)
	}
	if over.Position != "SUPERIMPOSED" || over.References[0].SOPInstanceUID != "1.9.2.1" {
		t.Errorf("superimposed input: %+v", over)
	}

	xa := readFile(t, b)
	if xa.Kind != pstate.XAXRF || len(xa.FrameShutters) != 1 || len(xa.Masks) != 2 {
		t.Fatalf("xa/xrf: %+v", xa)
	}
	fs := xa.FrameShutters[0]
	if fs.Shutter.Rect == nil || *fs.Shutter.Rect != [4]int{10, 90, 5, 80} || len(fs.Applies) != 1 || len(fs.Applies[0].Frames) != 2 || fs.Applies[0].Frames[0] != 2 {
		t.Errorf("frame shutter: %+v", fs)
	}
	mk := xa.Masks[0]
	if mk.Operation != "AVG_SUB" || len(mk.FrameRange) != 2 || mk.FrameRange[0] != 2 || mk.FrameRange[1] != 10 || len(mk.MaskFrames) != 1 || mk.MaskFrames[0] != 1 {
		t.Errorf("mask: %+v", mk)
	}
	if mk.ContrastAveraging != 2 || len(mk.PixelShifts) != 1 || len(mk.PixelShifts[0].Regions) != 1 || len(mk.IntensityLUTs) != 0 {
		t.Errorf("mask averaging and shifts: %+v", mk)
	} else if g := mk.PixelShifts[0].Regions[0]; g.Shift != [2]float64{0.5, -1.25} || len(g.Vertices) != 4 || g.Vertices[2] != [2]float64{40, 50} ||
		len(mk.PixelShifts[0].FrameRange) != 2 {
		t.Errorf("mask region: %+v", mk.PixelShifts[0])
	}
	if tid := xa.Masks[1]; tid.Operation != "TID" || tid.TIDOffset != 1 || len(tid.IntensityLUTs) != 1 {
		t.Errorf("TID mask with an empty offset and a TO_LOG table: %+v", tid)
	} else if l := tid.IntensityLUTs[0]; l.Function != "TO_LOG" || len(l.FrameRange) != 2 || l.FrameRange[0] != 11 || l.FrameRange[1] != 20 ||
		l.LUT == nil || len(l.LUT.Data) != 256 || l.LUT.Data[255] != 255 || l.LUT.Bits != 16 {
		t.Errorf("the TO_LOG table: %+v", l)
	}

	vm := readFile(t, c)
	if len(vm.VariableModality) != 1 {
		t.Fatalf("variable modality: %+v", vm)
	}
	if v := vm.VariableModality[0]; len(v.Applies) != 1 || v.Applies[0].SOPInstanceUID != "1.7.1.2" || v.ModalityLUT.Intercept != -1000 || v.ModalityLUT.Slope != 1 {
		t.Errorf("variable modality item: %+v", v)
	}

	adv := readFile(t, d)
	ab := adv.AdvancedBlending
	if adv.Kind != pstate.AdvancedBlending || ab == nil || len(ab.Inputs) != 2 || len(ab.Steps) != 2 || ab.FrameOfReferenceUID != "1.9.9" {
		t.Fatalf("advanced blending: %+v", adv)
	}
	if in := ab.Inputs[0]; in.Number != 1 || !in.GeometryForDisplay || in.SeriesUID != "1.9.1" || len(in.References) != 1 ||
		in.References[0].SOPInstanceUID != "1.9.1.1" || len(in.References[0].Frames) != 1 || in.References[0].Frames[0] != 2 ||
		len(in.VOIs) != 1 || in.VOIs[0].Window == nil || in.VOIs[0].Window.Width != 400 || in.Registration != nil || in.Palette != nil {
		t.Errorf("input 1: %+v", in)
	}
	if in := ab.Inputs[1]; in.Number != 2 || in.GeometryForDisplay || in.Registration == nil || in.Registration.SOPInstanceUID != "1.9.3.1" ||
		in.Palette == nil || len(in.Palette.Green.Data) != 4 || in.Palette.Green.Data[2] != 170 || in.Palette.Green.Bits != 8 ||
		len(in.Thresholds) != 1 || in.Thresholds[0].Type != "RANGE_INCL" || len(in.Thresholds[0].Values) != 2 || in.Thresholds[0].Values[1] != 20 {
		t.Errorf("input 2: %+v", in)
	}
	if s := ab.Steps[0]; s.Mode != "FOREGROUND" || s.RelativeOpacity != float64(float32(0.3)) || s.Output != 3 || len(s.Inputs) != 2 || s.Inputs[0] != 2 || s.Inputs[1] != 1 {
		t.Errorf("step 1: %+v", s)
	}
	if s := ab.Steps[1]; s.Mode != "EQUAL" || s.Output != 0 || len(s.Inputs) != 1 || s.Inputs[0] != 3 {
		t.Errorf("step 2: %+v", s)
	}
	for _, u := range adv.Unmodeled {
		if u.Group() == 0x0070 || u.Group() == 0x0048 {
			t.Errorf("a blending attribute is listed as unmodeled: %v", u)
		}
	}

	mpr := readFile(t, e)
	m := mpr.PlanarMPR
	if mpr.Kind != pstate.GrayscalePlanarMPR || m == nil || len(m.Inputs) != 1 || m.FrameOfReferenceUID != "1.9.9" {
		t.Fatalf("planar MPR: %+v", mpr)
	}
	if m.Style != "PLANAR" || m.ThicknessType != "THIN" || m.GlobalCrop || m.TopLeft != [3]float64{1, 2, 3} ||
		m.WidthDirection != [3]float64{1, 0, 0} || m.HeightDirection != [3]float64{0, 1, 0} || m.Width != 100 || m.Height != 80 ||
		m.PixelPresentation != "MONOCHROME" || m.PresentationLUTShape != "INVERSE" {
		t.Errorf("planar MPR geometry: %+v", m)
	}
	if in := m.Inputs[0]; in.Number != 1 || in.SeriesUID != "1.9.1" || in.StudyUID != "1.2.3.4" || len(in.References) != 2 ||
		in.References[1].SOPInstanceUID != "1.9.1.2" || in.Registration == nil || in.Registration.SOPInstanceUID != "1.9.3.1" ||
		in.VOI == nil || in.VOI.Window == nil || in.VOI.Window.Center != 40 || in.Crop || in.InputType != "VOLUME" {
		t.Errorf("planar MPR input: %+v", in)
	}
	for _, u := range mpr.Unmodeled {
		if u.Group() == 0x0070 {
			t.Errorf("an MPR attribute is listed as unmodeled: %v", u)
		}
	}
}
