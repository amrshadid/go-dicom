package dicomweb

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/amrshadid/go-dicom/tag"
)

// The Retrieve Capabilities transaction (PS3.18 8.9): OPTIONS on the base
// URI, or on any resource under it, answers with the resources this server
// serves as a WADL document (PS3.18 Annex H; W3C Member Submission 2009),
// as application/vnd.sun.wadl+xml or, in the JSON form of Annex G, as
// application/json (8.9.4), and an Allow header.
//
// The document is made from routes, the table this file keeps of every
// resource the server answers and the methods it answers on each; the
// server's Allow headers come from the same table, and a test sends every
// method of every resource in it to the server, so what is advertised and
// what is served cannot drift apart.

// The media types of a Capabilities Description (PS3.18 8.9.4).
const (
	mediaWADL = "application/vnd.sun.wadl+xml"
	// wadlNamespace is the namespace of WADL 2009.
	wadlNamespace = "http://wadl.dev.java.net/2009/02"
)

// route is one resource of the table: a path segment, a literal or a
// {template} that stands for any one segment (or, when rest is set, for
// every segment left), the methods it answers, and the resources under it.
type route struct {
	segment  string
	rest     bool
	doc      string
	methods  []routeMethod
	children []*route
}

// routeMethod is one method of a resource, as its WADL method element
// describes it.
type routeMethod struct {
	name, id, doc string
	params        []routeParam
	// request is the media types of a request body.
	request []string
	// ok is the success statuses and their media types; failed the failure
	// statuses.
	ok     string
	media  []string
	failed string
}

// routeParam is a query or header parameter of a method.
type routeParam struct {
	name, style, kind string
	repeating         bool
	options           []string
	doc               string
}

// The parameters and media types methods share.
var (
	acceptParam   = routeParam{name: "accept", style: "query", doc: "the Accept header's value, for a client that cannot set it (PS3.18 8.3.3.1)"}
	charsetParam  = routeParam{name: "charset", style: "query", doc: "the Accept-Charset header's value (PS3.18 8.3.3.2)"}
	metadataTypes = []string{mediaDICOMJSON, `multipart/related; type="` + mediaDICOMXML + `"`}
	storeRequest  = []string{`multipart/related; type="` + mediaDICOM + `"`, `multipart/related; type="` + mediaDICOMJSON + `"`,
		`multipart/related; type="` + mediaDICOMXML + `"`}
	renderParams = []routeParam{acceptParam, charsetParam,
		{name: "quality", style: "query", kind: "xs:int", doc: "JPEG quality, 1 to 100"},
		{name: "window", style: "query", doc: "center,width,function (linear, linear-exact or sigmoid)"},
		{name: "viewport", style: "query", doc: "vw,vh[,sx,sy,sw,sh]"},
		{name: "annotation", style: "query", options: []string{"patient", "technique"}, doc: "burned in: patient name, ID, birth date and sex; technique: modality, study date, series and instance, frame, window, slice and exposure"},
		{name: "iccprofile", style: "query", options: []string{"no", "yes", "srgb", "adobergb", "rommrgb", "displayp3"}},
	}
	renderMedia    = []string{mediaJPEG, mediaPNG, `multipart/related; type="` + mediaJPEG + `"`, `multipart/related; type="` + mediaPNG + `"`}
	thumbnailMedia = []string{mediaJPEG, mediaPNG}
	// renderSetMedia is what a study or series is rendered in: its pictures
	// in a multipart body, with a part of a document, a video or text in
	// its own type among them when the request accepts it.
	renderSetMedia = renderMedia[2:]
	// frameTypes is every type a frame is sent in: uncompressed, or one of
	// frameMedia's.
	frameTypes = func() []string {
		types := []string{mediaOctetStream}
		for _, media := range frameMedia {
			if !slices.Contains(types, media) {
				types = append(types, media)
			}
		}
		slices.Sort(types[1:])
		out := make([]string, len(types))
		for i, media := range types {
			out[i] = `multipart/related; type="` + media + `"`
		}
		return out
	}()
	bulkMedia     = []string{`multipart/related; type="` + mediaOctetStream + `"`}
	instanceMedia = []string{`multipart/related; type="` + mediaDICOM + `"`}
)

