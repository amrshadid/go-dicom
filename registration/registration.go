// Package registration reads the objects that relate one coordinate system to
// another: Spatial Registration (PS3.3 A.39.1), Deformable Spatial Registration
// (A.39.2) and Spatial Fiducials (A.40). The three are read-only: each has a
// typed reader that keeps the matrices, grids and points as numbers and leaves
// the rest of the object to the data set.
//
// A [Matrix] is the 4x4 Frame of Reference Transformation Matrix as the
// standard writes it, 16 numbers row by row, and [Matrix.Apply] moves a point
// by it.
package registration

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The SOP classes read here.
const (
	SpatialRegistrationStorage           = "1.2.840.10008.5.1.4.1.1.66.1"
	SpatialFiducialsStorage              = "1.2.840.10008.5.1.4.1.1.66.2"
	DeformableSpatialRegistrationStorage = "1.2.840.10008.5.1.4.1.1.66.3"
)

// ErrWrongClass is wrapped by the error a reader returns for a data set of
// another SOP class.
var ErrWrongClass = errors.New("registration: wrong SOP class")

var (
	tagSOPClass          = tag.New(0x0008, 0x0016)
	tagFrameOfReference  = tag.New(0x0020, 0x0052)
	tagReferencedImages  = tag.New(0x0008, 0x1140)
	tagRefSOPClass       = tag.New(0x0008, 0x1150)
	tagRefSOPInstance    = tag.New(0x0008, 0x1155)
	tagRefFrameNumber    = tag.New(0x0008, 0x1160)
	tagRegistrationSeq   = tag.New(0x0070, 0x0308)
	tagMatrixRegSeq      = tag.New(0x0070, 0x0309)
	tagMatrixSeq         = tag.New(0x0070, 0x030A)
	tagMatrixType        = tag.New(0x0070, 0x030C)
	tagRegTypeCodeSeq    = tag.New(0x0070, 0x030D)
	tagTransformMatrix   = tag.New(0x3006, 0x00C6)
	tagTransformComment  = tag.New(0x3006, 0x00C8)
	tagUsedFiducialsSeq  = tag.New(0x0070, 0x0314)
	tagUsedSegmentsSeq   = tag.New(0x0062, 0x0012)
	tagUsedROISeq        = tag.New(0x0070, 0x0315)
	tagFiducialUID       = tag.New(0x0070, 0x031A)
	tagRefSegmentNumber  = tag.New(0x0062, 0x000B)
	tagRefROINumber      = tag.New(0x3006, 0x0084)
	tagDeformableSeq     = tag.New(0x0064, 0x0002)
	tagSourceFrameOfRef  = tag.New(0x0064, 0x0003)
	tagGridSequence      = tag.New(0x0064, 0x0005)
	tagGridDimensions    = tag.New(0x0064, 0x0007)
	tagGridResolution    = tag.New(0x0064, 0x0008)
	tagVectorGridData    = tag.New(0x0064, 0x0009)
	tagPreMatrixSeq      = tag.New(0x0064, 0x000F)
	tagPostMatrixSeq     = tag.New(0x0064, 0x0010)
	tagImageOrientation  = tag.New(0x0020, 0x0037)
	tagImagePosition     = tag.New(0x0020, 0x0032)
	tagFiducialSetSeq    = tag.New(0x0070, 0x031C)
	tagFiducialSeq       = tag.New(0x0070, 0x031E)
	tagFiducialID        = tag.New(0x0070, 0x0310)
	tagFiducialIDCodeSeq = tag.New(0x0070, 0x0311)
	tagFiducialDesc      = tag.New(0x0070, 0x030F)
	tagCategoryCodeSeq   = tag.New(0x0070, 0x031F)
	tagShapeType         = tag.New(0x0070, 0x0306)
	tagNumContourPoints  = tag.New(0x3006, 0x0046)
	tagContourData       = tag.New(0x3006, 0x0050)
	tagUncertaintyRadius = tag.New(0x0070, 0x0312)
	tagGraphicCoordsSeq  = tag.New(0x0070, 0x0318)
	tagGraphicData       = tag.New(0x0070, 0x0022)
	tagContentLabel      = tag.New(0x0070, 0x0080)
)

