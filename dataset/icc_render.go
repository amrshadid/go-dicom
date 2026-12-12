package dataset

import (
	"errors"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/internal/icc"
	"github.com/amrshadid/go-dicom/tag"
)

// RenderColorSpace is a color space RenderFrame can convert a picture into
// (RenderOptions.ColorSpace). The names are the values of the iccprofile
// parameter of DICOMweb's rendered resources (PS3.18 8.3.5.1.5).
type RenderColorSpace string

// The color spaces a picture can be converted into: matrix and tone curve
// display profiles built in, their primaries adapted to the D50 of the ICC
// profile connection space by the Bradford transform, as the ICC's own
// profiles of them are made.
const (
	// RenderSRGB is sRGB (IEC 61966-2-1).
	RenderSRGB RenderColorSpace = "srgb"
	// RenderAdobeRGB is Adobe RGB (1998): its primaries, D65 and a gamma of
	// 563/256.
	RenderAdobeRGB RenderColorSpace = "adobergb"
	// RenderROMMRGB is ROMM RGB (ISO 22028-2, also ProPhoto RGB): its
	// primaries, D50 and a gamma of 1.8.
	RenderROMMRGB RenderColorSpace = "rommrgb"
	// RenderDisplayP3 is Display P3: the DCI-P3 primaries, D65 and the sRGB
	// tone curve.
	RenderDisplayP3 RenderColorSpace = "displayp3"
)

// ICCProfile returns the ICC profile of the color space, a version 2
// display profile, for a picture converted into it to carry: an RGB
// profile, or with gray a gray profile of the same tone curve, the one a
// grayscale picture carries, since PNG requires the profile's color space
// to be the picture's. It is an error for a name that is not one of the
// four.
func (c RenderColorSpace) ICCProfile(gray bool) ([]byte, error) {
	b := icc.Builtin(icc.Space(c), gray)
	if b == nil {
		return nil, fmt.Errorf("color space %q; it is srgb, adobergb, rommrgb or displayp3", string(c))
	}
	return append([]byte(nil), b...), nil
}

// ErrUnsupportedICCProfile is an ICC profile that is well formed and of a
// kind RenderFrame does not apply: one whose color space is neither RGB
// nor gray (which does not describe an image's pixels), of a class other than input, display, output or
// color space, or of a version other than 2 or 4. An *ICCProfileError is
// it to errors.Is when that is why the profile was not applied.
var ErrUnsupportedICCProfile = errors.New("the ICC profile is of a kind not applied here")

// ICCProfileError is an image's ICC profile that RenderFrame could not
// convert a picture through, given RenderOptions.ColorSpace: one that is
// malformed, or, when Unsupported, of a kind not applied here.
type ICCProfileError struct {
	// Unsupported says the profile is well formed and of a kind not
	// applied here (ErrUnsupportedICCProfile); otherwise it is malformed.
	Unsupported bool
	// Reason says what is wrong with it.
	Reason string
}

func (e *ICCProfileError) Error() string {
	return "render: the ICC profile cannot be applied: " + e.Reason
}

// Is reports whether target is ErrUnsupportedICCProfile and the profile is
// of a kind not applied here.
func (e *ICCProfileError) Is(target error) bool {
	return e.Unsupported && target == ErrUnsupportedICCProfile
}

var tagColorSpace = tag.New(0x0028, 0x2002)

// colorTransform makes the conversion RenderOptions.ColorSpace asks for,
// for a grayscale picture or a color one. It returns nil when there is
// none to make: no color space asked for, or a source that is already it.
//
// The source is the options' ICCProfile, or else the data set's own
// (ICCProfile). An image without one is taken to be in the well-known
// space its Color Space (0028,2002) names (PS3.3 C.11.15.1.2), and without
// that, to be sRGB, the color space PS3.18 8.3.5.1.5 leaves to the server
// and the one a picture without a profile is shown in.
//
// RenderOptions.ICCAbstract goes between the source and the color space,
// and RenderOptions.ICCDeviceLink after them, or alone when no color space
// is asked for.
func (r *renderer) colorTransform(gray bool) (*icc.Transform, error) {
	t, err := r.spaceTransform(gray)
	if err != nil || r.opts.ICCDeviceLink == nil {
		return t, err
	}
	link, err := icc.ParseLink(r.opts.ICCDeviceLink)
	if err == nil {
		if t, err = icc.Followed(t, link, gray); err == nil {
			return t, nil
		}
	}
	return nil, profileError("the device link: ", err)
}

// profileError is the *ICCProfileError of an error of the icc package.
func profileError(prefix string, err error) *ICCProfileError {
	return &ICCProfileError{
		Unsupported: errors.Is(err, icc.ErrUnsupported),
		Reason:      prefix + strings.TrimPrefix(strings.TrimPrefix(err.Error(), icc.ErrUnsupported.Error()+": "), "icc: "),
	}
}

// spaceTransform is the conversion into RenderOptions.ColorSpace, through
// RenderOptions.ICCAbstract when it is set.
func (r *renderer) spaceTransform(gray bool) (*icc.Transform, error) {
	want := r.opts.ColorSpace
	var abstract *icc.Link
	if r.opts.ICCAbstract != nil {
		if want == "" {
			return nil, errors.New("render: an abstract profile is applied between the image's profile and a color space; " +
				"RenderOptions.ColorSpace names none")
		}
		var err error
		if abstract, err = icc.ParseLink(r.opts.ICCAbstract); err == nil && !abstract.Abstract {
			err = fmt.Errorf("%w: a device link given as RenderOptions.ICCAbstract", icc.ErrUnsupported)
		}
		if err != nil {
			return nil, profileError("the abstract profile: ", err)
		}
	}
	if want == "" {
		return nil, nil
	}
	if icc.Builtin(icc.Space(want), false) == nil {
		return nil, fmt.Errorf("render: color space %q; it is srgb, adobergb, rommrgb or displayp3", string(want))
	}
	raw := r.opts.ICCProfile
	if raw == nil {
		var err error
		if raw, err = r.ds.ICCProfile(); err != nil {
			return nil, &ICCProfileError{Reason: err.Error()}
		}
	}
	if raw == nil {
		source := RenderSRGB
		if elem, ok := r.ds.Get(tagColorSpace); ok {
			name, _ := extractStringValue(elem)
			switch named := RenderColorSpace(strings.ToLower(strings.TrimSpace(name))); named {
			case RenderSRGB, RenderAdobeRGB, RenderROMMRGB, RenderDisplayP3:
				source = named
			}
		}
		if source == want && abstract == nil {
			return nil, nil
		}
		raw = icc.Builtin(icc.Space(source), false)
	}
	profile, err := icc.Parse(raw)
	if err == nil {
		var t *icc.Transform
		if t, err = icc.NewTransformThrough(profile, abstract, icc.Space(want), gray); err == nil {
			if t.Identity() {
				return nil, nil
			}
			return t, nil
		}
	}
	return nil, profileError("", err)
}

// managed wraps a painter so that each pixel it draws is converted by t.
func managed(p painter, t *icc.Transform) painter {
	if t == nil {
		return p
	}
	draw := p.pixel
	if p.gray {
		p.pixel = func(i int, out []byte) {
			draw(i, out)
			out[0] = t.Gray(out[0])
		}
		return p
	}
	p.pixel = func(i int, out []byte) {
		draw(i, out)
		t.RGB(out[:3])
	}
	return p
}