// searchParams are the parameters of a search: those that are not
// attributes (PS3.18 8.3.4), and each attribute the search returns by
// default, by keyword and by tag, as PS3.18 B.26 lists them; any other
// attribute may be matched too.
func searchParams(target searchTarget) []routeParam {
	params := []routeParam{acceptParam, charsetParam,
		{name: parameterLimit, style: "query", kind: "xs:int", doc: "maximum number of results"},
		{name: parameterOffset, style: "query", kind: "xs:int", doc: "results skipped"},
		{name: parameterIncludeField, style: "query", repeating: true, options: []string{"all"}, doc: "attributes to return beyond the defaults"},
		{name: parameterFuzzyMatching, style: "query", kind: "xs:boolean", options: []string{"true", "false"}},
		{name: parameterEmptyValue, style: "query", kind: "xs:boolean", options: []string{"true", "false"}},
		{name: parameterMultipleValue, style: "query", kind: "xs:boolean", options: []string{"true", "false"}},
	}
	for _, at := range target.returned() {
		info := tag.GlobalDictionary().Get(at)
		if info == nil || info.VR == "SQ" {
			continue
		}
		repeating := at == tagStudyInstanceUID || at == tagSeriesInstanceUID || at == tag.New(0x0008, 0x0018)
		params = append(params, routeParam{name: info.Keyword, style: "query", repeating: repeating},
			routeParam{name: at.Hex(), style: "query", repeating: repeating})
	}
	return params
}

func searchMethod(id string, target searchTarget) routeMethod {
	return routeMethod{name: http.MethodGet, id: id, params: searchParams(target), ok: "200", media: metadataTypes,
		failed: "400 404 406"}
}

func getMethod(id string, params []routeParam, media []string) routeMethod {
	return routeMethod{name: http.MethodGet, id: id, params: params, ok: "200", media: media, failed: "400 404 406"}
}

func storeMethod(id string) routeMethod {
	return routeMethod{name: http.MethodPost, id: id, request: storeRequest, ok: "200 202 409",
		media: []string{mediaDICOMJSON, mediaDICOMXML}, failed: "400 413 415"}
}

