package anonymize_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

var (
	failedSOPInstanceUIDList = tag.New(0x0008, 0x0058)
	sopInstanceUID           = tag.New(0x0008, 0x0018)
	studyInstanceUID         = tag.New(0x0020, 0x000D)
	seriesInstanceUID        = tag.New(0x0020, 0x000E)
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

// keyedUIDPattern is what PS3.5 B.2 allows a UUID-derived UID to be: 2.25
// and the UUID's 128-bit integer in decimal, at most 39 digits.
var keyedUIDPattern = regexp.MustCompile(`^2\.25\.[0-9]{1,39}$`)

func mustKeyed(t *testing.T, key []byte) anonymize.UIDMapper {
	t.Helper()
	m, err := anonymize.NewKeyedUIDs(key)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func mustNewConfig(t *testing.T, cfg anonymize.Config) *anonymize.Anonymizer {
	t.Helper()
	a, err := anonymize.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// TestMultiValuedUIDMapsEachValue: a UID attribute of several values was
// mapped as one string, so Failed SOP Instance UID List "1.2.3\1.2.4" became
// one UID: its VM went from 2 to 1, and neither value matched the UID the
// instance it names was given. PS3.15 E.1.1 asks for U to be consistent
// within the set of instances, which holds only if each value is mapped on
// its own.
func TestMultiValuedUIDMapsEachValue(t *testing.T) {
	for name, cfg := range map[string]anonymize.Config{
		"random": {},
		"keyed":  {UIDs: mustKeyed(t, testKey)},
	} {
		t.Run(name, func(t *testing.T) {
			a := mustNewConfig(t, cfg)
			ds := dataset.NewDataset()
			if err := ds.Add(dataelem.NewDataElement(failedSOPInstanceUIDList, dataelem.UI, []byte(`1.2.3\1.2.4`))); err != nil {
				t.Fatal(err)
			}
			if err := a.Anonymize(ds); err != nil {
				t.Fatal(err)
			}
			got := ds.Values(failedSOPInstanceUIDList)
			want := []string{a.RemapUID("1.2.3"), a.RemapUID("1.2.4")}
			if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
				t.Errorf("1.2.3\\1.2.4 became %q, want the two single mappings %q", got, want)
			}
			if want[0] == want[1] || want[0] == "" {
				t.Errorf("the two values were mapped to %q", want)
			}
			if joined := a.RemapUID(`1.2.3\1.2.4`); joined != want[0]+`\`+want[1] {
				t.Errorf("RemapUID of the list gave %q, want %q", joined, want[0]+`\`+want[1])
			}
		})
	}
}

// TestMultiValuedUIDKeepsEmptyValues: an empty value inside a list is not a
// UID and stays empty, so the values keep their positions.
func TestMultiValuedUIDKeepsEmptyValues(t *testing.T) {
	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
	ds := dataset.NewDataset()
	if err := ds.Add(dataelem.NewDataElement(failedSOPInstanceUIDList, dataelem.UI, []byte("1.2.3\\\\1.2.4\x00"))); err != nil {
		t.Fatal(err)
	}
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	got := ds.Values(failedSOPInstanceUIDList)
	if len(got) != 3 || got[0] != a.RemapUID("1.2.3") || got[1] != "" || got[2] != a.RemapUID("1.2.4") {
		t.Errorf("1.2.3\\\\1.2.4 became %q", got)
	}
}

// keyedUID is the keyed derivation written out from its definition, apart
// from the package's code: the first 16 bytes of HMAC-SHA256(key,
// "go-dicom/uid\x00" + original), version 8 and the RFC 9562 variant, in
// decimal under 2.25.
func keyedUID(key []byte, original string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("go-dicom/uid\x00" + original))
	b := mac.Sum(nil)[:16]
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return "2.25." + new(big.Int).SetBytes(b).String()
}

// TestKeyedUIDIsAVersion8UUID: a keyed UID is a function of the key and the
// original alone, a real UUIDv8 under 2.25 (RFC 9562 §5.8, PS3.5 B.2), and
// another key gives another UID.
func TestKeyedUIDIsAVersion8UUID(t *testing.T) {
	key := append([]byte(nil), testKey...)
	m := mustKeyed(t, key)
	// The mapper keeps its own copy: changing the caller's slice changes
	// nothing.
	key[0] ^= 0xff
	other := mustKeyed(t, []byte("another key of at least sixteen bytes"))
	for _, original := range []string{
		"1.2.3",
		"1.2.840.113619.2.55.3.604688119.971.1155563421.123",
		"2.25.123456789012345678901234567890123456789",
	} {
		got, err := m.MapUID(original)
		if err != nil {
			t.Fatal(err)
		}
		if want := keyedUID(testKey, original); got != want {
			t.Errorf("%s gave %s, want %s", original, got, want)
		}
		if again, _ := m.MapUID(original); again != got {
			t.Errorf("%s gave %s, then %s", original, got, again)
		}
		if !keyedUIDPattern.MatchString(got) || !uid.New(got).IsValid() {
			t.Errorf("%s gave %s, which is not 2.25 and a UUID's integer", original, got)
		}
		n, _ := new(big.Int).SetString(strings.TrimPrefix(got, "2.25."), 10)
		b := n.FillBytes(make([]byte, 16))
		if version := b[6] >> 4; version != 8 {
			t.Errorf("%s: UUID version %d, want 8", got, version)
		}
		if variant := b[8] >> 6; variant != 0b10 {
			t.Errorf("%s: UUID variant bits %02b, want 10", got, variant)
		}
		if o, _ := other.MapUID(original); o == got {
			t.Errorf("two keys gave %s the same UID %s", original, got)
		}
	}
}

// TestKeyedUIDsRefuseAShortKey: a key shorter than 16 bytes can be guessed,
// and with it every UID mapped back.
func TestKeyedUIDsRefuseAShortKey(t *testing.T) {
	for _, key := range [][]byte{nil, []byte("fifteen bytes!!")} {
		if _, err := anonymize.NewKeyedUIDs(key); err == nil {
			t.Errorf("a key of %d bytes was taken", len(key))
		}
	}
}

// TestKeyedUIDsAgainstPython checks the keyed UID against Python's uuid
// module, an implementation of RFC 9562 that is not ours: the UUID Python
// builds from the same HMAC, with its version and variant set, is the
// integer under 2.25, and Python reads it as version 8 of the RFC variant.
func TestKeyedUIDsAgainstPython(t *testing.T) {
	python := outsidetools.PythonWith(t, "uuid", "hmac")
	const script = `
import hmac, hashlib, sys, uuid
key = bytes.fromhex(sys.argv[1])
for line in sys.stdin.read().splitlines():
    original, ours = line.split(" ")
    b = bytearray(hmac.new(key, b"go-dicom/uid\x00" + original.encode(), hashlib.sha256).digest()[:16])
    b[6] = (b[6] & 0x0F) | 0x80
    b[8] = (b[8] & 0x3F) | 0x80
    theirs = uuid.UUID(bytes=bytes(b))
    parsed = uuid.UUID(int=int(ours[len("2.25."):]))
    print(original, parsed == theirs, parsed.version, parsed.variant == uuid.RFC_4122)
`
	m := mustKeyed(t, testKey)
	var in strings.Builder
	originals := []string{"1.2.3", "1.2.840.10008.1.2", "1.3.6.1.4.1.5962.1.1.0.0.0.1194734704.16302.0.16"}
	for _, original := range originals {
		got, err := m.MapUID(original)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&in, "%s %s\n", original, got)
	}
	cmd := exec.Command(python, "-I", "-c", script, fmt.Sprintf("%x", testKey))
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("python3: %v\n%s", err, out)
	}
	// Python on Windows ends its lines with CRLF.
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(out), "\r\n", "\n")), "\n")
	if len(lines) != len(originals) {
		t.Fatalf("python3 answered %q", out)
	}
	for i, line := range lines {
		if want := originals[i] + " True 8 True"; line != want {
			t.Errorf("python3: %q, want %q", line, want)
		}
	}
}

// TestKeyedUIDsOnEveryUIDRow: every attribute Table E.1-1 marks U is given
// its keyed UID, and nothing of the original is kept.
func TestKeyedUIDsOnEveryUIDRow(t *testing.T) {
	ds, err := sentinelDataset()
	if err != nil {
		t.Fatal(err)
	}
	before := ds.Clone()
	m := mustKeyed(t, testKey)
	a := mustNewConfig(t, anonymize.Config{UIDs: m})
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for e := range anonymize.ProfileEntries() {
		if e.Pattern != "" || a.Explain(e.Tag).Action != anonymize.ActionUID || e.Tag.GetVR() != "UI" {
			continue
		}
		if e.Tag.Group() == 0x0004 {
			// Removed from anything but a DICOMDIR (E.1.1).
			if _, kept := ds.Get(e.Tag); kept {
				t.Errorf("%s %s: kept outside a DICOMDIR", e.Tag, e.Name)
			}
			continue
		}
		original := before.TextOrEmpty(e.Tag)
		want, _ := m.MapUID(original)
		if got := ds.TextOrEmpty(e.Tag); got != want || !keyedUIDPattern.MatchString(got) {
			t.Errorf("%s %s: %q became %q, want %q", e.Tag, e.Name, original, got, want)
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no attribute was checked")
	}
}

// TestUIDMapSeedLoadSave: a map can be given pairs from an earlier run, as
// the JSON object the CLI's -uid-map writes, and written back in that form.
// Seeding refuses what would break the mapping, and refuses it whole.
func TestUIDMapSeedLoadSave(t *testing.T) {
	m := anonymize.NewRandomUIDMap()
	seed := map[string]string{"1.2.3": "2.25.1", "1.2.4": "2.25.2"}
	if err := m.Seed(seed); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.MapUID("1.2.3"); got != "2.25.1" {
		t.Errorf("a seeded UID mapped to %q", got)
	}
	fresh, err := m.MapUID("1.2.5")
	if err != nil || !strings.HasPrefix(fresh, "2.25.") {
		t.Errorf("an unseeded UID mapped to %q, %v", fresh, err)
	}

	for name, bad := range map[string]map[string]string{
		"invalid replacement":         {"1.2.6": "2.25.01"},
		"empty original":              {"": "2.25.7"},
		"two originals to one UID":    {"1.2.6": "2.25.8", "1.2.7": "2.25.8"},
		"a UID already given":         {"1.2.6": "2.25.1"},
		"an original already mapped":  {"1.2.3": "2.25.9"},
		"a list rather than one UID":  {`1.2.6\1.2.7`: "2.25.10"},
		"a replacement of two values": {"1.2.6": `2.25.11\2.25.12`},
	} {
		before := snapshot(t, m)
		if err := m.Seed(bad); err == nil {
			t.Errorf("%s: seeded", name)
		}
		if after := snapshot(t, m); after != before {
			t.Errorf("%s: a refused seed changed the map", name)
		}
	}
	// The same pair again is not a conflict.
	if err := m.Seed(map[string]string{"1.2.3": "2.25.1"}); err != nil {
		t.Errorf("seeding a pair the map holds: %v", err)
	}

	var saved bytes.Buffer
	if err := m.Save(&saved); err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(map[string]string{"1.2.3": "2.25.1", "1.2.4": "2.25.2", "1.2.5": fresh}, "", "  ")
	if saved.String() != string(want)+"\n" {
		t.Errorf("Save wrote\n%s\nwant\n%s", saved.String(), want)
	}
	loaded := anonymize.NewRandomUIDMap()
	if err := loaded.Load(bytes.NewReader(saved.Bytes())); err != nil {
		t.Fatal(err)
	}
	if got, _ := loaded.MapUID("1.2.5"); got != fresh {
		t.Errorf("the loaded map gives %q for 1.2.5, want %q", got, fresh)
	}
	for _, bad := range []string{"", "[]", `{"1.2.3": 4}`, `{"1.2.3": "2.25.1"} x`} {
		if err := anonymize.NewRandomUIDMap().Load(strings.NewReader(bad)); err == nil {
			t.Errorf("Load took %q", bad)
		}
	}

	// The zero UIDMap is the random map.
	var zero anonymize.UIDMap
	if got, err := zero.MapUID("1.2.3"); err != nil || !strings.HasPrefix(got, "2.25.") {
		t.Errorf("the zero UIDMap gave %q, %v", got, err)
	}
	if _, err := zero.MapUID(""); err == nil {
		t.Error("an empty UID was mapped")
	}
}

func snapshot(t *testing.T, m *anonymize.UIDMap) string {
	t.Helper()
	var b bytes.Buffer
	if err := m.Save(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestAnonymizerUIDMapping: the default map can be seeded, read and reset
// through the Anonymizer; a caller's map is the Anonymizer's map; a keyed
// Anonymizer keeps none.
func TestAnonymizerUIDMapping(t *testing.T) {
	a := anonymize.NewAnonymizer(anonymize.BasicProfile)
	if err := a.SeedUIDMapping(map[string]string{"1.2.3": "2.25.42"}); err != nil {
		t.Fatal(err)
	}
	ds := instance(t, "1.2.3", "1.2.9")
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	if got := ds.TextOrEmpty(sopInstanceUID); got != "2.25.42" {
		t.Errorf("the seeded SOP Instance UID became %q", got)
	}
	if mapping := a.GetUIDMapping(); mapping["1.2.3"] != "2.25.42" || mapping["1.2.9"] != ds.TextOrEmpty(studyInstanceUID) {
		t.Errorf("GetUIDMapping gave %v", mapping)
	}
	if err := a.SeedUIDMapping(map[string]string{"1.2.3": "2.25.43"}); err == nil {
		t.Error("an original already mapped was seeded again to another UID")
	}
	a.ResetUIDMapping()
	if mapping := a.GetUIDMapping(); len(mapping) != 0 {
		t.Errorf("after ResetUIDMapping the mapping holds %v", mapping)
	}

	shared := anonymize.NewRandomUIDMap()
	one := mustNewConfig(t, anonymize.Config{UIDs: shared})
	two := mustNewConfig(t, anonymize.Config{UIDs: shared, Options: anonymize.Options{CleanDescriptors: true}})
	if one.RemapUID("1.2.3") != two.RemapUID("1.2.3") {
		t.Error("two Anonymizers sharing a map gave 1.2.3 different UIDs")
	}
	if one.GetUIDMapping()["1.2.3"] == "" {
		t.Error("GetUIDMapping does not show the caller's map")
	}

	keyed := mustNewConfig(t, anonymize.Config{UIDs: mustKeyed(t, testKey)})
	if got := keyed.RemapUID("1.2.3"); got != keyedUID(testKey, "1.2.3") {
		t.Errorf("RemapUID under a keyed mapper gave %q", got)
	}
	if mapping := keyed.GetUIDMapping(); len(mapping) != 0 {
		t.Errorf("a keyed Anonymizer keeps a mapping: %v", mapping)
	}
	if err := keyed.SeedUIDMapping(map[string]string{"1.2.3": "2.25.42"}); err == nil {
		t.Error("a keyed Anonymizer took a seed it cannot use")
	}

	// A typed nil map is no map: the default is used.
	var none *anonymize.UIDMap
	if got := mustNewConfig(t, anonymize.Config{UIDs: none}).RemapUID("1.2.3"); !strings.HasPrefix(got, "2.25.") {
		t.Errorf("a nil *UIDMap gave %q", got)
	}
}

// TestFileMetaGoesThroughTheMapper: the file meta is given the UID the data
// set was given, by whatever mapper the Anonymizer has.
func TestFileMetaGoesThroughTheMapper(t *testing.T) {
	a := mustNewConfig(t, anonymize.Config{UIDs: mustKeyed(t, testKey)})
	ds := instance(t, "1.2.3", "1.2.9")
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	meta := &filereader.FileMetaInfo{MediaStorageSOPInstanceUID: "1.2.3"}
	a.AnonymizeFileMeta(meta)
	if meta.MediaStorageSOPInstanceUID != ds.TextOrEmpty(sopInstanceUID) || meta.MediaStorageSOPInstanceUID != keyedUID(testKey, "1.2.3") {
		t.Errorf("the meta has %q and the data set %q", meta.MediaStorageSOPInstanceUID, ds.TextOrEmpty(sopInstanceUID))
	}
}

type failingMapper struct{}

func (failingMapper) MapUID(string) (string, error) { return "", errors.New("the database is down") }

// TestMapperErrorIsNotALeak: when the mapper fails, Anonymize fails and
// RemapUID gives nothing, never the original.
func TestMapperErrorIsNotALeak(t *testing.T) {
	a := mustNewConfig(t, anonymize.Config{UIDs: failingMapper{}})
	if err := a.Anonymize(instance(t, "1.2.3", "1.2.9")); err == nil || !strings.Contains(err.Error(), "the database is down") {
		t.Errorf("Anonymize with a failing mapper gave %v", err)
	}
	if got := a.RemapUID("1.2.3"); got != "" {
		t.Errorf("RemapUID with a failing mapper gave %q", got)
	}
}

// TestNoUIDCollisionOverTenThousandInstances: ten thousand instances of one
// study keep one study and get ten thousand distinct, valid UIDs, keyed or
// random.
func TestNoUIDCollisionOverTenThousandInstances(t *testing.T) {
	const n = 10000
	for name, cfg := range map[string]anonymize.Config{
		"random": {},
		"keyed":  {UIDs: mustKeyed(t, testKey)},
	} {
		t.Run(name, func(t *testing.T) {
			a := mustNewConfig(t, cfg)
			seen := make(map[string]bool, n)
			study := ""
			for i := 0; i < n; i++ {
				ds := instance(t, fmt.Sprintf("1.2.826.0.1.3680043.10.511.9.%d", i+1), "1.2.826.0.1.3680043.10.511.9")
				if err := a.Anonymize(ds); err != nil {
					t.Fatal(err)
				}
				got := ds.TextOrEmpty(sopInstanceUID)
				if seen[got] || !uid.New(got).IsValid() {
					t.Fatalf("instance %d was given %s, already given or not valid", i, got)
				}
				seen[got] = true
				if s := ds.TextOrEmpty(studyInstanceUID); study == "" {
					study = s
				} else if s != study {
					t.Fatalf("instance %d is in study %s, the first in %s", i, s, study)
				}
			}
			if seen[study] {
				t.Error("the study was given an instance's UID")
			}
		})
	}
}

// instance is a data set holding a SOP Instance UID and a Study Instance
// UID.
func instance(t *testing.T, sop, study string) *dataset.Dataset {
	t.Helper()
	ds := dataset.NewDataset()
	for _, e := range []struct {
		t tag.Tag
		v string
	}{{sopInstanceUID, sop}, {studyInstanceUID, study}} {
		if err := ds.Add(dataelem.NewDataElement(e.t, dataelem.UI, []byte(e.v))); err != nil {
			t.Fatal(err)
		}
	}
	return ds
}

// TestReferencesHoldAcrossAMultiSeriesStudy runs the referential check on
// the corpus's DICOMDIR test set, whose studies have several series: the
// instances and the DICOMDIR that names them are de-identified, and every
// Referenced SOP Instance UID in File (0004,1511) of the DICOMDIR names the
// SOP Instance UID of a de-identified instance; every instance of a series
// is still in one series, and of a study in one study. With keyed UIDs the
// DICOMDIR is done by a second Anonymizer that shares nothing with the first
// but the key, as a second process would be.
func TestReferencesHoldAcrossAMultiSeriesStudy(t *testing.T) {
	corpus := os.Getenv("GODICOM_PYDICOM_DATA")
	if corpus == "" {
		t.Skip("set GODICOM_PYDICOM_DATA to pydicom's test_files directory to run this")
	}
	dir := filepath.Join(corpus, "dicomdirtests")
	random := mustNewConfig(t, anonymize.Config{})
	for name, pair := range map[string][2]*anonymize.Anonymizer{
		"random": {random, random},
		"keyed":  {mustNewConfig(t, anonymize.Config{UIDs: mustKeyed(t, testKey)}), mustNewConfig(t, anonymize.Config{UIDs: mustKeyed(t, testKey)})},
	} {
		t.Run(name, func(t *testing.T) {
			instances, dicomdir := 0, 0
			outInstances := map[string]bool{}
			seriesOf := map[string]string{} // input series -> output series
			studyOf := map[string]string{}
			var refs []string
			err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				df, err := filereader.ReadFile(context.Background(), path, filereader.ReadOptions{})
				if err != nil {
					return nil // README.txt and the like
				}
				ds := df.GetDataset()
				if path == filepath.Join(dir, "DICOMDIR") {
					if err := pair[1].Anonymize(ds); err != nil {
						return fmt.Errorf("%s: %w", path, err)
					}
					refs = append(refs, collect(ds, tag.New(0x0004, 0x1511))...)
					dicomdir++
					return nil
				}
				if !strings.Contains(path, string(filepath.Separator)+"9889200") && !strings.Contains(path, string(filepath.Separator)+"77654033") {
					return nil // the other DICOMDIR variants
				}
				inSeries, inStudy := ds.TextOrEmpty(seriesInstanceUID), ds.TextOrEmpty(studyInstanceUID)
				if err := pair[0].Anonymize(ds); err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				outSeries, outStudy := ds.TextOrEmpty(seriesInstanceUID), ds.TextOrEmpty(studyInstanceUID)
				if s, ok := seriesOf[inSeries]; ok && s != outSeries {
					t.Errorf("%s: series %s became %s and %s", path, inSeries, s, outSeries)
				}
				seriesOf[inSeries] = outSeries
				if s, ok := studyOf[inStudy]; ok && s != outStudy {
					t.Errorf("%s: study %s became %s and %s", path, inStudy, s, outStudy)
				}
				studyOf[inStudy] = outStudy
				outInstances[ds.TextOrEmpty(sopInstanceUID)] = true
				instances++
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if dicomdir != 1 || instances < 20 || len(seriesOf) < 5 || len(refs) != instances {
				t.Fatalf("%d DICOMDIR, %d instances in %d series, %d references: not the test set expected", dicomdir, instances, len(seriesOf), len(refs))
			}
			for _, r := range refs {
				if !outInstances[r] {
					t.Errorf("the DICOMDIR names %s, which is no de-identified instance", r)
				}
			}
		})
	}
}

// collect returns every value of the element t in ds and the items of its
// sequences, at any depth.
func collect(ds *dataset.Dataset, t tag.Tag) []string {
	var out []string
	for _, x := range ds.Tags() {
		if x == t {
			out = append(out, ds.Values(t)...)
		}
		for _, item := range ds.Items(x) {
			out = append(out, collect(item, t)...)
		}
	}
	return out
}
