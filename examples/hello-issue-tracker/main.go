// Command hello-issue-tracker is an issue_tracker.v1 plugin that keeps its
// issues in the plugin's own instance state on the Silo server, so it needs no
// outside service. Install it to watch Silo forward issues to a
// tracker and read their status back.
//
// Each connection names a board. Issues live on their board, and the board is
// the connection's tracker namespace: renaming it points the connection at a
// different set of issues. A board can resolve its issues on its own after a
// number of minutes, which stands in for an administrator fixing them in a
// real tracker, and can answer every comment Silo relays, which stands in for
// a person or an automated worker replying.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
)

//go:embed manifest.json
var manifestJSON []byte

// version replaces the manifest version when set with -ldflags.
var version string

// A board is one instance-state value, which the host caps at hostStateLimit.
// New issues, messages and settled references may grow it to maxBoardBytes
// and are refused past that, so the board fills up instead of becoming
// unwritable. The rest is headroom for status changes, which can add a status
// generation and a resolve time to every issue and are never refused for
// space.
const (
	maxIssuesPerBoard   = 300
	maxTitleRunes       = 80
	maxMessagesPerIssue = 20
	maxMessageRunes     = 2000
	maxMessagePage      = 100
	hostStateLimit      = 256 << 10
	maxBoardBytes       = 224 << 10
)

// errBoardFull means a write would take the board past its limit.
var errBoardFull = errors.New("the board is full")

// encodeBoard encodes a board to store, or answers errBoardFull when it is
// larger than limit.
func encodeBoard(b *board, limit int) ([]byte, error) {
	data, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errBoardFull
	}
	return data, nil
}

var boardPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// stateStore is the slice of the host's instance state the tracker uses.
type stateStore interface {
	read(ctx context.Context, key string) ([]byte, bool, error)
	update(ctx context.Context, key string, update func(current []byte, found bool) ([]byte, error)) error
}

// hostStore keeps boards in the host's instance state. Every API server's
// copy of the plugin shares it, and UpdateInstanceState retries a write that
// raced another server's.
type hostStore struct{}

var errNoHost = errors.New("the Silo host is not connected yet")

func (hostStore) read(ctx context.Context, key string) ([]byte, bool, error) {
	host := sdkruntime.Host()
	if host == nil {
		return nil, false, errNoHost
	}
	return host.ReadInstanceState(ctx, key)
}

func (hostStore) update(ctx context.Context, key string, update func([]byte, bool) ([]byte, error)) error {
	host := sdkruntime.Host()
	if host == nil {
		return errNoHost
	}
	return host.UpdateInstanceState(ctx, key, update)
}

type storedIssue struct {
	SiloIssueID string `json:"silo_issue_id"`
	// FilingRef is the host's idempotency key for the create that filed the
	// issue; empty from hosts that predate it.
	FilingRef string    `json:"filing_ref,omitempty"`
	Title     string    `json:"title"`
	Category  string    `json:"category"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// ResolveAt is when an open issue resolves itself, from the board's
	// auto-resolve setting when it was filed or reopened.
	ResolveAt *time.Time `json:"resolve_at,omitempty"`
	// StatusGeneration is the newest status change generation the board
	// accepted from Silo.
	StatusGeneration int64           `json:"status_generation,omitempty"`
	Messages         []storedMessage `json:"messages,omitempty"`
	NextMessage      int             `json:"next_message,omitempty"`
}

// storedMessage is one message on an issue: a comment Silo relayed
// (SiloMessageID set) or the board's own reply.
type storedMessage struct {
	ID              string    `json:"id"`
	SiloMessageID   string    `json:"silo_message_id,omitempty"`
	Author          string    `json:"author"`
	Body            string    `json:"body"`
	ReporterVisible bool      `json:"reporter_visible,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	// Seq orders the comments Silo relayed; 0 for the board's own replies.
	Seq int64 `json:"seq,omitempty"`
}

type board struct {
	Next   int                     `json:"next"`
	Issues map[string]*storedIssue `json:"issues"` // keyed by external id
	// Settled are filing references FindIssue answered "not_found" for. The
	// host never sends one again, so a create still in flight with one
	// files nothing. None is ever dropped: a dropped one would let a late
	// create land, so a board too full to add one answers "retry" instead.
	Settled []string `json:"settled,omitempty"`
}

// settle records ref as settled and reports whether that changed the board.
func (b *board) settle(ref string) bool {
	if ref == "" || slices.Contains(b.Settled, ref) {
		return false
	}
	b.Settled = append(b.Settled, ref)
	return true
}

