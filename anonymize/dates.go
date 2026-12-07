package anonymize

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/attrmatch"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/valuerep"
)

// DateShifter gives the number of days the Modified Dates Option moves the
// dates of one data set by. ShiftDays is given the data set as it was read,
// before the Anonymizer changes anything in it; a negative number moves the
// dates earlier. Zero is refused by the Anonymizer: it would keep the real
// dates and record them as modified.
//
// The package has two: [KeyedDateShift], one shift per patient derived from
// a secret key, and [FixedDateShift], one shift for every data set.
type DateShifter interface {
	ShiftDays(ds *dataset.Dataset) (int, error)
}

// maxShiftDays bounds a shift: ten thousand years, past which no date of
// the years 0000 to 9999 that DA and DT can write would survive it.
const maxShiftDays = 3652425

// errZeroShift is returned for a shift of no days.
var errZeroShift = errors.New("anonymize: a date shift of 0 days would keep the real dates")

// fixedDateShift moves every data set by the same days.
type fixedDateShift int

// FixedDateShift returns a [DateShifter] that moves the dates of every data
// set by days. Intervals then hold across patients as well as within one,
// so anyone who learns one real date of one patient learns the shift of
// every one: [KeyedDateShift] is the one to use for data that leaves the
// site. A days of zero, or of more than ten thousand years either way, is
// refused by ShiftDays.
func FixedDateShift(days int) DateShifter {
	return fixedDateShift(days)
}

// ShiftDays returns the fixed number of days.
func (f fixedDateShift) ShiftDays(*dataset.Dataset) (int, error) {
	if f == 0 {
		return 0, errZeroShift
	}
	if f > maxShiftDays || f < -maxShiftDays {
		return 0, fmt.Errorf("anonymize: a date shift of %d days is more than ten thousand years", int(f))
	}
	return int(f), nil
}

// DateShiftOption is an option of [KeyedDateShift].
type DateShiftOption func(*keyedDateShift)

// PreserveWeekday makes [KeyedDateShift] give only multiples of seven days,
// so every date keeps its day of the week: a study that ran on a weekend
// still did. It narrows the shifts one patient can be given by seven.
func PreserveWeekday() DateShiftOption {
	return func(k *keyedDateShift) { k.step = 7 }
}

// keyedDateShift derives a patient's shift from a key.
type keyedDateShift struct {
	key       []byte
	min, max  int
	step      int
	first, n  int  // the first candidate shift and how many there are
	skipsZero bool // whether zero falls among them and is skipped
}

var (
	tagPatientID       = tag.New(0x0010, 0x0020)
	tagIssuerPatientID = tag.New(0x0010, 0x0021)
	tagStudyUID        = tag.New(0x0020, 0x000D)
)

// KeyedDateShift returns a [DateShifter] that gives each patient a shift of
// minDays to maxDays days, never zero, derived from key and the patient: the
// same key gives a patient the same shift in every run and every process,
// so the dates of studies de-identified apart keep their intervals, with
// nothing stored between the runs.
//
// The patient is Issuer of Patient ID (0010,0021) and Patient ID
// (0010,0020), read before anything is changed. The shift is
// minDays + i, where i is the first eight bytes of
// HMAC-SHA256(key, "go-dicom/date\x00" + issuer + "\x00" + patient ID), a
// big-endian integer, modulo the number of shifts the range allows; zero is
// skipped, and with [PreserveWeekday] only multiples of seven are counted.
// A data set without a Patient ID is keyed on its Study Instance UID
// instead (HMAC of "go-dicom/date-study\x00" + the UID), so its intervals
// hold within the study only; one with neither is an error.
//
// Anyone with the key and a patient's ID can work out the patient's shift,
// and from it every real date: keep the key apart from the data, as a UID
// map is kept. The key may be the one given to [NewKeyedUIDs]: the two
// derivations are kept apart by their prefixes.
//
// The key must be at least 16 bytes long, and is copied. minDays must not
// be greater than maxDays, the range must hold a shift other than zero (a
// multiple of seven, with PreserveWeekday), and neither end may be more
// than ten thousand years.
func KeyedDateShift(key []byte, minDays, maxDays int, opts ...DateShiftOption) (DateShifter, error) {
	if len(key) < minUIDKeyLength {
		return nil, fmt.Errorf("anonymize: a date shift key must be at least %d bytes long, not %d", minUIDKeyLength, len(key))
	}
	if minDays > maxDays {
		return nil, fmt.Errorf("anonymize: a date shift of %d to %d days: the first is greater than the second", minDays, maxDays)
	}
	if minDays < -maxShiftDays || maxDays > maxShiftDays {
		return nil, fmt.Errorf("anonymize: a date shift of %d to %d days reaches past ten thousand years", minDays, maxDays)
	}
	k := &keyedDateShift{key: append([]byte(nil), key...), min: minDays, max: maxDays, step: 1}
	for _, opt := range opts {
		opt(k)
	}
	// The candidates are first, first+step, ... up to max, less zero.
	k.first = ceilMultiple(minDays, k.step)
	if k.first <= maxDays {
		k.n = (maxDays-k.first)/k.step + 1
	}
	if k.first <= 0 && maxDays >= 0 {
		k.skipsZero = true
		k.n--
	}
	if k.n <= 0 {
		if k.step == 7 {
			return nil, fmt.Errorf("anonymize: a date shift of %d to %d days holds no multiple of seven other than 0", minDays, maxDays)
		}
		return nil, fmt.Errorf("anonymize: a date shift of %d to %d days holds no shift other than 0", minDays, maxDays)
	}
	return k, nil
}

