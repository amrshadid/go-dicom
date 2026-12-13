package dataset

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/amrshadid/go-dicom/internal/video"
	"math"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/encaps"
	"github.com/amrshadid/go-dicom/internal/pixelsize"
	"github.com/amrshadid/go-dicom/pixels"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// GetPixelDataInfo extracts pixel data metadata from the dataset.
// Returns an error if required pixel data tags are missing.
//
// RescaleSlope and RescaleIntercept hold Rescale Slope (0028,1053) and Rescale
// Intercept (0028,1052), and 1 and 0 when the image has none: an absent slope
// means no scaling, not a slope of 0. An enhanced multi-frame image holds them
// per frame in the functional groups, so there the fields hold frame 0's values
// (its own group, or else the shared one) and later frames can differ; the
// rescale of a frame is part of what RenderFrame applies.
func (ds *Dataset) GetPixelDataInfo() (*PixelDataInfo, error) {
	info, err := ds.pixelDescription()
	if err != nil {
		return nil, err
	}

	// Every size worked out from these is an int. A header can describe more
	// than an int holds, and on a 32-bit platform a 65535 by 65535 image
	// already does: the product wraps, and what wraps passes for a small
	// image until something indexes past it (#258).
	bits := uint64(1)
	for _, n := range []int{info.Rows, info.Columns, info.SamplesPerPixel, info.BitsAllocated, info.NumberOfFrames} {
		if n <= 0 {
			continue
		}
		if bits > uint64(math.MaxInt)/uint64(n) {
			return nil, pixelSizeOverflowError{fmt.Sprintf("pixel data of %dx%d, %d sample(s) of %d bits and %d frame(s) is larger than this platform can address",
				info.Rows, info.Columns, info.SamplesPerPixel, info.BitsAllocated, info.NumberOfFrames)}
		}
		bits *= uint64(n)
	}

	// Calculate bytes per frame
	info.BytesPerFrame = (info.Rows * info.Columns * info.SamplesPerPixel * info.BitsAllocated) / 8

	return info, nil
}

// pixelDescription reads the pixel description of the header, without
// GetPixelDataInfo's check that its sizes fit an int: DecodedPixelSize counts
// in int64, and on a 32-bit platform still answers for an image larger than
// the platform can address. BytesPerFrame is left 0.
func (ds *Dataset) pixelDescription() (*PixelDataInfo, error) {
	info := &PixelDataInfo{
		BitsAllocated:       8,
		BitsStored:          8,
		Rows:                0,
		Columns:             0,
		NumberOfFrames:      1,
		SamplesPerPixel:     1,
		PixelRepresentation: 0,
	}

	// BitsAllocated (0028,0100) - required
	if bitsAllocElem, ok := ds.Get(tag.New(0x0028, 0x0100)); ok {
		if val, err := extractUintValue(bitsAllocElem); err == nil {
			info.BitsAllocated = int(val)
		}
	}

	// BitsStored (0028,0101)
	if bitsStoredElem, ok := ds.Get(tag.New(0x0028, 0x0101)); ok {
		if val, err := extractUintValue(bitsStoredElem); err == nil {
			info.BitsStored = int(val)
		}
	}

	// PlanarConfiguration (0028,0006) — only meaningful when SamplesPerPixel > 1.
	//
	// The field existed on PixelDataInfo and was never read from the data set, so
	// it was always 0 and color-by-plane images came back with their channels
	// scrambled: the first pixel reading as the first three reds.
	if planarElem, ok := ds.Get(tag.New(0x0028, 0x0006)); ok {
		if val, err := extractUintValue(planarElem); err == nil {
			info.PlanarConfiguration = int(val)
		}
	}

	// HighBit (0028,0102)
	if highBitElem, ok := ds.Get(tag.New(0x0028, 0x0102)); ok {
		if val, err := extractUintValue(highBitElem); err == nil {
			info.HighBit = int(val)
		}
	}

	// Rows (0028,0010) - required
	if rowsElem, ok := ds.Get(tag.New(0x0028, 0x0010)); ok {
		if val, err := extractUintValue(rowsElem); err == nil {
			info.Rows = int(val)
		}
	}

	// Columns (0028,0011) - required
	if colsElem, ok := ds.Get(tag.New(0x0028, 0x0011)); ok {
		if val, err := extractUintValue(colsElem); err == nil {
			info.Columns = int(val)
		}
	}

	// NumberOfFrames (0028,0008) - optional, default 1
	if framesElem, ok := ds.Get(tag.New(0x0028, 0x0008)); ok {
		if val, err := extractStringValue(framesElem); err == nil {
			frames, err := strconv.Atoi(strings.TrimSpace(val))
			switch {
			case err == nil && frames > 0:
				info.NumberOfFrames = frames
			case errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(strings.TrimSpace(val), "-"):
				// More frames than an int holds is more than any data holds:
				// the count is kept as the largest, for the check against the
				// data to refuse, as it does on a 64-bit build.
				info.NumberOfFrames = math.MaxInt
			}
		}
	}

	// SamplesPerPixel (0028,0002) - optional, default 1
	if samplesElem, ok := ds.Get(tag.New(0x0028, 0x0002)); ok {
		if val, err := extractUintValue(samplesElem); err == nil {
			info.SamplesPerPixel = int(val)
		}
	}

	// PixelRepresentation (0028,0103) - 0 unsigned, 1 signed
	if pixrepElem, ok := ds.Get(tag.New(0x0028, 0x0103)); ok {
		if val, err := extractUintValue(pixrepElem); err == nil {
			info.PixelRepresentation = int(val)
		}
	}

	// PhotometricInterpretation (0028,0004) - optional
	if photomElem, ok := ds.Get(tag.New(0x0028, 0x0004)); ok {
		if val, err := extractStringValue(photomElem); err == nil {
			info.PhotometricInterpretation = val
		}
	}

	// Rescale Slope (0028,1053) and Intercept (0028,1052). They were never read
	// from the data set, so both were 0 for every image and a slope of 0 turned
	// each pixel into the intercept.
	info.RescaleSlope, info.RescaleIntercept = rescaleOf(ds, 0)

	// Validate required fields
	if info.Rows == 0 || info.Columns == 0 {
		return nil, fmt.Errorf("invalid pixel dimensions: rows=%d, columns=%d", info.Rows, info.Columns)
	}

	return info, nil
}

