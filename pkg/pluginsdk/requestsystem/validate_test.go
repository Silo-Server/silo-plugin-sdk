package requestsystem_test

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/requestsystem"
)

// check runs validate on a copy of valid changed by each case. An empty want
// means the case must pass.
func check[M proto.Message](t *testing.T, valid M, validate func(M) error, cases map[string]struct {
	change func(M)
	want   string
}) {
	t.Helper()
	if err := validate(valid); err != nil {
		t.Fatalf("valid message: %v", err)
	}
	for name, tc := range cases {
		message := proto.Clone(valid).(M)
		tc.change(message)
		err := validate(message)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: got %v, want %q", name, err, tc.want)
		}
	}
}

type cases[M proto.Message] = map[string]struct {
	change func(M)
	want   string
}

func TestOpenPhase(t *testing.T) {
	open := map[v1.RequestPhase]bool{
		v1.RequestPhase_REQUEST_PHASE_WAITING:   true,
		v1.RequestPhase_REQUEST_PHASE_WORKING:   true,
		v1.RequestPhase_REQUEST_PHASE_ATTENTION: true,
	}
	for value := range v1.RequestPhase_name {
		phase := v1.RequestPhase(value)
		if got := requestsystem.OpenPhase(phase); got != open[phase] {
			t.Errorf("OpenPhase(%s) = %v", phase, got)
		}
	}
}

func TestValidatePermissionKey(t *testing.T) {
	for key, ok := range map[string]bool{
		"request": true, "request.4k": true, "request.approve": true,
		"vote": true, "a-b_c.1": true, "requests.extra": true, strings.Repeat("a", 64): true,
		"": false, "Vote": false, "a b": false, "request.anime": false, strings.Repeat("a", 65): false,
	} {
		if err := requestsystem.ValidatePermissionKey(key); (err == nil) != ok {
			t.Errorf("ValidatePermissionKey(%q) = %v, want ok %v", key, err, ok)
		}
	}
}

func TestValidateDescription(t *testing.T) {
	valid := &v1.DescribeRequestSystemResponse{
		MediaTypes: []string{"movie"}, Ready: true,
		Permissions: []*v1.RequestPermission{{Key: "request", Name: "Request"}},
	}
	type d = *v1.DescribeRequestSystemResponse
	check(t, valid, requestsystem.ValidateDescription, cases[d]{
		"no media types": {func(m d) { m.MediaTypes = nil }, "media type"},
		"another type": {func(m d) {
			m.MediaTypes, m.MediaTypeNames = []string{"movie", "music"}, map[string]string{"music": "Music"}
		}, ""},
		"type, no name":     {func(m d) { m.MediaTypes = []string{"audiobook"} }, "needs a name"},
		"name, no type":     {func(m d) { m.MediaTypeNames = map[string]string{"music": "Music"} }, "not declared"},
		"type with a colon": {func(m d) { m.MediaTypes = []string{"music:album"} }, "invalid media type"},
		"every type":        {func(m d) { m.MediaTypes = []string{"all"} }, "invalid media type"},
		"duplicate type":    {func(m d) { m.MediaTypes = []string{"movie", "movie"} }, "duplicate media type"},
		"duplicate key":     {func(m d) { m.Permissions = append(m.Permissions, m.Permissions[0]) }, "duplicate"},
		"reserved key":      {func(m d) { m.Permissions[0].Key = "request.mine" }, "reserved"},
		"no name":           {func(m d) { m.Permissions[0].Name = " " }, "name is required"},
		"long name":         {func(m d) { m.Permissions[0].Name = strings.Repeat("é", 121) }, "longer than"},
		"name at the limit": {func(m d) { m.Permissions[0].Name = strings.Repeat("é", 120) }, ""},
		"name line break":   {func(m d) { m.Permissions[0].Name = "a\nb" }, "line break"},
		"undescribed media": {func(m d) { m.Permissions[0].MediaTypes = []string{"series"} }, "media type"},
		"not ready, silent": {func(m d) { m.Ready = false }, "problem is required"},
		"not ready":         {func(m d) { m.Ready, m.Problem = false, "Add a server." }, ""},
	})
}

