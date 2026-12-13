// Package encapdoc writes and reads encapsulated documents: a PDF, an HL7 CDA,
// and the 3D manufacturing models, an STL, an OBJ and the MTL of an OBJ (PS3.3
// A.45 and A.85), with the document held byte for byte in Encapsulated
// Document (0042,0011).
//
// New makes the data set from the bytes of the document. The bytes are held
// to the kind first, so a file that is not a PDF is not put in an object that
// says it is: a PDF begins with %PDF-, a CDA is well-formed XML whose root is
// ClinicalDocument in urn:hl7-org:v3 (its id, root^extension, is the HL7
// Instance Identifier), an STL is binary (the size matches its triangle count;
// an ASCII STL is refused, the IOD holds binary), an OBJ and an MTL are ASCII
// text with vertices or materials. Detect tells the kind from the bytes.
//
// With sources the object is derived (package derive) and names them in
// Source Instance Sequence; with none, derive.NewStandalone makes a new study
// from Options.Patient. An STL and an OBJ lie in a frame of reference, which
// the caller gives or a source supplies; the writer does not invent one, since
// a mesh in no one's space is not placed. A model has Measurement Units, UCUM
// millimeters unless said, and Modality M3D. Burned In Annotation is Type 1
// with no default.
//
// Extract returns the bytes of the document, cut to Encapsulated Document
// Length where the data set has it. Without it the value is padded to an even
// length and the document's own length is not known; one trailing pad byte
// is removed only where the format itself shows the end (a PDF's last line is
// %%EOF, a CDA's last tag closes its root), and Info.LengthKnown says which
// case it was. Extract is lenient and reports what is wrong in Info.Issues.
package encapdoc
