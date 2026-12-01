// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"crypto/hmac"
	"crypto/sha256"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// Access and climate (added in v0.11.0): a hub's access service keeps door codes and heating and
// cooling in step with stays. It is a separate process from the TV agent, with its own credential,
// and the TV agent never sees anything in this file.
//
// The control plane publishes each hub a schedule of upcoming stays. The access service stores the
// newest one and enforces it locally, so a guest still gets in, and a departed guest's code still
// stops working, while the hub has no internet. A schedule carries no guest personal data: a stay
// is an opaque ID, units, instants and a code.
//
// Like the agent protocol this is pull-only, and within v1 fields are only ever added.

// Access endpoints (relative to the control-plane base URL).
const (
	// PathAccessClaim is polled by an access service that has no credential, with a ClaimRequest
	// carrying the hub's claim secret. The answer is ClaimPending (HTTP 202) until the hub's owner
	// has turned access on for it, then an AccessEnrollResponse (HTTP 200), once.
	PathAccessClaim = "/v1/access/claim"
	// PathAccessSchedule is polled (GET) with the version the hub holds in the query parameter
	// QueryAccessHave. The answer is an AccessScheduleResponse.
	PathAccessSchedule = "/v1/access/schedule"
	// PathAccessReport takes an AccessReport (POST).
	PathAccessReport = "/v1/access/report"
)

// ClosedStayDays is how long a stay remains in a hub's schedule after its access has ended.
const ClosedStayDays = 3

// QueryAccessHave names the schedule version the hub already holds; 0 or absent when it has none.
const QueryAccessHave = "have"

// AccessEnrollResponse carries the access service's credential. The token is returned exactly
// once; the control plane stores only a hash. It is not an agent token and is refused on agent
// endpoints, as an agent token is refused on these. StatusHubRemoved applies here too.
type AccessEnrollResponse struct {
	ControllerID int64  `json:"controller_id"`
	AccessToken  string `json:"access_token"`
	PropertyID   int64  `json:"property_id"`
}

// AccessScheduleResponse answers a schedule poll. Schedule is nil when the hub's version is
// current. ServerTime is always set: the access service uses it to judge its own clock.
type AccessScheduleResponse struct {
	Unchanged           bool            `json:"unchanged"`
	PollIntervalSeconds int             `json:"poll_interval_seconds"`
	ServerTime          time.Time       `json:"server_time"`
	Schedule            *AccessSchedule `json:"schedule,omitempty"`
}

// AccessSchedule is everything one hub enforces. Version only ever rises for a hub; an access
// service refuses a schedule older than the one it holds.
//
// A stay stays in the schedule for ClosedStayDays after its AccessUntil, so the hub can say whose
// code it removed, or could not remove; such a stay is closed: its code belongs on no lock. A stay
// whose check-in is after HorizonUntil is not in it yet. Absence otherwise means "no such stay",
// and a code in an owned slot that no stay or emergency code accounts for is removed and reported
// with ReasonUnaccountedCode and neither StayID nor EmergencyUnitID.
type AccessSchedule struct {
	ControllerID int64     `json:"controller_id"`
	Version      int64     `json:"version"`
	ServerTime   time.Time `json:"server_time"`
	HorizonUntil time.Time `json:"horizon_until"`

	Units   []AccessUnit    `json:"units"`
	Locks   []AccessLock    `json:"locks"`
	Climate []ClimateDevice `json:"climate"`
	Stays   []AccessStay    `json:"stays"`
}

// AccessUnit is one rentable unit the hub serves.
type AccessUnit struct {
	UnitID int64 `json:"unit_id"`
	// EmergencySecret (base64url, no padding) derives the unit's rotating emergency code; see
	// EmergencyCode. Empty: the unit has no emergency code.
	EmergencySecret string `json:"emergency_secret,omitempty"`
	// EmergencyPeriodSeconds is how long each emergency code lasts.
	EmergencyPeriodSeconds int64 `json:"emergency_period_seconds,omitempty"`
	// Climate is nil when the unit's heating and cooling are not managed.
	Climate *ClimateSettings `json:"climate,omitempty"`
}

