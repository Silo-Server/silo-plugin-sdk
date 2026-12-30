package fulfillment_test

import (
	"strings"
	"testing"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestPlanCoverage(t *testing.T) {
	r := &v1.PlanRequest{Connections: []*v1.RouterConnection{{Id: "films"}, {Id: "other"}}, Actions: []*v1.FulfillmentAction{
		{Id: "original", VariantId: "ja", ConnectionId: "films", Required: true},
		{Id: "dub", VariantId: "fr"},
	}}
	p := &v1.PlanResponse{Jobs: []*v1.FulfillmentJob{
		{Key: "A", ConnectionId: "films", VariantId: "ja", Attributes: &v1.FulfillmentAttributes{Height: 1080}, ActionIds: []string{"original"}},
		{Key: "B", ConnectionId: "films", VariantId: "fr", Attributes: &v1.FulfillmentAttributes{Height: 1080}, ActionIds: []string{"dub"}},
	}}
	if err := fulfillment.ValidatePlan(r, p); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*v1.PlanResponse){
		"duplicate key":          func(p *v1.PlanResponse) { p.Jobs[1].Key = "A" },
		"unapproved destination": func(p *v1.PlanResponse) { p.Jobs[0].ConnectionId = "other" },
		"unknown destination":    func(p *v1.PlanResponse) { p.Jobs[1].ConnectionId = "unknown" },
		"unknown requirement":    func(p *v1.PlanResponse) { p.Jobs[0].Attributes.ProtoReflect().SetUnknown([]byte{0x78, 1}) },
		"wrong variant":          func(p *v1.PlanResponse) { p.Jobs[0].VariantId = "4k" },
		"duplicate coverage":     func(p *v1.PlanResponse) { p.Jobs[1].ActionIds = []string{"dub", "original"} },
		"unsafe label":           func(p *v1.PlanResponse) { p.Jobs[0].Label = "Unsafe\nlabel" },
		"unrequested action":     func(p *v1.PlanResponse) { p.Jobs[1].ActionIds = []string{"other"} },
		"silent omission":        func(p *v1.PlanResponse) { p.Jobs = p.Jobs[:1] },
		"required omission": func(p *v1.PlanResponse) {
			p.Jobs = p.Jobs[1:]
			p.Omissions = []*v1.FulfillmentOmission{{ActionId: "original", Reason: &v1.FulfillmentDiagnostic{Code: "unsupported"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			q := proto.CloneOf(p)
			edit(q)
			if err := fulfillment.ValidatePlan(r, q); err == nil {
				t.Fatal("unapproved plan")
			}
		})
	}
	p.Jobs = p.Jobs[:1]
	p.Omissions = []*v1.FulfillmentOmission{{ActionId: "dub", Reason: &v1.FulfillmentDiagnostic{Code: "unsupported"}}}
	if err := fulfillment.ValidatePlan(r, p); err != nil {
		t.Fatal(err)
	}
}

func TestConnectionCapabilities(t *testing.T) {
	d := &v1.DescribeConnectionResponse{DisplayName: "Desk", MediaTypes: []string{"movie"}, Variants: []*v1.FulfillmentVariant{{Id: "ticket", Label: "Manual order"}}}
	if err := fulfillment.ValidateDescription(d); err != nil {
		t.Fatal(err)
	}
	d.SuggestedConfig, _ = structpb.NewStruct(map[string]any{"profile": strings.Repeat("x", fulfillment.MaxSettingsBytes)})
	if fulfillment.ValidateDescription(d) == nil {
		t.Fatal("oversized suggestions accepted")
	}
	d.SuggestedConfig = nil
	d.Variants = append(d.Variants, d.Variants[0])
	if fulfillment.ValidateDescription(d) == nil {
		t.Fatal("duplicate variant accepted")
	}
	d.Variants = d.Variants[:1]
	d.RequesterFields = []*v1.AdminFormField{{Key: "api", Label: "Private", Secret: true}}
	if fulfillment.ValidateDescription(d) == nil {
		t.Fatal("secret requester control accepted")
	}
}

func TestOnlyExpectedObservations(t *testing.T) {
	ops := []*v1.FulfillmentOperation{{TargetId: "t1"}, {TargetId: "t2"}}
	r := &v1.FulfillmentResult{TargetId: "t1", Outcome: v1.FulfillmentOutcome_FULFILLMENT_OUTCOME_ACCEPTED, Status: "downloading"}
	if err := fulfillment.ValidateResults(ops, []*v1.FulfillmentResult{r}); err != nil {
		t.Fatal(err)
	}
	if fulfillment.ValidateResults(ops, []*v1.FulfillmentResult{r, r}) == nil {
		t.Fatal("duplicate observation")
	}
	r.Progress = &v1.DownloadProgress{Phase: "downloading", BytesTotal: 2, BytesLeft: 3}
	if fulfillment.ValidateResults(ops, []*v1.FulfillmentResult{r}) == nil {
		t.Fatal("impossible progress")
	}
	r.Progress = nil
	r.TargetId = "t3"
	if fulfillment.ValidateResults(ops, []*v1.FulfillmentResult{r}) == nil {
		t.Fatal("foreign target")
	}
}

func TestOptionalOwnerOmission(t *testing.T) {
	r := &v1.PlanRequest{Actions: []*v1.FulfillmentAction{{Id: "dub"}}}
	response := &v1.PlanResponse{Omissions: []*v1.FulfillmentOmission{{ActionId: "dub", Reason: &v1.FulfillmentDiagnostic{Code: "unavailable"}}}}
	if err := fulfillment.ValidatePlanGroup(r, response); err != nil {
		t.Fatal(err)
	}
	if err := fulfillment.ValidatePlan(r, response); err == nil {
		t.Fatal("empty overall plan succeeded")
	}
	if err := fulfillment.ValidatePlanGroup(r, nil); err == nil {
		t.Fatal("silent omission")
	}
	r.Actions[0].Required = true
	if err := fulfillment.ValidatePlanGroup(r, response); err == nil {
		t.Fatal("required omission")
	}
}

func TestChoiceDomains(t *testing.T) {
	f := &v1.AdminFormField{Key: "profile", Label: "Quality", Control: v1.AdminFormControl_ADMIN_FORM_CONTROL_SELECT, Options: []*v1.AdminFormOption{{Value: "1", Label: "HD"}}, DefaultValue: structpb.NewStringValue("1")}
	d := &v1.DescribeConnectionResponse{DisplayName: "Test", MediaTypes: []string{"movie"}, Variants: []*v1.FulfillmentVariant{{Id: "one"}}, RequesterFields: []*v1.AdminFormField{f}, ApproverFields: []*v1.AdminFormField{f}}
	if err := fulfillment.ValidateDescription(d); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*v1.AdminFormField){
		"numeric default":         func(f *v1.AdminFormField) { f.DefaultValue = structpb.NewNumberValue(1) },
		"unlisted default":        func(f *v1.AdminFormField) { f.DefaultValue = structpb.NewStringValue("2") },
		"default without options": func(f *v1.AdminFormField) { f.Options = nil },
		"duplicate": func(f *v1.AdminFormField) {
			f.Options = append(f.Options, &v1.AdminFormOption{Value: "1", Label: "SD"})
		},
		"unsafe label": func(f *v1.AdminFormField) { f.Options[0].Label = "first\nsecond" },
		"free text":    func(f *v1.AdminFormField) { f.Control = v1.AdminFormControl_ADMIN_FORM_CONTROL_TEXT },
	} {
		t.Run(name, func(t *testing.T) {
			c := proto.CloneOf(d)
			edit(c.ApproverFields[0])
			if fulfillment.ValidateDescription(c) == nil {
				t.Fatal("invalid approver choice accepted")
			}
			c.RequesterFields, c.ApproverFields = c.ApproverFields, c.RequesterFields
			if fulfillment.ValidateDescription(c) == nil {
				t.Fatal("invalid requester choice accepted")
			}
		})
	}
}
