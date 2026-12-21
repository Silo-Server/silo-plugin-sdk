package fulfillment_test

import (
	"testing"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/fulfillment"
	"google.golang.org/protobuf/proto"
)

func TestFileEvidence(t *testing.T) {
	host := &v1.FulfillmentHost{Evidence: []string{"height", "audio_language", "edition", "dynamic_range", "media.codec"}}
	file := fulfillment.FileEvidence{Height: 4320, AudioLanguages: []string{"ja", "fr"}, Edition: "extended", DynamicRange: "hdr", Properties: map[string]string{"media.codec": "av1"}}
	all := &v1.FulfillmentAttributes{Height: 4320, AudioLanguage: "fr", Edition: "extended", DynamicRange: "hdr", Properties: map[string]string{"media.codec": "av1"}}
	if err := fulfillment.CheckEvidence(host, all); err != nil || !fulfillment.MatchesFile(all, file) {
		t.Fatalf("exact file: %v", err)
	}
	for i, key := range host.Evidence {
		partial := proto.CloneOf(host)
		partial.Evidence = append(partial.Evidence[:i], partial.Evidence[i+1:]...)
		if fulfillment.CheckEvidence(partial, all) == nil {
			t.Errorf("accepted unsupported %s", key)
		}
	}
	for _, other := range []fulfillment.FileEvidence{
		{Height: 4320, AudioLanguages: []string{"ja"}, Edition: "extended", DynamicRange: "hdr", Properties: file.Properties},
		{Height: 1080, AudioLanguages: []string{"fr"}, Edition: "extended", DynamicRange: "hdr", Properties: file.Properties},
		{Height: 4320, AudioLanguages: file.AudioLanguages, Edition: "extended", DynamicRange: "hdr"},
	} {
		if fulfillment.MatchesFile(all, other) {
			t.Fatal("combined evidence from different files")
		}
	}
	standard := &v1.FulfillmentAttributes{MaxHeight: 2159}
	for _, height := range []int32{0, 1080, 2159, 2160, 4320} {
		f := fulfillment.FileEvidence{Height: height}
		if !fulfillment.MatchesFile(nil, f) || fulfillment.MatchesFile(standard, f) != (height > 0 && height < 2160) {
			t.Errorf("unrestricted and capped requests at %dp", height)
		}
	}
	for _, a := range []*v1.FulfillmentAttributes{
		{Height: 2160, MaxHeight: 1080}, {MaxHeight: -1}, {Properties: map[string]string{"height": "1080"}},
	} {
		if fulfillment.CheckEvidence(host, a) == nil || fulfillment.MatchesFile(a, file) {
			t.Error("invalid constraints accepted")
		}
	}
}

