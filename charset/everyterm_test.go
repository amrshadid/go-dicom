package charset

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/config"
)

// raising is a context whose writing and reading validation are RAISE, so an
// encoder that cannot write a character says so instead of substituting.
func raising() context.Context {
	ctx := config.WithWritingValidationMode(context.Background(), config.RAISE)
	return config.WithReadingValidationMode(ctx, config.RAISE)
}

// TestEncodeMatchesReferenceBytes encodes text with sets this package wrote
// wrongly or not at all, and compares the bytes with those of another
// implementation: pydicom 3.0.2's encode_string for ISO 2022 IR 159 (Python's
// iso2022_jp_2 codec), Python's iso8859_15 codec for ISO_IR 203 (which pydicom
// 3.0.2 does not know; the bytes are what its machinery writes once the term is
// registered as the other ISO 8859 parts are), and the encoded representations
// PS3.5 Annex I and K print for ISO 2022 IR 149 and IR 58. Each value is
// decoded back to the text.
func TestEncodeMatchesReferenceBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		terms []string
		text  string
		want  []byte
	}{
		{"ISO_IR 203", []string{"ISO_IR 203"}, "Ærøskøbing €",
			[]byte{0xC6, 'r', 0xF8, 's', 'k', 0xF8, 'b', 'i', 'n', 'g', ' ', 0xA4}},
		{"ISO 2022 IR 203 alone", []string{"ISO 2022 IR 203"}, "Ærøskøbing €",
			[]byte{0xC6, 'r', 0xF8, 's', 'k', 0xF8, 'b', 'i', 'n', 'g', ' ', 0xA4}},
		{"ISO 2022 IR 203 as an extension", []string{"", "ISO 2022 IR 203"}, "Ærøskøbing €",
			[]byte{0x1B, '-', 'b', 0xC6, 'r', 0xF8, 's', 'k', 0xF8, 'b', 'i', 'n', 'g', ' ', 0xA4}},
		{"ISO 2022 IR 87 and 159", []string{"", "ISO 2022 IR 87", "ISO 2022 IR 159"}, "（株）丂",
			[]byte{0x1B, '$', 'B', 0x21, 0x4A, 0x33, 0x74, 0x21, 0x4B, 0x1B, '$', '(', 'D', 0x30, 0x21, 0x1B, '(', 'B'}},
		{"ISO 2022 IR 159 alone", []string{"", "ISO 2022 IR 159"}, "丂",
			[]byte{0x1B, '$', '(', 'D', 0x30, 0x21, 0x1B, '(', 'B'}},
		{"ISO 2022 IR 159 then 87", []string{"", "ISO 2022 IR 87", "ISO 2022 IR 159"}, "丂山",
			[]byte{0x1B, '$', '(', 'D', 0x30, 0x21, 0x1B, '$', 'B', 0x3B, 0x33, 0x1B, '(', 'B'}},
		{"ISO 2022 IR 159 then ASCII", []string{"", "ISO 2022 IR 87", "ISO 2022 IR 159"}, "丂a",
			[]byte{0x1B, '$', '(', 'D', 0x30, 0x21, 0x1B, '(', 'B', 'a'}},
		{"ISO 2022 IR 149 (PS3.5 I.2)", []string{"", "ISO 2022 IR 149"}, "Hong^Gildong=洪^吉洞=홍^길동",
			[]byte{0x48, 0x6F, 0x6E, 0x67, 0x5E, 0x47, 0x69, 0x6C, 0x64, 0x6F, 0x6E, 0x67, 0x3D,
				0x1B, 0x24, 0x29, 0x43, 0xFB, 0xF3, 0x5E, 0x1B, 0x24, 0x29, 0x43, 0xD1, 0xCE, 0xD4, 0xD7, 0x3D,
				0x1B, 0x24, 0x29, 0x43, 0xC8, 0xAB, 0x5E, 0x1B, 0x24, 0x29, 0x43, 0xB1, 0xE6, 0xB5, 0xBF}},
		{"ISO 2022 IR 58 (PS3.5 K.2)", []string{"", "ISO 2022 IR 58"}, "Zhang^XiaoDong=张^小东=",
			[]byte{0x5A, 0x68, 0x61, 0x6E, 0x67, 0x5E, 0x58, 0x69, 0x61, 0x6F, 0x44, 0x6F, 0x6E, 0x67, 0x3D,
				0x1B, 0x24, 0x29, 0x41, 0xD5, 0xC5, 0x5E, 0x1B, 0x24, 0x29, 0x41, 0xD0, 0xA1, 0xB6, 0xAB, 0x3D}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encodings, err := ConvertEncodingsWithContext(raising(), tc.terms)
			if err != nil {
				t.Fatalf("ConvertEncodings: %v", err)
			}
			got, err := EncodeStringWithContext(raising(), tc.text, encodings)
			if err != nil {
				t.Fatalf("EncodeString: %v", err)
			}
			if !bytes.Equal(got, tc.want) {
				t.Errorf("EncodeString(%q) =\n % x\nwant\n % x", tc.text, got, tc.want)
			}
			back, err := DecodeBytesWithContext(raising(), tc.want, encodings, PersonNameDelimiters)
			if err != nil {
				t.Fatalf("DecodeBytes: %v", err)
			}
			if back != tc.text {
				t.Errorf("DecodeBytes = %q, want %q", back, tc.text)
			}
		})
	}
}

