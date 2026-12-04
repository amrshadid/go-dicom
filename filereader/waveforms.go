package filereader

import (
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/waveforms"
)

// WaveformSequenceTag is the DICOM tag (5400,0100) that contains waveform data.
const WaveformSequenceTag = tag.Tag(0x54000100)

// GetWaveforms extracts waveform groups from the DICOM file: each item of
// its Waveform Sequence, read as dataelem's WaveformSequenceToGroups reads
// it. The file's data set holds values little endian whatever its transfer
// syntax, so they are read so.
func (df *DICOMFile) GetWaveforms() ([]*waveforms.WaveformGroup, error) {
	if !df.HasWaveforms() {
		return []*waveforms.WaveformGroup{}, nil
	}
	ds := df.GetDataset()
	if ds == nil {
		return nil, fmt.Errorf("the file has no data set to read waveforms from")
	}
	return ds.GetWaveforms(binary.LittleEndian)
}

// HasWaveforms checks if the DICOM file contains waveform data.
// Waveforms are stored in the Waveform Sequence (tag 5400,0100).
func (df *DICOMFile) HasWaveforms() bool {
	for _, elem := range df.DataElements {
		if elem.Tag == WaveformSequenceTag {
			return true
		}
	}
	return false
}

// GetWaveformCount returns the number of waveform groups in the file.
func (df *DICOMFile) GetWaveformCount() int {
	waveforms, err := df.GetWaveforms()
	if err != nil {
		return 0
	}
	return len(waveforms)
}

// GetWaveformSummary returns a human-readable summary of waveforms in the file.
func (df *DICOMFile) GetWaveformSummary() string {
	if !df.HasWaveforms() {
		return "No waveforms in file"
	}

	groups, err := df.GetWaveforms()
	if err != nil {
		return fmt.Sprintf("Error reading waveforms: %v", err)
	}

	if len(groups) == 0 {
		return "Waveform sequence is empty"
	}

	summary := fmt.Sprintf("File contains %d waveform group(s):\n", len(groups))
	for i, group := range groups {
		summary += fmt.Sprintf("  Group %d: %d channels, %d samples at %.1f Hz",
			i, group.NumberOfWaveformChannels, group.NumberOfSamples, group.SamplingFrequency)
		if group.MultiplexGroupLabel != "" {
			summary += fmt.Sprintf(" [%s]", group.MultiplexGroupLabel)
		}
		if group.WaveformOriginality != "" {
			summary += fmt.Sprintf(" (%s)", group.WaveformOriginality)
		}
		if i < len(groups)-1 {
			summary += "\n"
		}
	}

	return summary
}