func TestBindResultThroughPlan(t *testing.T) {
	host := &v1.FulfillmentHost{Evidence: []string{"audio_language", "height"}}
	v := &v1.FulfillmentVariant{Id: "route", ResultId: "dub", Label: "French", Requestable: true, Attributes: &v1.FulfillmentAttributes{Height: 1080, AudioLanguage: "fr"}}
	d := &v1.DescribeConnectionResponse{MediaTypes: []string{"movie"}, Variants: []*v1.FulfillmentVariant{v}}
	if err := fulfillment.ValidateDescriptionForHost(host, d); err != nil {
		t.Fatal(err)
	}
	if fulfillment.ValidateDescriptionForHost(nil, d) == nil {
		t.Fatal("offered a bound result to an older host")
	}
	a := &v1.FulfillmentAction{Id: "selected", ConnectionId: "movies", Required: true}
	if err := fulfillment.BindAction(a, v); err != nil {
		t.Fatal(err)
	}
	req := &v1.PlanRequest{Host: host, Actions: []*v1.FulfillmentAction{a}, Connections: []*v1.RouterConnection{{Id: "movies"}}}
	j := fulfillment.SingleJob(a, v)
	plan := &v1.PlanResponse{Jobs: []*v1.FulfillmentJob{j}}
	if err := fulfillment.ValidatePlan(req, plan); err != nil {
		t.Fatal(err)
	}
	v.Attributes.AudioLanguage = "ja"
	if fulfillment.BindAction(a, v) == nil || a.Attributes.AudioLanguage != "fr" || j.Attributes.AudioLanguage != "fr" {
		t.Fatal("a new offer rewrote saved intent")
	}
	j.Attributes.AudioLanguage = ""
	if fulfillment.ValidatePlan(req, plan) == nil {
		t.Fatal("silent loss of requested audio")
	}
	j.Attributes.AudioLanguage = "fr"
	j.ResultId = "original"
	if fulfillment.ValidatePlan(req, plan) == nil {
		t.Fatal("job changed result")
	}
	alias := proto.CloneOf(v)
	alias.Id = "other"
	alias.Attributes.AudioLanguage = "fr"
	d.Variants = append(d.Variants, alias)
	if fulfillment.ValidateDescriptionForHost(host, d) == nil {
		t.Fatal("conflicting results share one identity")
	}
	req.Actions = append(req.Actions, &v1.FulfillmentAction{Id: "second", ConnectionId: "movies", VariantId: "other", ResultId: "dub", Attributes: v.Attributes})
	j.ResultId = "dub"
	plan.Jobs = append(plan.Jobs, fulfillment.SingleJob(req.Actions[1], v))
	plan.Jobs[1].VariantId = "other"
	if fulfillment.ValidatePlan(req, plan) == nil {
		t.Fatal("conflicting job requirements share one result")
	}
}

func TestFieldRoles(t *testing.T) {
	d := &v1.DescribeConnectionResponse{
		MediaTypes: []string{"movie"}, Variants: []*v1.FulfillmentVariant{{Id: "order", ResultId: "order"}},
		RequesterFields: []*v1.AdminFormField{{Key: "preset", Control: v1.AdminFormControl_ADMIN_FORM_CONTROL_SELECT}},
		RouteFields: []*v1.AdminFormField{
			{Key: "where", Control: v1.AdminFormControl_ADMIN_FORM_CONTROL_TEXT},
			{Key: "desk", Control: v1.AdminFormControl_ADMIN_FORM_CONTROL_TEXT},
		},
		FieldRoles: map[string]string{"preset": "profile", "where": "folder", "desk": "library.branch"},
	}
	if err := fulfillment.ValidateDescriptionForHost(&v1.FulfillmentHost{}, d); err != nil {
		t.Fatal(err)
	}
	d.FieldRoles["other"] = "profile"
	if fulfillment.ValidateDescription(d) == nil {
		t.Fatal("gave a role to a missing field")
	}
}

func TestProviderDefinedResult(t *testing.T) {
	// A host and a library plugin agree on a catalog fact without any
	// resolution, download profile or remote service.
	host := &v1.FulfillmentHost{Evidence: []string{"library.reading"}}
	offer := &v1.FulfillmentVariant{
		Id: "local", ResultId: "full-cast", Label: "Full cast", Requestable: true,
		Attributes: &v1.FulfillmentAttributes{Properties: map[string]string{"library.reading": "ensemble"}},
	}
	desc := &v1.DescribeConnectionResponse{
		MediaTypes: []string{"audiobook"}, RequiredIds: []string{"isbn"}, Variants: []*v1.FulfillmentVariant{offer},
	}
	if err := fulfillment.ValidateDescriptionForHost(host, desc); err != nil {
		t.Fatal(err)
	}
	a := &v1.FulfillmentAction{Id: "pick", ConnectionId: "branch", Required: true}
	if err := fulfillment.BindAction(a, offer); err != nil {
		t.Fatal(err)
	}
	request := &v1.RequestDescriptor{MediaType: "audiobook", ExternalIds: map[string]string{"isbn": "sample"}}
	conns := []*v1.RouterConnection{{Id: "branch"}}
	job := fulfillment.SingleJob(a, offer)
	plan := &v1.PlanRequest{Host: host, CapabilityId: "library", Connections: conns, Request: request, Actions: []*v1.FulfillmentAction{a}}
	if err := fulfillment.ValidatePlan(plan, &v1.PlanResponse{Jobs: []*v1.FulfillmentJob{job}}); err != nil {
		t.Fatal(err)
	}
	op := &v1.FulfillmentOperation{TargetId: "target", OperationKey: "ticket", Job: job}
	if err := fulfillment.ValidateSubmission(&v1.SubmitRequest{
		Host: host, CapabilityId: "library", RequestId: "title", PlanRevision: 1,
		Request: request, Connections: conns, Operations: []*v1.FulfillmentOperation{op},
	}); err != nil {
		t.Fatal(err)
	}
	if fulfillment.MatchesFile(job.Attributes, fulfillment.FileEvidence{}) ||
		!fulfillment.MatchesFile(job.Attributes, fulfillment.FileEvidence{Properties: map[string]string{"library.reading": "ensemble"}}) {
		t.Fatal("the plugin's only required fact must decide delivery")
	}
}

