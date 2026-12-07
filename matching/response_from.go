package matching

import (
	"errors"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/sequence"
	"github.com/amrshadid/go-dicom/tag"
)

// AttributeLister is an Attributes that can say which attributes it holds.
// ResponseFrom needs it to answer a sequence key with no item, or one empty
// item, which asks for each of the candidate's items whole: from an item that
// cannot list its attributes, such an answer holds an empty item.
type AttributeLister interface {
	// Tags returns the tags of the attributes held, in any order.
	Tags() []tag.Tag
}

// ResponseFrom is Response for a candidate that is not a data set: an index
// row, a catalog entry, anything that gives its values through Attributes,
// so that it need not be made into a data set to be answered from. The answer
// holds the same keys with the same values as Response would give for the
// data set the candidate stands for, its text as UTF-8 (or in
// Options.AnswerCharacterSet), with a VR the query gives or, for an
// attribute only the candidate names, the dictionary's.
//
// A value of VR US, SS, UL, SL, UV, SV, FL or FD, which Attributes gives as
// decimal text, is answered as the number it is; one that cannot be read as
// one is answered with no value, as an attribute the candidate does not
// hold.
func ResponseFrom(query *dataset.Dataset, candidate Attributes, opts Options) (*dataset.Dataset, error) {
	if query == nil {
		return nil, errors.New("matching: the query is nil")
	}
	if candidate == nil {
		return nil, errors.New("matching: the candidate is nil")
	}
	opts = withZone(query, opts)
	if opts.queryZone != nil {
		opts.storedZone = (&Identifier{zone: opts.queryZone}).storedZone(candidate)
	}
	answer, err := respondFrom(query, candidate, 0, nil, opts)
	if err != nil {
		return nil, err
	}
	return finishAnswer(answer, opts)
}

// respondFrom answers one level, as respond does for a data set.
func respondFrom(query *dataset.Dataset, candidate Attributes, parent tag.Tag, queryInherited []string,
	opts Options) (*dataset.Dataset, error) {

	queryEncodings := attrmatch.TextEncodings(query, queryInherited)
	answer := dataset.NewDataset()
	for _, elem := range query.GetAll() {
		t, ok := elem.Tag()
		if !ok || !isKey(t) {
			continue
		}
		if opts.Skip != nil && opts.Skip(parent, elem) {
			continue
		}
		var out *dataelem.DataElement
		if isSequence(elem) {
			seq, err := respondSequenceFrom(elem, t, candidate, queryEncodings, opts)
			if err != nil {
				return nil, err
			}
			out = dataelem.NewDataElement(t, dataelem.SQ, seq)
		} else {
			value, held := candidate.Value(t)
			out = valueElement(t, keyVR(elem, t), value, held)
		}
		if err := answer.Add(out); err != nil {
			return nil, err
		}
	}
	return answer, nil
}

// respondSequenceFrom answers a sequence key, as respondSequence does.
func respondSequenceFrom(queryElem *dataelem.DataElement, t tag.Tag, candidate Attributes,
	queryEncodings []string, opts Options) (*sequence.Sequence, error) {

	answered := sequence.New()
	item, hasItem := queryItem(queryElem)
	if hasItem && !holdsKeys(item) {
		hasItem = false
	}
	var itemID *Identifier
	if hasItem {
		itemID = compile(item, t, queryEncodings, opts)
	}
	for _, storedItem := range candidate.Items(t) {
		var out *dataset.Dataset
		var err error
		if !hasItem {
			out, err = wholeItem(storedItem)
		} else {
			if !itemID.matchIn(storedItem, opts.storedZone) {
				continue
			}
			out, err = respondFrom(item, storedItem, t, queryEncodings, opts)
		}
		if err != nil {
			return nil, err
		}
		if err := answered.Append(out); err != nil {
			return nil, err
		}
	}
	return answered, nil
}

// wholeItem copies every attribute an item lists, with the dictionary's VR.
func wholeItem(item Attributes) (*dataset.Dataset, error) {
	out := dataset.NewDataset()
	lister, ok := item.(AttributeLister)
	if !ok {
		return out, nil
	}
	for _, t := range lister.Tags() {
		if !isKey(t) {
			continue
		}
		vr := dataelem.VR(t.GetVR())
		if !dataelem.IsValidVR(vr) {
			vr = dataelem.UN
		}
		var elem *dataelem.DataElement
		if value, held := item.Value(t); held && vr != dataelem.SQ {
			elem = valueElement(t, vr, value, true)
		} else {
			seq := sequence.New()
			for _, sub := range item.Items(t) {
				copied, err := wholeItem(sub)
				if err != nil {
					return nil, err
				}
				if err := seq.Append(copied); err != nil {
					return nil, err
				}
			}
			elem = dataelem.NewDataElement(t, dataelem.SQ, seq)
		}
		if err := out.Add(elem); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// valueElement is an attribute of the answer from the text Attributes gives:
// a number for a VR of binary numbers, the text for any other.
func valueElement(t tag.Tag, vr dataelem.VR, value string, held bool) *dataelem.DataElement {
	if !held {
		return dataelem.NewDataElement(t, vr, "")
	}
	switch vr {
	case dataelem.US, dataelem.UL, dataelem.UV, dataelem.SS, dataelem.SL, dataelem.SV,
		dataelem.FL, dataelem.FD:
		numbers, ok := parseNumbers(vr, value)
		if !ok {
			return dataelem.NewDataElement(t, vr, "")
		}
		return dataelem.NewDataElement(t, vr, numbers)
	case dataelem.OB, dataelem.OW, dataelem.OL, dataelem.OV, dataelem.OF, dataelem.OD, dataelem.UN:
		return dataelem.NewDataElement(t, vr, []byte(value))
	}
	return dataelem.NewDataElement(t, vr, value)
}

// parseNumbers reads backslash-separated decimal values as the Go numbers of
// a VR: unsigned, signed or floating point.
func parseNumbers(vr dataelem.VR, value string) (any, bool) {
	value = attrmatch.TrimPadding(value)
	if value == "" {
		return []int64{}, true
	}
	parts := strings.Split(value, `\`)
	switch vr {
	case dataelem.US, dataelem.UL, dataelem.UV:
		out := make([]uint64, len(parts))
		for i, p := range parts {
			n, err := strconv.ParseUint(strings.TrimSpace(p), 10, 64)
			if err != nil {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	case dataelem.SS, dataelem.SL, dataelem.SV:
		out := make([]int64, len(parts))
		for i, p := range parts {
			n, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64)
			if err != nil {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	default:
		out := make([]float64, len(parts))
		for i, p := range parts {
			n, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	}
}

// Tags lists the attributes of the data set but Specific Character Set,
// which says how its text is written: what Response copies of an item.
func (d dataSet) Tags() []tag.Tag {
	elems := d.ds.GetAll()
	tags := make([]tag.Tag, 0, len(elems))
	for _, elem := range elems {
		if t, ok := elem.Tag(); ok && t != attrmatch.TagSpecificCharacterSet {
			tags = append(tags, t)
		}
	}
	return tags
}
