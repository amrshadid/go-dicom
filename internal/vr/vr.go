// Package vr holds what the library knows about Value Representations that
// the file parser needs: which VRs exist, which are text, which a Specific
// Character Set applies to, how wide a number of each is, and what a
// dictionary entry offering a choice allows (PS3.5 6.2, PS3.6 6).
//
// It is the one place these facts live. dataelem's exported functions
// (IsValidVR, IsTextVR, SwapByteOrder, VRChoices and the rest) answer from
// here, and so does the file parser, which must not import dataelem: dataelem
// brings waveforms with it, and a program that only reads attributes should
// not link more than the parser.
package vr

import "strings"

// all are the standard VRs (PS3.5 Table 6.2-1).
var all = map[string]bool{
	"AE": true, "AS": true, "AT": true, "CS": true, "DA": true, "DS": true, "DT": true,
	"FD": true, "FL": true, "IS": true, "LO": true, "LT": true, "OB": true, "OD": true,
	"OF": true, "OL": true, "OV": true, "OW": true, "PN": true, "SH": true, "SL": true,
	"SQ": true, "SS": true, "ST": true, "SV": true, "TM": true, "UC": true, "UI": true,
	"UL": true, "UN": true, "UR": true, "US": true, "UT": true, "UV": true,
}

// text are the VRs whose values are character strings.
var text = map[string]bool{
	"AE": true, "AS": true, "CS": true, "DA": true, "DS": true, "DT": true, "IS": true,
	"LO": true, "LT": true, "PN": true, "SH": true, "ST": true, "TM": true, "UC": true,
	"UI": true, "UR": true, "UT": true,
}

// IsValid reports whether vr is a standard VR.
func IsValid(vr string) bool { return all[vr] }

// IsText reports whether a value of vr is a character string.
func IsText(vr string) bool { return text[vr] }

// HasLongLength reports whether an explicit VR data element carries the VR,
// two reserved bytes and a 4-byte length, rather than the VR and a 2-byte
// length (PS3.5 7.1.2, Table 7.1-1): OB, OD, OF, OL, OV, OW, SQ, SV, UC, UN,
// UR, UT and UV. It is the one list of them: the reader and the writer both
// use it. A VR that is not standard has the short form, which is what a reader
// that meets one has to assume.
func HasLongLength(vr string) bool {
	switch vr {
	case "OB", "OD", "OF", "OL", "OV", "OW", "SQ", "SV", "UC", "UN", "UR", "UT", "UV":
		return true
	}
	return false
}

// IsCharacterSet reports whether Specific Character Set (0008,0005) applies
// to values of vr: SH, LO, UC, ST, LT, UT and PN (PS3.5 6.1.2.3, Table
// 6.2-1). The other text VRs are in the default repertoire whatever it says.
func IsCharacterSet(vr string) bool {
	switch vr {
	case "SH", "LO", "UC", "ST", "LT", "UT", "PN":
		return true
	}
	return false
}

// Widths maps each VR whose value is a sequence of multi-byte numbers to the
// width of one number. Text VRs and byte-oriented VRs (OB, UN) carry no byte
// order and are absent. AT is a pair of 16-bit values (group then element),
// so it swaps as 2-byte units like US.
//
// It is the one table of widths: ValueSize reads it for the size of one
// value, and every package that needs a width asks this one.
var Widths = map[string]int{
	"US": 2, "SS": 2, "OW": 2, "AT": 2,
	"UL": 4, "SL": 4, "FL": 4, "OL": 4, "OF": 4,
	"FD": 8, "OD": 8, "SV": 8, "UV": 8, "OV": 8,
}

// IsBinaryNumber reports whether a value of vr is a sequence of fixed-width
// binary numbers: US, SS, UL, SL, SV, UV, FL and FD (PS3.5 Table 6.2-1).
// AT, which is a sequence of tags, and DS and IS, which are text, are not.
func IsBinaryNumber(vr string) bool {
	switch vr {
	case "US", "SS", "UL", "SL", "SV", "UV", "FL", "FD":
		return true
	}
	return false
}

// IsFloatingPoint reports whether vr holds IEEE floating point numbers: FL and
// FD (PS3.5 Table 6.2-1).
func IsFloatingPoint(vr string) bool { return vr == "FL" || vr == "FD" }

// IsSigned reports whether vr holds signed integers: SS, SL and SV.
func IsSigned(vr string) bool { return vr == "SS" || vr == "SL" || vr == "SV" }

// HasNumberType reports whether the value of vr is a sequence of fixed-width
// numbers of a type the VR itself gives: the binary numbers (IsBinaryNumber)
// and the words OF and OD (floating point) and OL and OV (unsigned). OW is not
// one: its words are signed or unsigned by the image that holds them (Pixel
// Representation), and OB and UN are bytes.
func HasNumberType(vr string) bool {
	switch vr {
	case "OF", "OD", "OL", "OV":
		return true
	}
	return IsBinaryNumber(vr)
}