func TestValidateActionResponse(t *testing.T) {
	valid := &v1.RequestActionResponse{Result: &v1.RequestActionResponse_Form{Form: &v1.RequestForm{
		Title: "Request", Fields: []*v1.RequestField{{
			Id: "quality", Type: "select", Label: "Quality",
			Options:      []*v1.RequestFieldOption{{Value: "hd", Label: "HD"}},
			DefaultValue: structpb.NewStringValue("hd"),
		}},
	}}}
	type r = *v1.RequestActionResponse
	field := func(m r) *v1.RequestField { return m.GetForm().Fields[0] }
	check(t, valid, requestsystem.ValidateActionResponse, cases[r]{
		"no result":       {func(m r) { m.Result = nil }, "no result"},
		"duplicate field": {func(m r) { f := m.GetForm(); f.Fields = append(f.Fields, f.Fields[0]) }, "duplicate field"},
		"no options":      {func(m r) { field(m).Options, field(m).DefaultValue = nil, nil }, "needs options"},
		"stray default":   {func(m r) { field(m).DefaultValue = structpb.NewStringValue("uhd") }, "default"},
		"null default":    {func(m r) { field(m).DefaultValue = structpb.NewNullValue() }, ""},
		"newer type":      {func(m r) { field(m).Type, field(m).DefaultValue = "date", nil }, ""},
		"bad option key":  {func(m r) { field(m).Options[0].Permission = "request.x" }, "reserved"},
		"long help":       {func(m r) { field(m).Help = strings.Repeat("a", 501) }, "longer than"},
		"toggle default":  {func(m r) { field(m).Type, field(m).Options = "toggle", nil }, "true or false"},
		"silent refusal": {func(m r) {
			m.Result = &v1.RequestActionResponse_Refused{Refused: &v1.RequestRefused{Code: "closed"}}
		}, "refusal message"},
		"empty invalid": {func(m r) { m.Result = &v1.RequestActionResponse_Invalid{Invalid: &v1.RequestInvalid{}} }, "field errors"},
		"empty stale":   {func(m r) { m.Result = &v1.RequestActionResponse_Stale{Stale: &v1.RequestStale{}} }, "stale record id"},
		"done":          {func(m r) { m.Result = &v1.RequestActionResponse_Done{Done: &v1.RequestDone{RecordIds: []string{"1"}}} }, ""},
		"empty done id": {func(m r) { m.Result = &v1.RequestActionResponse_Done{Done: &v1.RequestDone{RecordIds: []string{""}}} }, "record id"},
	})
}

