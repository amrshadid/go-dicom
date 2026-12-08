package cli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/tag"
)

var uidKey = []byte("a key for the tests, 32 bytes!!!")

// writeKey writes key to a file only its owner can read, as hex text when
// asHex is set.
func writeKey(t *testing.T, path string, key []byte, asHex bool) {
	t.Helper()
	data := key
	if asHex {
		data = []byte(hex.EncodeToString(key) + "\n")
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// instanceUIDs are the three UIDs of an output file, read back.
func instanceUIDs(t *testing.T, path string) [3]string {
	t.Helper()
	meta, ds := readAnonymized(t, path)
	got := [3]string{text(ds, tagSOPInstanceUID), text(ds, tagStudyUID), text(ds, tag.New(0x0020, 0x000E))}
	if meta.MediaStorageSOPInstanceUID != got[0] {
		t.Errorf("%s: the meta names %s and the data set %s", path, meta.MediaStorageSOPInstanceUID, got[0])
	}
	return got
}

// TestAnonymizeKeyedUIDsAcrossProcesses: with one key, two runs of the
// command, each its own process with nothing shared but the key file, give
// every instance the same UIDs, which are the keyed derivation of the
// originals; another key gives others. With the corpus, the DICOMDIR of a
// multi-series test set, de-identified afterwards by the library with the
// same key, names exactly the instances the command wrote.
func TestAnonymizeKeyedUIDsAcrossProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the command")
	}
	binary := buildCLI(t)
	dir := t.TempDir()
	in := filepath.Join(dir, "in")
	originals := []string{"1.2.826.0.1.3680043.10.511.9.1", "1.2.826.0.1.3680043.10.511.9.2"}
	for i, sop := range originals {
		writePatientInstance(t, filepath.Join(in, string(rune('a'+i))+".dcm"), sop)
	}
	key, other := filepath.Join(dir, "key"), filepath.Join(dir, "other")
	writeKey(t, key, uidKey, true)
	writeKey(t, other, []byte("another key for the tests, also long"), false)

	run := func(keyFile, input, out string) {
		t.Helper()
		cmd := exec.Command(binary, "anonymize", "-uids", "keyed", "-key-file", keyFile, input, out)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("anonymize: %v\n%s", err, b)
		}
	}
	run(key, in, filepath.Join(dir, "out1"))
	run(key, in, filepath.Join(dir, "out2"))
	run(other, in, filepath.Join(dir, "out3"))

	keyed, err := anonymize.NewKeyedUIDs(uidKey)
	if err != nil {
		t.Fatal(err)
	}
	for i, sop := range originals {
		name := string(rune('a'+i)) + ".dcm"
		first := instanceUIDs(t, filepath.Join(dir, "out1", name))
		second := instanceUIDs(t, filepath.Join(dir, "out2", name))
		third := instanceUIDs(t, filepath.Join(dir, "out3", name))
		if first != second {
			t.Errorf("%s: one key gave %v, then %v", name, first, second)
		}
		if want, _ := keyed.MapUID(sop); first[0] != want {
			t.Errorf("%s: SOP Instance UID %s, want the keyed %s", name, first[0], want)
		}
		if want, _ := keyed.MapUID(testStudyUID); first[1] != want {
			t.Errorf("%s: Study Instance UID %s, want the keyed %s", name, first[1], want)
		}
		for j := range first {
			if third[j] == first[j] {
				t.Errorf("%s: two keys gave the same UID %s", name, first[j])
			}
		}
	}

	corpus := outsidetools.PydicomDataDir()
	if corpus == "" {
		return
	}
	set := filepath.Join(corpus, "dicomdirtests")
	out := filepath.Join(dir, "corpus")
	run(key, set, out)
	written := map[string]bool{}
	for _, sub := range []string{"77654033", "98892001", "98892003"} {
		err := filepath.WalkDir(filepath.Join(out, sub), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			written[instanceUIDs(t, path)[0]] = true
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	df, err := filereader.ReadFile(context.Background(), filepath.Join(set, "DICOMDIR"), filereader.ReadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	a, err := anonymize.New(anonymize.Config{UIDs: keyed})
	if err != nil {
		t.Fatal(err)
	}
	ds := df.GetDataset()
	if err := a.Anonymize(ds); err != nil {
		t.Fatal(err)
	}
	refs := referenced(ds, tag.New(0x0004, 0x1511))
	if len(refs) != len(written) || len(refs) < 20 {
		t.Fatalf("the DICOMDIR names %d instances and the command wrote %d", len(refs), len(written))
	}
	for _, r := range refs {
		if !written[r] {
			t.Errorf("the DICOMDIR names %s, which the command did not write", r)
		}
	}
}

// referenced returns every value of t in ds and its items, at any depth.
func referenced(ds *dataset.Dataset, t tag.Tag) []string {
	var out []string
	for _, x := range ds.Tags() {
		if x == t {
			out = append(out, ds.Values(t)...)
		}
		for _, item := range ds.Items(x) {
			out = append(out, referenced(item, t)...)
		}
	}
	return out
}

// TestAnonymizeKeyFile: the key is read as hex text or as raw bytes, must be
// at least 16 bytes, and is refused when others can read it, since anyone
// holding it can link a known UID to its replacement. The flags that need
// one another are refused apart, before anything is written.
func TestAnonymizeKeyFile(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "in.dcm")
	writePatientInstance(t, in, "1.2.826.0.1.3680043.10.511.9.1")
	rawKey, hexKey := filepath.Join(dir, "raw"), filepath.Join(dir, "hex")
	writeKey(t, rawKey, uidKey, false)
	writeKey(t, hexKey, uidKey, true)

	if err := runAnonymize("-uids", "keyed", "-key-file", rawKey, in, filepath.Join(dir, "raw.dcm")); err != nil {
		t.Fatal(err)
	}
	if err := runAnonymize("-uids", "keyed", "-key-file", hexKey, in, filepath.Join(dir, "hex.dcm")); err != nil {
		t.Fatal(err)
	}
	raw, hx := instanceUIDs(t, filepath.Join(dir, "raw.dcm")), instanceUIDs(t, filepath.Join(dir, "hex.dcm"))
	if raw != hx {
		t.Errorf("the key as raw bytes gave %v and as hex %v", raw, hx)
	}

	short := filepath.Join(dir, "short")
	writeKey(t, short, []byte("fifteen bytes!!"), false)
	shortHex := filepath.Join(dir, "short-hex")
	writeKey(t, shortHex, []byte("fifteen bytes!!"), true)
	open := filepath.Join(dir, "open")
	writeKey(t, open, uidKey, true)
	if err := os.Chmod(open, 0o644); err != nil {
		t.Fatal(err)
	}
	mapFile := filepath.Join(dir, "map.json")

	cases := []struct {
		name string
		args []string
		want string
	}{
		{"short key", []string{"-uids", "keyed", "-key-file", short}, "at least 16 bytes"},
		{"short hex key", []string{"-uids", "keyed", "-key-file", shortHex}, "at least 16 bytes"},
		{"keyed without a key", []string{"-uids", "keyed"}, "-key-file"},
		{"a key without keyed", []string{"-key-file", hexKey}, "-uids keyed"},
		{"unknown mode", []string{"-uids", "hashed"}, `"hashed"`},
		{"missing key file", []string{"-uids", "keyed", "-key-file", filepath.Join(dir, "none")}, "none"},
		{"keyed and a map to write", []string{"-uids", "keyed", "-key-file", hexKey, "-uid-map", mapFile}, "-uid-map"},
		{"keyed and a map to seed", []string{"-uids", "keyed", "-key-file", hexKey, "-seed-uid-map", mapFile}, "-seed-uid-map"},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name string
			args []string
			want string
		}{"key readable by others", []string{"-uids", "keyed", "-key-file", open}, "readable"})
	}
	for _, c := range cases {
		out := filepath.Join(dir, "refused.dcm")
		err := runAnonymize(append(c.args, in, out)...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error naming %q", c.name, err, c.want)
		}
		if _, statErr := os.Stat(out); statErr == nil {
			t.Errorf("%s: the output was written", c.name)
			os.Remove(out)
		}
	}
}

