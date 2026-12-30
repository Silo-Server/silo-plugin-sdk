// Command hello-request-system is a request system that keeps a shopping list:
// people ask for movies, and someone buys the discs.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"slices"

	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/requestsystem"
	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"
)

//go:embed manifest.json
var manifest []byte

// permissionDubbed is this plugin's own. An administrator sets who holds it,
// beside the shared "request" and "request.approve".
const permissionDubbed = "dubbed"

const (
	versionField = "version"
	original     = "original"
	dubbed       = "dubbed"
	onTheList    = "On the shopping list"
)

// host is the part of runtimehost.RequestSystemClient the list needs.
type host interface {
	GetRecords(ctx context.Context, ids []string) ([]*v1.RequestRecord, error)
	FindRecordsByTitle(ctx context.Context, title *v1.RequestTitle, openOnly bool) ([]*v1.RequestRecord, error)
	Commit(ctx context.Context, writes []*v1.RequestRecordWrite, actToken string) ([]*v1.RequestRecord, *v1.RequestCommitProblem, error)
	LibraryFacts(ctx context.Context, titles []*v1.RequestTitle) ([]*v1.LibraryTitleFacts, error)
	LibraryFactsFor(ctx context.Context, accountID, profileID string, titles []*v1.RequestTitle) ([]*v1.LibraryTitleFacts, error)
}

type list struct {
	v1.UnimplementedRequestSystemServer
	host func() host
}

func main() {
	server := &list{host: func() host { return runtime.Host().RequestSystem() }}
	runtime.ServeManifestWithOptions(manifest, "", runtime.CapabilityServers{}, runtime.WithRequestSystem(server))
}

func (*list) Describe(context.Context, *v1.DescribeRequestSystemRequest) (*v1.DescribeRequestSystemResponse, error) {
	return &v1.DescribeRequestSystemResponse{
		MediaTypes: []string{"movie"}, Ready: true,
		Permissions: []*v1.RequestPermission{{
			Key: permissionDubbed, Name: "French versions", Description: "Ask for a movie dubbed in French.",
			MediaTypes: []string{"movie"}, Suggested: v1.RequestPermissionLevel_REQUEST_PERMISSION_LEVEL_APPROVAL,
		}},
	}, nil
}

func (l *list) Act(ctx context.Context, req *v1.RequestActionRequest) (*v1.RequestActionResponse, error) {
	if req.GetKind() == v1.RequestActionKind_REQUEST_ACTION_KIND_CREATE {
		return l.create(ctx, req)
	}
	records, err := l.host().GetRecords(ctx, []string{req.GetRecordId()})
	if err != nil {
		return nil, err
	}
	// The person decided on what was on their screen.
	if len(records) == 0 || records[0].GetRevision() != req.GetRecordRevision() || !offers(records[0], req.GetKind()) {
		return stale(req.GetRecordId()), nil
	}
	record := records[0]
	if req.GetPreview() { // writes nothing, and none of these needs input
		return formResult(&v1.RequestForm{Title: "Change this request"}), nil
	}
	switch req.GetKind() {
	case v1.RequestActionKind_REQUEST_ACTION_KIND_APPROVE:
		// The host grants the approval with the commit, because of the token.
		record.Label, record.DueAt = onTheList, timestamppb.Now()
	case v1.RequestActionKind_REQUEST_ACTION_KIND_DECLINE:
		record.Phase, record.Label = v1.RequestPhase_REQUEST_PHASE_ENDED, ""
	case v1.RequestActionKind_REQUEST_ACTION_KIND_CANCEL:
		record.Phase, record.Label = v1.RequestPhase_REQUEST_PHASE_ENDED, "Cancelled"
	}
	return l.save(ctx, req, &v1.RequestRecordWrite{Write: &v1.RequestRecordWrite_Update{Update: draw(record)}})
}

