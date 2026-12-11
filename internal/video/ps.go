package video

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
)

// MPEG-2 Program Stream (ISO/IEC 13818-1 2.5.3) and ISO/IEC 11172-1 system
// streams: packs of PES packets, each with its length; and a bare sequence
// of PES packets, which is the same without the packs.

const (
	psPack      = 0xBA
	psSystem    = 0xBB
	psMap       = 0xBC
	psPrivate1  = 0xBD
	psPadding   = 0xBE
	psEnd       = 0xB9
	psVideoLow  = 0xE0
	psVideoHigh = 0xEF
	psAudioLow  = 0xC0
	psAudioHigh = 0xDF
	// psResync bounds how far a damaged stream is searched for the next
	// pack or packet.
	psResync = 1 << 20
)

// psInfo is what a pass over a program stream finds.
type psInfo struct {
	videoID   int   // the stream_id of the video stream taken, 0 before one is seen
	streamMap Codec // the video coding the program stream map names, if it has one
	audio     map[int]bool
	videos    map[int]bool
	resyncs   int
}

// demuxPS feeds the first video stream of a program stream, or of a bare PES
// sequence, to out. With out nil it only learns what the stream holds,
// reading at most limit bytes.
func demuxPS(src io.ReaderAt, size int64, out *startScanner, limit int64) (*psInfo, error) {
	info := &psInfo{audio: map[int]bool{}, videos: map[int]bool{}}
	end := size
	if limit > 0 && limit < end {
		end = limit
	}
	r := bufio.NewReaderSize(io.NewSectionReader(src, 0, end), 1<<16)
	var at int64
	head := make([]byte, 6)
	packet := make([]byte, 0, 1<<16+6)
	for {
		if _, err := io.ReadFull(r, head[:4]); err != nil {
			break
		}
		if head[0] != 0 || head[1] != 0 || head[2] != 1 || head[3] < psEnd {
			// Not a pack or packet where one should start: look for the
			// next prefix of one.
			skipped, ok := psResyncAt(r, head[:4])
			at += skipped
			if !ok {
				break
			}
			info.resyncs++
		}
		at += 4
		id := int(head[3])
		switch id {
		case psEnd:
			continue
		case psPack:
			b, err := r.Peek(10)
			if err != nil {
				return info, nil
			}
			n := 8 // ISO/IEC 11172-1: SCR and mux rate
			if b[0]&0xC0 == 0x40 {
				n = 10 + int(b[9]&7) // 13818-1 2.5.3.3: SCR, mux rate, stuffing
			}
			if _, err := r.Discard(n); err != nil {
				return info, nil
			}
			at += int64(n)
			continue
		}
		if _, err := io.ReadFull(r, head[4:6]); err != nil {
			break
		}
		at += 2
		length := int(binary.BigEndian.Uint16(head[4:]))
		packet = append(packet[:0], head...)
		packet = packet[:6+length]
		if _, err := io.ReadFull(r, packet[6:]); err != nil {
			break
		}
		at += int64(length)
		switch {
		case id == psSystem, id == psPadding:
		case id == psMap:
			info.streamMap = psMapCodec(packet[6:])
		case id >= psAudioLow && id <= psAudioHigh:
			info.audio[id] = true
		case id == psPrivate1:
			// The first payload byte names the substream: AC-3, DTS, LPCM
			// of a DVD, all audio, or subpictures 0x20 to 0x3F.
			if body, _, ok := pesPayload(packet); ok && len(body) > 0 && body[0] >= 0x80 {
				info.audio[0x100|int(body[0])] = true
			}
		case id >= psVideoLow && id <= psVideoHigh:
			info.videos[id] = true
			if info.videoID == 0 {
				info.videoID = id
			}
			if id != info.videoID || out == nil {
				continue
			}
			body, t, ok := pesPayload(packet)
			if !ok {
				continue
			}
			if err := out.write(body, t); err != nil {
				return info, err
			}
		}
	}
	if out != nil {
		return info, out.flush()
	}
	return info, nil
}

// psResyncAt reads on from a place that holds no start code until the next
// prefix of a pack or PES packet, which it leaves in head. It reports how
// many bytes it passed over.
func psResyncAt(r *bufio.Reader, head []byte) (int64, bool) {
	var skipped int64
	for skipped < psResync {
		copy(head, head[1:])
		c, err := r.ReadByte()
		if err != nil {
			return skipped, false
		}
		head[3] = c
		skipped++
		if head[0] == 0 && head[1] == 0 && head[2] == 1 && head[3] >= psEnd {
			return skipped, true
		}
	}
	return skipped, false
}

// psMapCodec reads the video coding a program_stream_map (2.5.4) gives the
// first video stream.
func psMapCodec(m []byte) Codec {
	if len(m) < 4 {
		return UnknownCodec
	}
	i := 4 + int(binary.BigEndian.Uint16(m[2:]))
	if i+2 > len(m) {
		return UnknownCodec
	}
	end := min(i+2+int(binary.BigEndian.Uint16(m[i:])), len(m))
	for i += 2; i+4 <= end; {
		st, id := int(m[i]), int(m[i+1])
		if id >= psVideoLow && id <= psVideoHigh {
			switch st {
			case stMPEG1Video, stMPEG2Video:
				return MPEG2
			case stAVC:
				return AVC
			case stHEVC:
				return HEVC
			}
		}
		i += 4 + int(binary.BigEndian.Uint16(m[i+2:]))
	}
	return UnknownCodec
}

// errNoVideo is a container that holds no video stream.
var errNoVideo = fmt.Errorf("the stream holds no video")
