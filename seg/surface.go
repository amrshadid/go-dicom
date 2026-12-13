package seg

import (
	"errors"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// SurfaceSegmentationStorage is the SOP Class of a Surface Segmentation
// (PS3.3 A.57): segments described as in a pixel segmentation, each made of
// triangle meshes in the patient coordinate system.
const SurfaceSegmentationStorage = "1.2.840.10008.5.1.4.1.1.66.5"

// ErrNotSurfaceSegmentation is wrapped by the error ReadSurfaces returns for a
// data set that is no Surface Segmentation.
var ErrNotSurfaceSegmentation = errors.New("seg: not a Surface Segmentation (SOP Class 1.2.840.10008.5.1.4.1.1.66.5)")

// Surface Mesh (PS3.3 C.27) and Surface Segmentation (C.8.23) attributes.
var (
	tagSurfaceSequence      = tag.New(0x0066, 0x0002)
	tagSurfaceNumber        = tag.New(0x0066, 0x0003)
	tagSurfaceComments      = tag.New(0x0066, 0x0004)
	tagSurfaceProcessing    = tag.New(0x0066, 0x0009)
	tagPresentationOpacity  = tag.New(0x0066, 0x000C)
	tagPresentationType     = tag.New(0x0066, 0x000D)
	tagFiniteVolume         = tag.New(0x0066, 0x000E)
	tagManifold             = tag.New(0x0066, 0x0010)
	tagSurfacePointsSeq     = tag.New(0x0066, 0x0011)
	tagSurfaceNormalsSeq    = tag.New(0x0066, 0x0012)
	tagSurfacePrimitivesSeq = tag.New(0x0066, 0x0013)
	tagNumberOfPoints       = tag.New(0x0066, 0x0015)
	tagPointCoordinates     = tag.New(0x0066, 0x0016)
	tagNumberOfVectors      = tag.New(0x0066, 0x001E)
	tagVectorDimensionality = tag.New(0x0066, 0x001F)
	tagVectorCoordinates    = tag.New(0x0066, 0x0021)
	tagTriangleList16       = tag.New(0x0066, 0x0023)
	tagEdgeList16           = tag.New(0x0066, 0x0024)
	tagVertexList16         = tag.New(0x0066, 0x0025)
	tagStripSequence        = tag.New(0x0066, 0x0026)
	tagFanSequence          = tag.New(0x0066, 0x0027)
	tagLineSequence         = tag.New(0x0066, 0x0028)
	tagPrimitiveList16      = tag.New(0x0066, 0x0029)
	tagRefSurfaceSequence   = tag.New(0x0066, 0x002B)
	tagRefSurfaceNumber     = tag.New(0x0066, 0x002C)
	tagSurfaceAlgorithmSeq  = tag.New(0x0066, 0x002D)
	tagFacetSequence        = tag.New(0x0066, 0x0034)
	tagPrimitiveList        = tag.New(0x0066, 0x0040)
	tagTriangleList         = tag.New(0x0066, 0x0041)
	tagEdgeList             = tag.New(0x0066, 0x0042)
	tagVertexList           = tag.New(0x0066, 0x0043)
	tagSegCategory          = tag.New(0x0062, 0x0003)
	tagSegPropertyType      = tag.New(0x0062, 0x000F)
)

// SurfaceSegmentation is a Surface Segmentation read: the segments, the
// surfaces, and which surfaces make up which segment.
type SurfaceSegmentation struct {
	SOPClassUID         string
	FrameOfReferenceUID string
	// Segments are described as those of a pixel segmentation are.
	Segments []Segment
	// Surfaces are the meshes, in the order the file holds them.
	Surfaces []Surface
	// Links say which surfaces make up each segment, in the order of the
	// Segment Sequence.
	Links []SegmentSurface
	// Findings are what reading could not interpret and went on from.
	Findings []Finding
}

// SegmentSurface is one entry of a segment's Referenced Surface Sequence.
type SegmentSurface struct {
	SegmentNumber int
	SurfaceNumber int
	// Algorithm is the Segment Surface Generation Algorithm Identification
	// (0066,002D), the first item.
	Algorithm *Algorithm
}

// Surface is a Surface Mesh (PS3.3 C.27) in the patient coordinate system of
// the object's Frame of Reference, in millimeters.
type Surface struct {
	Number   int
	Comments string
	// Category and PropertyType are the Segmented Property codes of the
	// surface, when it gives them.
	Category, PropertyType *codes.Code
	// Processing is Surface Processing (0066,0009): YES or NO.
	Processing string
	// Opacity is the Recommended Presentation Opacity, 0 to 1; PresentationType
	// is SURFACE, WIREFRAME or POINTS.
	Opacity          float64
	PresentationType string
	FiniteVolume     string // YES, NO or UNKNOWN
	Manifold         string // YES, NO or UNKNOWN

	// Points are the Point Coordinates Data as (x, y, z) triplets, exactly the
	// 32-bit floats stored.
	Points [][3]float32
	// Normals are the Vector Coordinate Data when it has dimensionality three,
	// one per point.
	Normals [][3]float32

	// The primitives index Points, counted from 0 (the standard counts from 1).
	Triangles [][3]uint32
	Edges     [][2]uint32
	Vertices  []uint32
	Strips    [][]uint32
	Fans      [][]uint32
	Lines     [][]uint32
	Facets    [][]uint32
}

// ReadSurfaces reads a Surface Segmentation. It is lenient: what cannot be read
// is in Findings and the rest is returned; the error is for another SOP class.
// The mesh is read to a typed model and nothing else of the object is kept.
func ReadSurfaces(ds *dataset.Dataset) (*SurfaceSegmentation, error) {
	if ds == nil {
		return nil, errors.New("seg: no data set")
	}
	s := &SurfaceSegmentation{
		SOPClassUID:         ds.TextOrEmpty(tagSOPClass),
		FrameOfReferenceUID: ds.TextOrEmpty(tagFrameOfReference),
	}
	if s.SOPClassUID != SurfaceSegmentationStorage {
		return s, fmt.Errorf("%w: %q", ErrNotSurfaceSegmentation, s.SOPClassUID)
	}
	// The segments are the pixel segmentation's own reading.
	tmp := &Segmentation{}
	tmp.readSegments(ds)
	s.Segments, s.Findings = tmp.Segments, tmp.Findings
	for _, item := range ds.Items(tagSegmentSequence) {
		number, ok := item.Uint(tagSegmentNumber)
		if !ok {
			continue
		}
		for _, ref := range item.Items(tagRefSurfaceSequence) {
			link := SegmentSurface{SegmentNumber: int(number)}
			if n, ok := ref.Uint(tagRefSurfaceNumber); ok {
				link.SurfaceNumber = int(n)
			} else {
				s.note("segment %d: a Referenced Surface Sequence item has no Referenced Surface Number", number)
			}
			if a := ref.FirstItem(tagSurfaceAlgorithmSeq); a != nil {
				link.Algorithm = &Algorithm{
					Family:     dataset.CodeOf(a.FirstItem(tagAlgorithmFamily)),
					Name:       a.TextOrEmpty(tagAlgorithmNameOf),
					Version:    a.TextOrEmpty(tagAlgorithmVersion),
					Parameters: a.TextOrEmpty(tagAlgorithmParams),
					Source:     a.TextOrEmpty(tagAlgorithmSource),
				}
			}
			s.Links = append(s.Links, link)
		}
	}
	for i, item := range ds.Items(tagSurfaceSequence) {
		s.Surfaces = append(s.Surfaces, s.readSurface(i+1, item))
	}
	return s, nil
}

func (s *SurfaceSegmentation) note(format string, args ...any) {
	if len(s.Findings) < maxFindings {
		s.Findings = append(s.Findings, Finding{Message: fmt.Sprintf(format, args...)})
	}
}

func (s *SurfaceSegmentation) readSurface(position int, item *dataset.Dataset) Surface {
	f := Surface{
		Comments:         item.TextOrEmpty(tagSurfaceComments),
		Processing:       strings.TrimSpace(item.TextOrEmpty(tagSurfaceProcessing)),
		PresentationType: strings.TrimSpace(item.TextOrEmpty(tagPresentationType)),
		FiniteVolume:     strings.TrimSpace(item.TextOrEmpty(tagFiniteVolume)),
		Manifold:         strings.TrimSpace(item.TextOrEmpty(tagManifold)),
	}
	if n, ok := item.Uint(tagSurfaceNumber); ok {
		f.Number = int(n)
	} else {
		s.note("surface %d has no Surface Number", position)
		f.Number = position
	}
	if v := item.Floats(tagPresentationOpacity); len(v) == 1 {
		f.Opacity = v[0]
	}
	if c := item.FirstItem(tagSegCategory); c != nil {
		code := dataset.CodeOf(c)
		f.Category = &code
	}
	if c := item.FirstItem(tagSegPropertyType); c != nil {
		code := dataset.CodeOf(c)
		f.PropertyType = &code
	}
	if pts := item.FirstItem(tagSurfacePointsSeq); pts != nil {
		f.Points = s.triples(position, pts, tagPointCoordinates, tagNumberOfPoints, "Point Coordinates Data")
	} else {
		s.note("surface %d has no Surface Points Sequence", position)
	}
	if vec := item.FirstItem(tagSurfaceNormalsSeq); vec != nil {
		if dim, _ := vec.Uint(tagVectorDimensionality); dim == 3 {
			f.Normals = s.triples(position, vec, tagVectorCoordinates, tagNumberOfVectors, "Vector Coordinate Data")
		} else if vec.Contains(tagVectorCoordinates) {
			s.note("surface %d: vectors of dimensionality %d are not read", position, dim)
		}
	}
	if prim := item.FirstItem(tagSurfacePrimitivesSeq); prim != nil {
		s.readPrimitives(&f, position, prim)
	} else {
		s.note("surface %d has no Surface Mesh Primitives Sequence", position)
	}
	return f
}

// triples reads an OF list as (x, y, z) triplets, and checks it against the
// count the object states.
func (s *SurfaceSegmentation) triples(position int, item *dataset.Dataset, data, count tag.Tag, name string) [][3]float32 {
	if !item.Contains(data) {
		return nil
	}
	flat := item.Floats(data)
	if flat == nil {
		s.note("surface %d: %s is empty or holds a value that is not a number", position, name)
		return nil
	}
	if len(flat)%3 != 0 {
		s.note("surface %d: %s holds %d values, not a multiple of three; the last %d are dropped", position, name, len(flat), len(flat)%3)
		flat = flat[:len(flat)-len(flat)%3]
	}
	out := make([][3]float32, len(flat)/3)
	for i := range out {
		for k := 0; k < 3; k++ {
			out[i][k] = float32(flat[3*i+k])
		}
	}
	if n, ok := item.Uint(count); ok && int(n) != len(out) {
		s.note("surface %d: %s holds %d triplets and the count says %d", position, name, len(out), n)
	}
	return out
}

// indices reads an index list, the long form (OL) when there is one and else
// the 16-bit one (OW), and makes the indices zero-based.
func (s *SurfaceSegmentation) indices(position int, item *dataset.Dataset, long, short tag.Tag, name string) []uint32 {
	t := long
	if !item.Contains(t) {
		t = short
	}
	if !item.Contains(t) {
		return nil
	}
	var raw []uint32
	if t == short {
		// OW holds unsigned 16-bit words.
		if elem, ok := item.Get(t); ok {
			if b, ok := elem.Bytes(); ok {
				for i := 0; i+1 < len(b); i += 2 {
					raw = append(raw, uint32(b[i])|uint32(b[i+1])<<8)
				}
			}
		}
	} else {
		for _, v := range item.Ints(t) {
			raw = append(raw, uint32(v))
		}
	}
	for i, v := range raw {
		if v == 0 {
			s.note("surface %d: %s holds the index 0, which the standard does not use (it counts from 1)", position, name)
			raw = raw[:0]
			break
		}
		raw[i] = v - 1
	}
	return raw
}

func (s *SurfaceSegmentation) readPrimitives(f *Surface, position int, prim *dataset.Dataset) {
	if flat := s.indices(position, prim, tagTriangleList, tagTriangleList16, "Triangle Point Index List"); len(flat) > 0 {
		if len(flat)%3 != 0 {
			s.note("surface %d: the triangle index list holds %d values, not a multiple of three", position, len(flat))
			flat = flat[:len(flat)-len(flat)%3]
		}
		for i := 0; i+2 < len(flat); i += 3 {
			f.Triangles = append(f.Triangles, [3]uint32{flat[i], flat[i+1], flat[i+2]})
		}
	}
	if flat := s.indices(position, prim, tagEdgeList, tagEdgeList16, "Edge Point Index List"); len(flat) > 0 {
		for i := 0; i+1 < len(flat); i += 2 {
			f.Edges = append(f.Edges, [2]uint32{flat[i], flat[i+1]})
		}
	}
	f.Vertices = s.indices(position, prim, tagVertexList, tagVertexList16, "Vertex Point Index List")
	each := func(seq tag.Tag, name string) [][]uint32 {
		var out [][]uint32
		for _, it := range prim.Items(seq) {
			out = append(out, s.indices(position, it, tagPrimitiveList, tagPrimitiveList16, name))
		}
		return out
	}
	f.Strips = each(tagStripSequence, "Primitive Point Index List of a triangle strip")
	f.Fans = each(tagFanSequence, "Primitive Point Index List of a triangle fan")
	f.Lines = each(tagLineSequence, "Primitive Point Index List of a line")
	f.Facets = each(tagFacetSequence, "Primitive Point Index List of a facet")
	// An index that names no point is the reader's to find, not the caller's.
	check := func(kind string, idx uint32) bool {
		if int(idx) >= len(f.Points) {
			s.note("surface %d: a %s names point %d and the surface has %d points", position, kind, idx+1, len(f.Points))
			return false
		}
		return true
	}
	for _, t := range f.Triangles {
		if !check("triangle", t[0]) || !check("triangle", t[1]) || !check("triangle", t[2]) {
			break
		}
	}
}
