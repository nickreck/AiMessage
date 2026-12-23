// Package wire is version 1 of the Guild cloud contract: the JSON the cloud service, the Mac
// daemon and the iOS app send each other. Every route lives under /v1 and is authorized by
// "Authorization: Bearer <GitHub user token>"; GET /healthz needs no sign-in. The admin
// dashboard's page and its sign-in fragments live under /admin.
package wire

import (
	"encoding/json"
	"time"
)

// MaxBody is the largest JSON request body the service reads; a larger one gets 413.
const MaxBody = 1 << 20

// Error codes, sent as Error.Code.
const (
	// CodeGitHub: GitHub rejected the token, or there was none (401).
	CodeGitHub = "github"
	// CodeRepo: the caller lacks the repo access the route needs: pull to read, push to write or
	// send commands (403).
	CodeRepo = "repo"
	// CodeGitHubUnreachable: GitHub could not be asked and no recent answer was at hand (503).
	CodeGitHubUnreachable = "github_unreachable"
	// CodeMachine: the machine is bound to another account, is not the caller's, or does not sync
	// the repo (403 or 409).
	CodeMachine = "machine"
	// CodeOwnerOnly: only the account that owns the target record may send this action, as only a
	// commission's owner may skip a piece (403).
	CodeOwnerOnly = "owner_only"
	// CodeNotOwner: another machine owns this record (409).
	CodeNotOwner = "not_owner"
	// CodeTooLarge: the request body is over MaxBody, or over the route's own smaller limit
	// (413).
	CodeTooLarge = "too_large"
	// CodeBadRequest: the request is malformed (400).
	CodeBadRequest = "bad_request"
	// CodeNotFound: the record or command does not exist (404).
	CodeNotFound = "not_found"
	// CodeAnswered: the command already has its result (409).
	CodeAnswered = "answered"
	// CodeTooManyDevices: the account already has MaxPhones phones live in the repo's presence
	// (429).
	CodeTooManyDevices = "too_many_devices"
	// CodeInternal: the service failed (500).
	CodeInternal = "internal"
)

// Error is the body of every error response.
type Error struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

// Me is GET /v1/me: the signed-in GitHub account.
type Me struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
}

// MachineBind is the body of POST /v1/machines. It binds the machine to the caller's account;
// binding it again updates its name and repos.
type MachineBind struct {
	MachineID string   `json:"machine_id"`
	Name      string   `json:"name"`
	Repos     []string `json:"repos"`
}

// MaxMachineName is the longest machine name, in bytes; a longer one gets 400.
const MaxMachineName = 200

// Machine is one of the caller's machines, as GET /v1/machines lists them.
type Machine struct {
	MachineID  string    `json:"machine_id"`
	Name       string    `json:"name"`
	Repos      []string  `json:"repos"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// RecordPut is the body of PUT /v1/repos/{o}/{r}/records/{kind}/{id}.
type RecordPut struct {
	MachineID string `json:"machine_id"`
	// Version orders writes of one record (unix nanoseconds); a write at or below the stored
	// version changes nothing.
	Version int64           `json:"version"`
	Deleted bool            `json:"deleted"`
	Body    json.RawMessage `json:"body"`
}

// Record is a stored record, as the service returns and streams it.
type Record struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	MachineID string `json:"machine_id"`
	Login     string `json:"login"`
	Version   int64  `json:"version"`
	Deleted   bool   `json:"deleted"`
	// Seq is the repo's sequence number of the write, and the feed's event id.
	Seq       int64           `json:"seq"`
	UpdatedAt time.Time       `json:"updated_at"`
	Body      json.RawMessage `json:"body"`
}

// RecordPage is GET /v1/repos/{o}/{r}/records: the records written after the asked seq, in seq
// order. Next is the seq to ask after for the next page (the asked one when the page is empty);
// a page shorter than the limit is the last.
type RecordPage struct {
	Records []Record `json:"records"`
	Next    int64    `json:"next"`
}

// Page sizes of GET /v1/repos/{o}/{r}/records: DefaultRecordPage records without a limit, and a
// limit of 1 to MaxRecordPage.
const (
	DefaultRecordPage = 200
	MaxRecordPage     = 500
)

// Feed event names. A record event carries a Record and its seq as the event id, a command
// event a Command for the reading machine to run, and a command_result event a Command that has
// its result.
const (
	EventRecord        = "record"
	EventCommand       = "command"
	EventCommandResult = "command_result"
)

// CommandPost is the body of POST /v1/repos/{o}/{r}/commands. ID is the target record's id, or
// the machine id for KindMachine. The same IdemKey from the same account in the same repo
// returns the command already sent.
type CommandPost struct {
	Kind    string          `json:"kind"`
	ID      string          `json:"id"`
	Action  string          `json:"action"`
	Args    json.RawMessage `json:"args"`
	IdemKey string          `json:"idem_key"`
}

// MaxIdemKey is the longest idempotency key, in bytes; an empty or longer one gets 400.
const MaxIdemKey = 256

// Command states. A command is pending until the owning machine posts its result.
const (
	StatusPending  = "pending"
	StatusDone     = "done"
	StatusRejected = "rejected"
	StatusFailed   = "failed"
)

// Command is a command and, once the owning machine has answered, its result.
type Command struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	TargetID  string          `json:"target_id"`
	Action    string          `json:"action"`
	Args      json.RawMessage `json:"args"`
	Login     string          `json:"login"`
	Status    string          `json:"status"`
	Message   string          `json:"message"`
	WorkID    string          `json:"work_id,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// CommandResult is the body of POST /v1/repos/{o}/{r}/commands/{cid}/result. Status is done,
// rejected (the item refused, say a question already answered) or failed; WorkID names the work
// item a work.create made.
type CommandResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	WorkID  string `json:"work_id,omitempty"`
}

