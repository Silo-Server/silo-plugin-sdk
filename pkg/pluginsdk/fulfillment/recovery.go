package fulfillment

import (
	"bytes"
	"errors"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// MaxOwnerBindingBytes limits the private, nonsecret provider reference a
// host stores alongside a job before any order is sent.
const MaxOwnerBindingBytes = 512

// ValidateRecovery checks the recovery contract on a planned job. A plugin
// that opts in must bind the effective owner even if it cannot replay writes.
func ValidateRecovery(job *v1.FulfillmentJob) error {
	recovery := job.GetRecovery()
	if recovery == nil {
		return nil
	}
	if len(recovery.OwnerBinding) == 0 || len(recovery.OwnerBinding) > MaxOwnerBindingBytes || len(recovery.ProtoReflect().GetUnknown()) != 0 {
		return errors.New("invalid fulfillment recovery binding")
	}
	return nil
}

// ValidateObservation checks the identity of a Submit or GetStatus result.
// A provider must verify the owner against its own records before returning
// the binding. A missing or conflicting binding leaves the order unresolved.
func ValidateObservation(op *v1.FulfillmentOperation, result *v1.FulfillmentResult) error {
	if !id.MatchString(op.GetTargetId()) || op.GetTargetId() != result.GetTargetId() {
		return errors.New("unexpected fulfillment target")
	}
	if err := ValidateRecovery(op.GetJob()); err != nil {
		return err
	}
	expected := op.GetJob().GetRecovery().GetOwnerBinding()
	if !bytes.Equal(expected, result.GetOwnerBinding()) {
		return errors.New("fulfillment owner mismatch")
	}
	if op.ExternalId != "" && result.ExternalId != "" && op.ExternalId != result.ExternalId {
		return errors.New("fulfillment reference changed")
	}
	// A refusal cannot establish both that nothing was accepted and that
	// an order exists. An accepted order which later failed reports ACCEPTED
	// with status "failed", preserving its original reference.
	switch result.Outcome {
	case v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_REJECTED, v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE:
		if op.ExternalId != "" || result.ExternalId != "" || result.Progress != nil || (result.Status != "" && result.Status != "failed") {
			return errors.New("refusal conflicts with an existing fulfillment order")
		}
	}
	return nil
}

// ReplaySafe reports an explicit provider guarantee for repeating the same
// operation. Only a host can authorize a write. After an unknown outcome,
// use GetStatus even when the provider supports replay.
func ReplaySafe(op *v1.FulfillmentOperation) bool {
	return op.GetJob().GetRecovery().GetReplaySafe() && ValidateRecovery(op.GetJob()) == nil &&
		id.MatchString(op.GetTargetId()) && id.MatchString(op.GetOperationKey()) && op.GetExternalId() == ""
}
