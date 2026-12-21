package fulfillmenttest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/protobuf/proto"
)

// ReplayFixture observes a controlled upstream across a plugin restart.
// Count every write, including searches, independently of the plugin.
type ReplayFixture struct {
	Writes         func() int
	WritesPerOrder int
	// Restart runs twice, once for lookup and once for replay. Return a new
	// client with the same durable state each time. The caller owns cleanup.
	Restart func() (v1.RequestFulfillmentClient, error)
}

// CheckReplay submits the same fresh operation twice concurrently. Both
// calls must resolve to one order. After a restart, a lookup without the
// reference and a deliberate replay must recover it without more writes.
// Only run against a controlled upstream with an explicit replay guarantee.
func CheckReplay(t testing.TB, client v1.RequestFulfillmentClient, req *v1.SubmitRequest, fixture ReplayFixture) {
	t.Helper()
	if err := checkReplay(t.Context(), client, req, fixture); err != nil {
		t.Fatal(err)
	}
}

func checkReplay(ctx context.Context, client v1.RequestFulfillmentClient, req *v1.SubmitRequest, fixture ReplayFixture) error {
	if len(req.GetOperations()) != 1 || !fulfillment.ReplaySafe(req.Operations[0]) {
		return errors.New("CheckReplay requires one new replay-safe operation")
	}
	if client == nil || fixture.Writes == nil || fixture.WritesPerOrder < 1 || fixture.Restart == nil {
		return errors.New("CheckReplay requires a client, write counter, expected write count and restart function")
	}
	if err := fulfillment.ValidateSubmission(req); err != nil {
		return err
	}
	reference := func(results []*v1.FulfillmentResult) (string, error) {
		if err := fulfillment.ValidateResults(req.Operations, results); err != nil {
			return "", err
		}
		if len(results) != 1 || results[0].ExternalId == "" ||
			(results[0].Outcome != v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED &&
				results[0].Outcome != v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ALREADY_PRESENT) {
			return "", errors.New("expected one confirmed order with an external ID")
		}
		return results[0].ExternalId, nil
	}
	submit := func(c v1.RequestFulfillmentClient) (string, error) {
		response, err := c.Submit(ctx, proto.CloneOf(req))
		if err != nil {
			return "", err
		}
		return reference(response.GetResults())
	}

	before := fixture.Writes()
	var refs [2]string
	var errs [2]error
	var calls sync.WaitGroup
	start := make(chan struct{})
	for i := range refs {
		calls.Go(func() {
			<-start
			refs[i], errs[i] = submit(client)
		})
	}
	close(start)
	calls.Wait()
	for _, err := range errs {
		if err != nil {
			return fmt.Errorf("concurrent Submit: %w", err)
		}
	}
	want := refs[0]
	if refs[1] != want {
		return errors.New("concurrent submissions returned different orders")
	}
	after := fixture.Writes()
	if after-before != fixture.WritesPerOrder {
		return fmt.Errorf("concurrent submissions made %d writes, expected %d", after-before, fixture.WritesPerOrder)
	}
	observer, err := fixture.restart()
	if err != nil {
		return err
	}
	lookup := &v1.GetStatusRequest{
		CapabilityId: req.CapabilityId, RequestId: req.RequestId, Request: req.Request,
		Connections: req.Connections, Operations: req.Operations,
	}
	status, err := observer.GetStatus(ctx, proto.CloneOf(lookup))
	if err != nil {
		return fmt.Errorf("GetStatus: %w", err)
	}
	got, err := reference(status.GetResults())
	if err != nil {
		return fmt.Errorf("GetStatus: %w", err)
	}
	if got != want || fixture.Writes() != after {
		return errors.New("GetStatus changed the order or wrote to the upstream")
	}
	// A lookup could prime a cache and hide a missing durable binding.
	writer, err := fixture.restart()
	if err != nil {
		return err
	}
	got, err = submit(writer)
	if err != nil {
		return fmt.Errorf("repeated Submit: %w", err)
	}
	if got != want || fixture.Writes() != after {
		return errors.New("repeated Submit changed the order or wrote to the upstream")
	}
	return nil
}

func (f ReplayFixture) restart() (v1.RequestFulfillmentClient, error) {
	client, err := f.Restart()
	if err != nil {
		return nil, fmt.Errorf("restart: %w", err)
	}
	if client == nil {
		return nil, errors.New("restart returned no client")
	}
	return client, nil
}
