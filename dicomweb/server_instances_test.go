package dicomweb

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/tag"
)

// TestChooseInstances checks the form each request for instances is given
// (PS3.18 8.7.3.5): as stored for * or the stored syntax, Explicit VR Little
// Endian when none is named, transcoded for another lossless syntax, and 406
// for a lossy one, for an instance held lossy coded again, and for a stored
// syntax that is not decoded.
func TestChooseInstances(t *testing.T) {
	const ts = acceptDICOM + "; transfer-syntax="
	cases := []struct {
		name, accept, query, stored string
		lossy                       bool
		want                        InstanceForm
		refused                     bool
	}{
		{"nothing said", "", "", compress.JPEG2000Lossless, false, InstanceForm{Syntax: compress.JPEG2000Lossless}, false},
		{"as stored", ts + "*", "", compress.JPEGBaseline, false, InstanceForm{Syntax: compress.JPEGBaseline}, false},
		{"no syntax named", acceptDICOM, "", compress.RLELossless, false,
			InstanceForm{Syntax: compress.ExplicitVRLittleEndian, Transcode: true}, false},
		{"no syntax named, stored so", acceptDICOM, "", compress.ExplicitVRLittleEndian, false,
			InstanceForm{Syntax: compress.ExplicitVRLittleEndian}, false},
		{"the stored syntax", ts + compress.JPEGBaseline, "", compress.JPEGBaseline, true,
			InstanceForm{Syntax: compress.JPEGBaseline}, false},
		{"a lossless syntax", ts + compress.JPEG2000Lossless, "", compress.ExplicitVRLittleEndian, false,
			InstanceForm{Syntax: compress.JPEG2000Lossless, Transcode: true}, false},
		{"compressed to compressed", ts + compress.RLELossless, "", compress.JPEGLSLossless, false,
			InstanceForm{Syntax: compress.RLELossless, Transcode: true}, false},
		{"native to native", ts + compress.ExplicitVRBigEndian, "", compress.ImplicitVRLittleEndian, false,
			InstanceForm{Syntax: compress.ExplicitVRBigEndian, Transcode: true}, false},
		{"lossy pixels decoded", ts + compress.ExplicitVRLittleEndian, "", compress.JPEGBaseline, true,
			InstanceForm{Syntax: compress.ExplicitVRLittleEndian, Transcode: true}, false},
		{"one file", "application/dicom; transfer-syntax=" + compress.RLELossless, "", compress.ExplicitVRLittleEndian, false,
			InstanceForm{Syntax: compress.RLELossless, Transcode: true, Bare: true}, false},
		{"the accept parameter", "text/html", "?accept=" + url.QueryEscape(ts+compress.RLELossless), compress.ExplicitVRLittleEndian, false,
			InstanceForm{Syntax: compress.RLELossless, Transcode: true}, false},
		{"a lossy syntax", ts + compress.JPEGBaseline, "", compress.ExplicitVRLittleEndian, false, InstanceForm{}, true},
		{"lossy JPEG 2000", ts + compress.JPEG2000Lossy, "", compress.JPEG2000Lossless, false, InstanceForm{}, true},
		{"lossy pixels coded again", ts + compress.JPEG2000Lossless, "", compress.ExplicitVRLittleEndian, true, InstanceForm{}, true},
		{"a lossy stored syntax coded again", ts + compress.RLELossless, "", compress.JPEGBaseline, false, InstanceForm{}, true},
		{"a syntax not coded", ts + "1.2.840.10008.1.2.4.110", "", compress.ExplicitVRLittleEndian, false, InstanceForm{}, true},
		{"a stored syntax not decoded", ts + compress.ExplicitVRLittleEndian, "", "1.2.840.10008.1.2.4.110", false, InstanceForm{}, true},
		{"another media type", "text/html", "", compress.ExplicitVRLittleEndian, false, InstanceForm{}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/studies/1.2.3"+c.query, nil)
			if c.accept != "" {
				r.Header.Set("Accept", c.accept)
			}
			got, err := ChooseInstances(r, c.stored, c.lossy)
			if c.refused {
				var refused *RequestError
				if !errors.As(err, &refused) || refused.Status() != http.StatusNotAcceptable {
					t.Fatalf("%+v, %v; want a 406", got, err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("%+v, %v; want %+v", got, err, c.want)
			}
		})
	}
}

// TestRetrieveTranscodesLosslessly checks an instance held uncompressed asked
// for in compressed and native syntaxes it is not in: each is a Part 10 file
// in that syntax, labeled so, whose pixels decode to the stored ones.
func TestRetrieveTranscodesLosslessly(t *testing.T) {
	stored, err := encodeFile(image(t, "1.2.3.5"))
	if err != nil {
		t.Fatal(err)
	}
	backend := &recorder{}
	backend.hold("1.2.3.5", stored)
	original := image(t, "1.2.3.5")
	want, _ := original.Get(tag.New(0x7FE0, 0x0010))
	wantPixels, _ := want.GetValue().([]byte)

	for _, syntax := range []string{compress.RLELossless, compress.JPEG2000Lossless, compress.JPEGLSLossless,
		compress.ExplicitVRBigEndian, compress.ImplicitVRLittleEndian, compress.DeflatedExplicitVRLittleEnd} {
		t.Run(syntax, func(t *testing.T) {
			response, body := get(t, backend, "/studies/1.2.3.100", "Accept", acceptDICOM+"; transfer-syntax="+syntax)
			if response.StatusCode != http.StatusOK {
				t.Fatalf("status %d: %s", response.StatusCode, body)
			}
			bodies, types := parts(t, response, body)
			if len(bodies) != 1 || types[0] != "application/dicom; transfer-syntax="+syntax {
				t.Fatalf("%d parts, labeled %v", len(bodies), types)
			}
			got, err := Part{Data: bodies[0]}.Dataset()
			if err != nil {
				t.Fatal(err)
			}
			if got.TransferSyntaxUID() != syntax {
				t.Errorf("the file says it is %s", got.TransferSyntaxUID())
			}
			if err := got.DecompressInPlace(); err != nil {
				t.Fatal(err)
			}
			pixels, _ := got.Get(tag.New(0x7FE0, 0x0010))
			if raw, _ := pixels.GetValue().([]byte); !bytes.Equal(raw, wantPixels) {
				t.Error("the pixels decode to something else")
			}
		})
	}

	// 16-bit samples in big endian: the bytes of each are swapped in the
	// file and read back as they were.
	wide := image(t, "1.2.3.6")
	for element, v := range map[uint16]uint16{0x0100: 16, 0x0101: 16, 0x0102: 15} {
		if err := wide.SetValue(tag.New(0x0028, element), []byte{byte(v), byte(v >> 8)}); err != nil {
			t.Fatal(err)
		}
	}
	samples := make([]byte, 16*16*2)
	for i := range samples {
		samples[i] = byte(i * 7)
	}
	pixelData, _ := wide.Get(tag.New(0x7FE0, 0x0010))
	pixelData.SetVR("OW")
	if err := wide.SetValue(tag.New(0x7FE0, 0x0010), samples); err != nil {
		t.Fatal(err)
	}
	file, err := encodeFile(wide)
	if err != nil {
		t.Fatal(err)
	}
	backend = &recorder{}
	backend.hold("1.2.3.6", file)
	response, body := get(t, backend, "/studies/1.2.3.100", "Accept", acceptDICOM+"; transfer-syntax="+compress.ExplicitVRBigEndian)
	bodies, _ := parts(t, response, body)
	if len(bodies) != 1 {
		t.Fatalf("big endian: status %d: %s", response.StatusCode, body)
	}
	if bytes.Contains(bodies[0], samples[:64]) {
		t.Error("the big endian file holds the samples little endian")
	}
	got, err := Part{Data: bodies[0]}.Dataset()
	if err != nil {
		t.Fatal(err)
	}
	read, _ := got.Get(tag.New(0x7FE0, 0x0010))
	if raw, _ := read.GetValue().([]byte); !bytes.Equal(raw, samples) {
		t.Error("16-bit samples in big endian read back as something else")
	}

	// One instance, asked for as a lossy syntax: 406, saying why.
	backend = &recorder{}
	backend.hold("1.2.3.5", stored)
	response, body = get(t, backend, "/studies/1.2.3.100/series/1.2.3.9/instances/1.2.3.5",
		"Accept", acceptDICOM+"; transfer-syntax="+compress.JPEGBaseline)
	if response.StatusCode != http.StatusNotAcceptable || !strings.Contains(body, "SOP Instance UID") {
		t.Errorf("a lossy syntax: status %d: %s", response.StatusCode, body)
	}
}
