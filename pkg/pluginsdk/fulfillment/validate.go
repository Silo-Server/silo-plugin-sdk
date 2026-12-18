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
	if len(req.GetActions()) == 0 || len(plan.GetJobs()) > MaxJobs || len(req.GetActions()) > MaxJobs || len(plan.GetOmissions()) > MaxJobs {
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
	for _, a := range req.GetActions() {
		if !id.MatchString(a.GetId()) || remaining[a.GetId()] != nil {
			return errors.New("invalid or duplicate action")
		}
		remaining[a.GetId()] = a
	}
	jobs := map[string]bool{}
	for _, j := range plan.GetJobs() {
		if !id.MatchString(j.GetKey()) || jobs[j.GetKey()] || !id.MatchString(j.GetVariantId()) || !connections[j.GetConnectionId()] || len(j.GetActionIds()) == 0 {
			return errors.New("invalid fulfillment job identity or destination")
		}
		if !safeText(j.GetLabel()) || proto.Size(j.GetSettings()) > MaxSettingsBytes || !validAttributes(j.GetAttributes()) {
			return errors.New("invalid job label, settings or requirements")
		}
		jobs[j.GetKey()] = true
		for _, aid := range j.GetActionIds() {
			a := remaining[aid]
			if a == nil || (a.GetConnectionId() != "" && a.GetConnectionId() != j.GetConnectionId()) || (a.GetVariantId() != "" && a.GetVariantId() != j.GetVariantId()) {
				return errors.New("job does not match an authorized action")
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

func validAttributes(a *v1.FulfillmentAttributes) bool {
	return len(a.ProtoReflect().GetUnknown()) == 0 && a.GetHeight() >= 0 && a.GetHeight() <= 32768 && safeText(a.GetAudioLanguage()) && safeText(a.GetEdition()) && safeText(a.GetDynamicRange())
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
	for _, v := range d.GetVariants() {
		if !id.MatchString(v.GetId()) || seen[v.GetId()] || !safeText(v.GetLabel()) || !validAttributes(v.GetAttributes()) {
			return errors.New("invalid or duplicate fulfillment variant")
		}
		seen[v.GetId()] = true
	}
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
			keys[f.GetKey()] = true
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
	if f.Control != v1.AdminFormControl_ADMIN_FORM_CONTROL_SELECT || f.DefaultValue != nil && f.DefaultValue.GetStringValue() == "" {
		return false
	}
	seen := map[string]bool{}
	for _, opt := range f.Options {
		if opt.GetValue() == "" || seen[opt.Value] || opt.Label == "" || !safeText(opt.Label) {
			return false
		}
		seen[opt.Value] = true
	}
	return true
}

// ValidateResults checks returned observations. Missing results do not imply
// success. Submit callers treat those operations as uncertain, and status
// callers retain the last observation until the next poll.
func ValidateResults(ops []*v1.FulfillmentOperation, results []*v1.FulfillmentResult) error {
	if len(ops) > MaxJobs || len(results) > len(ops) {
		return errors.New("invalid number of fulfillment observations")
	}
	pending := map[string]bool{}
	for _, op := range ops {
		if !id.MatchString(op.GetTargetId()) || pending[op.GetTargetId()] {
			return errors.New("invalid or duplicate target")
		}
		pending[op.GetTargetId()] = true
	}
	for _, r := range results {
		if !pending[r.GetTargetId()] {
			return errors.New("unexpected or repeated target")
		}
		delete(pending, r.GetTargetId())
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
	return &v1.FulfillmentJob{Key: a.GetId(), ConnectionId: a.GetConnectionId(), VariantId: v.GetId(), ActionIds: []string{a.GetId()}, Label: v.GetLabel(), Attributes: proto.CloneOf(v.GetAttributes())}
}
