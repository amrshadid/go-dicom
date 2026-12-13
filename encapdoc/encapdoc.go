package encapdoc

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/amrshadid/go-dicom/codes"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/derive"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/valuerep"
)

// Kind is a kind of encapsulated document.
type Kind int

const (
	// PDF is an Encapsulated PDF (PS3.3 A.45.1).
	PDF Kind = iota + 1
	// CDA is an HL7 Clinical Document Architecture document (A.45.2).
	CDA
	// STL is a binary STL mesh (A.85.1).
	STL
	// OBJ is a Wavefront OBJ mesh (A.85.2).
	OBJ
	// MTL is the material library of an OBJ (A.85.3).
	MTL
)

// The SOP classes of the five kinds.
const (
	EncapsulatedPDFStorage = "1.2.840.10008.5.1.4.1.1.104.1"
	EncapsulatedCDAStorage = "1.2.840.10008.5.1.4.1.1.104.2"
	EncapsulatedSTLStorage = "1.2.840.10008.5.1.4.1.1.104.3"
	EncapsulatedOBJStorage = "1.2.840.10008.5.1.4.1.1.104.4"
	EncapsulatedMTLStorage = "1.2.840.10008.5.1.4.1.1.104.5"
)

var kinds = map[Kind]struct {
	name, class, mime, modality, extension string
}{
	PDF: {"PDF", EncapsulatedPDFStorage, "application/pdf", "DOC", ".pdf"},
	CDA: {"CDA", EncapsulatedCDAStorage, "text/XML", "DOC", ".xml"},
	STL: {"STL", EncapsulatedSTLStorage, "model/stl", "M3D", ".stl"},
	OBJ: {"OBJ", EncapsulatedOBJStorage, "model/obj", "M3D", ".obj"},
	MTL: {"MTL", EncapsulatedMTLStorage, "model/mtl", "M3D", ".mtl"},
}

