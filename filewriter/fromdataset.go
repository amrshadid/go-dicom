package filewriter

import (
	"fmt"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
)

// ElementsFromDataset converts a Dataset into elements this package can write,
// descending into sequences.
//
// Reading a file and writing it back needs this conversion, and without it every
// caller writes their own — which is how sequences get lost. A sequence holds
// child data sets rather than a byte value, so a conversion that copies Value
// and ignores Items produces a file that looks complete and has every nested
// item missing. That failure is silent: the element is present, its length is
// zero, and nothing reports it.
//
// Each element is written with the VR dataset.ResolveVR settles on. A data set
// read from an Implicit VR file holds the dictionary's VR, and for Pixel Data
// that is "OB or OW". Copied into an Explicit VR header it put "OB" in the VR
// field and " or OW" where the reserved bytes and the length belong, so a reader
// took the length from "r OW" and lost Pixel Data and whatever followed it.
//
// Elements whose tag cannot be read are dropped, with a warning naming the type
// found. There is no tag to write them under, so the alternative is refusing the
// whole data set for one unreadable element.
//
// Text held as Go text is written in the character set its Specific
// Character Set scope declares, and text the set cannot hold re-declares the
// scope ISO_IR 192, with a warning (UpgradeToUTF8); see
// ElementsFromDatasetWithOptions for the other choices. It was written as
// its UTF-8 bytes whatever the declaration said.
func ElementsFromDataset(ds *dataset.Dataset) []*DataElement {
	out, _ := ElementsFromDatasetWithOptions(ds, WriteOptions{})
	return out
}

// elementsFromDataset converts ds as an item of enclosing, nearest first, which
// is where an item's elements find the Pixel Representation deciding their VR.
// text encodes the text of each scope as ElementsFromDatasetWithOptions planned.
func elementsFromDataset(ds *dataset.Dataset, enclosing []*dataset.Dataset, text *textConverter) []*DataElement {
	if ds == nil {
		return nil
	}

	out := make([]*DataElement, 0, ds.Length()+1)
	declaration, replaces := text.declaration(ds)
	// In tag order, which PS3.5 7.1 requires; it also puts Bits Allocated
	// ahead of Pixel Data, which a big endian write needs to swap at the
	// right width (#214).
	for _, elem := range ds.ElementsInTagOrder() {
		t, ok := elem.Tag()
		if !ok {
			config.GetLogger().Warn("filewriter: dropping an element with an unreadable tag",
				"type", elem.GetTag())
			continue
		}

		if seq, isSeq := elem.GetValue().(*sequence.Sequence); isSeq {
			written := &DataElement{
				Tag:   t,
				VR:    "SQ",
				Items: sequenceItems(seq, append([]*dataset.Dataset{ds}, enclosing...), text),
			}
			text.keepSequenceForm(elem, written)
			out = append(out, written)
			continue
		}

		// dataelem.ValueBytes renders what a caller may have put in the data set:
		// bytes, text, or Go numbers, which were dropped here until #119. The
		// network encoder uses the same function, so the two cannot disagree.
		vr := ds.ResolveVR(t, elem, enclosing...)

		// An element unchanged since it was read is written as it was read,
		// when the writer keeps the file (WriteOptions.Preserve).
		if kept, keep, drop := text.kept(ds, t, vr, elem); drop {
			continue
		} else if keep {
			out = append(out, kept)
			continue
		}

		// A value left in the file the data set was read from is copied
		// from there when written (SetValueSource), under the VR a value in
		// memory would get.
		if ref, inFile := elem.GetValue().(dataelem.ValueInFile); inFile {
			out = append(out, &DataElement{Tag: t, VR: string(vr), InFile: &ref})
			continue
		}

		// Made as it is written: redacted pixels, for one.
		if stream, streamed := elem.GetValue().(*dataelem.StreamedValue); streamed {
			out = append(out, &DataElement{Tag: t, VR: string(vr), Stream: stream})
			continue
		}

		// Supplied as a stream by the caller, and copied from it as it is
		// written: a value larger than memory, for one.
		if source, isSource := elem.GetValue().(dataelem.ValueSource); isSource {
			out = append(out, &DataElement{Tag: t, VR: string(vr), Source: source})
			continue
		}

		value, err := dataelem.ValueBytes(vr, elem.GetValue())
		if err != nil {
			// A value that cannot be rendered is reported rather than written as
			// empty. Silently writing nothing is what a discarded type assertion
			// used to do here, and it produced files where every element was
			// present, correctly typed, and empty.
			config.GetLogger().Warn("filewriter: dropping an element whose value cannot be written",
				"tag", t.String(), "vr", vr, "type", fmt.Sprintf("%T", elem.GetValue()), "err", err)
			continue
		}

		if declaration != nil && replaces && t == specificCharacterSetTag {
			out = append(out, declaration)
			continue
		}
		value = text.text(ds, vr, elem.GetValue(), value)

		// A value held by reference, never fetched, has nothing a file can
		// carry: it is written empty, as it always was, and said so.
		if len(value) == 0 && elem.BulkDataURI != "" {
			config.GetLogger().Warn("filewriter: writing an element held by BulkDataURI with no value; fetch it first to keep it",
				"tag", t.String(), "vr", vr, "uri", elem.BulkDataURI)
		}

		out = append(out, &DataElement{
			Tag:    t,
			VR:     string(vr),
			Value:  value,
			Length: uint32(len(value)),
		})
	}
	if declaration != nil && !replaces {
		// Added where tag order puts it (PS3.5 7.1).
		at := len(out)
		for i, e := range out {
			if e.Tag > specificCharacterSetTag {
				at = i
				break
			}
		}
		out = append(out[:at], append([]*DataElement{declaration}, out[at:]...)...)
	}
	return out
}

// sequenceItems converts a sequence's items, recursing through
// elementsFromDataset so nesting of any depth is carried across. enclosing is
// the chain of data sets the items sit inside, nearest first.
func sequenceItems(seq *sequence.Sequence, enclosing []*dataset.Dataset, text *textConverter) []*SequenceItem {
	if seq == nil {
		return nil
	}

	items := make([]*SequenceItem, 0, seq.Length())
	for _, raw := range seq.Items() {
		child, ok := raw.(*dataset.Dataset)
		if !ok {
			// Not something this package produced; there is no way to write it
			// as an item, and guessing would corrupt the sequence.
			continue
		}
		items = append(items, &SequenceItem{
			Elements:        elementsFromDataset(child, enclosing, text),
			UndefinedLength: text.itemUndefined(child),
		})
	}
	return items
}

// explicitVRLittleEndianUID is what an uncompressed data set is stored as.
const explicitVRLittleEndianUID = "1.2.840.10008.1.2.1"

// StorageTransferSyntax returns the transfer syntax a data set should be written
// in by something that keeps what it is sent: an archive, or a storage SCP.
//
// Uncompressed data is written as Explicit VR Little Endian whatever it arrived
// as. It is the same data under a different encoding, and Explicit VR is the one
// every reader handles without consulting a dictionary.
//
// Encapsulated pixel data keeps the syntax it arrived in, because the syntax is
// the only record of which codec made the fragments. storescp and qrscp wrote
// every instance as Explicit VR Little Endian, so a JPEG instance became a file
// declaring native pixels and holding JPEG fragments — decodable by nothing, and
// unrecoverable, since the syntax that described it was gone.
func StorageTransferSyntax(ds *dataset.Dataset) string {
	if ds != nil && isEncapsulatedSyntax(ds.TransferSyntaxUID()) {
		return ds.TransferSyntaxUID()
	}
	return explicitVRLittleEndianUID
}