// Matrix is a Frame of Reference Transformation Matrix (PS3.3 C.20.2.1.1): a
// 4x4 matrix in homogeneous coordinates, 16 numbers in row-major order. It
// takes a point in the Frame of Reference of the registration item to the
// Frame of Reference it is registered to.
type Matrix [16]float64

// Identity is the matrix that moves nothing.
var Identity = Matrix{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}

// Apply is M times the column (x, y, z, 1). The registration types of the
// standard (RIGID, RIGID_SCALE, AFFINE) have a last row of 0 0 0 1; a matrix
// whose last row is another is projective, and the result is divided by w.
func (m Matrix) Apply(p [3]float64) [3]float64 {
	x := m[0]*p[0] + m[1]*p[1] + m[2]*p[2] + m[3]
	y := m[4]*p[0] + m[5]*p[1] + m[6]*p[2] + m[7]
	z := m[8]*p[0] + m[9]*p[1] + m[10]*p[2] + m[11]
	w := m[12]*p[0] + m[13]*p[1] + m[14]*p[2] + m[15]
	if w != 1 && w != 0 {
		x, y, z = x/w, y/w, z/w
	}
	return [3]float64{x, y, z}
}

// Mul is the matrix that does b and then m: m times b.
func (m Matrix) Mul(b Matrix) Matrix {
	var out Matrix
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			var s float64
			for k := 0; k < 4; k++ {
				s += m[4*i+k] * b[4*k+j]
			}
			out[4*i+j] = s
		}
	}
	return out
}

// Inverse is the matrix that undoes m, and false when m has none.
func (m Matrix) Inverse() (Matrix, bool) {
	// Gauss-Jordan on [m | I] with partial pivoting.
	var a [4][8]float64
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			a[i][j] = m[4*i+j]
		}
		a[i][4+i] = 1
	}
	for c := 0; c < 4; c++ {
		p := c
		for r := c + 1; r < 4; r++ {
			if math.Abs(a[r][c]) > math.Abs(a[p][c]) {
				p = r
			}
		}
		if math.Abs(a[p][c]) < 1e-300 {
			return Matrix{}, false
		}
		a[c], a[p] = a[p], a[c]
		d := a[c][c]
		for j := range a[c] {
			a[c][j] /= d
		}
		for r := 0; r < 4; r++ {
			if r != c {
				f := a[r][c]
				for j := range a[r] {
					a[r][j] -= f * a[c][j]
				}
			}
		}
	}
	var out Matrix
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			out[4*i+j] = a[i][4+j]
		}
	}
	return out, true
}

// Transform is one matrix with its type: RIGID, RIGID_SCALE or AFFINE.
type Transform struct {
	Matrix Matrix
	Type   string
}

// Reference names an image (or one frame of it) by SOP instance.
type Reference struct {
	SOPClassUID    string
	SOPInstanceUID string
	// Frames are the Referenced Frame Number, one-based.
	Frames []int
}

// Registration is one item of the Registration Sequence of a Spatial
// Registration: a Frame of Reference, and how to get from it to the one the
// first item names.
type Registration struct {
	FrameOfReferenceUID string
	// Images are the Referenced Image Sequence: the images that Frame of
	// Reference applies to, when it is not all of them.
	Images  []Reference
	Comment string
	// Type is the Registration Type Code Sequence (CID 7100), nil when empty.
	Type *codes.Code
	// Transforms are the Matrix Sequence, in the order they are applied.
	Transforms []Transform
	// UsedFiducials are the Fiducial UIDs the registration was computed from;
	// UsedSegments the Referenced Segment Numbers; UsedROIs the Referenced ROI
	// Numbers.
	UsedFiducials []string
	UsedSegments  []int
	UsedROIs      []int
}

// Matrix is the registration's one matrix: the product of its Transforms,
// the last applied first (a point is moved by the first Transform, then the
// next). A registration with none is the identity.
func (r Registration) Matrix() Matrix {
	m := Identity
	for _, t := range r.Transforms {
		m = t.Matrix.Mul(m)
	}
	return m
}

// SpatialRegistration is a Spatial Registration (A.39.1).
type SpatialRegistration struct {
	SOPClassUID   string
	ContentLabel  string
	Registrations []Registration
	// Findings are what reading could not interpret and went on from.
	Findings []string
}