// PixelArray returns the pixel data as a multi-dimensional array interface.
//
// Color samples are flattened into the column dimension: a 100x100 RGB frame
// comes back as 100 rows of 300 values, with each pixel's samples adjacent.
// That differs from PixelDataShape, which reports color data as four
// dimensions. Use PixelArrayBySample for that shape.
//
// The return type depends on BitsAllocated:
//   - For 8-bit: returns [][][]uint8 (frames, rows, cols) for grayscale or [][][][][]uint8 (frames, rows, cols, samples)
//   - For 16-bit: returns [][][]uint16 (frames, rows, cols) for grayscale
//   - For 32-bit: returns [][][]uint32 (frames, rows, cols) for grayscale
//   - For Float Pixel Data (7FE0,0008): returns [][][]float32, and for
//     Double Float Pixel Data (7FE0,0009) [][][]float64, every value as
//     stored, NaN and the infinities included (PS3.3 C.7.6.24, C.7.6.25)
//
// The type follows Bits Allocated alone. (0028,0103) Pixel Representation is
// not consulted, so a signed image comes back in an unsigned type and a sample
// of -2016 reads as 63520. The values are the stored bits and are not wrong;
// the type does not say how to read them. PixelArrayInterpreted applies Pixel
// Representation and returns a signed array for a signed data set.
//
// For single-frame images, the first dimension is 1.
// Returns error if pixel data is not present or cannot be parsed.
// Leverages the pixels module for efficient data access when appropriate.
func (ds *Dataset) PixelArray() (interface{}, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}
	if bits := ds.floatSamples(); bits != 0 {
		return ds.floatPixelArray(info, bits, false)
	}

	pixelBytes, err := ds.pixelBytesForDecoding(info)
	if err != nil {
		return nil, err
	}

	if info.BitsAllocated != 1 {
		if err := checkFramesHeld(pixelBytes, info); err != nil {
			return nil, err
		}
	}

	// Parse based on bit depth
	switch info.BitsAllocated {
	case 1:
		return parsePixelData1Bit(pixelBytes, info)
	case 8:
		return parsePixelData8Bit(pixelBytes, info)
	case 16:
		return parsePixelData16Bit(pixelBytes, info)
	case 32:
		return parsePixelData32Bit(pixelBytes, info)
	case 64:
		return parsePixelData64Bit(pixelBytes, info)
	default:
		return nil, fmt.Errorf("unsupported bit depth: %d", info.BitsAllocated)
	}
}

// PixelArrayWithAccessor returns pixel data using the pixels module Accessor for efficient random access.
// This is preferred when you need to read individual pixels or groups of pixels.
// Returns error if pixel data is invalid or inaccessible.
func (ds *Dataset) PixelArrayWithAccessor() (*pixels.Accessor, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	// Get pixel data element
	pixelDataElem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, fmt.Errorf("pixel data element (7FE0,0010) not found")
	}

	pixelBytes, err := extractBytesValue(pixelDataElem)
	if err != nil {
		return nil, fmt.Errorf("failed to extract pixel data bytes: %w", err)
	}

	// Create PixelData struct for the pixels module
	pd := pixels.NewPixelData(pixelBytes, uint32(info.Rows), uint32(info.Columns))
	pd.BitsAllocated = uint16(info.BitsAllocated)
	pd.BitsStored = uint16(info.BitsStored)
	pd.HighBit = uint16(info.HighBit)
	pd.NumberOfFrames = uint32(info.NumberOfFrames)
	pd.SamplesPerPixel = uint16(info.SamplesPerPixel)
	pd.PixelRepresentation = uint16(info.PixelRepresentation)
	pd.PhotometricInterpretation = info.PhotometricInterpretation
	pd.LittleEndian = true // DICOM default

	// Validate pixel data using pixels module validator
	validator := pixels.NewValidator()
	if err := validator.ValidatePixelData(pd); err != nil {
		return nil, fmt.Errorf("pixel data validation failed: %w", err)
	}

	// Return accessor for efficient pixel access
	return pixels.NewAccessor(pd), nil
}

// PixelDataShape returns the shape of the pixel array as [frames, rows, cols] or
// [frames, rows, cols, samples] for multi-sample data.
func (ds *Dataset) PixelDataShape() ([]int, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	if info.SamplesPerPixel > 1 {
		return []int{info.NumberOfFrames, info.Rows, info.Columns, info.SamplesPerPixel}, nil
	}
	return []int{info.NumberOfFrames, info.Rows, info.Columns}, nil
}

// RawPixelData returns the raw pixel data as a byte slice.
func (ds *Dataset) RawPixelData() ([]byte, error) {
	pixelDataElem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, fmt.Errorf("pixel data element (7FE0,0010) not found")
	}

	return extractBytesValue(pixelDataElem)
}

// DecodedPixelData returns the pixel data as native, uncompressed bytes,
// decompressing it if the data set's transfer syntax says it is compressed.
//
// This is what RawPixelData is not: that returns the element's value as stored,
// which for a compressed instance is encapsulated fragments rather than pixels.
// Anything that has to hand pixel data to something expecting an uncompressed
// layout — writing a native file, or sending over a presentation context that
// negotiated an uncompressed syntax — needs this instead.
//
// It fails rather than returning the compressed bytes when no decoder is
// available for the syntax, because bytes that are not pixels are worse than an
// error to whatever receives them.
func (ds *Dataset) DecodedPixelData() ([]byte, error) {
	return ds.DecodedPixelDataContext(context.Background())
}

// DecodedPixelDataContext is DecodedPixelData under ctx, which can stop it:
// once ctx is done it returns an error that is ctx's to errors.Is, and no
// bytes. It is looked at before each frame and given to each frame's
// decoder (compress.ContextFrameDecompressor).
func (ds *Dataset) DecodedPixelDataContext(ctx context.Context) ([]byte, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}
	return ds.pixelBytesForDecodingContext(ctx, info)
}

// ExtractEncapsulatedFrames extracts individual frames from encapsulated (compressed) pixel data.
// Uses the encaps module Parser and Extractor for standard DICOM encapsulation handling.
// Returns the extracted frame data as bytes.
func (ds *Dataset) ExtractEncapsulatedFrames() (*compress.EncapsulatedData, error) {
	// Get raw pixel data element
	pixelDataElem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, fmt.Errorf("pixel data element (7FE0,0010) not found")
	}

	pixelBytes, err := extractBytesValue(pixelDataElem)
	if err != nil {
		return nil, fmt.Errorf("failed to extract pixel data bytes: %w", err)
	}

	// Parse encapsulated data using encaps module
	reader := bytes.NewReader(pixelBytes)
	parser := encaps.NewParser(reader, true) // DICOM default is little-endian
	encData, err := parser.ParseEncapsulatedData()
	if err != nil {
		return nil, fmt.Errorf("failed to parse encapsulated data: %w", err)
	}

	return encData, nil
}

