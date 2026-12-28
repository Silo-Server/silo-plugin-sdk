package requestsystem

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/structpb"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

var (
	// token is the shape of a permission key and of the other short names a
	// plugin chooses: media types, action and field ids, styles, field types,
	// external id providers and refusal codes.
	token = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)
)

// ValidateMediaType checks the shape of a media type: 1 to 64 lowercase
// letters, digits, dots, dashes or underscores. "all" is kept for clients.
func ValidateMediaType(mediaType string) error {
	if !token.MatchString(mediaType) || mediaType == "all" {
		return fmt.Errorf("invalid media type %q", mediaType)
	}
	return nil
}

// ValidatePermissionKey checks a permission key: 1 to 64 lowercase letters,
// digits, dots, dashes or underscores. A key starting with "request." must be
// one of the shared keys.
func ValidatePermissionKey(key string) error {
	if !token.MatchString(key) {
		return fmt.Errorf("permission key %q must be 1 to 64 lowercase letters, digits, dots, dashes or underscores", key)
	}
	if strings.HasPrefix(key, "request.") && key != Permission4K && key != PermissionApprove {
		return fmt.Errorf("permission key %q: keys starting with \"request.\" are reserved", key)
	}
	return nil
}

// ValidateDescription checks a Describe response.
func ValidateDescription(resp *pluginv1.DescribeRequestSystemResponse) error {
	if resp == nil {
		return errors.New("description is required")
	}
	if len(resp.GetMediaTypes()) == 0 {
		return errors.New("at least one media type is required")
	}
	if len(resp.GetMediaTypes()) > MaxMediaTypes {
		return fmt.Errorf("more than %d media types", MaxMediaTypes)
	}
	for i, mediaType := range resp.GetMediaTypes() {
		if err := ValidateMediaType(mediaType); err != nil {
			return err
		}
		if slices.Contains(resp.GetMediaTypes()[:i], mediaType) {
			return fmt.Errorf("duplicate media type %q", mediaType)
		}
	}
	if err := checkMediaTypeNames(resp); err != nil {
		return err
	}
	if len(resp.GetPermissions()) > MaxPermissions {
		return fmt.Errorf("more than %d permissions", MaxPermissions)
	}
	seen := map[string]bool{}
	for _, permission := range resp.GetPermissions() {
		key := permission.GetKey()
		if err := ValidatePermissionKey(key); err != nil {
			return err
		}
		if seen[key] {
			return fmt.Errorf("duplicate permission %q", key)
		}
		seen[key] = true
		if err := errors.Join(
			requiredLine("name", permission.GetName()),
			optionalText("description", permission.GetDescription()),
			checkMediaTypes(permission.GetMediaTypes(), resp.GetMediaTypes()),
		); err != nil {
			return fmt.Errorf("permission %q: %w", key, err)
		}
	}
	if !resp.GetReady() {
		return requiredText("problem", resp.GetProblem())
	}
	return optionalText("problem", resp.GetProblem())
}

// checkMediaTypeNames wants a name for every type a client has no word for.
func checkMediaTypeNames(resp *pluginv1.DescribeRequestSystemResponse) error {
	names := resp.GetMediaTypeNames()
	for mediaType, name := range names {
		if !slices.Contains(resp.GetMediaTypes(), mediaType) {
			return fmt.Errorf("a name for media type %q, which is not declared", mediaType)
		}
		if err := requiredLine("media type name", name); err != nil {
			return err
		}
	}
	for _, mediaType := range resp.GetMediaTypes() {
		if names[mediaType] == "" && mediaType != MediaMovie && mediaType != MediaSeries {
			return fmt.Errorf("media type %q needs a name", mediaType)
		}
	}
	return nil
}

// ValidateFoundTitles checks a FindTitles response for one media type.
func ValidateFoundTitles(mediaType string, resp *pluginv1.FindRequestTitlesResponse) error {
	if len(resp.GetTitles()) > MaxFoundTitles {
		return fmt.Errorf("more than %d titles", MaxFoundTitles)
	}
	for _, match := range resp.GetTitles() {
		if err := validateTitle(match.GetTitle()); err != nil {
			return err
		}
		if match.GetTitle().GetMediaType() != mediaType {
			return fmt.Errorf("a title of media type %q in an answer about %q", match.GetTitle().GetMediaType(), mediaType)
		}
		if err := errors.Join(
			optionalText("description", match.GetDescription()),
			optionalLine("content rating", match.GetContentRating()),
			checkImageURL(match.GetImageUrl()),
		); err != nil {
			return err
		}
	}
	if len(resp.GetNextPageToken()) > MaxPageTokenBytes {
		return fmt.Errorf("next page token is longer than %d bytes", MaxPageTokenBytes)
	}
	return nil
}