// ReadSpatialRegistration reads a Spatial Registration. It is lenient: a matrix
// that does not hold 16 numbers is left out and said in Findings.
func ReadSpatialRegistration(ds *dataset.Dataset) (*SpatialRegistration, error) {
	r := &SpatialRegistration{}
	if err := classOf(ds, SpatialRegistrationStorage, &r.SOPClassUID); err != nil {
		return nil, err
	}
	r.ContentLabel = ds.TextOrEmpty(tagContentLabel)
	for i, item := range ds.Items(tagRegistrationSeq) {
		reg := Registration{
			FrameOfReferenceUID: item.TextOrEmpty(tagFrameOfReference),
			Images:              references(item),
		}
		if mr := item.FirstItem(tagMatrixRegSeq); mr != nil {
			reg.Comment = mr.TextOrEmpty(tagTransformComment)
			if c := mr.FirstItem(tagRegTypeCodeSeq); c != nil {
				code := dataset.CodeOf(c)
				reg.Type = &code
			}
			for _, t := range mr.Items(tagMatrixSeq) {
				m, ok := matrixOf(t)
				if !ok {
					r.Findings = append(r.Findings, fmt.Sprintf("registration %d: a Frame of Reference Transformation Matrix does not hold 16 numbers", i+1))
					continue
				}
				reg.Transforms = append(reg.Transforms, Transform{Matrix: m, Type: strings.TrimSpace(t.TextOrEmpty(tagMatrixType))})
			}
		} else {
			r.Findings = append(r.Findings, fmt.Sprintf("registration %d has no Matrix Registration Sequence", i+1))
		}
		for _, f := range item.Items(tagUsedFiducialsSeq) {
			reg.UsedFiducials = append(reg.UsedFiducials, f.TextOrEmpty(tagFiducialUID))
		}
		for _, f := range item.Items(tagUsedSegmentsSeq) {
			if n, ok := f.Uint(tagRefSegmentNumber); ok {
				reg.UsedSegments = append(reg.UsedSegments, int(n))
			}
		}
		for _, f := range item.Items(tagUsedROISeq) {
			if n, ok := f.Uint(tagRefROINumber); ok {
				reg.UsedROIs = append(reg.UsedROIs, int(n))
			}
		}
		r.Registrations = append(r.Registrations, reg)
	}
	return r, nil
}

// DeformableRegistration is a Deformable Spatial Registration (A.39.2): a
// matrix before, a grid of displacement vectors, a matrix after.
type DeformableRegistration struct {
	SOPClassUID   string
	ContentLabel  string
	Registrations []Deformable
	Findings      []string
}

// Deformable is one item of the Deformable Registration Sequence.
type Deformable struct {
	// SourceFrameOfReferenceUID is the Frame of Reference the registration
	// starts from.
	SourceFrameOfReferenceUID string
	Images                    []Reference
	Comment                   string
	Type                      *codes.Code
	// Pre and Post are the matrices applied before and after the grid, nil
	// where the object has none.
	Pre, Post *Transform
	// Grids are the Deformable Registration Grid Sequence.
	Grids         []Grid
	UsedFiducials []string
}

// Grid is a grid of displacement vectors (PS3.3 C.20.3.1.2): Dimensions grid
// points along the columns, rows and slices of a grid whose origin is Position
// and whose axes are Orientation, Resolution millimeters apart.
type Grid struct {
	// Orientation is Image Orientation (Patient): the row and the column
	// direction cosines; the slice direction is their cross product.
	Orientation [6]float64
	Position    [3]float64
	Dimensions  [3]int
	Resolution  [3]float64

	item *dataset.Dataset
}

// Vectors is the Vector Grid Data: three float32 values (dx, dy, dz) per grid
// point, columns fastest, then rows, then slices; the whole grid is
// Dimensions[0]*Dimensions[1]*Dimensions[2] points. It is read when asked, not
// with the object. It is an error if the data's length does not fit the grid.
func (g Grid) Vectors() ([][3]float32, error) {
	if g.item == nil {
		return nil, errors.New("registration: the grid was not read from an object")
	}
	flat := g.item.Floats(tagVectorGridData)
	n := g.Dimensions[0] * g.Dimensions[1] * g.Dimensions[2]
	if g.Dimensions[0] <= 0 || g.Dimensions[1] <= 0 || g.Dimensions[2] <= 0 || n > math.MaxInt32/3 {
		return nil, fmt.Errorf("registration: grid dimensions %v are not a grid", g.Dimensions)
	}
	if len(flat) != 3*n {
		return nil, fmt.Errorf("registration: Vector Grid Data holds %d values and a grid of %v needs %d", len(flat), g.Dimensions, 3*n)
	}
	out := make([][3]float32, n)
	for i := range out {
		out[i] = [3]float32{float32(flat[3*i]), float32(flat[3*i+1]), float32(flat[3*i+2])}
	}
	return out, nil
}