// GetEncapsulatedFrame extracts a specific frame from encapsulated pixel data.
// frameIndex is 0-based. Returns the frame data as compressed bytes.
func (ds *Dataset) GetEncapsulatedFrame(frameIndex int) ([]byte, error) {
	encData, err := ds.ExtractEncapsulatedFrames()
	if err != nil {
		return nil, err
	}

	// The table alone does not say how many frames there are.
	if info, err := ds.GetPixelDataInfo(); err == nil {
		encData.NumberOfFrames = info.NumberOfFrames
	}

	// Extract specific frame using encaps module extractor
	extractor := encaps.NewExtractor(encData)
	return extractor.ExtractFrame(frameIndex)
}

// GetEncapsulationStatistics returns information about the encapsulated pixel data structure.
// Useful for understanding frame count, fragment organization, and data distribution.
func (ds *Dataset) GetEncapsulationStatistics() (*encaps.Statistics, error) {
	encData, err := ds.ExtractEncapsulatedFrames()
	if err != nil {
		return nil, err
	}

	// Get statistics using encaps module
	stats := encaps.GetStatistics(encData)
	return stats, nil
}

// IterFrames returns a channel that yields each frame of pixel data.
// Only useful for multi-frame images.
func (ds *Dataset) IterFrames() (<-chan [][][]uint16, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	if info.BitsAllocated != 16 {
		return nil, fmt.Errorf("IterFrames only supports 16-bit pixel data")
	}

	pixelBytes, err := ds.RawPixelData()
	if err != nil {
		return nil, err
	}

	ch := make(chan [][][]uint16, 1)

	go func() {
		defer close(ch)
		frameSize := info.BytesPerFrame
		offset := 0

		for frame := 0; frame < info.NumberOfFrames; frame++ {
			if offset+frameSize > len(pixelBytes) {
				return
			}

			frameData := make([][][]uint16, info.Rows)
			for row := 0; row < info.Rows; row++ {
				frameData[row] = make([][]uint16, info.Columns)
				for col := 0; col < info.Columns; col++ {
					pixel := binary.LittleEndian.Uint16(pixelBytes[offset : offset+2])
					frameData[row][col] = []uint16{pixel}
					offset += 2
				}
			}

			ch <- frameData
		}
	}()

	return ch, nil
}

// GetPixelStatistics returns statistical analysis of pixel data using the pixels module Calculator.
// This is useful for analyzing image properties like min/max/mean intensity values.
// For large images, use GetPixelStatisticsSampled instead.
func (ds *Dataset) GetPixelStatistics() (*pixels.Statistics, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	// Get pixel data element
	pixelDataElem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, fmt.Errorf("pixel data element (7FE0,0010) not found")
	}

	pixelBytes, err := extractBytesValue(pixelDataElem)
	if err != nil {
		return nil, fmt.Errorf("failed to extract pixel data bytes: %w", err)
	}

	// Create PixelData struct for the pixels module
	pd := pixels.NewPixelData(pixelBytes, uint32(info.Rows), uint32(info.Columns))
	pd.BitsAllocated = uint16(info.BitsAllocated)
	pd.BitsStored = uint16(info.BitsStored)
	pd.HighBit = uint16(info.HighBit)
	pd.NumberOfFrames = uint32(info.NumberOfFrames)
	pd.SamplesPerPixel = uint16(info.SamplesPerPixel)
	pd.PixelRepresentation = uint16(info.PixelRepresentation)
	pd.PhotometricInterpretation = info.PhotometricInterpretation
	pd.LittleEndian = true // DICOM default

	// Calculate statistics using pixels module calculator
	calculator := pixels.NewCalculator(pd)
	return calculator.CalculateStatistics()
}

// GetPixelStatisticsSampled returns statistical analysis based on a sample of pixel data.
// sampleRate should be between 0.0 and 1.0 (e.g., 0.1 for 10% sample).
// Useful for analyzing very large images without computing all pixels.
func (ds *Dataset) GetPixelStatisticsSampled(sampleRate float64) (*pixels.Statistics, error) {
	if sampleRate <= 0.0 || sampleRate > 1.0 {
		return nil, fmt.Errorf("sample rate must be between 0.0 and 1.0, got %v", sampleRate)
	}

	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	// Get pixel data element
	pixelDataElem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, fmt.Errorf("pixel data element (7FE0,0010) not found")
	}

	pixelBytes, err := extractBytesValue(pixelDataElem)
	if err != nil {
		return nil, fmt.Errorf("failed to extract pixel data bytes: %w", err)
	}

	// Create PixelData struct for the pixels module
	pd := pixels.NewPixelData(pixelBytes, uint32(info.Rows), uint32(info.Columns))
	pd.BitsAllocated = uint16(info.BitsAllocated)
	pd.BitsStored = uint16(info.BitsStored)
	pd.HighBit = uint16(info.HighBit)
	pd.NumberOfFrames = uint32(info.NumberOfFrames)
	pd.SamplesPerPixel = uint16(info.SamplesPerPixel)
	pd.PixelRepresentation = uint16(info.PixelRepresentation)
	pd.PhotometricInterpretation = info.PhotometricInterpretation
	pd.LittleEndian = true // DICOM default

	// Calculate sampled statistics using pixels module calculator
	calculator := pixels.NewCalculator(pd)
	return calculator.CalculateStatisticsSampled(sampleRate)
}

// Helper functions

// parsePixelData1Bit unpacks single-bit pixel data, which is how Segmentation
// objects and overlays store a mask.
//
// The bits run continuously across the whole frame, least significant first
// within each byte, with no padding between rows — so a row does not begin on a
// byte boundary unless its width happens to be a multiple of eight, and
// unpacking row by row would shear the image.
func parsePixelData1Bit(data []byte, info *PixelDataInfo) ([][][]uint8, error) {
	perFrame := info.Rows * info.Columns * info.SamplesPerPixel
	total := perFrame * info.NumberOfFrames
	need := total/8 + min(total%8, 1) // (total + 7) / 8 wraps when total is near MaxInt
	if len(data) < need {
		return nil, fmt.Errorf("pixel data holds %d bytes, need %d for %d frames of %dx%d single-bit samples",
			len(data), need, info.NumberOfFrames, info.Rows, info.Columns)
	}

	out := make([][][]uint8, info.NumberOfFrames)
	cols := info.Columns * info.SamplesPerPixel
	for f := range out {
		samples := UnpackFrameBits(data, f, info.Rows, cols)
		out[f] = make([][]uint8, info.Rows)
		for r := range out[f] {
			out[f][r] = samples[r*cols : (r+1)*cols : (r+1)*cols]
		}
	}
	return out, nil
}

