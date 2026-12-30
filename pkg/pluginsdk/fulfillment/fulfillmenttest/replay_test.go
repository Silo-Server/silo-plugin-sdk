package fulfillmenttest

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/grpc"
)

type replayProvider struct {
	v1.RequestFulfillmentClient
	*upstream
	restarted, lookedUp bool
}

type upstream struct {
	writes, submits, lookups atomic.Int32
	secondCall               chan struct{}

	doublePost, changedID, writeOnLookup, lost, forgetAfterRestart bool
}

func (p *upstream) fixture() ReplayFixture {
	return ReplayFixture{
		Writes:         func() int { return int(p.writes.Load()) },
		WritesPerOrder: 2,
		Restart: func() (v1.RequestFulfillmentClient, error) {
			return &replayProvider{upstream: p, restarted: true}, nil
		},
	}
}

func observation(op *v1.FulfillmentOperation) *v1.FulfillmentResult {
	return &v1.FulfillmentResult{
		TargetId: op.TargetId, ExternalId: "original", Status: "queued",
		OwnerBinding: op.Job.Recovery.OwnerBinding, Outcome: v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED,
	}
}

func (p *replayProvider) Submit(_ context.Context, req *v1.SubmitRequest, _ ...grpc.CallOption) (*v1.SubmitResponse, error) {
	n := p.submits.Add(1)
	if p.secondCall != nil {
		switch n {
		case 1:
			select {
			case <-p.secondCall:
			case <-time.After(2 * time.Second):
				return nil, context.DeadlineExceeded
			}
		case 2:
			close(p.secondCall)
		}
	}
	if n == 1 {
		p.writes.Add(2) // Enable monitoring and request the search.
	} else if p.doublePost || (p.restarted && !p.lookedUp && p.forgetAfterRestart) {
		p.writes.Add(1)
	}
	if p.lost {
		return nil, context.DeadlineExceeded
	}
	r := observation(req.Operations[0])
	if n > 1 && p.changedID {
		r.ExternalId = "replacement"
	}
	return &v1.SubmitResponse{Results: []*v1.FulfillmentResult{r}}, nil
}

func (p *replayProvider) GetStatus(_ context.Context, req *v1.GetStatusRequest, _ ...grpc.CallOption) (*v1.GetStatusResponse, error) {
	p.lookups.Add(1)
	if !p.restarted {
		return nil, context.Canceled
	}
	p.lookedUp = true
	if p.writeOnLookup {
		p.writes.Add(1)
	}
	return &v1.GetStatusResponse{Results: []*v1.FulfillmentResult{observation(req.Operations[0])}}, nil
}

func TestCheckReplay(t *testing.T) {
	job := &v1.FulfillmentJob{
		Key: "job", ActionIds: []string{"a"}, VariantId: "manual", ResultId: "ticket", ConnectionId: "desk",
		Recovery: &v1.FulfillmentRecovery{OwnerBinding: []byte("issuer"), ReplaySafe: true},
	}
	req := &v1.SubmitRequest{
		Host: &v1.FulfillmentHost{}, CapabilityId: "manual", RequestId: "request", PlanRevision: 1,
		Request: &v1.RequestDescriptor{MediaType: "movie"}, Connections: []*v1.RouterConnection{{Id: "desk"}},
		Operations: []*v1.FulfillmentOperation{{Job: job, TargetId: "target", OperationKey: "write"}},
	}
	p := &upstream{secondCall: make(chan struct{})}
	CheckReplay(t, &replayProvider{upstream: p}, req, p.fixture())
	if p.submits.Load() != 3 || p.lookups.Load() != 1 {
		t.Fatal("missing replay or recovery check")
	}
	for name, broken := range map[string]*upstream{
		"repeated search with the same ID": {doublePost: true},
		"different reference":              {changedID: true},
		"write during lookup":              {writeOnLookup: true},
		"lost reply":                       {lost: true},
		"repeated search after restart":    {forgetAfterRestart: true},
	} {
		t.Run(name, func(t *testing.T) {
			if checkReplay(t.Context(), &replayProvider{upstream: broken}, req, broken.fixture()) == nil {
				t.Fatal("unsafe replay passed")
			}
			if !broken.forgetAfterRestart && broken.submits.Load() != 2 {
				t.Fatal("replayed after unconfirmed or unsafe submissions")
			}
		})
	}
	job.Recovery.ReplaySafe = false
	probe := new(upstream)
	if checkReplay(t.Context(), &replayProvider{upstream: probe}, req, probe.fixture()) == nil || probe.submits.Load() != 0 {
		t.Fatal("attempted to replay without an explicit guarantee")
	}
}