// routes is the table of the resources the server answers (PS3.18 Table
// H-1, as far as this server goes): the studies resource tree, the search
// resources, the Non-Patient Instance categories when the backend serves
// them, and on the base URI the URI service.
func (s *Server) routes() *route {
	instanceRetrieve := getMethod("RetrieveInstance", []routeParam{acceptParam}, append(slices.Clone(instanceMedia), mediaDICOM))
	retrieve := func(id string) routeMethod {
		m := getMethod(id, []routeParam{acceptParam}, instanceMedia)
		m.ok = "200 206"
		return m
	}
	metadata := func(id string) *route {
		return &route{segment: "metadata", methods: []routeMethod{getMethod(id, []routeParam{acceptParam, charsetParam}, metadataTypes)}}
	}
	thumbnail := func(id string) *route {
		return &route{segment: "thumbnail", methods: []routeMethod{getMethod(id, []routeParam{acceptParam,
			{name: "viewport", style: "query", doc: "vw,vh"}}, thumbnailMedia)}}
	}
	bulkdata := func(id string) *route {
		return &route{segment: "bulkdata", methods: []routeMethod{getMethod(id, []routeParam{acceptParam}, bulkMedia)}}
	}
	instance := &route{segment: "{SOPInstance}", methods: []routeMethod{instanceRetrieve}, children: []*route{
		metadata("RetrieveInstanceMetadata"),
		{segment: "rendered", methods: []routeMethod{getMethod("RetrieveRenderedInstance", renderParams, renderMedia)}},
		thumbnail("RetrieveInstanceThumbnail"),
		{segment: "bulkdata", methods: []routeMethod{getMethod("RetrieveInstanceBulkData", []routeParam{acceptParam}, bulkMedia)},
			children: []*route{{segment: "{BulkDataReference}", rest: true,
				methods: []routeMethod{getMethod("RetrieveBulkData", []routeParam{acceptParam}, []string{mediaOctetStream, bulkMedia[0]})}}}},
		{segment: "frames", children: []*route{{segment: "{frames}",
			methods: []routeMethod{getMethod("RetrieveFrames", []routeParam{acceptParam}, frameTypes)},
			children: []*route{
				{segment: "rendered", methods: []routeMethod{getMethod("RetrieveRenderedFrames", renderParams, renderMedia)}},
				thumbnail("RetrieveFrameThumbnail"),
			}}}},
	}}
	series := &route{segment: "{SeriesInstance}", methods: []routeMethod{retrieve("RetrieveSeries")}, children: []*route{
		metadata("RetrieveSeriesMetadata"),
		{segment: "rendered", methods: []routeMethod{getMethod("RetrieveRenderedSeries", renderParams, renderSetMedia)}},
		thumbnail("RetrieveSeriesThumbnail"),
		bulkdata("RetrieveSeriesBulkData"),
		{segment: "instances", methods: []routeMethod{searchMethod("SearchForStudySeriesInstances",
			searchTarget{level: levelInstance, study: "x", series: "x"})}, children: []*route{instance}},
	}}
	study := &route{segment: "{StudyInstance}", methods: []routeMethod{retrieve("RetrieveStudy"), storeMethod("StoreStudyInstances")},
		children: []*route{
			metadata("RetrieveStudyMetadata"),
			{segment: "rendered", methods: []routeMethod{getMethod("RetrieveRenderedStudy", renderParams, renderSetMedia)}},
			thumbnail("RetrieveStudyThumbnail"),
			bulkdata("RetrieveStudyBulkData"),
			{segment: "series", methods: []routeMethod{searchMethod("SearchForStudySeries", searchTarget{level: levelSeries, study: "x"})},
				children: []*route{series}},
			{segment: "instances", methods: []routeMethod{searchMethod("SearchForStudyInstances",
				searchTarget{level: levelInstance, study: "x"})}},
		}}
	root := &route{segment: "", doc: "the base URI; the URI service, WADO-URI (PS3.18 9), is answered on it",
		methods: []routeMethod{{name: http.MethodGet, id: "RetrieveWADOURI", doc: "WADO-URI (PS3.18 9)",
			params: []routeParam{
				{name: "requestType", style: "query", options: []string{"WADO"}},
				{name: "studyUID", style: "query"}, {name: "seriesUID", style: "query"}, {name: "objectUID", style: "query"},
				{name: "contentType", style: "query"}, {name: "charset", style: "query"},
				{name: "anonymize", style: "query", options: []string{"yes"}},
				{name: "annotation", style: "query", options: []string{"patient", "technique"}, doc: "burned in"},
				{name: "transferSyntax", style: "query"},
				{name: "frameNumber", style: "query", kind: "xs:int"}, {name: "rows", style: "query", kind: "xs:int"},
				{name: "columns", style: "query", kind: "xs:int"}, {name: "region", style: "query"},
				{name: "windowCenter", style: "query", kind: "xs:decimal"}, {name: "windowWidth", style: "query", kind: "xs:decimal"},
				{name: "imageQuality", style: "query", kind: "xs:int"},
				{name: "presentationSeriesUID", style: "query"}, {name: "presentationUID", style: "query"},
			},
			ok: "200", media: []string{mediaDICOM, mediaJPEG, mediaPNG, mediaGIF, mediaTextHTML, mediaTextPlain}, failed: "400 404 406"}},
		children: []*route{
			{segment: "studies", methods: []routeMethod{searchMethod("SearchForStudies", searchTarget{level: levelStudy}),
				storeMethod("StoreInstances")}, children: []*route{study}},
			{segment: "series", methods: []routeMethod{searchMethod("SearchForSeries", searchTarget{level: levelSeries})}},
			{segment: "instances", methods: []routeMethod{searchMethod("SearchForInstances", searchTarget{level: levelInstance})}},
		}}
	if s.backend == nil {
		// The workflow services alone: their resources and no others.
		root.methods, root.children, root.doc = nil, nil, "the base URI"
	}
	_, served := s.backend.(NonPatientBackend)
	for _, category := range npiCategories {
		if s.backend == nil {
			break
		}
		methods := []routeMethod{storeMethod("Store")}
		instanceMethods := []routeMethod{storeMethod("Store")}
		if served {
			methods = append([]routeMethod{searchMethod("Search", searchTarget{level: levelNonPatient})}, methods...)
			instanceMethods = append([]routeMethod{getMethod("Retrieve", []routeParam{acceptParam},
				[]string{mediaDICOMJSON, mediaDICOMXML, mediaDICOM})}, instanceMethods...)
		}
		root.children = append(root.children, &route{segment: category.name, doc: "Non-Patient Instance (PS3.18 12)",
			methods: methods, children: []*route{{segment: "{uid}", methods: instanceMethods}}})
	}
	if s.worklist != nil {
		root.children = append(root.children, worklistRoutes()...)
	}
	root.children = append(root.children, s.procedureRoutes()...)
	return root
}