func decodeBoard(value []byte, found bool) (*board, error) {
	b := &board{Issues: map[string]*storedIssue{}}
	if !found || len(value) == 0 {
		return b, nil
	}
	if err := json.Unmarshal(value, b); err != nil {
		return nil, fmt.Errorf("read board: %w", err)
	}
	if b.Issues == nil {
		b.Issues = map[string]*storedIssue{}
	}
	return b, nil
}

// connectionSettings is the connection form in manifest.json.
type connectionSettings struct {
	board       string
	autoResolve time.Duration
	autoReply   bool
	fieldErrors map[string]string
}

func readSettings(conn *pluginv1.TrackerConnection) connectionSettings {
	fields := conn.GetConfig().GetFields()
	s := connectionSettings{
		board:       strings.TrimSpace(fields["board"].GetStringValue()),
		fieldErrors: map[string]string{},
	}
	if !boardPattern.MatchString(s.board) {
		s.fieldErrors["board"] = "Use 1 to 32 lowercase letters, digits and hyphens, starting with a letter or digit."
	}
	s.autoReply = fields["auto_reply"].GetBoolValue()
	if v, ok := fields["auto_resolve_minutes"]; ok {
		minutes := v.GetNumberValue()
		if minutes < 0 || minutes > 7*24*60 || minutes != float64(int(minutes)) {
			s.fieldErrors["auto_resolve_minutes"] = "Use a whole number of minutes from 0 to 10080."
		} else {
			s.autoResolve = time.Duration(minutes) * time.Minute
		}
	}
	return s
}

func boardKey(name string) string { return "board:" + name }

// filed returns the issue filed for a create, if the board has one. A create
// is known by its filing_ref, or by its Silo issue id when either side
// predates filing_ref: from a host that sends none, or an issue a host filed
// before it did.
func (b *board) filed(issue *pluginv1.TrackerIssue) (string, *storedIssue) {
	for id, stored := range b.Issues {
		if issue.GetFilingRef() != "" && stored.FilingRef != "" {
			if stored.FilingRef == issue.GetFilingRef() {
				return id, stored
			}
			continue
		}
		if stored.SiloIssueID == issue.GetSiloIssueId() {
			return id, stored
		}
	}
	return "", nil
}

type tracker struct {
	pluginv1.UnimplementedIssueTrackerServer
	store stateStore
	now   func() time.Time
}

func (t *tracker) Validate(_ context.Context, req *pluginv1.ValidateTrackerConnectionRequest) (*pluginv1.ValidateTrackerConnectionResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return &pluginv1.ValidateTrackerConnectionResponse{FieldErrors: s.fieldErrors}, nil
	}
	return &pluginv1.ValidateTrackerConnectionResponse{TrackerNamespace: s.board}, nil
}

func (t *tracker) TestConnection(ctx context.Context, req *pluginv1.TestTrackerConnectionRequest) (*pluginv1.TestTrackerConnectionResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return &pluginv1.TestTrackerConnectionResponse{Message: "Fix the board name first."}, nil
	}
	if _, _, err := t.store.read(ctx, boardKey(s.board)); err != nil {
		return &pluginv1.TestTrackerConnectionResponse{Message: "Can't read the board: " + err.Error()}, nil
	}
	return &pluginv1.TestTrackerConnectionResponse{Ok: true}, nil
}

