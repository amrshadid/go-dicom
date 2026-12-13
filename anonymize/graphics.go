package anonymize

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"sync"
	"weak"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// The Clean Graphics Option (PS3.15 E.3.3, Table E.1-1 column "Clean
// Graphics"). The standard asks that graphics, text annotations and overlays
// that correspond to removed attributes be removed or cleaned, and says that
// removing all of them satisfies the option. This package cleans what it can
// read and removes the rest:
//
//   - Graphic Annotation Sequence (0070,0001) is kept and walked. In its
//     items the Unformatted Text Value (0070,0006) of a text object goes to
//     the [TextCleaner]; the geometry of the graphic objects is kept.
//   - Overlay Comments (60xx,4000), Overlay Description (60xx,0022) and
//     Overlay Label (60xx,1500) go to the [TextCleaner].
//   - Overlay Data (60xx,3000) is kept, with the rest of its group, only for
//     an overlay the caller cleaned with [Anonymizer.CleanOverlay], or that
//     the [Config.OverlayDetector] looked at. Any other overlay, and every
//     overlay embedded in the pixels, is removed as the Basic Profile says.
//   - Curve Data (50xx,xxxx) is removed: curves are retired, and nothing here
//     renders one to look at it.

var (
	tagGraphicAnnotationSequence = tag.New(0x0070, 0x0001)
	tagUnformattedTextValue      = tag.New(0x0070, 0x0006) // also the text of a waveform annotation, PS3.3 C.10.10.1.2
)

// Elements of an overlay group (PS3.3 C.9.2, Table C.9-1), besides those
// overlay.go names.
const (
	overlayRows    = 0x0010
	overlayColumns = 0x0011
	overlayFrames  = 0x0015 // Number of Frames in Overlay
)

// overlayEntry is what is known of the overlays of one data set.
type overlayEntry struct {
	cleaned  map[uint16]bool // by the caller, with regions
	detected map[uint16]bool // by the detector, in the last Anonymize
}

// overlayLedger remembers, for the data sets an Anonymizer has been asked to
// clean overlays of, which overlays were cleaned and how. A data set is held
// weakly: its entry goes with it.
type overlayLedger struct {
	mu      sync.Mutex
	entries map[weak.Pointer[dataset.Dataset]]*overlayEntry
}

// entry returns the entry of ds, made when create is true.
func (l *overlayLedger) entry(ds *dataset.Dataset, create bool) *overlayEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := weak.Make(ds)
	e := l.entries[key]
	if e == nil && create {
		if l.entries == nil {
			l.entries = map[weak.Pointer[dataset.Dataset]]*overlayEntry{}
		}
		for k := range l.entries {
			if k.Value() == nil {
				delete(l.entries, k)
			}
		}
		e = &overlayEntry{cleaned: map[uint16]bool{}, detected: map[uint16]bool{}}
		l.entries[key] = e
	}
	return e
}

// mark records that group g of ds was cleaned, by the caller or, when
// detector is true, by the detector.
func (l *overlayLedger) mark(ds *dataset.Dataset, g uint16, detector bool) {
	e := l.entry(ds, true)
	l.mu.Lock()
	defer l.mu.Unlock()
	if detector {
		e.detected[g] = true
	} else {
		e.cleaned[g] = true
	}
}

