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

// ValidateObservation checks the identity of an observed order. A provider
// must verify its owner before returning the binding. Use ValidateSubmitResults
// for direct replies that may report a failure before owner resolution.
func ValidateObservation(op *v1.FulfillmentOperation, result *v1.FulfillmentResult) error {
	return validateObservation(op, result, false)
}

func validateObservation(op *v1.FulfillmentOperation, result *v1.FulfillmentResult, directSubmit bool) error {
	if !id.MatchString(op.GetTargetId()) || op.GetTargetId() != result.GetTargetId() {
		return errors.New("unexpected fulfillment target")
	}
	if err := ValidateRecovery(op.GetJob()); err != nil {
		return err
	}
	// An accepted order that later fails reports ACCEPTED with status
	// "failed". A refusal cannot also identify an existing order.
	refused := result.Outcome == v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_REJECTED ||
		result.Outcome == v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_RETRYABLE
	if refused && (op.ExternalId != "" || result.ExternalId != "" || result.Progress != nil || (result.Status != "" && result.Status != "failed")) {
		return errors.New("refusal conflicts with an existing fulfillment order")
	}
	expected := op.GetJob().GetRecovery().GetOwnerBinding()
	if result.NoWrite {
		// This is a refusal before the provider could verify the owner.
		// A failed status lookup cannot establish that no order was sent.
		if !directSubmit || !refused || len(expected) == 0 || !id.MatchString(op.OperationKey) || !id.MatchString(op.GetJob().GetResultId()) ||
			len(result.OwnerBinding) != 0 || result.Status != "" || result.PollAfterSeconds != 0 {
			return errors.New("invalid no-write fulfillment result")
		}
		return nil
	}
	if !bytes.Equal(expected, result.GetOwnerBinding()) {
		return errors.New("fulfillment owner mismatch")
	}
	if op.ExternalId != "" && result.ExternalId != "" && op.ExternalId != result.ExternalId {
		return errors.New("fulfillment reference changed")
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
