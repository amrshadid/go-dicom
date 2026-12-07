package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/amrshadid/go-dicom/capture"
	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	vrfacts "github.com/amrshadid/go-dicom/internal/vr"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/valuerep"
)

// SOP classes create writes, and the syntaxes it writes them in.
const (
	secondaryCaptureClass = capture.SecondaryCaptureImage
	encapsulatedPDFClass  = "1.2.840.10008.5.1.4.1.1.104.1"
	explicitLittleEndian  = compress.ExplicitVRLittleEndian
	jpegBaselineSyntax    = compress.JPEGBaseline
)

// createFromJSON reads DICOM JSON: one object, or an array of them, as a
// DICOMweb metadata response holds a study. Each object is a data set with the
// reader the DICOMweb client uses (Dataset.FromDICOMJSON). A value held at a
// BulkDataURI is read from the local file it names, within bulkDir (default:
// the directory of the JSON file).
func createFromJSON(path, syntax, bulkDir string) ([]*created, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bulkDir == "" {
		bulkDir = filepath.Dir(path)
	}
	text := bytes.TrimSpace(data)
	objects := []json.RawMessage{text}
	if len(text) > 0 && text[0] == '[' {
		objects = nil
		if err := json.Unmarshal(text, &objects); err != nil {
			return nil, fmt.Errorf("not DICOM JSON: %w", err)
		}
		if len(objects) == 0 {
			return nil, errors.New("the array holds no objects")
		}
	}
	made := make([]*created, 0, len(objects))
	for i, object := range objects {
		c, err := createObjectFromJSON(object, syntax, bulkDir)
		if err != nil {
			if len(objects) > 1 {
				return nil, fmt.Errorf("object %d of %d: %w", i+1, len(objects), err)
			}
			return nil, err
		}
		made = append(made, c)
	}
	return made, nil
}

// createObjectFromJSON makes the data set of one DICOM JSON object.
func createObjectFromJSON(object json.RawMessage, syntax, bulkDir string) (*created, error) {
	// Numbers are kept as written: a value read as a float64 and written
	// back would not be the digits it came as.
	decoder := json.NewDecoder(bytes.NewReader(object))
	decoder.UseNumber()
	var generic any
	if err := decoder.Decode(&generic); err != nil {
		return nil, fmt.Errorf("not DICOM JSON: %w", err)
	}
	if _, ok := generic.(map[string]any); !ok {
		return nil, errors.New("not DICOM JSON: it is not an object")
	}
	// The reader records a value held by URI as empty, which is as much as
	// can be known without fetching it; a file written from that would hold
	// an empty Pixel Data and look complete. So each is read here, from a
	// local file, and given to the reader as InlineBinary.
	if n, err := inlineBulkData(generic, "", bulkDir); err != nil {
		return nil, err
	} else if n > 0 {
		if object, err = json.Marshal(generic); err != nil {
			return nil, err
		}
	}
	ds := dataset.NewDataset()
	if err := ds.FromDICOMJSONString(string(object)); err != nil {
		return nil, err
	}
	return withSyntax(ds, syntax, "from DICOM JSON")
}

// createFromXML reads a Native DICOM Model document (PS3.19 Annex A), as
// 'convert --format dicom-xml' or dcmtk's dcm2xml --native-format writes it.
// A value held by BulkData uri is read from the local file it names, within
// bulkDir (default: the directory of the document), as for DICOM JSON.
func createFromXML(path, syntax, bulkDir string) (*created, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if bulkDir == "" {
		bulkDir = filepath.Dir(path)
	}
	ds := dataset.NewDataset()
	err = ds.FromDICOMXMLWithOptions(data, dataset.DICOMXMLReadOptions{
		BulkData: func(ref dataset.DICOMXMLBulkData) ([]byte, error) {
			if !vrfacts.IsBinary(string(ref.VR)) {
				return nil, fmt.Errorf("a BulkData of VR %q; only a binary value (OB, OW, OF, OD, OL, OV, UN) is read from a file", ref.VR)
			}
			if ref.URI == "" {
				// A uuid names the value to whoever wrote the document, and
				// nothing here can look it up.
				return nil, fmt.Errorf("BulkData uuid %q: the value is not in the document, and a uuid names no file; "+
					"write it again with the values inline", ref.UUID)
			}
			raw, err := readBulkFile(ref.URI, bulkDir)
			if err != nil {
				return nil, fmt.Errorf("BulkData uri %q: %w", ref.URI, err)
			}
			return compress.PadToEven(raw), nil
		},
	})
	if err != nil {
		return nil, err
	}
	return withSyntax(ds, syntax, "from the Native DICOM Model")
}

