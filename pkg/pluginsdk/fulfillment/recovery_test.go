package fulfillment_test

import (
	"testing"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/protobuf/proto"
)

func TestSubmitBeforeOwnerResolution(t *testing.T) {
	op := &v1.FulfillmentOperation{
		TargetId: "ticket", OperationKey: "order",
		Job: &v1.FulfillmentJob{ResultId: "dub", Recovery: &v1.FulfillmentRecovery{OwnerBinding: []byte("journal-ref")}},
	}
	ops := []*v1.FulfillmentOperation{op}
	result := &v1.FulfillmentResult{TargetId: op.TargetId, NoWrite: true, Diagnostic: &v1.FulfillmentDiagnostic{Code: "mapping"}}
	reply := &v1.SubmitResponse{Results: []*v1.FulfillmentResult{result}}
	for _, outcome := range []v1.FulfillmentOutcome{v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_REJECTED, v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE} {
		result.Outcome = outcome
		if err := fulfillment.ValidateSubmitResults(ops, reply); err != nil {
			t.Fatalf("failure before writing the journal: %v", err)
		}
		if fulfillment.ValidateResults(ops, reply.Results) == nil || fulfillment.ValidateObservation(op, result) == nil {
			t.Fatal("status lookup established no write after a lost reply")
		}
	}
	for name, change := range map[string]func(*v1.FulfillmentOperation, *v1.FulfillmentResult){
		"missing assertion": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) { r.NoWrite = false },
		"unbound":           func(o *v1.FulfillmentOperation, _ *v1.FulfillmentResult) { o.Job.Recovery = nil },
		"known order":       func(o *v1.FulfillmentOperation, _ *v1.FulfillmentResult) { o.ExternalId = "existing" },
		"new reference":     func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) { r.ExternalId = "new" },
		"owner echo": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) {
			r.OwnerBinding = op.Job.Recovery.OwnerBinding
		},
		"wrong owner": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) { r.OwnerBinding = []byte("other") },
		"progress": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) {
			r.Progress = &v1.DownloadProgress{Phase: "active"}
		},
		"status": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) { r.Status = "failed" },
		"accepted": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) {
			r.Outcome = v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED
		},
		"uncertain": func(_ *v1.FulfillmentOperation, r *v1.FulfillmentResult) {
			r.Outcome = v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_UNCERTAIN
		},
	} {
		o, r := proto.CloneOf(op), proto.CloneOf(reply)
		change(o, r.Results[0])
		if fulfillment.ValidateSubmitResults([]*v1.FulfillmentOperation{o}, r) == nil {
			t.Errorf("accepted contradictory refusal: %s", name)
		}
	}
}

func TestRecoveryRequiresOriginalOwner(t *testing.T) {
	op := &v1.FulfillmentOperation{TargetId: "ticket", OperationKey: "write", Job: &v1.FulfillmentJob{}}
	result := &v1.FulfillmentResult{TargetId: "ticket", ExternalId: "900", Status: "queued", Outcome: v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED}
	validate := func() error {
		return fulfillment.ValidateResults([]*v1.FulfillmentOperation{op}, []*v1.FulfillmentResult{result})
	}
	if err := validate(); err != nil || fulfillment.ReplaySafe(op) {
		t.Fatalf("legacy operation: %v", err)
	}
	// The provider submitted under its API account. A later user lookup
	// finds an older order for a different account on the same connection.
	op.Job.Recovery = &v1.FulfillmentRecovery{OwnerBinding: []byte("provider:77")}
	for _, proof := range []string{"", "provider:88"} {
		result.OwnerBinding = []byte(proof)
		if validate() == nil {
			t.Fatal("accepted a missing or changed owner")
		}
	}
	result.OwnerBinding = []byte("provider:77")
	if err := validate(); err != nil || fulfillment.ReplaySafe(op) {
		t.Fatalf("bound operation without a replay guarantee: %v", err)
	}
	op.Job.Recovery.ReplaySafe = true
	if !fulfillment.ReplaySafe(op) {
		t.Fatal("provider replay guarantee lost")
	}
	op.ExternalId = "800"
	if validate() == nil || fulfillment.ReplaySafe(op) {
		t.Fatal("accepted a replacement for a known order")
	}
}

func TestInvalidRecoveryCannotOptIntoReplay(t *testing.T) {
	recovery := &v1.FulfillmentRecovery{ReplaySafe: true}
	op := &v1.FulfillmentOperation{TargetId: "t", OperationKey: "write", Job: &v1.FulfillmentJob{Recovery: recovery}}
	for _, size := range []int{0, fulfillment.MaxOwnerBindingBytes + 1} {
		recovery.OwnerBinding = make([]byte, size)
		if fulfillment.ValidateRecovery(op.Job) == nil || fulfillment.ReplaySafe(op) {
			t.Fatalf("accepted a binding of length %d", size)
		}
	}
	recovery.OwnerBinding = []byte("provider:77")
	recovery.ProtoReflect().SetUnknown([]byte{0x78, 1})
	if fulfillment.ValidateRecovery(op.Job) == nil || fulfillment.ReplaySafe(op) {
		t.Fatal("unknown recovery constraint was ignored")
	}
}

func TestRetryConflictsWithAnExistingOrder(t *testing.T) {
	op := &v1.FulfillmentOperation{TargetId: "t"}
	result := &v1.FulfillmentResult{TargetId: "t", Outcome: v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE}
	if err := fulfillment.ValidateObservation(op, result); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"queued", "downloading", "completed", "processing"} {
		result.Status = status
		if fulfillment.ValidateObservation(op, result) == nil {
			t.Fatalf("retry allowed for a %s order", status)
		}
	}
	result.Status = ""
	result.ExternalId = "order"
	if fulfillment.ValidateObservation(op, result) == nil {
		t.Fatal("retry allowed after a provider returned an order ID")
	}
	result.Outcome = v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_REJECTED
	if fulfillment.ValidateObservation(op, result) == nil {
		t.Fatal("accepted rejection with an order ID")
	}
	result.Outcome = v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE
	op.ExternalId, result.ExternalId = "order", ""
	if fulfillment.ValidateObservation(op, result) == nil {
		t.Fatal("retry allowed for a known order")
	}
	op.ExternalId = ""
	result.Progress = &v1.DownloadProgress{Phase: "downloading"}
	if fulfillment.ValidateObservation(op, result) == nil {
		t.Fatal("retry allowed despite active progress")
	}
}
