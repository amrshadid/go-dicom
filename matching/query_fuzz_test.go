package matching_test

import (
	"bytes"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/matching"
)

// FuzzCompileQuery fuzzes a query identifier from the network (PS3.4
// C.2.2): bytes read as a data set are compiled into a query, which is
// matched against a stored instance and answered from it.
//
// The identifier is hostile: it may name a tag twice, nest sequences, put a
// wildcard or a range where none is allowed, or hold a value of another VR
// than the one it declares. It may be refused; what it must never do is
// panic or take longer than the bytes it came in.
//
//	go test ./matching/ -run='^$' -fuzz='^FuzzCompileQuery$' -fuzztime=60s
func FuzzCompileQuery(f *testing.F) {
	f.Add([]byte{})
	for _, json := range []string{
		`{"00100010":{"vr":"PN","Value":[{"Alphabetic":"Doe^J*"}]},"00080020":{"vr":"DA","Value":["20200101-20201231"]}}`,
		`{"0020000D":{"vr":"UI","Value":["1.2.3","1.2.4"]},"00080061":{"vr":"CS","Value":["CT","MR"]}}`,
		`{"00081110":{"vr":"SQ","Value":[{"00081150":{"vr":"UI","Value":["1.2.3"]}}]}}`,
	} {
		query := dataset.NewDataset()
		if err := query.FromDICOMJSONString(json); err != nil {
			f.Fatal(err)
		}
		f.Add([]byte(json))
	}
	candidate := dataset.NewDataset()
	if err := candidate.FromDICOMJSONString(`{"00100010":{"vr":"PN","Value":[{"Alphabetic":"Doe^Jane"}]},` +
		`"00080020":{"vr":"DA","Value":["20200615"]},"0020000D":{"vr":"UI","Value":["1.2.4"]},` +
		`"00080061":{"vr":"CS","Value":["MR"]},"00081110":{"vr":"SQ","Value":[{"00081150":{"vr":"UI","Value":["1.2.3"]}}]}}`); err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<18 {
			return
		}
		query := dataset.NewDataset()
		if err := query.FromDICOMJSONString(string(data)); err != nil {
			// Not JSON: read it as a file, the other way an identifier arrives.
			df, err := filereader.ReadDICOMFile(filebase.NewFileReader(bytes.NewReader(data)))
			if err != nil || df == nil {
				return
			}
			query = df.GetDataset()
		}
		id, err := matching.Compile(query, matching.Options{})
		if err == nil && id != nil {
			_ = id.MatchDataset(candidate)
		}
		_, _ = matching.Response(query, candidate, matching.Options{})
		_, _ = matching.QueryLevel(query)
	})
}
