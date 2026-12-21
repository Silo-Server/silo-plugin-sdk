package runtime

import (
	"context"
	"fmt"
	"slices"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/capability"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// WithRequestFulfillment registers the companion for all request routers
// whose manifest declares fulfillment. Keep the legacy RequestRouter server
// registered separately for hosts that predate planning.
func WithRequestFulfillment(server pluginv1.RequestFulfillmentServer) ServeManifestOption {
	return func(opts *serveManifestOptions) { opts.requestFulfillment = server }
}

// RequestFulfillment returns the planned-order client. Only use this for
// capabilities advertising a supported fulfillment revision.
func (c *Client) RequestFulfillment() pluginv1.RequestFulfillmentClient {
	return pluginv1.NewRequestFulfillmentClient(c.conn)
}

func bindFulfillment(m *pluginv1.PluginManifest, server pluginv1.RequestFulfillmentServer) (pluginv1.RequestFulfillmentServer, error) {
	descriptors := make(map[string]*pluginv1.RequestFulfillmentDescriptor)
	for _, c := range m.GetCapabilities() {
		if d := c.GetRequestRouter().GetFulfillment(); c.GetType() == capability.RequestRouter && d != nil {
			descriptors[c.GetId()] = d
		}
	}
	if isNilServer(server) {
		if len(descriptors) > 0 {
			return nil, fmt.Errorf("request_router fulfillment requires runtime.WithRequestFulfillment")
		}
		return nil, nil
	}
	if len(descriptors) == 0 {
		return nil, fmt.Errorf("runtime.WithRequestFulfillment requires a request_router fulfillment declaration")
	}
	return &boundFulfillment{descriptors: descriptors, server: server}, nil
}

type boundFulfillment struct {
	descriptors map[string]*pluginv1.RequestFulfillmentDescriptor
	server      pluginv1.RequestFulfillmentServer
}

func (s *boundFulfillment) check(capabilityID string, results bool) error {
	d := s.descriptors[capabilityID]
	if d == nil {
		return status.Error(codes.InvalidArgument, "capability does not declare request fulfillment")
	}
	if results && !fulfillment.SupportsResults(d) {
		return status.Error(codes.FailedPrecondition, "capability does not declare results.v1")
	}
	return nil
}

func (s *boundFulfillment) DescribeConnection(ctx context.Context, req *pluginv1.DescribeConnectionRequest) (*pluginv1.DescribeConnectionResponse, error) {
	if err := s.check(req.GetCapabilityId(), req.GetHost() != nil); err != nil {
		return nil, err
	}
	if req.Action != nil {
		if err := fulfillment.ValidateAction(req.Host, req.Action); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	d, err := s.server.DescribeConnection(ctx, req)
	if err == nil && len(d.GetDiagnostics()) == 0 {
		if err := fulfillment.ValidateDescriptionForHost(req.Host, d); err != nil {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
	}
	return d, err
}

func (s *boundFulfillment) ValidateDestination(ctx context.Context, req *pluginv1.ValidateDestinationRequest) (*pluginv1.ValidateDestinationResponse, error) {
	if err := s.check(req.GetCapabilityId(), req.GetHost() != nil); err != nil {
		return nil, err
	}
	if err := fulfillment.ValidateAction(req.Host, req.Action); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	return s.server.ValidateDestination(ctx, req)
}

func (s *boundFulfillment) Plan(ctx context.Context, req *pluginv1.PlanRequest) (*pluginv1.PlanResponse, error) {
	if err := s.check(req.GetCapabilityId(), req.GetHost() != nil); err != nil {
		return nil, err
	}
	for _, a := range req.Actions {
		if err := fulfillment.ValidateAction(req.Host, a); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	plan, err := s.server.Plan(ctx, req)
	if err != nil {
		return nil, err
	}
	if req.Host != nil {
		if err := fulfillment.ValidatePlanGroup(req, plan); err != nil {
			return nil, status.Error(codes.FailedPrecondition, err.Error())
		}
	} else {
		for _, j := range plan.GetJobs() {
			if fulfillment.UsesResults(j) {
				return nil, status.Error(codes.FailedPrecondition, "provider returned an unnegotiated result")
			}
		}
	}
	return plan, nil
}

func (s *boundFulfillment) Submit(ctx context.Context, req *pluginv1.SubmitRequest) (*pluginv1.SubmitResponse, error) {
	if err := s.check(req.GetCapabilityId(), req.GetHost() != nil); err != nil {
		return nil, err
	}
	// Older clients may omit request metadata. Still reject a negotiated
	// job if a caller dropped the host declaration between Plan and Submit.
	acceptsNoWrite := req.GetAcceptsNoWrite()
	if req.Host != nil || acceptsNoWrite || usesResults(req.Operations) {
		if err := fulfillment.ValidateSubmission(req); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	reply, err := s.server.Submit(ctx, req)
	if err != nil || acceptsNoWrite {
		return reply, err
	}
	// Earlier hosts reject the entire batch if a refusal lacks owner
	// proof. Omit only that target so they can record accepted siblings.
	noWrite := (*pluginv1.FulfillmentResult).GetNoWrite
	if slices.ContainsFunc(reply.GetResults(), noWrite) {
		// Validate before filtering. Otherwise a refusal and acceptance
		// for the same target could look like a single valid acceptance.
		if err := fulfillment.ValidateSubmitResults(req.Operations, reply); err != nil {
			return nil, status.Error(codes.DataLoss, "invalid provider reply after submission")
		}
		reply = proto.CloneOf(reply)
		reply.Results = slices.DeleteFunc(reply.Results, noWrite)
	}
	return reply, nil
}

func (s *boundFulfillment) GetStatus(ctx context.Context, req *pluginv1.GetStatusRequest) (*pluginv1.GetStatusResponse, error) {
	if err := s.check(req.GetCapabilityId(), usesResults(req.GetOperations())); err != nil {
		return nil, err
	}
	return s.server.GetStatus(ctx, req)
}

func usesResults(ops []*pluginv1.FulfillmentOperation) bool {
	for _, op := range ops {
		if fulfillment.UsesResults(op.GetJob()) {
			return true
		}
	}
	return false
}