func checkImageURL(value string) error {
	if value == "" {
		return nil
	}
	address, err := url.Parse(value)
	if err != nil || address.Scheme != "https" || address.Hostname() == "" || address.User != nil || len(value) > MaxURLBytes {
		return fmt.Errorf("image url must be an https address of at most %d bytes", MaxURLBytes)
	}
	return nil
}

func checkMediaTypes(got, allowed []string) error {
	seen := map[string]bool{}
	for _, mediaType := range got {
		if !slices.Contains(allowed, mediaType) || seen[mediaType] {
			return fmt.Errorf("unsupported or duplicate media type %q", mediaType)
		}
		seen[mediaType] = true
	}
	return nil
}

// ValidateActionResponse checks an Act response. A field type this SDK does
// not know is accepted, because clients skip it or send the person to the web.
func ValidateActionResponse(resp *pluginv1.RequestActionResponse) error {
	switch result := resp.GetResult().(type) {
	case *pluginv1.RequestActionResponse_Form:
		return validateForm(result.Form)
	case *pluginv1.RequestActionResponse_Done:
		ids := result.Done.GetRecordIds()
		if len(ids) > MaxCommitWrites {
			return fmt.Errorf("more than %d record ids", MaxCommitWrites)
		}
		for _, id := range ids {
			if err := requiredID("record id", id); err != nil {
				return err
			}
		}
		return optionalText("message", result.Done.GetMessage())
	case *pluginv1.RequestActionResponse_Invalid:
		fieldErrors := result.Invalid.GetFieldErrors()
		if len(fieldErrors) == 0 || len(fieldErrors) > MaxFields {
			return fmt.Errorf("an invalid result needs 1 to %d field errors", MaxFields)
		}
		return checkFieldErrors(fieldErrors)
	case *pluginv1.RequestActionResponse_Refused:
		if !token.MatchString(result.Refused.GetCode()) {
			return fmt.Errorf("invalid refusal code %q", result.Refused.GetCode())
		}
		return requiredText("refusal message", result.Refused.GetMessage())
	case *pluginv1.RequestActionResponse_Stale:
		return requiredID("stale record id", result.Stale.GetRecordId())
	}
	return errors.New("action response has no result")
}

// ValidateRuleForm checks a RuleForm response.
func ValidateRuleForm(resp *pluginv1.RequestRuleFormResponse) error {
	if len(resp.GetForm().GetFields()) == 0 {
		return errors.New("a rule form needs a field")
	}
	if err := validateForm(resp.GetForm()); err != nil {
		return err
	}
	return checkFieldErrors(resp.GetFieldErrors())
}

// ValidateRuleDescriptions checks a DescribeRules response about this many
// rules.
func ValidateRuleDescriptions(rules int, resp *pluginv1.DescribeRequestRulesResponse) error {
	if len(resp.GetRules()) != rules {
		return fmt.Errorf("%d rules described, want %d", len(resp.GetRules()), rules)
	}
	for _, rule := range resp.GetRules() {
		if err := errors.Join(
			checkText("rule summary", rule.GetSummary(), MaxTextRunes, false),
			optionalText("rule problem", rule.GetProblem()),
		); err != nil {
			return err
		}
	}
	if len(resp.GetOutcomes()) > MaxParts {
		return fmt.Errorf("more than %d outcomes", MaxParts)
	}
	for _, outcome := range resp.GetOutcomes() {
		if err := errors.Join(
			requiredLine("outcome label", outcome.GetLabel()),
			optionalText("outcome detail", outcome.GetDetail()),
		); err != nil {
			return err
		}
		if len(outcome.GetRuleId()) > MaxIDBytes {
			return fmt.Errorf("rule id is longer than %d bytes", MaxIDBytes)
		}
	}
	return nil
}