func TestUnrestrictedAliases(t *testing.T) {
	any := &v1.FulfillmentVariant{Id: "manual", ResultId: "any"}
	alias := &v1.FulfillmentVariant{Id: "local", ResultId: "any", Attributes: &v1.FulfillmentAttributes{}}
	d := &v1.DescribeConnectionResponse{MediaTypes: []string{"movie"}, Variants: []*v1.FulfillmentVariant{any, alias}}
	if err := fulfillment.ValidateDescriptionForHost(&v1.FulfillmentHost{}, d); err != nil {
		t.Fatal(err)
	}
	a := &v1.FulfillmentAction{Id: "pick"}
	if err := fulfillment.BindAction(a, any); err != nil {
		t.Fatal(err)
	}
	any.Attributes = alias.Attributes
	if err := fulfillment.BindAction(a, any); err != nil {
		t.Fatal(err)
	}
	any.Attributes.ProtoReflect().SetUnknown([]byte{0x78, 1})
	if fulfillment.EqualRequirements(a.Attributes, any.Attributes) {
		t.Fatal("unknown constraint treated as unrestricted")
	}
}

func TestSubmissionKeepsDistinctOrders(t *testing.T) {
	order := func(key, lang string) *v1.FulfillmentOperation {
		return &v1.FulfillmentOperation{TargetId: key, OperationKey: key, Job: &v1.FulfillmentJob{Key: key, ConnectionId: "desk", ActionIds: []string{key}, VariantId: key, ResultId: lang, Attributes: &v1.FulfillmentAttributes{AudioLanguage: lang}}}
	}
	r := &v1.SubmitRequest{Host: &v1.FulfillmentHost{Evidence: []string{"audio_language"}}, CapabilityId: "desk", RequestId: "title", PlanRevision: 1, Request: &v1.RequestDescriptor{MediaType: "movie"}, Connections: []*v1.RouterConnection{{Id: "desk"}}, Operations: []*v1.FulfillmentOperation{order("first", "fr"), order("second", "ja")}}
	if err := fulfillment.ValidateSubmission(r); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*v1.FulfillmentOperation){
		"repeated key":        func(op *v1.FulfillmentOperation) { op.OperationKey = "first" },
		"known external ID":   func(op *v1.FulfillmentOperation) { op.ExternalId = "already-accepted" },
		"ambiguous result":    func(op *v1.FulfillmentOperation) { op.Job.ResultId = "fr" },
		"repeated target":     func(op *v1.FulfillmentOperation) { op.TargetId = "first" },
		"unlisted connection": func(op *v1.FulfillmentOperation) { op.Job.ConnectionId = "other" },
	} {
		q := proto.CloneOf(r)
		edit(q.Operations[1])
		if fulfillment.ValidateSubmission(q) == nil {
			t.Errorf("accepted %s", name)
		}
	}
}
