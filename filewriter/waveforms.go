package filewriter

import (
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// WaveformSequenceTag is the DICOM tag (5400,0100) that contains waveform data.
const WaveformSequenceTag = tag.Tag(0x54000100)

// DICOMFileWriterWithWaveforms extends DICOMFileWriter with waveform writing support.
type DICOMFileWriterWithWaveforms struct {
	*DICOMFileWriter
	waveformGroups []*waveforms.WaveformGroup
}

// NewDICOMFileWriterWithWaveforms creates a new DICOM file writer with waveform support.
//
// Parameters:
//   - dfw: An existing DICOMFileWriter
//
// Example:
//
//	baseWriter := filewriter.NewDICOMFileWriter(filebaseWriter)
//	writer := filewriter.NewDICOMFileWriterWithWaveforms(baseWriter)
func NewDICOMFileWriterWithWaveforms(dfw *DICOMFileWriter) *DICOMFileWriterWithWaveforms {
	if dfw == nil {
		return nil
	}

	return &DICOMFileWriterWithWaveforms{
		DICOMFileWriter: dfw,
		waveformGroups:  make([]*waveforms.WaveformGroup, 0),
	}
}

// AddWaveform adds a waveform group to be written to the DICOM file.
//
// Waveform groups will be written as a Waveform Sequence (5400,0100) when
// WriteDataElements is called.
//
// Parameters:
//   - wf: The WaveformGroup to add
//
// Returns:
//   - Error if the waveform is invalid
//
// Example:
//
//	wf := &waveforms.WaveformGroup{
//	    NumberOfWaveformChannels: 2,
//	    NumberOfSamples:          1000,
//	    SamplingFrequency:        500.0,
//	    WaveformOriginality:      "ORIGINAL",
//	    WaveformData:             [][]int16{{...}, {...}},
//	}
//	err := writer.AddWaveform(wf)
func (dfww *DICOMFileWriterWithWaveforms) AddWaveform(wf *waveforms.WaveformGroup) error {
	if wf == nil {
		return fmt.Errorf("waveform group is nil")
	}

	if _, err := dataelem.WaveformGroupToMultiplex(wf); err != nil {
		return fmt.Errorf("invalid waveform group: %w", err)
	}

	dfww.waveformGroups = append(dfww.waveformGroups, wf)
	return nil
}

// AddWaveforms adds multiple waveform groups at once.
//
// Parameters:
//   - groups: Slice of WaveformGroup structs to add
//
// Returns:
//   - Error if any waveform is invalid
//
// Example:
//
//	groups := []*waveforms.WaveformGroup{wf1, wf2}
//	err := writer.AddWaveforms(groups)
func (dfww *DICOMFileWriterWithWaveforms) AddWaveforms(groups []*waveforms.WaveformGroup) error {
	if len(groups) == 0 {
		return fmt.Errorf("no waveform groups provided")
	}

	for i, wf := range groups {
		if err := dfww.AddWaveform(wf); err != nil {
			return fmt.Errorf("failed to add waveform group %d: %w", i, err)
		}
	}

	return nil
}

// GetWaveforms returns all waveform groups that will be written.
func (dfww *DICOMFileWriterWithWaveforms) GetWaveforms() []*waveforms.WaveformGroup {
	return dfww.waveformGroups
}

// ClearWaveforms removes all waveform groups.
func (dfww *DICOMFileWriterWithWaveforms) ClearWaveforms() {
	dfww.waveformGroups = make([]*waveforms.WaveformGroup, 0)
}

// HasWaveforms returns true if any waveform groups have been added.
func (dfww *DICOMFileWriterWithWaveforms) HasWaveforms() bool {
	return len(dfww.waveformGroups) > 0
}

// WriteWaveformSequence adds the Waveform Sequence element to the file.
//
// This should be called as part of writing the dataset. It creates the
// Waveform Sequence (5400,0100) of the Waveform Module (PS3.3 C.10.9) with
// all waveform groups, through the same path as any data set: its elements
// in tag order, in the file's transfer syntax and byte order.
//
// Returns:
//   - Error if writing fails
//
// Example:
//
//	writer.AddWaveforms(groups)
//	err := writer.WriteWaveformSequence()
func (dfww *DICOMFileWriterWithWaveforms) WriteWaveformSequence() error {
	if len(dfww.waveformGroups) == 0 {
		return nil // Nothing to write
	}
	ds := dataset.NewDataset()
	if err := ds.AddWaveforms(dfww.waveformGroups, binary.LittleEndian); err != nil {
		return fmt.Errorf("failed to create waveform sequence: %w", err)
	}
	return dfww.AddDataElements(ElementsFromDataset(ds))
}

// GetWaveformSummary returns a human-readable summary of waveforms to be written.
//
// Example:
//
//	writer.AddWaveforms(groups)
//	summary := writer.GetWaveformSummary()
//	fmt.Println(summary)
//	// Output: 2 waveform group(s) will be written:
//	//   Group 0: 12 channels, 5000 samples at 500.0 Hz
//	//   Group 1: 8 channels, 10000 samples at 1000.0 Hz
func (dfww *DICOMFileWriterWithWaveforms) GetWaveformSummary() string {
	if len(dfww.waveformGroups) == 0 {
		return "No waveforms to write"
	}

	summary := fmt.Sprintf("%d waveform group(s) will be written:\n", len(dfww.waveformGroups))
	for i, group := range dfww.waveformGroups {
		summary += fmt.Sprintf("  Group %d: %d channels, %d samples at %.1f Hz",
			i, group.NumberOfWaveformChannels, group.NumberOfSamples, group.SamplingFrequency)
		if group.MultiplexGroupLabel != "" {
			summary += fmt.Sprintf(" [%s]", group.MultiplexGroupLabel)
		}
		if group.WaveformOriginality != "" {
			summary += fmt.Sprintf(" (%s)", group.WaveformOriginality)
		}
		if i < len(dfww.waveformGroups)-1 {
			summary += "\n"
		}
	}

	return summary
}