// TestMultiByteSetsHoldOnlyTheirOwnCharacters writes characters that x/text's
// encoders for the wider sets hold and the DICOM sets do not. x/text's EUC-KR
// is CP949, with Hangul outside KS X 1001's 94x94 set written as UHC codes, and
// what IR 58 used was the GB18030 encoder, which writes GBK and four-byte codes
// outside GB2312. Such bytes are not ISO-IR 149 or ISO-IR 58 at all.
func TestMultiByteSetsHoldOnlyTheirOwnCharacters(t *testing.T) {
	for _, tc := range []struct {
		terms []string
		text  string
	}{
		{[]string{"", "ISO 2022 IR 149"}, "똠"}, // U+B620, UHC 0x8C 0x63
		{[]string{"", "ISO 2022 IR 58"}, "東"},  // traditional; GBK 0x96 0x7C
		{[]string{"", "ISO 2022 IR 58"}, "€"},  // GBK 0x80
		{[]string{"GB2312"}, "東"},
	} {
		if got, err := EncodeStringWithContext(raising(), tc.text, tc.terms); err == nil {
			t.Errorf("%q under %q was written as % x", tc.text, tc.terms, got)
		}
		if ok, at := CanEncode(tc.text, tc.terms); ok || at != 0 {
			t.Errorf("CanEncode(%q, %q) = %v, %d; want false, 0", tc.text, tc.terms, ok, at)
		}
	}
}

// TestGB2312IsEUCCN reads and writes the Go name "GB2312" as GB 2312 in EUC-CN
// form, what the name means. It was HZ, the 7-bit form with ~{ and ~} shifts,
// in which these bytes are not Chinese.
func TestGB2312IsEUCCN(t *testing.T) {
	got, err := DecodeBytesWithContext(raising(), []byte{0xD5, 0xC5}, []string{"GB2312"}, nil)
	if err != nil || got != "张" {
		t.Errorf("DecodeBytes(d5 c5, GB2312) = %q, %v; want 张", got, err)
	}
	enc, err := EncodeStringWithContext(raising(), "张", []string{"GB2312"})
	if err != nil || !bytes.Equal(enc, []byte{0xD5, 0xC5}) {
		t.Errorf("EncodeString(张, GB2312) = % x, %v; want d5 c5", enc, err)
	}
}

// termSamples is text in the repertoire of each registration's G1 (or only)
// set, for writing and reading under every defined term.
var termSamples = map[string]string{
	"ISO-IR 6":   "Smith^John",
	"ISO-IR 100": "Müller^Jérôme",
	"ISO-IR 101": "Dvořák^Łukasz",
	"ISO-IR 109": "Ħaġar^Ġużeppi",
	"ISO-IR 110": "Ģirts^Ķēniņš",
	"ISO-IR 144": "Люкceмбypг",
	"ISO-IR 127": "قباني^لنزار",
	"ISO-IR 126": "Διονυσιος",
	"ISO-IR 138": "שרון^דבורה",
	"ISO-IR 148": "Çavuşoğlu^Gülşen",
	"ISO-IR 203": "Ærøskøbing €",
	"ISO-IR 13":  "ﾔﾏﾀﾞ^ﾀﾛｳ",
	"ISO-IR 166": "นาย^สมชาย",
	"ISO-IR 87":  "山田^太郎",
	"ISO-IR 159": "丂^乚",
	"ISO-IR 149": "홍^길동",
	"ISO-IR 58":  "张^小东",
	"ISO_IR 192": "Wang^XiaoDong=王^小東=",
	"GB18030":    "Wang^XiaoDong=王^小东=",
	"GBK":        "Wang^XiaoDong=王^小东=",
}

