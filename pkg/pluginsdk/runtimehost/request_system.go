package runtimehost

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/requestsystem"
)

// ErrRequestSystemUnsupported means the host does not serve
// RequestSystemHost, so it cannot store request records. Compare with
// errors.Is. The error carries no gRPC status, so returning it from a plugin
// RPC does not tell the host that the plugin's own method is unimplemented.
var ErrRequestSystemUnsupported = errors.New("runtimehost: host does not support request_system.v1")

// RequestSystemClient calls RequestSystemHost. The host serves it only to an
// installation that declares request_system.v1.
type RequestSystemClient struct {
	rpc pluginv1.RequestSystemHostClient
}

// RequestSystem returns the client for the host's request records, library
// facts and notifications.
func (c *Client) RequestSystem() *RequestSystemClient {
	return &RequestSystemClient{rpc: c.requests}
}

// GetRecords reads records and their private data. The host leaves out IDs it
// does not have. It takes at most requestsystem.MaxReadRecords IDs.
func (c *RequestSystemClient) GetRecords(ctx context.Context, ids []string) ([]*pluginv1.RequestRecord, error) {
	if err := checkCount("record ids", len(ids), requestsystem.MaxReadRecords); err != nil {
		return nil, err
	}
	resp, err := c.rpc.GetRequestRecords(ctx, &pluginv1.GetRequestRecordsRequest{Ids: ids})
	if err != nil {
		return nil, requestSystemError(err)
	}
	return resp.GetRecords(), nil
}

// FindRecordsByTitle returns every record for a title, newest first. openOnly
// keeps the records whose phase is open (see requestsystem.OpenPhase).
func (c *RequestSystemClient) FindRecordsByTitle(ctx context.Context, title *pluginv1.RequestTitle, openOnly bool) ([]*pluginv1.RequestRecord, error) {
	if title == nil {
		return nil, fmt.Errorf("runtimehost: request title is required")
	}
	return c.find(ctx, &pluginv1.FindRequestRecordsRequest{
		By:       &pluginv1.FindRequestRecordsRequest_Title{Title: title},
		OpenOnly: openOnly,
	})
}

// FindRecordsByUniqueKey returns every record that holds or held a unique key,
// newest first.
func (c *RequestSystemClient) FindRecordsByUniqueKey(ctx context.Context, key string, openOnly bool) ([]*pluginv1.RequestRecord, error) {
	if key == "" {
		return nil, fmt.Errorf("runtimehost: request unique key is required")
	}
	return c.find(ctx, &pluginv1.FindRequestRecordsRequest{
		By:       &pluginv1.FindRequestRecordsRequest_UniqueKey{UniqueKey: key},
		OpenOnly: openOnly,
	})
}

// find reads all pages.
func (c *RequestSystemClient) find(ctx context.Context, req *pluginv1.FindRequestRecordsRequest) ([]*pluginv1.RequestRecord, error) {
	var records []*pluginv1.RequestRecord
	for {
		resp, err := c.rpc.FindRequestRecords(ctx, req)
		if err != nil {
			return nil, requestSystemError(err)
		}
		records = append(records, resp.GetRecords()...)
		next := resp.GetNextPageToken()
		if next == "" {
			return records, nil
		}
		if next == req.GetPageToken() {
			return nil, errors.New("runtimehost: the host answered with the same page of request records twice")
		}
		req.PageToken = next
	}
}

// ListRecords returns a page of the plugin's own records with their private
// data, newest first, and the token of the next page, empty on the last. Pass
// "" for the first page. openOnly keeps the records whose phase is open.
func (c *RequestSystemClient) ListRecords(ctx context.Context, openOnly bool, pageToken string) ([]*pluginv1.RequestRecord, string, error) {
	resp, err := c.rpc.ListRequestRecords(ctx, &pluginv1.ListRequestRecordsRequest{OpenOnly: openOnly, PageToken: pageToken})
	if err != nil {
		return nil, "", requestSystemError(err)
	}
	return resp.GetRecords(), resp.GetNextPageToken(), nil
}

// Commit applies every write or none. It takes at most
// requestsystem.MaxCommitWrites writes. actToken is the act_token of the Act
// call being answered; pass "" from Handle.
//
// A host that refuses the batch returns a problem and a nil error, and no
// records. Check the problem before treating anything as written. Otherwise
// the records come back in the order of the writes.
func (c *RequestSystemClient) Commit(
	ctx context.Context,
	writes []*pluginv1.RequestRecordWrite,
	actToken string,
) ([]*pluginv1.RequestRecord, *pluginv1.RequestCommitProblem, error) {
	if err := checkCount("record writes", len(writes), requestsystem.MaxCommitWrites); err != nil {
		return nil, nil, err
	}
	resp, err := c.rpc.CommitRequestRecords(ctx, &pluginv1.CommitRequestRecordsRequest{
		Writes:   writes,
		ActToken: actToken,
	})
	if err != nil {
		return nil, nil, requestSystemError(err)
	}
	return resp.GetRecords(), resp.GetProblem(), nil
}

// LibraryFacts reports what the whole library holds for each title, in the
// order given. It includes libraries the requester may not see: use it to
// decide on work, never to show someone. It takes at most
// requestsystem.MaxFactTitles titles.
func (c *RequestSystemClient) LibraryFacts(ctx context.Context, titles []*pluginv1.RequestTitle) ([]*pluginv1.LibraryTitleFacts, error) {
	return c.facts(ctx, &pluginv1.GetLibraryFactsRequest{Titles: titles})
}

// LibraryFactsFor is LibraryFacts limited to the files this person may see.
func (c *RequestSystemClient) LibraryFactsFor(ctx context.Context, accountID, profileID string, titles []*pluginv1.RequestTitle) ([]*pluginv1.LibraryTitleFacts, error) {
	if accountID == "" || profileID == "" {
		return nil, fmt.Errorf("runtimehost: account and profile are required")
	}
	return c.facts(ctx, &pluginv1.GetLibraryFactsRequest{Titles: titles, AccountId: accountID, ProfileId: profileID})
}

func (c *RequestSystemClient) facts(ctx context.Context, req *pluginv1.GetLibraryFactsRequest) ([]*pluginv1.LibraryTitleFacts, error) {
	titles := req.GetTitles()
	if err := checkCount("titles", len(titles), requestsystem.MaxFactTitles); err != nil {
		return nil, err
	}
	resp, err := c.rpc.GetLibraryFacts(ctx, req)
	if err != nil {
		return nil, requestSystemError(err)
	}
	return resp.GetTitles(), nil
}

// Notify tells people about a record. See requestsystem.ValidateNotification
// for the accepted values.
func (c *RequestSystemClient) Notify(ctx context.Context, req *pluginv1.NotifyRequestRequest) error {
	if err := requestsystem.ValidateNotification(req); err != nil {
		return fmt.Errorf("runtimehost: %w", err)
	}
	if _, err := c.rpc.NotifyRequest(ctx, req); err != nil {
		return requestSystemError(err)
	}
	return nil
}

func checkCount(what string, n, limit int) error {
	if n > limit {
		return fmt.Errorf("runtimehost: %d %s, limit %d", n, what, limit)
	}
	return nil
}

func requestSystemError(err error) error {
	if status.Code(err) == codes.Unimplemented {
		return fmt.Errorf("%w: %s", ErrRequestSystemUnsupported, status.Convert(err).Message())
	}
	return err
}
