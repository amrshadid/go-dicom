package filewriter

import (
	"fmt"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/tag"
)

// fieldMetaTags are the group 0002 elements FileMetaInfo has a field for,
// and the group length, which the writer computes.
var fieldMetaTags = map[tag.Tag]bool{
	tag.New(0x0002, 0x0000): true, // File Meta Information Group Length
	tag.New(0x0002, 0x0001): true, // File Meta Information Version
	tag.New(0x0002, 0x0002): true, // Media Storage SOP Class UID
	tag.New(0x0002, 0x0003): true, // Media Storage SOP Instance UID
	tag.New(0x0002, 0x0010): true, // Transfer Syntax UID
	tag.New(0x0002, 0x0012): true, // Implementation Class UID
	tag.New(0x0002, 0x0013): true, // Implementation Version Name
	tag.New(0x0002, 0x0016): true, // Source Application Entity Title
	tag.New(0x0002, 0x0017): true, // Sending Application Entity Title
	tag.New(0x0002, 0x0018): true, // Receiving Application Entity Title
}

// MetaFromFile returns the File Meta Information to write a data set read
// from df back with: every element of the file's meta, the fields from
// those this type names and OtherElements from the rest, so that Private
// Information (0002,0100/0102), an AE title and what a later edition adds
// are not dropped by a rewrite (PS3.10 7.1). An element the file had with
// an empty value is kept, empty, unless a field is set over it. The
// preamble is the file's too; see FileMetaInfo.Preamble.
//
// The implementation is the file's, for a copy that is the file; a program
// that changed the data set clears ImplementationClassUID and
// ImplementationVersionName so the writer names itself, as PS3.10 7.1 has
// the meta name the implementation that wrote the file. A file with no
// meta gets the syntax its data set was read in and the SOP Class and
// Instance UIDs of the data set as its Media Storage SOP Class and Instance
// UIDs, which PS3.10 7.1 requires.
func MetaFromFile(df *filereader.DICOMFile) *FileMetaInfo {
	meta := &FileMetaInfo{}
	if df == nil {
		return meta
	}
	meta.TransferSyntaxUID = df.DataSetTransferSyntax()
	if len(df.Preamble) == 128 {
		meta.Preamble = append([]byte(nil), df.Preamble...)
	}
	if read := df.FileMetaInfo; read != nil {
		meta.MediaStorageSOPClassUID = read.MediaStorageSOPClassUID
		meta.MediaStorageSOPInstanceUID = read.MediaStorageSOPInstanceUID
		meta.ImplementationClassUID = read.ImplementationClassUID
		meta.ImplementationVersionName = read.ImplementationVersionName
		meta.SourceApplicationEntityTitle = read.SourceApplicationEntityTitle
		meta.SendingApplicationEntityTitle = read.SendingApplicationEntityTitle
		meta.ReceivingApplicationEntityTitle = read.ReceivingApplicationEntityTitle
		meta.FileMetaInformationVersion = append([]byte(nil), read.FileMetaInformationVersion...)
	}
	if len(df.MetaElements) == 0 {
		// A file with no meta has none to keep, and writing it back gives it
		// one. Media Storage SOP Class and Instance UID are Type 1 and equal
		// to the data set's own SOP Class and Instance UID (PS3.10 7.1), so
		// they are taken from there, as Write does for a data set given no
		// meta (metaFor).
		fromSet := metaFor(df.GetDataset(), true)
		meta.MediaStorageSOPClassUID = fromSet.MediaStorageSOPClassUID
		meta.MediaStorageSOPInstanceUID = fromSet.MediaStorageSOPInstanceUID
	}
	for _, e := range df.MetaElements {
		if e == nil || e.Tag.Group() != 0x0002 || len(e.VR) != 2 || e.Items != nil {
			continue
		}
		if fieldMetaTags[e.Tag] && (len(e.Value) > 0 || e.Tag.Element() <= 0x0001) {
			continue
		}
		meta.OtherElements = append(meta.OtherElements, &DataElement{
			Tag: e.Tag, VR: e.VR, Value: append([]byte(nil), e.Value...), Length: uint32(len(e.Value)),
		})
	}
	return meta
}

