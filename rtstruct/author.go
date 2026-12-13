package rtstruct

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/seg"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/volume"
)

// HoleMode says how FromMasks writes a region with holes.
type HoleMode int

const (
	// Keyhole (the default, and the most compatible) joins each hole to the
	// boundary around it by a cut of no width, giving one CLOSED_PLANAR
	// contour per region that fills to the same pixels under every rule.
	Keyhole HoleMode = iota
	// XOR writes the outer boundary and each hole as CLOSEDPLANAR_XOR
	// contours. It is the form PS3.3 C.8.8.6.1 defines for them, and newer
	// than the other: some planning systems do not read it.
	XOR
)

// MaskROI is the mask of one region of interest on the volume's slices.
type MaskROI struct {
	// Number is ROI Number; 0 takes the next number not used.
	Number int
	// Name is ROI Name, required.
	Name string
	// Description is ROI Description.
	Description string
	// Algorithm is ROI Generation Algorithm: AUTOMATIC, SEMIAUTOMATIC or
	// MANUAL (the default). AlgorithmDescription is ROI Generation
	// Description.
	Algorithm, AlgorithmDescription string
	// Color is ROI Display Color; nil takes one from a fixed palette.
	Color *[3]uint8
	// InterpretedType is RT ROI Interpreted Type (ORGAN, PTV, CTV, GTV,
	// EXTERNAL, AVOIDANCE, ...); empty is written as an empty Type 2
	// attribute.
	InterpretedType string
	// Label is ROI Observation Label.
	Label string
	// Mask is the ROI on the stack of the volume, plane k on slice k of
	// volume.Frames, 0 and 1.
	Mask seg.MaskVolume
}

// ContourOptions say how FromMasks writes the contours and the set.
type ContourOptions struct {
	// Label is Structure Set Label (up to 16 characters), required. Name and
	// Description are Structure Set Name and Description; Name defaults to
	// Label.
	Label, Name, Description string
	// InstanceNumber is Instance Number; 0 leaves it out.
	InstanceNumber int
	// Holes is how holes are written; the zero value is Keyhole.
	Holes HoleMode
	// Simplify is the distance in millimeters within which Douglas-Peucker
	// drops points of a contour; 0, the default, keeps every corner of the
	// pixel boundary, which fills back to exactly the mask. Above 0 the
	// contours fill back to nearly the mask, and Report says by how many
	// voxels.
	Simplify float64
	// Report, when not nil, receives what was written.
	Report *Report
}

// Report is what FromMasks wrote.
type Report struct{ ROIs []ROIReport }

// ROIReport is what FromMasks wrote for one ROI.
type ROIReport struct {
	Number int
	// Contours and Points count what was written; Voxels the voxels of the
	// mask.
	Contours, Points, Voxels int
	// RoundTripDifference is the number of voxels in which the contours, filled
	// back by Rasterize, differ from the mask. It is 0 unless Simplify is above
	// 0 (without it a difference is an error).
	RoundTripDifference int
}

var palette = [][3]uint8{
	{255, 0, 0}, {0, 255, 0}, {0, 0, 255}, {255, 255, 0}, {255, 0, 255}, {0, 255, 255},
	{255, 128, 0}, {128, 0, 255}, {0, 128, 128}, {128, 128, 0},
}

