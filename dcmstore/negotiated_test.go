package dcmstore_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/dcmstore"
	"github.com/amrshadid/go-dicom/dicomweb"
	"github.com/amrshadid/go-dicom/network"
	"github.com/amrshadid/go-dicom/tag"
)

var _ dicomweb.MatchingBackend = (*dcmstore.Store)(nil)

var (
	tagQRLevel         = tag.New(0x0008, 0x0052)
	tagPatientNameKey  = tag.New(0x0010, 0x0010)
	tagModalitiesInStd = tag.New(0x0008, 0x0061)
	tagStudyDateKey    = tag.New(0x0008, 0x0020)
	tagStudyTimeKey    = tag.New(0x0008, 0x0030)
	tagTimezoneKey     = tag.New(0x0008, 0x0201)
)

// negotiatedStore holds four studies: Jérôme's at 03:00 on July 6 2006 in
// UTC-0500, a CT and PT study, a CT study and an MR study.
func negotiatedStore(t *testing.T) *dcmstore.Store {
	t.Helper()
	store, err := dcmstore.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	add := func(name, study, series, sop, modality, date, clock, zone string) {
		ds := dataset.NewDataset()
		for _, a := range []struct {
			t     tag.Tag
			vr    dataelem.VR
			value string
		}{
			{tag.New(0x0008, 0x0005), dataelem.CS, "ISO_IR 192"},
			{tag.New(0x0008, 0x0016), dataelem.UI, "1.2.840.10008.5.1.4.1.1.2"},
			{tag.New(0x0008, 0x0018), dataelem.UI, sop},
			{tagPatientNameKey, dataelem.PN, name},
			{tag.New(0x0010, 0x0020), dataelem.LO, "ID-" + study},
			{tagStudyUID, dataelem.UI, study},
			{tag.New(0x0020, 0x000E), dataelem.UI, series},
			{tag.New(0x0008, 0x0060), dataelem.CS, modality},
			{tagStudyDateKey, dataelem.DA, date},
			{tagStudyTimeKey, dataelem.TM, clock},
			{tagTimezoneKey, dataelem.SH, zone},
		} {
			if a.value != "" {
				_ = ds.Add(dataelem.NewDataElement(a.t, a.vr, a.value))
			}
		}
		if _, err := store.Store(context.Background(), ds); err != nil {
			t.Fatal(err)
		}
	}
	add("JÉRÔME^Pierre", "1.9.1", "1.9.1.1", "1.9.1.1.1", "CT", "20060706", "0300", "-0500")
	add("DOE^JOHN", "1.9.2", "1.9.2.1", "1.9.2.1.1", "CT", "20060801", "1200", "")
	add("DOE^JOHN", "1.9.2", "1.9.2.2", "1.9.2.2.1", "PT", "20060801", "1200", "")
	add("ROE^RICHARD", "1.9.3", "1.9.3.1", "1.9.3.1.1", "CT", "20060901", "1200", "")
	add("POE^EDGAR", "1.9.4", "1.9.4.1", "1.9.4.1.1", "MR", "20061001", "1200", "")
	return store
}

// findStudies runs a STUDY level C-FIND through the Handler, on an
// association that agreed agreed, and returns the studies found.
func findStudies(t *testing.T, store *dcmstore.Store, agreed network.QueryExtendedNegotiation,
	keys ...[3]string) []string {
	t.Helper()
	identifier := dataset.NewDataset()
	_ = identifier.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0005), dataelem.CS, "ISO_IR 192"))
	_ = identifier.Add(dataelem.NewDataElement(tagQRLevel, dataelem.CS, "STUDY"))
	_ = identifier.Add(dataelem.NewDataElement(tagStudyUID, dataelem.UI, ""))
	for _, k := range keys {
		var tg tag.Tag
		switch k[0] {
		case "PatientName":
			tg = tagPatientNameKey
		case "ModalitiesInStudy":
			tg = tagModalitiesInStd
		case "StudyDate":
			tg = tagStudyDateKey
		case "StudyTime":
			tg = tagStudyTimeKey
		case "TimezoneOffsetFromUTC":
			tg = tagTimezoneKey
		}
		_ = identifier.Add(dataelem.NewDataElement(tg, dataelem.VR(k[1]), k[2]))
	}
	responses, err := dcmstore.NewHandler(store).HandleCFind(context.Background(), &network.CFindRequest{
		AffectedSOPClass:    network.StudyRootQueryRetrieveFind,
		DataSet:             identifier,
		ExtendedNegotiation: agreed.Encode(),
	})
	if err != nil {
		t.Fatal(err)
	}
	var studies []string
	for _, r := range responses {
		if r.Status != network.StatusPending {
			t.Fatalf("status 0x%04X", r.Status)
		}
		elem, _ := r.DataSet.Get(tagStudyUID)
		studies = append(studies, valueOf(elem))
	}
	sort.Strings(studies)
	return studies
}

