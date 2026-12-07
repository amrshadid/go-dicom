package matching

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

var (
	tagRows          = tag.New(0x0028, 0x0010)
	tagSliceLocation = tag.New(0x0020, 0x1041)
	tagSPSDesc       = tag.New(0x0040, 0x0007)
	tagSPSStartTime  = tag.New(0x0040, 0x0003)
	tagReferencedSeq = tag.New(0x0008, 0x1110)
	tagRefSOPUID     = tag.New(0x0008, 0x1155)
)

// worklistEntry is a worklist entry with one scheduled step, and a few
// attributes of other VRs: a US, a sequence with a nested sequence.
func worklistEntry(t *testing.T, name, station, date string) *dataset.Dataset {
	t.Helper()
	ref := build(t, attr{tagRefSOPUID, dataelem.UI, "1.2.3.4"})
	step := withSequence(t, build(t,
		attr{tagStationAET, dataelem.AE, station},
		attr{tagSPSDate, dataelem.DA, date},
		attr{tagSPSStartTime, dataelem.TM, "093000"},
		attr{tagModality, dataelem.CS, "CT"},
		attr{tagSPSID, dataelem.SH, "SPS-" + station},
		attr{tagSPSDesc, dataelem.LO, "HEAD"},
	), tagReferencedSeq, ref)
	entry := build(t,
		attr{tagCharset, dataelem.CS, "ISO_IR 192"},
		attr{tagPatientName, dataelem.PN, name},
		attr{tagPatientID, dataelem.LO, "ID-" + station},
		attr{tagStudyDate, dataelem.DA, date},
	)
	if err := entry.Add(dataelem.NewDataElement(tagRows, dataelem.US, []uint16{512})); err != nil {
		t.Fatal(err)
	}
	return withSequence(t, entry, tagSPS, step)
}

// renderText is a data set as the text Attributes reads from it, one line per
// attribute, items indented: what two answers are compared by. Group lengths
// are left out, as ResponseFrom does not copy them.
func renderText(ds *dataset.Dataset, indent string) string {
	var b strings.Builder
	view := datasetAttributes(ds, nil)
	for _, elem := range ds.GetAll() {
		t, ok := elem.Tag()
		if !ok || t.IsGroupLength() {
			continue
		}
		if seq, ok := elem.GetValue().(*sequence.Sequence); ok {
			b.WriteString(indent + t.String() + " SQ\n")
			for i := 0; i < seq.Length(); i++ {
				if item, err := seq.Get(i); err == nil {
					if itemDS, ok := item.(*dataset.Dataset); ok {
						b.WriteString(renderText(itemDS, indent+"  "))
					}
				}
			}
			continue
		}
		value, _ := view.Value(t)
		b.WriteString(indent + t.String() + " " + attrmatch.TrimPadding(value) + "\n")
	}
	return b.String()
}

