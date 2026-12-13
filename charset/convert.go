package charset

import (
	"context"
	"fmt"
	"strings"

	"github.com/amrshadid/go-dicom/config"
	"github.com/amrshadid/go-dicom/errors"
)

// ConvertEncodings converts DICOM Specific Character Set values to Go encoding names.
// The default repertoire is "ISO-8859-1" alone and "US-ASCII" when other
// values follow it: then it is G0 only, and a character past ASCII is
// written in a later set with that set's escape (PS3.5 6.1.2.5.3).
func ConvertEncodings(values []string) ([]string, error) {
	return ConvertEncodingsWithContext(context.Background(), values)
}

// ConvertEncodingsWithContext converts DICOM Specific Character Set values to Go encoding names with context support.
func ConvertEncodingsWithContext(ctx context.Context, values []string) ([]string, error) {
	encodings, _, err := convertEncodingsWithTerms(ctx, values)
	return encodings, err
}

// convertEncodingsWithTerms is ConvertEncodingsWithContext, also giving for
// each encoding the defined term it stands for: the value itself, its
// corrected spelling, or "" (the default repertoire) for a term this build
// does not know and replaced with the default.
func convertEncodingsWithTerms(ctx context.Context, values []string) ([]string, []string, error) {
	if len(values) == 0 {
		return []string{DefaultEncoding}, []string{""}, nil
	}

	if len(values) == 1 && strings.TrimSpace(values[0]) == "" {
		return []string{DefaultEncoding}, []string{""}, nil
	}

	validationMode := config.ReadingValidationModeFromContext(ctx)
	encodings := make([]string, 0, len(values))
	// used holds the value each encoding came from, so the two stay aligned
	// for validateStandAloneEncodings, which indexes one by the other.
	used := make([]string, 0, len(values))

	for i, val := range values {
		val = strings.TrimSpace(val)
		if val == "" {
			// An empty first value is the default repertoire as G0 (PS3.5
			// 6.1.2.5.3), and the sets after it are code extensions that need
			// their escapes. Skipping it made the next set the base, so Korean
			// under "\ISO 2022 IR 149" was written with no ESC $ ) C (#197).
			if i == 0 {
				encodings = append(encodings, DefaultEncoding)
				used = append(used, val)
			}
			continue
		}

		encoding, err := convertSingleEncoding(ctx, val, validationMode)
		if err != nil {
			return nil, nil, err
		}

		encodings = append(encodings, encoding)
		used = append(used, val)
	}

	if len(encodings) == 0 {
		return []string{DefaultEncoding}, []string{""}, nil
	}

	kept, err := validateStandAloneEncodings(ctx, used, encodings, validationMode)
	if err != nil {
		return nil, nil, err
	}

	terms := make([]string, len(used))
	for i, val := range used {
		terms[i] = definedTerm(val)
	}
	if len(kept) < len(encodings) {
		// The same terms validateStandAloneEncodings dropped.
		if IsStandAloneEncoding(used[0]) {
			terms = terms[:1]
		} else {
			for i := 1; i < len(used); i++ {
				if IsStandAloneEncoding(used[i]) {
					terms = append(terms[:i:i], terms[i+1:]...)
					break
				}
			}
		}
	}

	if len(kept) > 1 && isDefaultTerm(terms[0]) {
		kept = append([]string{codeExtensionASCII}, kept[1:]...)
	}
	return kept, terms, nil
}

// definedTerm is the defined term a Specific Character Set value is read as:
// the value when it is one, its corrected spelling when it is a known
// misspelling, the term for a Go encoding name, and otherwise "" (the default
// repertoire), which is what an unknown value is replaced with.
func definedTerm(value string) string {
	if GetEncodingInfo(value) != nil {
		return value
	}
	if corrected, encoding := attemptMisspellingCorrection(value); encoding != "" {
		return corrected
	}
	if GetEncodingInfoByGoName(value) != nil {
		return GoToDicomEncoding(value)
	}
	return ""
}

// convertSingleEncoding converts a single DICOM encoding value to a Go encoding name.
func convertSingleEncoding(ctx context.Context, dicomName string, validationMode config.ValidationMode) (string, error) {
	if encoding := DicomToGoEncoding(dicomName); encoding != "" {
		return encoding, nil
	}

	correctedName, encoding := attemptMisspellingCorrection(dicomName)
	if encoding != "" {
		msg := fmt.Sprintf("Incorrect value for Specific Character Set - assuming '%s'", correctedName)
		logWarning(ctx, msg)
		return encoding, nil
	}

	if isValidGoEncoding(dicomName) {
		return dicomName, nil
	}

	return handleUnknownEncoding(ctx, dicomName, validationMode)
}