func (t *tracker) CreateIssue(ctx context.Context, req *pluginv1.CreateTrackerIssueRequest) (*pluginv1.CreateTrackerIssueResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return &pluginv1.CreateTrackerIssueResponse{Outcome: "retry", Message: "The connection's settings are invalid."}, nil
	}
	issue := req.GetIssue()
	if issue.GetSiloIssueId() == "" {
		return nil, errors.New("silo_issue_id is required")
	}
	var resp *pluginv1.CreateTrackerIssueResponse
	err := t.store.update(ctx, boardKey(s.board), func(current []byte, found bool) ([]byte, error) {
		resp = nil
		b, err := decodeBoard(current, found)
		if err != nil {
			return nil, err
		}
		// A create for a filing the board already told the host it doesn't
		// hold arrived late: it files nothing.
		if ref := issue.GetFilingRef(); ref != "" && slices.Contains(b.Settled, ref) {
			resp = &pluginv1.CreateTrackerIssueResponse{Outcome: "retry", NothingFiled: true,
				Message: "This filing was already settled."}
			return current, nil
		}
		// Idempotent on filing_ref: a repeated create finds the issue,
		// whatever else the request says.
		if id, stored := b.filed(issue); stored != nil {
			resp = &pluginv1.CreateTrackerIssueResponse{Outcome: "found", ExternalId: id, Status: t.status(stored)}
			return current, nil
		}
		// A real tracker would refuse titles it doesn't know here; this one
		// refuses titles without a provider id, to show the outcome.
		if len(issue.GetIds()) == 0 {
			resp = &pluginv1.CreateTrackerIssueResponse{Outcome: "unsupported_target", Message: "The title has no provider id."}
			return current, nil
		}
		// A full board refuses new issues rather than dropping old ones: a
		// dropped issue would answer missing before Silo saw it resolve, and
		// a retried create for it would file a second copy.
		if len(b.Issues) >= maxIssuesPerBoard {
			resp = &pluginv1.CreateTrackerIssueResponse{Outcome: "retry", Message: "The board is full: it holds at most " + strconv.Itoa(maxIssuesPerBoard) + " issues. Use another board."}
			return current, nil
		}
		b.Next++
		id := s.board + "-" + strconv.Itoa(b.Next)
		now := t.now().UTC()
		b.Issues[id] = &storedIssue{
			SiloIssueID: issue.GetSiloIssueId(), FilingRef: issue.GetFilingRef(), Title: truncate(issue.GetTitle(), maxTitleRunes),
			Category: issue.GetCategory(), Status: "open", CreatedAt: now, UpdatedAt: now,
			ResolveAt: s.resolveAt(now),
		}
		data, err := encodeBoard(b, maxBoardBytes)
		if errors.Is(err, errBoardFull) {
			resp = &pluginv1.CreateTrackerIssueResponse{Outcome: "retry", Message: "The board is full. Use another board."}
			return current, nil
		}
		resp = &pluginv1.CreateTrackerIssueResponse{Outcome: "created", ExternalId: id, Status: "open"}
		return data, err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// FindIssue answers whether the board holds the issue filed for a Silo
// issue, and never files one. Answering not_found also settles the filing
// reference, in the same write, so a create for it still in flight can't
// land afterwards.
func (t *tracker) FindIssue(ctx context.Context, req *pluginv1.FindTrackerIssueRequest) (*pluginv1.FindTrackerIssueResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return &pluginv1.FindTrackerIssueResponse{Outcome: "retry", Message: "The connection's settings are invalid."}, nil
	}
	if req.GetIssue().GetSiloIssueId() == "" {
		return nil, errors.New("silo_issue_id is required")
	}
	var resp *pluginv1.FindTrackerIssueResponse
	err := t.store.update(ctx, boardKey(s.board), func(current []byte, found bool) ([]byte, error) {
		b, err := decodeBoard(current, found)
		if err != nil {
			return nil, err
		}
		if id, stored := b.filed(req.GetIssue()); stored != nil {
			resp = &pluginv1.FindTrackerIssueResponse{Outcome: "found", ExternalId: id, Status: t.status(stored)}
			return current, nil
		}
		// The board is the tracker itself, so an issue it doesn't hold was
		// never filed, and once the reference is settled it never will be.
		resp = &pluginv1.FindTrackerIssueResponse{Outcome: "not_found"}
		if !b.settle(req.GetIssue().GetFilingRef()) {
			return current, nil
		}
		data, err := encodeBoard(b, maxBoardBytes)
		if errors.Is(err, errBoardFull) {
			// Without the record, not_found wouldn't be safe to answer.
			resp = &pluginv1.FindTrackerIssueResponse{Outcome: "retry", Message: "The board is full. Use another board."}
			return current, nil
		}
		return data, err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func (t *tracker) readBoard(ctx context.Context, name string) (*board, error) {
	value, found, err := t.store.read(ctx, boardKey(name))
	if err != nil {
		return nil, err
	}
	return decodeBoard(value, found)
}

func (t *tracker) GetIssues(ctx context.Context, req *pluginv1.GetTrackerIssuesRequest) (*pluginv1.GetTrackerIssuesResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return nil, errors.New("the connection's settings are invalid")
	}
	b, err := t.readBoard(ctx, s.board)
	if err != nil {
		return nil, err
	}
	resp := &pluginv1.GetTrackerIssuesResponse{}
	for _, id := range req.GetExternalIds() {
		stored, ok := b.Issues[id]
		if !ok {
			// The board is the tracker itself, so a missing id is confirmed.
			resp.States = append(resp.States, &pluginv1.TrackerIssueState{ExternalId: id, Outcome: "missing"})
			continue
		}
		resp.States = append(resp.States, &pluginv1.TrackerIssueState{ExternalId: id, Outcome: "found", Status: t.status(stored),
			StatusGeneration: stored.StatusGeneration})
	}
	return resp, nil
}

func (t *tracker) SetIssueStatus(ctx context.Context, req *pluginv1.SetTrackerIssueStatusRequest) (*pluginv1.SetTrackerIssueStatusResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return nil, errors.New("the connection's settings are invalid")
	}
	status := req.GetStatus()
	if status != "open" && status != "resolved" {
		return nil, fmt.Errorf("unknown status %q", status)
	}
	var resp *pluginv1.SetTrackerIssueStatusResponse
	err := t.store.update(ctx, boardKey(s.board), func(current []byte, found bool) ([]byte, error) {
		resp = &pluginv1.SetTrackerIssueStatusResponse{Outcome: "done"}
		b, err := decodeBoard(current, found)
		if err != nil {
			return nil, err
		}
		stored, ok := b.Issues[req.GetExternalId()]
		if !ok {
			resp.Outcome = "missing"
			return current, nil
		}
		// A change the board already took is a retry, and an older one
		// landed late: either way the board's status stands, even when it
		// resolved the issue on its own since, and the answer says what it is.
		if gen := req.GetGeneration(); gen > 0 {
			if gen <= stored.StatusGeneration {
				resp.Status = t.status(stored)
				return current, nil
			}
			stored.StatusGeneration = gen
		}
		now := t.now().UTC()
		stored.Status, stored.UpdatedAt, stored.ResolveAt = status, now, nil
		if status == "open" {
			stored.ResolveAt = s.resolveAt(now)
		}
		data, err := encodeBoard(b, hostStateLimit)
		if errors.Is(err, errBoardFull) {
			resp = &pluginv1.SetTrackerIssueStatusResponse{Outcome: "retry", Message: "The board is full. Use another board."}
			return current, nil
		}
		return data, err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// messages serves IssueTrackerMessages for the board, which declares
// relays_messages.
type messages struct {
	pluginv1.UnimplementedIssueTrackerMessagesServer
	t *tracker
}

// PostMessage adds a relayed Silo comment to the issue, once per
// silo_message_id. With auto-reply on, the board answers it with a message
// written for the reporters.
func (m *messages) PostMessage(ctx context.Context, req *pluginv1.PostTrackerMessageRequest) (*pluginv1.PostTrackerMessageResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return &pluginv1.PostTrackerMessageResponse{Outcome: "retry", Message: "The connection's settings are invalid."}, nil
	}
	msg := req.GetMessage()
	if msg.GetSiloMessageId() == "" {
		return nil, errors.New("silo_message_id is required")
	}
	var resp *pluginv1.PostTrackerMessageResponse
	err := m.t.store.update(ctx, boardKey(s.board), func(current []byte, found bool) ([]byte, error) {
		resp = nil
		b, err := decodeBoard(current, found)
		if err != nil {
			return nil, err
		}
		stored, ok := b.Issues[req.GetExternalId()]
		if !ok {
			resp = &pluginv1.PostTrackerMessageResponse{Outcome: "missing"}
			return current, nil
		}
		for _, posted := range stored.Messages {
			if posted.SiloMessageID == msg.GetSiloMessageId() {
				resp = &pluginv1.PostTrackerMessageResponse{Outcome: "found", ExternalMessageId: posted.ID}
				return current, nil
			}
		}
		if len(stored.Messages) >= maxMessagesPerIssue {
			resp = &pluginv1.PostTrackerMessageResponse{Outcome: "rejected",
				Message: "The issue holds at most " + strconv.Itoa(maxMessagesPerIssue) + " messages."}
			return current, nil
		}
		now := m.t.now().UTC()
		posted := stored.addMessage(req.GetExternalId(), storedMessage{SiloMessageID: msg.GetSiloMessageId(), Seq: msg.GetSeq(),
			Author: msg.GetAuthorRole() + ":" + truncate(msg.GetAuthorDisplayName(), maxTitleRunes),
			Body:   truncate(msg.GetBody(), maxMessageRunes), CreatedAt: now})
		if s.autoReply && len(stored.Messages) < maxMessagesPerIssue {
			stored.addMessage(req.GetExternalId(), storedMessage{Author: "board", ReporterVisible: true, CreatedAt: now,
				Body: "Thanks, the board got your note: " + truncate(msg.GetBody(), 60)})
		}
		stored.UpdatedAt = now
		data, err := encodeBoard(b, maxBoardBytes)
		if errors.Is(err, errBoardFull) {
			resp = &pluginv1.PostTrackerMessageResponse{Outcome: "rejected", Message: "The board is full, so it can't take this comment."}
			return current, nil
		}
		resp = &pluginv1.PostTrackerMessageResponse{Outcome: "posted", ExternalMessageId: posted}
		return data, err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// addMessage adds a message to the issue. A relayed comment goes before any
// with a later seq, so one that arrives late after a retry sits in Silo's
// order; the board's replies go last. The read cursor counts positions, so an
// insert can make the host read a message twice but never skip one other than
// its own comment, which the host skips anyway.
func (s *storedIssue) addMessage(issueID string, m storedMessage) string {
	s.NextMessage++
	m.ID = issueID + "-m" + strconv.Itoa(s.NextMessage)
	at := len(s.Messages)
	if m.Seq > 0 {
		if i := slices.IndexFunc(s.Messages, func(other storedMessage) bool { return other.Seq > m.Seq }); i >= 0 {
			at = i
		}
	}
	s.Messages = slices.Insert(s.Messages, at, m)
	return m.ID
}

// GetMessages pages through the issue's messages. The cursor is the number
// of messages already read; the board never drops one, so it never expires.
func (m *messages) GetMessages(ctx context.Context, req *pluginv1.GetTrackerMessagesRequest) (*pluginv1.GetTrackerMessagesResponse, error) {
	s := readSettings(req.GetConnection())
	if len(s.fieldErrors) > 0 {
		return &pluginv1.GetTrackerMessagesResponse{Outcome: "retry", Message: "The connection's settings are invalid."}, nil
	}
	b, err := m.t.readBoard(ctx, s.board)
	if err != nil {
		return nil, err
	}
	stored, ok := b.Issues[req.GetExternalId()]
	if !ok {
		return &pluginv1.GetTrackerMessagesResponse{Outcome: "missing"}, nil
	}
	from := 0
	if c := req.GetCursor(); c != "" {
		if from, err = strconv.Atoi(c); err != nil || from < 0 || from > len(stored.Messages) {
			return &pluginv1.GetTrackerMessagesResponse{Outcome: "cursor_expired", ResumeCursor: "0"}, nil
		}
	}
	limit := int(req.GetLimit())
	if limit <= 0 || limit > maxMessagePage {
		limit = maxMessagePage
	}
	to := min(from+limit, len(stored.Messages))
	resp := &pluginv1.GetTrackerMessagesResponse{Outcome: "ok", NextCursor: strconv.Itoa(to)}
	for _, msg := range stored.Messages[from:to] {
		resp.Messages = append(resp.Messages, &pluginv1.TrackerInboundMessage{
			ExternalMessageId: msg.ID, Body: msg.Body, CreatedAt: timestamppb.New(msg.CreatedAt),
			AuthorLabel: msg.Author, ReporterVisible: msg.ReporterVisible, SiloMessageId: msg.SiloMessageID,
		})
	}
	return resp, nil
}

// status is the issue's status, counting auto-resolve: an open issue reads as
// resolved once its resolve time passes. The time is set when the issue is
// filed or reopened, so changing the setting later never reopens one.
func (t *tracker) status(stored *storedIssue) string {
	if stored.Status == "open" && stored.ResolveAt != nil && !t.now().Before(*stored.ResolveAt) {
		return "resolved"
	}
	return stored.Status
}

// resolveAt is when an issue filed or reopened at now resolves itself, or
// nil when the board doesn't auto-resolve.
func (s connectionSettings) resolveAt(now time.Time) *time.Time {
	if s.autoResolve <= 0 {
		return nil
	}
	at := now.Add(s.autoResolve)
	return &at
}

func truncate(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit])
	}
	return text
}

func main() {
	t := &tracker{store: hostStore{}, now: time.Now}
	sdkruntime.ServeManifestWithOptions(manifestJSON, version, sdkruntime.CapabilityServers{},
		sdkruntime.WithIssueTracker(t),
		sdkruntime.WithIssueTrackerMessages(&messages{t: t}),
	)
}
