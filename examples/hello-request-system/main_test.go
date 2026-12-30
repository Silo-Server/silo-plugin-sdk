package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/requestsystem"
)

// silo stands in for the host: it keeps records, wants approval for dubbed
// versions and holds unique keys.
type silo struct {
	t       *testing.T
	records []*v1.RequestRecord
	facts   *v1.LibraryTitleFacts
	hidden  bool // the movie is in a library the person cannot open
	acting  v1.RequestActionKind
	problem v1.RequestCommitProblemCode // stands in the way of every commit
}

func (s *silo) GetRecords(_ context.Context, ids []string) (out []*v1.RequestRecord, _ error) {
	for _, record := range s.records {
		if slices.Contains(ids, record.GetId()) {
			out = append(out, proto.CloneOf(record))
		}
	}
	return out, nil
}

func (s *silo) FindRecordsByTitle(ctx context.Context, _ *v1.RequestTitle, _ bool) ([]*v1.RequestRecord, error) {
	var ids []string
	for _, record := range s.records {
		ids = append(ids, record.GetId())
	}
	return s.GetRecords(ctx, ids)
}

func (s *silo) LibraryFacts(context.Context, []*v1.RequestTitle) ([]*v1.LibraryTitleFacts, error) {
	return []*v1.LibraryTitleFacts{s.facts}, nil
}

func (s *silo) LibraryFactsFor(_ context.Context, account, profile string, _ []*v1.RequestTitle) ([]*v1.LibraryTitleFacts, error) {
	if account != "7" || profile != "kid" {
		s.t.Fatalf("asked for %s/%s", account, profile)
	}
	if s.hidden {
		return []*v1.LibraryTitleFacts{{}}, nil
	}
	return []*v1.LibraryTitleFacts{{Present: s.facts.GetPresent(), Files: s.facts.GetFiles()}}, nil
}

func (s *silo) Commit(_ context.Context, writes []*v1.RequestRecordWrite, token string) ([]*v1.RequestRecord, *v1.RequestCommitProblem, error) {
	if err := requestsystem.ValidateRecordWrite(writes[0]); err != nil {
		s.t.Fatal(err)
	}
	if s.problem != 0 {
		return nil, &v1.RequestCommitProblem{Code: s.problem}, nil
	}
	if record := proto.CloneOf(writes[0].GetCreate()); record != nil {
		for _, other := range s.records {
			if requestsystem.OpenPhase(other.GetPhase()) && slices.Equal(other.GetUniqueKeys(), record.GetUniqueKeys()) {
				return nil, &v1.RequestCommitProblem{Code: v1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_DUPLICATE}, nil
			}
		}
		record.Id, record.Revision, record.Approval = strconv.Itoa(len(s.records)+1), 1, v1.RequestApproval_REQUEST_APPROVAL_NOT_NEEDED
		record.AccountId, record.ProfileId = "7", "kid"
		if len(record.GetPermissions()) > 0 {
			record.Approval = v1.RequestApproval_REQUEST_APPROVAL_PENDING
		}
		s.records = append(s.records, record)
		return []*v1.RequestRecord{record}, nil, nil
	}
	record := proto.CloneOf(writes[0].GetUpdate())
	record.Revision++
	if token != "" && s.acting == v1.RequestActionKind_REQUEST_ACTION_KIND_APPROVE {
		record.Approval = v1.RequestApproval_REQUEST_APPROVAL_GRANTED
	}
	n, _ := strconv.Atoi(record.GetId())
	s.records[n-1] = record
	return []*v1.RequestRecord{record}, nil, nil
}

