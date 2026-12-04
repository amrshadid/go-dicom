package charset

import (
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

// CharacterLength returns the number of bytes of the character b begins
// with, as this package's decoder reads it. It is for cutting a long value
// into pieces that decode alone to the same text as the whole: cut only
// where a character ends, and begin each piece of an ISO 2022 run with the
// escape sequence in force.
//
// encoding is a name as ConvertEncodings gives it: ISO-8859-1, Shift_JIS,
// ISO-2022-JP, EUC-KR, GB18030, GBK, UTF-8 and the others this package
// decodes. escape is the ISO 2022 escape sequence that began the run b is
// in, as it appears in the value, or nil in the base character set. Only
// ESC $ B, ESC $ @ and ESC $ ( D, which select JIS X 0208 and JIS X 0212
// under ISO-2022-JP, change the answer: in their runs a character is two
// bytes, but a byte from 0x80 is one, and so is LF, which also returns the
// run to ASCII (PS3.5 6.1.2.5.3).
//
// The answer holds for any bytes, not only valid text: a byte sequence the
// decoder does not accept is counted as the decoder consumes it, as one
// character that decodes to U+FFFD.
//
// It returns -1 when b ends inside the character, and 0 when b is empty or
// encoding is not one this package decodes, or is GB2312, whose HZ shifts
// are a state of the text that no escape sets. A value may always be cut
// before an escape sequence, which begins a run of its own: for b that
// begins with ESC, it returns the length of the escape sequence when this
// package knows it, -1 when b ends before that can be told, and otherwise 1.
func CharacterLength(encoding string, escape, b []byte) int {
	return characterLength(encoding, escape, b)
}

func characterLength(name string, escape, b []byte) int {
	if len(b) == 0 {
		return 0
	}
	if b[0] == ESC {
		return escapeLength(b)
	}
	// GB2312 is decoded as HZ, whose state is set by ~{ and ~} in the text,
	// not by an escape sequence this takes. No DICOM term names it.
	if name == "GB2312" {
		return 0
	}
	pool := decoderPool(name)
	if pool == nil {
		return 0
	}
	jis := name == "ISO-2022-JP" && len(escape) > 1 && escape[1] == '$'
	// An ISO 8859 part is a byte a character, and below 0x80 so is every
	// other set here, but in a run of JIS X 0208 or 0212.
	if strings.HasPrefix(name, "ISO-8859-") || b[0] < utf8.RuneSelf && !jis {
		return 1
	}
	w := pool.Get().(*lengthWork)
	defer pool.Put(w)
	dec, buf, dst := w.dec, w.buf[:], w.dst[:]

	// The escape goes first, for the decoder's state, and is consumed with
	// no output.
	prefix := 0
	if name == "ISO-2022-JP" && len(escape) > 0 && len(escape) <= 4 {
		prefix = copy(buf, escape)
	}
	have := copy(buf[prefix:], b)

	src := buf[:prefix+have]
	if len(src) > prefix+utf8.UTFMax {
		// No character here is longer than 4 bytes.
		src = src[:prefix+utf8.UTFMax]
	}

	// A decoder writes whole characters. With room for exactly the first
	// character's UTF-8 and no more, it consumes exactly that character's
	// bytes; with less, none of them. (Limiting the bytes it is given
	// instead does not work: given an invalid lead byte and LF, it consumes
	// both, as two characters.)
	for room := 1; room <= utf8.UTFMax; room++ {
		dec.Reset()
		_, n, err := dec.Transform(dst[:room], src, false)
		if n > prefix {
			return n - prefix
		}
		if err == transform.ErrShortSrc {
			return -1
		}
	}
	return -1
}

// escapeLength is the length of the escape sequence b begins with: 3 or 4
// for one EscapeToGoEncoding knows, -1 when b is too short to tell, else 1.
func escapeLength(b []byte) int {
	for _, n := range []int{3, 4} {
		if len(b) < n {
			return -1
		}
		if EscapeToGoEncoding(b[:n]) != "" {
			return n
		}
	}
	return 1
}

// lengthWork is a decoder and the room CharacterLength gives it, pooled
// so that a call for every character of a long value allocates nothing.
type lengthWork struct {
	dec *encoding.Decoder
	buf [8]byte
	dst [utf8.UTFMax]byte
}

// decodedNames are the encodings getDecoder knows.
var decodedNames = []string{
	"UTF-8", "ISO-8859-1", "ISO-8859-2", "ISO-8859-3", "ISO-8859-4", "ISO-8859-5",
	"ISO-8859-6", "ISO-8859-7", "ISO-8859-8", "ISO-8859-9", "ISO-8859-11",
	"Shift_JIS", "ISO-2022-JP", "EUC-JP", "EUC-KR", "GB18030", "GBK", "ISO-2022-CN", "GB2312",
}

var (
	decoderPoolsOnce sync.Once
	decoderPools     map[string]*sync.Pool
)

// decoderPool is the pool of decoders for name, nil when getDecoder does
// not know it.
func decoderPool(name string) *sync.Pool {
	decoderPoolsOnce.Do(func() {
		decoderPools = make(map[string]*sync.Pool, len(decodedNames))
		for _, n := range decodedNames {
			n := n
			decoderPools[n] = &sync.Pool{New: func() any { return &lengthWork{dec: getDecoder(n)} }}
		}
	})
	return decoderPools[name]
}
