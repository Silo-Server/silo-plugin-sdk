package main

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

type memoryStore struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *memoryStore) read(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.values[key]
	return v, ok, nil
}

func (m *memoryStore) update(_ context.Context, key string, update func([]byte, bool) ([]byte, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.values[key]
	next, err := update(current, ok)
	if err != nil {
		return err
	}
	m.values[key] = next
	return nil
}

func connection(t *testing.T, settings map[string]any) *pluginv1.TrackerConnection {
	t.Helper()
	config, err := structpb.NewStruct(settings)
	if err != nil {
		t.Fatal(err)
	}
	return &pluginv1.TrackerConnection{Id: "1", Config: config}
}

func TestManifestLoads(t *testing.T) {
	if _, err := publicmanifest.Load(manifestJSON); err != nil {
		t.Fatal(err)
	}
}

// The host retries a create whose answer it lost, so a repeated create must
// find the first issue rather than file a second one.
func TestCreateIssueIsIdempotent(t *testing.T) {
	ctx := context.Background()
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: time.Now}
	conn := connection(t, map[string]any{"board": "main"})
	req := &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
		SiloIssueId: "7", Title: "Arrival", Ids: map[string]string{"tmdb": "329865"},
	}}
	first, err := tr.CreateIssue(ctx, req)
	if err != nil || first.GetOutcome() != "created" {
		t.Fatalf("first CreateIssue = %v, %v", first, err)
	}
	// A repeated create finds the issue even without the provider ids a new
	// one needs.
	second, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn,
		Issue: &pluginv1.TrackerIssue{SiloIssueId: req.GetIssue().GetSiloIssueId()}})
	if err != nil || second.GetOutcome() != "found" || second.GetExternalId() != first.GetExternalId() {
		t.Fatalf("second CreateIssue = %v, %v; want found %s", second, err, first.GetExternalId())
	}
	found, err := tr.FindIssue(ctx, &pluginv1.FindTrackerIssueRequest{Connection: conn, Issue: req.GetIssue()})
	if err != nil || found.GetOutcome() != "found" || found.GetExternalId() != first.GetExternalId() {
		t.Fatalf("FindIssue = %v, %v; want found %s", found, err, first.GetExternalId())
	}
	// FindIssue never files: an issue the board doesn't hold stays unfiled.
	for range 2 {
		missing, err := tr.FindIssue(ctx, &pluginv1.FindTrackerIssueRequest{Connection: conn,
			Issue: &pluginv1.TrackerIssue{SiloIssueId: "8", Ids: map[string]string{"tmdb": "1"}}})
		if err != nil || missing.GetOutcome() != "not_found" {
			t.Fatalf("FindIssue = %v, %v; want not_found", missing, err)
		}
	}
}

func TestStatusRoundTripAndAutoResolve(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: func() time.Time { return now }}
	conn := connection(t, map[string]any{"board": "main", "auto_resolve_minutes": 30})
	created, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
		SiloIssueId: "1", Ids: map[string]string{"tmdb": "1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.GetExternalId()

	states := func() map[string]*pluginv1.TrackerIssueState {
		resp, err := tr.GetIssues(ctx, &pluginv1.GetTrackerIssuesRequest{Connection: conn, ExternalIds: []string{id, "main-99"}})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*pluginv1.TrackerIssueState{}
		for _, s := range resp.GetStates() {
			out[s.GetExternalId()] = s
		}
		return out
	}
	if got := states(); got[id].GetStatus() != "open" || got["main-99"].GetOutcome() != "missing" {
		t.Fatalf("states = %v", got)
	}
	now = now.Add(31 * time.Minute)
	if got := states(); got[id].GetStatus() != "resolved" {
		t.Fatalf("after auto-resolve: %v", got[id])
	}
	set, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: conn, ExternalId: id, Status: "open"})
	if err != nil || set.GetOutcome() != "done" {
		t.Fatalf("SetIssueStatus = %v, %v", set, err)
	}
	if got := states(); got[id].GetStatus() != "open" {
		t.Fatalf("after reopen: %v", got[id])
	}
	// Turning auto-resolve off later never reopens an issue it resolved.
	now = now.Add(31 * time.Minute)
	conn = connection(t, map[string]any{"board": "main", "auto_resolve_minutes": 0})
	if got := states(); got[id].GetStatus() != "resolved" {
		t.Fatalf("after turning auto-resolve off: %v", got[id])
	}
}

// A full board makes room by dropping its oldest resolved issue, and refuses
// only when every issue is open.
func TestFullBoardDropsOldestResolved(t *testing.T) {
	ctx := context.Background()
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: time.Now}
	conn := connection(t, map[string]any{"board": "main"})
	create := func(siloID string) *pluginv1.CreateTrackerIssueResponse {
		resp, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
			SiloIssueId: siloID, Ids: map[string]string{"tmdb": "1"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	first := create("0").GetExternalId()
	for i := 1; i < maxIssuesPerBoard; i++ {
		create(strconv.Itoa(i))
	}
	if got := create("full").GetOutcome(); got != "retry" {
		t.Fatalf("create on a board full of open issues = %s, want retry", got)
	}
	if _, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: conn, ExternalId: first, Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	if got := create("room").GetOutcome(); got != "created" {
		t.Fatalf("create after resolving one = %s, want created", got)
	}
	found, err := tr.FindIssue(ctx, &pluginv1.FindTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{SiloIssueId: "0"}})
	if err != nil || found.GetOutcome() != "not_found" {
		t.Fatalf("FindIssue for the dropped issue = %v, %v; want not_found", found, err)
	}
}

func TestValidateNamesBoardAsNamespace(t *testing.T) {
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: time.Now}
	ok, _ := tr.Validate(context.Background(), &pluginv1.ValidateTrackerConnectionRequest{Connection: connection(t, map[string]any{"board": "main"})})
	if ok.GetTrackerNamespace() != "main" || len(ok.GetFieldErrors()) != 0 {
		t.Fatalf("Validate(main) = %v", ok)
	}
	bad, _ := tr.Validate(context.Background(), &pluginv1.ValidateTrackerConnectionRequest{Connection: connection(t, map[string]any{"board": "Main Board"})})
	if bad.GetFieldErrors()["board"] == "" || bad.GetTrackerNamespace() != "" {
		t.Fatalf("Validate(Main Board) = %v", bad)
	}
}
