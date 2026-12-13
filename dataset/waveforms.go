package dataset

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// WaveformSequenceTag is the DICOM tag (5400,0100) that contains waveform data.
const WaveformSequenceTag = tag.Tag(0x54000100)

// annotationSequenceTag is the Waveform Annotation Sequence (0040,B020).
const annotationSequenceTag = tag.Tag(0x0040B020)

// ReadWaveforms reads the data set's Waveform Sequence (5400,0100) into
// multiplex groups, every sample format the standard defines, with the whole
// channel definition (PS3.3 C.10.9). A data set without one gives no groups
// and no error. A group that cannot be decoded, such as one of an interpretation
// no edition defines, is returned with Err set and its Waveform Data in Raw.
// A Waveform Sequence inside another IOD (an image, say) is read the same
// way.
func (ds *Dataset) ReadWaveforms() ([]*waveforms.MultiplexGroup, error) {
	elem, ok := ds.Get(WaveformSequenceTag)
	if !ok {
		return nil, nil
	}
	return dataelem.ReadWaveformSequence(elem)
}

// SetWaveforms replaces the Waveform Sequence with the groups, as a Waveform
// Module (PS3.3 C.10.9). The items are data sets, so a file writer writes
// them in tag order, in its transfer syntax and byte order.
func (ds *Dataset) SetWaveforms(groups []*waveforms.MultiplexGroup) error {
	elem, err := dataelem.EncodeWaveformSequence(groups)
	if err != nil {
		return fmt.Errorf("failed to create waveform sequence: %w", err)
	}
	return ds.Add(itemsAsDatasets(elem))
}

// ReadWaveformAnnotations reads the Waveform Annotation Sequence (0040,B020)
// (PS3.3 C.10.10). A data set without one gives no annotations and no error.
func (ds *Dataset) ReadWaveformAnnotations() ([]waveforms.Annotation, error) {
	if !ds.Contains(annotationSequenceTag) {
		return nil, nil
	}
	return dataelem.ReadWaveformAnnotations(ds)
}

// SetWaveformAnnotations replaces the Waveform Annotation Sequence.
func (ds *Dataset) SetWaveformAnnotations(annotations []waveforms.Annotation) error {
	elem, err := dataelem.EncodeWaveformAnnotations(annotations)
	if err != nil {
		return err
	}
	return ds.Add(itemsAsDatasets(elem))
}

// ReadWaveformPresentationState reads a Waveform Presentation State or
// Waveform Acquisition Presentation State (PS3.3 A.92) as data. Nothing is
// applied to a waveform.
func (ds *Dataset) ReadWaveformPresentationState() (*waveforms.PresentationState, error) {
	return dataelem.ReadWaveformPresentationState(ds)
}

// itemsAsDatasets returns the sequence element with its items, and theirs,
// as data sets: the form the file writer writes. dataelem builds items as
// maps of elements by tag, since it cannot name Dataset.
func itemsAsDatasets(elem *dataelem.DataElement) *dataelem.DataElement {
	seq, ok := elem.GetValue().(*sequence.Sequence)
	if !ok {
		return elem
	}
	out := sequence.New()
	for _, raw := range seq.Items() {
		switch item := raw.(type) {
		case map[uint32]*dataelem.DataElement:
			child := NewDataset()
			for _, e := range item {
				_ = child.Add(itemsAsDatasets(e))
			}
			_ = out.Append(child)
		default:
			_ = out.Append(raw)
		}
	}
	converted := elem.Clone()
	converted.SetValue(out)
	return converted
}

// GetWaveforms extracts waveform groups from the dataset's Waveform Sequence (5400,0100).
// Returns a slice of WaveformGroup structs containing multi-channel signal data, sampling rates, and metadata.
// Returns empty slice if no waveforms are present.
//
// The groups are the int16 view of ReadWaveforms, which holds every format;
// see WaveformSequenceToGroups for what that view cannot hold.
func (ds *Dataset) GetWaveforms(byteOrder binary.ByteOrder) ([]*waveforms.WaveformGroup, error) {
	elem, exists := ds.Get(WaveformSequenceTag)
	if !exists {
		return []*waveforms.WaveformGroup{}, nil
	}
	return elem.WaveformSequenceToGroups(byteOrder)
}

