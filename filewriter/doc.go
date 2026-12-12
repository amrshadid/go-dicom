// Package filewriter provides comprehensive DICOM file writing support.
//
// This package implements functionality for creating DICOM files with proper
// file meta information, data elements, transfer syntaxes, charset handling,
// waveform data, and validation. It supports both explicit and implicit VR
// encoding with configurable byte order and validation modes.
//
// # Core Concepts
//
// ## FileMetaInfo
//
// Contains DICOM file meta information (Group 0002) including:
//   - Media Storage SOP Class/Instance UIDs
//   - Transfer Syntax UID
//   - Implementation Class/Version
//   - Application Entity Titles
//
// ## DataElement
//
// Represents a DICOM data element with:
//   - Tag: (XXXX,XXXX) format
//   - VR: Value Representation (e.g., "PN", "UI", "IS")
//   - Value: Binary data
//   - Length: Data length
//
// ## DCMFileWriter
//
// Main DICOM file writer handling:
//   - Preamble and DICM prefix writing
//   - File meta information
//   - Data element encoding
//   - Transfer syntax management
//   - Byte order control
//   - Validation modes
//
// ## Transfer Syntaxes
//
// Supports:
//   - Explicit VR Little-Endian (1.2.840.10008.1.2.1) - Default
//   - Implicit VR Little-Endian (1.2.840.10008.1.2)
//   - Big-Endian support (explicit/implicit)
//
// ## Validation Modes
//
// Three validation strictness levels:
//   - ValidationNone: No validation (fastest)
//   - ValidationWarn: Log warnings only (default)
//   - ValidationStrict: Reject invalid data (safest)
//
// # Basic Usage
//
// ## Writing a Simple DICOM File
//
//	writer := filewriter.NewDCMFileWriter(fileWriter)
//
//	// Write file structure
//	writer.WritePreamble()
//	writer.WriteDICMPrefix()
//
//	// Write file meta information
//	metaInfo := &filewriter.FileMetaInfo{
//	    MediaStorageSOPClassUID:  "1.2.840.10008.5.1.4.1.1.2",
//	    MediaStorageSOPInstanceUID: "1.2.3.4.5",
//	    TransferSyntaxUID:        "1.2.840.10008.1.2.1",
//	    ImplementationClassUID:   "1.2.3.4",
//	}
//	writer.WriteFileMetaInfo(metaInfo)
//
//	// Write data elements
//	elem := &filewriter.DataElement{
//	    Tag:    tag.New(0x0010, 0x0010),
//	    VR:     "PN",
//	    Value:  []byte("Doe^John"),
//	    Length: 8,
//	}
//	writer.WriteDataElement(elem, false) // true writes it explicit VR whatever SetExplicitVR says
//
// ## Configuring Transfer Syntax
//
//	writer.SetExplicitVR(true)      // Use explicit VR
//	writer.SetLittleEndian(true)    // Use little-endian byte order
//
// ## Validation
//
//	strict := filewriter.NewDCMFileWriterWithValidation(writer, filewriter.ValidationStrict)
//	if err := strict.WriteElementWithValidation(elem); err != nil {
//	    log.Fatal(err) // refused before anything was written
//	}
//
// The mode belongs to the DCMFileWriterWithValidation; WriteDataElement on a
// plain DCMFileWriter does not validate. SetValidationMode only records a
// package-wide value that GetValidationMode returns: no writer reads it.
//
// # Advanced Features
//
// ## Charset Handling
//
// DICOMFileWriterWithCharset encodes text in a Specific Character Set and
// declares it. The sets are the charset package's:
//   - Single-byte sets (ISO_IR 6, ISO_IR 100 Latin-1, ISO_IR 144 Cyrillic, ...)
//   - Unicode (ISO_IR 192, UTF-8)
//   - Japanese (ISO 2022 IR 13, IR 87, IR 159)
//   - Chinese (GB18030, GBK, ISO 2022 IR 58)
//   - Korean (ISO 2022 IR 149)
//
// ## Waveform Data
//
// Writing waveform sequences with:
//   - Sampling rate information
//   - Bit depth configuration
//   - Multi-channel support
//   - Efficient binary storage
//
// ## Element Validation
//
// Validates:
//   - VR type correctness
//   - Value length constraints
//   - Format compliance (regex patterns)
//   - Character set compatibility
//   - Waveform data structure
//
// # File Structure
//
// DICOM files follow standard structure:
//
//	[128 bytes Preamble]
//	[4 bytes "DICM"]
//	[File Meta Information Group (0002)]
//	[Data Elements (Groups 0004+)]
//
// # Sequences
//
// A sequence and its items are written with explicit lengths, with one
// exception: in Implicit VR, a sequence whose tag the dictionary does not call
// a sequence (tag.Tag.IsDictionarySequence), a private one above all, is
// written with undefined length and closed by a Sequence Delimitation Item.
// Implicit VR names no VR, so that is the only thing that tells a reader such
// an element holds items (PS3.5 6.2.2 Note 5, 7.5.1); dcmtk and pydicom read
// it with its byte count as one opaque value.
//
// # Writing a File Back As It Was Read
//
// WriteOptions.Preserve writes a data set read from a file as the file had
// it, except where it was changed: an unchanged element from the bytes read,
// under the VR the file wrote; each sequence and item in its length form;
// text in the character set the file declared. A data set read and written
// with nothing changed gives the same bytes. MetaFromFile gives the File Meta
// Information to write it with, the file's preamble and the elements the
// meta has no field for included. Bytes are kept only in the transfer syntax
// the data set was read in; see WriteOptions.Preserve.
//
//	df, err := filereader.ReadFile(ctx, in, filereader.ReadOptions{})
//	ds := df.GetDataset()
//	// ... change the attributes of ds ...
//	meta := filewriter.MetaFromFile(df)
//	err := filewriter.WriteFile(ctx, out, meta, ds, filewriter.WriteOptions{Preserve: true})
//
// # Values Copied From the Source File
//
// A data set read with filereader.ReadOptions.SkipBulkData and built with
// DICOMFile.GetDatasetWithValuesInFile holds a dataelem.ValueInFile for each
// value left in the file. ElementsFromDataset sets DataElement.InFile for it,
// and a writer given that file with SetValueSource copies the bytes from
// there as it writes the element, a megabyte at a time, swapping byte order
// when the target's differs from the source's. The file is the one a whole
// read writes, byte for byte. A value inside a sequence is copied into memory
// with its item, which is encoded there to be measured. Without a value
// source such an element is an error, never an empty value.
//
// A deflated file's values are in its inflated bytes, so the source for it is
// not the file: DICOMFile.GetDatasetWithValuesIn takes the file and returns
// the source to give SetValueSource, which inflates the file's DEFLATE stream
// as values are asked for. The writer asks in increasing order, so the stream
// is inflated once, and a deflated target is compressed as the elements are
// written; neither holds the data set.
//
//	df, _ := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(in),
//		filereader.ReadOptions{SkipBulkData: true})
//	ds, source, err := df.GetDatasetWithValuesIn(in) // source is in, or for a deflated file its inflated bytes
//	// ... change the attributes of ds ...
//	w := filewriter.NewDICOMFileWriter(filebase.NewFileWriter(out))
//	w.SetValueSource(source, df.IsLittleEndian)
//	w.SetFileMetaInfo(meta)
//	_ = w.AddDataElements(filewriter.ElementsFromDataset(ds))
//	err = w.Write()
//
// # Values Made As They Are Written
//
// A dataelem.StreamedValue is a value that is produced as the element is
// written, and ElementsFromDataset sets DataElement.Stream for it. Redacting
// the pixels of an image left in its file (dataset.Dataset.RedactPixelRegions,
// anonymize.Anonymizer.CleanPixelData) makes one: the writer calls its
// WriteValue with the value source, and what it writes is the Pixel Data with
// the regions filled, native, a part at a time, so the image is never in
// memory. The bytes are little endian, as a data set holds them, and are
// reversed for a big endian target. A value that does not come to its stated
// length is an error, and a target that encapsulates Pixel Data refuses one.
// Redacting an image held in a lossless compressed syntax and left in its file
// (dataset.Dataset.RecompressRedactingRegionsWith, and so CleanPixelData)
// makes an Encapsulated one instead: each frame is decoded, filled and coded
// again as it is written, after an empty Basic Offset Table, and only a
// target that encapsulates Pixel Data takes it.
//
// # Thread Safety
//
// DCMFileWriter is not thread-safe. Each goroutine must have its own writer
// instance or use external synchronization.
//
// # Performance Characteristics
//
//   - **WritePreamble**: O(1) - Fixed 128 bytes
//   - **WriteDICMPrefix**: O(1) - Fixed 4 bytes
//   - **WriteFileMetaInfo**: O(n) - n elements in meta info
//   - **WriteDataElement**: O(m) - m = element value length
//   - **ValidateElement**: O(1) - Constant-time validation
//
// # Error Handling
//
// Operations return errors for:
//   - Nil file meta info
//   - Invalid data elements
//   - Validation failures (in strict mode)
//   - Write operation failures
//   - Invalid transfer syntax
//   - Unsupported character sets
//   - Malformed waveform data
//
// Example:
//
//	if err := writer.WriteFileMetaInfo(nil); err != nil {
//	    log.Printf("Error: %v", err)  // "file meta info is nil"
//	}
//
// # Use Cases
//
// ## Creating New DICOM Files
//
//	writer := filewriter.NewDCMFileWriter(outputFile)
//	writer.WritePreamble()
//	writer.WriteDICMPrefix()
//	writer.WriteFileMetaInfo(metaInfo)
//	// Add data elements...
//
// ## Converting to Different Transfer Syntax
//
//	writer.SetExplicitVR(false)  // Switch to implicit VR
//	// Re-encode and write all elements
//
// ## Multi-Character Set Documents
//
//	cs, err := charset.NewCharacterSet([]string{"ISO_IR 192"}) // UTF-8
//	if err != nil {
//	    log.Fatal(err)
//	}
//	cw := filewriter.NewDICOMFileWriterWithCharset(filewriter.NewDICOMFileWriter(out), cs)
//	cw.SetCharacterSet(cs) // or change it later; this rewrites (0008,0005)
//	_ = cw.AddTextElement(tag.New(0x0008, 0x1030), "LO", "Thorax 胸部") // Study Description
//	_ = cw.AddPersonNameElement(tag.New(0x0010, 0x0010), charset.NewPersonName("Yamada^Tarou", "山田^太郎", ""))
//
// ## Waveform Data Export
//
//	ww := filewriter.NewDICOMFileWriterWithWaveforms(filewriter.NewDICOMFileWriter(out))
//	if err := ww.AddWaveform(group); err != nil { // group is a *waveforms.WaveformGroup
//	    log.Fatal(err)
//	}
//	err := ww.WriteWaveformSequence() // adds the Waveform Sequence (5400,0100)
//
// # DICOM Compliance
//
// Implements DICOM standard (PS3.10) for:
//   - File format and structure
//   - Meta information handling
//   - Transfer syntax encoding
//   - Data element encoding
//   - Explicit/implicit VR handling
//   - Little-endian/big-endian support
//
// See: https://www.dicomstandard.org/
//
// # See Also
//
//   - filebase package: Low-level file I/O
//   - dataelem package: Data element structure
//   - tag package: DICOM tag definitions
//   - valuerep package: Value representation validation
//   - charset package: Character set encoding
//   - waveforms package: Waveform data handling
package filewriter
