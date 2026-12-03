package main

import (
	"context"
	"strconv"
	"strings"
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

// A full board refuses new issues and keeps every one it holds, so a repeated
// create still finds its issue.
func TestFullBoardRefusesNewIssues(t *testing.T) {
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
	if _, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: conn, ExternalId: first, Status: "resolved"}); err != nil {
		t.Fatal(err)
	}
	if got := create("full").GetOutcome(); got != "retry" {
		t.Fatalf("create on a full board = %s, want retry", got)
	}
	if got := create("0"); got.GetOutcome() != "found" || got.GetExternalId() != first || got.GetStatus() != "resolved" {
		t.Fatalf("repeated create on a full board = %v, want the resolved issue found", got)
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

// A relayed comment is posted once per silo_message_id, an auto-reply follows
// it, and paging through the messages reads each once in order.
func TestMessagesRelayOnceAndPage(t *testing.T) {
	ctx := context.Background()
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: time.Now}
	conn := connection(t, map[string]any{"board": "main", "auto_reply": true})
	created, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
		SiloIssueId: "1", FilingRef: "ref-1", Ids: map[string]string{"tmdb": "1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	msgs := &messages{t: tr}
	post := func() *pluginv1.PostTrackerMessageResponse {
		resp, err := msgs.PostMessage(ctx, &pluginv1.PostTrackerMessageRequest{Connection: conn, ExternalId: created.GetExternalId(),
			Message: &pluginv1.TrackerMessage{SiloMessageId: "m1", Seq: 1, AuthorRole: "reporter", Body: "Still no sound"}})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	first, again := post(), post()
	if first.GetOutcome() != "posted" || again.GetOutcome() != "found" || again.GetExternalMessageId() != first.GetExternalMessageId() {
		t.Fatalf("PostMessage = %v then %v", first, again)
	}
	page, err := msgs.GetMessages(ctx, &pluginv1.GetTrackerMessagesRequest{Connection: conn, ExternalId: created.GetExternalId(), Limit: 1})
	if err != nil || page.GetOutcome() != "ok" || len(page.GetMessages()) != 1 || page.GetMessages()[0].GetSiloMessageId() != "m1" {
		t.Fatalf("first page = %v, %v", page, err)
	}
	next, err := msgs.GetMessages(ctx, &pluginv1.GetTrackerMessagesRequest{Connection: conn, ExternalId: created.GetExternalId(),
		Cursor: page.GetNextCursor()})
	if err != nil || len(next.GetMessages()) != 1 || !next.GetMessages()[0].GetReporterVisible() {
		t.Fatalf("second page = %v, %v; want the board's reply", next, err)
	}
}

// A status change older than one the board took, or a retry of that one, is
// ignored, and the board reports the newest generation it accepted.
func TestOlderStatusGenerationIsIgnored(t *testing.T) {
	ctx := context.Background()
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: time.Now}
	conn := connection(t, map[string]any{"board": "main"})
	created, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
		SiloIssueId: "1", Ids: map[string]string{"tmdb": "1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	id := created.GetExternalId()
	for _, step := range []struct {
		status string
		gen    int64
	}{{"resolved", 2}, {"open", 1}, {"open", 2}} {
		if _, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: conn, ExternalId: id,
			Status: step.status, Generation: step.gen}); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := tr.GetIssues(ctx, &pluginv1.GetTrackerIssuesRequest{Connection: conn, ExternalIds: []string{id}})
	if err != nil || resp.GetStates()[0].GetStatus() != "resolved" || resp.GetStates()[0].GetStatusGeneration() != 2 {
		t.Fatalf("GetIssues = %v, %v; want resolved at generation 2", resp, err)
	}
}

// A board that would outgrow the host's instance-state limit refuses the
// comment instead of becoming unwritable.
func TestFullBoardRefusesComments(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{values: map[string][]byte{}}
	tr := &tracker{store: store, now: time.Now}
	msgs := &messages{t: tr}
	conn := connection(t, map[string]any{"board": "main"})
	body := strings.Repeat("x", maxMessageRunes)
	var refused bool
	for i := 0; i < 20 && !refused; i++ {
		created, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
			SiloIssueId: strconv.Itoa(i), FilingRef: "ref-" + strconv.Itoa(i), Ids: map[string]string{"tmdb": "1"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < maxMessagesPerIssue && !refused; j++ {
			resp, err := msgs.PostMessage(ctx, &pluginv1.PostTrackerMessageRequest{Connection: conn, ExternalId: created.GetExternalId(),
				Message: &pluginv1.TrackerMessage{SiloMessageId: strconv.Itoa(i) + "-" + strconv.Itoa(j), Body: body}})
			if err != nil {
				t.Fatal(err)
			}
			refused = resp.GetOutcome() == "rejected"
		}
	}
	if !refused {
		t.Fatal("the board took every comment; want it to refuse one before outgrowing the limit")
	}
	if n := len(store.values[boardKey("main")]); n > maxBoardBytes {
		t.Fatalf("board is %d bytes, over %d", n, maxBoardBytes)
	}
	if _, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: conn, ExternalId: "main-1", Status: "resolved"}); err != nil {
		t.Fatalf("SetIssueStatus on a full board = %v", err)
	}
}

