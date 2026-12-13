package tag

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// resetRegistry forgets everything registered, for a test that registers.
func resetRegistry(t *testing.T) {
	t.Helper()
	registry.Store(nil)
	t.Cleanup(func() { registry.Store(nil) })
}

// TestRegisterPrivateIsUsedByEveryLookup registers an attribute of a creator
// the built-in table lacks and one that replaces a built-in entry, and asks
// every private lookup about them.
func TestRegisterPrivateIsUsedByEveryLookup(t *testing.T) {
	resetRegistry(t)
	err := RegisterPrivate(
		PrivateEntry{Creator: "ACME 1.0  ", Group: 0x0029, Element: 0x10, VR: "LO", VM: "1", Name: "Scanner Mode", Keyword: "ScannerMode"},
		PrivateEntry{Creator: "GEMS_PARM_01", Group: 0x0043, Element: 0x02, VR: "US", VM: "1", Name: "Replaced", Keyword: "Replaced"},
	)
	if err != nil {
		t.Fatal(err)
	}

	if e, ok := RegisteredPrivate("ACME 1.0", 0x0029, 0x10); !ok || e.VR != "LO" || e.Creator != "ACME 1.0" {
		t.Errorf("RegisteredPrivate = %+v, %v", e, ok)
	}
	if info := New(0x0029, 0x1010).GetPrivateTagInfo("ACME 1.0"); info == nil || info.Name != "Scanner Mode" {
		t.Errorf("GetPrivateTagInfo = %+v", info)
	}
	if info := New(0x0043, 0x1002).GetPrivateTagInfo("GEMS_PARM_01"); info == nil || info.VR != "US" {
		t.Errorf("a registered entry does not replace the built-in one: %+v", info)
	}
	if got, want := CountPrivateTags(), PrivateTagsTotal+1; got != want {
		t.Errorf("CountPrivateTags() = %d, want %d (a replacement adds none)", got, want)
	}
	vendors := GetAllPrivateVendors()
	if len(vendors) != len(privateDictionary)+1 {
		t.Errorf("%d vendors, want %d", len(vendors), len(privateDictionary)+1)
	}
	for i := 1; i < len(vendors); i++ {
		if vendors[i-1] >= vendors[i] {
			t.Fatalf("vendors not sorted at %d: %q, %q", i, vendors[i-1], vendors[i])
		}
	}
	if got := FindPrivateTagVendors(New(0x0029, 0x4310)); len(got) == 0 || !contains(got, "ACME 1.0") {
		t.Errorf("FindPrivateTagVendors = %v", got)
	}
	if got := GetPrivateTagsByVendor("ACME 1.0"); len(got) != 1 {
		t.Errorf("GetPrivateTagsByVendor = %v", got)
	}
	if got := GetPrivateTagsByVendor("GEMS_PARM_01")[0x00431002]; got.VR != "US" {
		t.Errorf("GetPrivateTagsByVendor gives the built-in entry: %+v", got)
	}
	if got := SearchPrivateTags("scanner mode"); len(got["ACME 1.0"]) != 1 {
		t.Errorf("SearchPrivateTags = %v", got["ACME 1.0"])
	}
	if got := PrivateTagsByVR("LO")["ACME 1.0"]; len(got) != 1 || got[0] != 0x00291010 {
		t.Errorf("PrivateTagsByVR = %v", got)
	}
	if got := CountPrivateTagsByVendor(); got["ACME 1.0"] != 1 || got["GEMS_PARM_01"] != len(privateDictionary["GEMS_PARM_01"]) {
		t.Errorf("CountPrivateTagsByVendor = %d, %d", got["ACME 1.0"], got["GEMS_PARM_01"])
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// TestRegisterPrivateRefusesAnInvalidBatch checks that one bad entry keeps
// the whole batch out.
func TestRegisterPrivateRefusesAnInvalidBatch(t *testing.T) {
	resetRegistry(t)
	good := PrivateEntry{Creator: "ACME", Group: 0x0029, Element: 1, VR: "LO"}
	for _, bad := range []PrivateEntry{
		{Creator: "", Group: 0x0029, VR: "LO"},
		{Creator: "ACME", Group: 0x0028, VR: "LO"},
		{Creator: "ACME", Group: 0xFFFE, VR: "LO"},
		{Creator: "ACME", Group: 0x0029, VR: "XX"},
		{Creator: "ACME", Group: 0x0029, VR: ""},
	} {
		if err := RegisterPrivate(good, bad); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if _, ok := RegisteredPrivate("ACME", 0x0029, 1); ok {
		t.Error("the good entry of a refused batch was registered")
	}
}

// TestRegisterPublic adds an attribute newer than the edition and refuses
// one the edition has unless asked to replace it.
func TestRegisterPublic(t *testing.T) {
	resetRegistry(t)
	site := TagInfo{Tag: 0x00E01010, VR: "CS", VM: "1", Name: "Site Code", Keyword: "SiteCode"}
	if err := RegisterPublic(site); err != nil {
		t.Fatal(err)
	}
	if got := New(0x00E0, 0x1010).GetName(); got != "Site Code" {
		t.Errorf("GetName = %q", got)
	}
	if got := GlobalDictionary().GetByKeyword("SiteCode"); got != New(0x00E0, 0x1010) {
		t.Errorf("GetByKeyword = %s", got)
	}

	patientName := TagInfo{Tag: 0x00100010, VR: "LO", VM: "1", Name: "Not The Name", Keyword: "NotTheName"}
	if err := RegisterPublic(patientName); !errors.Is(err, ErrInEdition) {
		t.Errorf("RegisterPublic of (0010,0010) = %v, want ErrInEdition", err)
	}
	overlay := TagInfo{Tag: 0x60020010, VR: "US", VM: "1", Name: "x", Keyword: "X"}
	if err := RegisterPublic(overlay); !errors.Is(err, ErrInEdition) {
		t.Errorf("RegisterPublic of a repeating-group tag = %v, want ErrInEdition", err)
	}
	if got := New(0x0010, 0x0010).GetVR(); got != "PN" {
		t.Errorf("a refused entry changed the edition: VR %s", got)
	}
	if err := RegisterPublic(TagInfo{Tag: 0x00291010, VR: "LO"}); err == nil {
		t.Error("a private tag was registered as public")
	}

	if err := OverridePublic(patientName); err != nil {
		t.Fatal(err)
	}
	if got := New(0x0010, 0x0010).GetVR(); got != "LO" {
		t.Errorf("OverridePublic did not replace the entry: VR %s", got)
	}
}

// TestRegistryIsSafeConcurrently calls every exported lookup from 64
// goroutines while another registers. Readers take no lock; they must still
// see whole snapshots, never a map being written.
func TestRegistryIsSafeConcurrently(t *testing.T) {
	resetRegistry(t)
	stop := make(chan struct{})
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = RegisterPrivate(PrivateEntry{Creator: "RACE", Group: 0x0029, Element: uint8(i), VR: "LO", Name: "n"})
			_ = RegisterPublic(TagInfo{Tag: uint32(New(0x00E0, uint16(i))), VR: "CS", Keyword: "K"})
		}
	}()

	var readers sync.WaitGroup
	for i := 0; i < 64; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for j := 0; j < 50; j++ {
				_ = GetAllPrivateVendors()
				_ = CountPrivateTags()
				_ = GetPrivateTagsByVendor("RACE")
				_ = New(0x0029, 0x1001).GetPrivateTagInfo("RACE")
				_, _ = RegisteredPrivate("RACE", 0x0029, 1)
				_ = FindPrivateTagVendor(New(0x0029, 0x1001))
				_ = FindPrivateTagVendors(New(0x0029, 0x1001))
				_ = CountPrivateTagsByVendor()
				_ = New(0x00E0, 0x0001).GetInfo()
				_ = GlobalDictionary().GetByKeyword("K")
				if j%10 == 0 {
					_ = SearchPrivateTags("n")
					_ = PrivateTagsByVR("LO")
				}
			}
		}()
	}
	readers.Wait()
	close(stop)
	writer.Wait()
}