// TestEveryDefinedTermWritesAndReads takes every defined term of PS3.3 Tables
// C.12-2 to C.12-5, as Terms lists them from the standard's XML, and writes
// and reads text of its repertoire under it, alone or as a code extension
// after the default repertoire. A code extension's escape sequences must be
// those the table gives.
func TestEveryDefinedTermWritesAndReads(t *testing.T) {
	terms := Terms()
	if len(terms) != 33 {
		t.Errorf("Terms() lists %d terms; Tables C.12-2 to C.12-5 have 33", len(terms))
	}
	tables := map[string]int{}
	for _, info := range terms {
		tables[info.Table]++
		if GetEncodingInfo(info.Term) == nil {
			t.Errorf("%q (Table %s) is not known", info.Term, info.Table)
			continue
		}
		var sample string
		for _, el := range info.Elements {
			if s, ok := termSamples[el.Registration]; ok && el.Registration != "ISO-IR 6" {
				sample = s
			}
			if info.CodeExtensions && el.Registration != "ISO-IR 6" && el.Registration != "ISO-IR 14" {
				if want := GetEncodingInfo(info.Term).EscapeSequence; !bytes.Equal(el.Escape, want) {
					t.Errorf("%q: the table's escape for %s is % x, this package uses % x", info.Term, el.Registration, el.Escape, want)
				}
			}
		}
		if sample == "" {
			sample = termSamples[info.Term]
		}
		if sample == "" {
			sample = termSamples["ISO-IR 6"]
		}
		declared := []string{info.Term}
		if info.MultiByte && info.CodeExtensions {
			// The multi-byte sets with code extensions are never the first
			// value (PS3.3 C.12.1.1.2).
			declared = []string{"", info.Term}
		}
		t.Run(info.Term, func(t *testing.T) {
			if ok, at := CanEncode(sample, declared); !ok {
				t.Fatalf("CanEncode(%q, %q) = false at %d", sample, declared, at)
			}
			encoded, err := EncodeStringWithContext(raising(), sample, declared)
			if err != nil {
				t.Fatalf("EncodeString: %v", err)
			}
			back, err := DecodeBytesWithContext(raising(), encoded, declared, PersonNameDelimiters)
			if err != nil {
				t.Fatalf("DecodeBytes: %v", err)
			}
			if back != sample {
				t.Errorf("read back %q, want %q (bytes % x)", back, sample, encoded)
			}
		})
	}
	for table, n := range map[string]int{"C.12-2": 13, "C.12-3": 13, "C.12-4": 4, "C.12-5": 3} {
		if tables[table] != n {
			t.Errorf("Table %s: %d terms, want %d", table, tables[table], n)
		}
	}
}

// TestCanEncode reports whether text fits the declared character sets, and
// where the first character that does not is, as a byte offset into the text.
// No declaration is the default repertoire, ASCII (PS3.5 6.1.2.2).
func TestCanEncode(t *testing.T) {
	for _, tc := range []struct {
		text  string
		terms []string
		ok    bool
		at    int
	}{
		{"Ærøskøbing €", []string{"ISO_IR 100"}, false, len("Ærøskøbing ")},
		{"Ærøskøbing €", []string{"ISO_IR 203"}, true, -1},
		{"Smith", nil, true, -1},
		{"Müller", nil, false, 1},
		{"Müller", []string{""}, false, 1},
		{"（株）丂", []string{"", "ISO 2022 IR 87"}, false, len("（株）")},
		{"（株）丂", []string{"", "ISO 2022 IR 87", "ISO 2022 IR 159"}, true, -1},
		{"€", []string{"ISO_IR 192"}, true, -1},
		{"Müller", []string{"", "ISO 2022 IR 87"}, false, 1},
	} {
		ok, at := CanEncode(tc.text, tc.terms)
		if ok != tc.ok || at != tc.at {
			t.Errorf("CanEncode(%q, %q) = %v, %d; want %v, %d", tc.text, tc.terms, ok, at, tc.ok, tc.at)
		}
	}
}

// TestUnencodableTextIsAQuestionMark writes a character the declared set does
// not hold. pydicom's encode_string writes "?" in its place under WARN, with a
// warning; this wrote the value's UTF-8 bytes under the declared set, so the
// file said Latin-1 and held UTF-8. Now WARN writes "?" and logs, IGNORE writes
// "?" silently, and RAISE returns an error.
func TestUnencodableTextIsAQuestionMark(t *testing.T) {
	var logged bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logged, nil))
	for _, tc := range []struct {
		mode  config.ValidationMode
		terms []string
		text  string
		want  []byte
		log   bool
	}{
		{config.WARN, []string{"ISO_IR 100"}, "€", []byte("?"), true},
		{config.WARN, []string{"ISO_IR 100"}, "a€é", []byte{'a', '?', 0xE9}, true},
		{config.IGNORE, []string{"ISO_IR 100"}, "€", []byte("?"), false},
		{config.WARN, []string{"", "ISO 2022 IR 87"}, "山€", []byte{0x1B, '$', 'B', 0x3B, 0x33, 0x1B, '(', 'B', '?'}, true},
	} {
		logged.Reset()
		ctx := config.WithWritingValidationMode(config.WithLogger(context.Background(), logger), tc.mode)
		got, err := EncodeStringWithContext(ctx, tc.text, tc.terms)
		if err != nil {
			t.Errorf("%v %q: %v", tc.mode, tc.text, err)
			continue
		}
		if !bytes.Equal(got, tc.want) {
			t.Errorf("%v %q under %q = % x, want % x", tc.mode, tc.text, tc.terms, got, tc.want)
		}
		if said := strings.Contains(logged.String(), "?"); said != tc.log {
			t.Errorf("%v %q: logged %q", tc.mode, tc.text, logged.String())
		}
	}
	if _, err := EncodeStringWithContext(raising(), "€", []string{"ISO_IR 100"}); err == nil {
		t.Error("RAISE: no error")
	}
}