// checkFramesHeld reports an error when data cannot hold the frames the header
// declares, before the list of frames is made: Number of Frames is the file's
// claim, and a count of a billion would otherwise be a 24 GB allocation for
// data of a few bytes (a larger one, a panic). Rows, Columns, Samples per
// Pixel and Bits Allocated give the size of a frame, as BytesPerFrame.
func checkFramesHeld(data []byte, info *PixelDataInfo) error {
	if info.BytesPerFrame <= 0 {
		return fmt.Errorf("pixel data describes frames of no size: %d rows, %d columns, %d sample(s) of %d bits",
			info.Rows, info.Columns, info.SamplesPerPixel, info.BitsAllocated)
	}
	if len(data)/info.BytesPerFrame < info.NumberOfFrames {
		return fmt.Errorf("pixel data holds %d bytes, fewer than %d frames of %d bytes", len(data), info.NumberOfFrames, info.BytesPerFrame)
	}
	return nil
}

func parsePixelData8Bit(data []byte, info *PixelDataInfo) ([][][]uint8, error) {
	result := make([][][]uint8, info.NumberOfFrames)

	offset := 0
	for frame := 0; frame < info.NumberOfFrames; frame++ {
		result[frame] = make([][]uint8, info.Rows)
		for row := 0; row < info.Rows; row++ {
			result[frame][row] = make([]uint8, info.Columns*info.SamplesPerPixel)
			for col := 0; col < info.Columns*info.SamplesPerPixel; col++ {
				if offset >= len(data) {
					return nil, fmt.Errorf("insufficient pixel data at frame %d, row %d, col %d", frame, row, col)
				}
				result[frame][row][col] = data[offset]
				offset++
			}
		}
	}

	return result, nil
}

func parsePixelData16Bit(data []byte, info *PixelDataInfo) ([][][]uint16, error) {
	if len(data)%2 != 0 {
		return nil, fmt.Errorf("pixel data length is not even for 16-bit data")
	}

	result := make([][][]uint16, info.NumberOfFrames)
	offset := 0

	for frame := 0; frame < info.NumberOfFrames; frame++ {
		result[frame] = make([][]uint16, info.Rows)
		for row := 0; row < info.Rows; row++ {
			result[frame][row] = make([]uint16, info.Columns*info.SamplesPerPixel)
			for col := 0; col < info.Columns*info.SamplesPerPixel; col++ {
				if offset+1 >= len(data) {
					return nil, fmt.Errorf("insufficient pixel data at frame %d, row %d, col %d", frame, row, col)
				}
				result[frame][row][col] = binary.LittleEndian.Uint16(data[offset : offset+2])
				offset += 2
			}
		}
	}

	return result, nil
}

func parsePixelData32Bit(data []byte, info *PixelDataInfo) ([][][]uint32, error) {
	if len(data)%4 != 0 {
		return nil, fmt.Errorf("pixel data length is not divisible by 4 for 32-bit data")
	}

	result := make([][][]uint32, info.NumberOfFrames)
	offset := 0

	for frame := 0; frame < info.NumberOfFrames; frame++ {
		result[frame] = make([][]uint32, info.Rows)
		for row := 0; row < info.Rows; row++ {
			result[frame][row] = make([]uint32, info.Columns*info.SamplesPerPixel)
			for col := 0; col < info.Columns*info.SamplesPerPixel; col++ {
				if offset+3 >= len(data) {
					return nil, fmt.Errorf("insufficient pixel data at frame %d, row %d, col %d", frame, row, col)
				}
				result[frame][row][col] = binary.LittleEndian.Uint32(data[offset : offset+4])
				offset += 4
			}
		}
	}

	return result, nil
}

func parsePixelData64Bit(data []byte, info *PixelDataInfo) ([][][]uint64, error) {
	if len(data)%8 != 0 {
		return nil, fmt.Errorf("pixel data length is not divisible by 8 for 64-bit data")
	}

	result := make([][][]uint64, info.NumberOfFrames)
	offset := 0

	for frame := 0; frame < info.NumberOfFrames; frame++ {
		result[frame] = make([][]uint64, info.Rows)
		for row := 0; row < info.Rows; row++ {
			result[frame][row] = make([]uint64, info.Columns*info.SamplesPerPixel)
			for col := 0; col < info.Columns*info.SamplesPerPixel; col++ {
				if offset+7 >= len(data) {
					return nil, fmt.Errorf("insufficient pixel data at frame %d, row %d, col %d", frame, row, col)
				}
				result[frame][row][col] = binary.LittleEndian.Uint64(data[offset : offset+8])
				offset += 8
			}
		}
	}

	return result, nil
}

// Helper to extract uint value from data element
func extractUintValue(elem *dataelem.DataElement) (uint32, error) {
	if elem == nil {
		return 0, fmt.Errorf("element is nil")
	}

	value := elem.GetValue()
	if value == nil {
		return 0, fmt.Errorf("element value is nil")
	}

	// Handle different types
	switch v := value.(type) {
	case uint32:
		return v, nil
	case uint16:
		return uint32(v), nil
	case uint8:
		return uint32(v), nil
	case int:
		if v < 0 {
			return 0, fmt.Errorf("negative value: %d", v)
		}
		return uint32(v), nil
	case int64:
		if v < 0 {
			return 0, fmt.Errorf("negative value: %d", v)
		}
		return uint32(v), nil
	case []byte:
		if len(v) >= 2 {
			return uint32(binary.LittleEndian.Uint16(v)), nil
		}
		if len(v) == 1 {
			return uint32(v[0]), nil
		}
		return 0, fmt.Errorf("byte slice too short: %d bytes", len(v))
	case string:
		// Try to parse as integer string
		val, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("cannot parse string as uint: %s", v)
		}
		return uint32(val), nil
	default:
		return 0, fmt.Errorf("unsupported type for uint conversion: %T", v)
	}
}

// Helper to extract string value from data element
func extractStringValue(elem *dataelem.DataElement) (string, error) {
	if elem == nil {
		return "", fmt.Errorf("element is nil")
	}

	value := elem.GetValue()
	if value == nil {
		return "", fmt.Errorf("element value is nil")
	}

	// Trailing padding is stripped. PS3.5 §6.2 pads a text value to an even
	// length with a space, or with NUL for UI, and that padding is not part of
	// the value. Returning it untrimmed made NumberOfFrames of "2 " fail
	// strconv.Atoi, so every multi-frame image silently reported one frame —
	// and for a compressed image that means the frames after the first are
	// dropped without an error.
	//
	// Leading spaces go too: every caller reads a CS, IS, DS or UI value, in
	// which they are not significant either (PS3.5 6.2). Kept, a Photometric
	// Interpretation of " MONOCHROME1" was not recognized and the image was
	// drawn uninverted.
	switch v := value.(type) {
	case string:
		return strings.Trim(v, " \x00"), nil
	case []byte:
		return strings.Trim(string(v), " \x00"), nil
	case uint32, uint16, uint8, int, int64:
		return fmt.Sprintf("%v", v), nil
	default:
		return "", fmt.Errorf("unsupported type for string conversion: %T", v)
	}
}