func TestShoppingList(t *testing.T) {
	ctx := t.Context()
	s := &silo{t: t, facts: &v1.LibraryTitleFacts{}}
	l := &list{host: func() host { return s }}
	// The longest name a host may send has to fit in every answer.
	longest := strings.Repeat("a", requestsystem.MaxTextRunes)
	movie := &v1.RequestTitle{MediaType: "movie", ExternalIds: map[string]string{"tmdb": "10378"}, Name: longest, Year: 2008}

	description, err := l.Describe(ctx, nil)
	if err == nil {
		err = requestsystem.ValidateDescription(description)
	}
	if err != nil {
		t.Fatal(err)
	}
	act := func(req *v1.RequestActionRequest) *v1.RequestActionResponse {
		t.Helper()
		s.acting, req.ActToken, req.Interactive = req.GetKind(), "token", true
		response, err := l.Act(ctx, req)
		if err == nil {
			err = requestsystem.ValidateActionResponse(response)
		}
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	ask := func(version string) *v1.RequestActionResponse {
		values, _ := structpb.NewStruct(map[string]any{versionField: version})
		return act(&v1.RequestActionRequest{Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_CREATE, Title: movie, Values: values})
	}
	want := func(when string, n int, label string, event *v1.RequestEvent) {
		t.Helper()
		if event != nil {
			event.Id = when
			if response, err := l.Handle(ctx, &v1.HandleRequestEventsRequest{Events: []*v1.RequestEvent{event}}); err != nil || !slices.Equal(response.GetHandledIds(), []string{when}) {
				t.Fatalf("%s: %v, %v", when, response, err)
			}
		}
		got := s.records[n-1].GetLabel()
		if got == "" { // the client's own word for the phase
			got = strings.TrimPrefix(s.records[n-1].GetPhase().String(), "REQUEST_PHASE_")
		}
		if got != label {
			t.Fatalf("%s: the request says %q, want %q", when, got, label)
		}
	}
	due := func(id string) *v1.RequestEvent {
		return &v1.RequestEvent{Event: &v1.RequestEvent_RecordDue{RecordDue: &v1.RequestRecordRef{Id: id}}}
	}
	library := func(present, settling bool, languages ...string) *v1.RequestEvent {
		s.facts = &v1.LibraryTitleFacts{Present: present, Settling: settling}
		if present {
			s.facts.Files = []*v1.LibraryFileFacts{{AudioLanguages: languages}}
		}
		return &v1.RequestEvent{Event: &v1.RequestEvent_LibraryChanged{LibraryChanged: movie}}
	}

	if act(&v1.RequestActionRequest{Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_CREATE, Title: movie, Preview: true}).GetForm() == nil || len(s.records) != 0 {
		t.Fatal("a preview did more than ask")
	}
	if ask("director's cut").GetInvalid() == nil {
		t.Fatal("an unknown version was taken")
	}
	if ask(dubbed).GetDone() == nil {
		t.Fatal("the dubbed version was not taken")
	}
	want("after asking", 1, "WAITING", due("1"))
	if got := ask(original).GetRefused().GetCode(); got != requestsystem.RefusedRequested {
		t.Fatalf("a second request for the movie was refused as %q", got)
	}
	decide := func(kind v1.RequestActionKind, n int) *v1.RequestActionResponse {
		t.Helper()
		return act(&v1.RequestActionRequest{Kind: kind, RecordId: strconv.Itoa(n), RecordRevision: s.records[n-1].GetRevision()})
	}
	const approve, decline = v1.RequestActionKind_REQUEST_ACTION_KIND_APPROVE, v1.RequestActionKind_REQUEST_ACTION_KIND_DECLINE
	if act(&v1.RequestActionRequest{Kind: approve, RecordId: "1", RecordRevision: 1}).GetStale() == nil {
		t.Fatal("an older version of the request was approved")
	}
	for _, kind := range []v1.RequestActionKind{approve, decline, v1.RequestActionKind_REQUEST_ACTION_KIND_CANCEL} {
		before := proto.CloneOf(s.records[0])
		preview := &v1.RequestActionRequest{Kind: kind, RecordId: "1", RecordRevision: before.GetRevision(), Preview: true}
		if act(preview).GetForm() == nil || !proto.Equal(s.records[0], before) {
			t.Fatalf("a preview of %v did more than ask", kind)
		}
	}
	decide(approve, 1)
	want("approved", 1, "On the shopping list", due("1"))
	if decide(decline, 1).GetStale() == nil {
		t.Fatal("an approved request was declined")
	}
	// An administrator took the permission away. Acknowledging the event would
	// leave the request as it is for good.
	s.problem = v1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_PERMISSION
	if response, err := l.Handle(ctx, &v1.HandleRequestEventsRequest{Events: []*v1.RequestEvent{library(true, false)}}); err == nil {
		t.Fatalf("nothing was saved, and yet: %v", response)
	}
	s.problem = 0
	s.hidden = true
	want("bought for a library they cannot open", 1, "On the shopping list", library(true, false, "fr"))
	s.hidden = false
	want("bought without the version they asked for", 1, "On the shopping list", library(true, false, "en"))
	want("bought", 1, "DONE", library(true, false, "en", "fr"))
	want("being replaced", 1, "DONE", library(false, true))
	want("deleted", 1, "REMOVED", library(false, false))

	ask(original)
	decide(v1.RequestActionKind_REQUEST_ACTION_KIND_CANCEL, 2)
	want("cancelled", 2, "Cancelled", library(true, false))
	want("not asked for again", 1, "REMOVED", nil)
	if decide(approve, 2).GetStale() == nil {
		t.Fatal("a cancelled request was approved")
	}
	ask(original)
	want("bought in any language", 3, "DONE", library(true, false, "en"))
	movie.ExternalIds = map[string]string{"imdb": "tt1254207"}
	if ask(original).GetRefused() == nil {
		t.Fatal("a movie without the ID its key is made of was taken")
	}
}
