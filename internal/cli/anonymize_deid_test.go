package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
)

// extra is an attribute a test adds to the CT instance writePatientInstance
// would write.
type extra struct {
	t     tag.Tag
	vr    dataelem.VR
	value any
}

// writeDeidInstance writes the CT instance of writePatientInstance with more
// attributes, read back from the file by each test.
func writeDeidInstance(t *testing.T, path, instanceUID string, more ...extra) {
	t.Helper()
	ds := dataset.NewDataset()
	for _, e := range append([]extra{
		{tagSOPClassUID, dataelem.UI, "1.2.840.10008.5.1.4.1.1.2"},
		{tagSOPInstanceUID, dataelem.UI, instanceUID},
		{tagPatientName, dataelem.PN, "Doe^John"},
		{tag.New(0x0010, 0x0020), dataelem.LO, "MRN12345"},
		{tagStudyUID, dataelem.UI, testStudyUID},
		{tag.New(0x0020, 0x000E), dataelem.UI, testSeriesUID},
	}, more...) {
		if err := ds.Add(dataelem.NewDataElement(e.t, e.vr, e.value)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeDICOMFile(path, "1.2.840.10008.5.1.4.1.1.2", instanceUID, ds); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// runAnonymizeWarning runs the command and returns what it warned.
func runAnonymizeWarning(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var warned bytes.Buffer
	ac := &AnonymizeCommand{stderr: &warned}
	err := ac.Execute(args)
	return warned.String(), err
}

var (
	tagStudyDescription = tag.New(0x0008, 0x1030)
	tagStationAETitle   = tag.New(0x0008, 0x0055)
)

// TestAnonymizeCleanText: -clean-text replace writes CLEANED over a
// descriptor, as it always did; scrub keeps the text and takes out what the
// file itself names, and says on the standard error what it does not.
func TestAnonymizeCleanText(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.1",
		extra{tagStudyDescription, dataelem.LO, "Knee of Doe John, MRN12345, seen by Smith"})

	for _, c := range []struct {
		name     string
		args     []string
		check    func(t *testing.T, got string)
		wantWarn bool
	}{
		{"default", []string{"-profile", "clean-descriptors"}, func(t *testing.T, got string) {
			if got != "CLEANED" {
				t.Errorf("Study Description %q, want CLEANED", got)
			}
		}, false},
		{"replace", []string{"-profile", "clean-descriptors", "-clean-text", "replace"}, func(t *testing.T, got string) {
			if got != "CLEANED" {
				t.Errorf("Study Description %q, want CLEANED", got)
			}
		}, false},
		{"scrub", []string{"-profile", "clean-descriptors", "-clean-text", "scrub"}, func(t *testing.T, got string) {
			if !strings.Contains(got, "Knee") || !strings.Contains(got, "seen by") {
				t.Errorf("Study Description %q lost its clinical words", got)
			}
			if !strings.Contains(got, "Smith") {
				t.Errorf("Study Description %q: a name the file does not give elsewhere was removed", got)
			}
			for _, gone := range []string{"Doe", "John", "MRN12345"} {
				if strings.Contains(got, gone) {
					t.Errorf("Study Description %q still holds %q", got, gone)
				}
			}
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := filepath.Join(dir, c.name+".dcm")
			warned, err := runAnonymizeWarning(t, append(c.args, in, out)...)
			if err != nil {
				t.Fatal(err)
			}
			_, ds := readAnonymized(t, out)
			c.check(t, text(ds, tagStudyDescription))
			if got := strings.Contains(warned, "-clean-text scrub"); got != c.wantWarn {
				t.Errorf("warning on the standard error: %v, want %v (%q)", got, c.wantWarn, warned)
			}
			if c.wantWarn && !strings.Contains(warned, "text about anyone else") {
				t.Errorf("the warning does not say what scrub keeps: %q", warned)
			}
		})
	}

	_, err := runAnonymizeWarning(t, "-clean-text", "wipe", in, filepath.Join(dir, "x.dcm"))
	if err == nil || !strings.Contains(err.Error(), "-clean-text") {
		t.Errorf("-clean-text wipe: %v, want a refusal naming -clean-text", err)
	}
}

// TestAnonymizeKeyFileKeysAETitles: with retain-device-identity, -key-file is
// the key of the AE title pseudonyms, the library's own, and without a key the
// title is the dummy. The key was refused when nothing else used it.
func TestAnonymizeKeyFileKeysAETitles(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.2",
		extra{tagStationAETitle, dataelem.AE, "ST-MARYS-CT1"})
	key, other := filepath.Join(dir, "key"), filepath.Join(dir, "other")
	writeKey(t, key, uidKey, true)
	writeKey(t, other, []byte("another key for the tests, also long"), false)

	title := func(out string, args ...string) string {
		t.Helper()
		if err := runAnonymize(append(args, in, out)...); err != nil {
			t.Fatal(err)
		}
		_, ds := readAnonymized(t, out)
		return text(ds, tagStationAETitle)
	}
	keyed := title(filepath.Join(dir, "a.dcm"), "-profile", "retain-device-identity", "-key-file", key)
	again := title(filepath.Join(dir, "b.dcm"), "-profile", "retain-device-identity", "-key-file", key)
	another := title(filepath.Join(dir, "c.dcm"), "-profile", "retain-device-identity", "-key-file", other)
	none := title(filepath.Join(dir, "d.dcm"), "-profile", "retain-device-identity")

	if want := anonymize.Pseudonym(uidKey, "go-dicom/pseudonym/ae", "ST-MARYS-CT1"); keyed != want {
		t.Errorf("AE title %q, want the keyed pseudonym %q", keyed, want)
	}
	if again != keyed || another == keyed || another == "" {
		t.Errorf("one key gave %q and %q, another key %q", keyed, again, another)
	}
	if none != "DEIDENTIFIED" {
		t.Errorf("without a key the AE title is %q, want DEIDENTIFIED", none)
	}

	// A key nothing uses is still refused, and the message lists every use.
	err := runAnonymize("-key-file", key, in, filepath.Join(dir, "e.dcm"))
	if err == nil {
		t.Fatal("a key nothing uses was accepted")
	}
	for _, use := range []string{"-uids keyed", "-pseudonymize", "date shift", "retain-device-identity"} {
		if !strings.Contains(err.Error(), use) {
			t.Errorf("the refusal %q does not name %q", err, use)
		}
	}
	// A fixed date shift uses no key, but retain-device-identity does.
	if err := runAnonymize("-profile", "retain-dates-modified,retain-device-identity", "-date-shift-fixed", "-30",
		"-key-file", key, in, filepath.Join(dir, "f.dcm")); err != nil {
		t.Errorf("-date-shift-fixed with a key retain-device-identity uses: %v", err)
	}
}

// TestAnonymizeChoices: -choices iod resolves the choice codes for the SOP
// class, so at least one attribute of a CT instance is explained, and written,
// differently from the default; -choices keep is the default.
func TestAnonymizeChoices(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.3",
		extra{tag.New(0x0008, 0x0022), dataelem.DA, "20200101"},
		extra{tag.New(0x0010, 0x2203), dataelem.CS, "NEUTERED"})

	explain := func(choices string) map[string]string {
		t.Helper()
		out, err := captured(t, func() error { return runAnonymize("-explain", "-choices", choices, in) })
		if err != nil {
			t.Fatal(err)
		}
		lines := map[string]string{}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(l, "\t")
			if len(f) != 5 {
				t.Fatalf("an -explain line has %d fields: %q", len(f), l)
			}
			lines[f[0]] = f[2] + "/" + f[4]
		}
		return lines
	}
	keep, iod := explain("keep"), explain("iod")
	var differ string
	for tg, k := range keep {
		if iod[tg] != k {
			differ = tg
		}
	}
	if differ == "" {
		t.Fatalf("-choices iod explained every attribute as keep does: %v", keep)
	}

	// The file is written as the explanation says.
	for _, choices := range []string{"keep", "iod"} {
		out := filepath.Join(dir, choices+".dcm")
		if err := runAnonymize("-choices", choices, in, out); err != nil {
			t.Fatal(err)
		}
		_, ds := readAnonymized(t, out)
		var g, e uint16
		if _, err := fmt.Sscanf(differ, "(%04X,%04X)", &g, &e); err != nil {
			t.Fatal(err)
		}
		_, present := ds.Get(tag.New(g, e))
		want := map[string]string{"keep": keep[differ], "iod": iod[differ]}[choices]
		if gone := strings.HasSuffix(want, "/remove"); present == gone {
			t.Errorf("-choices %s: %s present %v, explained as %s", choices, differ, present, want)
		}
	}

	err := runAnonymize("-choices", "all", in, filepath.Join(dir, "x.dcm"))
	if err == nil || !strings.Contains(err.Error(), "-choices") {
		t.Errorf("-choices all: %v, want a refusal naming -choices", err)
	}
}