func (l *list) create(ctx context.Context, req *v1.RequestActionRequest) (*v1.RequestActionResponse, error) {
	tmdb := req.GetTitle().GetExternalIds()["tmdb"]
	if tmdb == "" { // every such movie would share one key
		return refused("unknown_title", "This movie can't be requested."), nil
	}
	version := req.GetValues().GetFields()[versionField].GetStringValue()
	if req.GetPreview() || version == "" && req.GetInteractive() {
		return form(), nil
	}
	record := &v1.RequestRecord{
		Title: req.GetTitle(), Phase: v1.RequestPhase_REQUEST_PHASE_WAITING,
		// Only one open request can hold this key.
		UniqueKeys: []string{"movie:tmdb:" + tmdb},
		// Look at it again at once: only then does it say whether it needs
		// approval.
		DueAt: timestamppb.Now(),
	}
	switch version {
	case original, "": // nobody was there to choose
	case dubbed:
		record.Permissions, record.Detail = []string{permissionDubbed}, "French"
	default:
		return &v1.RequestActionResponse{Result: &v1.RequestActionResponse_Invalid{Invalid: &v1.RequestInvalid{
			FieldErrors: map[string]string{versionField: "Choose a version."},
		}}}, nil
	}
	return l.save(ctx, req, &v1.RequestRecordWrite{Write: &v1.RequestRecordWrite_Create{Create: draw(record)}})
}

// form asks for the version. A heading holds fewer characters than the name of
// a movie may have, so it leaves the name out.
func form() *v1.RequestActionResponse {
	return formResult(&v1.RequestForm{
		Title: "Request this movie", SubmitLabel: "Request",
		Fields: []*v1.RequestField{{
			Id: versionField, Type: "select", Label: "Version", Required: true, DefaultValue: structpb.NewStringValue(original),
			Options: []*v1.RequestFieldOption{
				{Value: original, Label: "Original"},
				// The host takes this out for people who may not ask for it.
				{Value: dubbed, Label: "French", Permission: permissionDubbed},
			},
		}},
	})
}

func formResult(form *v1.RequestForm) *v1.RequestActionResponse {
	return &v1.RequestActionResponse{Result: &v1.RequestActionResponse_Form{Form: form}}
}

// save commits the answer to an action. The token ties it to the person.
func (l *list) save(ctx context.Context, req *v1.RequestActionRequest, write *v1.RequestRecordWrite) (*v1.RequestActionResponse, error) {
	records, problem, err := l.host().Commit(ctx, []*v1.RequestRecordWrite{write}, req.GetActToken())
	if err != nil {
		return nil, err
	}
	switch problem.GetCode() {
	case v1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_UNSPECIFIED: // saved
		return &v1.RequestActionResponse{Result: &v1.RequestActionResponse_Done{Done: &v1.RequestDone{RecordIds: []string{records[0].GetId()}}}}, nil
	case v1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_STALE:
		return stale(req.GetRecordId()), nil
	case v1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_DUPLICATE:
		return refused(requestsystem.RefusedRequested, "Someone already asked for it."), nil
	case v1.RequestCommitProblemCode_REQUEST_COMMIT_PROBLEM_CODE_LIMIT:
		return refused("limit", "You reached your limit for now."), nil
	}
	return refused("not_allowed", "You can't ask for this version."), nil
}

func stale(id string) *v1.RequestActionResponse {
	return &v1.RequestActionResponse{Result: &v1.RequestActionResponse_Stale{Stale: &v1.RequestStale{RecordId: id}}}
}

func refused(code, message string) *v1.RequestActionResponse {
	return &v1.RequestActionResponse{Result: &v1.RequestActionResponse_Refused{Refused: &v1.RequestRefused{Code: code, Message: message}}}
}

// offers reports whether a record has an action of this kind.
func offers(record *v1.RequestRecord, kind v1.RequestActionKind) bool {
	return slices.ContainsFunc(draw(record).GetActions(), func(action *v1.RequestAction) bool { return action.GetKind() == kind })
}

