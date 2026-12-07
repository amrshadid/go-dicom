package anonymize_test

import (
	"github.com/amrshadid/go-dicom/anonymize"
	"github.com/amrshadid/go-dicom/dataset"
)

// The combinable engine under the oracle: New with the Options the oracle's
// selection names.
func init() {
	engineUnderTest = func(o oracleOptions) (*dataset.Dataset, error) {
		ds, err := sentinelDataset()
		if err != nil {
			return nil, err
		}
		a, err := anonymize.New(o.engineConfig())
		if err != nil {
			return nil, err
		}
		if err := a.Anonymize(ds); err != nil {
			return nil, err
		}
		return ds, nil
	}
}

// engineConfig is the selection as the engine's Config. Modified Dates is
// given a fixed shift, which moves every date the oracle's sentinel holds.
func (o oracleOptions) engineConfig() anonymize.Config {
	cfg := anonymize.Config{Options: o.engineOptions()}
	if o.dates == datesModified {
		cfg.Dates = anonymize.FixedDateShift(-400)
	}
	return cfg
}

// engineOptions is the selection as the engine's Options.
func (o oracleOptions) engineOptions() anonymize.Options {
	dates := anonymize.DatesBasic
	switch o.dates {
	case datesFull:
		dates = anonymize.DatesFull
	case datesModified:
		dates = anonymize.DatesModified
	}
	return anonymize.Options{
		RetainSafePrivate: o.safePrivate, RetainUIDs: o.uids, RetainDeviceIdentity: o.device,
		RetainInstitutionIdentity: o.institution, RetainPatientCharacteristics: o.patientChars,
		Dates:            dates,
		CleanDescriptors: o.cleanDescriptors, CleanStructuredContent: o.cleanStructured, CleanGraphics: o.cleanGraphics,
	}
}