// IsFloatingValue reports whether a value of vr is a sequence of IEEE floating
// point numbers: FL and FD, and the words OF and OD.
func IsFloatingValue(vr string) bool {
	return vr == "FL" || vr == "FD" || vr == "OF" || vr == "OD"
}

// IsSingleValued reports whether an element of vr holds one value whatever
// it contains, so that a backslash in it is a character and not a separator:
// LT, ST, UT and UR (PS3.5 6.2, Table 6.2-1 and 6.4).
func IsSingleValued(vr string) bool {
	switch vr {
	case "LT", "ST", "UT", "UR":
		return true
	}
	return false
}

// LengthInCharacters reports whether PS3.5 Table 6.2-1 gives the maximum
// length of a value of vr in characters, as it does for LO, LT, PN, SH and ST;
// for the others it is in bytes.
func LengthInCharacters(vr string) bool {
	switch vr {
	case "LO", "LT", "PN", "SH", "ST":
		return true
	}
	return false
}

// BinaryUnit gives the unit the length of a binary VR's value is a multiple of
// (PS3.5 Table 6.2-1, 6.4), and 0 for a VR that is not binary: the width of
// one number for US, SS, UL, SL, FL, FD, SV and UV, 4 for AT, and the width of
// one number of OW, OF, OL, OD and OV, whose elements hold any number of them.
func BinaryUnit(vr string) int {
	if vr == "AT" {
		return 4
	}
	return Widths[vr]
}

// ValueSize gives the number of bytes of one value of a VR whose values all
// have one length, and 0 for the others (PS3.5 Table 6.2-1): the binary numbers
// by their width, AT, AS and DA by the length of the value. It differs from
// Widths for AT (a 4-byte value that swaps as two 2-byte units) and in leaving
// out OW, OL, OF, OD and OV, whose elements hold any number of values.
func ValueSize(vr string) int {
	switch {
	case IsBinaryNumber(vr):
		return Widths[vr]
	case vr == "AT" || vr == "AS":
		return 4
	case vr == "DA":
		return 8
	}
	return 0
}

// SwapBytes reverses each width-byte unit of value in place. A width below
// two, or a value shorter than one unit, is left alone.
func SwapBytes(value []byte, width int) {
	if width < 2 || len(value) < width {
		return
	}
	for off := 0; off+width <= len(value); off += width {
		for i, j := off, off+width-1; i < j; i, j = i+1, j-1 {
			value[i], value[j] = value[j], value[i]
		}
	}
}

// PixelDataSwapWidth gives the unit native Pixel Data must be reversed in
// when converting byte order, or 0 when it must not be reversed at all. See
// dataelem.PixelDataSwapWidth for why OW at 32 or 64 bits allocated is
// reversed at the sample width (#124), and OB never.
func PixelDataSwapWidth(vr string, bitsAllocated int) int {
	if vr != "OW" {
		return Widths[vr]
	}
	if bitsAllocated >= 32 && bitsAllocated%8 == 0 {
		return bitsAllocated / 8
	}
	return Widths["OW"]
}

// SwapByteOrder converts a value between big and little endian in place,
// reversing each multi-byte number according to the VR's width. It is its
// own inverse; a value of a VR with no byte order is left untouched.
func SwapByteOrder(vr string, value []byte) {
	if width, sensitive := Widths[vr]; sensitive {
		SwapBytes(value, width)
	}
}

// choiceSeparator joins the alternatives of a dictionary VR that offers a
// choice, as the standard's data dictionary writes them: "OB or OW", "US or
// SS", "US or SS or OW" (PS3.6 Table 6-1, and the notes of Annex A).
const choiceSeparator = " or "

// Choices returns the VRs a dictionary entry allows: one for an ordinary
// entry, several for one that offers a choice ("US or OW" gives US and OW).
func Choices(entry string) []string {
	return strings.Split(entry, choiceSeparator)
}

// OffersChoice reports whether a dictionary entry offers a choice of VRs.
func OffersChoice(entry string) bool {
	return strings.Contains(entry, choiceSeparator)
}

// MatchesDictionary reports whether an element's VR is one the dictionary's
// entry allows for its tag: the entry itself, or one of the choices Choices
// gives.
//
// The entry itself matches because that is what an element read from an
// Implicit VR file carries: its VR comes from the dictionary, and where the
// dictionary offers a choice the reader keeps the whole of it, "OB or OW" for
// Pixel Data. Compared with each choice only, such an element was reported as
// a mismatch with itself (#483).
func MatchesDictionary(actual, entry string) bool {
	if actual == entry {
		return true
	}
	for _, choice := range Choices(entry) {
		if actual == choice {
			return true
		}
	}
	return false
}