// String is the name of the kind: "PDF", "CDA", "STL", "OBJ" or "MTL".
func (k Kind) String() string {
	if v, ok := kinds[k]; ok {
		return v.name
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// SOPClassUID is the SOP class of the kind, empty for a Kind that is none.
func (k Kind) SOPClassUID() string { return kinds[k].class }

// MIMEType is the MIME Type (0042,0012) of the kind.
func (k Kind) MIMEType() string { return kinds[k].mime }

// Extension is the file extension of a document of the kind, with its dot.
func (k Kind) Extension() string { return kinds[k].extension }

// KindOf is the kind of a SOP class, and whether it is one of the five.
func KindOf(sopClass string) (Kind, bool) {
	for k, v := range kinds {
		if v.class == sopClass {
			return k, true
		}
	}
	return 0, false
}

// ParseKind is the kind named by a word: pdf, cda, stl, obj or mtl, in any
// case.
func ParseKind(name string) (Kind, bool) {
	for k, v := range kinds {
		if strings.EqualFold(v.name, name) {
			return k, true
		}
	}
	return 0, false
}

// Options say what New makes.
type Options struct {
	// Options is what derive.New is given with sources, or derive.NewStandalone
	// without: the series, the equipment, the UID root, the clock. SOPClassUID
	// and Modality are set from the kind. Equipment is required for STL, OBJ
	// and MTL (Enhanced General Equipment is mandatory there, PS3.3 A.85) and
	// with sources; for a PDF or CDA with no source it is optional.
	derive.Options

	// Patient is the Patient and Study attributes of an object with no
	// source; see derive.NewStandalone.
	Patient *dataset.Dataset

	// Title is Document Title (0042,0010). It is left empty when not given.
	Title string

	// BurnedInAnnotation is Burned In Annotation (0028,0301), "YES" or "NO",
	// Type 1: whether the document names the patient and date (a CDA's XML,
	// a PDF's text) or, for a model, carries identifying text embossed on it.
	// There is no default.
	BurnedInAnnotation string

	// FrameOfReferenceUID is the Frame of Reference of an STL or OBJ, the
	// origin and axes its vertices are in (PS3.3 C.7.4.1). It is required for
	// those two, unless CopyFrameOfReference takes it from a source; the
	// writer never makes one up, since a mesh in no one's space is not
	// placed. An MTL has none.
	FrameOfReferenceUID string

	// MeasurementUnits are the units of distance of a model (PS3.3 C.35.1),
	// millimeters (UCUM "mm") when nil.
	MeasurementUnits *codes.Code

	// References are the instances the document refers to, which go in
	// Common Instance Reference: an OBJ's MTL, the MTL's texture images.
	References []derive.InstanceRef

	// ConversionType is Conversion Type (0008,0064) of the SC Equipment of a
	// PDF or CDA, "WSD" when empty.
	ConversionType string
}

// New makes the data set of a document of the kind from the bytes of the
// document. The bytes are checked to be what the kind says (see Detect), and
// a document that is not is refused with the reason, rather than put in an
// object that says it is.
//
// Without sources the object has no source to derive from and gets a new
// identity (derive.NewStandalone); with them it joins their patient and study
// and has them in Source Instance Sequence.
func New(kind Kind, doc []byte, sources []*dataset.Dataset, opts Options) (*dataset.Dataset, error) {
	info, ok := kinds[kind]
	if !ok {
		return nil, fmt.Errorf("encapdoc: %v is not a kind of document", kind)
	}
	if uint64(len(doc)) >= 0xFFFFFFFE {
		return nil, fmt.Errorf("encapdoc: %d bytes is more than an element holds", len(doc))
	}
	meta, err := check(kind, doc)
	if err != nil {
		return nil, err
	}
	burned := strings.ToUpper(strings.TrimSpace(opts.BurnedInAnnotation))
	if burned != "YES" && burned != "NO" {
		return nil, fmt.Errorf("encapdoc: BurnedInAnnotation %q: YES or NO, and there is no default", opts.BurnedInAnnotation)
	}
	if opts.Title != "" {
		if err := valuerep.ValidateValue("ST", opts.Title); err != nil {
			return nil, fmt.Errorf("encapdoc: Title: %v", err)
		}
	}
	threeD := info.modality == "M3D"
	frameOfReference := kind == STL || kind == OBJ
	if frameOfReference {
		f := opts.FrameOfReferenceUID
		switch {
		case f != "" && opts.CopyFrameOfReference:
			return nil, errors.New("encapdoc: FrameOfReferenceUID and CopyFrameOfReference both given; one of them says which frame of reference")
		case f != "":
			if !uid.New(f).IsValid() {
				return nil, fmt.Errorf("encapdoc: FrameOfReferenceUID %q is not a UID", f)
			}
		case !opts.CopyFrameOfReference || len(sources) == 0:
			return nil, fmt.Errorf("encapdoc: an %s lies in a frame of reference (PS3.3 C.7.4.1) and none was given: set FrameOfReferenceUID, or CopyFrameOfReference with a source that has one; the writer does not invent one", info.name)
		}
	} else if opts.FrameOfReferenceUID != "" {
		return nil, fmt.Errorf("encapdoc: a %s has no frame of reference", info.name)
	}
	if threeD && strings.TrimSpace(opts.Equipment.Manufacturer) == "" {
		return nil, fmt.Errorf("encapdoc: Equipment is required for a %s: Enhanced General Equipment is mandatory in its IOD (PS3.3 A.85)", info.name)
	}

	o := opts.Options
	o.SOPClassUID = info.class
	o.Modality = info.modality
	o.CopyFrameOfReference = frameOfReference && opts.CopyFrameOfReference
	var ds *dataset.Dataset
	if len(sources) > 0 {
		ds, err = derive.New(sources, o)
	} else {
		ds, err = derive.NewStandalone(opts.Patient, o)
	}
	if err != nil {
		return nil, err
	}
	if frameOfReference && opts.FrameOfReferenceUID != "" {
		setText(ds, tag.New(0x0020, 0x0052), dataelem.UI, opts.FrameOfReferenceUID)
		// Position Reference Indicator, Type 2 of Frame of Reference.
		_ = ds.Add(dataelem.NewDataElement(tag.New(0x0020, 0x1040), dataelem.LO, []byte{}))
	}
	if len(sources) == 0 {
		setText(ds, tag.New(0x0020, 0x0011), dataelem.IS, "1") // Series Number, Type 1 here
	} else if opts.Series.Number == 0 {
		setText(ds, tag.New(0x0020, 0x0011), dataelem.IS, "1")
	}
	setText(ds, tag.New(0x0020, 0x0013), dataelem.IS, "1") // Instance Number, Type 1
	setText(ds, tag.New(0x0028, 0x0301), dataelem.CS, burned)
	setText(ds, tag.New(0x0042, 0x0010), dataelem.ST, opts.Title)                             // Document Title, Type 2
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x002A), dataelem.DT, []byte{}))       // Acquisition DateTime, Type 2
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA043), dataelem.SQ, sequence.New())) // Concept Name Code Sequence, Type 2
	if kind == CDA {
		setText(ds, tag.New(0x0040, 0xE001), dataelem.ST, meta.instanceIdentifier)
	}
	setText(ds, tag.New(0x0042, 0x0012), dataelem.LO, info.mime)
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0042, 0x0011), dataelem.OB, compress.PadToEven(doc)))
	// The value is padded to an even length; the document's own length is
	// what a reader cuts it back to (PS3.3 C.24.2).
	length := make([]byte, 4)
	binary.LittleEndian.PutUint32(length, uint32(len(doc)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0042, 0x0015), dataelem.UL, length))
	if len(sources) > 0 {
		refs, err := derive.RefsOf(sources)
		if err != nil {
			return nil, err
		}
		items := make([]*dataset.Dataset, len(refs))
		for i, r := range refs {
			items[i] = derive.SourceImageItem(derive.InstanceRef{SOPClassUID: r.SOPClassUID, SOPInstanceUID: r.SOPInstanceUID}, codes.Code{})
		}
		if err := ds.SetSequence(tag.New(0x0042, 0x0013), items...); err != nil {
			return nil, err
		}
	}
	if threeD {
		units := codes.Code{Value: "mm", SchemeDesignator: "UCUM", Meaning: "millimeter"}
		if opts.MeasurementUnits != nil {
			units = *opts.MeasurementUnits
		}
		if err := ds.SetSequence(tag.New(0x0040, 0x08EA), dataset.CodeItem(units)); err != nil {
			return nil, err
		}
	} else {
		// SC Equipment, Conversion Type, Type 1 (PS3.3 C.8.6.1).
		conversion := opts.ConversionType
		if conversion == "" {
			conversion = "WSD"
		}
		switch conversion {
		case "WSD", "DV", "DI", "DF", "SD", "SI":
		default:
			return nil, fmt.Errorf("encapdoc: ConversionType %q; WSD, DV, DI, DF, SD or SI", conversion)
		}
		setText(ds, tag.New(0x0008, 0x0064), dataelem.CS, conversion)
	}
	// Common Instance Reference is a module of the 3D IODs, required when the
	// object refers to other instances, and the instances it was derived from
	// are such (PS3.3 A.85, C.12.2).
	references := opts.References
	if threeD && len(sources) > 0 {
		refs, err := derive.RefsOf(sources)
		if err != nil {
			return nil, err
		}
		for i := range refs {
			refs[i].Frames, refs[i].Segments = nil, nil
		}
		references = append(refs, references...)
	}
	if len(references) > 0 {
		if err := derive.AddCommonInstanceReference(ds, references); err != nil {
			return nil, err
		}
	}
	ds.SetTransferSyntaxUID(compress.ExplicitVRLittleEndian)
	return ds, nil
}

