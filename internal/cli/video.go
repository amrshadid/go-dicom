package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/video"
)

// probeVideoFile reads what the video stream of a file holds (video.Probe),
// with the Pixel Data left in the file. It returns nil and no error for a
// file that is not in a video transfer syntax.
func probeVideoFile(path string) (*video.Info, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return nil, err
	}
	return probeVideoOf(df, f)
}

// probeVideoOf is probeVideoFile for a file read already, from file.
func probeVideoOf(df *filereader.DICOMFile, file io.ReaderAt) (*video.Info, error) {
	src, size, err := df.VideoStream(df.ValueSource(file))
	if errors.Is(err, dataset.ErrNotVideo) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return video.Probe(src, size)
}

// printVideoInfo prints what the stream holds, a line a fact, as info and
// show print it.
func printVideoInfo(out io.Writer, in *video.Info) {
	line := func(name, value string) { fmt.Fprintf(out, "%-16s %s\n", name+":", value) }
	codec := in.Codec.String()
	if in.Profile != "" {
		codec += " " + in.Profile
	}
	if in.Level != "" {
		codec += " " + in.Level
	}
	if in.Tier != "" {
		codec += ", " + in.Tier + " tier"
	}
	line("Codec", codec)
	line("Container", in.Container.String())
	size := fmt.Sprintf("%dx%d", in.Width, in.Height)
	if in.CodedWidth != in.Width || in.CodedHeight != in.Height {
		size += fmt.Sprintf(" (coded %dx%d)", in.CodedWidth, in.CodedHeight)
	}
	if in.Interlaced {
		size += ", interlaced"
	}
	line("Size", size)
	line("Chroma", fmt.Sprintf("%s, %d bits", in.ChromaFormat, in.BitDepth))
	if in.FrameRate > 0 {
		line("Frame rate", fmt.Sprintf("%s fps (%d/%d)", strconv.FormatFloat(in.FrameRate, 'f', -1, 64), in.FrameRateNum, in.FrameRateDen))
	}
	frames := fmt.Sprintf("%d (%d pictures)", in.Frames, in.Pictures)
	if in.FrameRate > 0 && in.Frames > 0 {
		frames += fmt.Sprintf(", %.2f s", float64(in.Frames)/in.FrameRate)
	}
	line("Frames", frames)
	line("Random access", fmt.Sprintf("%d frames", len(in.RandomAccess)))
	if in.AudioStreams > 0 {
		line("Audio streams", strconv.Itoa(in.AudioStreams))
	}
	if in.DependentViewUnits > 0 {
		line("Second view", fmt.Sprintf("%d NAL units", in.DependentViewUnits))
	}
	for _, w := range in.Warnings {
		line("Warning", w)
	}
}

// showVideo is the video stream of a file as show --json describes it.
type showVideo struct {
	Codec              string   `json:"codec"`
	Container          string   `json:"container"`
	Profile            string   `json:"profile,omitempty"`
	Level              string   `json:"level,omitempty"`
	Tier               string   `json:"tier,omitempty"`
	Width              int      `json:"width"`
	Height             int      `json:"height"`
	CodedWidth         int      `json:"codedWidth"`
	CodedHeight        int      `json:"codedHeight"`
	ChromaFormat       string   `json:"chromaFormat"`
	BitDepth           int      `json:"bitDepth"`
	Interlaced         bool     `json:"interlaced"`
	FrameRate          float64  `json:"frameRate,omitempty"`
	Frames             int      `json:"frames"`
	Pictures           int      `json:"pictures"`
	RandomAccess       []int    `json:"randomAccess"`
	AudioStreams       int      `json:"audioStreams"`
	DependentViewUnits int      `json:"dependentViewUnits,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

func showVideoOf(in *video.Info) *showVideo {
	ra := in.RandomAccess
	if ra == nil {
		ra = []int{}
	}
	return &showVideo{Codec: in.Codec.String(), Container: in.Container.String(), Profile: in.Profile,
		Level: in.Level, Tier: in.Tier, Width: in.Width, Height: in.Height, CodedWidth: in.CodedWidth,
		CodedHeight: in.CodedHeight, ChromaFormat: in.ChromaFormat, BitDepth: in.BitDepth,
		Interlaced: in.Interlaced, FrameRate: in.FrameRate, Frames: in.Frames, Pictures: in.Pictures,
		RandomAccess: ra, AudioStreams: in.AudioStreams, DependentViewUnits: in.DependentViewUnits,
		Warnings: in.Warnings}
}

// videoFormats are the formats convert writes a video stream in, by the
// name -format takes: the stream as MP4, as an MPEG-2 elementary or
// program stream as stored, or as an H.264 or H.265 Annex B stream.
var videoFormats = map[string]string{"mp4": "mp4", "mpg": "mpg", "h264": "h264", "h265": "h265"}

// writeVideoFormat writes the video stream of the file at in to out in
// format, without decoding it: mp4 is the stream as MP4 (an MP4 kept as it
// is, a transport or bare stream remuxed), h264 and h265 the Annex B stream,
// mpg the stream as stored.
func writeVideoFormat(in, out, format string) error {
	f, err := os.Open(in)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	df, err := filereader.ReadDICOMFileWithOptions(filebase.NewFileReader(f), filereader.ReadOptions{SkipBulkData: true})
	if err != nil {
		return err
	}
	src, size, err := df.VideoStream(df.ValueSource(f))
	if err != nil {
		return err
	}
	codec := video.CodecOfSyntax(df.GetDataset().TransferSyntaxUID())
	want := map[string]video.Codec{"mpg": video.MPEG2, "h264": video.AVC, "h265": video.HEVC}[format]
	if want != video.UnknownCodec && want != codec {
		return fmt.Errorf("the file holds %s video; -format %s is for %s", codec, format, want)
	}
	w, err := os.Create(out)
	if err != nil {
		return err
	}
	switch format {
	case "mp4":
		err = video.RemuxMP4(w, src, size)
	case "h264", "h265":
		err = video.WriteElementaryStream(w, src, size)
	default:
		_, err = io.Copy(w, io.NewSectionReader(src, 0, size))
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(out)
	}
	return err
}

// isVideoFormat reports whether a -format names a video form.
func isVideoFormat(format string) bool {
	_, ok := videoFormats[strings.ToLower(format)]
	return ok
}
