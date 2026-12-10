package filereader

import (
	"io"
)

// VideoStream returns the video bitstream of a file in an MPEG-2, MPEG-4
// AVC/H.264 or HEVC/H.265 transfer syntax (PS3.5 8.2.5 to 8.2.11): the
// fragments of its Pixel Data joined in order where they lie in src, the
// bytes the file was read from, with nothing copied or held. It is
// dataset.Dataset.VideoStreamIn for a file read with
// ReadOptions.SkipBulkData, whose Pixel Data was never read: a stream of
// several gigabytes costs the reads made of it.
//
// Under the Deflated transfer syntax the positions count inflated bytes,
// and src has to be DICOMFile.ValueSource(file). The error is
// dataset.ErrNotVideo, through errors.Is, for a file in another syntax.
func (df *DICOMFile) VideoStream(src io.ReaderAt) (io.ReaderAt, int64, error) {
	return df.dataset(true).VideoStreamIn(src)
}