// FromMasks writes an RT Structure Set holding the masks, as contours on the
// slices of the volume the masks are laid on. sources are the data sets the
// volume was assembled from (the order given to volume.Assemble); the set takes
// their patient, study and frame of reference, and each contour names the
// image it lies on in its Contour Image Sequence. d says who made the object;
// its SOP Class and Modality default to RT Structure Set Storage and RTSTRUCT.
//
// A contour follows the outer edges of the mask's pixels: its corners are the
// pixel corners in patient space. Filled back by Rasterize (the pixel is in
// when its center is) it gives exactly the mask, and the polygon's area is the
// voxel count times the pixel area. Collinear points are dropped, which changes
// nothing. A mask with a value other than 0 and 1 is refused.
func FromMasks(sources []*dataset.Dataset, v *volume.Volume, rois []MaskROI, opts ContourOptions, d derive.Options) (*dataset.Dataset, error) {
	if v == nil || len(v.Frames) == 0 {
		return nil, errors.New("rtstruct: the volume has no slices")
	}
	if len(rois) == 0 {
		return nil, errors.New("rtstruct: no ROI to write")
	}
	if opts.Label == "" || len(opts.Label) > 16 {
		return nil, errors.New("rtstruct: Label (Structure Set Label) is required and at most 16 characters")
	}
	if opts.Simplify < 0 {
		return nil, errors.New("rtstruct: Simplify is a distance and cannot be negative")
	}
	if opts.Holes != Keyhole && opts.Holes != XOR {
		return nil, fmt.Errorf("rtstruct: unknown HoleMode %d", opts.Holes)
	}
	if d.SOPClassUID == "" {
		d.SOPClassUID = RTStructureSetStorage
	}
	if d.Modality == "" {
		d.Modality = "RTSTRUCT"
	}
	if d.SOPClassUID != RTStructureSetStorage || d.Modality != "RTSTRUCT" {
		return nil, fmt.Errorf("rtstruct: SOP Class %s and Modality %s are not those of a structure set", d.SOPClassUID, d.Modality)
	}
	d.CopyFrameOfReference = true
	for _, f := range v.Frames {
		if f.Source < 0 || f.Source >= len(sources) || sources[f.Source] == nil {
			return nil, fmt.Errorf("rtstruct: slice source %d is not among the sources given", f.Source)
		}
	}

	numbers := map[int]bool{}
	for i := range rois {
		if rois[i].Name == "" {
			return nil, fmt.Errorf("rtstruct: ROI %d has no Name (ROI Name is required)", i+1)
		}
		if rois[i].Mask == nil {
			return nil, fmt.Errorf("rtstruct: ROI %q has no mask", rois[i].Name)
		}
		if n := rois[i].Number; n != 0 {
			if n < 0 || numbers[n] {
				return nil, fmt.Errorf("rtstruct: ROI Number %d is not positive and unique", n)
			}
			numbers[n] = true
		}
		switch rois[i].Algorithm {
		case "", "AUTOMATIC", "SEMIAUTOMATIC", "MANUAL":
		default:
			return nil, fmt.Errorf("rtstruct: ROI %q: ROI Generation Algorithm %q is not AUTOMATIC, SEMIAUTOMATIC or MANUAL", rois[i].Name, rois[i].Algorithm)
		}
	}
	next := 1
	for i := range rois {
		if rois[i].Number == 0 {
			for numbers[next] {
				next++
			}
			rois[i].Number = next
			numbers[next] = true
		}
	}

	ds, err := derive.New(sources, d)
	if err != nil {
		return nil, err
	}
	forUID := ds.TextOrEmpty(tagFoRUID)
	if forUID == "" {
		return nil, errors.New("rtstruct: the sources have no Frame of Reference UID")
	}
	studyUID := ds.TextOrEmpty(tagStudyUID)

	var roiItems, contourItems, observationItems []*dataset.Dataset
	report := Report{}
	n := v.Rows * v.Columns
	for ri := range rois {
		roi := rois[ri]
		color := palette[(roi.Number-1)%len(palette)]
		if roi.Color != nil {
			color = *roi.Color
		}
		algorithm := roi.Algorithm
		if algorithm == "" {
			algorithm = "MANUAL"
		}
		var contours []Contour
		var items []*dataset.Dataset
		voxels := 0
		for k := range v.Frames {
			plane, err := roi.Mask.Plane(k)
			if err != nil {
				return nil, fmt.Errorf("rtstruct: ROI %q: %v", roi.Name, err)
			}
			if len(plane) != n {
				return nil, fmt.Errorf("rtstruct: ROI %q: plane %d has %d values, the volume's slices %d", roi.Name, k, len(plane), n)
			}
			set := 0
			for _, b := range plane {
				switch b {
				case 0:
				case 1:
					set++
				default:
					return nil, fmt.Errorf("rtstruct: ROI %q: plane %d holds the value %d; a mask holds 0 and 1", roi.Name, k, b)
				}
			}
			if set == 0 {
				continue
			}
			voxels += set
			rings, hasHoles, err := ringsOf(plane, v.Rows, v.Columns, v.PixelSpacing, opts)
			if err != nil {
				return nil, fmt.Errorf("rtstruct: ROI %q slice %d: %v", roi.Name, k, err)
			}
			typ := ClosedPlanar
			if opts.Holes == XOR && hasHoles {
				typ = ClosedPlanarXOR
			}
			for _, ring := range rings {
				c := Contour{Number: len(contours) + 1, Type: typ, Points: patientPoints(v, k, ring)}
				item, err := contourItem(c, sources[v.Frames[k].Source], v.Frames[k])
				if err != nil {
					return nil, err
				}
				contours = append(contours, c)
				items = append(items, item)
			}
		}
		rep := ROIReport{Number: roi.Number, Contours: len(contours), Voxels: voxels}
		for _, c := range contours {
			rep.Points += len(c.Points)
		}
		// The contours as the file will hold them (DS text has 16 characters)
		// fill back to the mask, or the writer says so and writes nothing.
		check := ROI{Number: roi.Number, Contours: roundDS(contours)}
		res, err := check.Rasterize(v, RasterOptions{})
		if err != nil {
			return nil, err
		}
		if len(res.Unmatched) != 0 {
			return nil, fmt.Errorf("rtstruct: internal error: ROI %q contours are not on the slices they were made on", roi.Name)
		}
		for k := range v.Frames {
			plane, _ := roi.Mask.Plane(k)
			got, _ := res.Mask.Plane(k)
			for i := range plane {
				if plane[i] != got[i] {
					rep.RoundTripDifference++
				}
			}
		}
		if rep.RoundTripDifference != 0 && opts.Simplify == 0 {
			return nil, fmt.Errorf("rtstruct: internal error: the contours of ROI %q fill back to a mask that differs from it in %d voxels", roi.Name, rep.RoundTripDifference)
		}
		report.ROIs = append(report.ROIs, rep)

		roiItem := dataset.NewDataset()
		cItem := dataset.NewDataset()
		oItem := dataset.NewDataset()
		for _, e := range []struct {
			into *dataset.Dataset
			t    tag.Tag
			vr   dataelem.VR
			val  any
		}{
			{roiItem, tagROINumber, dataelem.IS, roi.Number},
			{roiItem, tagROIFoRUID, dataelem.UI, forUID},
			{roiItem, tagROIName, dataelem.LO, roi.Name},
			{roiItem, tagROIAlgorithm, dataelem.CS, algorithm},
			{cItem, tagROIDisplayColor, dataelem.IS, []int{int(color[0]), int(color[1]), int(color[2])}},
			{cItem, tagRefROINumber, dataelem.IS, roi.Number},
			{oItem, tagObservationNum, dataelem.IS, roi.Number},
			{oItem, tagRefROINumber, dataelem.IS, roi.Number},
			{oItem, tagInterpretedType, dataelem.CS, roi.InterpretedType},
			{oItem, tagInterpreter, dataelem.PN, ""},
		} {
			if err := e.into.Add(dataelem.NewDataElement(e.t, e.vr, e.val)); err != nil {
				return nil, err
			}
		}
		for _, o := range []struct {
			into *dataset.Dataset
			t    tag.Tag
			vr   dataelem.VR
			val  string
		}{
			{roiItem, tagROIDescription, dataelem.ST, roi.Description},
			{roiItem, tagROIAlgoDesc, dataelem.ST, roi.AlgorithmDescription},
			{oItem, tagObservationLbl, dataelem.SH, roi.Label},
		} {
			if o.val == "" {
				continue
			}
			if err := o.into.Add(dataelem.NewDataElement(o.t, o.vr, o.val)); err != nil {
				return nil, err
			}
		}
		if len(items) > 0 {
			if err := cItem.SetSequence(tagContourSeq, items...); err != nil {
				return nil, err
			}
		}
		roiItems = append(roiItems, roiItem)
		contourItems = append(contourItems, cItem)
		observationItems = append(observationItems, oItem)
	}

	date, clock := ds.TextOrEmpty(tag.New(0x0008, 0x0012)), ds.TextOrEmpty(tag.New(0x0008, 0x0013))
	name := opts.Name
	if name == "" {
		name = opts.Label
	}
	top := []struct {
		t   tag.Tag
		vr  dataelem.VR
		val any
	}{
		{tagLabel, dataelem.SH, opts.Label},
		{tagName, dataelem.LO, name},
		{tagDate, dataelem.DA, date},
		{tagTime, dataelem.TM, clock},
		{tagApprovalStatus, dataelem.CS, "UNAPPROVED"},
	}
	// The RT Series module has Operators' Name as a Type 2 attribute, and the
	// structure set has no content date or time (they belong to the image and
	// presentation IODs).
	top = append(top, struct {
		t   tag.Tag
		vr  dataelem.VR
		val any
	}{tag.New(0x0008, 0x1070), dataelem.PN, ""})
	ds.Remove(tag.New(0x0008, 0x0023))
	ds.Remove(tag.New(0x0008, 0x0033))
	for _, e := range top {
		ds.Remove(e.t)
		if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.val)); err != nil {
			return nil, err
		}
	}
	if opts.Description != "" {
		if err := ds.Add(dataelem.NewDataElement(tagDescription, dataelem.ST, opts.Description)); err != nil {
			return nil, err
		}
	}
	if opts.InstanceNumber != 0 {
		ds.Remove(tagInstanceNum)
		if err := ds.Add(dataelem.NewDataElement(tagInstanceNum, dataelem.IS, opts.InstanceNumber)); err != nil {
			return nil, err
		}
	}
	refs, err := frameOfReferenceItem(sources, v, forUID, studyUID)
	if err != nil {
		return nil, err
	}
	for _, s := range []struct {
		t     tag.Tag
		items []*dataset.Dataset
	}{
		{tagRefFoRSeq, []*dataset.Dataset{refs}},
		{tagROISeq, roiItems},
		{tagROIContourSeq, contourItems},
		{tagObservationSeq, observationItems},
	} {
		if err := ds.SetSequence(s.t, s.items...); err != nil {
			return nil, err
		}
	}
	if opts.Report != nil {
		*opts.Report = report
	}
	return ds, nil
}