func TestQueryNegotiationAgreesToWhatTheStoreApplies(t *testing.T) {
	q := dcmstore.QueryNegotiation()
	if !q.RelationalQueries || !q.CombinedDateTime || !q.FuzzyNames || !q.TimezoneAdjustment ||
		!q.EnhancedConversion || !q.EmptyValueMatching || !q.MultipleValueMatching {
		t.Errorf("QueryNegotiation = %+v", q)
	}
	if r := dcmstore.RetrieveNegotiation(); !r.RelationalRetrieval || !r.EnhancedConversion {
		t.Errorf("RetrieveNegotiation = %+v", r)
	}
}

func TestTheHandlerAppliesWhatWasAgreed(t *testing.T) {
	store := negotiatedStore(t)
	fuzzy := network.QueryExtendedNegotiation{FuzzyNames: true}
	for _, c := range []struct {
		name   string
		agreed network.QueryExtendedNegotiation
		keys   [][3]string
		want   string
	}{
		{"fuzzy: accents", fuzzy, [][3]string{{"PatientName", "PN", "jerome"}}, "1.9.1"},
		{"fuzzy: swapped", fuzzy, [][3]string{{"PatientName", "PN", "Pierre^Jerome"}}, "1.9.1"},
		{"not agreed", network.QueryExtendedNegotiation{}, [][3]string{{"PatientName", "PN", "jerome"}}, ""},
		{"multiple values: every one", network.QueryExtendedNegotiation{MultipleValueMatching: true},
			[][3]string{{"ModalitiesInStudy", "CS", `CT\PT`}}, "1.9.2"},
		{"multiple values not agreed: any one", network.QueryExtendedNegotiation{},
			[][3]string{{"ModalitiesInStudy", "CS", `CT\PT`}}, "1.9.1,1.9.2,1.9.3"},
		{"combined", network.QueryExtendedNegotiation{CombinedDateTime: true},
			[][3]string{{"StudyDate", "DA", "20060705-20060707"}, {"StudyTime", "TM", "1000-1800"}}, "1.9.1"},
		{"not combined", network.QueryExtendedNegotiation{},
			[][3]string{{"StudyDate", "DA", "20060705-20060707"}, {"StudyTime", "TM", "1000-1800"}}, ""},
		// 03:00 at -0500 is 09:00 in +0100: before 10:00, so not found ...
		{"timezone", network.QueryExtendedNegotiation{CombinedDateTime: true, TimezoneAdjustment: true},
			[][3]string{{"StudyDate", "DA", "20060706-20060706"}, {"StudyTime", "TM", "1000-1800"},
				{"TimezoneOffsetFromUTC", "SH", "+0100"}}, ""},
		// ... and within 08:00 to 10:00.
		{"timezone, the window moved", network.QueryExtendedNegotiation{CombinedDateTime: true, TimezoneAdjustment: true},
			[][3]string{{"StudyDate", "DA", "20060706-20060706"}, {"StudyTime", "TM", "0800-1000"},
				{"TimezoneOffsetFromUTC", "SH", "+0100"}}, "1.9.1"},
	} {
		if got := strings.Join(findStudies(t, store, c.agreed, c.keys...), ","); got != c.want {
			t.Errorf("%s: found %q, want %q", c.name, got, c.want)
		}
	}
}

// TestQIDOFuzzyMatchingOverTheStore: a search with fuzzymatching=true finds
// Jérôme by jerome, with no Warning, and without it does not.
func TestQIDOFuzzyMatchingOverTheStore(t *testing.T) {
	service := httptest.NewServer(dicomweb.NewServer(negotiatedStore(t)))
	defer service.Close()
	for _, c := range []struct {
		query string
		found bool
	}{
		{"PatientName=jerome&fuzzymatching=true", true},
		{"PatientName=Pierre%5EJerome&fuzzymatching=true", true},
		{"PatientName=jerome", false},
		{"ModalitiesInStudy=CT%5CPT&multiplevaluematching=true", true},
	} {
		response, err := http.Get(service.URL + "/studies?" + c.query)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if w := response.Header.Get("Warning"); w != "" {
			t.Errorf("%s: Warning %q", c.query, w)
		}
		// A search with no match is 200 and [] (PS3.18 10.6.3, CP-2473).
		if response.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want 200", c.query, response.StatusCode)
		}
		found := strings.TrimSpace(string(body)) != "[]"
		if found != c.found {
			t.Errorf("%s: status %d, want found %v: %s", c.query, response.StatusCode, c.found, body)
		}
	}
	// Multiple value matching finds only the study with both.
	response, err := http.Get(service.URL + "/studies?ModalitiesInStudy=CT%5CPT&multiplevaluematching=true")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if !strings.Contains(string(body), "1.9.2") || strings.Contains(string(body), "1.9.1\"") ||
		strings.Contains(string(body), "1.9.3") {
		t.Errorf("CT\\PT under multiplevaluematching: %s", body)
	}
}