// AddWaveforms adds waveform groups to the dataset as a Waveform Sequence (5400,0100).
// Creates or replaces the waveform sequence element; each group becomes a
// sequence item, a 16-bit signed multiplex group of the Waveform Module. byteOrder is
// not used: a data set holds its values little endian.
func (ds *Dataset) AddWaveforms(groups []*waveforms.WaveformGroup, byteOrder binary.ByteOrder) error {
	elem, err := dataelem.WaveformGroupsToSequence(groups, byteOrder)
	if err != nil {
		return fmt.Errorf("failed to create waveform sequence: %w", err)
	}
	return ds.Add(itemsAsDatasets(elem))
}

// HasWaveforms checks if the dataset contains waveform data.
//
// Returns true if the Waveform Sequence (5400,0100) tag is present.
//
// Example:
//
//	if ds.HasWaveforms() {
//	    waveforms, _ := ds.GetWaveforms(binary.LittleEndian)
//	    fmt.Printf("Found %d waveform groups\n", len(waveforms))
//	}
func (ds *Dataset) HasWaveforms() bool {
	return ds.Contains(WaveformSequenceTag)
}

// RemoveWaveforms removes the Waveform Sequence (5400,0100) from the dataset.
//
// Returns true if waveforms were present and removed, false otherwise.
//
// Example:
//
//	if ds.RemoveWaveforms() {
//	    fmt.Println("Waveforms removed")
//	}
func (ds *Dataset) RemoveWaveforms() bool {
	return ds.Remove(WaveformSequenceTag)
}

// GetWaveformCount returns the number of waveform groups in the dataset.
//
// Returns 0 if no waveforms are present or if parsing fails.
//
// Example:
//
//	count := ds.GetWaveformCount(binary.LittleEndian)
//	fmt.Printf("Dataset contains %d waveform groups\n", count)
func (ds *Dataset) GetWaveformCount(byteOrder binary.ByteOrder) int {
	groups, err := ds.GetWaveforms(byteOrder)
	if err != nil {
		return 0
	}
	return len(groups)
}

// ValidateWaveforms validates that waveform data in the dataset is properly
// structured: the Waveform Sequence is present and every group passes
// MultiplexGroup.Check. byteOrder is not used.
//
// Returns:
//   - Error describing the validation failure, or nil if valid
//
// Example:
//
//	if err := ds.ValidateWaveforms(binary.LittleEndian); err != nil {
//	    log.Printf("Waveform validation failed: %v", err)
//	}
func (ds *Dataset) ValidateWaveforms(byteOrder binary.ByteOrder) error {
	if !ds.HasWaveforms() {
		return errors.New("no waveforms present in dataset")
	}
	groups, err := ds.ReadWaveforms()
	if err != nil {
		return fmt.Errorf("failed to extract waveforms: %w", err)
	}
	if len(groups) == 0 {
		return errors.New("waveform sequence is empty")
	}
	for i, g := range groups {
		if g.Err != nil {
			return fmt.Errorf("waveform group %d: %w", i, g.Err)
		}
		if err := g.Check(); err != nil {
			return fmt.Errorf("waveform group %d: %w", i, err)
		}
	}
	return nil
}

// GetWaveformSummary returns a human-readable summary of waveforms in the dataset.
//
// Example:
//
//	summary := ds.GetWaveformSummary(binary.LittleEndian)
//	fmt.Println(summary)
//	// Output: Dataset contains 2 waveform groups:
//	//   Group 0: 12 channels, 5000 samples at 500.0 Hz
//	//   Group 1: 8 channels, 10000 samples at 1000.0 Hz
func (ds *Dataset) GetWaveformSummary(byteOrder binary.ByteOrder) string {
	if !ds.HasWaveforms() {
		return "No waveforms in dataset"
	}
	groups, err := ds.ReadWaveforms()
	if err != nil {
		return fmt.Sprintf("Error reading waveforms: %v", err)
	}
	if len(groups) == 0 {
		return "Waveform sequence is empty"
	}
	summary := fmt.Sprintf("Dataset contains %d waveform group(s):\n", len(groups))
	for i, g := range groups {
		summary += fmt.Sprintf("  Group %d: %d channels, %d samples at %.1f Hz",
			i, len(g.Channels), g.NumberOfSamples, g.SamplingFrequency)
		if g.Label != "" {
			summary += fmt.Sprintf(" [%s]", g.Label)
		}
		if i < len(groups)-1 {
			summary += "\n"
		}
	}
	return summary
}
