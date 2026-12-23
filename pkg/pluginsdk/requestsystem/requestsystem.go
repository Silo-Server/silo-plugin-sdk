// Package requestsystem holds what a request_system.v1 plugin and its host
// share: permission keys, limits and shape checks. The checks look only at
// the message they are given. The host still decides who may do what, whether
// a permission was declared and whether a write fits the stored record.
package requestsystem

import pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"

// Revision is the request_system.v1 contract revision this SDK implements.
const Revision = 1

// Shared permission keys. Their settings stay when an administrator changes
// plugins. Every other key starting with "request." is reserved.
const (
	PermissionRequest = "request"
	Permission4K      = "request.4k"
	PermissionApprove = "request.approve"
)

// Media types whose titles the host finds in its libraries, so it can tell when
// a requested one arrives or is deleted. It looks movies and series up itself.
// A plugin can take requests for any other type as well.
const (
	MediaMovie     = "movie"
	MediaSeries    = "series"
	MediaAudiobook = "audiobook" // by "asin" or another ID its metadata has
	MediaEbook     = "ebook"     // by "isbn" or another ID its metadata has
)

// Refusal codes the host and older clients act on. A plugin can use any other
// code beside its message.
const (
	// RefusedRequested: an open request already covers what was asked for.
	RefusedRequested = "already_requested"
	// RefusedAvailable: the library already has it.
	RefusedAvailable = "already_available"
)

// Limits on one call or record.
const (
	MaxReadRecords  = 100
	MaxCommitWrites = 50
	MaxEvents       = 50
	MaxDataBytes    = 64 << 10
	MaxFactTitles   = 50
	MaxFoundTitles  = 50
	MaxRules        = 100 // of one media type
)

// Limits on strings shown to people, in characters.
const (
	MaxLabelRunes = 120 // names, labels and form titles
	MaxTextRunes  = 500 // details, reasons, messages, help and title names
)

// Limits on lists and identifiers.
const (
	MaxMediaTypes  = 16  // declared by a plugin
	MaxPermissions = 32  // declared by a plugin, or used by one record
	MaxFields      = 32  // fields in one form
	MaxOptions     = 200 // options of one field
	MaxParts       = 100 // parts of one record
	MaxActions     = 16  // actions of one record
	MaxUniqueKeys  = 32  // unique keys of one record
	MaxIDBytes     = 256 // record IDs, unique keys and option values
	MaxURLBytes    = 2048
	// MaxPageTokenBytes bounds next_page_token of FindTitles.
	MaxPageTokenBytes = 1024
)

// OpenPhase reports whether a record in this phase is still in progress. An
// open record holds its unique keys. Waiting, working and attention are open;
// done, ended and removed are not.
func OpenPhase(phase pluginv1.RequestPhase) bool {
	switch phase {
	case pluginv1.RequestPhase_REQUEST_PHASE_WAITING,
		pluginv1.RequestPhase_REQUEST_PHASE_WORKING,
		pluginv1.RequestPhase_REQUEST_PHASE_ATTENTION:
		return true
	}
	return false
}
