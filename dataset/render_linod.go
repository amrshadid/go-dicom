package dataset

import (
	"github.com/amrshadid/go-dicom/internal/gsdf"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagMinDensity       = tag.New(0x2010, 0x0120)
	tagMaxDensity       = tag.New(0x2010, 0x0130)
	tagIllumination     = tag.New(0x2010, 0x015E)
	tagReflectedAmbient = tag.New(0x2010, 0x0160)
)

// The luminances PS3.4 H.4.2.2.1.1 recommends for transmissive film when
// a film box gives none: Illumination L0 and Reflected Ambient Light La,
// in cd/m².
const (
	defaultIllumination   = 2000
	defaultReflectedLight = 10
)

// linearOD is the Presentation LUT that a Presentation LUT Shape of LIN OD
// stands for (PS3.3 C.11.4): the VOI output, 0 for Min Density (2010,0120)
// to its top for Max Density (2010,0130), linear in optical density, seen
// on a light box of Illumination (2010,015E) in a room that adds Reflected
// Ambient Light (2010,0160), and taken to P-values by the Grayscale
// Standard Display Function (PS3.14). The standard gives no density a
// data set leaves out, so without both densities the shape is drawn as
// IDENTITY, and RenderOptions.Warn is told; the luminances it leaves out
// are the ones PS3.4 H.4.2.2.1.1 recommends, 2000 and 10 cd/m².
//
// Which end is which is a reading, not a quotation: C.11.4's only words
// are "input to Presentation LUT is in linear optical density over the
// range of Min Density (2010,0120) and Max Density", with no figure, and
// nothing says which input value is which density. Input 0 is taken as
// Min Density, the range read in the order the clause names its ends, so
// that a higher value is a denser, darker film, as a density is.
func (r *renderer) linearOD() *lut {
	number := func(t tag.Tag) (float64, bool) {
		if v := r.ds.Floats(t); len(v) > 0 {
			return v[0], true
		}
		return 0, false
	}
	dmin, okMin := number(tagMinDensity)
	dmax, okMax := number(tagMaxDensity)
	if !okMin || !okMax || !(dmax > dmin) || dmin < 0 {
		r.warn("render: a Presentation LUT Shape of LIN OD without a Min Density (2010,0120) below its Max Density (2010,0130), " +
			"which the standard gives no default for (PS3.3 C.11.4, C.13.3); drawn as IDENTITY")
		return nil
	}
	l0, ok := number(tagIllumination)
	if !ok || !(l0 > 0) {
		l0 = defaultIllumination
	}
	la, ok := number(tagReflectedAmbient)
	if !ok || la < 0 {
		la = defaultReflectedLight
	}
	// Min and Max Density are in hundredths of an optical density.
	return &lut{entries: gsdf.LinearOD(4096, dmin/100, dmax/100, l0, la), top: 65535}
}
