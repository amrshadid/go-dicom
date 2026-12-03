// Copyright 2026 Go DICOM authors. See LICENSE file for details.

package jpegxl

import (
	"bufio"
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// pnm is a decoded PGM, PPM or PAM image, the formats djxl writes.
type pnm struct {
	w, h, ch int
	maxval   int
	samples  []int32 // interleaved
}

// parsePNM reads binary P5, P6 and P7 images.
func parsePNM(data []byte) (*pnm, error) {
	r := bufio.NewReader(bytes.NewReader(data))
	magic, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	magic = strings.TrimSpace(magic)
	p := &pnm{}
	switch magic {
	case "P5", "P6":
		p.ch = 1
		if magic == "P6" {
			p.ch = 3
		}
		var vals []int
		for len(vals) < 3 {
			line, err := r.ReadString('\n')
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(line, "#") {
				continue
			}
			for _, f := range strings.Fields(line) {
				v, err := strconv.Atoi(f)
				if err != nil {
					return nil, err
				}
				vals = append(vals, v)
			}
		}
		p.w, p.h, p.maxval = vals[0], vals[1], vals[2]
	case "P7":
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return nil, err
			}
			f := strings.Fields(line)
			if len(f) == 0 {
				continue
			}
			if f[0] == "ENDHDR" {
				break
			}
			if len(f) < 2 {
				continue
			}
			v, _ := strconv.Atoi(f[1])
			switch f[0] {
			case "WIDTH":
				p.w = v
			case "HEIGHT":
				p.h = v
			case "DEPTH":
				p.ch = v
			case "MAXVAL":
				p.maxval = v
			}
		}
	default:
		return nil, fmt.Errorf("unsupported PNM magic %q", magic)
	}
	n := p.w * p.h * p.ch
	p.samples = make([]int32, n)
	wide := p.maxval > 255
	for i := 0; i < n; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		v := int32(b)
		if wide {
			b2, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			v = v<<8 | int32(b2)
		}
		p.samples[i] = v
	}
	return p, nil
}

// compareExact reports the first sample where img and ref differ.
func compareExact(img *Image, ref *pnm) error {
	if img.Width != ref.w || img.Height != ref.h {
		return fmt.Errorf("size %dx%d, reference %dx%d", img.Width, img.Height, ref.w, ref.h)
	}
	if len(img.Planes) != ref.ch {
		return fmt.Errorf("%d planes, reference %d channels", len(img.Planes), ref.ch)
	}
	for y := 0; y < ref.h; y++ {
		for x := 0; x < ref.w; x++ {
			for c := 0; c < ref.ch; c++ {
				got := img.Planes[c][y*ref.w+x]
				want := ref.samples[(y*ref.w+x)*ref.ch+c]
				if got != want {
					return fmt.Errorf("sample (%d,%d) channel %d: got %d, want %d", x, y, c, got, want)
				}
			}
		}
	}
	return nil
}
