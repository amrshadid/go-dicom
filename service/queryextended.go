package service

import "github.com/amrshadid/go-dicom/matching"

// SOP Class Extended Negotiation for Query/Retrieve (PS3.4 C.5.1 to C.5.3).
//
// A requestor proposes, for a SOP class, a sub-item of service-class
// application information; an acceptor that answers with one says which of
// the proposed behaviors it agrees to, and one that does not answer agrees to
// none (PS3.7 D.3.3.5). Each behavior is one byte, 0 or 1, and a field the
// sub-item leaves out is 0, so a sub-item shorter than the table is valid.

// QueryExtendedNegotiation is the service-class application information of a
// C-FIND Query/Retrieve SOP class (PS3.4 Tables C.5-1 and C.5-2): proposed
// by a requestor, or what an acceptor agreed to.
type QueryExtendedNegotiation struct {
	// RelationalQueries: keys at any level, without a unique key for each
	// level above the one queried (C.4.1.2.2.1).
	RelationalQueries bool
	// CombinedDateTime: a range on a date and the time beside it is matched
	// as one datetime range (C.2.2.2.5.4).
	CombinedDateTime bool
	// FuzzyNames: fuzzy semantic matching of person names (C.2.2.2.1.1).
	FuzzyNames bool
	// TimezoneAdjustment: Timezone Offset From UTC (0008,0201) in the query
	// adjusts the meaning of its times and datetimes (C.2.2.2.1.3).
	TimezoneAdjustment bool
	// EnhancedConversion: Query/Retrieve View (0008,0053) selects a CLASSIC
	// or ENHANCED view (C.4.1.2.2.2).
	EnhancedConversion bool
	// EmptyValueMatching: "" matches an attribute with no value (C.2.2.2.7).
	EmptyValueMatching bool
	// MultipleValueMatching: a key of several values matches only a candidate
	// holding every one of them (C.2.2.2.8).
	MultipleValueMatching bool
}

// Encode returns the seven bytes of the service-class application
// information.
func (q QueryExtendedNegotiation) Encode() []byte {
	return []byte{flag(q.RelationalQueries), flag(q.CombinedDateTime), flag(q.FuzzyNames),
		flag(q.TimezoneAdjustment), flag(q.EnhancedConversion), flag(q.EmptyValueMatching),
		flag(q.MultipleValueMatching)}
}

// DecodeQueryExtendedNegotiation reads C-FIND service-class application
// information. A field left out is false, and so is any value but 1; bytes
// past the seventh, which a later edition may define, are ignored.
func DecodeQueryExtendedNegotiation(info []byte) QueryExtendedNegotiation {
	return QueryExtendedNegotiation{
		RelationalQueries:     field(info, 0),
		CombinedDateTime:      field(info, 1),
		FuzzyNames:            field(info, 2),
		TimezoneAdjustment:    field(info, 3),
		EnhancedConversion:    field(info, 4),
		EmptyValueMatching:    field(info, 5),
		MultipleValueMatching: field(info, 6),
	}
}

// Agreed is what an acceptor supporting q agrees to when proposed: each
// behavior both ask for.
func (q QueryExtendedNegotiation) Agreed(proposed QueryExtendedNegotiation) QueryExtendedNegotiation {
	return QueryExtendedNegotiation{
		RelationalQueries:     q.RelationalQueries && proposed.RelationalQueries,
		CombinedDateTime:      q.CombinedDateTime && proposed.CombinedDateTime,
		FuzzyNames:            q.FuzzyNames && proposed.FuzzyNames,
		TimezoneAdjustment:    q.TimezoneAdjustment && proposed.TimezoneAdjustment,
		EnhancedConversion:    q.EnhancedConversion && proposed.EnhancedConversion,
		EmptyValueMatching:    q.EmptyValueMatching && proposed.EmptyValueMatching,
		MultipleValueMatching: q.MultipleValueMatching && proposed.MultipleValueMatching,
	}
}

// MatchingOptions returns the matching.Options for a query on an association
// where q was agreed: CombinedDateTime, FuzzyNames, TimezoneAdjustment and
// MultipleValueMatching set as agreed. Empty value matching is applied by
// matching to every query, and relational queries and the enhanced view are
// the SCP's to act on, not matching's. Any other field is the zero value,
// for the caller to set.
func (q QueryExtendedNegotiation) MatchingOptions() matching.Options {
	return matching.Options{
		CombinedDateTime:      q.CombinedDateTime,
		FuzzyNames:            q.FuzzyNames,
		TimezoneAdjustment:    q.TimezoneAdjustment,
		MultipleValueMatching: q.MultipleValueMatching,
	}
}

