package dataset

import (
	"encoding/binary"
	"fmt"

	"github.com/amrshadid/go-dicom/tag"
)

// GetVOILUTSequence retrieves the VOI LUT Sequence from the dataset.
// Returns the LUT parameters if present, nil otherwise.
func (ds *Dataset) GetVOILUTSequence() (*VOILUTParameters, error) {
	// VOI LUT Sequence tag is (0028,3010)
	voiLUTSeqTag := tag.New(0x0028, 0x3010)

	if !ds.HasSequence(voiLUTSeqTag) {
		return nil, fmt.Errorf("VOI LUT sequence not found")
	}

	seq, err := ds.GetSequence(voiLUTSeqTag)
	if err != nil {
		return nil, err
	}

	if seq.Length() == 0 {
		return nil, fmt.Errorf("VOI LUT sequence is empty")
	}

	// Get first item in sequence
	item, err := seq.Get(0)
	if err != nil {
		return nil, err
	}

	itemDS, ok := item.(*Dataset)
	if !ok {
		return nil, fmt.Errorf("VOI LUT sequence item is not a dataset")
	}

	// Parse LUT Descriptor (0028,3002) - required
	descriptorTag := tag.New(0x0028, 0x3002)
	descriptorBytes := itemDS.GetValue(descriptorTag)
	if descriptorBytes == nil {
		return nil, fmt.Errorf("LUT descriptor not found")
	}

	var descriptor [3]uint16
	if len(descriptorBytes) < 6 {
		return nil, fmt.Errorf("LUT descriptor too short")
	}
	descriptor[0] = binary.LittleEndian.Uint16(descriptorBytes[0:2]) // Number of entries
	descriptor[1] = binary.LittleEndian.Uint16(descriptorBytes[2:4]) // First mapped value
	descriptor[2] = binary.LittleEndian.Uint16(descriptorBytes[4:6]) // Bits per entry

	// Parse LUT Data (0028,3006) - required
	dataTag := tag.New(0x0028, 0x3006)
	dataBytes := itemDS.GetValue(dataTag)
	if dataBytes == nil {
		return nil, fmt.Errorf("LUT data not found")
	}

	// Convert bytes to uint16 array
	numEntries := int(descriptor[0])
	if numEntries == 0 {
		numEntries = 65536 // Special case: 0 means 65536
	}

	lutData := make([]uint16, numEntries)
	for i := 0; i < numEntries && i*2+1 < len(dataBytes); i++ {
		lutData[i] = binary.LittleEndian.Uint16(dataBytes[i*2 : i*2+2])
	}

	// Parse LUT Explanation (0028,3003) - optional
	explanationTag := tag.New(0x0028, 0x3003)
	explanationBytes := itemDS.GetValue(explanationTag)
	explanation := ""
	if explanationBytes != nil {
		explanation = string(explanationBytes)
	}

	return &VOILUTParameters{
		LUTData:        lutData,
		LUTDescriptor:  descriptor,
		LUTExplanation: explanation,
	}, nil
}

// ApplyVOILUTToPixelData draws every frame of a grayscale image as
// RenderFrame does with no options, its VOI LUT applied when it has one, and
// gives the 8-bit levels by frame, row and column as a [][][]uint8. A color
// image is an error.
//
// Deprecated: use RenderFrame, which draws an image for display with every
// stage of PS3.3 C.11 and gives the picture as an image.Image. Since 1.13
// this is RenderFrame frame by frame: until then it read signed samples as
// unsigned, applied no rescale, ignored MONOCHROME1 and fell back to a CT
// window of 40/400 for any image.
func (ds *Dataset) ApplyVOILUTToPixelData() (interface{}, error) {
	return ds.renderGrayFrames(nil)
}

// HasVOILUT checks if the dataset contains a VOI LUT Sequence.
func (ds *Dataset) HasVOILUT() bool {
	return ds.HasSequence(tag.New(0x0028, 0x3010))
}

// GetModalityLUT retrieves the Modality LUT Sequence.
// Modality LUT is different from VOI LUT - it's applied first for rescaling.
func (ds *Dataset) GetModalityLUT() (*VOILUTParameters, error) {
	// Modality LUT Sequence tag is (0028,3000)
	modalityLUTSeqTag := tag.New(0x0028, 0x3000)

	if !ds.HasSequence(modalityLUTSeqTag) {
		return nil, fmt.Errorf("modality LUT sequence not found")
	}

	seq, err := ds.GetSequence(modalityLUTSeqTag)
	if err != nil {
		return nil, err
	}

	if seq.Length() == 0 {
		return nil, fmt.Errorf("modality LUT sequence is empty")
	}

	// Get first item
	item, err := seq.Get(0)
	if err != nil {
		return nil, err
	}

	itemDS, ok := item.(*Dataset)
	if !ok {
		return nil, fmt.Errorf("modality LUT sequence item is not a dataset")
	}

	// Parse LUT Descriptor (0028,3002)
	descriptorTag := tag.New(0x0028, 0x3002)
	descriptorBytes := itemDS.GetValue(descriptorTag)
	if descriptorBytes == nil {
		return nil, fmt.Errorf("LUT descriptor not found")
	}

	var descriptor [3]uint16
	if len(descriptorBytes) < 6 {
		return nil, fmt.Errorf("LUT descriptor too short")
	}
	descriptor[0] = binary.LittleEndian.Uint16(descriptorBytes[0:2])
	descriptor[1] = binary.LittleEndian.Uint16(descriptorBytes[2:4])
	descriptor[2] = binary.LittleEndian.Uint16(descriptorBytes[4:6])

	// Parse LUT Data (0028,3006)
	dataTag := tag.New(0x0028, 0x3006)
	dataBytes := itemDS.GetValue(dataTag)
	if dataBytes == nil {
		return nil, fmt.Errorf("LUT data not found")
	}

	numEntries := int(descriptor[0])
	if numEntries == 0 {
		numEntries = 65536
	}

	lutData := make([]uint16, numEntries)
	for i := 0; i < numEntries && i*2+1 < len(dataBytes); i++ {
		lutData[i] = binary.LittleEndian.Uint16(dataBytes[i*2 : i*2+2])
	}

	// Parse explanation
	explanationTag := tag.New(0x0028, 0x3003)
	explanationBytes := itemDS.GetValue(explanationTag)
	explanation := ""
	if explanationBytes != nil {
		explanation = string(explanationBytes)
	}

	return &VOILUTParameters{
		LUTData:        lutData,
		LUTDescriptor:  descriptor,
		LUTExplanation: explanation,
	}, nil
}

// HasModalityLUT checks if the dataset contains a Modality LUT Sequence.
func (ds *Dataset) HasModalityLUT() bool {
	return ds.HasSequence(tag.New(0x0028, 0x3000))
}

// ApplyPresentationLUT draws every frame of a grayscale image through the
// whole grayscale pipeline as RenderFrame does with no options: Modality LUT
// or rescale, VOI LUT or window, and Presentation LUT (PS3.3 C.11), and gives
// the 8-bit levels by frame, row and column as a [][][]uint8. A color image
// is an error.
//
// Deprecated: use RenderFrame, which draws an image for display with every
// stage of PS3.3 C.11 and gives the picture as an image.Image. Since 1.13
// this is RenderFrame frame by frame: until then it read signed samples as
// unsigned, applied no rescale, ignored MONOCHROME1 and fell back to a CT
// window of 40/400 for any image.
func (ds *Dataset) ApplyPresentationLUT() (interface{}, error) {
	return ds.renderGrayFrames(nil)
}