// AccessLock is one door lock, addressed by its entity in the hub's home-automation system. A
// lock serves one or more units: a shared front door carries the code of every stay behind it.
type AccessLock struct {
	LockID int64  `json:"lock_id"`
	Entity string `json:"entity"`
	// BatteryEntity is where the lock's battery level is read, when it is reported apart from the
	// lock itself. Empty: look on the lock.
	BatteryEntity string `json:"battery_entity,omitempty"`
	// UnitIDs are the units behind this door. A lock's emergency codes are those of the first.
	UnitIDs []int64 `json:"unit_ids"`
	// CodeLength is the length every code on this lock has. The access service never changes a
	// lock's code length: on many locks that deletes every stored code.
	CodeLength int `json:"code_length"`
	// The slots the access service owns on this lock. It never reads, changes or reports any
	// other slot, and removes anything in these that the schedule doesn't account for.
	EmergencySlots []int `json:"emergency_slots"`
	StaySlotFirst  int   `json:"stay_slot_first"`
	StaySlotLast   int   `json:"stay_slot_last"`
}

// AccessStay is one stay. The code works from AccessFrom until AccessUntil, which the control
// plane has already widened from the stay's check-in and checkout (a lead before arrival, a grace
// after departure, and never before the previous stay in the unit has left).
type AccessStay struct {
	StayID      int64     `json:"stay_id"`
	UnitIDs     []int64   `json:"unit_ids"`
	CheckIn     time.Time `json:"check_in"`
	CheckOut    time.Time `json:"check_out"`
	AccessFrom  time.Time `json:"access_from"`
	AccessUntil time.Time `json:"access_until"`
	// Code is empty, and Slots too, when the stay has nothing to put on a lock: its unit has no
	// lock, or its code isn't made yet. The stay still drives heating and cooling. An access
	// service never stores an empty code and never treats one as "remove": a slot named with an
	// empty code is reported failed.
	Code  string     `json:"code"`
	Slots []StaySlot `json:"slots"`
}

// StaySlot is where a stay's code lives on one lock. A stay keeps its slot for its whole life.
type StaySlot struct {
	LockID int64 `json:"lock_id"`
	Slot   int   `json:"slot"`
}

// AccessOpen reports whether the stay's code should be on its locks at t.
func (s AccessStay) AccessOpen(t time.Time) bool {
	return !t.Before(s.AccessFrom) && t.Before(s.AccessUntil)
}

// Climate modes. The mode is chosen for the unit by a person, for the season; the access service
// applies it to every device in the unit and never picks one itself.
const (
	ClimateHeat = "heat"
	ClimateCool = "cool"
	ClimateOff  = "off"
)

// ClimateSettings are a unit's heating and cooling rules. Temperatures are degrees Celsius.
type ClimateSettings struct {
	Mode string `json:"mode"`
	// PreconditionSeconds before a check-in the unit returns to its occupied target. A vacancy
	// shorter than this gets no setback at all.
	PreconditionSeconds int64          `json:"precondition_seconds"`
	Heat                ClimateTargets `json:"heat"`
	Cool                ClimateTargets `json:"cool"`
	// Guests may set a target within GuestMinC..GuestMaxC during a stay; anything else is put back.
	GuestMinC float64 `json:"guest_min_c"`
	GuestMaxC float64 `json:"guest_max_c"`
	// HardMinC..HardMaxC bound every target, whoever set it, occupied or vacant.
	HardMinC float64 `json:"hard_min_c"`
	HardMaxC float64 `json:"hard_max_c"`
}

// ClimateTargets are the targets for one mode. VacantC nil means off while the unit is vacant.
type ClimateTargets struct {
	OccupiedC float64  `json:"occupied_c"`
	VacantC   *float64 `json:"vacant_c,omitempty"`
}

// ClimateDevice is one thermostat or air handler in a unit. Devices that share a Group share
// outdoor equipment and can't run opposing modes; the access service keeps a group in one mode.
type ClimateDevice struct {
	DeviceID int64  `json:"device_id"`
	Entity   string `json:"entity"`
	UnitID   int64  `json:"unit_id"`
	Group    string `json:"group,omitempty"`
}