// docMeta is what the check of a document finds out about it.
type docMeta struct {
	instanceIdentifier string
}

// Detect says which kind of document the bytes are, by their content: a PDF by
// its header, a CDA by an XML root of ClinicalDocument in urn:hl7-org:v3, an
// STL by the size a binary STL has for its triangle count, an OBJ by its
// vertex lines and an MTL by its material definitions. It is the check New
// makes, and fails with the reason for each kind when none of them fits.
func Detect(doc []byte) (Kind, error) {
	var reasons []string
	for _, k := range []Kind{PDF, CDA, STL, MTL, OBJ} {
		if _, err := check(k, doc); err == nil {
			return k, nil
		} else {
			reasons = append(reasons, err.Error())
		}
	}
	return 0, fmt.Errorf("encapdoc: not a PDF, CDA, STL, OBJ or MTL: %s", strings.Join(reasons, "; "))
}

// check holds the document to its kind.
func check(kind Kind, doc []byte) (docMeta, error) {
	var m docMeta
	switch kind {
	case PDF:
		if !bytes.HasPrefix(doc, []byte("%PDF-")) {
			return m, errors.New("not a PDF: it does not begin with %PDF-")
		}
	case CDA:
		id, err := checkCDA(doc)
		if err != nil {
			return m, fmt.Errorf("not a CDA: %w", err)
		}
		m.instanceIdentifier = id
	case STL:
		binaryOK := false
		if len(doc) >= 84 {
			triangles := uint64(binary.LittleEndian.Uint32(doc[80:]))
			binaryOK = uint64(len(doc)) == 84+50*triangles
		}
		if !binaryOK {
			if bytes.HasPrefix(bytes.TrimLeft(doc, " \t\r\n"), []byte("solid")) && isText(doc) {
				return m, errors.New("an ASCII STL: the Encapsulated STL IOD holds a binary STL byte stream (PS3.3 A.85.1.4), so convert it to binary first")
			}
			if len(doc) < 84 {
				return m, errors.New("not a binary STL: shorter than its 84-byte header")
			}
			return m, fmt.Errorf("not a binary STL: %d triangles make %d bytes, and the file has %d",
				binary.LittleEndian.Uint32(doc[80:]), 84+50*uint64(binary.LittleEndian.Uint32(doc[80:])), len(doc))
		}
	case OBJ:
		if err := checkText(doc, "OBJ"); err != nil {
			return m, err
		}
		if !hasLine(doc, "v ") {
			return m, errors.New("not an OBJ: it has no vertex line (v x y z)")
		}
	case MTL:
		if err := checkText(doc, "MTL"); err != nil {
			return m, err
		}
		if !hasLine(doc, "newmtl ") {
			return m, errors.New("not an MTL: it defines no material (newmtl)")
		}
	default:
		return m, fmt.Errorf("%v is not a kind of document", kind)
	}
	return m, nil
}