// procedureRoutes are the resources of the Storage Commitment (PS3.18
// Table 13.1.1-1), Modality Scheduled (14.1.1-1) and Performed (15.1.1-1)
// Procedure Step Services the server answers.
func (s *Server) procedureRoutes() []*route {
	dataSetRequest := []string{mediaDICOMJSON, mediaDICOMXML,
		`multipart/related; type="` + mediaDICOMJSON + `"`, `multipart/related; type="` + mediaDICOMXML + `"`}
	var routes []*route
	if s.commitments != nil {
		routes = append(routes, &route{segment: commitmentSegment, doc: "the Storage Commitment Service (PS3.18 13)",
			children: []*route{{segment: "{TransactionUID}", methods: []routeMethod{
				{name: http.MethodPost, id: "Commit", request: dataSetRequest, ok: "200 202", media: dataSetRequest,
					failed: "400 406 409 413 415 503"},
				{name: http.MethodGet, id: "CheckCommitResult", ok: "200 202", media: dataSetRequest, failed: "404 406 410 503"},
			}}}})
	}
	if s.msps != nil {
		target := searchTarget{level: levelScheduledStep}
		routes = append(routes, &route{segment: mspsSegment, doc: "the Modality Scheduled Procedure Step Service (PS3.18 14)",
			methods: []routeMethod{{name: http.MethodGet, id: "SearchForScheduledProcedureSteps", params: searchParams(target),
				ok: "200", media: metadataTypes, failed: "400 406 413 503"}}})
	}
	if s.mpps != nil {
		routes = append(routes, &route{segment: mppsSegment, doc: "the Modality Performed Procedure Step Service (PS3.18 15)",
			children: []*route{{segment: "{mppsUID}", methods: []routeMethod{
				{name: http.MethodPost, id: "CreateOrUpdatePerformedProcedureStep", doc: "Create (15.4); Update (15.5) with ?update",
					params:  []routeParam{{name: "update", style: "query", doc: "an Update of the step (PS3.18 15.5.1.2)"}},
					request: dataSetRequest, ok: "200 201", failed: "400 404 409 413 415 503"},
				getMethod("RetrievePerformedProcedureStep", []routeParam{acceptParam, charsetParam,
					{name: parameterIncludeField, style: "query", repeating: true, options: []string{"all"}, doc: "attributes to return"}},
					metadataTypes),
			}}}})
	}
	return routes
}

// worklistRoutes are the resources of the Worklist Service (PS3.18 Table
// 11.1.1-1) and its notification connection (Table 8.10.4-1a).
func worklistRoutes() []*route {
	requester := routeParam{name: "requester", style: "query", doc: "the AE title of the requesting user agent (PS3.18 11.7.1.2)"}
	workitemRequest := []string{mediaDICOMJSON, `multipart/related; type="` + mediaDICOMXML + `"`}
	post := func(id, ok, failed string, params ...routeParam) routeMethod {
		return routeMethod{name: http.MethodPost, id: id, params: params, request: workitemRequest, ok: ok, failed: failed}
	}
	searchParams := []routeParam{acceptParam, charsetParam,
		{name: parameterLimit, style: "query", kind: "xs:int", doc: "maximum number of results"},
		{name: parameterOffset, style: "query", kind: "xs:int", doc: "results skipped"},
		{name: parameterIncludeField, style: "query", repeating: true, doc: "attributes to return"},
		{name: parameterFuzzyMatching, style: "query", kind: "xs:boolean", options: []string{"true", "false"},
			doc: "answered with literal matching and Warning 299"},
	}
	subscriber := &route{segment: "{subscriber}", doc: "a Subscription (PS3.18 11.10)", methods: []routeMethod{
		{name: http.MethodPost, id: "Subscribe", params: []routeParam{
			{name: "deletionlock", style: "query", kind: "xs:boolean", options: []string{"true", "false"}},
			{name: "filter", style: "query", doc: "attribute=value matching keys, comma-separated; the Filtered Worklist only"}},
			ok: "201", failed: "400 403 404"},
		{name: http.MethodDelete, id: "Unsubscribe", ok: "200", failed: "400 404"},
	}, children: []*route{{segment: "suspend", doc: "the Worklist and Filtered Worklist only (PS3.18 11.12)",
		methods: []routeMethod{{name: http.MethodPost, id: "SuspendGlobalSubscription", ok: "200", failed: "400 404"}}}}}
	workitem := &route{segment: "{workitem}", doc: "a Workitem (PS3.18 11.5, 11.6)", methods: []routeMethod{
		getMethod("RetrieveWorkitem", []routeParam{acceptParam, charsetParam}, metadataTypes),
		post("UpdateWorkitem", "200", "400 404 409 410 413 415"),
	}, children: []*route{
		{segment: "state", methods: []routeMethod{{name: http.MethodPut, id: "ChangeWorkitemState", params: []routeParam{requester},
			request: workitemRequest, ok: "200", failed: "400 404 409 410 413 415"}}},
		{segment: "cancelrequest", methods: []routeMethod{post("RequestCancellation", "202", "400 404 409 413 415", requester)}},
		{segment: "subscribers", children: []*route{subscriber}},
	}}
	return []*route{
		{segment: "workitems", doc: "the Worklist Service, UPS-RS (PS3.18 11)", methods: []routeMethod{
			{name: http.MethodGet, id: "SearchForWorkitems", params: searchParams, ok: "200", media: metadataTypes, failed: "400 406 413"},
			post("CreateWorkitem", "201", "400 409 413 415"),
		}, children: []*route{workitem}},
		{segment: "subscribers", children: []*route{{segment: "{requester}",
			doc:     "Open Notification Connection: a WebSocket of DICOM JSON event reports (PS3.18 8.10.4)",
			methods: []routeMethod{{name: http.MethodGet, id: "OpenNotificationConnection", ok: "101", failed: "400 403"}}}}},
	}
}