// RetrieveExtendedNegotiation is the service-class application information
// of a C-MOVE or C-GET Query/Retrieve SOP class (PS3.4 Tables C.5-3 and
// C.5-4).
type RetrieveExtendedNegotiation struct {
	// RelationalRetrieval: a retrieval naming instances without a unique
	// key for each level above the one retrieved (C.4.2.2.2.1).
	RelationalRetrieval bool
	// EnhancedConversion: Query/Retrieve View (0008,0053) selects a CLASSIC
	// or ENHANCED view of what is retrieved.
	EnhancedConversion bool
}

// Encode returns the two bytes of the service-class application information.
func (r RetrieveExtendedNegotiation) Encode() []byte {
	return []byte{flag(r.RelationalRetrieval), flag(r.EnhancedConversion)}
}

// DecodeRetrieveExtendedNegotiation reads C-MOVE or C-GET service-class
// application information, as DecodeQueryExtendedNegotiation does.
func DecodeRetrieveExtendedNegotiation(info []byte) RetrieveExtendedNegotiation {
	return RetrieveExtendedNegotiation{RelationalRetrieval: field(info, 0), EnhancedConversion: field(info, 1)}
}

// Agreed is what an acceptor supporting r agrees to when proposed.
func (r RetrieveExtendedNegotiation) Agreed(proposed RetrieveExtendedNegotiation) RetrieveExtendedNegotiation {
	return RetrieveExtendedNegotiation{
		RelationalRetrieval: r.RelationalRetrieval && proposed.RelationalRetrieval,
		EnhancedConversion:  r.EnhancedConversion && proposed.EnhancedConversion,
	}
}

// queryRetrieveFindClasses and queryRetrieveRetrieveClasses are the SOP
// classes Tables C.5-1 to C.5-4 apply to.
var (
	queryRetrieveFindClasses = map[string]bool{
		PatientRootQueryRetrieveFind: true, StudyRootQueryRetrieveFind: true, PatientStudyOnlyQueryRetrieveFind: true,
	}
	queryRetrieveRetrieveClasses = map[string]bool{
		PatientRootQueryRetrieveMove: true, StudyRootQueryRetrieveMove: true, PatientStudyOnlyQueryRetrieveMove: true,
		PatientRootQueryRetrieveGet: true, StudyRootQueryRetrieveGet: true, PatientStudyOnlyQueryRetrieveGet: true,
	}
)

// AnswerQueryRetrieveNegotiation returns an SCPConfig.AnswerSOPClassExtended
// that answers the Query/Retrieve SOP classes: a C-FIND class with what find
// supports of what was proposed, a C-MOVE or C-GET class with what retrieve
// supports. Any other class is not answered.
//
// The answer is as long as the proposal, and no longer than the fields it
// knows: an acceptor offered a single byte returns a single byte (PS3.4
// C.5.1.1), since a requestor of the first editions expects no more, and the
// fields a shorter answer leaves out are 0.
func AnswerQueryRetrieveNegotiation(find QueryExtendedNegotiation,
	retrieve RetrieveExtendedNegotiation) func(sopClassUID string, proposed []byte) ([]byte, bool) {
	return func(sopClassUID string, proposed []byte) ([]byte, bool) {
		switch {
		case queryRetrieveFindClasses[sopClassUID]:
			return asLongAs(find.Agreed(DecodeQueryExtendedNegotiation(proposed)).Encode(), proposed), true
		case queryRetrieveRetrieveClasses[sopClassUID]:
			return asLongAs(retrieve.Agreed(DecodeRetrieveExtendedNegotiation(proposed)).Encode(), proposed), true
		}
		return nil, false
	}
}

// asLongAs cuts an answer to the length of the proposal, keeping at least
// one byte.
func asLongAs(answer, proposed []byte) []byte {
	if n := max(len(proposed), 1); n < len(answer) {
		return answer[:n]
	}
	return answer
}

func flag(b bool) byte {
	if b {
		return 1
	}
	return 0
}

func field(info []byte, i int) bool { return i < len(info) && info[i] == 1 }
