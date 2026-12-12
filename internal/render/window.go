package render

import (
	"fmt"
	"math"
	"strings"
)

// CheckWidth refuses a Window Width its VOI LUT Function does not allow:
// below 1 for LINEAR (PS3.3 C.11.2.1.2.1), and 0 or below for LINEAR_EXACT
// and SIGMOID (C.11.2.1.3.2, C.11.2.1.3.1), whose width may be a fraction,
// as the window of a floating point image often is.
func CheckWidth(width float64, function string) error {
	switch strings.ToUpper(function) {
	case "LINEAR_EXACT", "SIGMOID":
		if !(width > 0) {
			return fmt.Errorf("it has to be above 0 for %s", strings.ToUpper(function))
		}
	default:
		if !(width >= 1) {
			return fmt.Errorf("it has to be at least 1")
		}
	}
	return nil
}

// Windowed maps x through a window to 0..255, by PS3.3 C.11.2.1.2.
func Windowed(x, center, width float64, function string) float64 {
	switch function {
	case "SIGMOID":
		return 255 / (1 + math.Exp(-4*(x-center)/width))
	case "LINEAR_EXACT":
		switch {
		case x <= center-width/2:
			return 0
		case x > center+width/2:
			return 255
		}
		return ((x-center)/width + 0.5) * 255
	}
	// LINEAR, with the half-unit offsets that make a width of 1 a threshold.
	switch {
	case x <= center-0.5-(width-1)/2:
		return 0
	case x > center-0.5+(width-1)/2:
		return 255
	}
	return ((x-(center-0.5))/(width-1) + 0.5) * 255
}