func checkFieldErrors(fieldErrors map[string]string) error {
	if len(fieldErrors) > MaxFields {
		return fmt.Errorf("more than %d field errors", MaxFields)
	}
	for field, message := range fieldErrors {
		if !token.MatchString(field) {
			return fmt.Errorf("invalid field id %q", field)
		}
		if err := requiredText("field error", message); err != nil {
			return err
		}
	}
	return nil
}

func validateForm(form *pluginv1.RequestForm) error {
	if err := errors.Join(
		optionalLine("form title", form.GetTitle()),
		optionalLine("submit label", form.GetSubmitLabel()),
	); err != nil {
		return err
	}
	if len(form.GetFields()) > MaxFields {
		return fmt.Errorf("more than %d form fields", MaxFields)
	}
	seen := map[string]bool{}
	for _, field := range form.GetFields() {
		id := field.GetId()
		if !token.MatchString(id) || seen[id] {
			return fmt.Errorf("invalid or duplicate field id %q", id)
		}
		seen[id] = true
		if err := validateField(field); err != nil {
			return fmt.Errorf("field %q: %w", id, err)
		}
	}
	return nil
}

func validateField(field *pluginv1.RequestField) error {
	kind := field.GetType()
	if !token.MatchString(kind) {
		return fmt.Errorf("invalid type %q", kind)
	}
	label := requiredLine
	if kind == "info" {
		label = optionalLine
		if field.GetLabel() == "" && field.GetHelp() == "" {
			return errors.New("an info field needs a label or help")
		}
	}
	if err := errors.Join(label("label", field.GetLabel()), optionalText("help", field.GetHelp())); err != nil {
		return err
	}
	if len(field.GetOptions()) > MaxOptions {
		return fmt.Errorf("more than %d options", MaxOptions)
	}
	values := map[string]bool{}
	for _, option := range field.GetOptions() {
		value := option.GetValue()
		if err := requiredID("option value", value); err != nil {
			return err
		}
		if values[value] {
			return fmt.Errorf("duplicate option %q", value)
		}
		values[value] = true
		if err := errors.Join(
			requiredLine("option label", option.GetLabel()),
			optionalText("disabled reason", option.GetDisabledReason()),
		); err != nil {
			return err
		}
		if option.GetPermission() != "" {
			if err := ValidatePermissionKey(option.GetPermission()); err != nil {
				return err
			}
		}
	}
	if (kind == "select" || kind == "multiselect") && len(values) == 0 {
		return fmt.Errorf("a %s field needs options", kind)
	}
	return validateDefault(kind, field.GetDefaultValue(), values)
}

// validateDefault checks that a default suits its field type. An absent or
// null default is always allowed.
func validateDefault(kind string, value *structpb.Value, options map[string]bool) error {
	if _, null := value.GetKind().(*structpb.Value_NullValue); null || value.GetKind() == nil {
		return nil
	}
	offered := func(v *structpb.Value) bool {
		s, ok := v.GetKind().(*structpb.Value_StringValue)
		return ok && options[s.StringValue]
	}
	switch kind {
	case "select":
		if !offered(value) {
			return errors.New("default is not one of the options")
		}
	case "multiselect":
		list, ok := value.GetKind().(*structpb.Value_ListValue)
		if !ok || slices.ContainsFunc(list.ListValue.GetValues(), func(v *structpb.Value) bool { return !offered(v) }) {
			return errors.New("default must be a list of options")
		}
	case "toggle":
		if _, ok := value.GetKind().(*structpb.Value_BoolValue); !ok {
			return errors.New("default must be true or false")
		}
	case "text", "info":
		s, ok := value.GetKind().(*structpb.Value_StringValue)
		if !ok {
			return errors.New("default must be a string")
		}
		return optionalText("default", s.StringValue)
	}
	return nil
}