// TestResponseFromAgreesWithResponse: answered from a candidate's Attributes,
// a query gets the answer Response gives from the data set, over worklist
// entries and over pydicom's character set files when GODICOM_PYDICOM_DATA
// is set.
func TestResponseFromAgreesWithResponse(t *testing.T) {
	candidates := []*dataset.Dataset{
		worklistEntry(t, "DOE^JANE", "CT1", "20261201"),
		worklistEntry(t, "Buc^Jérôme", "MR1", "20261202"),
		worklistEntry(t, "Yamada^Tarou=山田^太郎", "CT2", "20261203"),
	}
	if dir := os.Getenv("GODICOM_PYDICOM_DATA"); dir != "" {
		names, _ := filepath.Glob(filepath.Join(dir, "..", "charset_files", "*.dcm"))
		for _, name := range names {
			candidates = append(candidates, corpusFile(t, filepath.Base(name)))
		}
	}

	stepQuery := build(t, attr{tagStationAET, dataelem.AE, "CT*"}, attr{tagSPSDate, dataelem.DA, ""},
		attr{tagSPSDesc, dataelem.LO, ""})
	queries := map[string]*dataset.Dataset{
		"patient keys": build(t, attr{tagPatientName, dataelem.PN, ""}, attr{tagPatientID, dataelem.LO, ""},
			attr{tagStudyDate, dataelem.DA, ""}, attr{tagRows, dataelem.US, ""},
			attr{tagSliceLocation, dataelem.DS, ""}),
		"step keys":    withSequence(t, build(t, attr{tagPatientName, dataelem.PN, ""}), tagSPS, stepQuery),
		"whole step":   withSequence(t, build(t, attr{tagPatientID, dataelem.LO, ""}), tagSPS, dataset.NewDataset()),
		"no item":      withSequence(t, build(t), tagSPS),
		"missing seq":  withSequence(t, build(t), tagOtherPatientIDsSeq),
		"latin-1 text": build(t, attr{tagPatientName, dataelem.PN, ""}),
	}
	for qname, query := range queries {
		for i, candidate := range candidates {
			opts := Options{}
			if qname == "latin-1 text" {
				opts.AnswerCharacterSet = []string{"ISO_IR 100"}
			}
			want, wantErr := Response(query, candidate, opts)
			got, gotErr := ResponseFrom(query, datasetAttributes(candidate, nil), opts)
			if (wantErr == nil) != (gotErr == nil) {
				t.Errorf("%s, candidate %d: Response error %v, ResponseFrom error %v", qname, i, wantErr, gotErr)
				continue
			}
			if wantErr != nil {
				continue
			}
			if w, g := renderText(want, ""), renderText(got, ""); w != g {
				t.Errorf("%s, candidate %d:\nResponse:\n%s\nResponseFrom:\n%s", qname, i, w, g)
			}
		}
	}
}

// listless is Attributes that cannot list its attributes.
type listless struct{ Attributes }

func TestResponseFromWithoutALister(t *testing.T) {
	candidate := worklistEntry(t, "DOE^JANE", "CT1", "20261201")
	query := withSequence(t, build(t), tagSPS)
	got, err := ResponseFrom(query, wrapItems{datasetAttributes(candidate, nil)}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	seq, err := got.GetSequence(tagSPS)
	if err != nil || seq.Length() != 1 {
		t.Fatalf("got %v, %v; want one item", seq, err)
	}
	item, _ := seq.Get(0)
	if n := len(item.(*dataset.Dataset).GetAll()); n != 0 {
		t.Errorf("an item that cannot list its attributes was answered with %d", n)
	}
}

// wrapItems hides the lister of each item.
type wrapItems struct{ Attributes }

func (w wrapItems) Items(t tag.Tag) []Attributes {
	var out []Attributes
	for _, item := range w.Attributes.Items(t) {
		out = append(out, listless{item})
	}
	return out
}

func TestResponseFromReadsNumbers(t *testing.T) {
	query := build(t, attr{tagRows, dataelem.US, ""})
	got, err := ResponseFrom(query, textOnly{tagRows: "512"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	elem, _ := got.Get(tagRows)
	if raw, ok := elem.Bytes(); !ok || len(raw) != 2 || raw[0] != 0x00 || raw[1] != 0x02 {
		t.Errorf("Rows 512 answered as % x", raw)
	}
	got, err = ResponseFrom(query, textOnly{tagRows: "many"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if elem, _ := got.Get(tagRows); elem == nil {
		t.Error("an unreadable number dropped the key")
	} else if raw, _ := elem.Bytes(); len(raw) != 0 {
		t.Errorf("an unreadable number was answered as % x", raw)
	}
}

// textOnly is a candidate of text values and no sequences.
type textOnly map[tag.Tag]string

func (c textOnly) Value(t tag.Tag) (string, bool) { v, ok := c[t]; return v, ok }
func (c textOnly) Items(tag.Tag) []Attributes     { return nil }
