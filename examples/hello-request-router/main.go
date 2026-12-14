// Command hello-request-router demonstrates two synthetic order types.
// Its in-memory ticket desk loses its history at process exit. A real provider
// must use durable upstream lookup before declaring that an order was lost.
package main

import (
	"context"
	_ "embed"
	"sync"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

//go:embed manifest.json
var manifest []byte

type desk struct {
	v1.UnimplementedRequestRouterServer
	orders sync.Map
}

func main() {
	d := new(desk)
	runtime.ServeManifestWithOptions(manifest, "", runtime.CapabilityServers{RequestRouter: d}, runtime.WithRequestFulfillment(d))
}

func variants(capability string) []*v1.FulfillmentVariant {
	if capability == "manual" {
		return []*v1.FulfillmentVariant{{Id: "ticket", Label: "Ask a librarian", IsDefault: true}}
	}
	return []*v1.FulfillmentVariant{
		{Id: "original", Label: "Original", IsDefault: true, Attributes: &v1.FulfillmentAttributes{Height: 1080, AudioLanguage: "ja"}},
		{Id: "dub", Label: "French dub", Attributes: &v1.FulfillmentAttributes{Height: 1080, AudioLanguage: "fr"}},
	}
}

func (*desk) DescribeConnection(_ context.Context, req *v1.DescribeConnectionRequest) (*v1.DescribeConnectionResponse, error) {
	return &v1.DescribeConnectionResponse{DisplayName: "Ticket desk", MediaTypes: []string{"movie"}, Variants: variants(req.CapabilityId)}, nil
}

func (*desk) ValidateDestination(_ context.Context, req *v1.ValidateDestinationRequest) (*v1.ValidateDestinationResponse, error) {
	for _, v := range variants(req.CapabilityId) {
		if v.Id == req.GetAction().GetVariantId() {
			return &v1.ValidateDestinationResponse{}, nil
		}
	}
	return &v1.ValidateDestinationResponse{FieldErrors: map[string]string{"variant": "Unknown version"}}, nil
}

func (*desk) Plan(_ context.Context, req *v1.PlanRequest) (*v1.PlanResponse, error) {
	if req.GetRequest().GetMediaType() != "movie" {
		return nil, status.Error(codes.InvalidArgument, "Movies only")
	}
	plan := new(v1.PlanResponse)
	for _, a := range req.Actions {
		for _, v := range variants(req.CapabilityId) {
			if v.Id == a.GetVariantId() {
				plan.Jobs = append(plan.Jobs, fulfillment.SingleJob(a, v))
			}
		}
	}
	if err := fulfillment.ValidatePlan(req, plan); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	return plan, nil
}

func (d *desk) Submit(ctx context.Context, req *v1.SubmitRequest) (*v1.SubmitResponse, error) {
	for _, op := range req.Operations {
		if op.GetOperationKey() == "" {
			return nil, status.Error(codes.InvalidArgument, "Missing operation key")
		}
		d.orders.LoadOrStore([2]string{req.CapabilityId, op.OperationKey}, "ticket-"+op.OperationKey)
	}
	observed, err := d.GetStatus(ctx, &v1.GetStatusRequest{CapabilityId: req.CapabilityId, Operations: req.Operations})
	return &v1.SubmitResponse{Results: observed.Results}, err
}

func (d *desk) GetStatus(_ context.Context, req *v1.GetStatusRequest) (*v1.GetStatusResponse, error) {
	out := new(v1.GetStatusResponse)
	for _, op := range req.Operations {
		if ref, ok := d.orders.Load([2]string{req.CapabilityId, op.GetOperationKey()}); ok {
			out.Results = append(out.Results, &v1.FulfillmentResult{TargetId: op.TargetId, Outcome: v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED, ExternalId: ref.(string), Status: "queued"})
		}
	}
	return out, nil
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