// TestLoadDictionaryDCMTK reads the format of DCMTK's dicom.dic and
// private.dic.
func TestLoadDictionaryDCMTK(t *testing.T) {
	resetRegistry(t)
	const file = "# a comment\n" +
		"\n" +
		"(0029,\"ACME 1.0\",10)\tLO\tScannerMode\t1\tPrivateTag\n" +
		"(0029,\"ACME 1.0\",1011)\tUS\tRETIRED_OldThing\t1\tPrivateTag\n" +
		"(6001-o-6003,\"ACME OVL\",01)\tOB\tOverlayBits\t1\tPrivateTag\n" +
		"(0041,\"PAPYRUS\",b3)\tUL\tInternalOffsetToImage\t1-n\n" +
		"(00E0,1010)\tCS\tSiteCode\t1\tSite\n" +
		"(0010,0010)\tLO\tPatientName\t1\tDICOM\n" +
		"(6000-601E,3000)\tox\tOverlayData\t1\tDICOM\n" +
		"(0009-o-FFFF,0010-u-00FF)\tLO\tPrivateCreator\t1\tPrivate\n" +
		"(FFFE,E000)\tna\tItem\t1\tDICOM\n" +
		"(0029,\"ACME 1.0\",10)\tSH\tScannerMode\t1\tPrivateTag\n"
	n, err := LoadDictionary(strings.NewReader(file), DCMTKDic)
	if err != nil {
		t.Fatal(err)
	}
	// ScannerMode once (the later line wins), OldThing, OverlayBits in 6001
	// and 6003, InternalOffsetToImage, SiteCode. Patient Name and Overlay
	// Data are the edition's, the item has no VR.
	if n != 6 {
		t.Errorf("LoadDictionary registered %d entries, want 6", n)
	}
	if e, ok := RegisteredPrivate("ACME 1.0", 0x0029, 0x10); !ok || e.VR != "SH" {
		t.Errorf("ScannerMode = %+v, %v; want SH, the later line", e, ok)
	}
	if e, ok := RegisteredPrivate("ACME 1.0", 0x0029, 0x11); !ok || !e.Retired || e.Keyword != "OldThing" {
		t.Errorf("OldThing = %+v, %v", e, ok)
	}
	for _, g := range []uint16{0x6001, 0x6003} {
		if _, ok := RegisteredPrivate("ACME OVL", g, 0x01); !ok {
			t.Errorf("(%04X,\"ACME OVL\",01) not registered", g)
		}
	}
	if _, ok := RegisteredPrivate("ACME OVL", 0x6002, 0x01); ok {
		t.Error("an even group was registered for a private creator")
	}
	if got := New(0x00E0, 0x1010).GetVR(); got != "CS" {
		t.Errorf("(00E0,1010) VR %q", got)
	}
	if got := New(0x0010, 0x0010).GetVR(); got != "PN" {
		t.Errorf("a dictionary file replaced the edition's Patient Name: VR %s", got)
	}

	for _, bad := range []string{
		"(0029,\"ACME\",10)\tLO\tX\n",
		"(0029,\"ACME\",10)\tQQ\tX\t1\n",
		"(0029,ACME,10)\tLO\tX\t1\n",
		"(0028,\"ACME\",10)\tLO\tX\t1\n",
		"(0029,\"ACME\",0010)\tLO\tX\t1\n",
		"(002G,0010)\tLO\tX\t1\n",
		"0029,0010\tLO\tX\t1\n",
	} {
		before := CountPrivateTags()
		if _, err := LoadDictionary(strings.NewReader("(0029,\"FINE\",20)\tLO\tFine\t1\n"+bad), DCMTKDic); err == nil || !strings.Contains(err.Error(), "line 2") {
			t.Errorf("%q: err = %v, want one naming line 2", bad, err)
		}
		if CountPrivateTags() != before {
			t.Errorf("%q: a file with a bad line registered its good one", bad)
		}
	}
}

