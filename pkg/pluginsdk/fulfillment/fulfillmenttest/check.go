// Package fulfillmenttest exercises request plugins against a connected
// gRPC service. Provide synthetic connections and a controlled upstream.
package fulfillmenttest

import (
	"testing"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/protobuf/proto"
)

// CheckPlan checks a successful request twice against the same upstream
// snapshot. Repeated previews must give the host the same work with stable
// job keys. The caller should independently check that no HTTP writes ran.
func CheckPlan(t testing.TB, client v1.RequestFulfillmentClient, req *v1.PlanRequest) *v1.PlanResponse {
	t.Helper()
	plan := func() *v1.PlanResponse {
		t.Helper()
		p, err := client.Plan(t.Context(), proto.CloneOf(req))
		if err != nil {
			t.Fatalf("Plan: %v", err)
		}
		if err := fulfillment.ValidatePlan(req, p); err != nil {
			t.Fatalf("invalid plugin plan: %v", err)
		}
		return p
	}
	first := plan()
	if !proto.Equal(first, plan()) {
		t.Fatal("the plan changed for identical inputs")
	}
	return first
}