// TestAnonymizeExplain: one line per attribute, tab separated, with the code,
// the column and the action Table E.1-1 gives, under the options chosen, and
// nothing written.
func TestAnonymizeExplain(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "study", "in.dcm")
	writeDeidInstance(t, in, "1.2.826.0.1.3680043.10.511.16.4",
		extra{tagStudyDescription, dataelem.LO, "Knee"})

	run := func(args ...string) map[string][]string {
		t.Helper()
		out, err := captured(t, func() error { return runAnonymize(args...) })
		if err != nil {
			t.Fatal(err)
		}
		lines := map[string][]string{}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			f := strings.Split(l, "\t")
			if len(f) != 5 {
				t.Fatalf("an -explain line has %d fields: %q", len(f), l)
			}
			lines[f[0]] = f
		}
		return lines
	}
	basic := run("-explain", in)
	if got := basic["(0010,0010)"]; got == nil || got[1] != "PatientName" || got[2] != "Z" || got[4] != "empty" {
		t.Errorf("Patient's Name: %q", got)
	}
	if got := basic["(0008,1030)"]; got == nil || got[2] != "X" || got[4] != "remove" {
		t.Errorf("Study Description under Basic: %q", got)
	}
	if got := basic["(0020,000D)"]; got == nil || got[2] != "U" || got[4] != "uid" {
		t.Errorf("Study Instance UID: %q", got)
	}
	if got := basic["(0008,0016)"]; got == nil || got[2] != "-" || got[4] != "keep" {
		t.Errorf("SOP Class UID: %q", got)
	}

	// Another option moves the line and names its column. A directory is
	// read at its first DICOM file, and a date shift needs no key to explain.
	clean := run("-explain", "-profile", "clean-descriptors,retain-dates-modified", filepath.Dir(in))
	got := clean["(0008,1030)"]
	if got == nil || got[2] != "C" || got[4] != "clean" || got[3] == basic["(0008,1030)"][3] {
		t.Errorf("Study Description under Clean Descriptors: %q (Basic %q)", got, basic["(0008,1030)"])
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("-explain wrote something: %v %v", entries, err)
	}
	if err := runAnonymize("-explain", in, filepath.Join(dir, "out.dcm")); err == nil {
		t.Error("-explain with an output was accepted")
	}
}