// ValidateRecordWrite checks the shape of one write. A create must leave the
// host's fields empty. An update names the record by id and revision and
// carries all of the plugin's fields; the host ignores the other fields it
// owns, so a record that was just read can be sent back.
func ValidateRecordWrite(write *pluginv1.RequestRecordWrite) error {
	switch w := write.GetWrite().(type) {
	case *pluginv1.RequestRecordWrite_Create:
		r := w.Create
		if r.GetId() != "" || r.GetRevision() != 0 || r.GetAccountId() != "" || r.GetProfileId() != "" ||
			r.GetOrigin() != "" || r.GetApproval() != pluginv1.RequestApproval_REQUEST_APPROVAL_UNSPECIFIED ||
			r.GetCreatedAt() != nil || r.GetUpdatedAt() != nil {
			return errors.New("a new record must leave the host's fields empty")
		}
		return validateRecord(r)
	case *pluginv1.RequestRecordWrite_Update:
		if err := validateRef(w.Update.GetId(), w.Update.GetRevision()); err != nil {
			return err
		}
		return validateRecord(w.Update)
	case *pluginv1.RequestRecordWrite_Delete:
		return validateRef(w.Delete.GetId(), w.Delete.GetRevision())
	}
	return errors.New("record write has no create, update or delete")
}

func validateRef(id string, revision int64) error {
	if revision < 1 {
		return errors.New("record revision is required")
	}
	return requiredID("record id", id)
}

func validateRecord(record *pluginv1.RequestRecord) error {
	if record.GetFailed() && record.GetPhase() != pluginv1.RequestPhase_REQUEST_PHASE_ENDED {
		return errors.New("only an ended request can be marked failed")
	}
	if err := validateTitle(record.GetTitle()); err != nil {
		return err
	}
	if len(record.GetSeasons()) > 0 && record.GetTitle().GetMediaType() != MediaSeries {
		return errors.New("only a series has seasons")
	}
	seasons := map[int32]bool{}
	for _, season := range record.GetSeasons() {
		if season < 0 || seasons[season] {
			return fmt.Errorf("negative or duplicate season %d", season)
		}
		seasons[season] = true
	}
	if len(record.GetPermissions()) > MaxPermissions {
		return fmt.Errorf("more than %d permissions", MaxPermissions)
	}
	permissions := map[string]bool{}
	for _, key := range record.GetPermissions() {
		if err := ValidatePermissionKey(key); err != nil {
			return err
		}
		if permissions[key] {
			return fmt.Errorf("duplicate permission %q", key)
		}
		permissions[key] = true
	}
	if err := errors.Join(
		validatePhase(record.GetPhase()),
		optionalLine("label", record.GetLabel()),
		optionalText("detail", record.GetDetail()),
		optionalText("reason", record.GetReason()),
	); err != nil {
		return err
	}
	if len(record.GetParts()) > MaxParts {
		return fmt.Errorf("more than %d parts", MaxParts)
	}
	for _, part := range record.GetParts() {
		if err := errors.Join(
			requiredLine("part label", part.GetLabel()),
			validatePhase(part.GetPhase()),
			optionalText("part detail", part.GetDetail()),
		); err != nil {
			return err
		}
		if part.GetDone() < 0 || part.GetTotal() < 0 || part.GetTotal() > 0 && part.GetDone() > part.GetTotal() {
			return fmt.Errorf("part %q: invalid progress", part.GetLabel())
		}
	}
	if err := validateActions(record.GetActions()); err != nil {
		return err
	}
	if len(record.GetUniqueKeys()) > MaxUniqueKeys {
		return fmt.Errorf("more than %d unique keys", MaxUniqueKeys)
	}
	keys := map[string]bool{}
	for _, key := range record.GetUniqueKeys() {
		if err := requiredID("unique key", key); err != nil {
			return err
		}
		if keys[key] {
			return fmt.Errorf("duplicate unique key %q", key)
		}
		keys[key] = true
	}
	if due := record.GetDueAt(); due != nil {
		if err := due.CheckValid(); err != nil {
			return fmt.Errorf("due_at: %w", err)
		}
	}
	if len(record.GetData()) > MaxDataBytes {
		return fmt.Errorf("data is larger than %d bytes", MaxDataBytes)
	}
	return nil
}

func validateTitle(title *pluginv1.RequestTitle) error {
	if err := ValidateMediaType(title.GetMediaType()); err != nil {
		return err
	}
	if len(title.GetExternalIds()) == 0 {
		return errors.New("title needs an external id")
	}
	for provider, id := range title.GetExternalIds() {
		if !token.MatchString(provider) {
			return fmt.Errorf("invalid external id provider %q", provider)
		}
		if err := requiredID("external id", id); err != nil {
			return err
		}
	}
	if title.GetYear() < 0 {
		return errors.New("title year is negative")
	}
	if strings.TrimSpace(title.GetName()) == "" {
		return errors.New("title name is required")
	}
	return errors.Join(
		checkText("title name", title.GetName(), MaxTextRunes, false),
		checkText("title creator", title.GetCreator(), MaxTextRunes, false),
	)
}

