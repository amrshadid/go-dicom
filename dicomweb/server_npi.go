package dicomweb

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/dataelem"
	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/filebase"
	"github.com/amrshadid/go-dicom/filereader"
	"github.com/amrshadid/go-dicom/matching"
	"github.com/amrshadid/go-dicom/tag"
	"github.com/amrshadid/go-dicom/uid"
)

// The Non-Patient Instance service (PS3.18 12): instances that belong to no
// patient, searched, retrieved and stored by category, at /{npi-name} and
// /{npi-name}/{uid}.

// NonPatientBackend is a Backend that serves the Non-Patient Instance
// service. A Server whose backend is not one answers the service's
// resources with 404. *dcmstore.Store is one.
type NonPatientBackend interface {
	// QueryNonPatient answers a search of the stored instances of the SOP
	// classes given, as a C-FIND on a non-patient model is answered (PS3.4
	// Annexes U, X, BB, HH, II): an attribute of identifier with a value is
	// to be matched and one without to be returned; there is no
	// Query/Retrieve Level. The result is a data set for each match, in an
	// order that does not change between calls. opts are the matching the
	// search asked for (fuzzymatching, multiplevaluematching).
	QueryNonPatient(ctx context.Context, sopClasses []string, identifier *dataset.Dataset,
		opts matching.Options) ([]*dataset.Dataset, error)
}

// npiCategory is a resource category of PS3.18 Table 12.1.1-1, and the
// storage classes of its instances.
type npiCategory struct {
	name    string
	classes []string
}

// npiCategories are the categories, with their storage classes by their
// registry names.
var npiCategories = func() []npiCategory {
	categories := []struct {
		name    string
		classes []string
	}{
		{"color-palettes", []string{"Color Palette Storage"}},
		{"defined-procedure-protocols", []string{"CT Defined Procedure Protocol Storage",
			"XA Defined Procedure Protocol Storage"}},
		{"hanging-protocols", []string{"Hanging Protocol Storage"}},
		{"implant-templates", []string{"Generic Implant Template Storage", "Implant Assembly Template Storage",
			"Implant Template Group Storage"}},
		{"inventories", []string{"Inventory Storage"}},
		{"protocol-approvals", []string{"Protocol Approval Storage"}},
	}
	out := make([]npiCategory, 0, len(categories))
	for _, c := range categories {
		category := npiCategory{name: c.name}
		for _, name := range c.classes {
			u := uid.GetByName(name)
			if u == nil {
				panic("dicomweb: the UID registry has no " + name)
			}
			category.classes = append(category.classes, u.String())
		}
		out = append(out, category)
	}
	return out
}()

// levelNonPatient is the level of a Non-Patient Instance search, which has
// none.
const levelNonPatient = ""

// nonPatientAttributes are what a Non-Patient Instance search returns of
// each match unless asked for more.
var nonPatientAttributes = []tag.Tag{tag.New(0x0008, 0x0016), tag.New(0x0008, 0x0018)}

// npiTargetOf reads a path as a Non-Patient Instance resource. ok is false
// for a path that is not one; err is set for one whose UID is not a UID.
func npiTargetOf(path string) (category *npiCategory, instance string, ok bool, err *requestError) {
	segments := pathSegments(path)
	if len(segments) == 0 || len(segments) > 2 {
		return nil, "", false, nil
	}
	for i := range npiCategories {
		if npiCategories[i].name == segments[0] {
			category = &npiCategories[i]
		}
	}
	if category == nil {
		return nil, "", false, nil
	}
	if len(segments) == 2 {
		instance = segments[1]
		if !validUID(instance) {
			return category, instance, true, refuse(http.StatusBadRequest, "%q is not a UID", instance)
		}
	}
	return category, instance, true, nil
}

// nonPatient answers a request for a Non-Patient Instance resource.
func (s *Server) nonPatient(w http.ResponseWriter, r *http.Request, category *npiCategory, instance string) {
	backend, served := s.backend.(NonPatientBackend)
	switch {
	case r.Method == http.MethodPost:
		s.store(w, r, storeTarget{category: category, instance: instance})
	case r.Method != http.MethodGet:
		w.Header().Set("Allow", http.MethodGet+", "+http.MethodPost)
		s.fail(w, refuse(http.StatusMethodNotAllowed, "%s is not a method of this resource", r.Method))
	case !served:
		s.fail(w, refuse(http.StatusNotFound, "this server does not serve %s", category.name))
	case instance == "":
		s.searchNonPatient(w, r, backend, category)
	default:
		s.retrieveNonPatient(w, r, backend, category, instance)
	}
}

