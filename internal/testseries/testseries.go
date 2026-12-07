// Package testseries builds the series of slices that the tests of the
// authoring packages (seg, pmap, rtstruct, the command line) lay their marks
// on: single-frame images with the patient, study, series, frame of reference
// and the geometry of a regular stack, and pixel data of zeros. It is for
// tests only; nothing outside a _test.go file imports it.
package testseries

import (
	"fmt"
	"math"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// Fataler is what building a series needs of a test, so that an example and a
// fuzz seed, which have no *testing.T, can build one: *testing.T and *testing.B
// have both methods.
type Fataler interface {
	Helper()
	Fatal(args ...any)
}

// Panic is a Fataler for code that runs outside a test.
type Panic struct{}

// Helper does nothing.
func (Panic) Helper() {}

// Fatal panics.
func (Panic) Fatal(a ...any) { panic(fmt.Sprint(a...)) }

// MRImageStorage and CTImageStorage are the SOP Classes of the two images the
// tests use.
const (
	MRImageStorage = "1.2.840.10008.5.1.4.1.1.4"
	CTImageStorage = "1.2.840.10008.5.1.4.1.1.2"
)

// Spec says what the series is. The zero value of a field is its default.
type Spec struct {
	// Modality is "MR" (the default, SOP Class MR Image Storage) or "CT".
	Modality string
	// PatientName and PatientID default to "Test^Series" and "TS-001".
	PatientName, PatientID string
	// UIDBase is the prefix of every UID: the SOP Instance UIDs are
	// UIDBase.1.k, the study UIDBase.2, the series .3 and the frame of
	// reference .4. The default is 1.2.826.0.1.3680043.8.498.
	UIDBase string
	// Rows, Columns and Slices are the size of the stack.
	Rows, Columns, Slices int
	// PixelSpacing is the distance between pixel centers, and Gap the
	// distance between slices, in millimeters.
	PixelSpacing, Gap float64
	// Orientation is Image Orientation (Patient); the zero value is the
	// axial one, 1 0 0 0 1 0.
	Orientation [6]float64
	// Origin is Image Position (Patient) of the first slice; the slices follow
	// along z, Gap apart, unless Z gives their z.
	Origin [3]float64
	// Z, when given, is the z of each slice in file order, and its length the
	// number of slices.
	Z []float64
}

// Set replaces an element of a data set, or adds it, and ends the test when
// the value does not fit its VR.
func Set(t Fataler, ds *dataset.Dataset, tg tag.Tag, vr dataelem.VR, value any) {
	t.Helper()
	ds.Remove(tg)
	if err := ds.Add(dataelem.NewDataElement(tg, vr, value)); err != nil {
		t.Fatal(err)
	}
}

// Build returns the slices in file order, each with a SOP Instance UID of its
// own.
func Build(t Fataler, s Spec) []*dataset.Dataset {
	t.Helper()
	if s.Modality == "" {
		s.Modality = "MR"
	}
	class := MRImageStorage
	if s.Modality == "CT" {
		class = CTImageStorage
	}
	if s.PatientName == "" {
		s.PatientName = "Test^Series"
	}
	if s.PatientID == "" {
		s.PatientID = "TS-001"
	}
	if s.UIDBase == "" {
		s.UIDBase = "1.2.826.0.1.3680043.8.498"
	}
	if s.Orientation == [6]float64{} {
		s.Orientation = [6]float64{1, 0, 0, 0, 1, 0}
	}
	n := s.Slices
	if len(s.Z) > 0 {
		n = len(s.Z)
	}
	var out []*dataset.Dataset
	for k := 0; k < n; k++ {
		ds := dataset.NewDataset()
		set := func(group, element uint16, vr dataelem.VR, value any) {
			Set(t, ds, tag.New(group, element), vr, value)
		}
		set(0x0008, 0x0016, dataelem.UI, class)
		set(0x0008, 0x0018, dataelem.UI, fmt.Sprintf("%s.1.%d", s.UIDBase, k+1))
		set(0x0010, 0x0010, dataelem.PN, s.PatientName)
		set(0x0010, 0x0020, dataelem.LO, s.PatientID)
		set(0x0010, 0x0030, dataelem.DA, "19800101")
		set(0x0010, 0x0040, dataelem.CS, "O")
		set(0x0020, 0x000D, dataelem.UI, s.UIDBase+".2")
		set(0x0020, 0x000E, dataelem.UI, s.UIDBase+".3")
		set(0x0020, 0x0052, dataelem.UI, s.UIDBase+".4")
		set(0x0008, 0x0020, dataelem.DA, "20260101")
		set(0x0008, 0x0030, dataelem.TM, "090000")
		set(0x0008, 0x0050, dataelem.SH, "ACC-1")
		set(0x0020, 0x0010, dataelem.SH, "STUDY-1")
		set(0x0008, 0x0060, dataelem.CS, s.Modality)
		set(0x0020, 0x0011, dataelem.IS, 2)
		set(0x0020, 0x0013, dataelem.IS, k+1)
		set(0x0008, 0x0070, dataelem.LO, "Scanner")
		set(0x0028, 0x0002, dataelem.US, uint16(1))
		set(0x0028, 0x0004, dataelem.CS, "MONOCHROME2")
		set(0x0028, 0x0010, dataelem.US, uint16(s.Rows))
		set(0x0028, 0x0011, dataelem.US, uint16(s.Columns))
		set(0x0028, 0x0100, dataelem.US, uint16(16))
		set(0x0028, 0x0101, dataelem.US, uint16(16))
		set(0x0028, 0x0102, dataelem.US, uint16(15))
		set(0x0028, 0x0103, dataelem.US, uint16(0))
		set(0x0028, 0x0030, dataelem.DS, []float64{s.PixelSpacing, s.PixelSpacing})
		set(0x0018, 0x0050, dataelem.DS, s.Gap)
		set(0x0020, 0x0037, dataelem.DS, s.Orientation[:])
		p := s.Origin
		if len(s.Z) > 0 {
			p[2] = s.Z[k]
		} else {
			p[2] += s.Gap * float64(k)
		}
		set(0x0020, 0x0032, dataelem.DS, p[:])
		set(0x7FE0, 0x0010, dataelem.OW, make([]byte, s.Rows*s.Columns*2))
		out = append(out, ds)
	}
	return out
}

// RotatedAboutZ is the Image Orientation (Patient) of slices turned by an
// angle in radians about z: the direction of a row, then of a column.
func RotatedAboutZ(angle float64) [6]float64 {
	return [6]float64{math.Cos(angle), math.Sin(angle), 0, -math.Sin(angle), math.Cos(angle), 0}
}