// ceilMultiple is the least multiple of step that is not less than v.
func ceilMultiple(v, step int) int {
	r := v % step
	switch {
	case r == 0:
		return v
	case r < 0:
		return v - r
	}
	return v - r + step
}

// ShiftDays returns the patient's shift.
func (k *keyedDateShift) ShiftDays(ds *dataset.Dataset) (int, error) {
	if ds == nil {
		return 0, errors.New("anonymize: no data set to take the date shift from")
	}
	mac := hmac.New(sha256.New, k.key)
	if id := strings.TrimSpace(ds.TextOrEmpty(tagPatientID)); id != "" {
		mac.Write([]byte("go-dicom/date\x00"))
		mac.Write([]byte(strings.TrimSpace(ds.TextOrEmpty(tagIssuerPatientID))))
		mac.Write([]byte{0})
		mac.Write([]byte(id))
	} else if study := strings.Trim(ds.TextOrEmpty(tagStudyUID), "\x00 "); study != "" {
		mac.Write([]byte("go-dicom/date-study\x00"))
		mac.Write([]byte(study))
	} else {
		return 0, errors.New("anonymize: the data set has no Patient ID or Study Instance UID to key the date shift on")
	}
	i := int(binary.BigEndian.Uint64(mac.Sum(nil)) % uint64(k.n))
	days := k.first + i*k.step
	if k.skipsZero && days >= 0 {
		days += k.step
	}
	return days, nil
}

// dateShift returns the days the Anonymizer moves the dates of ds by. It is
// an error when Modified Dates is selected without a shifter.
func (a *Anonymizer) dateShift(ds *dataset.Dataset) (int, error) {
	if a.dates == nil {
		return 0, ErrNoDateShifter
	}
	days, err := a.dates.ShiftDays(ds)
	if err != nil {
		return 0, err
	}
	if days == 0 {
		return 0, errZeroShift
	}
	if days > maxShiftDays || days < -maxShiftDays {
		return 0, fmt.Errorf("anonymize: a date shift of %d days is more than ten thousand years", days)
	}
	return days, nil
}

// tagFrameOriginTimestamp is the one binary value of the Modified Dates
// column that is shifted. The other, Certified Timestamp (0400,0310), is
// signed and cannot be.
var tagFrameOriginTimestamp = tag.New(0x0034, 0x0007)

// isDateShift reports whether a decision is the Modified Dates Option's C,
// which the walk carries out by shifting the element (shiftElement).
func isDateShift(d Decision) bool {
	return !d.Custom && d.Action == ActionClean && d.Column == ColumnRetainLongitudinalModifiedDates
}

// shiftElement carries out the Modified Dates Option's C on one element:
// its dates moved by days, or, when they cannot be, the Basic Profile's
// action. An element with no value is left as it is: there is no date in
// it to hide.
func (a *Anonymizer) shiftElement(ds *dataset.Dataset, t tag.Tag, days int) error {
	elem, ok := ds.Get(t)
	if !ok {
		return nil
	}
	basic := ActionRemove
	if row, listed := lookupRow(t); listed {
		basic = basicAction(t, row)
	}
	raw, ok := elem.Bytes()
	if !ok {
		return a.applyAction(ds, t, basic)
	}
	vr := elem.GetVR()
	if vr == dataelem.OB || vr == dataelem.UN || vr == dataelem.OW {
		if len(raw) == 0 {
			return nil
		}
		if t == tagFrameOriginTimestamp && vr == dataelem.OB {
			if shifted, ok := shiftPTPTimestamp(raw, days); ok {
				return ds.SetValue(t, shifted)
			}
		}
		// Certified Timestamp, a binary value read as UN, and a timestamp
		// that is not ten bytes.
		return a.applyAction(ds, t, basic)
	}
	value := strings.TrimRight(string(raw), " \x00")
	if strings.TrimSpace(value) == "" {
		return nil
	}
	shifted, ok := shiftValue(vr, value, days)
	if !ok {
		return a.applyAction(ds, t, basic)
	}
	if shifted == value {
		return nil
	}
	if err := ds.SetValue(t, dataelem.PadToEven(vr, []byte(shifted))); err != nil {
		return fmt.Errorf("shifting the dates of %s: %w", t.String(), err)
	}
	return nil
}

