package fulfillment

import (
	"errors"
	"slices"
	"strings"

	v1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/proto"
)

// ResultsFeature opts a revision 1 capability into result binding. The host
// opts in independently by sending a present FulfillmentHost.
const ResultsFeature = "results.v1"

// SupportsResults checks the installed capability before a host uses results.v1.
func SupportsResults(d *v1.RequestFulfillmentDescriptor) bool {
	return d.GetRevision() == 1 && slices.Contains(d.GetFeatures(), ResultsFeature)
}

// Built-in evidence names. Height covers both exact and upper bounds.
// Further facts require an agreed, namespaced property key such as "media.codec".
const (
	EvidenceHeight        = "height"
	EvidenceAudioLanguage = "audio_language"
	EvidenceEdition       = "edition"
	EvidenceDynamicRange  = "dynamic_range"
)

// These roles let hosts apply policies and redact private choices without
// interpreting the plugin's configuration keys.
const (
	FieldRoleProfile = "profile"
	FieldRoleFolder  = "folder"
)

func validAttributes(a *v1.FulfillmentAttributes) bool {
	if a == nil {
		return true
	}
	if len(a.ProtoReflect().GetUnknown()) != 0 || a.Height < 0 || a.Height > 32768 ||
		a.MaxHeight < 0 || a.MaxHeight > 32768 || (a.Height != 0 && a.MaxHeight != 0) ||
		!safeText(a.AudioLanguage) || !safeText(a.Edition) || !safeText(a.DynamicRange) || len(a.Properties) > MaxJobs {
		return false
	}
	for key, value := range a.Properties {
		ns, name, ok := strings.Cut(key, ".")
		if !ok || ns == "" || name == "" || !id.MatchString(key) || value == "" || !safeText(value) {
			return false
		}
	}
	return true
}

// CheckEvidence rejects any constraint a host cannot verify. Unknown advertised
// facts are harmless, but an unknown requirement must never be ignored.
func CheckEvidence(host *v1.FulfillmentHost, a *v1.FulfillmentAttributes) error {
	if host == nil || len(host.Evidence) > MaxJobs || !validAttributes(a) {
		return errors.New("invalid fulfillment evidence contract")
	}
	for _, key := range host.Evidence {
		if !id.MatchString(key) {
			return errors.New("invalid fulfillment evidence key")
		}
	}
	supports := func(key string) bool { return slices.Contains(host.Evidence, key) }
	if (a.GetHeight() != 0 || a.GetMaxHeight() != 0) && !supports(EvidenceHeight) ||
		a.GetAudioLanguage() != "" && !supports(EvidenceAudioLanguage) ||
		a.GetEdition() != "" && !supports(EvidenceEdition) ||
		a.GetDynamicRange() != "" && !supports(EvidenceDynamicRange) {
		return errors.New("host cannot verify the requested file attributes")
	}
	for key := range a.GetProperties() {
		if !supports(key) {
			return errors.New("host cannot verify a requested file property")
		}
	}
	return nil
}

// FileEvidence contains normalized observations for one present, eligible
// file. The host determines title, season, access and availability first.
type FileEvidence struct {
	Height         int32
	AudioLanguages []string
	Edition        string
	DynamicRange   string
	Properties     map[string]string
}

// MatchesFile tests all requested facts on one file. A zero observed height
// cannot satisfy a ceiling. The caller normalizes language tags and values.
func MatchesFile(a *v1.FulfillmentAttributes, file FileEvidence) bool {
	if !validAttributes(a) || a.GetHeight() != 0 && a.Height != file.Height ||
		a.GetMaxHeight() != 0 && (file.Height <= 0 || file.Height > a.MaxHeight) ||
		a.GetAudioLanguage() != "" && !slices.Contains(file.AudioLanguages, a.AudioLanguage) ||
		a.GetEdition() != "" && a.Edition != file.Edition ||
		a.GetDynamicRange() != "" && a.DynamicRange != file.DynamicRange {
		return false
	}
	for key, value := range a.GetProperties() {
		if file.Properties[key] != value {
			return false
		}
	}
	return true
}