func TestValidateRecordWrite(t *testing.T) {
	valid := &v1.RequestRecordWrite{Write: &v1.RequestRecordWrite_Create{Create: &v1.RequestRecord{
		Title:   &v1.RequestTitle{MediaType: "series", Name: "Show", ExternalIds: map[string]string{"tvdb": "1"}},
		Seasons: []int32{0, 1}, Permissions: []string{"request"},
		Phase:   v1.RequestPhase_REQUEST_PHASE_WAITING,
		Parts:   []*v1.RequestPart{{Label: "Season 1", Phase: v1.RequestPhase_REQUEST_PHASE_WORKING, Done: 1, Total: 2}},
		Actions: []*v1.RequestAction{{Id: "vote", Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_OTHER, Label: "Vote", Permission: "vote"}},
	}}}
	type w = *v1.RequestRecordWrite
	record := func(m w) *v1.RequestRecord { return m.GetCreate() }
	check(t, valid, requestsystem.ValidateRecordWrite, cases[w]{
		"empty write":       {func(m w) { m.Write = nil }, "no create"},
		"host field":        {func(m w) { record(m).AccountId = "7" }, "host's fields"},
		"host origin":       {func(m w) { record(m).Origin = "watchlist" }, "host's fields"},
		"failed while open": {func(m w) { record(m).Failed = true }, "ended"},
		"failed":            {func(m w) { record(m).Phase = v1.RequestPhase_REQUEST_PHASE_ENDED; record(m).Failed = true }, ""},
		"no external id":    {func(m w) { record(m).Title.ExternalIds = nil }, "external id"},
		"movie seasons":     {func(m w) { record(m).Title.MediaType = "movie" }, "only a series"},
		"duplicate season":  {func(m w) { record(m).Seasons = []int32{1, 1} }, "duplicate season"},
		"no phase":          {func(m w) { record(m).Phase = 0 }, "phase"},
		"unknown phase":     {func(m w) { record(m).Phase = 99 }, "phase"},
		"progress":          {func(m w) { record(m).Parts[0].Done = 3 }, "progress"},
		"unknown total":     {func(m w) { record(m).Parts[0].Done, record(m).Parts[0].Total = 3, 0 }, ""},
		"other, no key":     {func(m w) { record(m).Actions[0].Permission = "" }, "must name a permission"},
		"other, no label":   {func(m w) { record(m).Actions[0].Label = "" }, "label is required"},
		"client's label": {func(m w) {
			record(m).Actions[0] = &v1.RequestAction{Id: "a", Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_APPROVE}
		}, ""},
		"no action kind":  {func(m w) { record(m).Actions[0].Kind = 0 }, "kind"},
		"duplicate key":   {func(m w) { record(m).UniqueKeys = []string{"a", "a"} }, "unique key"},
		"data at limit":   {func(m w) { record(m).Data = make([]byte, 64<<10) }, ""},
		"data over limit": {func(m w) { record(m).Data = make([]byte, 64<<10+1) }, "larger than"},
		"update": {func(m w) {
			r := record(m)
			r.Id, r.Revision, r.AccountId = "1", 2, "7"
			m.Write = &v1.RequestRecordWrite_Update{Update: r}
		}, ""},
		"update, no revision": {func(m w) {
			r := record(m)
			r.Id = "1"
			m.Write = &v1.RequestRecordWrite_Update{Update: r}
		}, "revision"},
		"delete": {func(m w) {
			m.Write = &v1.RequestRecordWrite_Delete{Delete: &v1.RequestRecordRef{Id: "1", Revision: 1}}
		}, ""},
		"delete, no id": {func(m w) {
			m.Write = &v1.RequestRecordWrite_Delete{Delete: &v1.RequestRecordRef{Revision: 1}}
		}, "record id"},
	})
}

func TestValidateFoundTitles(t *testing.T) {
	valid := &v1.FindRequestTitlesResponse{NextPageToken: "2", Titles: []*v1.RequestTitleMatch{{
		Title:       &v1.RequestTitle{MediaType: "music", ExternalIds: map[string]string{"musicbrainz": "a1"}, Name: "Album", Creator: "Artist"},
		Description: "Ten songs.", ImageUrl: "https://example.com/a.jpg", ContentRating: "PG",
	}}}
	type f = *v1.FindRequestTitlesResponse
	validate := func(m f) error { return requestsystem.ValidateFoundTitles("music", m) }
	check(t, valid, validate, cases[f]{
		"nothing found":    {func(m f) { m.Titles = nil }, ""},
		"only the title":   {func(m f) { m.Titles[0] = &v1.RequestTitleMatch{Title: m.Titles[0].Title} }, ""},
		"no title":         {func(m f) { m.Titles[0].Title = nil }, "invalid media type"},
		"another type":     {func(m f) { m.Titles[0].Title.MediaType = "book" }, `"book" in an answer about "music"`},
		"no id":            {func(m f) { m.Titles[0].Title.ExternalIds = nil }, "external id"},
		"creator break":    {func(m f) { m.Titles[0].Title.Creator = "a\nb" }, "line break"},
		"image port":       {func(m f) { m.Titles[0].ImageUrl = "https://example.com:8443/a.jpg" }, ""},
		"no image host":    {func(m f) { m.Titles[0].ImageUrl = "https://:443/a.jpg" }, "https"},
		"plain http image": {func(m f) { m.Titles[0].ImageUrl = "http://example.com/a.jpg" }, "https"},
		"script image":     {func(m f) { m.Titles[0].ImageUrl = "javascript:alert(1)" }, "https"},
		"image sign-in":    {func(m f) { m.Titles[0].ImageUrl = "https://me:pass@example.com/a.jpg" }, "https"},
		"too many": {func(m f) {
			for len(m.Titles) <= requestsystem.MaxFoundTitles {
				m.Titles = append(m.Titles, m.Titles[0])
			}
		}, "more than 50"},
	})
}