// Helper to extract bytes value from data element
func extractBytesValue(elem *dataelem.DataElement) ([]byte, error) {
	if elem == nil {
		return nil, fmt.Errorf("element is nil")
	}

	value := elem.GetValue()
	if value == nil {
		return nil, fmt.Errorf("element value is nil")
	}

	// Handle different types
	switch v := value.(type) {
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	default:
		return nil, fmt.Errorf("unsupported type for bytes conversion: %T", v)
	}
}

// pixelBytesForDecoding returns the raw, uncompressed pixel buffer for this
// data set, decompressing encapsulated pixel data when necessary.
//
// PixelData under a compressed transfer syntax is not pixels: it is an
// encapsulation holding one or more compressed frames. Handing those bytes to
// the pixel parsers produced "insufficient pixel data at frame 0, row N, col M"
// on every compressed file, because the parsers were reading a JPEG or RLE
// stream as though it were samples.
func (ds *Dataset) pixelBytesForDecoding(info *PixelDataInfo) ([]byte, error) {
	return ds.pixelBytesForDecodingContext(context.Background(), info)
}

// pixelBytesForDecodingContext is pixelBytesForDecoding under ctx, which is
// looked at before each frame and given to a decoder that takes one
// (compress.ContextFrameDecompressor, compress.ContextDecompressor).
func (ds *Dataset) pixelBytesForDecodingContext(ctx context.Context, info *PixelDataInfo) ([]byte, error) {
	pixelDataElem, ok := ds.Get(tag.New(0x7FE0, 0x0010))
	if !ok {
		return nil, fmt.Errorf("pixel data element (7FE0,0010) not found")
	}

	pixelBytes, err := extractBytesValue(pixelDataElem)
	if err != nil {
		return nil, fmt.Errorf("failed to extract pixel data bytes: %w", err)
	}
	if len(pixelBytes) == 0 {
		return nil, fmt.Errorf("pixel data is empty")
	}

	compression, encapsulated := ds.pixelCompression(pixelBytes, info)
	if !encapsulated {
		// Native pixel data is laid out exactly as the header describes, so both
		// corrections belong here. Encapsulated data does not: a decoder's output
		// convention governs it, and the ones in this package already produce
		// pixel-interleaved little-endian samples.
		return normalizeNativePixelBytes(pixelBytes, info), nil
	}
	if compression == "" {
		if video.IsSyntax(ds.TransferSyntaxUID()) {
			return ds.decodedVideo(ctx, info)
		}
		return nil, ds.undecodedSyntax()
	}

	encData, err := ds.ExtractEncapsulatedFrames()
	if err != nil {
		return nil, fmt.Errorf("failed to read encapsulated pixel data: %w", err)
	}

	// A JPEG 2000 Part 2 codestream may hold several frames as its
	// components (PS3.5 A.4.4); see part2VolumeFrames.
	if isJPEG2000Part2(ds.TransferSyntaxUID()) {
		if out, err := part2VolumeFrames(ctx, encData, info); err != nil || out != nil {
			return out, err
		}
	}

	// A frame may span fragments (PS3.5 A.4). Decoding each fragment as a
	// frame failed on the first image that used it (#238).
	frames, err := encaps.Frames(encData, info.NumberOfFrames)
	if err != nil {
		return nil, err
	}

	// Single-bit frames of Deflated Image Frame Compression are each packed
	// by themselves, and are joined bit by bit below rather than byte by byte.
	bitFrames := info.BitsAllocated == 1 && compression == compress.DEFLATED_IMAGE_FRAME
	var out []byte
	var decoded [][]byte
	for i, fragment := range frames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		frame, err := decompressPixelFrameContext(ctx, compression, fragment, info)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			return nil, fmt.Errorf("failed to decode %s frame %d: %w", compression, i, err)
		}
		if bitFrames {
			decoded = append(decoded, frame)
		} else {
			out = append(out, frame...)
		}
	}
	if bitFrames {
		out = joinBitFrames(decoded, info.Rows*info.Columns*info.SamplesPerPixel)
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("encapsulated pixel data held no frames")
	}
	return out, nil
}

// joinBitFrames packs single-bit frames, each packed from bit 0 of its own
// first byte, into one run of bits, as native Pixel Data holds them (PS3.5
// 8.2): the second frame of a 3 by 5 image starts at bit 7 of the second
// byte, not at the third byte. Everything that reads single-bit samples from
// the whole value counts bits that way.
func joinBitFrames(frames [][]byte, bitsPerFrame int) []byte {
	out := make([]byte, (bitsPerFrame*len(frames)+7)/8)
	for i, f := range frames {
		copyBits(out, i*bitsPerFrame, f, 0, bitsPerFrame)
	}
	return out
}

// normalizeNativePixelBytes puts native pixel data into the layout every
// accessor above assumes: samples pixel-interleaved, little endian.
//
// Byte order is not its business: the reader converts a big endian file once,
// at the sample width, so the data set holds little endian samples whatever the
// file was (#124). This used to re-swap wide samples here, which fixed the
// accessor and left the data set itself wrong.
func normalizeNativePixelBytes(pixelBytes []byte, info *PixelDataInfo) []byte {
	pixelBytes = upsampleYBR422(pixelBytes, info)
	return deinterleavePlanes(pixelBytes, info)
}

// upsampleYBR422 expands horizontally subsampled chroma to one sample per pixel.
//
// YBR_FULL_422 native data stores a luminance for every pixel but a chroma pair
// for every second one, laid out Y1 Y2 Cb Cr per pixel pair — two bytes per
// pixel where SamplesPerPixel says three. Everything downstream sizes from
// SamplesPerPixel, so without expanding it here a frame is simply reported as
// too short, which is what it was.
//
// The chroma is replicated across the pair, which is what pydicom does and the
// only choice that needs no filter.
func upsampleYBR422(pixelBytes []byte, info *PixelDataInfo) []byte {
	if !pixelsize.NativeSubsampled(info.PhotometricInterpretation, info.SamplesPerPixel, 8) {
		return pixelBytes
	}
	if info.BitsAllocated != 8 {
		// Subsampling at other depths is not something encoders produce, and
		// guessing at the layout would be worse than the length error.
		return pixelBytes
	}

	pixels := info.Rows * info.Columns * info.NumberOfFrames
	if pixels <= 0 || pixels%2 != 0 {
		return pixelBytes
	}
	stored := pixels * 2
	if len(pixelBytes) < stored || len(pixelBytes) >= pixels*3 {
		// Either too short to be 4:2:2, or already full size — in which case the
		// attribute describes the color space but not a subsampled layout.
		return pixelBytes
	}

	out := make([]byte, pixels*3)
	for pair := 0; pair*4+3 < stored; pair++ {
		y1, y2 := pixelBytes[pair*4], pixelBytes[pair*4+1]
		cb, cr := pixelBytes[pair*4+2], pixelBytes[pair*4+3]
		i := pair * 6
		out[i], out[i+1], out[i+2] = y1, cb, cr
		out[i+3], out[i+4], out[i+5] = y2, cb, cr
	}
	return out
}