// ringsOf traces the mask of one slice and returns its contours as rings of
// pixel coordinates (the corner of the pixel in row i and column j is at
// (j-0.5, i-0.5)), and whether the mask has a hole.
func ringsOf(plane []byte, rows, cols int, spacing [2]float64, opts ContourOptions) ([][][2]float64, bool, error) {
	loops := traceLoops(plane, rows, cols)
	hasHoles := false
	for _, l := range loops {
		if l.area < 0 {
			hasHoles = true
		}
	}
	var rings [][]lattice
	if opts.Holes == Keyhole {
		var err error
		if rings, err = keyhole(loops, plane, rows, cols); err != nil {
			return nil, false, err
		}
	} else {
		for _, l := range loops {
			rings = append(rings, l.pts)
		}
	}
	var out [][][2]float64
	for _, r := range rings {
		r = dropCollinear(r)
		if len(r) < 3 {
			return nil, false, errors.New("a boundary has fewer than three corners")
		}
		pts := make([][2]float64, len(r))
		for i, p := range r {
			pts[i] = [2]float64{float64(p[0]) - 0.5, float64(p[1]) - 0.5}
		}
		if opts.Simplify > 0 {
			mm := make([][2]float64, len(pts))
			for i, p := range pts {
				mm[i] = [2]float64{p[0] * spacing[1], p[1] * spacing[0]}
			}
			mm = simplify(mm, opts.Simplify)
			pts = make([][2]float64, len(mm))
			for i, p := range mm {
				pts[i] = [2]float64{p[0] / spacing[1], p[1] / spacing[0]}
			}
			if len(pts) < 3 {
				continue // a region smaller than the tolerance
			}
		}
		out = append(out, pts)
	}
	return out, hasHoles, nil
}