// find is the resource a path names, and the path's segments as they were
// matched, or nil for one the table does not hold.
func (r *route) find(segments []string) *route {
	node := r
	for _, segment := range segments {
		var next *route
		for _, child := range node.children {
			if child.segment == segment {
				next = child
				break
			}
		}
		if next == nil {
			for _, child := range node.children {
				if strings.HasPrefix(child.segment, "{") {
					next = child
					break
				}
			}
		}
		if next == nil {
			return nil
		}
		if next.rest {
			return next
		}
		node = next
	}
	return node
}

// allow is a resource's methods for an Allow header, OPTIONS last.
func (r *route) allow() string {
	var names []string
	for _, m := range r.methods {
		if !slices.Contains(names, m.name) {
			names = append(names, m.name)
		}
	}
	return strings.Join(append(names, http.MethodOptions), ", ")
}

// allowOf is the Allow header of the resource at path, from the table, and
// "GET, OPTIONS" for one it does not hold.
func (s *Server) allowOf(path string) string {
	if node := s.routes().find(pathSegments(path)); node != nil {
		return node.allow()
	}
	return http.MethodGet + ", " + http.MethodOptions
}

// The WADL document, as encoding/xml writes it and as Annex G's JSON
// encodes it: an attribute is "@name", a unique child element an object,
// one that may repeat an array, and doc an array of objects with "value".
type (
	wadlApplication struct {
		XMLName   xml.Name      `xml:"application" json:"-"`
		Namespace string        `xml:"xmlns,attr" json:"-"`
		XS        string        `xml:"xmlns:xs,attr" json:"-"`
		Resources wadlResources `xml:"resources" json:"resources"`
	}
	wadlResources struct {
		Base     string         `xml:"base,attr" json:"@base"`
		Resource []wadlResource `xml:"resource" json:"resource"`
	}
	wadlResource struct {
		Path     string         `xml:"path,attr" json:"@path"`
		Doc      []wadlDoc      `xml:"doc,omitempty" json:"doc,omitempty"`
		Method   []wadlMethod   `xml:"method,omitempty" json:"method,omitempty"`
		Resource []wadlResource `xml:"resource,omitempty" json:"resource,omitempty"`
	}
	wadlMethod struct {
		ID       string         `xml:"id,attr" json:"@id"`
		Name     string         `xml:"name,attr" json:"@name"`
		Doc      []wadlDoc      `xml:"doc,omitempty" json:"doc,omitempty"`
		Request  *wadlRequest   `xml:"request,omitempty" json:"request,omitempty"`
		Response []wadlResponse `xml:"response" json:"response"`
	}
	wadlRequest struct {
		Param          []wadlParam          `xml:"param,omitempty" json:"param,omitempty"`
		Representation []wadlRepresentation `xml:"representation,omitempty" json:"representation,omitempty"`
	}
	wadlParam struct {
		Name      string       `xml:"name,attr" json:"@name"`
		Style     string       `xml:"style,attr" json:"@style"`
		Type      string       `xml:"type,attr,omitempty" json:"@type,omitempty"`
		Repeating string       `xml:"repeating,attr,omitempty" json:"@repeating,omitempty"`
		Doc       []wadlDoc    `xml:"doc,omitempty" json:"doc,omitempty"`
		Option    []wadlOption `xml:"option,omitempty" json:"option,omitempty"`
	}
	wadlOption struct {
		Value string `xml:"value,attr" json:"@value"`
	}
	wadlResponse struct {
		Status         string               `xml:"status,attr" json:"@status"`
		Representation []wadlRepresentation `xml:"representation,omitempty" json:"representation,omitempty"`
	}
	wadlRepresentation struct {
		MediaType string `xml:"mediaType,attr" json:"@mediaType"`
	}
	wadlDoc struct {
		Value string `xml:",chardata" json:"value"`
	}
)