func validVariant(v *v1.FulfillmentVariant) bool {
	if !id.MatchString(v.GetId()) || !safeText(v.Label) || !validAttributes(v.Attributes) {
		return false
	}
	if v.ResultId == "" {
		return !v.Requestable && !extended(v.Attributes)
	}
	return id.MatchString(v.ResultId) && !v.Is_4K && (!v.Requestable || v.Label != "")
}

func extended(a *v1.FulfillmentAttributes) bool {
	return a != nil && (a.MaxHeight != 0 || len(a.Properties) != 0 || len(a.ProtoReflect().GetUnknown()) != 0)
}

// ValidateDescriptionForHost checks the negotiated response, including
// whether the host can prove every offered result. Pass nil for legacy calls.
func ValidateDescriptionForHost(host *v1.FulfillmentHost, d *v1.DescribeConnectionResponse) error {
	if err := ValidateDescription(d); err != nil {
		return err
	}
	for _, v := range d.Variants {
		if (v.ResultId != "") != (host != nil) {
			return errors.New("fulfillment result negotiation mismatch")
		}
		if host != nil {
			if err := CheckEvidence(host, v.Attributes); err != nil {
				return err
			}
		}
	}
	return nil
}

// EqualRequirements compares two sets of file requirements. Absent and
// empty both mean unrestricted. Unknown constraints never establish equality.
func EqualRequirements(a, b *v1.FulfillmentAttributes) bool {
	if !validAttributes(a) || !validAttributes(b) {
		return false
	}
	if a == nil || b == nil {
		return proto.Size(a) == 0 && proto.Size(b) == 0
	}
	return proto.Equal(a, b)
}

// BindAction freezes an authorized variant without aliasing the description.
// The host checks Requestable for explicit picks and applies its own policy.
func BindAction(a *v1.FulfillmentAction, v *v1.FulfillmentVariant) error {
	if a == nil || !validVariant(v) || v.ResultId == "" || a.VariantId != "" && a.VariantId != v.Id ||
		a.ResultId != "" && (a.ResultId != v.ResultId || !EqualRequirements(a.Attributes, v.Attributes)) ||
		a.ResultId == "" && a.Attributes != nil {
		return errors.New("invalid or changed fulfillment result")
	}
	a.VariantId = v.Id
	a.ResultId = v.ResultId
	a.Attributes = proto.CloneOf(v.Attributes)
	return nil
}

// UsesResults reports whether a saved job requires the results.v1 protocol.
// Never strip these fields to dispatch or poll through an older provider.
func UsesResults(j *v1.FulfillmentJob) bool {
	return j.GetResultId() != "" || j.GetRecovery() != nil || extended(j.GetAttributes())
}

// ValidateAction checks a result binding before resolving choices, validating
// a destination or planning. Legacy actions carry neither result field.
func ValidateAction(host *v1.FulfillmentHost, a *v1.FulfillmentAction) error {
	if host == nil {
		if a.GetResultId() != "" || a.GetAttributes() != nil {
			return errors.New("unnegotiated action requirement")
		}
		return nil
	}
	if !id.MatchString(a.GetResultId()) || !id.MatchString(a.GetVariantId()) {
		return errors.New("action requires an authorized variant and result")
	}
	return CheckEvidence(host, a.Attributes)
}

// Within one capability the same logical result must mean the same thing
// even when different connections or aliases can deliver it.
type resultBindings map[string]*v1.FulfillmentAttributes

func (b resultBindings) add(result string, attrs *v1.FulfillmentAttributes) error {
	if result == "" {
		return nil
	}
	if prior, ok := b[result]; ok && !EqualRequirements(prior, attrs) {
		return errors.New("inconsistent requirements for one result")
	}
	b[result] = attrs
	return nil
}