// withSyntax settles the transfer syntax a data set read from DICOM JSON or
// the Native DICOM Model is written in, neither of which carries one.
func withSyntax(ds *dataset.Dataset, syntax, what string) (*created, error) {
	if syntax == "" {
		syntax = explicitLittleEndian
	} else if err := valuerep.ValidateUID(syntax); err != nil {
		return nil, fmt.Errorf("-syntax %q is not a UID", syntax)
	}
	// What the pixel data holds has to be what the file says it is: an
	// encapsulated value under a native syntax, or the other way round, is
	// read as something it is not.
	if raw := rawBytes(ds, tag.New(0x7FE0, 0x0010)); len(raw) >= 4 {
		fragments := binary.LittleEndian.Uint32(raw) == 0xE000FFFE
		if fragments != compress.IsEncapsulated(syntax) {
			if fragments {
				return nil, errors.New("its Pixel Data is encapsulated fragments; give -syntax with the transfer syntax they are in")
			}
			return nil, fmt.Errorf("its Pixel Data is native and -syntax %s is a compressed syntax", syntax)
		}
	}
	ds.SetTransferSyntaxUID(syntax)
	return &created{ds: ds, syntax: syntax, what: what}, nil
}

// inlineBulkData replaces each element held by BulkDataURI, in v and in every
// item under it, with the bytes of the local file the URI names, as
// InlineBinary. It returns how many it replaced. at is the tag path, for the
// messages.
func inlineBulkData(v any, at, bulkDir string) (int, error) {
	replaced := 0
	switch value := v.(type) {
	case map[string]any:
		if uri, ok := value["BulkDataURI"]; ok {
			vr, _ := value["vr"].(string)
			if !vrfacts.IsBinary(vr) {
				return 0, fmt.Errorf("%s is a BulkDataURI of VR %q; only a binary value (OB, OW, OF, OD, OL, OV, UN) is read from a file", at, vr)
			}
			name, _ := uri.(string)
			raw, err := readBulkFile(name, bulkDir)
			if err != nil {
				return 0, fmt.Errorf("%s: BulkDataURI %q: %w", at, name, err)
			}
			delete(value, "BulkDataURI")
			value["InlineBinary"] = base64.StdEncoding.EncodeToString(compress.PadToEven(raw))
			return 1, nil
		}
		for key, member := range value {
			n, err := inlineBulkData(member, strings.TrimPrefix(at+"."+key, "."), bulkDir)
			if err != nil {
				return replaced, err
			}
			replaced += n
		}
	case []any:
		for _, item := range value {
			n, err := inlineBulkData(item, at, bulkDir)
			if err != nil {
				return replaced, err
			}
			replaced += n
		}
	}
	return replaced, nil
}

// within reports whether path is dir or lies under it, by name.
func within(dir, path string) bool {
	absDir, errDir := filepath.Abs(dir)
	absPath, errPath := filepath.Abs(path)
	if errDir != nil || errPath != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absPath)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// readBulkFile reads the file a BulkDataURI names. It is a file: URI or a