// MetaForDataset returns the File Meta Information to write ds with: a data
// set read from df and changed since, or made from what df holds, or, with
// df nil, one no file was read for. Every program that writes a data set it
// did not read as it is starts from it, so that none drops what a file's
// meta said.
//
// It is MetaFromFile(df): what the meta said about where the file came from
// (the Source, Sending and Receiving AE titles, Private Information
// (0002,0100/0102) and any element a later edition adds) is carried to the
// new file, with the transfer syntax and the preamble. The Media Storage
// SOP Class and Instance UIDs are taken from ds where it has them, since
// PS3.10 7.1 has the meta name the instance the file holds and an edit or a
// new UID may have changed it, and the implementation is left empty, so the
// writer names itself, the implementation that wrote the file. With df nil
// the transfer syntax is the one StorageTransferSyntax gives ds.
//
// A caller writing in another syntax sets TransferSyntaxUID; one writing a
// new instance (another SOP Instance UID) clears the Preamble, which
// belongs to the file it was read from. A program whose output must not
// say where its input came from clears that with StripOrigin.
func MetaForDataset(df *filereader.DICOMFile, ds *dataset.Dataset) *FileMetaInfo {
	meta := MetaFromFile(df)
	meta.ImplementationClassUID, meta.ImplementationVersionName = "", ""
	if ds == nil {
		return meta
	}
	if v := ds.TextOrEmpty(tag.New(0x0008, 0x0016)); v != "" {
		meta.MediaStorageSOPClassUID = v
	}
	if v := ds.TextOrEmpty(tag.New(0x0008, 0x0018)); v != "" {
		meta.MediaStorageSOPInstanceUID = v
	}
	if df == nil {
		meta.TransferSyntaxUID = StorageTransferSyntax(ds)
	}
	return meta
}

// StripOrigin clears what the meta says about where a file came from: the
// Source, Sending and Receiving AE titles, which name the nodes it was made
// on and passed through, every element of OtherElements, Private
// Information (0002,0100/0102) among them, whose content this package
// cannot read and so cannot say identifies no one, and the preamble. A
// de-identifier calls it, for the reasons the Basic Application Level
// Confidentiality Profile removes device identifiers and private attributes
// (PS3.15 Table E.1-1).
func (m *FileMetaInfo) StripOrigin() {
	m.SourceApplicationEntityTitle = ""
	m.SendingApplicationEntityTitle = ""
	m.ReceivingApplicationEntityTitle = ""
	m.OtherElements = nil
	m.Preamble = nil
}

// otherMetaElements is what of given WriteFileMetaInfo writes beside the
// elements its fields made: each element of group 0002 that is not among
// them and is not the group length, padded to even length (PS3.5 7.1.1).
func otherMetaElements(given, fromFields []*DataElement) ([]*DataElement, error) {
	written := make(map[tag.Tag]bool, len(fromFields))
	for _, e := range fromFields {
		written[e.Tag] = true
	}
	var out []*DataElement
	for _, e := range given {
		if e == nil {
			continue
		}
		if e.Tag.Group() != 0x0002 || e.Tag.Element() == 0x0000 || len(e.VR) != 2 || e.VR == "SQ" || e.Items != nil {
			return nil, fmt.Errorf("file meta: %s %s is not an element the file meta can hold", e.Tag, e.VR)
		}
		if written[e.Tag] {
			continue
		}
		written[e.Tag] = true
		padded := padValueForVR(e.VR, e.Value)
		out = append(out, &DataElement{Tag: e.Tag, VR: e.VR, Value: padded, Length: uint32(len(padded))})
	}
	return out, nil
}