func TestValidateNotification(t *testing.T) {
	valid := &v1.NotifyRequestRequest{RecordId: "1", Audience: "approvers", Kind: "submitted", Text: "New", DedupeKey: "k"}
	type n = *v1.NotifyRequestRequest
	check(t, valid, requestsystem.ValidateNotification, cases[n]{
		"audience":  {func(m n) { m.Audience = "everyone" }, "audience"},
		"kind":      {func(m n) { m.Kind = "ready" }, "kind"},
		"no text":   {func(m n) { m.Text = "" }, "text is required"},
		"no dedupe": {func(m n) { m.DedupeKey = "" }, "dedupe key"},
	})
}

func TestValidateRules(t *testing.T) {
	server := func() *v1.RequestField {
		return &v1.RequestField{Id: "server", Type: "select", Label: "Server", Options: []*v1.RequestFieldOption{{Value: "main", Label: "Radarr"}}}
	}
	check(t, &v1.RequestRuleFormResponse{Form: &v1.RequestForm{Fields: []*v1.RequestField{server()}}}, requestsystem.ValidateRuleForm,
		cases[*v1.RequestRuleFormResponse]{
			"field error":         {func(r *v1.RequestRuleFormResponse) { r.FieldErrors = map[string]string{"server": "Choose a server."} }, ""},
			"empty field error":   {func(r *v1.RequestRuleFormResponse) { r.FieldErrors = map[string]string{"server": ""} }, "field error is required"},
			"no fields":           {func(r *v1.RequestRuleFormResponse) { r.Form = nil }, "needs a field"},
			"duplicate field ids": {func(r *v1.RequestRuleFormResponse) { r.Form.Fields = append(r.Form.Fields, server()) }, "duplicate field id"},
		})
	check(t, &v1.DescribeRequestRulesResponse{
		Rules:    []*v1.RequestRuleSummary{{Summary: "Anime Sonarr"}, {Problem: "The server was removed."}},
		Outcomes: []*v1.RequestRuleOutcome{{Label: "Standard", Detail: "Anime Sonarr", RuleId: "a"}},
	}, func(r *v1.DescribeRequestRulesResponse) error { return requestsystem.ValidateRuleDescriptions(2, r) },
		cases[*v1.DescribeRequestRulesResponse]{
			"a rule left out":  {func(r *v1.DescribeRequestRulesResponse) { r.Rules = r.Rules[:1] }, "1 rules described, want 2"},
			"long summary":     {func(r *v1.DescribeRequestRulesResponse) { r.Rules[0].Summary = strings.Repeat("a", 501) }, "longer than 500"},
			"two-line summary": {func(r *v1.DescribeRequestRulesResponse) { r.Rules[0].Summary = "Anime\nNo 4K" }, "rule summary"},
			"unnamed outcome":  {func(r *v1.DescribeRequestRulesResponse) { r.Outcomes[0].Label = "" }, "outcome label is required"},
		})
}