// Code states, per stay (or emergency code) and lock. A code is only CodeConfirmed after it has
// been read back from the lock; "the command was sent" is CodeStored.
const (
	CodeWaiting      = "waiting"       // not yet time
	CodeStored       = "stored"        // sent to the lock, not yet read back
	CodeConfirmed    = "confirmed"     // read back from the lock
	CodeFailed       = "failed"        // could not be stored or confirmed; still trying
	CodeRemoved      = "removed"       // read back as gone
	CodeRemoveFailed = "remove_failed" // should be gone and is not known to be; still trying
)

// Reasons a hub refuses a schedule it was offered.
const (
	ScheduleOlder           = "older_version"    // lower than the version it holds
	ScheduleWrongController = "wrong_controller" // names another hub
)

// Reasons in CodeStatus.Reason and ClimateStatus.Reason. Consumers must tolerate values they
// don't know: a newer access service may report more.
const (
	ReasonClockUntrusted   = "clock_untrusted"       // nothing is added or removed until the clock is trusted
	ReasonNotConfirmed     = "not_confirmed"         // the lock read back something else
	ReasonNoAnswer         = "no_answer"             // the lock did not answer the read back
	ReasonLockUnreachable  = "lock_unreachable"      // the lock is offline
	ReasonSlotConflict     = "slot_conflict"         // two open stays were given one slot
	ReasonDuplicateCode    = "duplicate_code"        // the same code is wanted twice on one lock
	ReasonLockNotServing   = "lock_not_serving_unit" // the lock serves none of the stay's units
	ReasonUnaccountedCode  = "unaccounted_code"      // an owned slot held a code the schedule doesn't name
	ReasonDeviceUnreach    = "device_unreachable"    // the climate device is offline
	ReasonGroupConflict    = "group_conflict"        // held off: shared equipment is in another mode
	ReasonSettingsInvalid  = "settings_invalid"      // the unit's settings can't be applied as given
	ReasonChangeNotApplied = "change_not_applied"    // the device did not take a change
	ReasonNoCode           = "no_code"               // the stay has no code to store
	ReasonCodeFormat       = "code_format"           // the code is not digits of the lock's length
	ReasonSlotNotOwned     = "slot_not_owned"        // the slot is outside those the hub owns on the lock
	ReasonUnknownLock      = "unknown_lock"          // the stay names a lock the schedule doesn't have
	ReasonInvalidLock      = "invalid_lock"          // the lock is described in a way that can't be enforced
	ReasonEmergencySecret  = "bad_emergency_secret"  // the unit's emergency secret can't be read
)

// AccessReport is the access service's whole view, sent after every pass and whenever something
// changes. It is a snapshot, not a log: the control plane replaces what it knew.
type AccessReport struct {
	ServiceVersion string `json:"service_version"`
	// ScheduleVersion is the schedule the hub holds on disk and is enforcing; 0 when it has none.
	ScheduleVersion int64 `json:"schedule_version"`
	// ScheduleProblem is set when the hub was offered a schedule and refused it (see the
	// ScheduleProblem constants). It keeps enforcing the one it holds.
	ScheduleProblem string `json:"schedule_problem,omitempty"`
	// ClockTrusted is false when the hub can't vouch for its clock. It then adds and removes
	// nothing, and holds heating and cooling where they are.
	ClockTrusted bool            `json:"clock_trusted"`
	HubTime      time.Time       `json:"hub_time"`
	Locks        []LockStatus    `json:"locks"`
	Codes        []CodeStatus    `json:"codes"`
	Climate      []ClimateStatus `json:"climate"`
	// Events are things that happened once. Each has an ID the hub made; the control plane
	// deduplicates by it, and the hub resends an event until a report carrying it is accepted.
	Events []AccessEvent `json:"events,omitempty"`
}

// AccessReportResponse answers an accepted report (any 2xx). Rows about a lock, stay, unit or
// device that is not this hub's are dropped, never stored, and counted here: one such row never
// costs the rest of the report. Only a malformed report is refused.
type AccessReportResponse struct {
	Accepted int `json:"accepted"`
	Dropped  int `json:"dropped"`
}

// LockStatus is one lock as last seen.
type LockStatus struct {
	LockID         int64     `json:"lock_id"`
	Reachable      bool      `json:"reachable"`
	BatteryPercent *int      `json:"battery_percent,omitempty"`
	ObservedAt     time.Time `json:"observed_at"`
}

