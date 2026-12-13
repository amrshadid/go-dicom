// Package tractography reads Tractography Results (PS3.3 A.78): the fiber
// tracks of a diffusion MR study as sets of tracks, each a list of points in
// the patient coordinate system, with the measurements made along them and the
// codes for the diffusion model and the algorithm. It is read-only; what the
// typed model does not hold stays in the data set.
package tractography

import (
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// StorageClass is the SOP Class of Tractography Results Storage.
const StorageClass = "1.2.840.10008.5.1.4.1.1.66.6"

// ErrNotTractography is wrapped by the error Read returns for another SOP class.
var ErrNotTractography = errors.New("tractography: not Tractography Results (SOP Class 1.2.840.10008.5.1.4.1.1.66.6)")

var (
	tagSOPClass        = tag.New(0x0008, 0x0016)
	tagFrameOfRef      = tag.New(0x0020, 0x0052)
	tagTrackSetSeq     = tag.New(0x0066, 0x0101)
	tagTrackSeq        = tag.New(0x0066, 0x0102)
	tagCIELabList      = tag.New(0x0066, 0x0103)
	tagTrackingAlgSeq  = tag.New(0x0066, 0x0104)
	tagTrackSetNumber  = tag.New(0x0066, 0x0105)
	tagTrackSetLabel   = tag.New(0x0066, 0x0106)
	tagTrackSetDesc    = tag.New(0x0066, 0x0107)
	tagAnatomicalType  = tag.New(0x0066, 0x0108)
	tagMeasurementsSeq = tag.New(0x0066, 0x0121)
	tagSetStatsSeq     = tag.New(0x0066, 0x0124)
	tagFloatValues     = tag.New(0x0066, 0x0125)
	tagTrackPointIndex = tag.New(0x0066, 0x0129)
	tagTrackStatsSeq   = tag.New(0x0066, 0x0130)
	tagValuesSeq       = tag.New(0x0066, 0x0132)
	tagDiffusionAcq    = tag.New(0x0066, 0x0133)
	tagDiffusionModel  = tag.New(0x0066, 0x0134)
	tagPointCoords     = tag.New(0x0066, 0x0016)
	tagLineThickness   = tag.New(0x0066, 0x0038)
	tagCIELab          = tag.New(0x0062, 0x000D)
	tagConceptName     = tag.New(0x0040, 0xA043)
	tagModifierSeq     = tag.New(0x0040, 0xA195)
	tagUnitsSeq        = tag.New(0x0040, 0x08EA)
	tagFloatValue      = tag.New(0x0040, 0xA161)
	tagAlgFamily       = tag.New(0x0066, 0x002F)
	tagAlgName         = tag.New(0x0066, 0x0036)
	tagAlgVersion      = tag.New(0x0066, 0x0031)
	tagAlgParams       = tag.New(0x0066, 0x0032)
	tagAlgNameCode     = tag.New(0x0066, 0x0030)
	tagAlgSource       = tag.New(0x0066, 0x0033)
)

// Tractography is a Tractography Results object read.
type Tractography struct {
	SOPClassUID         string
	FrameOfReferenceUID string
	TrackSets           []TrackSet
	// Findings are what reading could not interpret and went on from.
	Findings []string
}

// TrackSet is a set of tracks that belong together (one bundle, one anatomical
// structure).
type TrackSet struct {
	Number      int
	Label       string
	Description string
	// AnatomicalType is the Track Set Anatomical Type (CID 7260) and its
	// modifiers.
	AnatomicalType Code
	Modifiers      []Code
	// DiffusionAcquisition and DiffusionModel are the codes of CID 7262 and
	// 7261; Acquisition is nil when absent.
	DiffusionAcquisition *Code
	DiffusionModel       Code
	// Algorithms are the Tracking Algorithm Identification Sequence.
	Algorithms []Algorithm
	// CIELab is the Recommended Display CIELab Value of the set, nil when the
	// tracks carry their own; LineThickness the Recommended Line Thickness, 0
	// when absent.
	CIELab        *[3]uint16
	LineThickness float64

	Tracks []Track
	// Measurements are the per-point measurements, one value list per track.
	Measurements []Measurement
	// TrackStatistics are one value per track; SetStatistics one per set.
	TrackStatistics []TrackStatistic
	SetStatistics   []SetStatistic
}

// Code is a coded concept.
type Code = codes.Code

// Algorithm identifies the algorithm that made the tracks.
type Algorithm struct {
	Family     Code
	NameCode   Code
	Name       string
	Version    string
	Parameters string
	Source     string
}

// Track is one fiber: its points in millimeters in the Frame of Reference of
// the object, exactly the 32-bit floats stored.
type Track struct {
	Points [][3]float32
	// CIELab is the Recommended Display CIELab Value of the track, or one per
	// point from the list, nil where there is none.
	CIELab      *[3]uint16
	PointColors [][3]uint16
}

// Measurement is a quantity measured along the tracks of a set (PS3.3 C.8.33.2
// Measurements Sequence): its concept and units, and for each track the values
// and the points they belong to.
type Measurement struct {
	Concept, Units Code
	// PerTrack has one entry for each track, in the order of the tracks.
	PerTrack []MeasurementValues
}

// MeasurementValues are the Floating Point Values of one track. PointIndices
// say which points of the track they belong to, as stored (Track Point Index
// List), and are nil when there is one value for each point.
type MeasurementValues struct {
	Values       []float32
	PointIndices []uint32
}

// TrackStatistic is a number for each track of a set: its length, say.
type TrackStatistic struct {
	Concept, Modifier, Units Code
	Values                   []float32
}

// SetStatistic is a number for the whole set.
type SetStatistic struct {
	Concept, Modifier, Units Code
	Value                    float64
}

// Read reads Tractography Results. It is lenient: what cannot be read is in
// Findings and the rest is returned; the error is for another SOP class.
func Read(ds *dataset.Dataset) (*Tractography, error) {
	if ds == nil {
		return nil, errors.New("tractography: no data set")
	}
	t := &Tractography{SOPClassUID: ds.TextOrEmpty(tagSOPClass), FrameOfReferenceUID: ds.TextOrEmpty(tagFrameOfRef)}
	if t.SOPClassUID != StorageClass {
		return nil, fmt.Errorf("%w: %q", ErrNotTractography, t.SOPClassUID)
	}
	for i, item := range ds.Items(tagTrackSetSeq) {
		t.TrackSets = append(t.TrackSets, t.readSet(i+1, item))
	}
	return t, nil
}

func (t *Tractography) note(format string, args ...any) {
	if len(t.Findings) < 1000 {
		t.Findings = append(t.Findings, fmt.Sprintf(format, args...))
	}
}

func (t *Tractography) readSet(position int, item *dataset.Dataset) TrackSet {
	s := TrackSet{
		Label:          item.TextOrEmpty(tagTrackSetLabel),
		Description:    item.TextOrEmpty(tagTrackSetDesc),
		DiffusionModel: dataset.CodeOf(item.FirstItem(tagDiffusionModel)),
	}
	if n, ok := item.Uint(tagTrackSetNumber); ok {
		s.Number = int(n)
	} else {
		s.Number = position
		t.note("track set %d has no Track Set Number", position)
	}
	if a := item.FirstItem(tagAnatomicalType); a != nil {
		s.AnatomicalType = dataset.CodeOf(a)
		for _, m := range a.Items(tagModifierSeq) {
			s.Modifiers = append(s.Modifiers, dataset.CodeOf(m))
		}
	}
	if a := item.FirstItem(tagDiffusionAcq); a != nil {
		c := dataset.CodeOf(a)
		s.DiffusionAcquisition = &c
	}
	for _, a := range item.Items(tagTrackingAlgSeq) {
		s.Algorithms = append(s.Algorithms, Algorithm{
			Family:     dataset.CodeOf(a.FirstItem(tagAlgFamily)),
			NameCode:   dataset.CodeOf(a.FirstItem(tagAlgNameCode)),
			Name:       a.TextOrEmpty(tagAlgName),
			Version:    a.TextOrEmpty(tagAlgVersion),
			Parameters: a.TextOrEmpty(tagAlgParams),
			Source:     a.TextOrEmpty(tagAlgSource),
		})
	}
	s.CIELab = cielab(item.Ints(tagCIELab))
	if v := item.Floats(tagLineThickness); len(v) == 1 {
		s.LineThickness = v[0]
	}
	for j, tr := range item.Items(tagTrackSeq) {
		track := Track{CIELab: cielab(tr.Ints(tagCIELab))}
		if tr.Contains(tagPointCoords) {
			flat := tr.Floats(tagPointCoords)
			if flat == nil || len(flat)%3 != 0 {
				t.note("track set %d track %d: Point Coordinates Data is empty or not a whole number of (x, y, z) points", position, j+1)
				flat = flat[:len(flat)-len(flat)%3]
			}
			track.Points = make([][3]float32, len(flat)/3)
			for k := range track.Points {
				track.Points[k] = [3]float32{float32(flat[3*k]), float32(flat[3*k+1]), float32(flat[3*k+2])}
			}
		}
		if elem, ok := tr.Get(tagCIELabList); ok {
			if b, ok := elem.Bytes(); ok {
				if len(b) == 6*len(track.Points) {
					track.PointColors = make([][3]uint16, len(track.Points))
					for k := range track.PointColors {
						for c := 0; c < 3; c++ {
							o := 6*k + 2*c
							track.PointColors[k][c] = uint16(b[o]) | uint16(b[o+1])<<8
						}
					}
				} else {
					t.note("track set %d track %d: the CIELab value list holds %d bytes for %d points", position, j+1, len(b), len(track.Points))
				}
			}
		}
		s.Tracks = append(s.Tracks, track)
	}
	for _, m := range item.Items(tagMeasurementsSeq) {
		meas := Measurement{
			Concept: dataset.CodeOf(m.FirstItem(tagConceptName)),
			Units:   dataset.CodeOf(m.FirstItem(tagUnitsSeq)),
		}
		for _, v := range m.Items(tagValuesSeq) {
			mv := MeasurementValues{Values: float32s(v.Floats(tagFloatValues))}
			for _, i := range v.Ints(tagTrackPointIndex) {
				mv.PointIndices = append(mv.PointIndices, uint32(i))
			}
			meas.PerTrack = append(meas.PerTrack, mv)
		}
		if len(meas.PerTrack) != len(s.Tracks) {
			t.note("track set %d: a measurement has values for %d tracks and the set has %d", position, len(meas.PerTrack), len(s.Tracks))
		}
		s.Measurements = append(s.Measurements, meas)
	}
	for _, st := range item.Items(tagTrackStatsSeq) {
		s.TrackStatistics = append(s.TrackStatistics, TrackStatistic{
			Concept:  dataset.CodeOf(st.FirstItem(tagConceptName)),
			Modifier: dataset.CodeOf(st.FirstItem(tagModifierSeq)),
			Units:    dataset.CodeOf(st.FirstItem(tagUnitsSeq)),
			Values:   float32s(st.Floats(tagFloatValues)),
		})
	}
	for _, st := range item.Items(tagSetStatsSeq) {
		var v float64
		if f := st.Floats(tagFloatValue); len(f) == 1 {
			v = f[0]
		}
		s.SetStatistics = append(s.SetStatistics, SetStatistic{
			Concept:  dataset.CodeOf(st.FirstItem(tagConceptName)),
			Modifier: dataset.CodeOf(st.FirstItem(tagModifierSeq)),
			Units:    dataset.CodeOf(st.FirstItem(tagUnitsSeq)),
			Value:    v,
		})
	}
	return s
}

func cielab(v []int) *[3]uint16 {
	if len(v) != 3 {
		return nil
	}
	return &[3]uint16{uint16(v[0]), uint16(v[1]), uint16(v[2])}
}

func float32s(v []float64) []float32 {
	if v == nil {
		return nil
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(x)
	}
	return out
}