// deinterleavePlanes converts color-by-plane pixel data to color-by-pixel.
//
// Planar Configuration 1 stores every red sample, then every green, then every
// blue. The accessors above all assume the interleaved form, so without this a
// color image comes back with its channels scrambled — the first pixel reading
// as the first three reds rather than as one pixel's red, green and blue.
func deinterleavePlanes(pixelBytes []byte, info *PixelDataInfo) []byte {
	if info.PlanarConfiguration != 1 || info.SamplesPerPixel < 2 {
		return pixelBytes
	}
	width := info.BitsAllocated / 8
	if width < 1 {
		return pixelBytes
	}

	samples := info.SamplesPerPixel
	perFrame := info.Rows * info.Columns
	frameBytes := perFrame * samples * width
	if perFrame <= 0 || frameBytes <= 0 || len(pixelBytes) < frameBytes {
		// Not enough to reorder safely; the callers below report the shortfall
		// with the sizes involved, which is more use than a silent reshuffle.
		return pixelBytes
	}

	out := make([]byte, len(pixelBytes))
	copy(out, pixelBytes)

	for frame := 0; frame+frameBytes <= len(pixelBytes); frame += frameBytes {
		src := pixelBytes[frame : frame+frameBytes]
		dst := out[frame : frame+frameBytes]
		for sample := 0; sample < samples; sample++ {
			plane := src[sample*perFrame*width:]
			for pixel := 0; pixel < perFrame; pixel++ {
				copy(dst[(pixel*samples+sample)*width:], plane[pixel*width:(pixel+1)*width])
			}
		}
	}
	return out
}

// pixelCompression reports how the pixel data is compressed and whether it is
// encapsulated.
//
// The transfer syntax is the authority, and readers record it on the data set.
// When it is absent — a Dataset assembled by hand, or received without one —
// the structure is used instead: encapsulated pixel data begins with an item
// tag, and raw pixel data is exactly as long as the image dimensions require.
func (ds *Dataset) pixelCompression(pixelBytes []byte, info *PixelDataInfo) (compress.CompressionType, bool) {
	if uid := ds.TransferSyntaxUID(); uid != "" {
		compression, err := compress.TransferSyntaxToCompressionType(uid)
		if err != nil {
			// A syntax with no decoder here, such as JPEG 2000 Part 2, whose
			// Pixel Data is fragments: encapsulated, of no known compression.
			// Taken for native, its fragments were read as samples, and the
			// refusal was a count of bytes ("holds 4330 bytes and the image
			// needs 8192") that named neither the syntax nor the reason, and
			// a redaction could have written black into the codestream.
			if compress.IsEncapsulated(uid) && looksEncapsulated(pixelBytes) {
				return "", true
			}
			return compress.UNCOMPRESSED, false
		}
		// Deflate compresses the whole data set, not the pixel element, so by
		// the time PixelData is in hand it is already raw.
		if compression == compress.UNCOMPRESSED || compression == compress.DEFLATE {
			return compression, false
		}
		return compression, true
	}

	expected := info.BytesPerFrame * info.NumberOfFrames
	if expected > 0 && len(pixelBytes) == expected {
		return compress.UNCOMPRESSED, false
	}
	if looksEncapsulated(pixelBytes) {
		return sniffPixelCompression(pixelBytes), true
	}
	return compress.UNCOMPRESSED, false
}

// looksEncapsulated reports whether Pixel Data begins as encapsulated data
// does: with the item that holds the Basic Offset Table (PS3.5 A.4).
func looksEncapsulated(pixelBytes []byte) bool {
	return len(pixelBytes) >= 8 && pixelBytes[0] == 0xFE && pixelBytes[1] == 0xFF &&
		pixelBytes[2] == 0x00 && pixelBytes[3] == 0xE0
}

// undecodedSyntax is the refusal for encapsulated Pixel Data in a transfer
// syntax this package has no decoder for, naming the syntax.
func (ds *Dataset) undecodedSyntax() error {
	return undecodedSyntaxError{fmt.Sprintf("the pixel data is in %s, which is read and carried and not decoded",
		transferSyntaxName(ds.TransferSyntaxUID()))}
}

// ErrUndecodedSyntax is what decoding, rendering, redacting or
// decompressing pixel data reports, through errors.Is, when the data is
// encapsulated in a transfer syntax this module has no decoder for, and for
// a JPEG XL frame that uses a feature compress/jpegxl does not decode
// (splines and the few others compress/jpegxl's documentation lists) or
// holds floating point samples, which an integer Pixel Data cannot. Such a
// file is read, stored and sent as it is; only
// its pixels cannot be had. A server answers
// a request that needs them with 406 Not Acceptable, as dicomweb's does.
var ErrUndecodedSyntax = errors.New("the pixel data is in a transfer syntax that is not decoded")

// undecodedSyntaxError names the syntax in its text and is
// ErrUndecodedSyntax to errors.Is.
type undecodedSyntaxError struct{ text string }

func (e undecodedSyntaxError) Error() string        { return e.text }
func (e undecodedSyntaxError) Is(target error) bool { return target == ErrUndecodedSyntax }

// undecodedCodingError is the refusal of a frame in a syntax this module
// decodes in part: a JPEG XL frame using a feature compress/jpegxl does not
// decode. It is ErrUndecodedSyntax to errors.Is, so the frame
// is carried and served as stored and a request for its pixels is refused as
// one in an undecoded syntax is, and it unwraps to the decoder's reason.
type undecodedCodingError struct{ err error }

func (e undecodedCodingError) Error() string        { return e.err.Error() }
func (e undecodedCodingError) Is(target error) bool { return target == ErrUndecodedSyntax }
func (e undecodedCodingError) Unwrap() error        { return e.err }

// transferSyntaxName is a transfer syntax's name and UID, or the UID alone
// when the dictionary does not know it.
func transferSyntaxName(u string) string {
	if info := uid.GetUIDInfo(u); info != nil {
		return fmt.Sprintf("%s (%s)", info.Name, u)
	}
	return "transfer syntax " + u
}

// sniffPixelCompression guesses a codec from the first fragment, for data sets
// carrying no transfer syntax. RLE frames begin with a parseable segment
// header; JPEG of every flavor begins with the SOI marker.
func sniffPixelCompression(pixelBytes []byte) compress.CompressionType {
	encData, err := ds_parseEncapsulated(pixelBytes)
	if err != nil || len(encData.Fragments) == 0 {
		return compress.UNCOMPRESSED
	}
	first := encData.Fragments[0]
	if len(first) >= 2 && first[0] == 0xFF && first[1] == 0xD8 {
		return compress.JPEG
	}
	if compress.NewRLEDecompressor().CanDecompress(first) {
		return compress.RLE
	}
	return compress.UNCOMPRESSED
}