func docOf(text string) []wadlDoc {
	if text == "" {
		return nil
	}
	return []wadlDoc{{Value: text}}
}

// wadl is the resource as a WADL resource element, its path the one given.
func (r *route) wadl(path string) wadlResource {
	out := wadlResource{Path: path, Doc: docOf(r.doc)}
	for _, m := range r.methods {
		method := wadlMethod{ID: m.id, Name: m.name, Doc: docOf(m.doc)}
		if len(m.params) > 0 || len(m.request) > 0 {
			method.Request = &wadlRequest{}
			for _, p := range m.params {
				param := wadlParam{Name: p.name, Style: p.style, Type: p.kind, Doc: docOf(p.doc)}
				if p.repeating {
					param.Repeating = "true"
				}
				for _, option := range p.options {
					param.Option = append(param.Option, wadlOption{Value: option})
				}
				method.Request.Param = append(method.Request.Param, param)
			}
			for _, media := range m.request {
				method.Request.Representation = append(method.Request.Representation, wadlRepresentation{MediaType: media})
			}
		}
		success := wadlResponse{Status: m.ok}
		for _, media := range m.media {
			success.Representation = append(success.Representation, wadlRepresentation{MediaType: media})
		}
		method.Response = append(method.Response, success, wadlResponse{Status: m.failed})
		out.Method = append(out.Method, method)
	}
	for _, child := range r.children {
		out.Resource = append(out.Resource, child.wadl(child.segment))
	}
	return out
}

// capabilities answers OPTIONS on a resource (PS3.18 8.9): 200 with Allow
// and a Capabilities Description of the resource and every resource under
// it (Annex H), in the media type the request accepts, WADL by default; 404
// for a path the server does not serve; 304 for a request whose
// If-None-Match names the description it would get.
func (s *Server) capabilities(w http.ResponseWriter, r *http.Request) {
	segments := pathSegments(r.URL.Path)
	node := s.routes().find(segments)
	if node == nil {
		s.fail(w, r, refuse(http.StatusNotFound, "there is no such resource"))
		return
	}
	media := ""
	entries := acceptList(r)
	if len(entries) == 0 {
		media = mediaWADL
	}
	for _, entry := range entries {
		if media != "" {
			break
		}
		switch entry.media {
		case mediaWADL, "*/*", "application/*":
			media = mediaWADL
		case mediaJSON:
			media = mediaJSON
		}
	}
	w.Header().Set("Allow", node.allow())
	if media == "" {
		s.fail(w, r, refuse(http.StatusNotAcceptable, "a Capabilities Description is %s or %s (PS3.18 8.9.4); the request accepts %q",
			mediaWADL, mediaJSON, acceptText(r)))
		return
	}
	resource := node.wadl(strings.Join(segments, "/"))
	if len(segments) == 0 {
		resource.Path = "/"
	}
	document := wadlApplication{Namespace: wadlNamespace, XS: "http://www.w3.org/2001/XMLSchema",
		Resources: wadlResources{Base: serviceRoot(r) + "/", Resource: []wadlResource{resource}}}
	var body []byte
	var err error
	if media == mediaJSON {
		body, err = json.Marshal(map[string]wadlApplication{"application": document})
	} else {
		var out bytes.Buffer
		out.WriteString(xml.Header)
		encoder := xml.NewEncoder(&out)
		encoder.Indent("", " ")
		if err = encoder.Encode(document); err == nil {
			out.WriteString("\n")
			body = out.Bytes()
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Vary", "Accept")
	for _, given := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if strings.TrimSpace(given) == etag || strings.TrimSpace(given) == "*" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", media)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