// TestLoadDictionaryJSON reads the JSON format.
func TestLoadDictionaryJSON(t *testing.T) {
	resetRegistry(t)
	const file = `{
	  "private": [{"creator": "ACME 1.0", "group": "0029", "element": "10", "vr": "LO", "vm": "1",
	               "name": "Scanner Mode", "keyword": "ScannerMode", "safe": true}],
	  "public": [{"tag": "(00E0,1010)", "vr": "CS", "vm": "1", "name": "Site Code", "keyword": "SiteCode"},
	             {"tag": "(0010,0010)", "vr": "PN", "vm": "1", "name": "Patient Name", "keyword": "PatientName"},
	             {"tag": "00100020", "vr": "SH", "vm": "1", "name": "Id", "keyword": "Id", "override": true}]
	}`
	n, err := LoadDictionary(strings.NewReader(file), DictionaryJSON)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Errorf("registered %d, want 3 (Patient Name is the edition's)", n)
	}
	if e, ok := RegisteredPrivate("ACME 1.0", 0x0029, 0x10); !ok || !e.Safe {
		t.Errorf("private entry = %+v, %v", e, ok)
	}
	if got := New(0x0010, 0x0020).GetVR(); got != "SH" {
		t.Errorf("override not applied: VR %s", got)
	}

	for _, bad := range []string{
		`{"private": [{"creator": "A", "group": "0029", "element": "10", "vr": "LO", "vendor": "x"}]}`,
		`{"private": [{"creator": "A", "group": "0029", "element": "100", "vr": "LO"}]}`,
		`{"private": [{"creator": "A", "group": "0028", "element": "10", "vr": "LO"}]}`,
		`{"public": [{"tag": "(0029,1010)", "vr": "LO"}]}`,
		`{"public": [{"tag": "(00E0,2020)", "vr": "ZZ"}]}`,
		`{} {}`,
	} {
		if _, err := LoadDictionary(strings.NewReader(bad), DictionaryJSON); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

// TestLoadDCMTKOwnDictionaries loads the dictionaries DCMTK installs, every
// line of which must parse. It is skipped where DCMTK is not installed.
func TestLoadDCMTKOwnDictionaries(t *testing.T) {
	dir := ""
	for _, pattern := range []string{"/opt/homebrew/share/dcmtk*", "/usr/local/share/dcmtk*", "/usr/share/dcmtk*", "/usr/share/libdcmtk*"} {
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			if _, err := os.Stat(filepath.Join(m, "private.dic")); err == nil {
				dir = m
			}
		}
	}
	if dir == "" {
		t.Skip("DCMTK's dictionaries are not installed")
	}
	resetRegistry(t)
	for _, name := range []string{"private.dic", "dicom.dic", "diconde.dic"} {
		f, err := os.Open(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		n, err := LoadDictionary(f, DCMTKDic)
		_ = f.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: %d entries registered", name, n)
		if name == "private.dic" && n < 2000 {
			t.Errorf("private.dic gave only %d entries", n)
		}
	}
}
