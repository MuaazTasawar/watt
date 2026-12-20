// Package mqttx wraps the MQTT client and defines Watt's topic layout,
// message signing and the cloud<->edge control contract.
//
// Topic layout (v1):
//
//	watt/v1/homes/{homeID}/telemetry   edge  -> cloud  (QoS 1)
//	watt/v1/homes/{homeID}/status      edge  -> cloud  (QoS 1, retained, LWT)
//	watt/v1/homes/{homeID}/commands    cloud -> edge   (QoS 1)
//	watt/v1/homes/{homeID}/acks        edge  -> cloud  (QoS 1)
//	watt/v1/homes/{homeID}/receipts    cloud -> edge   (QoS 0)
package mqttx

import (
	"strings"
	"time"
)

const prefix = "watt/v1/homes/"

// Message kinds (last topic segment).
const (
	KindTelemetry = "telemetry"
	KindStatus    = "status"
	KindCommands  = "commands"
	KindAcks      = "acks"
	KindReceipts  = "receipts"
)

// Wildcard subscriptions used by the cloud.
const (
	AllTelemetry = prefix + "+/" + KindTelemetry
	AllStatus    = prefix + "+/" + KindStatus
	AllAcks      = prefix + "+/" + KindAcks
)

func TelemetryTopic(homeID string) string { return prefix + homeID + "/" + KindTelemetry }
func StatusTopic(homeID string) string    { return prefix + homeID + "/" + KindStatus }
func CommandTopic(homeID string) string   { return prefix + homeID + "/" + KindCommands }
func AckTopic(homeID string) string       { return prefix + homeID + "/" + KindAcks }
func ReceiptTopic(homeID string) string   { return prefix + homeID + "/" + KindReceipts }

// ParseHomeTopic splits "watt/v1/homes/{id}/{kind}".
func ParseHomeTopic(topic string) (homeID, kind string, ok bool) {
	rest, found := strings.CutPrefix(topic, prefix)
	if !found {
		return "", "", false
	}
	homeID, kind, found = strings.Cut(rest, "/")
	if !found || homeID == "" || kind == "" || strings.Contains(kind, "/") {
		return "", "", false
	}
	return homeID, kind, true
}

// Inverter command modes.
const (
	ModeSelfUse        = "self_use"
	ModeForceCharge    = "force_charge"
	ModeForceDischarge = "force_discharge"
	ModeIdle           = "idle"
)

// Command tells an edge agent how to run the inverter until ExpiresAt.
// When it expires without a replacement the agent reverts to self-use, so a
// cloud outage can never leave a battery stuck charging or discharging.
type Command struct {
	ID        string    `json:"id"`
	HomeID    string    `json:"home_id"`
	Mode      string    `json:"mode"`
	PowerW    float64   `json:"power_w"` // battery setpoint for force modes
	MinSoC    float64   `json:"min_soc"` // percent
	IssuedAt  time.Time `json:"issued_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Reason    string    `json:"reason,omitempty"`
}

// Receipt tells a device that a telemetry batch is safely stored (or can
// never be), so it may delete its copy. Losing one only causes a resend.
type Receipt struct {
	HomeID string `json:"home_id"`
	Seq    uint64 `json:"seq"`
}

// Ack statuses.
const (
	AckApplied  = "applied"
	AckRejected = "rejected"
	AckFailed   = "failed"
)

// Ack reports what the edge agent did with a command.
type Ack struct {
	CommandID string    `json:"command_id"`
	HomeID    string    `json:"home_id"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	At        time.Time `json:"at"`
}
