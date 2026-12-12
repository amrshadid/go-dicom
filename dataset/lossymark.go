package dataset

import (
	"strings"

	"github.com/amrshadid/go-dicom/compress"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// tagLossyImageCompressionMethod is Lossy Image Compression Method
// (0028,2114).
var tagLossyImageCompressionMethod = tag.New(0x0028, 0x2114)

// MarkLossyCompression records that the pixel data has been through the
// lossy coding of transfer syntax syntax, as PS3.3 C.7.6.1.1.5 has every
// later copy of an image say: Lossy Image Compression (0028,2110) becomes
// "01" ("Once this Attribute has been set to a Value of "01" it shall not
// be reset"), and Lossy Image Compression Method (0028,2114), when the data
// set gives none, is the syntax's Defined Term (C.7.6.1.1.5.1,
// uid.TransferSyntaxFacts.LossyMethod). No ratio is written: what the
// stream was compressed from is not known here.
//
// stream is the syntax the coded stream says it is in
// (compress.DescribeFrame), or "" when it was not read. A syntax that may
// be lossless (JPEG 2000 .91, HTJ2K .203, JPEG-LS .81 at NEAR 0, JPEG XL
// .112) holding a stream that says it is lossless is not marked. Nothing
// is done for a lossless syntax either, or when (0028,2110) is "01"
// already. It reports whether the data set changed.
//
// Transcode calls it when it decodes pixel data held in a lossy syntax, so
// a copy sent native, as a retrieve's re-encode sends one, keeps the mark;
// a DICOMweb STOW-RS of compressed frames calls it for the syntax they are
// stored in.
func (ds *Dataset) MarkLossyCompression(syntax, stream string) bool {
	f, _ := uid.GetTransferSyntaxFacts(syntax)
	if f.LossyMethod == "" {
		return false
	}
	if s, ok := uid.GetTransferSyntaxFacts(stream); ok && s.Lossless {
		return false
	}
	if elem, ok := ds.Get(tagLossyImageCompression); ok {
		if v, err := extractStringValue(elem); err == nil && strings.TrimSpace(strings.TrimRight(v, "\x00")) == "01" {
			return false
		}
	}
	replaceElement(ds, tagLossyImageCompression, dataelem.CS, []byte("01"))
	if method, err := ds.GetTextValue(tagLossyImageCompressionMethod); err != nil ||
		strings.Trim(method, " \x00") == "" {
		replaceElement(ds, tagLossyImageCompressionMethod, dataelem.CS, dataelem.PadToEven(dataelem.CS, []byte(f.LossyMethod)))
	}
	return true
}

// markLossySource marks out, a copy of ds being decoded from a lossy
// syntax, with that syntax (MarkLossyCompression). The stream syntax is
// read from ds's first frame; a frame that cannot be read leaves it
// unknown, and the syntax decides.
func (ds *Dataset) markLossySource(out *Dataset, source string) {
	f, _ := uid.GetTransferSyntaxFacts(source)
	if f.LossyMethod == "" {
		return
	}
	stream := ""
	if frame, err := ds.GetEncapsulatedFrame(0); err == nil {
		if d, err := compress.DescribeFrame(frame); err == nil {
			stream = d.TransferSyntax
		}
	}
	out.MarkLossyCompression(source, stream)
}
