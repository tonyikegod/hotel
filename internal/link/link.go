// Package link defines the messages between the VPS and a hotel's server.
//
// The hotel server always dials out (no port forwarding at the hotel). It
// keeps one long-poll request open to the VPS; while that request is open, or
// for a short lease after it ends, the VPS treats the hotel as online and
// accepts online bookings. The VPS hands booking work to the hotel through
// the poll, and the hotel posts answers back.
package link

import (
	"encoding/json"
	"strings"
	"time"

	"hms/internal/hotel"
)

// Endpoints on the VPS (all but Pair need "Authorization: Bearer <token>").
const (
	PathPair     = "/edge/v1/pair"
	PathPoll     = "/edge/v1/poll"
	PathReply    = "/edge/v1/reply"
	PathState    = "/edge/v1/state"
	PathChanges  = "/edge/v1/changes"
	PathSnapshot = "/edge/v1/snapshot"
)

// PollSeq goes with each poll (T187): the last change in the hotel's own
// records, or PollStuck when it can't send them now. The VPS then knows
// whether its copy is behind. A hotel PC from before this sends nothing.
const (
	PollSeq   = "seq"
	PollStuck = "stuck"
)

// PollTrouble goes with each poll (T241): what is wrong with the hotel PC
// itself, as Trouble… words with commas between. It is left out when all is
// well, and a hotel PC from before this never sends it.
const (
	PollTrouble   = "trouble"
	TroubleCopy   = "copy"   // its records don't reach the VPS
	TroubleBackup = "backup" // no backup for two days
	TroubleDisk   = "disk"   // the disk is nearly full
)

// Defaults shared by both sides.
const (
	PollWait = 20 * time.Second // how long the VPS holds a poll open
	Lease    = 30 * time.Second // hotel stays "online" this long after a poll
)

// Methods the VPS can call on a hotel server.
const (
	MethodHoldParty    = "hold_party"   // older PCs must decline rather than drop extra guests
	MethodHoldRooms    = "hold_rooms"   // several rooms, all or none (T160): hotel.HoldRoomsRequest -> hotel.Booking
	MethodHold         = "hold"         // params: hotel.HoldRequest   -> hotel.Booking
	MethodConfirm      = "confirm"      // params: ConfirmParams       -> hotel.Booking
	MethodRelease      = "release"      // params: RefParams           -> hotel.Booking
	MethodSyncBlocks   = "sync_blocks"  // hotel.FeedBlocks
	MethodAvailability = "availability" // params: AvailabilityParams  -> []hotel.TypeAvailability
)

// Request is a call from the VPS to a hotel server.
type Request struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Response is the hotel server's answer. Code is a hotel.Error code.
type Response struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Code   string          `json:"code,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type PollResponse struct {
	Requests []Request `json:"requests"`
}

type ReplyBatch struct {
	Responses []Response `json:"responses"`
}

type ChangeBatch struct {
	Changes []hotel.Change `json:"changes"`
}

type State struct {
	LastSeq int64 `json:"last_seq"`
}

// Snapshot is the VPS copy of a hotel, for rebuilding a replaced hotel PC.
type Snapshot struct {
	LastSeq int64          `json:"last_seq"`
	Rows    []hotel.Change `json:"rows"`
}

// What the platform says about a connection code it refuses.
const (
	PairWrong   = "pair_wrong"
	PairUsed    = "pair_used"
	PairExpired = "pair_expired"
)

// NormalCode is a connection code as it was written, however it was typed:
// small letters, spaces, and with or without the hyphen.
func NormalCode(typed string) string {
	var b strings.Builder
	for _, c := range strings.ToUpper(typed) {
		if c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteRune(c)
		}
	}
	code := b.String()
	if len(code) == 8 {
		return code[:4] + "-" + code[4:]
	}
	return code
}

type PairRequest struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

type PairResponse struct {
	Token      string `json:"token"`
	TenantSlug string `json:"tenant_slug"`
	TenantName string `json:"tenant_name"`
}

type ConfirmParams struct {
	Ref        string `json:"ref"`
	PaymentRef string `json:"payment_ref"`
	AmountKobo int64  `json:"amount_kobo"`  // paid online; 0 = pay at hotel
	By         string `json:"by,omitempty"` // who confirmed a bank transfer (T73); "" = online
}

type RefParams struct {
	Ref string `json:"ref"`
}

type AvailabilityParams struct {
	CheckIn  string `json:"check_in"`
	CheckOut string `json:"check_out"`
}