// draw offers what can be done with a record. The host shows approve and
// decline only to people who may, and cancel only to people whose request it
// is. Every client has its own words for these, in the viewer's language, so
// they carry no label.
func draw(record *v1.RequestRecord) *v1.RequestRecord {
	record.Actions = nil
	if !requestsystem.OpenPhase(record.GetPhase()) {
		return record
	}
	if record.GetApproval() == v1.RequestApproval_REQUEST_APPROVAL_PENDING {
		record.Actions = append(record.Actions,
			&v1.RequestAction{Id: "approve", Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_APPROVE, Style: "primary"},
			&v1.RequestAction{Id: "decline", Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_DECLINE, Style: "danger"})
	}
	record.Actions = append(record.Actions, &v1.RequestAction{
		Id: "cancel", Kind: v1.RequestActionKind_REQUEST_ACTION_KIND_CANCEL, Style: "danger", ConfirmText: "Cancel this request?",
	})
	return record
}

func (l *list) Handle(ctx context.Context, req *v1.HandleRequestEventsRequest) (*v1.HandleRequestEventsResponse, error) {
	out := &v1.HandleRequestEventsResponse{}
	var failed error
	for _, event := range req.GetEvents() {
		if err := l.handle(ctx, event); err != nil {
			failed = errors.Join(failed, err)
			continue // the host delivers it again
		}
		out.HandledIds = append(out.HandledIds, event.GetId())
	}
	if len(out.GetHandledIds()) == 0 && failed != nil {
		return nil, failed
	}
	return out, nil
}

func (l *list) handle(ctx context.Context, event *v1.RequestEvent) error {
	var records []*v1.RequestRecord
	var err error
	switch e := event.GetEvent().(type) {
	case *v1.RequestEvent_RecordDue:
		records, err = l.host().GetRecords(ctx, []string{e.RecordDue.GetId()})
	case *v1.RequestEvent_LibraryChanged:
		records, err = l.host().FindRecordsByTitle(ctx, e.LibraryChanged, false)
	default: // nothing on the list depends on it
		return nil
	}
	if err != nil {
		return err
	}
	for _, record := range records {
		if err := l.update(ctx, record); err != nil {
			return err
		}
	}
	return nil
}

// update draws a record as the library and its approval have it now.
func (l *list) update(ctx context.Context, record *v1.RequestRecord) error {
	title := []*v1.RequestTitle{record.GetTitle()}
	switch {
	case record.GetPhase() == v1.RequestPhase_REQUEST_PHASE_DONE:
		facts, err := l.host().LibraryFacts(ctx, title)
		if err != nil || delivered(record, facts[0]) || facts[0].GetSettling() { // a better copy may be on its way
			return err
		}
		record.Phase = v1.RequestPhase_REQUEST_PHASE_REMOVED
	case !requestsystem.OpenPhase(record.GetPhase()):
		return nil
	case record.GetApproval() == v1.RequestApproval_REQUEST_APPROVAL_PENDING:
		// Nothing to add: clients say that it waits for approval.
	default:
		// Only what this person can open is available to them. "Available"
		// for anything else would tell them of a library they may not see.
		facts, err := l.host().LibraryFactsFor(ctx, record.GetAccountId(), record.GetProfileId(), title)
		if err != nil {
			return err
		}
		record.Label = onTheList
		if delivered(record, facts[0]) {
			record.Phase, record.Label = v1.RequestPhase_REQUEST_PHASE_DONE, ""
		}
	}
	record.DueAt = nil
	// No token: nobody is acting.
	_, problem, err := l.host().Commit(ctx, []*v1.RequestRecordWrite{{Write: &v1.RequestRecordWrite_Update{Update: draw(record)}}}, "")
	if err == nil && problem != nil {
		// Someone else wrote first, or an administrator changed what the
		// person may have. The event stays unacknowledged and comes again.
		err = fmt.Errorf("nothing was saved: %v", problem.GetCode())
	}
	return err
}

// delivered reports whether the library holds what was asked for. Any copy
// answers a request for the original, but not one for the dubbed version.
func delivered(record *v1.RequestRecord, facts *v1.LibraryTitleFacts) bool {
	if !slices.Contains(record.GetPermissions(), permissionDubbed) {
		return facts.GetPresent()
	}
	return slices.ContainsFunc(facts.GetFiles(), func(file *v1.LibraryFileFacts) bool {
		return slices.Contains(file.GetAudioLanguages(), "fr")
	})
}
