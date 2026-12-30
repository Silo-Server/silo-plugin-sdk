package runtimehost_test

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtimehost"
)

// requestHostClient serves the given services over an in-memory connection.
func requestHostClient(t *testing.T, register func(*grpc.Server)) *runtimehost.RequestSystemClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	register(server)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return runtimehost.NewClient(conn).RequestSystem()
}

func requestSystemCalls(c *runtimehost.RequestSystemClient) map[string]func() error {
	ctx := context.Background()
	title := &pluginv1.RequestTitle{MediaType: "movie"}
	return map[string]func() error{
		"get":        func() error { _, err := c.GetRecords(ctx, []string{"1"}); return err },
		"find title": func() error { _, err := c.FindRecordsByTitle(ctx, title, true); return err },
		"find key":   func() error { _, err := c.FindRecordsByUniqueKey(ctx, "k", false); return err },
		"commit":     func() error { _, _, err := c.Commit(ctx, nil, ""); return err },
		"facts":      func() error { _, err := c.LibraryFacts(ctx, []*pluginv1.RequestTitle{title}); return err },
		"notify": func() error {
			return c.Notify(ctx, &pluginv1.NotifyRequestRequest{
				RecordId: "1", Audience: "requester", Kind: "available", Text: "Ready", DedupeKey: "a",
			})
		},
	}
}

func TestRequestSystemUnsupportedHost(t *testing.T) {
	client := requestHostClient(t, func(s *grpc.Server) {
		pluginv1.RegisterRuntimeHostServer(s, pluginv1.UnimplementedRuntimeHostServer{})
	})
	for name, call := range requestSystemCalls(client) {
		err := call()
		if !errors.Is(err, runtimehost.ErrRequestSystemUnsupported) {
			t.Errorf("%s = %v, want ErrRequestSystemUnsupported", name, err)
		}
		if status.Code(err) == codes.Unimplemented {
			t.Errorf("%s kept the Unimplemented status", name)
		}
	}
}

type refusingRecords struct {
	pluginv1.UnimplementedRequestSystemHostServer
}

func (refusingRecords) CommitRequestRecords(context.Context, *pluginv1.CommitRequestRecordsRequest) (*pluginv1.CommitRequestRecordsResponse, error) {
	return &pluginv1.CommitRequestRecordsResponse{Problem: &pluginv1.RequestCommitProblem{
		Code: pluginv1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_LIMIT, Permission: "request",
	}}, nil
}

func (refusingRecords) GetRequestRecords(context.Context, *pluginv1.GetRequestRecordsRequest) (*pluginv1.GetRequestRecordsResponse, error) {
	return nil, status.Error(codes.PermissionDenied, "not declared")
}

func TestRequestSystemCommitProblemAndErrors(t *testing.T) {
	client := requestHostClient(t, func(s *grpc.Server) {
		pluginv1.RegisterRequestSystemHostServer(s, refusingRecords{})
	})
	ctx := context.Background()
	records, problem, err := client.Commit(ctx, nil, "")
	if err != nil || len(records) != 0 || problem.GetPermission() != "request" {
		t.Fatalf("Commit = %v, %v, %v; want the limit problem", records, problem, err)
	}
	// Other statuses reach the plugin unchanged.
	if _, err := client.GetRecords(ctx, []string{"1"}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("GetRecords = %v, want PermissionDenied", err)
	}
}

// pagedRecords answers with the page a token names, and says which is next.
type pagedRecords struct {
	pluginv1.UnimplementedRequestSystemHostServer
	next map[string]string
}

func (p pagedRecords) FindRequestRecords(_ context.Context, req *pluginv1.FindRequestRecordsRequest) (*pluginv1.FindRequestRecordsResponse, error) {
	if req.GetTitle().GetName() != "Heat" || !req.GetOpenOnly() {
		return nil, status.Error(codes.InvalidArgument, "a page of another question")
	}
	return &pluginv1.FindRequestRecordsResponse{
		Records: []*pluginv1.RequestRecord{{Id: "record" + req.GetPageToken()}}, NextPageToken: p.next[req.GetPageToken()],
	}, nil
}

// A plugin that saw only the first page would never touch the other records.
func TestFindRecordsReadsEveryPage(t *testing.T) {
	find := func(next map[string]string) (ids []string, err error) {
		client := requestHostClient(t, func(s *grpc.Server) {
			pluginv1.RegisterRequestSystemHostServer(s, pagedRecords{next: next})
		})
		records, err := client.FindRecordsByTitle(t.Context(), &pluginv1.RequestTitle{Name: "Heat"}, true)
		for _, record := range records {
			ids = append(ids, record.GetId())
		}
		return ids, err
	}
	if ids, err := find(map[string]string{"": "2", "2": "3"}); err != nil || !slices.Equal(ids, []string{"record", "record2", "record3"}) {
		t.Fatalf("found %v, %v", ids, err)
	}
	if ids, err := find(map[string]string{"": "2", "2": "2"}); err == nil {
		t.Fatalf("a host that repeats a page gave %v", ids)
	}
}

// Over-limit calls fail before reaching the host, which here would answer
// every call as unsupported.
func TestRequestSystemLimits(t *testing.T) {
	client := requestHostClient(t, func(*grpc.Server) {})
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"get": func() error { _, err := client.GetRecords(ctx, make([]string, 101)); return err },
		"commit": func() error {
			_, _, err := client.Commit(ctx, make([]*pluginv1.RequestRecordWrite, 51), "")
			return err
		},
		"facts":  func() error { _, err := client.LibraryFacts(ctx, make([]*pluginv1.RequestTitle, 51)); return err },
		"notify": func() error { return client.Notify(ctx, &pluginv1.NotifyRequestRequest{}) },
	} {
		if err := call(); err == nil || errors.Is(err, runtimehost.ErrRequestSystemUnsupported) {
			t.Errorf("%s = %v, want a local refusal", name, err)
		}
	}
}

// Leaving the person out would answer with files they may not see.
func TestLibraryFactsForNeedsThePerson(t *testing.T) {
	c := (&runtimehost.Client{}).RequestSystem()
	for _, person := range [][2]string{{"", ""}, {"1", ""}, {"", "p"}} {
		if _, err := c.LibraryFactsFor(context.Background(), person[0], person[1], nil); err == nil {
			t.Errorf("LibraryFactsFor(%q, %q) asked for the whole library", person[0], person[1])
		}
	}
}