// ReadDeformableRegistration reads a Deformable Spatial Registration.
func ReadDeformableRegistration(ds *dataset.Dataset) (*DeformableRegistration, error) {
	r := &DeformableRegistration{}
	if err := classOf(ds, DeformableSpatialRegistrationStorage, &r.SOPClassUID); err != nil {
		return nil, err
	}
	r.ContentLabel = ds.TextOrEmpty(tagContentLabel)
	for i, item := range ds.Items(tagDeformableSeq) {
		d := Deformable{
			SourceFrameOfReferenceUID: item.TextOrEmpty(tagSourceFrameOfRef),
			Images:                    references(item),
			Comment:                   item.TextOrEmpty(tagTransformComment),
		}
		if c := item.FirstItem(tagRegTypeCodeSeq); c != nil {
			code := dataset.CodeOf(c)
			d.Type = &code
		}
		for _, side := range []struct {
			t   tag.Tag
			dst **Transform
		}{{tagPreMatrixSeq, &d.Pre}, {tagPostMatrixSeq, &d.Post}} {
			if m := item.FirstItem(side.t); m != nil {
				if mat, ok := matrixOf(m); ok {
					*side.dst = &Transform{Matrix: mat, Type: strings.TrimSpace(m.TextOrEmpty(tagMatrixType))}
				} else {
					r.Findings = append(r.Findings, fmt.Sprintf("registration %d: a Frame of Reference Transformation Matrix does not hold 16 numbers", i+1))
				}
			}
		}
		for _, g := range item.Items(tagGridSequence) {
			grid := Grid{item: g}
			if o := g.Floats(tagImageOrientation); len(o) == 6 {
				copy(grid.Orientation[:], o)
			} else {
				r.Findings = append(r.Findings, fmt.Sprintf("registration %d: a grid has no Image Orientation (Patient) of six numbers", i+1))
			}
			if p := g.Floats(tagImagePosition); len(p) == 3 {
				copy(grid.Position[:], p)
			}
			if n := g.Ints(tagGridDimensions); len(n) == 3 {
				copy(grid.Dimensions[:], n)
			} else {
				r.Findings = append(r.Findings, fmt.Sprintf("registration %d: a grid has no Grid Dimensions of three numbers", i+1))
			}
			if v := g.Floats(tagGridResolution); len(v) == 3 {
				copy(grid.Resolution[:], v)
			}
			d.Grids = append(d.Grids, grid)
		}
		for _, f := range item.Items(tagUsedFiducialsSeq) {
			d.UsedFiducials = append(d.UsedFiducials, f.TextOrEmpty(tagFiducialUID))
		}
		r.Registrations = append(r.Registrations, d)
	}
	return r, nil
}

// Fiducials is a Spatial Fiducials object (A.40).
type Fiducials struct {
	SOPClassUID  string
	ContentLabel string
	Sets         []FiducialSet
	Findings     []string
}

// FiducialSet is one item of the Fiducial Set Sequence: fiducials in one Frame
// of Reference.
type FiducialSet struct {
	FrameOfReferenceUID string
	Images              []Reference
	Fiducials           []Fiducial
}

// Fiducial is a point, a line, a plane or another shape marked on the patient.
type Fiducial struct {
	Identifier  string
	Description string
	UID         string
	// Category is the Fiducials Property Category (CID 7110) and Code the
	// Fiducial Identifier Code, nil when absent.
	Category, Code *codes.Code
	// Shape is POINT, LINE, PLANE, SURFACE, ELLIPSE or MULTIPOINT (and the
	// others the standard adds).
	Shape string
	// Contour is the Contour Data as (x, y, z) triplets in the Frame of
	// Reference of the set, when the fiducial has it.
	Contour [][3]float64
	// Graphic are the Graphic Coordinates Data: (column, row) points on one
	// image each.
	Graphic []GraphicPoints
	// UncertaintyRadius is the Contour Uncertainty Radius, 0 when absent.
	UncertaintyRadius float64
}