// ds_parseEncapsulated parses encapsulated pixel data bytes without needing a
// Dataset, so sniffing does not have to re-enter the element lookup.
func ds_parseEncapsulated(pixelBytes []byte) (*compress.EncapsulatedData, error) {
	return encaps.NewParser(bytes.NewReader(pixelBytes), true).ParseEncapsulatedData()
}

// checkFrameSize refuses a decoded frame of any length but the one the data
// set says a frame is.
//
// A short frame is never right, and nothing above notices it: a decoder that
// unpacked a frame of 8 bits in an image of 16 bits allocated at one byte a
// sample handed back half the image, and DecodedPixelData returned it with no
// error, to be read as 16-bit samples by everything after it (#362). In a
// multi-frame image every later frame would also start in the wrong place.
//
// A long one is not right either. It is a frame of another image than the
// data set describes, and kept whole it was written out under Rows and Columns
// that do not describe it (#548). The bundled decoders refuse such a frame by
// its header before decoding it; this is what holds a decoder registered
// without FrameHeader, and a JPEG frame whose rows its header leaves to a DNL
// segment, to the same rule.
func checkFrameSize(frame []byte, info *PixelDataInfo) error {
	if len(frame) != info.BytesPerFrame {
		return fmt.Errorf("the frame decodes to %d bytes and the image needs %d",
			len(frame), info.BytesPerFrame)
	}
	return nil
}

// decompressPixelFrame decodes one compressed frame into raw samples, held
// to the image the data set describes.
//
// PS3.5 8.2 has the Image Pixel Module describe the decompressed image and
// requires it to be consistent with the compressed stream. Each frame is held
// to it: a decoder that can read its codestream's header is asked for the
// image's size first, and a frame of other columns, rows or components than
// Columns, Rows and Samples per Pixel is refused with both before it is
// decoded. A codestream can describe a 4096x4096 image in two hundred bytes,
// so the size the data set declares, not the codestream's, is what a frame
// may cost. Every frame is then held to the frame length the data set gives.
func decompressPixelFrame(compression compress.CompressionType, fragment []byte, info *PixelDataInfo) ([]byte, error) {
	return decompressPixelFrameContext(context.Background(), compression, fragment, info)
}

// decompressPixelFrameContext is decompressPixelFrame with a context for
// the decoder.
func decompressPixelFrameContext(ctx context.Context, compression compress.CompressionType, fragment []byte, info *PixelDataInfo) ([]byte, error) {
	if compression == compress.DEFLATED_IMAGE_FRAME {
		return inflatePixelFrame(ctx, fragment, info)
	}
	frame, err := decodePixelFrame(ctx, compression, fragment, info)
	if err != nil {
		if errors.Is(err, compress.ErrJPEGXLNotDecoded) {
			return nil, undecodedCodingError{err}
		}
		return nil, err
	}
	if err := checkFrameSize(frame, info); err != nil {
		return nil, err
	}
	return frame, nil
}

// inflatePixelFrame decodes one frame of Deflated Image Frame Compression.
//
// The frame inflates to native bytes, laid out as Pixel Data in Explicit VR
// Little Endian lays out one frame, and not to what a codec hands back: it
// keeps Planar Configuration 1 and 4:2:2 chroma, which every other decoder
// here has already undone. So it is held to the native frame's length, and
// then given the corrections native data gets. A single-bit frame is packed
// by itself from bit 0, and is a whole number of bytes, rounded up.
func inflatePixelFrame(ctx context.Context, fragment []byte, info *PixelDataInfo) ([]byte, error) {
	one := *info
	one.NumberOfFrames = 1
	pixels := info.Rows * info.Columns
	size := (pixels*info.SamplesPerPixel*info.BitsAllocated + 7) / 8
	if pixelsize.NativeSubsampled(info.PhotometricInterpretation, info.SamplesPerPixel, info.BitsAllocated) &&
		pixels%2 == 0 {
		// Two luminance samples and one chroma pair for every two pixels.
		size = pixels * 2
	}
	frame, err := compress.InflateFrameContext(ctx, fragment, size)
	if err != nil {
		return nil, err
	}
	return normalizeNativePixelBytes(frame, &one), nil
}

// decodePixelFrame chooses the decoder for one frame and runs it. A decoder
// that takes a context is given ctx; one that does not is called as before,
// and ctx can only stop the frames around it.
func decodePixelFrame(ctx context.Context, compression compress.CompressionType, fragment []byte, info *PixelDataInfo) ([]byte, error) {
	// RLE needs the image layout: its segments are planar, one per byte of
	// each sample, and interleaving them requires knowing how many of each.
	// It has no size of its own, so it is told the number of pixels, which
	// each segment must hold one byte of.
	if compression == compress.RLE {
		return compress.NewRLEDecompressor().DecompressFrameOfSizeContext(ctx,
			fragment, info.SamplesPerPixel, info.BitsAllocated, info.Rows*info.Columns)
	}

	// Baseline and extended JPEG are decodable with the standard library. The
	// Photometric Interpretation goes with it: it decides whether a
	// color-transformed frame should come back as RGB or stay in YBR.
	if compression == compress.JPEG {
		decoder := compress.NewJPEGDecompressorForPhotometric(info.PhotometricInterpretation)
		if err := checkFrameHeader(decoder, fragment, info); err != nil {
			return nil, err
		}
		return decoder.DecompressFrameContext(ctx, fragment, info.BitsAllocated, info.BitsStored, info.PixelRepresentation)
	}

	// Everything else goes through the registry. JPEG-LS, JPEG Lossless and
	// JPEG 2000 are registered there at init by this module's own pure-Go
	// decoders, so they resolve without the caller doing anything.
	decoder, err := compress.GetExternalRegistry().GetExternalDecoder(compression)
	if err != nil {
		return nil, fmt.Errorf("no decoder available for %s; supply one with "+
			"compress.GetExternalRegistry().RegisterExternalDecoder: %w", compression, err)
	}
	if err := checkFrameHeader(decoder, fragment, info); err != nil {
		return nil, err
	}

	// A codestream carries its own sample depth, and DICOM's Bits Allocated may
	// differ from it: a JPEG-LS or lossless JPEG frame coded at 8 bits in an
	// image of 16 bits allocated is legal, and unpacked at its own width it is
	// half the image, returned as the whole of it. JPEG 2000 also carries its own
	// signedness, and where it disagrees with Pixel Representation the data set
	// is the authority. A decoder that can write the data set's layout says so
	// by satisfying FrameDecompressor, as every bundled one does; one the caller
	// registered without it gets the plain call.
	//
	// The context variants come first when the call can be canceled: a
	// decoder of a frame of a gigabyte that looks at it stops within
	// milliseconds, and one that does not runs to the end of the frame.
	cancellable := ctx.Done() != nil
	if framed, ok := decoder.(compress.ContextFrameDecompressor); ok && cancellable {
		return framed.DecompressFrameContext(ctx, fragment, info.BitsAllocated, info.BitsStored,
			info.PixelRepresentation)
	}
	if framed, ok := decoder.(compress.FrameDecompressor); ok {
		return framed.DecompressFrame(fragment, info.BitsAllocated, info.BitsStored,
			info.PixelRepresentation)
	}
	if plain, ok := decoder.(compress.ContextDecompressor); ok && cancellable {
		return plain.DecompressContext(ctx, fragment)
	}
	return decoder.Decompress(fragment)
}