// TestAnonymizeSeedUIDMap: a map written by -uid-map, read back by
// -seed-uid-map, gives the instances of a later run the UIDs of the first,
// and the same file can be both: it is read first and written, merged, at
// the end. A map that would break the mapping is refused before anything
// is written.
func TestAnonymizeSeedUIDMap(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a.dcm"), filepath.Join(dir, "b.dcm")
	writePatientInstance(t, first, "1.2.826.0.1.3680043.10.511.9.1")
	writePatientInstance(t, second, "1.2.826.0.1.3680043.10.511.9.2")
	mapFile := filepath.Join(dir, "map.json")

	if err := runAnonymize("-uid-map", mapFile, first, filepath.Join(dir, "out-a.dcm")); err != nil {
		t.Fatal(err)
	}
	if err := runAnonymize("-seed-uid-map", mapFile, "-uid-map", mapFile, second, filepath.Join(dir, "out-b.dcm")); err != nil {
		t.Fatal(err)
	}
	a, b := instanceUIDs(t, filepath.Join(dir, "out-a.dcm")), instanceUIDs(t, filepath.Join(dir, "out-b.dcm"))
	if a[1] != b[1] || a[2] != b[2] {
		t.Errorf("the second run put its instance in study %s series %s, the first in %s %s", b[1], b[2], a[1], a[2])
	}
	if a[0] == b[0] {
		t.Errorf("two instances were given one UID %s", a[0])
	}
	raw, err := os.ReadFile(mapFile)
	if err != nil {
		t.Fatal(err)
	}
	var mapping map[string]string
	if err := json.Unmarshal(raw, &mapping); err != nil {
		t.Fatal(err)
	}
	if mapping["1.2.826.0.1.3680043.10.511.9.1"] != a[0] || mapping["1.2.826.0.1.3680043.10.511.9.2"] != b[0] || mapping[testStudyUID] != a[1] || len(mapping) != 4 {
		t.Errorf("the merged map is %v", mapping)
	}
	if info, err := os.Stat(mapFile); err == nil && runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the map is mode %v, want 0600", info.Mode().Perm())
	}

	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"1.2.3": "2.25.9", "1.2.4": "2.25.9"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "refused.dcm")
	if err := runAnonymize("-seed-uid-map", bad, first, out); err == nil || !strings.Contains(err.Error(), "2.25.9") {
		t.Errorf("a map giving two originals one UID gave %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the output was written")
	}
}