// CodeStatus is one code on one lock. StayID is 0 for an emergency code, which names its unit and
// period instead. The code itself is never reported.
type CodeStatus struct {
	StayID          int64  `json:"stay_id,omitempty"`
	EmergencyUnitID int64  `json:"emergency_unit_id,omitempty"`
	EmergencyPeriod int64  `json:"emergency_period,omitempty"`
	LockID          int64  `json:"lock_id"`
	Slot            int    `json:"slot"`
	State           string `json:"state"`
	Reason          string `json:"reason,omitempty"`
	// ObservedAt is when the lock was last read for this code: the read back that confirmed it
	// or found it gone, not the time of the report.
	ObservedAt time.Time `json:"observed_at"`
}

// ClimateStatus is one climate device as last seen.
type ClimateStatus struct {
	DeviceID  int64    `json:"device_id"`
	Reachable bool     `json:"reachable"`
	Mode      string   `json:"mode,omitempty"`
	TargetC   *float64 `json:"target_c,omitempty"`
	CurrentC  *float64 `json:"current_c,omitempty"`
	// Reason says why the device is not as its unit's settings want it; empty when it is.
	Reason     string    `json:"reason,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
}

// Access event kinds.
const (
	// AccessEventEmergencyUsed: a door was opened with an emergency code.
	AccessEventEmergencyUsed = "emergency_code_used"
	// AccessEventFirstEntry: a stay's code opened a door for the first time.
	AccessEventFirstEntry = "first_entry"
)

// AccessEvent is something that happened once at a lock.
type AccessEvent struct {
	ID     string    `json:"id"`
	Kind   string    `json:"kind"`
	LockID int64     `json:"lock_id"`
	Slot   int       `json:"slot,omitempty"`
	StayID int64     `json:"stay_id,omitempty"`
	UnitID int64     `json:"unit_id,omitempty"`
	At     time.Time `json:"at"`
}

// EmergencyOverlapSeconds is how long two consecutive emergency codes are both valid around a
// rotation: the next is stored this long before its period starts and the last removed this long
// after its period ends, so a rotation never leaves a unit without one.
const EmergencyOverlapSeconds = 24 * 60 * 60

// EmergencyPeriod is the number of the emergency-code period containing t.
func EmergencyPeriod(t time.Time, periodSeconds int64) int64 {
	if periodSeconds <= 0 {
		return 0
	}
	return t.Unix() / periodSeconds
}

// EmergencyPeriodsAt lists the periods whose codes should be on a lock at t: the current one,
// plus the next or the previous while within EmergencyOverlapSeconds of a rotation. The current
// period is always first.
func EmergencyPeriodsAt(t time.Time, periodSeconds int64) []int64 {
	if periodSeconds <= 0 {
		return nil
	}
	cur := EmergencyPeriod(t, periodSeconds)
	out := []int64{cur}
	into := t.Unix() - cur*periodSeconds
	// A period no longer than the two overlaps would keep three codes alive; keep to two.
	if periodSeconds <= 2*EmergencyOverlapSeconds {
		return out
	}
	switch {
	case into < EmergencyOverlapSeconds:
		out = append(out, cur-1)
	case periodSeconds-into <= EmergencyOverlapSeconds:
		out = append(out, cur+1)
	}
	return out
}

// EmergencyCode derives a unit's emergency code for one period: length decimal digits, the first
// never zero. The hub and the control plane compute the same code from the same secret with no
// connection between them, which is the point: a person can read it from the control plane while
// the hub is unreachable, and the hub rotates it while the control plane is.
func EmergencyCode(secret []byte, period int64, length int) string {
	if len(secret) == 0 || length < 4 || length > 10 {
		return ""
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("hospitium-emergency-v1:" + strconv.FormatInt(period, 10)))
	// 9 * 10^(length-1) codes have no leading zero; 256 bits over at most 9e9 leaves no bias
	// worth the name.
	span := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(length-1)), nil)
	n := new(big.Int).Mod(new(big.Int).SetBytes(mac.Sum(nil)), new(big.Int).Mul(span, big.NewInt(9)))
	s := n.Add(n, span).String()
	return strings.Repeat("0", length-len(s)) + s
}