// attemptMisspellingCorrection attempts to correct common DICOM encoding name misspellings.
func attemptMisspellingCorrection(dicomName string) (string, string) {
	if strings.Contains(dicomName, "ISO ") && strings.Contains(dicomName, " IR ") {
		corrected := strings.Replace(dicomName, "ISO ", "ISO_", 1)
		corrected = strings.Replace(corrected, " IR ", "_IR ", 1)
		if encoding := DicomToGoEncoding(corrected); encoding != "" {
			return corrected, encoding
		}
	}

	if strings.Contains(dicomName, "2022") {
		corrected := dicomName
		corrected = strings.ReplaceAll(corrected, "_2022_", " 2022 ")
		corrected = strings.ReplaceAll(corrected, ".2022.", " 2022 ")
		corrected = strings.ReplaceAll(corrected, "_IR_", " IR ")
		corrected = strings.ReplaceAll(corrected, ".IR.", " IR ")
		if encoding := DicomToGoEncoding(corrected); encoding != "" {
			return corrected, encoding
		}
	}

	return "", ""
}

// handleUnknownEncoding handles unknown encoding values based on validation mode.
func handleUnknownEncoding(ctx context.Context, dicomName string, validationMode config.ValidationMode) (string, error) {
	switch validationMode {
	case config.RAISE:
		return "", errors.NewDicomUnicodeDecodeError(
			dicomName,
			nil,
			fmt.Sprintf("Unknown encoding '%s'", dicomName),
		)

	case config.WARN:
		msg := fmt.Sprintf("Unknown encoding (a defined term of %d bytes) - using default encoding instead", len(dicomName))
		logWarning(ctx, msg)
		return DefaultEncoding, nil

	case config.IGNORE:
		return DefaultEncoding, nil

	default:
		return DefaultEncoding, nil
	}
}

// validateStandAloneEncodings validates that stand-alone encodings are not used with code extensions.
func validateStandAloneEncodings(ctx context.Context, origValues []string, encodings []string, validationMode config.ValidationMode) ([]string, error) {
	if len(encodings) <= 1 {
		return encodings, nil
	}

	if IsStandAloneEncoding(origValues[0]) {
		msg := fmt.Sprintf("Stand-alone encoding '%s' cannot be used with code extensions - "+
			"removing the %d terms after it", origValues[0], len(origValues)-1)

		switch validationMode {
		case config.RAISE:
			return nil, errors.NewDicomUnicodeDecodeError(
				origValues[0],
				nil,
				"Stand-alone encoding cannot be used with code extensions",
			)
		case config.WARN:
			logWarning(ctx, msg)
			return encodings[:1], nil
		case config.IGNORE:
			return encodings[:1], nil
		}
	}

	for i := 1; i < len(origValues); i++ {
		if IsStandAloneEncoding(origValues[i]) {
			msg := fmt.Sprintf("Stand-alone encoding '%s' found in code extensions (position %d) - "+
				"removing it", origValues[i], i+1)

			switch validationMode {
			case config.RAISE:
				return nil, errors.NewDicomUnicodeDecodeError(
					origValues[i],
					nil,
					"Stand-alone encoding cannot be used in code extensions",
				)
			case config.WARN:
				logWarning(ctx, msg)
				result := make([]string, 0, len(encodings)-1)
				result = append(result, encodings[:i]...)
				result = append(result, encodings[i+1:]...)
				return result, nil
			case config.IGNORE:
				result := make([]string, 0, len(encodings)-1)
				result = append(result, encodings[:i]...)
				result = append(result, encodings[i+1:]...)
				return result, nil
			}
		}
	}

	return encodings, nil
}

// isValidGoEncoding checks if a string is a valid Go/IANA encoding name.
func isValidGoEncoding(name string) bool {
	if name == "" {
		return false
	}

	info := GetEncodingInfoByGoName(name)
	if info != nil {
		return true
	}

	decoder := getDecoder(name)
	if decoder != nil {
		return true
	}

	encoder := getEncoder(name)
	return encoder != nil
}

// logWarning logs a warning to the logger ctx carries, config.Logger when
// it carries none (config.WithLogger).
//
// A message says what was decided and never repeats the text it was
// decided about: a Specific Character Set value is the file's own text, and
// a file read from an untrusted source puts whatever it likes there.
func logWarning(ctx context.Context, msg string) {
	config.LoggerFromContext(ctx).Warn(msg, "module", "charset")
}

// goEncodingNames returns encodings with every Specific Character Set defined
// term ("ISO_IR 100", "ISO 2022 IR 87", "" for the default repertoire)
// replaced by the name ConvertEncodings gives it. Names that are already Go
// names, and anything not known, are left as they are. The slice is copied
// only when something changes.
//
// EncodeString and DecodeBytes are documented as taking ConvertEncodings'
// output, but a caller handing them the attribute's own values is an easy
// mistake, and it used to fail quietly: the value was written as UTF-8 with
// only a log line.
func goEncodingNames(encodings []string) []string {
	var out []string
	if len(encodings) > 1 && isDefaultTerm(encodings[0]) {
		out = make([]string, len(encodings))
		copy(out, encodings)
		out[0] = codeExtensionASCII
	}
	for i, name := range encodings {
		if out != nil && out[i] == codeExtensionASCII {
			continue
		}
		goName := DicomToGoEncoding(strings.TrimSpace(name))
		if goName == "" || goName == name {
			continue
		}
		if out == nil {
			out = make([]string, len(encodings))
			copy(out, encodings)
		}
		out[i] = goName
	}
	if out == nil {
		return encodings
	}
	return out
}