// EventPresence is the feed event that carries the repo's Presence. It has no id and is not
// replayed: a feed sends the current snapshot when it starts and again whenever it changes.
const EventPresence = "presence"

// MaxPresenceItems is the most items one machine may say it is looking at in one repo.
const MaxPresenceItems = 16

// Presence devices. A Mac reports with the id of a machine bound to the account; a phone with its
// own id, which binds to nothing. An empty device means a Mac.
const (
	DeviceMac   = "mac"
	DevicePhone = "phone"
)

// MaxPhones is the most phones one account may have live in one repo's presence.
const MaxPhones = 8

// PresencePut is the body of PUT /v1/repos/{o}/{r}/presence: everything the machine shows of
// the repo now. It replaces what the machine said before; an empty Items means nothing.
type PresencePut struct {
	MachineID string         `json:"machine_id"`
	Device    string         `json:"device,omitempty"`
	Items     []PresenceItem `json:"items"`
}

// PresenceItem is one work item or session on screen. Active means its viewer is typing or
// sending in it, not only watching.
type PresenceItem struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Active bool   `json:"active"`
}

// Presence is who is looking at what in a repo: the presence feed event and the answer to a
// presence PUT. Viewers are sorted by kind, id, login and machine.
type Presence struct {
	Viewers []Viewer `json:"viewers"`
}

// Viewer is one account's machine looking at one item. Device is DeviceMac or DevicePhone. Since
// is when that machine started looking at it, kept across heartbeats while the item stays on its
// screen.
type Viewer struct {
	Login     string    `json:"login"`
	MachineID string    `json:"machine_id"`
	Device    string    `json:"device,omitempty"`
	Kind      string    `json:"kind"`
	ID        string    `json:"id"`
	Active    bool      `json:"active"`
	Since     time.Time `json:"since"`
}

// Push environments: the APNs server a device token belongs to.
const (
	PushSandbox    = "sandbox"
	PushProduction = "production"
)

// PushDevice is the body of PUT /v1/repos/{o}/{r}/push/{device}: a phone's APNs token for the
// repo. Teammates asks for notifications about other accounts' items too. DELETE of the same path
// unregisters the device. Read access is enough for both.
type PushDevice struct {
	DeviceID    string `json:"device_id"`
	Token       string `json:"token"`
	Environment string `json:"environment"`
	Teammates   bool   `json:"teammates"`
}

// Reply kinds: what a reply answers.
const (
	ReplyAnalytics      = "analytics.report"
	ReplyShipText       = "ship.text"
	ReplyMachineOptions = "machine.options"
)

// Reply states. An error reply says why in Error and has no body.
const (
	ReplyOK    = "ok"
	ReplyError = "error"
)

// ReplyLife is how long the service keeps a reply after its last write.
const ReplyLife = 7 * 24 * time.Hour

// MaxReplies is the most replies the service keeps for one account; a new one drops the oldest.
const MaxReplies = 200

// Reply is a machine's answer to a command that asks for one (analytics.report, session.ship_text,
// machine.options). Body is the answer itself: the Mac's own JSON for the asked route, unchanged,
// or for machine.options its tools, models, efforts by tool and the repo's branches.
type Reply struct {
	CommandID string          `json:"command_id"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	Error     string          `json:"error,omitempty"`
	Body      json.RawMessage `json:"body,omitempty"`
}

// ReplyPut is the body of PUT /v1/me/records/reply/{id}, where id is the command's. Only the
// machine that runs the command writes it, while the command is pending; the reply belongs to the
// account that sent the command.
type ReplyPut struct {
	MachineID string `json:"machine_id"`
	Body      Reply  `json:"body"`
}

// StoredReply is a reply as the service keeps it, and GET /v1/me/records/reply/{id}. Only the
// account that sent the command may read it; to anyone else it does not exist (404).
type StoredReply struct {
	Reply
	MachineID string    `json:"machine_id"`
	UpdatedAt time.Time `json:"updated_at"`
}
