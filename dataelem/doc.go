// Package dataelem provides core DICOM data element structures and operations.
//
// # Overview
//
// The dataelem package implements the fundamental DICOM data element concept -
// the basic building block of DICOM files. A DataElement consists of:
//   - Tag: A 32-bit identifier (group, element numbers)
//   - VR: Value Representation (data type code, 34 types supported)
//   - VM: Value Multiplicity (number of values)
//   - Value: The actual data
//   - Keyword: Human-readable name from DICOM standard
//
// This package supports all 34 DICOM Value Representations (VRs):
// AE, AS, AT, CS, DA, DS, DT, FD, FL, IS, LO, LT, OB, OD, OF, OL, OV, OW, PN,
// SH, SL, SQ, SS, ST, SV, TM, UC, UI, UL, UN, UR, US, UT, UV
//
// The tag given to NewDataElement is stored as given; pass a tag.Tag
// (tag.New(group, element)), as the examples do. A plain integer constant is
// kept as an int, which Tag, the dictionary lookups and the JSON form do not
// read as a tag.
//
// # Core Types
//
// ## DataElement
//
// The primary type representing a DICOM data element:
//
//	elem := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Smith^John")
//	name := elem.GetValue() // interface{}: the value as it is held
//	fmt.Println(name)       // Output: Smith^John
//
// A value may also be a Go number or a slice of them, which the encoders render
// by VR through ValueBytes. A value that does not fit its VR fails to encode
// rather than being written wrong:
//
//	rows := dataelem.NewDataElement(tag.New(0x0028, 0x0010), dataelem.US, uint16(512))
//	spacing := dataelem.NewDataElement(tag.New(0x0028, 0x0030), dataelem.DS, []float64{0.5, 0.5})
//	pixels := dataelem.NewDataElement(tag.New(0x7FE0, 0x0010), dataelem.OW, []int16{-1, 0, 1})
//
// Read a value as bytes with Bytes, whatever it is held as: a file read
// holds []byte, a data set built in code may hold any of the above, and
// Bytes gives the bytes the writer would write. Asserting GetValue().([]byte)
// reads every other form as absent:
//
//	raw, ok := rows.Bytes() // []byte{0x00, 0x02}, true
//
// DataElements are thread-safe for concurrent reads via RWMutex. For write
// operations, use explicit locking.
//
// ## SequenceItem
//
// A container for nested DataElements within a sequence (VR = SQ):
//
//	item := dataelem.NewSequenceItem()
//	item.AddDataElement(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "John"))
//	items := item.GetDataElements()
//
// Sequences enable hierarchical DICOM data structures commonly used for
// Referenced Images, Referenced Procedures, Waveforms, and more.
//
// ## RawDataElement
//
// Immutable representation of a data element's raw bytes. Used when reading
// from files before value conversion:
//
//	raw := dataelem.NewRawDataElement(
//	    tag.New(0x0010, 0x0010), dataelem.PN, 4, []byte("John"),
//	    0,     // value offset in the file
//	    false, // implicit VR
//	    true,  // little endian
//	    false, // undefined length
//	)
//	// RawDataElement is immutable - no SetValue() method
//	elem, err := dataelem.ConvertRawDataElement(raw)
//
// # Value Representations (VRs)
//
// Each VR defines specific rules for data storage and interpretation:
//
// ## Text VRs
//
//   - AE (Application Entity): ASCII string, max 16 chars, medical device identifier
//   - AS (Age String): "nnnD", "nnnM", "nnnW", "nnnY" format (e.g., "045Y")
//   - CS (Code String): ASCII uppercase, max 16 chars, fixed vocabulary
//   - LO (Long String): ASCII string, max 64 chars, no control characters
//   - LT (Long Text): ASCII string, max 10240 chars, may include newlines
//   - PN (Person Name): Alphabetic=Ideographic=Phonetic component groups,
//     each with components separated by ^ (Family^Given^Middle^Prefix^Suffix)
//   - SH (Short String): ASCII string, max 16 chars
//   - ST (Short Text): ASCII string, max 1024 chars
//   - UI (Unique Identifier): DICOM UID format (numeric components dot-separated)
//   - UT (Unlimited Text): text, max 2^32-2 chars
//   - UC (Unlimited Characters), UR (Universal Resource Identifier)
//
// ## Numeric VRs
//
//   - DS (Decimal String): Decimal number represented as ASCII (e.g., "123.45")
//   - FD (Floating Point Double): 64-bit IEEE 754 float
//   - FL (Floating Point Single): 32-bit IEEE 754 float
//   - IS (Integer String): Integer represented as ASCII (e.g., "12345")
//   - OD (Other Double): Byte sequence containing 64-bit floats
//   - OF (Other Float): Byte sequence containing 32-bit floats
//   - SL (Signed Long): 32-bit signed integer
//   - SS (Signed Short): 16-bit signed integer
//   - SV (Signed 64-bit Very Long): 64-bit signed integer
//   - UL (Unsigned Long): 32-bit unsigned integer
//   - US (Unsigned Short): 16-bit unsigned integer
//   - UV (Unsigned 64-bit Very Long): 64-bit unsigned integer
//
// ## Binary VRs
//
//   - AT (Attribute Tag): 4 bytes representing another tag
//   - OB (Other Byte): Binary data (common for pixel data, overlays)
//   - OL (Other Long): Binary data with 32-bit elements
//   - OV (Other 64-bit Very Long): Binary data with 64-bit elements
//   - OW (Other Word): Binary data with 16-bit elements
//   - UN (Unknown): Binary data with unknown structure
//
// ## Special VRs
//
//   - SQ (Sequence): Container for nested items (DataElements)
//
// # VR Information
//
// Query VR metadata:
//
//	info := dataelem.GetVRInfo(dataelem.PN)
//	fmt.Printf("%s: length=%d, pad=%q\n", info.Name, info.ByteLength, info.PadValue)
//	// Output: Person Name: length=-1, pad=' '
//
// Available fields in VRInfo:
//   - VR: The 2-character VR code
//   - Name: The VR's name
//   - ByteLength: Bytes per value, -1 for a variable length
//   - PadValue: Padding character (NUL or space)
//   - IsText, IsNumeric: The kind of value
//   - SupportsVM: Whether it can hold more than one value
//   - IsStandard: Whether it is a standard VR
//
// # Value Conversion
//
// ValueBytes renders a Go value as the bytes of a VR (little endian), and
// ConvertRawDataElement turns the bytes read from a file into a value:
//
//	// uint16 as DICOM US (Unsigned Short)
//	b, err := dataelem.ValueBytes(dataelem.US, uint16(42)) // []byte{42, 0}
//
//	// int64 as DICOM IS (Integer String)
//	b, err = dataelem.ValueBytes(dataelem.IS, int64(12345)) // []byte("12345")
//
// Supported conversions handle:
//   - Byte order (Little Endian, Big Endian)
//   - Multi-value encoding (values separated by backslash in text VRs)
//   - Character set awareness (handled by charset module)
//   - Padding requirements (null bytes or spaces)
//
// # Validation
//
// Comprehensive validation with configurable behavior:
//
//	// Config-aware validation respecting global settings
//	isReading := false // use the writing validation mode
//	if err := elem.ValidateWithConfig(isReading); err != nil {
//	    log.Printf("Validation error: %v", err)
//	}
//
//	// Direct VR validation without config
//	if err := elem.ValidateVR(); err != nil {
//	    log.Printf("VR validation failed: %v", err)
//	}
//
// Validation checks:
//   - VR type correctness
//   - Value length constraints
//   - Format compliance (UIDs, dates, times)
//   - Multi-value structure
//   - Dictionary conformance
//
// Validation modes (controlled by config):
//   - RAISE: Validation errors are returned as errors
//   - WARN: Validation errors are logged as warnings, function returns nil
//   - IGNORE: Validation errors are silently ignored
//
// # Caching
//
// ValueCache provides thread-safe caching of converted values with TTL support:
//
//	cache := dataelem.NewValueCache(1000) // Max 1000 entries
//	cache.Set("key", value, time.Hour)    // 1 hour TTL
//	if val, ok := cache.Get("key"); ok {
//	    fmt.Println(val)
//	}
//
// Cache features:
//   - Configurable max size with LRU eviction
//   - TTL (Time To Live) per entry
//   - Hit/miss statistics
//   - Enable/disable toggle
//   - Thread-safe access with separate lock for counters
//
// # JSON Representation
//
// DICOM JSON Model (DICOM Part 18) support for web APIs:
//
//	elem := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.LO, "CT Chest")
//	jsonText, err := elem.ToJSON() // string, keyed by the tag as "GGGGEEEE"
//	back, err := dataelem.FromJSON(jsonText)
//
// For a whole data set, dataset.Dataset.ToDICOMJSON is the complete writer.
//
// JSON includes:
//   - VR field (DICOM standard requirement)
//   - Value field (array of values, even for single values)
//   - Bulk data references (for large binary data)
//   - InlineBinary (base64 encoded for small binary)
//
// # Character Set Encoding
//
// Multi-byte character set support for text VRs:
//
//	cs, err := charset.NewCharacterSet([]string{"", "ISO 2022 IR 87"}) // Japanese
//	text, err := elem.GetTextValue(cs)        // decoded to UTF-8
//	pn, err := elem.GetPersonNameValue(cs)    // a PN, by component group
//	err = elem.SetTextValue("胸部 CT", cs)      // encoded in the set
//
// The character sets are the charset package's: the single-byte ISO_IR sets
// (100, 101, 109, 110, 144, ...), ISO_IR 192 (UTF-8), GB18030 and GBK, and
// the ISO 2022 sets with escape sequences (IR 87 and IR 159 Japanese, IR 149
// Korean, IR 58 Chinese).
//
// # Waveform Data
//
// Special handling for waveform sequences (5400,0100):
//
//	groups, _ := elem.WaveformSequenceToGroups(binary.LittleEndian)
//	for _, group := range groups {
//	    fmt.Printf("Channels: %d, Samples: %d, Rate: %.1f Hz\n",
//	        group.NumberOfWaveformChannels,
//	        group.NumberOfSamples,
//	        group.SamplingFrequency)
//	}
//
// Waveform groups contain:
//   - Multi-channel signal data (WaveformData, [][]int16)
//   - Sampling frequency
//   - Multiplex group label
//   - Sample interpretation
//
// # Batch Operations
//
// Process multiple DataElements efficiently:
//
//	batch := dataelem.NewBatchOperation(3) // capacity
//	for _, e := range []*dataelem.DataElement{elem1, elem2, elem3} {
//	    _ = batch.Add(e)
//	}
//
//	// Filter elements (a new BatchOperation)
//	filtered := batch.Filter(func(e *dataelem.DataElement) bool {
//	    return e.GetVR() == dataelem.PN
//	})
//
//	// Map transformation
//	results := batch.Map(func(e *dataelem.DataElement) interface{} {
//	    return e.GetTagName()
//	})
//
//	// Sequential processing; the errors are returned by index
//	errs := batch.ProcessSequential(func(e *dataelem.DataElement) error {
//	    return e.ValidateWithConfig(false)
//	}, true) // continue after an error
//
// Batch supports:
//   - Adding/removing elements
//   - Filtering by predicate
//   - Mapping to other types
//   - Iteration (ForEach)
//   - Sequential/parallel processing
//   - JSON marshaling of all elements
//
// # Streaming Values
//
// Handle large binary data efficiently without loading into memory:
//
//	stream := dataelem.NewStreamingValue(reader, size) // a value read on demand
//	buffered := dataelem.NewBufferedDataElement(tag.New(0x7FE0, 0x0010), dataelem.OB)
//	err := buffered.SetStreamingValue(reader, size)
//
// Streaming supports:
//   - Reading data incrementally
//   - Querying total size without reading all data
//   - Buffering strategy (in-memory vs. streaming)
//   - Lazy evaluation of large values
//
// This is critical for pixel data (7FE0,0010) in large medical images that
// can be hundreds of MB.
//
// # Dictionary Integration
//
// Access DICOM standard information:
//
//	info := elem.GetDictionaryInfo() // *tag.TagInfo, nil if unknown
//	if info != nil {
//	    fmt.Printf("Tag: %08X, Name: %s, VR: %s, VM: %s\n",
//	        info.Tag, info.Name, info.VR, info.VM)
//	}
//
// Dictionary information includes:
//   - Tag (uint32, 0x00100010)
//   - Keyword (PatientName)
//   - Name (human-readable)
//   - VR (expected Value Representation)
//   - VM (expected Value Multiplicity)
//   - Retired status
//
// # Thread Safety
//
// DataElement uses RWMutex for thread-safe concurrent access:
//
//	// Safe for concurrent reads (each takes the read lock)
//	elem.GetValue()
//	elem.GetTag()
//	elem.GetVR()
//
//	// Safe for writes (should not use concurrently with reads)
//	elem.SetValue(newValue)
//	elem.Clear()
//
// Note: The mutex prevents data races but does not provide semantic
// consistency. Serialize writes externally if needed.
//
// # Common Patterns
//
// ## Create and populate a data element
//
//	elem := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "")
//	elem.SetValue("Smith^John^Michael^Dr.^Jr.")
//	if err := elem.ValidateVR(); err != nil {
//	    log.Fatal(err)
//	}
//
// ## Handle multi-value elements
//
//	elem := dataelem.NewDataElement(tag.New(0x0018, 0x1063), dataelem.DS, nil)
//	elem.SetValue([]float64{100.0, 200.5, 300.25}) // written as 100\200.5\300.25
//	elem.SetVM(3)                                  // VM is not worked out from the value
//
// ## Create a sequence with items
//
//	seq := dataelem.NewDataElement(tag.New(0x300A, 0x0040), dataelem.SQ, []*dataelem.SequenceItem{})
//	item := dataelem.NewSequenceItem()
//	item.AddDataElement(dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Patient1"))
//	// Add item to sequence...
//
// ## Parse structured text (Person Name)
//
//	elem := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Yamada^Tarou=山田^太郎")
//	pn := elem.ParsePersonName() // *valuerep.PersonName, nil if not PN
//	if pn != nil {
//	    fmt.Printf("Alphabetic: %s, Ideographic: %s\n", pn.Alphabetic, pn.Ideographic)
//	}
//
// ## Work with numeric values
//
//	elemDS := dataelem.NewDataElement(tag.New(0x0018, 0x1041), dataelem.DS, "123.45")
//	ds, _ := elemDS.ParseDecimalString()
//	fmt.Printf("Float value: %.2f\n", ds.Value)
//
//	elemIS := dataelem.NewDataElement(tag.New(0x0020, 0x0013), dataelem.IS, "42")
//	is, _ := elemIS.ParseIntegerString()
//	fmt.Printf("Int value: %d\n", is.Value)
//
// ## Clone with modifications
//
//	original := dataelem.NewDataElement(tag.New(0x0010, 0x0010), dataelem.PN, "Smith")
//	modified := original.Clone()
//	modified.SetValue("Smith^John")
//	// original.Value == "Smith" (unchanged)
//	// modified.Value == "Smith^John" (changed)
//
// # Performance Considerations
//
// 1. **Caching**: Use ValueCache for frequently accessed converted values
// 2. **Batch Operations**: Process multiple elements together for efficiency
// 3. **Streaming**: Use StreamingValue for large pixel/overlay data
// 4. **Buffering**: BufferedDataElement reduces memory for large values
// 5. **Immutable Access**: Use RawDataElement when no conversion needed
//
// # Integration with Other Modules
//
// - **dataset**: Composite structure containing multiple DataElements
// - **tag**: Tag definitions and utilities
// - **valuerep**: Value representation parsing and validation
// - **config**: Configuration settings for validation modes and behavior
// - **charset**: Character set encoding/decoding
// - **waveforms**: Waveform group structures
//
// # DICOM Standard References
//
// - Part 5: Data Structures and Encoding (DataElement format)
// - Part 6: Data Dictionary (VR definitions)
// - Part 18: Web API (JSON Model)
// - Part 20: Imaging and Waveforms (Waveform sequences)
package dataelem