// checkFrameHeader holds a frame's codestream header to the data set's
// image, for a decoder that can read one; see compress.FrameHeaderReader.
func checkFrameHeader(decoder compress.Decompressor, fragment []byte, info *PixelDataInfo) error {
	reader, ok := decoder.(compress.FrameHeaderReader)
	if !ok {
		return nil
	}
	header, err := reader.FrameHeader(fragment)
	if err != nil {
		return err
	}
	return header.Check(info.Columns, info.Rows, info.SamplesPerPixel, info.BitsAllocated)
}

// PixelArrayBySample returns pixel data with color samples in their own
// dimension, matching the shape PixelDataShape reports.
//
// Like PixelArray, its type follows Bits Allocated and not Pixel
// Representation; see PixelArrayInterpreted for signed samples. Float and
// Double Float Pixel Data come back as float32 and float64, as there.
//
// For multi-sample data the result is [frames][rows][columns][samples]; for
// single-sample data it is [frames][rows][columns], the same as PixelArray.
// The concrete type follows BitsAllocated as it does there.
//
// This exists because PixelArray flattens samples into the column dimension: a
// 100x100 RGB frame comes back from it as 100 rows of 300 values, R, G and B
// adjacent. Those values and their order are correct, and code that indexes
// them accordingly works — but the shape contradicts PixelDataShape, which has
// always reported four dimensions for color data. Changing PixelArray would
// break every caller that type-switches on [][][]uint8, so the honest shape is
// offered alongside rather than in place of it.
func (ds *Dataset) PixelArrayBySample() (interface{}, error) {
	info, err := ds.GetPixelDataInfo()
	if err != nil {
		return nil, err
	}

	if info.SamplesPerPixel <= 1 {
		return ds.PixelArray()
	}
	if bits := ds.floatSamples(); bits != 0 {
		return ds.floatPixelArray(info, bits, true)
	}

	pixelBytes, err := ds.pixelBytesForDecoding(info)
	if err != nil {
		return nil, err
	}

	switch info.BitsAllocated {
	case 8:
		return reshapeBySample(pixelBytes, info, func(b []byte) uint8 { return b[0] }, 1)
	case 16:
		return reshapeBySample16(pixelBytes, info)
	case 32:
		return reshapeBySample32(pixelBytes, info)
	default:
		return nil, fmt.Errorf("unsupported bit depth for per-sample access: %d", info.BitsAllocated)
	}
}

// reshapeBySample32 is the 32-bit form.
//
// PixelArray has handled 32 bits since it existed; only the per-sample accessor
// stopped at 16, so a 32-bit color image had no route to its channels at all.
func reshapeBySample32(data []byte, info *PixelDataInfo) ([][][][]uint32, error) {
	need := info.NumberOfFrames * info.Rows * info.Columns * info.SamplesPerPixel * 4
	if len(data) < need {
		return nil, fmt.Errorf("pixel data holds %d bytes, need %d for %d frames of %dx%d with %d samples",
			len(data), need, info.NumberOfFrames, info.Rows, info.Columns, info.SamplesPerPixel)
	}

	out := make([][][][]uint32, info.NumberOfFrames)
	offset := 0
	for f := range out {
		out[f] = make([][][]uint32, info.Rows)
		for r := range out[f] {
			out[f][r] = make([][]uint32, info.Columns)
			for c := range out[f][r] {
				samples := make([]uint32, info.SamplesPerPixel)
				for s := range samples {
					samples[s] = binary.LittleEndian.Uint32(data[offset:])
					offset += 4
				}
				out[f][r][c] = samples
			}
		}
	}
	return out, nil
}

// reshapeBySample splits 8-bit pixel data into [frames][rows][columns][samples].
func reshapeBySample(data []byte, info *PixelDataInfo, get func([]byte) uint8, width int) ([][][][]uint8, error) {
	need := info.NumberOfFrames * info.Rows * info.Columns * info.SamplesPerPixel * width
	if len(data) < need {
		return nil, fmt.Errorf("pixel data holds %d bytes, need %d for %d frames of %dx%d with %d samples",
			len(data), need, info.NumberOfFrames, info.Rows, info.Columns, info.SamplesPerPixel)
	}

	out := make([][][][]uint8, info.NumberOfFrames)
	offset := 0
	for f := range out {
		out[f] = make([][][]uint8, info.Rows)
		for r := range out[f] {
			out[f][r] = make([][]uint8, info.Columns)
			for c := range out[f][r] {
				samples := make([]uint8, info.SamplesPerPixel)
				for s := range samples {
					samples[s] = get(data[offset:])
					offset += width
				}
				out[f][r][c] = samples
			}
		}
	}
	return out, nil
}

// reshapeBySample16 splits 16-bit pixel data into [frames][rows][columns][samples].
func reshapeBySample16(data []byte, info *PixelDataInfo) ([][][][]uint16, error) {
	need := info.NumberOfFrames * info.Rows * info.Columns * info.SamplesPerPixel * 2
	if len(data) < need {
		return nil, fmt.Errorf("pixel data holds %d bytes, need %d for %d frames of %dx%d with %d samples",
			len(data), need, info.NumberOfFrames, info.Rows, info.Columns, info.SamplesPerPixel)
	}

	out := make([][][][]uint16, info.NumberOfFrames)
	offset := 0
	for f := range out {
		out[f] = make([][][]uint16, info.Rows)
		for r := range out[f] {
			out[f][r] = make([][]uint16, info.Columns)
			for c := range out[f][r] {
				samples := make([]uint16, info.SamplesPerPixel)
				for s := range samples {
					// Values reach here little endian: filereader normalizes
					// big endian files while parsing.
					samples[s] = binary.LittleEndian.Uint16(data[offset:])
					offset += 2
				}
				out[f][r][c] = samples
			}
		}
	}
	return out, nil
}
