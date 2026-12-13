package fileset_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/fileset"
)

// FuzzReadDICOMDIR fuzzes the DICOMDIR reader (PS3.3 F.3) on arbitrary bytes.
//
// The record offsets and the next-record links come from the file, so a file
// may point a record at itself or at another in a loop. It may be refused;
// what it must never do is panic or fail to return.
//
//	go test ./fileset/ -run='^$' -fuzz='^FuzzReadDICOMDIR$' -fuzztime=60s
func FuzzReadDICOMDIR(f *testing.F) {
	builder := fileset.NewBuilder(fileset.DICOMDIROptions{})
	for i := 1; i <= 2; i++ {
		_ = builder.Add(syntheticFileID(1, 1, 1, i), syntheticHeader(1, 1, 1, i))
	}
	if data, err := builder.Bytes(); err == nil {
		f.Add(data)
	}
	f.Add([]byte{})
	f.Add(append(make([]byte, 128), []byte("DICM")...))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
		if err != nil {
			return
		}
		dd, err := fileset.ReadDICOMDIR(df)
		if err != nil {
			return
		}
		dd.Walk(func(r *fileset.Record) bool {
			_ = r.Path("/")
			_ = r.HasValidFileID()
			return true
		})
	})
}
