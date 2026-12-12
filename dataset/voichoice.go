package dataset

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagWindowExplanation = tag.New(0x0028, 0x1055) // Window Center & Width Explanation
	tagLUTExplanation    = tag.New(0x0028, 0x3003)
)

// VOIKind says which of the two forms of a VOI LUT (PS3.3 C.11.2) a
// VOIChoice is.
type VOIKind int

const (
	// VOIWindow is a Window Center and Window Width pair, applied by the VOI
	// LUT Function (PS3.3 C.11.2.1.2, C.11.2.1.3).
	VOIWindow VOIKind = iota + 1
	// VOITable is an item of the VOI LUT Sequence (0028,3010).
	VOITable
)

// String names the kind.
func (k VOIKind) String() string {
	switch k {
	case VOIWindow:
		return "window"
	case VOITable:
		return "table"
	}
	return fmt.Sprintf("VOIKind(%d)", int(k))
}

// VOIChoice is one of the VOI transformations an image offers. PS3.3
// C.11.2.1.1 and C.11.2.1.2 let an image hold several windows and several
// tables, as "multiple alternative views", and leave the choice to the user;
// VOIChoices lists them and RenderOptions.VOI renders with one.
type VOIChoice struct {
	Kind VOIKind
	// Index is the value index within Window Center and Window Width for a
	// window, and the item index within the VOI LUT Sequence for a table,
	// both counted from 0.
	Index int
	// Window is the window's values and VOI LUT Function, for a window; nil
	// for a table. Rendering by a choice reads the window again from each
	// frame by Index, so an enhanced image's frames keep their own; pass
	// RenderOptions.Window to render with values of one's own.
	Window *Window
	// Explanation is the value of Window Center & Width Explanation
	// (0028,1055) at Index for a window, and the item's LUT Explanation
	// (0028,3003) for a table: "" when there is none.
	Explanation string
}

// VOICountError is an image whose Window Center (0028,1050) and Window Width
// (0028,1051) hold different numbers of values. PS3.3 C.11.2.1.2 has them
// "considered as pairs" and requires the same number of each, so which width
// goes with which center is not known.
type VOICountError struct {
	Centers, Widths int
}

func (e *VOICountError) Error() string {
	return fmt.Sprintf("Window Center holds %d values and Window Width %d; PS3.3 C.11.2.1.2 requires the same number of each",
		e.Centers, e.Widths)
}

// VOIChoices lists the VOI transformations frame frame, counted from 0,
// offers: every item of the VOI LUT Sequence, then every Window Center and
// Width pair, in the order the data set holds them. An enhanced multi-frame
// image is read in the frame's functional group, then the shared one, then
// the data set itself, the nearest holding any of them winning, as
// RenderFrame reads them. The first choice is the one RenderFrame applies
// when it is given none (unless RenderOptions.PreferWindow is set). An image
// with neither gives an empty list and no error.
//
// A window whose values are not numbers, or whose width its VOI LUT Function
// does not allow (below 1 for LINEAR, PS3.3 C.11.2.1.2.1; 0 or below for
// LINEAR_EXACT and SIGMOID, C.11.2.1.3), cannot be rendered and is left out: every listed window has a Window. Index stays the
// window's place in the data set, so the windows listed can skip an index.
// When window 0 is the one left out of an image with no table, RenderFrame
// applies no window by default and the first choice is not what it renders. A
// Window Center and Width of different counts are a *VOICountError.
func (ds *Dataset) VOIChoices(frame int) ([]VOIChoice, error) {
	src := frameHolder(ds, frame, tagFrameVOILUT, tagWindowWidth, tagVOILUTSequence)
	if src == nil {
		return []VOIChoice{}, nil
	}
	out := []VOIChoice{}
	for i, item := range src.Items(tagVOILUTSequence) {
		out = append(out, VOIChoice{Kind: VOITable, Index: i, Explanation: item.TextOrEmpty(tagLUTExplanation)})
	}
	windows, err := windowsOf(src)
	if err != nil {
		return nil, err
	}
	explanations := src.Values(tagWindowExplanation)
	for i, w := range windows {
		if w == nil {
			continue
		}
		c := VOIChoice{Kind: VOIWindow, Index: i, Window: w}
		if i < len(explanations) {
			c.Explanation = explanations[i]
		}
		out = append(out, c)
	}
	return out, nil
}

// WindowingParameters is the first window frame 0 of the data set gives, its
// values as written, with its VOI LUT Function: the window VOIChoices lists
// first. The second result is false when the data set gives no usable window:
// none, values that are not numbers, or a width its VOI LUT Function does not
// allow (PS3.3 C.11.2.1.2.1, C.11.2.1.3).
//
// GetWindowingParameters gives the same window rounded to whole numbers and
// read from the data set itself only, and Center 40, Width 400 where this
// says false.
func (ds *Dataset) WindowingParameters() (Window, bool) {
	src := frameHolder(ds, 0, tagFrameVOILUT, tagWindowWidth, tagVOILUTSequence)
	if src == nil {
		return Window{}, false
	}
	w := windowAt(src, 0)
	if w == nil {
		return Window{}, false
	}
	return *w, true
}

// windowsOf reads every Window Center and Width pair of src, nil where a pair
// is not usable, so that the slice's indexes are the data set's (VOIChoices
// leaves the nil ones out). Different counts are a *VOICountError.
func windowsOf(src *Dataset) ([]*Window, error) {
	centers, widths := src.Values(tagWindowCenter), src.Values(tagWindowWidth)
	if len(centers) == 0 && len(widths) == 0 {
		return nil, nil
	}
	if len(centers) != len(widths) {
		return nil, &VOICountError{Centers: len(centers), Widths: len(widths)}
	}
	out := make([]*Window, len(centers))
	for i := range centers {
		out[i] = windowAt(src, i)
	}
	return out, nil
}

// windowAt is window i of src with its VOI LUT Function, nil when src has no
// usable window there. Only value i of each is read, so a later value that is
// not a number, or a count that differs, does not hide the first window.
func windowAt(src *Dataset, i int) *Window {
	w, function, err := imageWindow(src, i)
	if w == nil || err != nil {
		return nil
	}
	w.Function = function
	return w
}

// decimalNumber reads one decimal string (DS) value.
func decimalNumber(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimRight(s, "\x00")), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// voiFunction is src's VOI LUT Function (0028,1056) in upper case, LINEAR when
// it has none.
func voiFunction(src *Dataset) string {
	if v := strings.ToUpper(src.TextOrEmpty(tagVOILUTFunction)); v != "" {
		return v
	}
	return "LINEAR"
}
