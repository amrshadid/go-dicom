package encapdoc

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/tag"
)

// ErrNotEncapsulatedDocument is returned by Extract and Read for a data set
// whose SOP class is none of the five encapsulated document classes.
var ErrNotEncapsulatedDocument = errors.New("encapdoc: not an encapsulated document")

// Info is what an encapsulated document data set says about the document.
type Info struct {
	Kind Kind
	// SOPClassUID is the SOP class of the data set.
	SOPClassUID string
	// MIME is MIME Type (0042,0012) as written, which may differ from the
	// kind's usual type; Title is Document Title (0042,0010).
	MIME, Title string
	// HL7InstanceIdentifier is (0040,E001), of a CDA: root^extension.
	HL7InstanceIdentifier string
	// FrameOfReferenceUID is (0020,0052), of an STL or OBJ.
	FrameOfReferenceUID string
	// LengthKnown is true when the document was cut to Encapsulated Document
	// Length (0042,0015). When it is false the length is not known: the
	// bytes returned are the value as stored, or with one pad byte removed
	// where the format says where the document ends (see Extract).
	LengthKnown bool
	// Length is the size of the document in bytes.
	Length int
	// References are the instances of Common Instance Reference, in order:
	// the MTL of an OBJ and the textures of the MTL, where the writer gave
	// them. Their Study UID is the document's when the series is listed
	// under the study of the document.
	References []derive.InstanceRef
	// SourceInstances are the instances of Source Instance Sequence
	// (0042,0013) that the document was derived from.
	SourceInstances []derive.InstanceRef
	// Issues are what is wrong with the data set, found while reading; Extract
	// is lenient.
	Issues []string
}

var (
	tagDocument = tag.New(0x0042, 0x0011)
	tagLength   = tag.New(0x0042, 0x0015)
)

// Extract returns the document bytes of an encapsulated document data set,
// and what the data set says about it.
//
// The bytes are cut to Encapsulated Document Length (0042,0015) when the data
// set has it. When it does not (older files), the value is padded to an even
// length and the document's own length is not known. Then one trailing pad
// byte (0x00, or 0x20) is removed only when the format itself says where the
// document ends: the PDF's last line is %%EOF, the CDA's last tag closes its
// root element. Otherwise the bytes are returned as they are stored and
// Info.LengthKnown is false. A cut that would change the document is never
// made silently, and a length longer than the value is reported in
// Info.Issues and the value returned whole.
//
// It returns an error wrapping ErrNotEncapsulatedDocument for another SOP
// class, and an error for a data set with no Encapsulated Document.
func Extract(ds *dataset.Dataset) ([]byte, *Info, error) {
	info := &Info{SOPClassUID: ds.TextOrEmpty(tag.New(0x0008, 0x0016))}
	kind, ok := KindOf(info.SOPClassUID)
	if !ok {
		return nil, nil, fmt.Errorf("%w: SOP class %q", ErrNotEncapsulatedDocument, info.SOPClassUID)
	}
	info.Kind = kind
	info.MIME = ds.TextOrEmpty(tag.New(0x0042, 0x0012))
	info.Title = ds.TextOrEmpty(tag.New(0x0042, 0x0010))
	info.HL7InstanceIdentifier = ds.TextOrEmpty(tag.New(0x0040, 0xE001))
	info.FrameOfReferenceUID = ds.TextOrEmpty(tag.New(0x0020, 0x0052))
	if info.MIME != "" && info.MIME != kind.MIMEType() {
		info.Issues = append(info.Issues, fmt.Sprintf("(0042,0012) MIME Type is %q, a %s has %q", info.MIME, kind, kind.MIMEType()))
	}
	for _, item := range ds.Items(tag.New(0x0042, 0x0013)) {
		info.SourceInstances = append(info.SourceInstances, derive.InstanceRef{
			SOPClassUID:    item.TextOrEmpty(tag.New(0x0008, 0x1150)),
			SOPInstanceUID: item.TextOrEmpty(tag.New(0x0008, 0x1155)),
		})
	}
	info.References = commonReferences(ds)

	elem, ok := ds.Get(tagDocument)
	if !ok {
		return nil, info, errors.New("encapdoc: the data set has no Encapsulated Document (0042,0011)")
	}
	raw, ok := elem.Bytes()
	if !ok {
		return nil, info, errors.New("encapdoc: the Encapsulated Document has no bytes to read")
	}
	if lengths := ds.Ints(tagLength); len(lengths) > 0 {
		n := lengths[0]
		if n < 0 || n > len(raw) {
			info.Issues = append(info.Issues, fmt.Sprintf("(0042,0015) Encapsulated Document Length is %d and the document holds %d bytes; the value is returned whole", n, len(raw)))
			info.Length = len(raw)
			return raw, info, nil
		}
		if len(raw)-n > 1 {
			info.Issues = append(info.Issues, fmt.Sprintf("(0042,0015) Encapsulated Document Length is %d, %d bytes short of the value", n, len(raw)-n))
		}
		info.LengthKnown = true
		info.Length = n
		return raw[:n], info, nil
	}
	doc := trimByFormat(kind, raw)
	info.Length = len(doc)
	return doc, info, nil
}

// trimByFormat removes the one pad byte of a value of unknown length, when it
// is a NUL or a space after an end the format shows.
func trimByFormat(kind Kind, raw []byte) []byte {
	if len(raw) == 0 || len(raw)%2 != 0 {
		return raw
	}
	last := raw[len(raw)-1]
	if last != 0x00 && last != 0x20 {
		return raw
	}
	body := raw[:len(raw)-1]
	tail := bytes.TrimRight(body, " \t\r\n\x00")
	switch kind {
	case PDF:
		if bytes.HasSuffix(tail, []byte("%%EOF")) {
			return body
		}
	case CDA:
		if bytes.HasSuffix(tail, []byte("</ClinicalDocument>")) || bytes.HasSuffix(tail, []byte(":ClinicalDocument>")) {
			return body
		}
	}
	return raw
}

// commonReferences reads Common Instance Reference (PS3.3 C.12.2): the
// Referenced Series Sequence of the document's own study and the Studies
// Containing Other Referenced Instances Sequence.
func commonReferences(ds *dataset.Dataset) []derive.InstanceRef {
	var out []derive.InstanceRef
	own := ds.TextOrEmpty(tag.New(0x0020, 0x000D))
	series := func(study string, items []*dataset.Dataset) {
		for _, s := range items {
			seriesUID := s.TextOrEmpty(tag.New(0x0020, 0x000E))
			for _, inst := range s.Items(tag.New(0x0008, 0x114A)) {
				out = append(out, derive.InstanceRef{
					StudyUID: study, SeriesUID: seriesUID,
					SOPClassUID:    inst.TextOrEmpty(tag.New(0x0008, 0x1150)),
					SOPInstanceUID: inst.TextOrEmpty(tag.New(0x0008, 0x1155)),
				})
			}
		}
	}
	series(own, ds.Items(tag.New(0x0008, 0x1115)))
	for _, st := range ds.Items(tag.New(0x0008, 0x1200)) {
		series(st.TextOrEmpty(tag.New(0x0020, 0x000D)), st.Items(tag.New(0x0008, 0x1115)))
	}
	return out
}
