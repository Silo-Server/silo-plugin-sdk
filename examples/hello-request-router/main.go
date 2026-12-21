// Command hello-request-router demonstrates two synthetic order types.
// Its in-memory ticket desk loses its history at process exit. A real provider
// must use durable upstream lookup before declaring that an order was lost.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"sync"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

//go:embed manifest.json
var manifest []byte

type desk struct {
	v1.UnimplementedRequestRouterServer
	mu     sync.Mutex
	orders map[[2]string]ticket
}

const deskOwner = "library-desk"

type ticket struct {
	target, requestID string
	scope             *v1.RequestDescriptor
	job               *v1.FulfillmentJob
}

func main() {
	d := new(desk)
	runtime.ServeManifestWithOptions(manifest, "", runtime.CapabilityServers{RequestRouter: d}, runtime.WithRequestFulfillment(d))
}

func variants(capability string, host *v1.FulfillmentHost) []*v1.FulfillmentVariant {
	var offers []*v1.FulfillmentVariant
	if capability == "manual" {
		offers = []*v1.FulfillmentVariant{{Id: "ticket", ResultId: "any-copy", Label: "Ask a librarian", IsDefault: true}}
	} else {
		offers = []*v1.FulfillmentVariant{
			{Id: "original", ResultId: "japanese-original", Label: "Original", IsDefault: true, Attributes: &v1.FulfillmentAttributes{Height: 1080, AudioLanguage: "ja"}},
			{Id: "dub", ResultId: "french-dub", Label: "French dub", Attributes: &v1.FulfillmentAttributes{Height: 1080, AudioLanguage: "fr"}},
		}
	}
	for _, v := range offers {
		if host == nil {
			// Earlier planners can still route the same variants.
			v.ResultId = ""
		} else {
			v.Requestable = true
		}
	}
	return offers
}

func (*desk) DescribeConnection(_ context.Context, req *v1.DescribeConnectionRequest) (*v1.DescribeConnectionResponse, error) {
	d := &v1.DescribeConnectionResponse{DisplayName: "Ticket desk", MediaTypes: []string{"movie"}, Variants: variants(req.CapabilityId, req.Host)}
	if err := fulfillment.ValidateDescriptionForHost(req.Host, d); err != nil {
		return nil, status.Error(codes.FailedPrecondition, "The library cannot verify the requested file properties.")
	}
	return d, nil
}

func (*desk) ValidateDestination(_ context.Context, req *v1.ValidateDestinationRequest) (*v1.ValidateDestinationResponse, error) {
	for _, v := range variants(req.CapabilityId, req.Host) {
		if v.Id != req.Action.GetVariantId() {
			continue
		}
		if req.Host != nil && (v.ResultId != req.Action.ResultId ||
			!fulfillment.EqualRequirements(v.Attributes, req.Action.Attributes) ||
			fulfillment.CheckEvidence(req.Host, v.Attributes) != nil) {
			break
		}
		return &v1.ValidateDestinationResponse{}, nil
	}
	return &v1.ValidateDestinationResponse{FieldErrors: map[string]string{"variant": "This version is unavailable."}}, nil
}

func (*desk) Plan(_ context.Context, req *v1.PlanRequest) (*v1.PlanResponse, error) {
	if req.GetRequest().GetMediaType() != "movie" {
		return nil, status.Error(codes.InvalidArgument, "Movies only")
	}
	plan := new(v1.PlanResponse)
	offers := variants(req.CapabilityId, req.Host)
	for _, a := range req.Actions {
		for _, v := range offers {
			if v.Id == a.GetVariantId() {
				job := fulfillment.SingleJob(a, v)
				if req.Host != nil {
					// The desk has one synthetic owner and no durable replay guarantee.
					job.Recovery = &v1.FulfillmentRecovery{OwnerBinding: []byte(deskOwner)}
				}
				plan.Jobs = append(plan.Jobs, job)
			}
		}
	}
	if err := fulfillment.ValidatePlan(req, plan); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	return plan, nil
}