// shiftValue returns value, of the VR vr, with its dates moved by days as
// the Modified Dates Option moves them, and false when value is not a
// valid value of the VR or a date in it would leave the years 0000 to
// 9999. Each value of several, separated by backslashes, is shifted alone;
// an empty one stays empty. A TM, and an SH that is a UTC offset (&ZZXX,
// Timezone Offset From UTC), are returned as they are. Any other VR is
// refused. It is the one place a date is shifted, for attributes and for
// the dates of structured content alike.
func shiftValue(vr dataelem.VR, value string, days int) (string, bool) {
	values := strings.Split(value, `\`)
	for i, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			values[i] = ""
			continue
		}
		var shifted string
		var ok bool
		switch vr {
		case dataelem.DA:
			shifted, ok = shiftDARange(v, days)
		case dataelem.DT:
			shifted, ok = shiftDT(v, days)
		case dataelem.TM:
			shifted, ok = v, validValue("TM", attrmatch.StripTimeSeparators(v))
		case dataelem.SH:
			shifted, ok = v, isUTCOffset(v)
		}
		if !ok {
			return "", false
		}
		values[i] = shifted
	}
	return strings.Join(values, `\`), true
}

// validValue reports whether v is one valid value of the VR, as package
// valuerep checks it: its pattern, and for a DA or DT a day that exists.
func validValue(vr, v string) bool {
	ok, _ := valuerep.ValidateRegex(vr, v)
	return ok
}

// isUTCOffset reports whether v is an offset from UTC, &ZZXX (PS3.3
// C.12.1.1.8), within -1200 to +1400: the offset a DT may end with, so it
// is checked as the offset of a DT.
func isUTCOffset(v string) bool {
	return len(v) == 5 && (v[0] == '+' || v[0] == '-') && validValue("DT", "1970"+v)
}

// shiftDARange shifts a DA, or a range of them (PS3.4 C.2.2.2.5: A-B, -B or
// A-), end by end. A date written YYYY.MM.DD, the form of ACR-NEMA 300 that
// PS3.5 Table 6.2-1 notes and older equipment still writes, is read as the
// date it is and written back as YYYYMMDD.
func shiftDARange(v string, days int) (string, bool) {
	from, to, isRange := strings.Cut(v, "-")
	if !isRange {
		return shiftDate(attrmatch.StripDateSeparators(v), days)
	}
	if from == "" && to == "" {
		return "", false
	}
	var err bool
	for _, end := range []*string{&from, &to} {
		if *end == "" {
			continue
		}
		shifted, ok := shiftDate(attrmatch.StripDateSeparators(*end), days)
		if !ok {
			err = true
		}
		*end = shifted
	}
	if err {
		return "", false
	}
	return from + "-" + to, true
}

// shiftDT shifts the date part of a DT, its first four, six or eight
// characters, and keeps the rest: the time, fraction and offset. The colons
// an ACR-NEMA time carries are dropped.
func shiftDT(v string, days int) (string, bool) {
	v = attrmatch.StripTimeSeparators(v)
	if !validValue("DT", v) {
		return "", false
	}
	n := 0
	for n < len(v) && n < 8 && v[n] >= '0' && v[n] <= '9' {
		n++
	}
	date, ok := shiftDate(v[:n], days)
	if !ok {
		return "", false
	}
	return date + v[n:], true
}

// shiftDate moves a date of a year, a year and month, or a full date
// (YYYY, YYYYMM, YYYYMMDD) by days: from its first day, written back at its
// own precision. It is false for anything else, or a result outside the
// years 0000 to 9999 that the four digits of a year can hold.
func shiftDate(v string, days int) (string, bool) {
	full := v
	switch len(v) {
	case 4:
		full = v + "0101"
	case 6:
		full = v + "01"
	case 8:
	default:
		return "", false
	}
	if !validValue("DA", full) {
		return "", false
	}
	d, err := valuerep.ParseDate(full)
	if err != nil {
		return "", false
	}
	moved := d.Value.AddDate(0, 0, days)
	if moved.Year() < 0 || moved.Year() > 9999 {
		return "", false
	}
	return moved.Format("20060102")[:len(v)], true
}

// shiftPTPTimestamp moves a Frame Origin Timestamp, ten bytes of IEEE
// 1588-2008 time (PS3.3 C.7.6.27.1: six bytes of seconds and four of
// nanoseconds since 1970), by days. PTP writes its fields in network byte
// order, big-endian. It is false for a value of another length, and for a
// result before the epoch or past what six bytes hold.
func shiftPTPTimestamp(raw []byte, days int) ([]byte, bool) {
	if len(raw) != 10 {
		return nil, false
	}
	var buf [8]byte
	copy(buf[2:], raw[:6])
	seconds := int64(binary.BigEndian.Uint64(buf[:]))
	seconds += int64(days) * int64(24*time.Hour/time.Second)
	if seconds < 0 || seconds >= 1<<48 {
		return nil, false
	}
	binary.BigEndian.PutUint64(buf[:], uint64(seconds))
	out := make([]byte, 10)
	copy(out, buf[2:])
	copy(out[6:], raw[6:])
	return out, true
}
