package fulfillment

import (
	"errors"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/proto"
)

func validateJob(host *v1.FulfillmentHost, j *v1.FulfillmentJob) error {
	if !id.MatchString(j.GetKey()) || !id.MatchString(j.GetVariantId()) || !id.MatchString(j.GetConnectionId()) || len(j.GetActionIds()) == 0 || len(j.ActionIds) > MaxJobs {
		return errors.New("invalid fulfillment job identity or destination")
	}
	if !safeText(j.Label) || proto.Size(j.Settings) > MaxSettingsBytes || !validAttributes(j.Attributes) {
		return errors.New("invalid job label, settings or requirements")
	}
	if host == nil {
		if UsesResults(j) {
			return errors.New("unnegotiated fulfillment job")
		}
		return nil
	}
	if !id.MatchString(j.ResultId) {
		return errors.New("missing or invalid job result")
	}
	if err := CheckEvidence(host, j.Attributes); err != nil {
		return err
	}
	return ValidateRecovery(j)
}

// ValidateSubmission checks an entire batch before the first external write.
// The caller must also check ownership, authorization and the saved plan.
// A known external ID belongs in GetStatus, never a fresh submission.
func ValidateSubmission(req *v1.SubmitRequest) error {
	if req.GetAcceptsNoWrite() && req.GetHost() == nil {
		return errors.New("no_write replies require negotiated fulfillment results")
	}
	if len(req.GetOperations()) == 0 || len(req.Operations) > MaxJobs || len(req.Connections) > MaxJobs ||
		!id.MatchString(req.CapabilityId) || !id.MatchString(req.RequestId) || req.PlanRevision < 1 || req.Request == nil {
		return errors.New("invalid fulfillment submission")
	}
	connections := map[string]bool{}
	for _, c := range req.Connections {
		if !id.MatchString(c.GetId()) || connections[c.Id] {
			return errors.New("invalid or duplicate connection")
		}
		connections[c.Id] = true
	}
	targets, keys, jobs, actions := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	results := resultBindings{}
	for _, op := range req.Operations {
		if !id.MatchString(op.GetTargetId()) || !id.MatchString(op.GetOperationKey()) || op.ExternalId != "" || targets[op.TargetId] || keys[op.OperationKey] {
			return errors.New("invalid or duplicate fulfillment operation")
		}
		if err := validateJob(req.Host, op.Job); err != nil {
			return err
		}
		if err := results.add(op.Job.ResultId, op.Job.Attributes); err != nil {
			return err
		}
		if jobs[op.Job.Key] || !connections[op.Job.ConnectionId] {
			return errors.New("duplicate job or missing connection")
		}
		for _, action := range op.Job.ActionIds {
			if !id.MatchString(action) || actions[action] || len(actions) >= MaxJobs {
				return errors.New("invalid or duplicate fulfillment action")
			}
			actions[action] = true
		}
		targets[op.TargetId], keys[op.OperationKey], jobs[op.Job.Key] = true, true, true
	}
	return nil
}
