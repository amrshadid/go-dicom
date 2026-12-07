package matching

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
)

func patientNamed(t *testing.T, name string) Attributes {
	t.Helper()
	ds := build(t, attr{tagCharset, dataelem.CS, "ISO_IR 192"}, attr{tagPatientName, dataelem.PN, name})
	return datasetAttributes(ds, nil)
}

func nameMatches(t *testing.T, opts Options, query, stored string) bool {
	t.Helper()
	q := build(t, attr{tagCharset, dataelem.CS, "ISO_IR 192"}, attr{tagPatientName, dataelem.PN, query})
	id, err := Compile(q, opts)
	if err != nil {
		t.Fatal(err)
	}
	return id.Match(patientNamed(t, stored))
}

// TestFuzzyNames runs each rule of fuzzy semantic matching (PS3.4
// C.2.2.2.1.1) as the package documentation lists them, and checks that none
// of them applies without the option.
func TestFuzzyNames(t *testing.T) {
	for _, c := range []struct {
		name          string
		query, stored string
		fuzzy         bool
	}{
		{"accents", "jerome", "JÉRÔME^Pierre", true},
		{"accents in the query", "Jérôme^Pierre", "JEROME^PIERRE", true},
		{"swapped", "Pierre^Jerome", "JÉRÔME^Pierre", true},
		{"prefix of each component", "Jer^Pi", "JÉRÔME^Pierre", true},
		{"wildcard in a component", "J*e^P?erre", "JÉRÔME^Pierre", true},
		{"ideographic group", "王^小東", "Wang^XiaoDong=王^小東", true},
		{"alphabetic group of a query in two", "Wang^XiaoDong=王^小東", "Wang^XiaoDong", true},
		{"one stored value of several", "smith", `Doe^John\Smith^Jane`, true},
		{"another family", "Jerome^Paul", "JÉRÔME^Pierre", false},
		{"not a prefix", "erome", "JÉRÔME^Pierre", false},
		{"a letter that does not decompose", "Lodz", "Łódź", false},
		{"a phonetic match needs an encoder", "Swain", "Swayne", false},
	} {
		if got := nameMatches(t, Options{FuzzyNames: true}, c.query, c.stored); got != c.fuzzy {
			t.Errorf("%s: %q against %q matched %v under FuzzyNames, want %v", c.name, c.query, c.stored, got, c.fuzzy)
		}
		literal := MatchValue(dataelem.PN, c.query, c.stored)
		if got := nameMatches(t, Options{}, c.query, c.stored); got != literal {
			t.Errorf("%s: matched %v without FuzzyNames, and literally %v", c.name, got, literal)
		}
	}
	if nameMatches(t, Options{}, "jerome", "JÉRÔME^Pierre") {
		t.Error("jerome found JÉRÔME^Pierre without FuzzyNames")
	}
}

func TestPhoneticNames(t *testing.T) {
	opts := Options{FuzzyNames: true, Phonetic: Soundex}
	if !nameMatches(t, opts, "Swain", "Swayne") {
		t.Error("Swain did not find Swayne by Soundex")
	}
	if !nameMatches(t, opts, "Mary^Smyth", "Smith^Mary") {
		t.Error("Mary^Smyth did not find Smith^Mary, swapped and by Soundex")
	}
	if nameMatches(t, opts, "Swain", "Jones") {
		t.Error("Swain found Jones")
	}
	if nameMatches(t, Options{Phonetic: Soundex}, "Swain", "Swayne") {
		t.Error("Phonetic matched without FuzzyNames")
	}
	if !nameMatches(t, Options{FuzzyNames: true, Phonetic: ColognePhonetic}, "Meier", "Mayr") {
		t.Error("Meier did not find Mayr by the Kölner Phonetik")
	}
}