// A create still in flight for a filing FindIssue already answered
// "not_found" for files nothing, so the host's next filing, under a new
// reference, is the only copy.
func TestSettledFilingRefFilesNothing(t *testing.T) {
	ctx := context.Background()
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: time.Now}
	conn := connection(t, map[string]any{"board": "main"})
	issue := func(ref string) *pluginv1.TrackerIssue {
		return &pluginv1.TrackerIssue{SiloIssueId: "1", FilingRef: ref, Ids: map[string]string{"tmdb": "1"}}
	}
	find, err := tr.FindIssue(ctx, &pluginv1.FindTrackerIssueRequest{Connection: conn, Issue: issue("ref-a")})
	if err != nil || find.GetOutcome() != "not_found" {
		t.Fatalf("FindIssue = %v, %v", find, err)
	}
	late, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: issue("ref-a")})
	if err != nil || late.GetOutcome() != "retry" || !late.GetNothingFiled() {
		t.Fatalf("late create = %v, %v; want retry with nothing filed", late, err)
	}
	next, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: issue("ref-b")})
	if err != nil || next.GetOutcome() != "created" {
		t.Fatalf("create under the new reference = %v, %v", next, err)
	}
	b, err := tr.readBoard(ctx, "main")
	if err != nil || len(b.Issues) != 1 {
		t.Fatalf("board holds %d issues, %v; want one", len(b.Issues), err)
	}
}

// A board filled to its growth limit by a full set of issues and comments
// still takes a status change for every issue after auto-resolve is turned
// on, which adds a generation and a resolve time to each, and stays within
// the host's limit.
func TestFullBoardStillTakesStatusChanges(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{values: map[string][]byte{}}
	tr := &tracker{store: store, now: time.Now}
	msgs := &messages{t: tr}
	conn := connection(t, map[string]any{"board": "main"})
	autoResolve := connection(t, map[string]any{"board": "main", "auto_resolve_minutes": 60})
	title := strings.Repeat("t", maxTitleRunes)
	var ids []string
	for i := range maxIssuesPerBoard {
		created, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
			SiloIssueId: strconv.Itoa(i), FilingRef: "ref-" + strconv.Itoa(i), Title: title, Ids: map[string]string{"tmdb": "1"},
		}})
		if err != nil || created.GetOutcome() != "created" {
			t.Fatalf("create %d = %v, %v", i, created, err)
		}
		ids = append(ids, created.GetExternalId())
	}
	body := strings.Repeat("x", maxMessageRunes)
	for n := 0; ; n++ {
		resp, err := msgs.PostMessage(ctx, &pluginv1.PostTrackerMessageRequest{Connection: conn, ExternalId: ids[n%len(ids)],
			Message: &pluginv1.TrackerMessage{SiloMessageId: "m" + strconv.Itoa(n), Body: body}})
		if err != nil {
			t.Fatal(err)
		}
		if resp.GetOutcome() == "rejected" {
			break
		}
	}
	for _, id := range ids {
		for gen, status := range []string{"resolved", "open"} {
			resp, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: autoResolve, ExternalId: id,
				Status: status, Generation: int64(gen + 1)})
			if err != nil || resp.GetOutcome() != "done" {
				t.Fatalf("SetIssueStatus %s %s = %v, %v; want done on a full board", id, status, resp, err)
			}
		}
	}
	if n := len(store.values[boardKey("main")]); n > hostStateLimit {
		t.Fatalf("board is %d bytes, over the host's %d", n, hostStateLimit)
	}
}

// A retried status change the board ignores answers with the status the
// board shows, here one it resolved on its own since.
func TestIgnoredStatusChangeAnswersTheBoardStatus(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	tr := &tracker{store: &memoryStore{values: map[string][]byte{}}, now: func() time.Time { return now }}
	conn := connection(t, map[string]any{"board": "main", "auto_resolve_minutes": 5})
	created, err := tr.CreateIssue(ctx, &pluginv1.CreateTrackerIssueRequest{Connection: conn, Issue: &pluginv1.TrackerIssue{
		SiloIssueId: "1", FilingRef: "ref-1", Ids: map[string]string{"tmdb": "1"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	set := func() *pluginv1.SetTrackerIssueStatusResponse {
		resp, err := tr.SetIssueStatus(ctx, &pluginv1.SetTrackerIssueStatusRequest{Connection: conn, ExternalId: created.GetExternalId(),
			Status: "open", Generation: 1})
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	set()
	now = now.Add(10 * time.Minute)
	if resp := set(); resp.GetOutcome() != "done" || resp.GetStatus() != "resolved" {
		t.Fatalf("retried change = %v; want done with the board's resolved status", resp)
	}
}