// patientPoints places a ring of pixel coordinates on slice k, in millimeters.
func patientPoints(v *volume.Volume, k int, ring [][2]float64) [][3]float64 {
	row := [3]float64{v.Orientation[0], v.Orientation[1], v.Orientation[2]}
	col := [3]float64{v.Orientation[3], v.Orientation[4], v.Orientation[5]}
	o := v.Frames[k].Position
	out := make([][3]float64, len(ring))
	for i, p := range ring {
		a, b := p[0]*v.PixelSpacing[1], p[1]*v.PixelSpacing[0]
		out[i] = [3]float64{o[0] + a*row[0] + b*col[0], o[1] + a*row[1] + b*col[1], o[2] + a*row[2] + b*col[2]}
	}
	return out
}

// roundDS returns the contours with their points as a file holds them.
func roundDS(in []Contour) []Contour {
	out := make([]Contour, len(in))
	for i, c := range in {
		out[i] = c
		out[i].Points = make([][3]float64, len(c.Points))
		for j, p := range c.Points {
			for a := 0; a < 3; a++ {
				s, err := dataelem.FormatDS(p[a])
				if err != nil {
					out[i].Points[j][a] = p[a]
					continue
				}
				f, _ := strconv.ParseFloat(s, 64)
				out[i].Points[j][a] = f
			}
		}
	}
	return out
}

