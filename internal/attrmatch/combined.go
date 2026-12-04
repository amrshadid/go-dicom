package attrmatch

import (
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
)

// ValueKind is the rule a query value is matched by (PS3.4 C.2.2.2).
type ValueKind int

const (
	// ValueSingle is single value matching (C.2.2.2.1), and, for a value
	// that is empty, nothing else: universal matching is for the caller to
	// tell by the text.
	ValueSingle ValueKind = iota
	// ValueWildcard is wildcard matching (C.2.2.2.4).
	ValueWildcard
	// ValueRange is range matching (C.2.2.2.5).
	ValueRange
	// ValueUIDList is list of UID matching (C.2.2.2.2), of more than one UID.
	ValueUIDList
)

// ClassifyValue says by which rule a query value of a VR is matched, and for
// a range its two bounds, trimmed and empty where an end is open. It is the
// choice MatchValue makes, so that a reading of a query and the matching of it
// agree.
func ClassifyValue(vr dataelem.VR, query string) (kind ValueKind, lower, upper string) {
	query = TrimPadding(query)
	switch {
	case vr == dataelem.UI:
		if strings.Contains(query, `\`) {
			return ValueUIDList, "", ""
		}
	case rangeVRs[vr] && isRange(query):
		lower, upper, _ = strings.Cut(query, "-")
		return ValueRange, TrimPadding(lower), TrimPadding(upper)
	case wildcardVRs[vr] && hasWildcard(query):
		return ValueWildcard, "", ""
	}
	return ValueSingle, "", ""
}

// rangeForm is which ends of a range are given: 1 for a lower bound, 2 for an
// upper, 3 for both, and 0 for neither or for no range.
func rangeForm(vr dataelem.VR, query string) int {
	kind, lower, upper := ClassifyValue(vr, query)
	if kind != ValueRange {
		return 0
	}
	form := 0
	if lower != "" {
		form |= 1
	}
	if upper != "" {
		form |= 2
	}
	return form
}

// CombinedRanges reports whether a date query value and a time query value are
// ranges of the same form, "a-b", "-a" or "a-", which is when combined datetime
// matching treats them as one range (PS3.4 C.2.2.2.5.4).
func CombinedRanges(dateQuery, timeQuery string) bool {
	date, clock := rangeForm(dataelem.DA, dateQuery), rangeForm(dataelem.TM, timeQuery)
	return date != 0 && date == clock
}

// MatchCombinedDateTime reports whether a stored date and time are within the
// range that a date query and a time query make together, the concatenation of
// each of their ends matched as a value of VR DT. The two queries are of one
// form, as CombinedRanges says. A stored date or time that cannot be placed
// does not match, as in a range of either alone.
func MatchCombinedDateTime(dateQuery, timeQuery, storedDate, storedTime string) bool {
	_, dateLower, dateUpper := ClassifyValue(dataelem.DA, dateQuery)
	_, timeLower, timeUpper := ClassifyValue(dataelem.TM, timeQuery)

	// First stored value of each, a stored date or time of several values being
	// matched by any one in a range alone and by none here.
	stored, ok := joinTemporal(TrimPadding(storedDate), TrimPadding(storedTime), false)
	if !ok {
		return false
	}
	if dateLower != "" {
		bound, ok := joinTemporal(dateLower, timeLower, false)
		if !ok || stored < bound {
			return false
		}
	}
	if dateUpper != "" {
		bound, ok := joinTemporal(dateUpper, timeUpper, true)
		if !ok || stored > bound {
			return false
		}
	}
	return true
}

// joinTemporal is a date and a time as the one fixed-width string they make as
// a DT.
func joinTemporal(date, clock string, toUpper bool) (string, bool) {
	d, ok := NormalizeTemporal(dataelem.DA, date, toUpper)
	if !ok {
		return "", false
	}
	t, ok := NormalizeTemporal(dataelem.TM, clock, toUpper)
	if !ok {
		return "", false
	}
	return d + t, true
}