// overlayInstance is a CT with overlay group 6000, a 16 by 8 plane of set bits.
func overlayInstance(t *testing.T, path, uid string) {
	t.Helper()
	u16 := func(v ...uint16) []byte {
		var b []byte
		for _, x := range v {
			b = append(b, byte(x), byte(x>>8))
		}
		return b
	}
	writeDeidInstance(t, path, uid,
		extra{tag.New(0x6000, 0x0010), dataelem.US, u16(8)},
		extra{tag.New(0x6000, 0x0011), dataelem.US, u16(16)},
		extra{tag.New(0x6000, 0x0040), dataelem.CS, []byte("G ")},
		extra{tag.New(0x6000, 0x0050), dataelem.SS, u16(1, 1)},
		extra{tag.New(0x6000, 0x0100), dataelem.US, u16(1)},
		extra{tag.New(0x6000, 0x0102), dataelem.US, u16(0)},
		extra{tag.New(0x6000, 0x3000), dataelem.OW, bytes.Repeat([]byte{0xFF}, 16)})
}

// TestAnonymizeOverlayRedact: a rectangle is filled with zero bits in the
// overlay of its group, and the overlay is kept, which Clean Graphics does
// only for an overlay someone cleaned; without the flag it is removed.
func TestAnonymizeOverlayRedact(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	overlayInstance(t, in, "1.2.826.0.1.3680043.10.511.16.5")
	overlayData := tag.New(0x6000, 0x3000)

	plain := filepath.Join(dir, "plain.dcm")
	if err := runAnonymize("-profile", "clean-graphics", in, plain); err != nil {
		t.Fatal(err)
	}
	if _, ds := readAnonymized(t, plain); ds.Contains(overlayData) {
		t.Error("an overlay nobody cleaned was kept")
	}

	// The whole 16 by 8 plane, in two rectangles.
	out := filepath.Join(dir, "out.dcm")
	if err := runAnonymize("-profile", "clean-graphics",
		"-overlay-redact", "6000:0,0,8,8", "-overlay-redact", "0x6000:8,0,8,8", in, out); err != nil {
		t.Fatal(err)
	}
	_, ds := readAnonymized(t, out)
	elem, ok := ds.Get(overlayData)
	if !ok {
		t.Fatal("the cleaned overlay was removed")
	}
	raw, _ := elem.Bytes()
	if len(raw) != 16 || !bytes.Equal(raw, make([]byte, 16)) {
		t.Errorf("Overlay Data after the redaction: % x, want zero bits", raw)
	}

	// Part of the plane: only those bits are cleared.
	part := filepath.Join(dir, "part.dcm")
	if err := runAnonymize("-profile", "clean-graphics", "-overlay-redact", "6000:0,0,16,4", in, part); err != nil {
		t.Fatal(err)
	}
	_, ds = readAnonymized(t, part)
	elem, ok = ds.Get(overlayData)
	if !ok {
		t.Fatal("the overlay was removed")
	}
	raw, _ = elem.Bytes()
	if want := append(make([]byte, 8), bytes.Repeat([]byte{0xFF}, 8)...); !bytes.Equal(raw, want) {
		t.Errorf("Overlay Data after a half redaction: % x, want % x", raw, want)
	}

	// auto: the detector looks at the overlay, finds no text in a full
	// plane's worth of nothing it can tell from a block, and says what it is.
	warned, err := runAnonymizeWarning(t, "-profile", "clean-graphics", "-overlay-redact", "auto", in, filepath.Join(dir, "auto.dcm"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(warned, "can miss") {
		t.Errorf("-overlay-redact auto did not say it can miss: %q", warned)
	}
}

func TestAnonymizeOverlayRedactRefusals(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	overlayInstance(t, in, "1.2.826.0.1.3680043.10.511.16.6")
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"region without clean-graphics", []string{"-overlay-redact", "6000:0,0,8,8"}, "clean-graphics"},
		{"auto without clean-graphics", []string{"-overlay-redact", "auto"}, "clean-graphics"},
		{"no group", []string{"-profile", "clean-graphics", "-overlay-redact", "0,0,8,8"}, "group:x,y,width,height"},
		{"odd group", []string{"-profile", "clean-graphics", "-overlay-redact", "6001:0,0,8,8"}, "6000 to 601E"},
		{"not an overlay group", []string{"-profile", "clean-graphics", "-overlay-redact", "0010:0,0,8,8"}, "6000 to 601E"},
		{"empty rectangle", []string{"-profile", "clean-graphics", "-overlay-redact", "6000:0,0,0,8"}, "above zero"},
	} {
		out := filepath.Join(dir, "refused.dcm")
		err := runAnonymize(append(c.args, in, out)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Errorf("%s: an output was written", c.name)
		}
	}
}
