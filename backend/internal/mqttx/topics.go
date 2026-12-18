// Package mqttx wraps the MQTT client and defines Watt's topic layout and
// message signing.
//
// Topic layout (v1):
//
//	watt/v1/homes/{homeID}/telemetry   edge  -> cloud  (QoS 1)
//	watt/v1/homes/{homeID}/status      edge  -> cloud  (QoS 1, retained, LWT)
//	watt/v1/homes/{homeID}/commands    cloud -> edge   (QoS 1)
package mqttx

import "strings"

const prefix = "watt/v1/homes/"

// Message kinds (last topic segment).
const (
	KindTelemetry = "telemetry"
	KindStatus    = "status"
	KindCommands  = "commands"
)

// Wildcard subscriptions used by the cloud.
const (
	AllTelemetry = prefix + "+/" + KindTelemetry
	AllStatus    = prefix + "+/" + KindStatus
)

func TelemetryTopic(homeID string) string { return prefix + homeID + "/" + KindTelemetry }
func StatusTopic(homeID string) string    { return prefix + homeID + "/" + KindStatus }
func CommandTopic(homeID string) string   { return prefix + homeID + "/" + KindCommands }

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
