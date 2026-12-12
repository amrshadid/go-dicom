// Package jsonrep is a JSON form of its own for a summary of a study: a
// fixed struct of about twenty common attributes, and a store for values
// moved out of it by reference.
//
// It is not the DICOM JSON Model of PS3.18 Annex F, and it reads and writes no
// data set: a [DicomDataset] holds the patient, study, series and instance
// identifiers, a few dates, times and numbers, and CustomAttributes, which the
// caller copies in. [JSONRepresentation] marshals it with encoding/json
// (ToJSON, FromJSON, SerializeDataset, DeserializeDataset), checks that bytes
// unmarshal into it (ValidateJSON), and filters, merges and pretty-prints it.
// [DetermineVR] maps one of the struct's field names to a VR.
//
// A [BulkDataHandler] keeps values by reference, in files under a directory,
// in memory, or only as references to something held elsewhere
// ([BulkDataStorage]); each [BulkDataReference] carries a URI, a content type,
// a length and a SHA-256 that
// [BulkDataHandler.ValidateReference] checks. A [JSONEncoderWithBulk]
// moves the custom attributes above a size threshold into such a handler and
// back.
//
// Deprecated: nothing else in the module uses this package, and no new code
// should. For DICOM JSON, the form DICOMweb and other tools exchange, use
// dataset.Dataset.ToDICOMJSON and Dataset.FromDICOMJSON, or
// attributes.DICOMJSON in filereader/attributes to write a header without
// linking the data set; a DICOMweb server (package dicomweb) serves bulk data
// by URI itself. The package stays so that programs using it still build.
package jsonrep
