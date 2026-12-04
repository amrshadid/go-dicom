package network

import (
	"context"
	"testing"
)

// TestSubOperationCountsDoNotWrap: the counts of a response are unsigned shorts
// and wrap at 65,536; a retrieval of more than that has them held at 65,535
// where it writes them, and decides its final status from the true counts.
func TestSubOperationCountsDoNotWrap(t *testing.T) {
	for _, c := range []struct {
		in   int
		want uint16
	}{{0, 0}, {65535, 65535}, {65536, 65535}, {70000, 65535}, {-1, 0}} {
		if got := sat(c.in); got != c.want {
			t.Errorf("sat(%d) = %d, want %d", c.in, got, c.want)
		}
	}
	if got := remainingAfter(70000, 0); got != 0xFFFF {
		t.Errorf("remaining of 70,000 with none sent is %d, want 65535", got)
	}
	if got := remainingAfter(70000, 65536); got != 4464 {
		t.Errorf("remaining after 65,536 of 70,000 is %d, want 4464", got)
	}
	if got := remainingAfter(5, 7); got != 0 {
		t.Errorf("remaining past the end is %d", got)
	}

	// 65,536 failures were 0 once they wrapped, and read as success.
	if got := finalSubOperationStatus(subOperationCounts{failed: 65536}); got != StatusOutOfResourcesSubOperations {
		t.Errorf("65,536 failures and nothing done: 0x%04X, want A702", got)
	}
	if got := finalSubOperationStatus(subOperationCounts{failed: 65536, completed: 1}); got != StatusGetWarningPartial {
		t.Errorf("65,536 failures and one done: 0x%04X, want B000", got)
	}
	if got := finalSubOperationStatus(subOperationCounts{completed: 70000}); got != StatusSuccess {
		t.Errorf("70,000 done: 0x%04X, want success", got)
	}
}

// TestAPlanOfMoreThan65535ReportsSaturatedCounts: a plan that promises 70,000
// instances and sends three has Remaining and Failed held at 65,535 in the
// responses, and a final status that says what happened.
func TestAPlanOfMoreThan65535ReportsSaturatedCounts(t *testing.T) {
	ctx, cancel := timeout(t)
	defer cancel()
	study := twoClassStudy()[:3]
	archive := &promising{storedArchive: storedArchive{instances: study}, count: 70000}
	server, _ := startArchive(t, ctx, archive, SCPConfig{})
	contexts := []PresentationContextItem{
		{ID: 1, AbstractSyntax: PatientRootQueryRetrieveGet, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 3, AbstractSyntax: CTImageStorageUID, TransferSyntaxes: []string{ExplicitVRLittleEndianUID}},
		{ID: 5, AbstractSyntax: MRImageStorageUID, TransferSyntaxes: []string{ImplicitVRLittleEndianUID}},
	}
	scu := requestor(t, ctx, server.Addr(), contexts, nil)
	result := retrieveRaw(t, ctx, scu, true, "", nil)
	if len(result.pendingRemaining) == 0 || result.pendingRemaining[0] != 0xFFFF {
		t.Errorf("the first pending Remaining is %v, want 65535", result.pendingRemaining)
	}
	// Two instances can be sent (CT explicit and MR implicit), the third has
	// no context; the other 69,997 the plan promised were not sent, which is
	// 69,998 failures in all.
	if result.status != StatusGetWarningPartial || result.failed != 0xFFFF || result.completed != 2 {
		t.Errorf("final response %+v", result)
	}
}

// promising is a stored archive whose plan counts more than it sends.
type promising struct {
	storedArchive
	count int
}

func (p *promising) PlanCGet(ctx context.Context, req *CGetRequest) (*RetrievePlan, error) {
	plan, err := p.storedArchive.PlanCGet(ctx, req)
	if plan != nil {
		plan.Count = p.count
	}
	return plan, err
}