// searchNonPatient answers the Search transaction (PS3.18 12.6).
func (s *Server) searchNonPatient(w http.ResponseWriter, r *http.Request, backend NonPatientBackend,
	category *npiCategory) {
	contentType, refused := jsonContentType(r)
	if refused != nil {
		s.fail(w, refused)
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, refuse(http.StatusBadRequest, "the query string is not well formed"))
		return
	}
	identifier, page, asked, refused := searchTarget{level: levelNonPatient}.identifier(values)
	if refused != nil {
		s.fail(w, refused)
		return
	}
	if asked.emptyValue {
		// Empty value matching is what package matching does of every
		// query, so it is applied; nothing to warn of.
		asked.emptyValue = false
	}
	matches, err := backend.QueryNonPatient(r.Context(), category.classes, identifier, matching.Options{
		FuzzyNames: asked.fuzzy, MultipleValueMatching: asked.multipleValue,
	})
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		s.fail(w, err)
		return
	}
	if page.offset > len(matches) {
		page.offset = len(matches)
	}
	matches = matches[page.offset:]
	if page.limit > 0 && page.limit < len(matches) {
		matches = matches[:page.limit]
	}
	if len(matches) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	root := serviceRoot(r)
	results := make([]map[string]dataset.DICOMJSONElement, 0, len(matches))
	for _, match := range matches {
		found := searchResult(match)
		if instance := text(found, tag.New(0x0008, 0x0018)); validUID(instance) {
			_ = found.Add(dataelem.NewDataElement(tagRetrieveURL, dataelem.UR, root+"/"+category.name+"/"+instance))
		}
		result, err := found.ToDICOMJSON()
		if err != nil {
			s.fail(w, err)
			return
		}
		results = append(results, result)
	}
	writeJSON(w, s, contentType, http.StatusOK, results)
}

// writeJSON writes v as the JSON body of a response.
func writeJSON(w http.ResponseWriter, s *Server, contentType string, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// retrieveNonPatient answers the Retrieve transaction (PS3.18 12.4): the
// instance as application/dicom, or as DICOM JSON, the default (Table
// 12.1.3-1). An instance the archive holds of another category is not
// found.
func (s *Server) retrieveNonPatient(w http.ResponseWriter, r *http.Request, backend NonPatientBackend,
	category *npiCategory, instance string) {
	media, want, refused := npiMediaOf(r)
	if refused != nil {
		s.fail(w, refused)
		return
	}
	identifier := dataset.NewDataset()
	_ = identifier.Add(dataelem.NewDataElement(tag.New(0x0008, 0x0018), dataelem.UI, instance))
	matches, err := backend.QueryNonPatient(r.Context(), category.classes, identifier, matching.Options{})
	if err != nil {
		s.fail(w, err)
		return
	}
	if len(matches) == 0 {
		s.fail(w, refuse(http.StatusNotFound, "there is no such %s instance", category.name))
		return
	}
	if media == mediaDICOM {
		p, refused, err := s.open(r, instance, want)
		switch {
		case err != nil:
			s.fail(w, err)
			return
		case refused != nil:
			s.fail(w, refused)
			return
		}
		defer p.close()
		w.Header().Set("Content-Type", mediaDICOM+"; transfer-syntax="+p.syntax)
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, p.body)
		return
	}
	file, err := s.backend.Open(r.Context(), instance)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer func() { _ = file.Close() }()
	parsed, err := filereader.ReadDICOMFile(filebase.NewFileReader(file))
	if err != nil {
		s.fail(w, err)
		return
	}
	object, err := parsed.GetDataset().ToDICOMJSON()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, s, media, http.StatusOK, []map[string]dataset.DICOMJSONElement{object})
}

// npiMediaOf is the media type a Non-Patient Instance retrieval is answered
// in: application/dicom, with the transfer syntax asked for, or DICOM JSON,
// or plain JSON when only that is accepted. No Accept is DICOM JSON, the
// service's default.
func npiMediaOf(r *http.Request) (string, wanted, *requestError) {
	accept := strings.Join(r.Header.Values("Accept"), ",")
	if parameter := r.URL.Query().Get("accept"); parameter != "" {
		accept = parameter
	}
	if strings.TrimSpace(accept) == "" {
		return mediaDICOMJSON, wanted{}, nil
	}
	plain := false
	for _, entry := range strings.Split(accept, ",") {
		media, parameters, err := mime.ParseMediaType(entry)
		if err != nil {
			continue
		}
		if q, err := strconv.ParseFloat(parameters["q"], 64); err == nil && q == 0 {
			continue
		}
		switch media {
		case mediaDICOM:
			syntax := parameters["transfer-syntax"]
			if syntax == "" {
				syntax = anyTransferSyntax
			}
			return mediaDICOM, wanted{transferSyntax: syntax, bare: true}, nil
		case mediaDICOMJSON, "application/*", "*/*":
			return mediaDICOMJSON, wanted{}, nil
		case mediaJSON:
			plain = true
		}
	}
	if plain {
		return mediaJSON, wanted{}, nil
	}
	return "", wanted{}, refuse(http.StatusNotAcceptable,
		"a non-patient instance is retrieved as %s or %s; the request accepts %q", mediaDICOM, mediaDICOMJSON, accept)
}
