// Package fulfillment checks the shape and coverage of planned request jobs.
// Hosts also check each offer against the connection's current description,
// account policy, exact scope and routing rules before dispatch.
package fulfillment

import (
	"errors"
	"regexp"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
	"google.golang.org/protobuf/proto"
)

const (
	MaxJobs          = 64
	MaxSettingsBytes = 16 << 10
	MaxRetrySeconds  = 86400
)

var id = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@/-]{0,127}$`)

func safeText(s string) bool {
	return manifest.ValidateRequestStatusWording(&v1.RequestStatusWording{Detail: s}) == nil
}

func validDiagnostic(d *v1.FulfillmentDiagnostic) bool {
	return id.MatchString(d.GetCode()) && safeText(d.GetMessage()) && (d.GetField() == "" || id.MatchString(d.GetField())) && d.GetRetryAfterSeconds() <= MaxRetrySeconds
}

// ValidatePlan verifies that each action authorized by the host is accounted
// for exactly once. An empty plan is never a successful fulfillment.
func ValidatePlan(req *v1.PlanRequest, plan *v1.PlanResponse) error {
	if len(plan.GetJobs()) == 0 {
		return errors.New("empty fulfillment plan")
	}
	return ValidatePlanGroup(req, plan)
}

// ValidatePlanGroup checks one provider's part of a larger plan. A provider
// with optional work only may explicitly omit every action. The host still
// has to require actual work across the combined plan.
func ValidatePlanGroup(req *v1.PlanRequest, plan *v1.PlanResponse) error {
	if len(req.GetActions()) == 0 || len(plan.GetJobs()) > MaxJobs || len(req.GetActions()) > MaxJobs || len(plan.GetOmissions()) > MaxJobs || len(req.GetConnections()) > MaxJobs {
		return errors.New("invalid fulfillment job or action count")
	}
	connections := map[string]bool{}
	for _, c := range req.GetConnections() {
		if !id.MatchString(c.GetId()) || connections[c.GetId()] {
			return errors.New("invalid or duplicate connection")
		}
		connections[c.GetId()] = true
	}
	remaining := map[string]*v1.FulfillmentAction{}
	results := resultBindings{}
	for _, a := range req.GetActions() {
		if !id.MatchString(a.GetId()) || remaining[a.GetId()] != nil {
			return errors.New("invalid or duplicate action")
		}
		if err := ValidateAction(req.Host, a); err != nil {
			return err
		}
		if err := results.add(a.ResultId, a.Attributes); err != nil {
			return err
		}
		remaining[a.Id] = a
	}
	jobs := map[string]bool{}
	for _, j := range plan.GetJobs() {
		if err := validateJob(req.Host, j); err != nil {
			return err
		}
		if jobs[j.Key] || !connections[j.ConnectionId] {
			return errors.New("duplicate job or unknown destination")
		}
		jobs[j.GetKey()] = true
		for _, aid := range j.GetActionIds() {
			a := remaining[aid]
			if a == nil || (a.GetConnectionId() != "" && a.GetConnectionId() != j.GetConnectionId()) || (a.GetVariantId() != "" && a.GetVariantId() != j.GetVariantId()) {
				return errors.New("job does not match an authorized action")
			}
			if req.Host != nil && (a.ResultId != j.ResultId || !EqualRequirements(a.Attributes, j.Attributes)) {
				return errors.New("job changed the authorized result or requirements")
			}
			delete(remaining, aid)
		}
	}
	for _, o := range plan.GetOmissions() {
		a := remaining[o.GetActionId()]
		if a == nil || a.GetRequired() || !validDiagnostic(o.GetReason()) {
			return errors.New("invalid or required action omission")
		}
		delete(remaining, o.GetActionId())
	}
	if len(remaining) != 0 {
		return errors.New("missing fulfillment action")
	}
	return nil
}

// ValidateDescription bounds untrusted metadata before caching or rendering it.
func ValidateDescription(d *v1.DescribeConnectionResponse) error {
	if d == nil || proto.Size(d.GetSuggestedConfig()) > MaxSettingsBytes || proto.Size(d) > 256<<10 || !safeText(d.GetDisplayName()) || len(d.GetMediaTypes()) == 0 || len(d.GetVariants()) == 0 || len(d.GetVariants()) > MaxJobs {
		return errors.New("invalid request fulfillment description")
	}
	for _, ids := range [][]string{d.GetMediaTypes(), d.GetRequiredIds(), d.GetConnectionTypes()} {
		if len(ids) > MaxJobs {
			return errors.New("too many capability values")
		}
		for _, s := range ids {
			if !id.MatchString(s) {
				return errors.New("invalid capability value")
			}
		}
	}
	seen := map[string]bool{}
	results := resultBindings{}
	for _, v := range d.GetVariants() {
		if !validVariant(v) || seen[v.Id] {
			return errors.New("invalid or duplicate fulfillment variant")
		}
		if err := results.add(v.ResultId, v.Attributes); err != nil {
			return err
		}
		seen[v.Id] = true
	}
	declared := map[string]bool{}
	for group, fields := range [][]*v1.AdminFormField{d.GetRouteFields(), d.GetRequesterFields(), d.GetApproverFields()} {
		if len(fields) > MaxJobs {
			return errors.New("too many form fields")
		}
		keys := map[string]bool{}
		for _, f := range fields {
			if !id.MatchString(f.GetKey()) || keys[f.GetKey()] || !safeText(f.GetLabel()) || f.GetSecret() || f.GetControl() == v1.AdminFormControl_ADMIN_FORM_CONTROL_PASSWORD || len(f.GetOptions()) > 512 {
				return errors.New("invalid or private fulfillment field")
			}
			if group != 0 && !validChoiceField(f) {
				return errors.New("invalid request option")
			}
			keys[f.Key] = true
			declared[f.Key] = true
		}
	}
	for key, role := range d.FieldRoles {
		if !declared[key] || !id.MatchString(role) {
			return errors.New("invalid role or undeclared fulfillment field")
		}
	}
	for _, diag := range d.GetDiagnostics() {
		if !validDiagnostic(diag) {
			return errors.New("invalid fulfillment diagnostic")
		}
	}
	return nil
}

// Only string selects cross the requester and approver boundaries. Values
// can contain private provider IDs or paths and must stay on the host.
func validChoiceField(f *v1.AdminFormField) bool {
	if f.Control != v1.AdminFormControl_ADMIN_FORM_CONTROL_SELECT {
		return false
	}
	seen := map[string]bool{}
	for _, opt := range f.Options {
		if opt.GetValue() == "" || seen[opt.Value] || opt.Label == "" || !safeText(opt.Label) {
			return false
		}
		seen[opt.Value] = true
	}
	// Discovery may declare a field before it can load destination choices.
	// A default, when supplied, must be one of the offered string values.
	return f.DefaultValue == nil || seen[f.DefaultValue.GetStringValue()]
}

// ValidateResults checks order observations, including GetStatus replies.
// Retain the last observation for any target omitted from a poll.
func ValidateResults(ops []*v1.FulfillmentOperation, results []*v1.FulfillmentResult) error {
	return validateResults(ops, results, false)
}

// ValidateSubmitResults checks the direct reply to Submit against the sent
// operations. Only this reply may report NoWrite before resolving an owner.
// A missing result leaves the submission uncertain.
func ValidateSubmitResults(ops []*v1.FulfillmentOperation, reply *v1.SubmitResponse) error {
	return validateResults(ops, reply.GetResults(), true)
}

func validateResults(ops []*v1.FulfillmentOperation, results []*v1.FulfillmentResult, directSubmit bool) error {
	if len(ops) > MaxJobs || len(results) > len(ops) {
		return errors.New("invalid number of fulfillment observations")
	}
	pending := map[string]*v1.FulfillmentOperation{}
	for _, op := range ops {
		if !id.MatchString(op.GetTargetId()) || pending[op.GetTargetId()] != nil {
			return errors.New("invalid or duplicate target")
		}
		pending[op.TargetId] = op
	}
	for _, r := range results {
		op := pending[r.GetTargetId()]
		if op == nil {
			return errors.New("unexpected or repeated target")
		}
		if err := validateObservation(op, r, directSubmit); err != nil {
			return err
		}
		delete(pending, r.TargetId)
		if r.GetOutcome() < v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED || r.GetOutcome() > v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_UNCERTAIN || r.GetPollAfterSeconds() > MaxRetrySeconds || len(r.GetExternalId()) > 512 || !safeText(r.GetStatus()) || manifest.ValidateRequestStatusWording(r.GetWording()) != nil || (r.GetDiagnostic() != nil && !validDiagnostic(r.GetDiagnostic())) {
			return errors.New("invalid fulfillment result")
		}
		if p := r.GetProgress(); p != nil && (p.GetPhase() == "" || !safeText(p.GetPhase()) || p.GetBytesLeft() < 0 || p.GetBytesLeft() > p.GetBytesTotal() || p.GetDownloads() < 0 || (p.GetEstimatedCompletion() != nil && !p.GetEstimatedCompletion().IsValid())) {
			return errors.New("invalid fulfillment progress")
		}
	}
	return nil
}

// SingleJob builds one job for one explicit destination. ValidatePlan checks
// the result against the authorized actions before the plan leaves the plugin.
func SingleJob(a *v1.FulfillmentAction, v *v1.FulfillmentVariant) *v1.FulfillmentJob {
	return &v1.FulfillmentJob{Key: a.GetId(), ConnectionId: a.GetConnectionId(), VariantId: v.GetId(), ActionIds: []string{a.GetId()}, Label: v.GetLabel(), ResultId: v.GetResultId(), Attributes: proto.CloneOf(v.GetAttributes())}
}