func validatePhase(phase pluginv1.RequestPhase) error {
	if _, known := pluginv1.RequestPhase_name[int32(phase)]; !known || phase == pluginv1.RequestPhase_REQUEST_PHASE_UNSPECIFIED {
		return fmt.Errorf("unknown or unspecified phase %d", phase)
	}
	return nil
}

func validateActions(actions []*pluginv1.RequestAction) error {
	if len(actions) > MaxActions {
		return fmt.Errorf("more than %d actions", MaxActions)
	}
	seen := map[string]bool{}
	for _, action := range actions {
		id := action.GetId()
		if !token.MatchString(id) || seen[id] {
			return fmt.Errorf("invalid or duplicate action id %q", id)
		}
		seen[id] = true
		kind := action.GetKind()
		if _, known := pluginv1.RequestActionKind_name[int32(kind)]; !known || kind == pluginv1.RequestActionKind_REQUEST_ACTION_KIND_UNSPECIFIED {
			return fmt.Errorf("action %q: unknown or unspecified kind %d", id, kind)
		}
		if action.GetPermission() != "" {
			if err := ValidatePermissionKey(action.GetPermission()); err != nil {
				return fmt.Errorf("action %q: %w", id, err)
			}
		} else if kind == pluginv1.RequestActionKind_REQUEST_ACTION_KIND_OTHER {
			return fmt.Errorf("action %q: an action of kind OTHER must name a permission", id)
		}
		if style := action.GetStyle(); style != "" && !token.MatchString(style) {
			return fmt.Errorf("action %q: invalid style %q", id, style)
		}
		checkLabel := optionalLine // clients have their own word for a known kind
		if kind == pluginv1.RequestActionKind_REQUEST_ACTION_KIND_OTHER {
			checkLabel = requiredLine
		}
		if err := errors.Join(
			checkLabel("label", action.GetLabel()),
			optionalText("confirm text", action.GetConfirmText()),
		); err != nil {
			return fmt.Errorf("action %q: %w", id, err)
		}
	}
	return nil
}

// ValidateNotification checks a NotifyRequest call.
func ValidateNotification(req *pluginv1.NotifyRequestRequest) error {
	if audience := req.GetAudience(); audience != "requester" && audience != "approvers" {
		return fmt.Errorf("unknown notification audience %q", audience)
	}
	switch req.GetKind() {
	case "submitted", "approved", "declined", "available", "failed", "other":
	default:
		return fmt.Errorf("unknown notification kind %q", req.GetKind())
	}
	return errors.Join(
		requiredID("record id", req.GetRecordId()),
		requiredText("notification text", req.GetText()),
		requiredID("dedupe key", req.GetDedupeKey()),
	)
}

func requiredID(name, value string) error {
	if value == "" || len(value) > MaxIDBytes || !utf8.ValidString(value) {
		return fmt.Errorf("%s must be 1 to %d bytes", name, MaxIDBytes)
	}
	return nil
}

func requiredLine(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", name)
	}
	return optionalLine(name, value)
}

func optionalLine(name, value string) error {
	return checkText(name, value, MaxLabelRunes, false)
}

func requiredText(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", name)
	}
	return optionalText(name, value)
}

func optionalText(name, value string) error {
	return checkText(name, value, MaxTextRunes, true)
}

// checkText bounds a string shown to people. multiline allows line breaks and
// tabs; no other control character is ever allowed.
func checkText(name, value string, limit int, multiline bool) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s is not valid UTF-8", name)
	}
	if utf8.RuneCountInString(value) > limit {
		return fmt.Errorf("%s is longer than %d characters", name, limit)
	}
	for _, r := range value {
		if multiline && (r == '\n' || r == '\t') {
			continue
		}
		if unicode.IsControl(r) || !multiline && unicode.In(r, unicode.Zl, unicode.Zp) {
			return fmt.Errorf("%s contains a control character or line break", name)
		}
	}
	return nil
}
