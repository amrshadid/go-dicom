package validate

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
	"github.com/amrshadid/go-dicom/video"
)

var (
	tagCineRate          = tag.New(0x0018, 0x0040)
	tagFrameTime         = tag.New(0x0018, 0x1063)
	tagStereoPairs       = tag.New(0x0022, 0x0028)
	tagPlanarConfig      = tag.New(0x0028, 0x0006)
	tagRowsVideo         = tag.New(0x0028, 0x0010)
	tagColumnsVideo      = tag.New(0x0028, 0x0011)
	tagPixelAspectRatio  = tag.New(0x0028, 0x0034)
	tagPixelRepVideo     = tag.New(0x0028, 0x0103)
	tagNumberOfFramesVid = tag.New(0x0028, 0x0008)
)

// videoRules are what PS3.5 asks of the attributes and the stream of each
// video transfer syntax, by its registry keyword without the F of the
// fragmentable variant.
type videoRules struct {
	section  string      // of PS3.5
	codec    video.Codec // the coding the syntax names
	profiles []string    // as video.Info names them, those a decoder of the syntax's profile decodes
	level    float64     // the highest level, as a number: 4.1, 5.1; MPEG-2 by mpeg2Levels
	bits     [3]int      // Bits Allocated, Bits Stored, High Bit
	stereo   int         // Stereo Pairs Present: 1 YES, -1 NO or absent, 0 not asked
	hd       bool        // MPEG-2 MP@HL: 720 or 1080 rows, 16:9 (PS3.5 8.2.6)
	bd       bool        // Table 8-4 (PS3.5 8.2.7, BD-compatible)
	hevc     bool        // the tier is Main
	mono     bool        // MONOCHROME2 is allowed for single-component data (Table 8.2.5-1)
	carriers []video.Container
}

var (
	avcProfiles = []string{"Constrained Baseline", "Main", "High", "Progressive High", "Constrained High"}
	tsOrMP4     = []video.Container{video.TS, video.MP4}
)

var videoRuleTable = map[string]videoRules{
	"MPEG2MPML": {section: "PS3.5 8.2.5", codec: video.MPEG2, profiles: []string{"Simple", "Main"},
		level: 1, bits: [3]int{8, 8, 7}, mono: true},
	"MPEG2MPHL": {section: "PS3.5 8.2.6", codec: video.MPEG2, profiles: []string{"Simple", "Main"},
		level: 3, bits: [3]int{8, 8, 7}, mono: true, hd: true},
	"MPEG4HP41": {section: "PS3.5 8.2.7", codec: video.AVC, profiles: avcProfiles, level: 4.1,
		bits: [3]int{8, 8, 7}, carriers: tsOrMP4},
	"MPEG4HP41BD": {section: "PS3.5 8.2.7", codec: video.AVC, profiles: avcProfiles, level: 4.1,
		bits: [3]int{8, 8, 7}, bd: true, carriers: tsOrMP4},
	"MPEG4HP422D": {section: "PS3.5 8.2.8", codec: video.AVC, profiles: avcProfiles, level: 4.2,
		bits: [3]int{8, 8, 7}, stereo: -1, carriers: tsOrMP4},
	"MPEG4HP423D": {section: "PS3.5 8.2.8", codec: video.AVC, profiles: avcProfiles, level: 4.2,
		bits: [3]int{8, 8, 7}, stereo: 1, carriers: tsOrMP4},
	"MPEG4HP42STEREO": {section: "PS3.5 8.2.9", codec: video.AVC,
		profiles: append(slices.Clone(avcProfiles), "Stereo High"), level: 4.2,
		bits: [3]int{8, 8, 7}, stereo: 1, carriers: tsOrMP4},
	"HEVCMP51": {section: "PS3.5 8.2.10", codec: video.HEVC, profiles: []string{"Main", "Main Still Picture"},
		level: 5.1, bits: [3]int{8, 8, 7}, hevc: true, carriers: tsOrMP4},
	"HEVCM10P51": {section: "PS3.5 8.2.11", codec: video.HEVC,
		profiles: []string{"Main", "Main 10", "Main Still Picture"}, level: 5.1,
		bits: [3]int{16, 10, 9}, hevc: true, carriers: tsOrMP4},
}