// Keep the title and season scope. The ticket needs no requester details
// or connection secrets. A label can change while an external ID stays valid.
func titleScope(r *v1.RequestDescriptor) *v1.RequestDescriptor {
	if r == nil {
		return nil
	}
	scope := &v1.RequestDescriptor{MediaType: r.MediaType, ExternalIds: r.ExternalIds, Seasons: r.Seasons, SeasonDetails: r.SeasonDetails}
	if len(r.ExternalIds) == 0 {
		scope.Title, scope.Year = r.Title, r.Year
	}
	return proto.CloneOf(scope)
}

func (t ticket) matches(op *v1.FulfillmentOperation, id string, scope *v1.RequestDescriptor, lookup bool) bool {
	// Earlier clients may omit the request during a status lookup.
	legacy := lookup && t.job.GetResultId() == ""
	return t.target == op.TargetId && proto.Equal(t.job, op.Job) &&
		(t.requestID == id || legacy && id == "") && (proto.Equal(t.scope, scope) || legacy && scope == nil)
}

func (d *desk) Submit(_ context.Context, req *v1.SubmitRequest) (*v1.SubmitResponse, error) {
	owner := ""
	if req.Host != nil {
		owner = deskOwner
	}
	scope := titleScope(req.Request)
	d.mu.Lock()
	defer d.mu.Unlock()
	// Check the entire batch under the same lock that creates the tickets.
	seen := map[string]bool{}
	for _, op := range req.Operations {
		if op.GetOperationKey() == "" || seen[op.OperationKey] {
			return nil, status.Error(codes.InvalidArgument, "Missing or repeated operation key")
		}
		seen[op.OperationKey] = true
		if string(op.Job.GetRecovery().GetOwnerBinding()) != owner {
			return nil, status.Error(codes.FailedPrecondition, "The ticket owner changed.")
		}
		if old, ok := d.orders[[2]string{req.CapabilityId, op.OperationKey}]; ok && !old.matches(op, req.RequestId, scope, false) {
			return nil, status.Error(codes.FailedPrecondition, "This operation key belongs to another order.")
		}
	}
	if d.orders == nil {
		d.orders = make(map[[2]string]ticket)
	}
	for _, op := range req.Operations {
		key := [2]string{req.CapabilityId, op.OperationKey}
		if _, ok := d.orders[key]; !ok {
			d.orders[key] = ticket{target: op.TargetId, requestID: req.RequestId, scope: scope, job: proto.CloneOf(op.Job)}
		}
	}
	return &v1.SubmitResponse{Results: d.observe(req.CapabilityId, req.RequestId, scope, req.Operations)}, nil
}

func (d *desk) GetStatus(_ context.Context, req *v1.GetStatusRequest) (*v1.GetStatusResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return &v1.GetStatusResponse{Results: d.observe(req.CapabilityId, req.RequestId, titleScope(req.Request), req.Operations)}, nil
}

// The caller holds d.mu.
func (d *desk) observe(capability, id string, scope *v1.RequestDescriptor, ops []*v1.FulfillmentOperation) []*v1.FulfillmentResult {
	var out []*v1.FulfillmentResult
	for _, op := range ops {
		order, ok := d.orders[[2]string{capability, op.GetOperationKey()}]
		if !ok || !order.matches(op, id, scope, true) {
			continue
		}
		result := &v1.FulfillmentResult{
			TargetId: order.target, ExternalId: "ticket-" + op.OperationKey,
			OwnerBinding: bytes.Clone(order.job.GetRecovery().GetOwnerBinding()),
			Outcome:      v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED, Status: "queued",
		}
		if fulfillment.ValidateObservation(op, result) == nil {
			out = append(out, result)
		}
	}
	return out
}

// Connection setup is shared with the legacy RequestRouter service. This
// ticket desk is local and needs neither credentials nor connection fields.
func (*desk) Validate(context.Context, *v1.ValidateRequest) (*v1.ValidateResponse, error) {
	return &v1.ValidateResponse{}, nil
}

func (*desk) TestConnection(context.Context, *v1.TestConnectionRequest) (*v1.TestConnectionResponse, error) {
	return &v1.TestConnectionResponse{Ok: true}, nil
}

func (*desk) ListConfigOptions(context.Context, *v1.ListConfigOptionsRequest) (*v1.ListConfigOptionsResponse, error) {
	return &v1.ListConfigOptionsResponse{}, nil
}