// state says whether group g of ds was cleaned by the caller, or by the
// detector.
func (l *overlayLedger) state(ds *dataset.Dataset, g uint16) (caller, detector bool) {
	e := l.entry(ds, false)
	if e == nil {
		return false, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return e.cleaned[g], e.detected[g]
}

// ErrNoOverlay is returned by [Anonymizer.CleanOverlay] for a group whose
// Overlay Data the data set does not hold.
var ErrNoOverlay = errors.New("anonymize: the data set holds no Overlay Data in that group")

// CleanOverlay fills the regions with zero bits, which show nothing, in every
// frame of the overlay of group (6000 to 601E, even), and tells the Clean
// Graphics Option that someone has looked at this overlay: Anonymize keeps
// it, with its group, where it would otherwise remove it (see
// [Options.CleanGraphics]).
//
// The regions are the caller's, as for [Anonymizer.CleanPixelData], and in the
// overlay's own coordinates: from the top left bit of the plane, which
// Overlay Origin (60xx,0050) places in the image. This does not find text.
// It makes the claim that the overlay holds none once they are filled, so
// they have to cover all of it. No region says the caller looked and found
// nothing to fill. A region is clipped to the plane, and one that covers no
// bit is an error.
//
// It has to run before [Anonymizer.Anonymize], on the data set Anonymize is
// given: what it records is kept for that data set, not for a copy of it, and
// only while the data set lives. An overlay embedded in the pixels has no
// Overlay Data and returns [ErrNoOverlay]; one whose Overlay Data was left in
// the file (SkipBulkData) cannot be read here and returns an error. On an
// error the data set is as it was.
func (a *Anonymizer) CleanOverlay(ds *dataset.Dataset, group uint16, regions ...dataset.PixelRegion) error {
	if ds == nil {
		return fmt.Errorf("dataset is nil")
	}
	if !isOverlayGroup(group) {
		return fmt.Errorf("anonymize: group %04X is not an overlay group (6000 to 601E, even)", group)
	}
	plane, err := readOverlayPlane(ds, group)
	if err != nil {
		return err
	}
	for _, r := range regions {
		if !plane.clear(r) {
			return fmt.Errorf("anonymize: overlay region (%d,%d %dx%d) covers no bit of the %d by %d plane",
				r.X, r.Y, r.Width, r.Height, plane.columns, plane.rows)
		}
	}
	if err := plane.write(ds, group); err != nil {
		return err
	}
	a.overlays.mark(ds, group, false)
	return nil
}

// overlayPlane is the bits of an Overlay Data attribute (PS3.5 8.1.2): one bit
// to a pixel, the first pixel in the least significant bit of the first byte,
// rows after rows, and the frames of a multi-frame overlay one after the
// other with no padding between them.
type overlayPlane struct {
	rows, columns, frames int
	bits                  []byte
}

// readOverlayPlane reads the plane of group g of ds.
func readOverlayPlane(ds *dataset.Dataset, g uint16) (*overlayPlane, error) {
	elem, ok := ds.Get(tag.New(g, overlayData))
	if !ok || !ds.HasOverlayData(g) {
		return nil, ErrNoOverlay
	}
	rows, okR := ds.Uint(tag.New(g, overlayRows))
	columns, okC := ds.Uint(tag.New(g, overlayColumns))
	if !okR || !okC || rows == 0 || columns == 0 {
		return nil, fmt.Errorf("anonymize: overlay %04X has no Overlay Rows and Columns", g)
	}
	// Number of Frames in Overlay is read here, not through
	// dataset.Dataset.Overlays: that reads a value that does not parse, or is
	// below 1, as one frame, which is right for drawing, but here it would
	// leave the bits of the later frames uncleared. A plane whose frame count
	// is unclear is refused instead. The plane is edited as bits, with no
	// image frame to map, so Overlay.PlaneFrame has no part here either.
	frames := 1
	if v := strings.TrimSpace(ds.TextOrEmpty(tag.New(g, overlayFrames))); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("anonymize: overlay %04X has Number of Frames in Overlay %q", g, v)
		}
		frames = n
	}
	raw, ok := elem.Bytes()
	if !ok {
		return nil, fmt.Errorf("anonymize: Overlay Data of group %04X is not in the data set", g)
	}
	need := (uint64(rows)*uint64(columns)*uint64(frames) + 7) / 8
	if uint64(len(raw)) < need {
		return nil, fmt.Errorf("anonymize: Overlay Data of group %04X holds %d bytes, %d needed", g, len(raw), need)
	}
	// Bytes past the last frame belong to no frame: no region and no
	// detector looks at them, so the plane leaves them out and write drops
	// them, rather than putting back bits nobody has seen (PS3.15 E.3.3).
	return &overlayPlane{rows: int(rows), columns: int(columns), frames: frames, bits: append([]byte(nil), raw[:need]...)}, nil
}

// write puts the plane back as the Overlay Data of group g.
func (p *overlayPlane) write(ds *dataset.Dataset, g uint16) error {
	if err := ds.SetValue(tag.New(g, overlayData), dataelem.PadToEven(dataelem.OW, p.bits)); err != nil {
		return fmt.Errorf("anonymize: writing the Overlay Data of group %04X: %w", g, err)
	}
	return nil
}

// frameImage is frame f as a picture the [TextDetector] can look at: white
// where the overlay draws, black elsewhere.
func (p *overlayPlane) frameImage(f int) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, p.columns, p.rows))
	base := f * p.rows * p.columns
	for y := 0; y < p.rows; y++ {
		for x := 0; x < p.columns; x++ {
			i := base + y*p.columns + x
			if p.bits[i>>3]>>(uint(i)&7)&1 != 0 {
				img.SetGray(x, y, color.Gray{Y: 255})
			}
		}
	}
	return img
}

// clear sets to zero the bits of r, clipped to the plane, in every frame, and
// reports whether r covers any bit.
func (p *overlayPlane) clear(r dataset.PixelRegion) bool {
	box := image.Rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height).Intersect(image.Rect(0, 0, p.columns, p.rows))
	if box.Empty() {
		return false
	}
	for f := 0; f < p.frames; f++ {
		base := f * p.rows * p.columns
		for y := box.Min.Y; y < box.Max.Y; y++ {
			for x := box.Min.X; x < box.Max.X; x++ {
				i := base + y*p.columns + x
				p.bits[i>>3] &^= 1 << (uint(i) & 7)
			}
		}
	}
	return true
}