// mpeg2Levels orders the MPEG-2 levels (ISO/IEC 13818-2 Table 8-4).
var mpeg2Levels = map[string]float64{"Low": 0, "Main": 1, "High-1440": 2, "High": 3}

// bdFormats are the rows, columns, frame rates and scan of PS3.5 Table 8-4.
type bdFormat struct {
	rows, columns int
	rate          float64
	interlaced    bool
}

var bdFormats = []bdFormat{
	{1080, 1920, 25, true}, {1080, 1920, 30000.0 / 1001, true}, {1080, 1920, 24, false},
	{1080, 1920, 24000.0 / 1001, false}, {720, 1280, 50, false}, {720, 1280, 60000.0 / 1001, false},
	{720, 1280, 24, false}, {720, 1280, 24000.0 / 1001, false},
}

// rulesOfSyntax are the rules of a video transfer syntax, false for any
// other.
func rulesOfSyntax(syntax string) (videoRules, bool) {
	f, ok := uid.GetTransferSyntaxFacts(syntax)
	if !ok || !f.Video {
		return videoRules{}, false
	}
	key := f.Keyword
	if _, known := videoRuleTable[key]; !known {
		key = strings.TrimSuffix(key, "F")
	}
	r, ok := videoRuleTable[key]
	return r, ok
}

// Video checks the attributes of a video instance against its transfer
// syntax and against info, what video.Probe found in its stream: PS3.5
// 8.2.5 to 8.2.11 ask that the attributes "shall contain Values that are
// consistent with the characteristics of the compressed data stream", and
// fix several of them for each syntax. Each finding is RuleVideo and has a
// Code ("video-rows-mismatch"). A nil info checks the attributes against
// the syntax alone. A data set in another syntax has no findings.
//
// DatasetWithOptions makes the same checks, reading the stream itself, so
// Video is for a caller that has probed the stream already.
func Video(ds *dataset.Dataset, info *video.Info) []Finding {
	c := &checker{report: &Report{}, findings: map[string]bool{}}
	c.video(ds, ds.TransferSyntaxUID(), info, nil)
	return c.report.Findings
}

// videoInstance is the check DatasetWithOptions makes: the attributes, and
// the stream when it can be read, from the data set or Options.Values.
func (c *checker) videoInstance(ds *dataset.Dataset) {
	syntax := ds.TransferSyntaxUID()
	if c.opts.FileMeta != nil && c.opts.FileMeta.TransferSyntaxUID != "" {
		syntax = c.opts.FileMeta.TransferSyntaxUID
	}
	if _, ok := rulesOfSyntax(syntax); !ok {
		return
	}
	if _, has := ds.Get(tagPixelData); !has {
		c.video(ds, syntax, nil, nil)
		return
	}
	src, size, err := ds.VideoStreamIn(c.opts.Values)
	var info *video.Info
	if err == nil {
		info, err = video.Probe(src, size)
	}
	c.video(ds, syntax, info, err)
}

// videoFinding is a Finding of the video rules.
func videoFinding(severity Severity, t tag.Tag, ref, code, format string, args ...any) Finding {
	f := Finding{Severity: severity, Module: "Video", Reference: ref, Rule: RuleVideo, Code: code,
		Message: fmt.Sprintf(format, args...)}
	if t != 0 {
		f.Tag, f.Path, f.Name = t.String(), t.String(), tagName(t)
	}
	return f
}

