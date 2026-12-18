package outage

import "time"

// Event sources.
const (
	SourceDetected = "detected"
	SourceReported = "reported"
)

// Event is one outage experienced by one home.
type Event struct {
	ID          int64      `json:"id"`
	Source      string     `json:"source"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at"`
	DurationMin *float64   `json:"duration_min,omitempty"`
}

// AreaEvent is an anonymised outage in the neighbourhood (no home identity).
type AreaEvent struct {
	Source    string     `json:"source"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
}

// Observation is one home-hour of grid availability from telemetry.
type Observation struct {
	Start        time.Time // hour start
	DownFraction float64   // 0 = grid up all hour, 1 = down all hour
}

// SlotProb is the outage probability for one hour.
type SlotProb struct {
	Start   time.Time `json:"start"`
	POutage float64   `json:"p_outage"`
}

// Prediction is the 48-hour outage outlook for a home.
type Prediction struct {
	Slots                 []SlotProb `json:"slots"`
	BaselineRate          float64    `json:"baseline_rate"`        // long-run share of hours with grid down
	TypicalDurationMin    float64    `json:"typical_duration_min"` // mean outage length in this area
	ExpectedOutageHours24 float64    `json:"expected_outage_hours_24h"`
	ObservedHours         float64    `json:"observed_hours"` // recency-weighted evidence
	Confidence            string     `json:"confidence"`     // low | medium | high
	OngoingOutage         bool       `json:"ongoing_outage"`
}

// AreaInfo describes the neighbourhood used for a prediction. Counts are
// hidden when fewer than minAreaHomes homes report, so individual homes in a
// sparse area can't be singled out (k-anonymity).
type AreaInfo struct {
	Cell           string `json:"cell"`
	ExpandedToNear bool   `json:"expanded_to_neighbours"`
	Homes          *int   `json:"homes,omitempty"`
	ReportingNow   *int   `json:"reporting_now,omitempty"`
	DownNow        *int   `json:"down_now,omitempty"`
}

// Outlook is the API response for /outages/forecast.
type Outlook struct {
	Prediction
	Area        AreaInfo  `json:"area"`
	GeneratedAt time.Time `json:"generated_at"`
}

const minAreaHomes = 3