// path, which is relative to bulkDir; a URI that reaches the network is
// refused by name, since a command that makes a file does not reach out
// unasked. Whatever the URI says, the file must lie inside bulkDir: the JSON
// may have come from a server, and a path that climbs out of the directory
// would put any file of the machine into the one this command makes.
func readBulkFile(uri, bulkDir string) ([]byte, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return nil, fmt.Errorf("not a URI: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "", "file":
	case "http", "https":
		return nil, errors.New("it is at a network address, and create does not fetch: a command that makes a file does not reach the network unasked; " +
			"fetch it first, with curl for one, and name the file in the BulkDataURI")
	default:
		return nil, fmt.Errorf("a %s: URI is not read; only a file: URI or a path is", u.Scheme)
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return nil, fmt.Errorf("the host %q is not this machine", u.Host)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("a query or a fragment (a byte range) is not read; the whole file is the value")
	}
	name := u.Path
	if name == "" {
		name = u.Opaque // file:relative/path
		if unescaped, err := url.PathUnescape(name); err == nil {
			name = unescaped
		}
	}
	if name == "" {
		return nil, errors.New("it names no file")
	}
	if runtime.GOOS == "windows" && len(name) > 2 && name[0] == '/' && name[2] == ':' {
		name = name[1:] // file:///C:/x
	}
	name = filepath.FromSlash(name)
	if !filepath.IsAbs(name) {
		name = filepath.Join(bulkDir, name)
	}
	// Contained by its name first, so that a path out of the directory is
	// refused as that whether or not the file exists, and then by where it
	// really is, so that a symbolic link in the directory cannot lead out.
	outside := fmt.Errorf("it is outside %s; give -bulk-dir the directory BulkDataURIs may be read from", bulkDir)
	if !within(bulkDir, name) {
		return nil, outside
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(bulkDir)
	if err != nil {
		return nil, fmt.Errorf("-bulk-dir: %w", err)
	}
	if !within(root, resolved) {
		return nil, outside
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("it is not a file")
	}
	if info.Size() > 0xFFFFFFFD {
		return nil, fmt.Errorf("it is %d bytes, more than one value can hold", info.Size())
	}
	return os.ReadFile(resolved)
}

func rawBytes(ds *dataset.Dataset, t tag.Tag) []byte {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	b, _ := elem.Bytes()
	return b
}

// createFromPicture makes a Secondary Capture image (PS3.3 A.8.1) of a PNG
// or a JPEG, with the capture package. patient is the Patient and Study
// attributes the flags and the template gave.
func createFromPicture(path string, patient *dataset.Dataset) (*created, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	opts := capture.Options{Patient: patient}
	opts.Modality = "OT"
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8}):
		ds, err := capture.FromJPEG([][]byte{data}, nil, opts)
		if err != nil {
			return nil, err
		}
		return &created{ds: ds, syntax: jpegBaselineSyntax, modality: "OT", what: "a Secondary Capture image from a JPEG", standalone: true}, nil
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		ds, err := capture.FromPNG(data, nil, opts)
		if err != nil {
			return nil, err
		}
		return &created{ds: ds, syntax: explicitLittleEndian, modality: "OT", what: "a Secondary Capture image from a PNG", standalone: true}, nil
	}
	return nil, errors.New("neither a PNG nor a JPEG")
}

// createFromPDF makes an Encapsulated PDF (PS3.3 A.45.1, C.24.2).
func createFromPDF(path, title, burnedIn string) (*created, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) {
		return nil, errors.New("not a PDF: it does not begin with %PDF-")
	}
	if uint64(len(data)) >= 0xFFFFFFFE {
		return nil, fmt.Errorf("%d bytes is more than an element holds", len(data))
	}
	burnedIn = strings.ToUpper(strings.TrimSpace(burnedIn))
	if burnedIn != "YES" && burnedIn != "NO" {
		return nil, fmt.Errorf("-burned-in %q: yes or no", burnedIn)
	}
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	if err := valuerep.ValidateValue("ST", title); err != nil {
		return nil, fmt.Errorf("-title: %v", err)
	}
	ds := dataset.NewDataset()
	setText(ds, sopClassUIDTag, dataelem.UI, encapsulatedPDFClass)
	setText(ds, tag.New(0x0020, 0x0011), dataelem.IS, "1")                                    // Series Number, Type 1 here
	setText(ds, tag.New(0x0020, 0x0013), dataelem.IS, "1")                                    // Instance Number, Type 1
	setText(ds, tag.New(0x0028, 0x0301), dataelem.CS, burnedIn)                               // Burned In Annotation, Type 1
	setText(ds, tag.New(0x0042, 0x0010), dataelem.ST, title)                                  // Document Title
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0008, 0x002A), dataelem.DT, []byte{}))       // Acquisition DateTime, Type 2
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0040, 0xA043), dataelem.SQ, sequence.New())) // Concept Name Code Sequence, Type 2
	setText(ds, tag.New(0x0042, 0x0012), dataelem.LO, "application/pdf")
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0042, 0x0011), dataelem.OB, compress.PadToEven(data)))
	// The value is padded to an even length; the document's own length is
	// what a reader cuts it back to (PS3.3 C.24.2).
	length := make([]byte, 4)
	binary.LittleEndian.PutUint32(length, uint32(len(data)))
	_ = ds.Add(dataelem.NewDataElement(tag.New(0x0042, 0x0015), dataelem.UL, length))
	ds.SetTransferSyntaxUID(explicitLittleEndian)
	return &created{ds: ds, syntax: explicitLittleEndian, modality: "DOC", what: "an Encapsulated PDF"}, nil
}