// graphicsOverlays settles the overlays of ds under the Clean Graphics
// Option, before the walk: an overlay the caller cleaned is kept, one the
// detector looks at is kept with what it found filled, and every other
// overlay group is removed. Curve groups go with the walk, by their row. It
// runs after the overlays embedded in the pixels have had their bits cleared,
// which needs the attributes of their groups.
func (a *Anonymizer) graphicsOverlays(ds *dataset.Dataset) {
	if !a.opts.CleanGraphics {
		return
	}
	if e := a.overlays.entry(ds, false); e != nil {
		a.overlays.mu.Lock()
		clear(e.detected)
		a.overlays.mu.Unlock()
	}
	groups := map[uint16]bool{}
	for _, t := range ds.Tags() {
		if g := t.Group(); isOverlayGroup(g) {
			groups[g] = true
		}
	}
	for g := range groups {
		if _, plane := ds.Get(tag.New(g, overlayData)); plane && a.keepsOverlay(ds, g) {
			continue
		}
		for _, t := range ds.Tags() {
			if t.Group() == g {
				ds.Remove(t)
			}
		}
	}
}

// keepsOverlay decides whether an overlay that has Overlay Data stays,
// running the detector when there is one and the caller did not clean it.
func (a *Anonymizer) keepsOverlay(ds *dataset.Dataset, g uint16) bool {
	a.mu.RLock()
	_, custom := a.customActions[tag.New(g, overlayData)]
	a.mu.RUnlock()
	if custom {
		// The caller's own action on the data decides (see overlayGroupDecision).
		return true
	}
	if caller, _ := a.overlays.state(ds, g); caller {
		return true
	}
	if a.overlayDetector == nil {
		return false
	}
	plane, err := readOverlayPlane(ds, g)
	if err != nil {
		return false
	}
	var found []image.Rectangle
	for f := 0; f < plane.frames; f++ {
		found = append(found, a.overlayDetector.DetectText(plane.frameImage(f))...)
	}
	regions := mergedRegions(found)
	// Regions over more of the plane than text covers are not text: the
	// overlay is removed, as without a detector.
	if CheckDetectedShare(regions, plane.columns, plane.rows) != nil {
		return false
	}
	for _, r := range regions {
		plane.clear(r)
	}
	if plane.write(ds, g) != nil || noteAutomaticRedaction(ds) != nil {
		return false
	}
	a.overlays.mark(ds, g, true)
	return true
}

// overlayUnverified reports whether ds keeps an overlay that only the
// detector looked at. The Clean Graphics code is not recorded for it: the
// detector can miss, and no person has looked.
func (a *Anonymizer) overlayUnverified(ds *dataset.Dataset) bool {
	e := a.overlays.entry(ds, false)
	if e == nil {
		return false
	}
	a.overlays.mu.Lock()
	defer a.overlays.mu.Unlock()
	for g := range e.detected {
		if _, ok := ds.Get(tag.New(g, overlayData)); ok {
			return true
		}
	}
	return false
}

// enterGraphics is the walk for the items of sequence t: inside Graphic
// Annotation Sequence under Clean Graphics, the text of a text object is
// cleaned.
func (a *Anonymizer) enterGraphics(t tag.Tag, w *walk) *walk {
	if t != tagGraphicAnnotationSequence || w.graphics {
		return w
	}
	if d := a.decide(t); d.Custom || d.Column != ColumnCleanGraphics {
		return w
	}
	inner := *w
	inner.graphics = true
	return &inner
}

// cleanGraphicsElement carries out what Clean Graphics does to an element the
// generic C does not, and reports whether it dealt with the element.
// Unformatted Text Value, which the Basic Profile replaces, is cleaned inside
// a graphic annotation. Overlay Data is kept for an overlay graphicsOverlays
// kept, and removed otherwise, which is what a call on the one element,
// without the walk before it, does.
func (a *Anonymizer) cleanGraphicsElement(ds *dataset.Dataset, t tag.Tag, w *walk) (bool, error) {
	if !a.opts.CleanGraphics {
		return false, nil
	}
	switch {
	case t == tagUnformattedTextValue && w != nil && w.graphics:
		if d := a.decide(t); d.Custom || d.Column != ColumnBasic {
			return false, nil
		}
		elem, ok := ds.Get(t)
		if !ok {
			return true, nil
		}
		return true, a.cleanText(ds, t, elem, w)
	case isOverlayGroup(t.Group()) && t.Element() == overlayData:
		if d := a.decide(t); d.Custom || d.Column != ColumnCleanGraphics {
			return false, nil
		}
		if caller, detector := a.overlays.state(ds, t.Group()); !caller && !detector {
			ds.Remove(t)
		}
		return true, nil
	}
	return false, nil
}
