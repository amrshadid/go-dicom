package dicomweb

import (
	"context"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/amrshadid/go-dicom/dataset"
	"github.com/amrshadid/go-dicom/internal/outsidetools"
	"github.com/amrshadid/go-dicom/network"
)

// proceduresScript is an independent user agent of PS3.18 13 to 15:
// pydicom writes and reads the DICOM JSON, requests sends it, and
// pynetdicom works the same steps over DIMSE, so that a step created over
// one transport is the one the other sees.
const proceduresScript = `
import json, sys
import requests
from pydicom.dataset import Dataset
from pynetdicom import AE
from pynetdicom.sop_class import ModalityPerformedProcedureStep

base, host, port = sys.argv[1], sys.argv[2], int(sys.argv[3])
JSON = {"Content-Type": "application/dicom+json", "Accept": "application/dicom+json"}

def one(r):
    body = r.json()
    return Dataset.from_json(body[0] if isinstance(body, list) else body)

# 15.4: created over MPPS-RS, 201 with no payload (15.4.3.3).
step = Dataset()
step.PerformedProcedureStepStatus = "IN PROGRESS"
step.PerformedProcedureStepID = "PY1"
step.PatientName = "DOE^JANE"
r = requests.post(base + "/modality-performed-procedure-steps/2.25.700", data=json.dumps([step.to_json_dict()]), headers=JSON)
assert r.status_code == 201 and r.content == b"", (r.status_code, r.text)
r = requests.post(base + "/modality-performed-procedure-steps/2.25.700", data=json.dumps([step.to_json_dict()]), headers=JSON)
assert r.status_code == 409, r.status_code
print("mpps create 201 409")

# Completed over DIMSE by pynetdicom: the MPPS-RS Retrieve sees it.
ae = AE(ae_title="PYMPPS")
ae.add_requested_context(ModalityPerformedProcedureStep)
assoc = ae.associate(host, port, ae_title="GODICOM")
assert assoc.is_established
done = Dataset()
done.PerformedProcedureStepStatus = "COMPLETED"
status, _ = assoc.send_n_set(done, ModalityPerformedProcedureStep, "2.25.700")
assert status.Status == 0x0000, status
assoc.release()
r = requests.get(base + "/modality-performed-procedure-steps/2.25.700", headers=JSON)
assert r.status_code == 200, r.status_code
got = one(r)
assert got.PerformedProcedureStepStatus == "COMPLETED" and got.PerformedProcedureStepID == "PY1", got
r = requests.post(base + "/modality-performed-procedure-steps/2.25.700?update", data=json.dumps([done.to_json_dict()]), headers=JSON)
assert r.status_code == 409, r.status_code
print("mpps n-set seen, update 409")

# 14.4: the worklist searched, a key inside the step's sequence matched.
r = requests.get(base + "/modality-scheduled-procedure-steps", params={"ScheduledProcedureStepSequence.Modality": "MR"}, headers=JSON)
assert r.status_code == 200, (r.status_code, r.text)
found = [Dataset.from_json(d) for d in r.json()]
assert len(found) == 1 and found[0].ScheduledProcedureStepSequence[0].Modality == "MR", found
print("msps", found[0].PatientName)

# 13.4: a Commit by Referenced SOP Sequence, 200 with the result; 409 again.
req = Dataset()
item = Dataset()
item.ReferencedSOPClassUID = "1.2.840.10008.5.1.4.1.1.2"
item.ReferencedSOPInstanceUID = "2.25.801"
req.ReferencedSOPSequence = [item]
r = requests.post(base + "/commitment-requests/2.25.800", data=json.dumps([req.to_json_dict()]), headers=JSON)
assert r.status_code == 200, (r.status_code, r.text)
res = one(r)
assert "TransactionUID" not in res and res.ReferencedSOPSequence[0].ReferencedSOPInstanceUID == "2.25.801", res
assert requests.post(base + "/commitment-requests/2.25.800", data=json.dumps([req.to_json_dict()]), headers=JSON).status_code == 409
assert requests.get(base + "/commitment-requests/2.25.800", headers=JSON).status_code == 200
assert requests.get(base + "/commitment-requests/2.25.899", headers=JSON).status_code == 404
print("commit 200 409 200 404")
`

// TestProceduresAgainstPython: pydicom, requests and pynetdicom, as any
// user agent, against the Storage Commitment, Modality Scheduled and
// Performed Procedure Step Services, the MPPS one shared with an MPPS SCP.
func TestProceduresAgainstPython(t *testing.T) {
	python := outsidetools.PythonWith(t, "requests", "pydicom", "pynetdicom")
	handler := &network.MPPSHandler{}
	scp, err := network.StartServer(context.Background(), network.SCPConfig{
		AETitle: "GODICOM", Port: 0, BindAddress: "127.0.0.1",
		AbstractSyntaxes: []string{network.ModalityPerformedProcedureStepUID},
	}, handler)
	if err != nil {
		t.Fatalf("StartServer: %v", err)
	}
	t.Cleanup(scp.Stop)
	var asked []*dataset.Dataset
	srv := httptest.NewServer(NewServer(nil,
		WithPerformedProcedureStepService(handler.PerformedProcedureSteps()),
		WithScheduledProcedureSteps(worklistEntries(t, &asked), 0),
		WithCommitments(NewCommitments(&commitmentProvider{decide: committing(nil, nil)}, CommitmentOptions{}))))
	t.Cleanup(srv.Close)

	host, port, _ := strings.Cut(scp.Addr(), ":")
	if _, err := strconv.Atoi(port); err != nil {
		t.Fatalf("the SCP's address %q", scp.Addr())
	}
	out := outsidetools.RunPython(t, python, proceduresScript, srv.URL, host, port)
	for _, want := range []string{"mpps create 201 409", "mpps n-set seen, update 409", "msps ROE^RICHARD", "commit 200 409 200 404"} {
		if !strings.Contains(out, want) {
			t.Errorf("the script did not print %q:\n%s", want, out)
		}
	}
}
