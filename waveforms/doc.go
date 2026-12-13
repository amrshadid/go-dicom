// Package waveforms holds DICOM waveform data: the multiplex groups and
// channels of the Waveform Module (PS3.3 C.10.9), such as ECG, EEG, pressure
// and audio signals, their annotations (C.10.10) and the limits of each
// Waveform Storage IOD (A.34).
//
// # The Waveform Module
//
// MultiplexGroup is one item of the Waveform Sequence (5400,0100) as PS3.3
// C.10.9 defines it, every sample format the standard has (8 bits SB, UB, MB
// and AB; 16 bits SS and US; 32 bits SL and UL; 64 bits SV and UV), the whole
// channel definition (Channel), and the samples by channel (Samples, with
// one concrete slice type for each format). MB and AB are ITU-T G.711 codes;
// Int64 and Float64 give their linear values. Physical gives a channel in
// physical units by the formula of pydicom's multiplex_array(as_raw=False).
//
// The model cannot read or write a data set itself, since dataset imports
// this package. It is read with dataset.Dataset.ReadWaveforms (or
// dataelem.ReadWaveformSequence), written with Dataset.SetWaveforms
// (dataelem.EncodeWaveformSequence), and an instance of any of the 16
// Waveform Storage IODs is made with dataset.NewWaveformInstance. A group of a
// format no edition defines is returned with Err and its Waveform Data in
// Raw, and written back as it was. Annotations (C.10.10) and presentation
// states (A.92) are read as data. ResolveAnnotations looks an annotation up
// in the groups by channel and time; a Waveform Annotation SR (A.35.23) is read
// into the same Annotation type by sr.ReadWaveformAnnotations.
//
// Each IOD's limits (PS3.3 A.34: the sample interpretations, sampling
// frequency, channels, items and samples it allows) are generated from the
// standard by scripts/gen/waveform-iods.py into gen_iods.go, and
// WaveformIOD.Check enforces them. The rules the standard gives in prose
// only, such as the Channel Source and annotation code lists, are not checked.
//
// Waveform Data has the VR OW whatever the sample size (OB for 8 bits in an
// explicit syntax; PS3.5 8.3), and PS3.5 7.3 counts OW among the 2-byte VRs
// whose bytes a byte order swaps. In Explicit VR Big Endian, which PS3.5
// retired in 2016b, 32- and 64-bit samples are therefore swapped by 16-bit
// words, not as whole numbers; the reader and writer do this, and DCMTK's
// dcmconv produces the same bytes. Models hold samples as numbers, so the
// order only matters on disk.
//
// # Memory
//
// Reading a group costs one copy of the Waveform Data more than the data set
// holds: MultiplexGroup.Data is one decoded copy of the Waveform Data,
// at the width the sample format has (no wider than the stored bytes), while
// MultiplexGroup.Raw is not a copy but the data set's own bytes, and so is the
// Waveform Data element of MultiplexGroup.Item. Measured on 12 channels of
// 1,000,000 16-bit samples (24.0 MB of Waveform Data), read from a file: the
// data set holds 24.1 MB, ReadWaveforms adds 24.1 MB (the one copy in Data),
// so 48.2 MB in all, and if the data set is dropped but the groups kept, still
// 48.2 MB, since Raw and Item keep the bytes. Physical makes a []float64, 8
// bytes a sample whatever the format, so 8.0 MB for one such channel; it is
// made on request for the channel asked for, and is not held by the group.
//
// Decoding is not lazy, and Data is not an accessor, because Data is an
// exported field that callers range over and write to; making it lazy would
// change what reading it means, which this API does not do. A program that
// keeps only samples can set Raw and Item to nil once it has read them, which
// lets the Waveform Data go with the data set; the group is then written from
// Data alone, and the attributes of Item that the model has no field for are
// not written back with it.
//
// # The int16 view
//
// WaveformGroup, WaveformChannel and WaveformManager are the int16 view that
// earlier releases offered, kept as they were: Dataset.GetWaveforms makes
// each WaveformGroup from a MultiplexGroup read, its samples narrowed to int16
// (dataelem.DataElement.WaveformSequenceToGroups says what that view cannot
// hold). New code reads MultiplexGroup.
//
// WaveformGroup represents a collection of related signal channels acquired at the same
// sampling frequency. Each group can contain multiple WaveformChannel instances, where each
// channel represents a single signal (e.g., one ECG lead or EEG electrode).
//
// WaveformManager provides thread-safe access to multiple waveform groups through
// synchronization primitives (sync.RWMutex), allowing safe concurrent reads and writes.
//
// # Features of the int16 view
//
//   - Thread-safe waveform and channel management with concurrent read/write support
//   - Channel analysis including min/max value detection and mean value calculation
//   - ECG signal processing with QRS complex detection using threshold-based methods
//   - Heart rate calculation from detected QRS peak indices
//   - Sample range extraction for focused analysis of specific time windows
//   - Deep copy functionality for creating independent waveform copies
//   - Comprehensive validation of waveform structure and metadata
//
// # Using the int16 view
//
//	// Create a new waveform manager
//	wm := waveforms.NewWaveformManager()
//
//	// Create a waveform group
//	wf := &waveforms.WaveformGroup{
//		NumberOfWaveformChannels: 3,
//		NumberOfSamples:          1000,
//		SamplingFrequency:        500, // Hz
//		WaveformOriginality:      "ORIGINAL",
//		ChannelLabel:             []string{"I", "II", "III"},
//		WaveformData:             make([][]int16, 3),
//	}
//	for i := 0; i < 3; i++ {
//		wf.WaveformData[i] = make([]int16, 1000)
//		// Populate with signal data
//	}
//
//	// Add waveform to manager
//	if err := wm.AddWaveform(0, wf); err != nil {
//		log.Fatal(err)
//	}
//
//	// Add a channel with ECG data
//	ch := waveforms.WaveformChannel{
//		Label:      "ECG-I",
//		Source:     "Lead I",
//		Units:      "mV",
//		SampleRate: 500,
//		Data:       []int16{/* ECG samples */},
//	}
//	if err := wm.AddChannel(0, ch); err != nil {
//		log.Fatal(err)
//	}
//
// # ECG Processing
//
// The package includes specialized methods for ECG signal analysis:
//
//	// Detect QRS complexes (heartbeats) above a threshold
//	qrsIndices, err := wm.DetectQRSComplex(0, 0, 50)
//	if err != nil {
//		log.Fatal(err)
//	}
//
//	// Calculate heart rate from detected peaks
//	bpm := wm.CalculateHeartRate(qrsIndices, 500.0)
//	fmt.Printf("Heart rate: %.1f BPM\n", bpm)
//
// # Channel Analysis
//
// Perform statistical analysis on channel data:
//
//	// Analyze channel to get min, max, and mean values
//	analyzed, err := wm.AnalyzeChannel(0, 0)
//	if err != nil {
//		log.Fatal(err)
//	}
//	fmt.Printf("Min: %d, Max: %d, Mean: %.2f\n",
//		analyzed.MinValue, analyzed.MaxValue, analyzed.MeanValue)
//
// # Sample Extraction
//
// Extract specific time windows from waveform data:
//
//	// Get samples from index 100 to 200
//	segment, err := wm.GetChannelSegment(0, 0, 100, 200)
//	if err != nil {
//		log.Fatal(err)
//	}
//	// Use segment for further processing
//
// # Thread Safety
//
// All WaveformManager methods are protected by synchronization primitives:
//
//   - Read operations (Get methods) use RWMutex.RLock() for concurrent access
//   - Write operations (Add, Remove, Copy) use RWMutex.Lock() for exclusive access
//   - This allows multiple goroutines to safely read waveforms simultaneously while
//     ensuring exclusive access during modifications
//
// # Fields of WaveformGroup
//
// WaveformGroup fields correspond to DICOM attributes from the Waveform Module
// (PS3.3 C.10.9; (003A,0004) onwards and (5400,1004), (5400,1006), (5400,1010)):
//
//   - WaveformOriginality: ORIGINAL | DERIVED
//   - NumberOfWaveformChannels: Number of signals per waveform
//   - NumberOfSamples: Samples per channel (typically 1000-10000)
//   - SamplingFrequency: Acquisition rate in Hz
//   - ChannelLabel: Human-readable channel names
//   - ChannelSource: Physical source identification (e.g., ECG leads)
//   - ChannelUnits: Measurement units (mV, µV, °C, etc.)
//   - TimeStamp: Waveform acquisition time
//   - DateOfCalibration, TimeOfCalibration: Equipment calibration info
//
// # Types
//
//   - MultiplexGroup, Channel: the Waveform Module, every sample format
//   - Annotation, ResolvedAnnotation: annotations, and where they apply
//   - WaveformIOD: the limits of a Waveform Storage IOD
//   - WaveformGroup, WaveformChannel, WaveformManager: the int16 view
//
// # See Also
//
// DICOM Standard PS 3.3: http://dicom.nema.org/standard.html
package waveforms