func contourItem(c Contour, source *dataset.Dataset, f volume.Frame) (*dataset.Dataset, error) {
	item := dataset.NewDataset()
	data := make([]float64, 0, 3*len(c.Points))
	for _, p := range c.Points {
		data = append(data, p[0], p[1], p[2])
	}
	image := dataset.NewDataset()
	class, inst := source.TextOrEmpty(tagSOPClassUID), source.TextOrEmpty(tagSOPInstUID)
	if class == "" || inst == "" {
		return nil, errors.New("rtstruct: a source has no SOP Class UID or SOP Instance UID")
	}
	elems := []*dataelem.DataElement{
		dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, class),
		dataelem.NewDataElement(tagRefSOPInst, dataelem.UI, inst),
	}
	if frames := source.Ints(tag.New(0x0028, 0x0008)); len(frames) == 1 && frames[0] > 1 {
		elems = append(elems, dataelem.NewDataElement(tagRefFrame, dataelem.IS, f.Index+1))
	}
	for _, e := range elems {
		if err := image.Add(e); err != nil {
			return nil, err
		}
	}
	if err := item.SetSequence(tagContourImageSeq, image); err != nil {
		return nil, err
	}
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagContourNumber, dataelem.IS, c.Number),
		dataelem.NewDataElement(tagGeometricType, dataelem.CS, c.Type),
		dataelem.NewDataElement(tagNumberOfPoints, dataelem.IS, len(c.Points)),
		dataelem.NewDataElement(tagContourData, dataelem.DS, data),
	} {
		if err := item.Add(e); err != nil {
			return nil, err
		}
	}
	return item, nil
}

// frameOfReferenceItem is the one item of the Referenced Frame of Reference
// Sequence: the frame of reference, the study (named by the Detached Study
// Management class and the Study Instance UID, PS3.3 C.8.8.5) and the series
// of the sources with every image of each.
func frameOfReferenceItem(sources []*dataset.Dataset, v *volume.Volume, forUID, studyUID string) (*dataset.Dataset, error) {
	var order []string
	images := map[string][]*dataset.Dataset{}
	seen := map[int]bool{}
	for _, f := range v.Frames {
		if seen[f.Source] {
			continue
		}
		seen[f.Source] = true
		src := sources[f.Source]
		series := src.TextOrEmpty(tagSeriesUID)
		if series == "" {
			return nil, errors.New("rtstruct: a source has no Series Instance UID")
		}
		im := dataset.NewDataset()
		for _, e := range []*dataelem.DataElement{
			dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, src.TextOrEmpty(tagSOPClassUID)),
			dataelem.NewDataElement(tagRefSOPInst, dataelem.UI, src.TextOrEmpty(tagSOPInstUID)),
		} {
			if err := im.Add(e); err != nil {
				return nil, err
			}
		}
		if _, ok := images[series]; !ok {
			order = append(order, series)
		}
		images[series] = append(images[series], im)
	}
	var seriesItems []*dataset.Dataset
	for _, s := range order {
		it := dataset.NewDataset()
		if err := it.Add(dataelem.NewDataElement(tagSeriesUID, dataelem.UI, s)); err != nil {
			return nil, err
		}
		if err := it.SetSequence(tagContourImageSeq, images[s]...); err != nil {
			return nil, err
		}
		seriesItems = append(seriesItems, it)
	}
	study := dataset.NewDataset()
	for _, e := range []*dataelem.DataElement{
		dataelem.NewDataElement(tagRefSOPClass, dataelem.UI, detachedStudyManagement),
		dataelem.NewDataElement(tagRefSOPInst, dataelem.UI, studyUID),
	} {
		if err := study.Add(e); err != nil {
			return nil, err
		}
	}
	if err := study.SetSequence(tagRefSeriesSeq, seriesItems...); err != nil {
		return nil, err
	}
	item := dataset.NewDataset()
	if err := item.Add(dataelem.NewDataElement(tagFoRUID, dataelem.UI, forUID)); err != nil {
		return nil, err
	}
	return item, item.SetSequence(tagRefStudySeq, study)
}

// detachedStudyManagement is the SOP Class UID PS3.3 C.8.8.5 gives for the
// reference to a study from the RT Referenced Study Sequence.
const detachedStudyManagement = "1.2.840.10008.3.1.2.3.1"
