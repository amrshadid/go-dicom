// Package video reads the video bitstreams DICOM holds as Pixel Data: MPEG-2
// (PS3.5 8.2.5, 8.2.6), MPEG-4 AVC/H.264 (8.2.7 to 8.2.9) and HEVC/H.265
// (8.2.10, 8.2.11), in the transfer syntaxes of PS3.5 10.7 and 10.9 to
// 10.14. Such Pixel Data is one stream for all frames, cut into fragments
// with no regard to where a frame ends (PS3.5 A.4.5 to A.4.10), so it is
// read whole: dataset.Dataset.VideoStream and
// filereader.DICOMFile.VideoStream give it as one io.ReaderAt, with the
// fragments joined where they lie.
//
// Probe reads the stream and says what it holds (Info): the container (a
// bare elementary stream, PES, an MPEG-2 program or transport stream, or
// MP4), the codec with its profile and level, the picture size, chroma
// format and bit depth, the frame rate, the frames a decoder outputs
// (fields of a pair counted once) with the random-access and intra frames
// among them, and the audio streams beside the video (PS3.5 8.2.12). It
// parses the sequence, picture and slice headers of ISO/IEC 13818-2, the
// parameter sets and slice headers of ITU-T H.264 and H.265, and the boxes
// of ISO/IEC 14496-12, and decodes no picture.
//
//	src, size, err := ds.VideoStream()
//	info, err := video.Probe(src, size)
//	fmt.Println(info) // H.264 High 4.1, 1920x1080, 25 fps, 250 frames (TS)
//
// validate checks the attributes of a video instance against what Probe
// finds (validate.Video). MediaType is the media type PS3.18 Table 8.7.3-5
// gives the bulk data of each syntax; RemuxMP4 puts an H.264 or H.265
// stream into a fragmented MP4 file without decoding it, which is how a
// stream kept in a transport stream is served as video/mp4, and
// WriteElementaryStream writes the bare stream, as video/H265 and the
// MPEG-2 elementary stream carry it.
//
// Every length a stream declares is checked against what remains of it,
// and memory is bounded by the largest NAL unit, sample or table, never by
// the stream: a stream of several gigabytes is read in a few megabytes.
package video
