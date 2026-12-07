package derive

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/amrshadid/go-dicom/charset"
	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/sequence"
)

// utf8Term is the Specific Character Set of a promoted object (PS3.3
// C.12.1.1.2, Table C.12-2: ISO_IR 192 is Unicode in UTF-8).
const utf8Term = "ISO_IR 192"

// termsOf is the defined terms of a data set's Specific Character Set, one per
// value, "" being the default repertoire a first value may leave empty. A
// data set with no declaration, and one that declares the default alone, have
// no terms.
func termsOf(ds *dataset.Dataset) []string {
	raw, ok := ds.Text(specificCharacter)
	if !ok {
		return nil
	}
	terms := strings.Split(raw, `\`)
	for i := range terms {
		terms[i] = strings.TrimSpace(terms[i])
	}
	for len(terms) > 0 && terms[len(terms)-1] == "" {
		terms = terms[:len(terms)-1]
	}
	return terms
}

// decide settles the character set of the new object before anything is
// copied. The sources' set is kept, and their text carried byte for byte,
// when the sources all declare the same one and every text the caller adds
// can be written in it. Otherwise the object is promoted to ISO_IR 192 and
// the text is carried as decoded Go text (PS3.5 6.1.2.5.3): bytes of one set
// copied under another's declaration are another text, or none.
func (c *copier) decide(own []string) {
	c.terms = termsOf(c.sources[0])
	for _, s := range c.sources[1:] {
		if !slices.Equal(termsOf(s), c.terms) {
			c.promoted = true
			return
		}
	}
	for _, text := range own {
		if ok, _ := charset.CanEncode(text, c.terms); !ok {
			c.promoted = true
			return
		}
	}
}

// declare writes the Specific Character Set of the new object: ISO_IR 192
// when it was promoted, the sources' declaration otherwise, and none when
// they declare none.
func (c *copier) declare(out *dataset.Dataset) {
	out.Remove(specificCharacter)
	switch {
	case c.promoted:
		_ = out.Add(dataelem.NewDataElement(specificCharacter, dataelem.CS, utf8Term))
	case len(c.terms) > 0:
		_ = out.Add(dataelem.NewDataElement(specificCharacter, dataelem.CS, strings.Join(c.terms, `\`)))
	}
}

// text is the value of an element of a source as text, decoded from the
// source's character set when it is a character string, with the padding
// removed: what two sources are compared by, so one in ISO 2022 IR 87 and
// one in UTF-8 that hold the same name agree.
func (c *copier) text(src *dataset.Dataset, e *dataelem.DataElement) (string, error) {
	if !dataelem.IsCharacterSetVR(e.GetVR()) {
		b, _ := e.Bytes()
		return strings.TrimRight(string(b), " \x00"), nil
	}
	return decodeElement(c.ctx, e, src.GetCharacterSet())
}

// decodeElement is the text of a character string element under cs. A value
// held as Go text is text already, and is not decoded again.
func decodeElement(ctx context.Context, e *dataelem.DataElement, cs *charset.CharacterSet) (string, error) {
	raw, ok := e.GetValue().([]byte)
	if !ok {
		s, _ := e.Text()
		return strings.TrimRight(s, " \x00"), nil
	}
	encodings := []string{charset.DefaultEncoding}
	if cs != nil {
		encodings = cs.Encodings
	}
	delimiters := charset.DefaultTextDelimiters
	if e.GetVR() == dataelem.PN {
		delimiters = charset.PersonNameDelimiters
	}
	s, err := charset.DecodeBytesWithContext(ctx, raw, encodings, delimiters)
	if err != nil {
		return "", fmt.Errorf("the text cannot be decoded: %w", err)
	}
	return strings.TrimRight(s, " \x00"), nil
}

// element copies an element of a source for the new object: as it is, or,
// when the object was promoted to UTF-8, with the text of it and of its
// sequence items decoded from the source's character set.
func (c *copier) element(src *dataset.Dataset, e *dataelem.DataElement) (*dataelem.DataElement, error) {
	if !c.promoted {
		return dataset.CloneElement(e), nil
	}
	return c.transcode(src.GetCharacterSet(), e)
}

// transcode copies e with its character strings decoded under cs to Go text.
// An item that declares a character set of its own is decoded under that, and
// the declaration is left out of the copy, which is in the new object's.
func (c *copier) transcode(cs *charset.CharacterSet, e *dataelem.DataElement) (*dataelem.DataElement, error) {
	t, ok := e.Tag()
	if !ok {
		return dataset.CloneElement(e), nil
	}
	if seq, isSeq := e.GetValue().(*sequence.Sequence); isSeq {
		var items []*dataset.Dataset
		for _, raw := range seq.Items() {
			item, ok := raw.(*dataset.Dataset)
			if !ok {
				return nil, fmt.Errorf("an item of the sequence at %s is not a data set", t)
			}
			itemCS := cs
			if item.Contains(specificCharacter) {
				itemCS = item.GetCharacterSet()
			}
			copied := dataset.NewDataset()
			for _, inner := range item.ElementsInTagOrder() {
				if it, ok := inner.Tag(); ok && it == specificCharacter {
					continue
				}
				sub, err := c.transcode(itemCS, inner)
				if err != nil {
					return nil, err
				}
				if err := copied.Add(sub); err != nil {
					return nil, err
				}
			}
			items = append(items, copied)
		}
		holder := dataset.NewDataset()
		if err := holder.SetSequence(t, items...); err != nil {
			return nil, err
		}
		out, _ := holder.Get(t)
		return out, nil
	}
	if !dataelem.IsCharacterSetVR(e.GetVR()) {
		return dataset.CloneElement(e), nil
	}
	s, err := decodeElement(c.ctx, e, cs)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", t, err)
	}
	return dataelem.NewDataElement(t, e.GetVR(), s), nil
}