// video checks a data set in syntax against the rules of the syntax and
// against info, when there is one; streamErr is why the stream could not
// be read, when it could not.
func (c *checker) video(ds *dataset.Dataset, syntax string, info *video.Info, streamErr error) {
	r, ok := rulesOfSyntax(syntax)
	if !ok {
		return
	}
	ref := r.section
	bad := func(t tag.Tag, code, format string, args ...any) {
		c.add(videoFinding(Error, t, ref, code, format, args...))
	}

	// The attributes the syntax fixes.
	samples, hasSamples := intValue(ds, tagSamplesPerPixel)
	pi := strings.TrimSpace(text(ds, tagPhotometric))
	monochrome := r.mono && pi == "MONOCHROME2"
	switch {
	case monochrome && hasSamples && samples != 1:
		bad(tagSamplesPerPixel, "video-samples", "Samples per Pixel is %d; MONOCHROME2 video has 1 (Table 8.2.5-1)", samples)
	case !monochrome && pi != "" && pi != "YBR_PARTIAL_420":
		want := "YBR_PARTIAL_420"
		if r.mono {
			want += ", or MONOCHROME2 for single-component data"
		}
		bad(tagPhotometric, "video-photometric", "Photometric Interpretation is %s; the syntax asks for %s", pi, want)
	case !monochrome && hasSamples && samples != 3:
		bad(tagSamplesPerPixel, "video-samples", "Samples per Pixel is %d; YBR_PARTIAL_420 video has 3", samples)
	}
	if n, ok := intValue(ds, tagPlanarConfig); ok && n != 0 {
		bad(tagPlanarConfig, "video-planar-configuration", "Planar Configuration is %d; the syntax sets it to 0", n)
	}
	for i, t := range []tag.Tag{tagBitsAllocated, tagBitsStored, tagHighBit} {
		if n, ok := intValue(ds, t); ok && n != r.bits[i] {
			bad(t, "video-bits", "%s is %d; the syntax asks for %d", tagName(t), n, r.bits[i])
		}
	}
	if n, ok := intValue(ds, tagPixelRepVideo); ok && n != 0 {
		bad(tagPixelRepVideo, "video-pixel-representation", "Pixel Representation is %d; the syntax asks for 0", n)
	}
	if r.codec != video.MPEG2 || r.hd {
		if _, has := ds.Get(tagPixelAspectRatio); has {
			bad(tagPixelAspectRatio, "video-pixel-aspect-ratio", "Pixel Aspect Ratio is present; the syntax asks for it to be absent, for square pixels")
		}
	}
	stereo := strings.TrimSpace(text(ds, tagStereoPairs))
	switch {
	case r.stereo > 0 && stereo != "YES":
		bad(tagStereoPairs, "video-stereo-pairs", "Stereo Pairs Present is %q; the syntax is for stereoscopic pairs and asks for YES", stereo)
	case r.stereo < 0 && stereo == "YES":
		bad(tagStereoPairs, "video-stereo-pairs", "Stereo Pairs Present is YES; the 2D syntax asks for NO or absent")
	}
	rows, hasRows := intValue(ds, tagRowsVideo)
	columns, hasColumns := intValue(ds, tagColumnsVideo)
	if r.hd && hasRows && hasColumns && (rows != 720 || columns != 1280) && (rows != 1080 || columns != 1920) {
		bad(tagRowsVideo, "video-hd-size", "Rows and Columns are %d and %d; MPEG2 Main Profile / High Level asks for 720 by 1280 or 1080 by 1920", rows, columns)
	}
	if r.bd && hasRows && hasColumns && !slices.ContainsFunc(bdFormats, func(f bdFormat) bool {
		return f.rows == rows && f.columns == columns
	}) {
		bad(tagRowsVideo, "video-bd-size", "Rows and Columns are %d and %d; Table 8-4 allows 1080 by 1920 or 720 by 1280", rows, columns)
	}

	if streamErr != nil {
		bad(tagPixelData, "video-stream", "the video stream cannot be read: %v", streamErr)
		return
	}
	if info == nil {
		return
	}
	// The stream against the syntax.
	if info.Codec != r.codec {
		bad(tagPixelData, "video-codec-mismatch", "the stream is %s; the transfer syntax names %s", info.Codec, r.codec)
		return
	}
	if r.carriers != nil && !slices.Contains(r.carriers, info.Container) {
		bad(tagPixelData, "video-container", "the stream is carried as %s; the syntax asks for an MPEG-2 Transport Stream or MP4", info.Container)
	}
	switch {
	case info.Profile == "MPEG-1":
		c.add(videoFinding(Warning, tagPixelData, ref, "video-profile",
			"the stream is MPEG-1 video, which an MPEG-2 decoder decodes but the syntax does not name"))
	case !slices.Contains(r.profiles, info.Profile):
		bad(tagPixelData, "video-profile", "the stream is %s profile; the syntax allows %s", info.Profile, strings.Join(r.profiles, ", "))
	}
	if level, ok := levelNumber(r.codec, info.Level); ok && level > r.level {
		bad(tagPixelData, "video-level", "the stream is level %s, above the syntax's", info.Level)
	}
	if r.hevc && info.Tier == "High" {
		bad(tagPixelData, "video-level", "the stream is High tier; the syntax names the Main tier")
	}
	if info.ChromaFormat != "4:2:0" {
		bad(tagPixelData, "video-chroma", "the stream is %s; the syntax's profile and Photometric Interpretation are 4:2:0", info.ChromaFormat)
	}
	switch {
	case r.codec == video.MPEG2 && r.hd && info.AspectRatioCode != 3:
		bad(tagPixelData, "video-aspect-ratio", "the stream's aspect_ratio_information is %d; MPEG2 Main Profile / High Level asks for 3 (16:9)", info.AspectRatioCode)
	case r.codec != video.MPEG2 && info.AspectRatioCode != 0 && info.AspectRatioCode != 1:
		bad(tagPixelData, "video-aspect-ratio", "the stream's aspect_ratio_idc is %d; the syntax asks for 1, square samples", info.AspectRatioCode)
	}
	if r.bd && info.FrameRate > 0 && !slices.ContainsFunc(bdFormats, func(f bdFormat) bool {
		return f.rows == info.Height && f.columns == info.Width && math.Abs(f.rate-info.FrameRate) < 0.01 && f.interlaced == info.Interlaced
	}) {
		bad(tagPixelData, "video-bd-format", "the stream is %dx%d at %.3f frames a second%s; Table 8-4 does not list it",
			info.Width, info.Height, info.FrameRate, map[bool]string{true: " interlaced", false: " progressive"}[info.Interlaced])
	}

	// The attributes against the stream.
	if hasRows && rows != info.Height {
		bad(tagRowsVideo, "video-rows-mismatch", "Rows is %d; the stream's pictures are %d high", rows, info.Height)
	}
	if hasColumns && columns != info.Width {
		bad(tagColumnsVideo, "video-columns-mismatch", "Columns is %d; the stream's pictures are %d wide", columns, info.Width)
	}
	if frames, ok := intValue(ds, tagNumberOfFramesVid); ok && frames != info.Frames {
		bad(tagNumberOfFramesVid, "video-frames-mismatch", "Number of Frames is %d; the stream holds %d", frames, info.Frames)
	}
	if stored, ok := intValue(ds, tagBitsStored); ok && info.BitDepth != 0 && stored != info.BitDepth {
		bad(tagBitsStored, "video-bit-depth-mismatch", "Bits Stored is %d; the stream's samples are %d bits", stored, info.BitDepth)
	}
	if info.FrameRate > 0 {
		if ft, ok := firstNumber(ds, tagFrameTime); ok {
			want := 1000 / info.FrameRate
			if math.Abs(ft-want) > want/200 {
				bad(tagFrameTime, "video-frame-time-mismatch", "Frame Time is %s ms; the stream's %s frames a second take %.3f ms each",
					strconv.FormatFloat(ft, 'f', -1, 64), strconv.FormatFloat(info.FrameRate, 'f', -1, 64), want)
			}
		}
		if rate, ok := intValue(ds, tagCineRate); ok && math.Abs(float64(rate)-info.FrameRate) >= 1 {
			bad(tagCineRate, "video-cine-rate-mismatch", "Cine Rate is %d; the stream codes %s frames a second",
				rate, strconv.FormatFloat(info.FrameRate, 'f', -1, 64))
		}
	}
}

// levelNumber is a level as video.Info names it, as a number that orders
// the levels of the codec: "4.1" is 4.1, "1b" between 1 and 1.1, MPEG-2's
// by mpeg2Levels.
func levelNumber(codec video.Codec, level string) (float64, bool) {
	if codec == video.MPEG2 {
		n, ok := mpeg2Levels[level]
		return n, ok
	}
	if level == "1b" {
		return 1.05, true
	}
	n, err := strconv.ParseFloat(level, 64)
	return n, err == nil
}

// firstNumber is the first value of a decimal attribute.
func firstNumber(ds *dataset.Dataset, t tag.Tag) (float64, bool) {
	elem, ok := ds.Get(t)
	if !ok {
		return 0, false
	}
	values := valuesOf(ds, t, elem)
	if len(values) == 0 {
		return 0, false
	}
	return number(strings.TrimSpace(values[0]))
}
