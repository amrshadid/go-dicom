package icc

// Device link and abstract profiles (ICC.1:2022 8.8 and 8.9) do not
// describe a picture's colors: a device link takes one device's values
// straight to another's, and an abstract profile takes PCS colors to other
// PCS colors, an edit made between a source profile and a destination.
// Each holds its transform in one table, AToB0Tag.

// Link is a device link or an abstract profile.
type Link struct {
	// Abstract is an abstract profile (class abst); otherwise it is a
	// device link (class link).
	Abstract bool
	// Gray is a device link of gray to gray; otherwise RGB to RGB.
	Gray bool
	pipe *lutPipe
	// in and out are how an abstract profile's table holds the PCS it
	// takes and the PCS it gives.
	in, out pcsEncoding
}

// ParseLink reads a device link profile of RGB to RGB or gray to gray, or
// an abstract profile of XYZ or CIELAB to XYZ or CIELAB, version 2 or 4,
// whose AToB0Tag is a lut8Type, lut16Type or lutAtoBType.
func ParseLink(data []byte) (*Link, error) {
	data, err := checkHeader(data)
	if err != nil {
		return nil, err
	}
	class, space, pcs := string(data[12:16]), string(data[16:20]), string(data[20:24])
	l := &Link{}
	channels := 3
	switch class {
	case "link":
		// The PCS field of a device link names the output's color space
		// (ICC.1 7.2.7).
		switch {
		case space == "RGB " && pcs == "RGB ":
		case space == "GRAY" && pcs == "GRAY":
			l.Gray, channels = true, 1
		default:
			return nil, unsupported("a device link of %q to %q; RGB to RGB and GRAY to GRAY are applied", space, pcs)
		}
	case "abst":
		l.Abstract = true
		for _, s := range []string{space, pcs} {
			if s != "XYZ " && s != "Lab " {
				return nil, unsupported("an abstract profile of %q to %q; its spaces are XYZ or Lab", space, pcs)
			}
		}
	default:
		return nil, unsupported("profile class %q; ParseLink reads device link (link) and abstract (abst) profiles", class)
	}
	tags, err := readTagTable(data)
	if err != nil {
		return nil, err
	}
	v, ok := tags["A2B0"]
	if !ok {
		return nil, malformed("a %s profile without an AToB0Tag", class)
	}
	if l.pipe, err = readLUT(v, "A2B0", channels, channels, l.Abstract && space == "XYZ "); err != nil {
		return nil, err
	}
	if l.Abstract {
		l.in, l.out = encodingOf(v, space == "Lab "), encodingOf(v, pcs == "Lab ")
		if l.in.lab {
			l.multilinear()
		}
	}
	return l, nil
}

// multilinear makes a table of CIELAB inputs interpolated multilinearly,
// as a PCS to device table of CIELAB is (readTables).
func (l *Link) multilinear() {
	for _, s := range l.pipe.steps {
		if c, ok := s.(*clutStep); ok {
			c.multilinear = true
		}
	}
}

// XYZ takes PCS XYZ under D50 through an abstract profile.
func (l *Link) XYZ(xyz [3]float64) [3]float64 {
	return l.out.toXYZ(l.pipe.eval(l.in.fromXYZ(xyz)))
}

// Device takes device values, from 0 to 1 (gray in the first), through a
// device link.
func (l *Link) Device(v [3]float64) [3]float64 { return l.pipe.eval(v) }
