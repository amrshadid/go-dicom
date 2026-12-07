package attrmatch

import (
	"strconv"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
)

// Timezone query adjustment (PS3.4 C.2.2.2 and C.2.2.2.1.3): under it the
// Timezone Offset From UTC (0008,0201) of a query says in which zone its
// dates and times are, and they are matched by the instant they name. These
// helpers move a value written in one zone into another.

// ParseOffset reads a timezone offset as Timezone Offset From UTC (0008,0201)
// and the suffix of a DT write it, "&ZZXX": a sign, then hours and minutes. It
// returns the offset in minutes east of UTC. PS3.3 C.12.1.1.8 bounds it to
// -1200 through +1400; ok is false for anything else.
func ParseOffset(value string) (minutes int, ok bool) {
	value = TrimPadding(value)
	if len(value) != 5 || (value[0] != '+' && value[0] != '-') || !allDigits(value[1:]) {
		return 0, false
	}
	hours, _ := strconv.Atoi(value[1:3])
	mins, _ := strconv.Atoi(value[3:5])
	if mins > 59 {
		return 0, false
	}
	minutes = hours*60 + mins
	if value[0] == '-' {
		minutes = -minutes
	}
	if minutes < -12*60 || minutes > 14*60 {
		return 0, false
	}
	return minutes, true
}

// SplitDTOffset separates a DT value from the offset it ends with, if any:
// "19980128103000-0300" is "19980128103000" and -180. ok is false for a value
// with no valid offset, which is then returned whole.
func SplitDTOffset(value string) (base string, minutes int, ok bool) {
	value = TrimPadding(value)
	if n := len(value); n > 5 {
		if minutes, ok := ParseOffset(value[n-5:]); ok {
			return value[:n-5], minutes, true
		}
	}
	return value, 0, false
}

// normalizedLayout is the layout of a value as NormalizeTemporal writes a DT,
// without the fraction, which a shift by whole minutes does not change.
const normalizedLayout = "20060102150405"

// ShiftNormalized adds minutes to a DT as NormalizeTemporal writes it, twenty
// digits. A bound padded to the end of a month or to a leap second (Feb 31,
// second 60) is taken as the last moment that exists, so the shift does not
// spill it into the next day; a year that leaves 0000-9999 is held at its
// end. ok is false for a value not of that form.
func ShiftNormalized(value string, minutes int) (string, bool) {
	if len(value) != 20 || !allDigits(value) {
		return "", false
	}
	if minutes == 0 {
		return value, true
	}
	field := func(from, to int) int {
		n, _ := strconv.Atoi(value[from:to])
		return n
	}
	year, month, day := field(0, 4), field(4, 6), field(6, 8)
	hour, minute, second := field(8, 10), field(10, 12), field(12, 14)
	if month < 1 || month > 12 || day < 1 || hour > 23 || minute > 59 || second > 60 {
		return "", false
	}
	if last := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day(); day > last {
		day = last
	}
	if second == 60 {
		second = 59
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC).
		Add(time.Duration(minutes) * time.Minute)
	switch {
	case t.Year() > 9999:
		return "99991231235959" + value[14:], true
	case t.Year() < 0:
		return "00000101000000" + value[14:], true
	}
	return t.Format(normalizedLayout) + value[14:], true
}

// MatchDateTimeInZone matches a DT query value, a single value or a range,
// against a stored DT by the instants they name: each value with its own
// offset is read in it, a query value without one in queryZone, and a stored
// value without one in storedZone; all are compared in UTC. A single value is
// the period it names, so 1998 matches any moment of that year as a range
// 1998-1998 would. The minus of a range is the first "-" after the date of the
// lower bound, so a lower bound cannot carry a negative offset of its own;
// PS3.4 C.2.2.2.1.3 notes the same of a single value.
func MatchDateTimeInZone(query, stored string, queryZone, storedZone int) bool {
	query = TrimPadding(query)
	lower, upper := query, query
	if i := strings.Index(query, "-"); i >= 0 {
		lower, upper = TrimPadding(query[:i]), TrimPadding(query[i+1:])
	}
	return matchAnyComponent(dataelem.DT, stored, func(component string) bool {
		value, ok := utcDateTime(component, storedZone, false)
		if !ok {
			return false
		}
		if lower != "" {
			bound, ok := utcDateTime(lower, queryZone, false)
			if !ok || value < bound {
				return false
			}
		}
		if upper != "" {
			bound, ok := utcDateTime(upper, queryZone, true)
			if !ok || value > bound {
				return false
			}
		}
		return true
	})
}

// utcDateTime is a DT, read in its own offset or else in zone, as UTC in the
// twenty digits of NormalizeTemporal.
func utcDateTime(value string, zone int, toUpper bool) (string, bool) {
	base, own, ok := SplitDTOffset(value)
	if ok {
		zone = own
	}
	normalized, ok := NormalizeTemporal(dataelem.DT, base, toUpper)
	if !ok {
		return "", false
	}
	return ShiftNormalized(normalized, -zone)
}

// MatchCombinedDateTimeInZone is MatchCombinedDateTime with the stored date
// and time written in storedZone and the query's in queryZone: they are
// compared in UTC, so the date may change across midnight, as C.2.2.2.5.4
// notes it may.
func MatchCombinedDateTimeInZone(dateQuery, timeQuery, storedDate, storedTime string, queryZone, storedZone int) bool {
	_, dateLower, dateUpper := ClassifyValue(dataelem.DA, dateQuery)
	_, timeLower, timeUpper := ClassifyValue(dataelem.TM, timeQuery)

	stored, ok := joinTemporal(TrimPadding(storedDate), TrimPadding(storedTime), false)
	if !ok {
		return false
	}
	if stored, ok = ShiftNormalized(stored, -storedZone); !ok {
		return false
	}
	if dateLower != "" {
		bound, ok := joinTemporal(dateLower, timeLower, false)
		if ok {
			bound, ok = ShiftNormalized(bound, -queryZone)
		}
		if !ok || stored < bound {
			return false
		}
	}
	if dateUpper != "" {
		bound, ok := joinTemporal(dateUpper, timeUpper, true)
		if ok {
			bound, ok = ShiftNormalized(bound, -queryZone)
		}
		if !ok || stored > bound {
			return false
		}
	}
	return true
}