// TestLiteralKeysAreNotFuzzy: a key Options.Literal names keeps single value
// matching under FuzzyNames.
func TestLiteralKeysAreNotFuzzy(t *testing.T) {
	opts := Options{FuzzyNames: true, Literal: func(_, t tag.Tag) bool { return t == tagPatientName }}
	if nameMatches(t, opts, "jerome", "JÉRÔME^Pierre") {
		t.Error("a literal key was matched fuzzily")
	}
}

// TestSoundex checks the encoder against the codes of the US National
// Archives' rules, which jellyfish's soundex also gives (TestSoundexAgrees
// WithJellyfish runs it when it is installed).
func TestSoundex(t *testing.T) {
	for in, want := range map[string]string{
		"Robert":      "R163",
		"Rupert":      "R163",
		"Rubin":       "R150",
		"Ashcraft":    "A261", // H between S and C: coded once
		"Ashcroft":    "A261",
		"Tymczak":     "T522", // vowel between C and Z... and K: coded twice
		"Pfister":     "P236", // P and F coded alike, first letter kept
		"Honeyman":    "H555",
		"Lee":         "L000",
		"Gutiérrez":   "G362",
		"O'Brien":     "O165",
		"":            "",
		"1234":        "",
		"Washington":  "W252",
		"Jackson":     "J250",
		"Schmidt":     "S530",
		"Van Deusen":  "V532",
		"Wąsowski":    "W220", // S, vowel, W, S: coded twice; K after S once
		"Müller":      "M460",
		"Straße":      "S362",
		"Smith":       "S530",
		"Smyth":       "S530",
		"Lloyd":       "L300",
		"Tchaikovsky": "T221",
	} {
		if got := Soundex.Encode(in); got != want {
			t.Errorf("Soundex(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestColognePhonetic checks the encoder against the three examples of the
// algorithm's usual description (Wikipedia, Breschnew, Müller-Lüdenscheidt)
// and against its rules.
func TestColognePhonetic(t *testing.T) {
	for in, want := range map[string]string{
		"Wikipedia":           "3412",
		"Müller-Lüdenscheidt": "65752682",
		"Breschnew":           "17863",
		"Meier":               "67",
		"Mayr":                "67",
		"Maier":               "67",
		// By the rules: an initial C before H is 4, P before H is 3, an
		// initial X is 48, and an initial C before A (Ä without its
		// accent) is 4.
		"Christoph": "47823",
		"Xaver":     "4837",
		"Becker":    "147",
		"Cäsar":     "487",
		"Axel":      "0485",
		"":          "",
	} {
		if got := ColognePhonetic.Encode(in); got != want {
			t.Errorf("ColognePhonetic(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSoundexAgreesWithJellyfish compares the encoder with jellyfish's
// soundex over names of several origins, when python3 and jellyfish are
// installed.
func TestSoundexAgreesWithJellyfish(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	if err := exec.Command("python3", "-I", "-c", "import jellyfish").Run(); err != nil {
		t.Skip("jellyfish is not installed")
	}
	names := []string{"Robert", "Rupert", "Rubin", "Ashcraft", "Tymczak", "Pfister", "Honeyman",
		"Lee", "Washington", "Jackson", "Schmidt", "Lloyd", "Tchaikovsky", "Swain", "Swayne",
		"Gutierrez", "Nguyen", "Okafor", "Yamamoto", "Kowalczyk", "Bhattacharya", "Hwang", "Aaberg",
		"Sczepanski", "Burroughs", "Burrows", "Heim", "Hhmmw"}
	args := append([]string{"-I", "-c", "import sys, jellyfish\nfor n in sys.argv[1:]: print(jellyfish.soundex(n))"}, names...)
	out, err := exec.Command("python3", args...).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Fields(string(out))
	if len(want) != len(names) {
		t.Fatalf("jellyfish gave %d codes for %d names", len(want), len(names))
	}
	for i, name := range names {
		if got := Soundex.Encode(name); got != want[i] {
			t.Errorf("Soundex(%q) = %q, jellyfish %q", name, got, want[i])
		}
	}
}