// isText says the bytes are ASCII text, a NUL or a byte above 0x7F being
// neither.
func isText(b []byte) bool {
	for _, c := range b {
		if c == 0 || c > 0x7F {
			return false
		}
	}
	return true
}

func checkText(doc []byte, what string) error {
	for i, c := range doc {
		if c == 0 || c > 0x7F {
			return fmt.Errorf("not an ASCII %s: byte %d is 0x%02X (the IOD holds an ASCII byte stream, PS3.3 A.85)", what, i, c)
		}
	}
	return nil
}

// hasLine reports whether a line of the text starts with the prefix, after
// any leading blanks.
func hasLine(doc []byte, prefix string) bool {
	for _, line := range bytes.Split(doc, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte(prefix)) {
			return true
		}
	}
	return false
}

// checkCDA reads the XML: it must be well formed to its end, its root must
// be ClinicalDocument in urn:hl7-org:v3, and the id of the document, root and
// extension, is returned as the HL7 Instance Identifier has it, root^extension
// (PS3.3 C.24.2.1).
func checkCDA(doc []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(doc))
	d.Strict = true
	depth, seenRoot := 0, false
	identifier := ""
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("not well-formed XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if !seenRoot {
				seenRoot = true
				if t.Name.Local != "ClinicalDocument" || t.Name.Space != "urn:hl7-org:v3" {
					return "", fmt.Errorf("the root is {%s}%s, not {urn:hl7-org:v3}ClinicalDocument", t.Name.Space, t.Name.Local)
				}
			} else if depth == 1 && t.Name.Local == "id" && identifier == "" {
				var root, ext string
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "root":
						root = a.Value
					case "extension":
						ext = a.Value
					}
				}
				if root != "" {
					identifier = root
					if ext != "" {
						identifier += "^" + ext
					}
				}
			}
			depth++
		case xml.EndElement:
			depth--
		}
	}
	if !seenRoot {
		return "", errors.New("it has no root element")
	}
	return identifier, nil
}

func setText(ds *dataset.Dataset, t tag.Tag, vr dataelem.VR, value string) {
	b := []byte(value)
	if len(b)%2 == 1 {
		if vr == dataelem.UI {
			b = append(b, 0)
		} else {
			b = append(b, ' ')
		}
	}
	ds.Remove(t)
	_ = ds.Add(dataelem.NewDataElement(t, vr, b))
}