// GraphicPoints are the (column, row) pairs of one Graphic Coordinates Data
// item, and the image they are on.
type GraphicPoints struct {
	Points [][2]float64
	Image  Reference
}

// ReadFiducials reads a Spatial Fiducials object.
func ReadFiducials(ds *dataset.Dataset) (*Fiducials, error) {
	r := &Fiducials{}
	if err := classOf(ds, SpatialFiducialsStorage, &r.SOPClassUID); err != nil {
		return nil, err
	}
	r.ContentLabel = ds.TextOrEmpty(tagContentLabel)
	for i, setItem := range ds.Items(tagFiducialSetSeq) {
		set := FiducialSet{FrameOfReferenceUID: setItem.TextOrEmpty(tagFrameOfReference), Images: references(setItem)}
		for j, item := range setItem.Items(tagFiducialSeq) {
			f := Fiducial{
				Identifier:  item.TextOrEmpty(tagFiducialID),
				Description: item.TextOrEmpty(tagFiducialDesc),
				UID:         item.TextOrEmpty(tagFiducialUID),
				Shape:       strings.TrimSpace(item.TextOrEmpty(tagShapeType)),
			}
			if c := item.FirstItem(tagCategoryCodeSeq); c != nil {
				code := dataset.CodeOf(c)
				f.Category = &code
			}
			if c := item.FirstItem(tagFiducialIDCodeSeq); c != nil {
				code := dataset.CodeOf(c)
				f.Code = &code
			}
			if v := item.Floats(tagUncertaintyRadius); len(v) == 1 {
				f.UncertaintyRadius = v[0]
			}
			if item.Contains(tagContourData) {
				flat := item.Floats(tagContourData)
				if flat == nil || len(flat)%3 != 0 {
					r.Findings = append(r.Findings, fmt.Sprintf("set %d fiducial %d: Contour Data does not hold a whole number of (x, y, z) points", i+1, j+1))
				} else {
					for k := 0; k < len(flat); k += 3 {
						f.Contour = append(f.Contour, [3]float64{flat[k], flat[k+1], flat[k+2]})
					}
					if n, ok := item.Uint(tagNumContourPoints); ok && int(n) != len(f.Contour) {
						r.Findings = append(r.Findings, fmt.Sprintf("set %d fiducial %d: Contour Data holds %d points and Number of Contour Points says %d", i+1, j+1, len(f.Contour), n))
					}
				}
			}
			for _, g := range item.Items(tagGraphicCoordsSeq) {
				gp := GraphicPoints{}
				if img := references(g); len(img) > 0 {
					gp.Image = img[0]
				}
				flat := g.Floats(tagGraphicData)
				if len(flat)%2 != 0 {
					r.Findings = append(r.Findings, fmt.Sprintf("set %d fiducial %d: Graphic Data does not hold (column, row) pairs", i+1, j+1))
					flat = flat[:len(flat)-1]
				}
				for k := 0; k+1 < len(flat); k += 2 {
					gp.Points = append(gp.Points, [2]float64{flat[k], flat[k+1]})
				}
				f.Graphic = append(f.Graphic, gp)
			}
			set.Fiducials = append(set.Fiducials, f)
		}
		r.Sets = append(r.Sets, set)
	}
	return r, nil
}

func classOf(ds *dataset.Dataset, want string, into *string) error {
	if ds == nil {
		return errors.New("registration: no data set")
	}
	*into = ds.TextOrEmpty(tagSOPClass)
	if *into != want {
		return fmt.Errorf("%w: SOP Class UID %q is not %s", ErrWrongClass, *into, want)
	}
	return nil
}

func matrixOf(item *dataset.Dataset) (Matrix, bool) {
	v := item.Floats(tagTransformMatrix)
	if len(v) != 16 {
		return Matrix{}, false
	}
	var m Matrix
	copy(m[:], v)
	return m, true
}

func references(item *dataset.Dataset) []Reference {
	var out []Reference
	for _, r := range item.Items(tagReferencedImages) {
		ref := Reference{SOPClassUID: r.TextOrEmpty(tagRefSOPClass), SOPInstanceUID: r.TextOrEmpty(tagRefSOPInstance)}
		ref.Frames = r.Ints(tagRefFrameNumber)
		out = append(out, ref)
	}
	return out
}
