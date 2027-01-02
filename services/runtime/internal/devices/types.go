package devices

import (
	"encoding/json"
	"time"

	"github.com/Elwids-tech/iot-os/services/runtime/internal/thresholds"
)

type Source struct {
	ConnectionUUID string `json:"connection_uuid"`
	CandidateUUID  string `json:"candidate_uuid"`
	GroupID        string `json:"group_id"`
	EdgeNodeID     string `json:"edge_node_id"`
	DeviceID       string `json:"device_id"`
}

func (s Source) Key() string { return s.ConnectionUUID + "/" + s.EdgeNodeID + "/" + s.DeviceID }

type Mapping struct {
	ConversionMode    string      `json:"conversion_mode,omitempty"`
	IngressConversion *Conversion `json:"ingress_conversion,omitempty"`
	ParameterUUID     string      `json:"parameter_uuid"`
	Metric            string      `json:"metric"`
	Datatype          string      `json:"datatype"`
	CommandMetric     *string     `json:"command_metric"`
	CommandDatatype   *string     `json:"command_datatype"`
}
type Definition struct {
	Adapter              *AdapterBinding `json:"adapter,omitempty"`
	SchemaVersion        string          `json:"schema_version"`
	ConfigurationUUID    string          `json:"configuration_uuid"`
	DeviceUUID           string          `json:"device_uuid"`
	OrganizationUUID     string          `json:"organization_uuid"`
	ProfileArtifactUUID  string          `json:"profile_artifact_uuid"`
	ProfileHash          string          `json:"profile_hash"`
	ProfileCanonicalJSON string          `json:"profile_canonical_json"`
	Source               Source          `json:"source"`
	BirthRevision        int             `json:"birth_revision"`
	Mappings             []Mapping       `json:"mappings"`
}

// AdapterBinding comes from platform enrollment, never from the vendor payload.
type AdapterBinding struct {
	InstallationUUID   string `json:"installation_uuid"`
	AdapterUUID        string `json:"adapter_uuid"`
	ManufacturerSerial string `json:"manufacturer_serial"`
}
type Parameter struct {
	IngressConversion *Conversion `json:"ingress_conversion,omitempty"`
	UUID              string      `json:"uuid"`
	Key               string      `json:"key"`
	Label             string      `json:"label"`
	Kind              string      `json:"kind"`
	DataType          string      `json:"data_type"`
	Unit              *string     `json:"unit"`
	Format            *string     `json:"format"`
	ReportsState      bool        `json:"reports_state"`
	AcceptsCommand    bool        `json:"accepts_command"`
	Validation        *struct {
		Rule    any    `json:"rule"`
		Message string `json:"message"`
	} `json:"validation"`
	Reporting *struct {
		StaleAfterSeconds int `json:"stale_after_seconds"`
	} `json:"reporting"`
	Counter *CounterConfig `json:"counter"`
}

// CounterConfig describes a cumulative counter. A decrease never invalidates a
// reading: it starts a new segment, or wraps when RolloverAt is set.
type CounterConfig struct {
	Monotonic     bool     `json:"monotonic"`
	ResetBehavior string   `json:"reset_behavior"`
	RolloverAt    *float64 `json:"rollover_at,omitempty"`
}

// Increase returns the consumption between two consecutive counter values.
func (c *CounterConfig) Increase(previous, current float64) (float64, string) {
	if current >= previous {
		return current - previous, ""
	}
	// A wrap is only plausible when it implies using at most half of the
	// meter's range between two samples; anything larger is a reset.
	if c != nil && c.RolloverAt != nil && *c.RolloverAt > previous && *c.RolloverAt-previous+current <= *c.RolloverAt/2 {
		return *c.RolloverAt - previous + current, "rollover"
	}
	return current, "reset"
}

type Calculation struct {
	TargetParameterUUID string `json:"target_parameter_uuid"`
	Inputs              []struct {
		Alias         string `json:"alias"`
		ParameterUUID string `json:"parameter_uuid"`
	} `json:"inputs"`
	Expression any `json:"expression"`
}
type Profile struct {
	SchemaVersion string        `json:"schema_version"`
	Parameters    []Parameter   `json:"parameters"`
	Calculations  []Calculation `json:"calculations"`
}
type Metric struct {
	InstallationUUID    string     `json:"installation_uuid,omitempty"`
	AdapterRevisionUUID string     `json:"adapter_revision_uuid,omitempty"`
	Name                string     `json:"name"`
	Alias               *uint64    `json:"alias,omitempty"`
	Datatype            string     `json:"datatype"`
	Value               any        `json:"value"`
	Timestamp           *time.Time `json:"timestamp,omitempty"`
	ReceivedAt          time.Time  `json:"received_at,omitempty"`
	Historical          bool       `json:"historical,omitempty"`
	IsNull              bool       `json:"is_null,omitempty"`
	Diagnostic          string     `json:"diagnostic,omitempty"`
	// TimestampSource is "receipt" when the publisher says Timestamp is when the
	// platform received the message, not when the device observed it, and "server"
	// when a server confirmed the value at Timestamp on a periodic read (spec 038).
	TimestampSource string `json:"timestamp_source,omitempty"`
	// Quality is the source's own word on the value: "" or "good", "uncertain" or
	// "bad", with QualityReason in plain words (spec 038, research R4).
	Quality       string `json:"quality,omitempty"`
	QualityReason string `json:"quality_reason,omitempty"`
}
type Reading struct {
	InstallationUUID    string     `json:"installation_uuid,omitempty"`
	AdapterRevisionUUID string     `json:"adapter_revision_uuid,omitempty"`
	ManufacturerSerial  string     `json:"manufacturer_serial,omitempty"`
	ParameterUUID       string     `json:"parameter_uuid"`
	Key                 string     `json:"key"`
	Label               string     `json:"label"`
	DataType            string     `json:"data_type"`
	Unit                *string    `json:"unit"`
	Value               any        `json:"value"`
	Quality             string     `json:"quality"`
	Diagnostic          string     `json:"diagnostic,omitempty"`
	ObservedAt          time.Time  `json:"observed_at"`
	TimestampSource     string     `json:"timestamp_source,omitempty"`
	ReceivedAt          time.Time  `json:"received_at"`
	LastValidReceivedAt *time.Time `json:"last_valid_received_at,omitempty"`
	Historical          bool       `json:"historical"`
	CounterEvent        string     `json:"counter_event,omitempty"`
	// SourceBad marks a reading its source reported as bad or null: its value is
	// unknown, not the last known one, and it is not hearing from an adapter device
	// (spec 038, research R4 and R5).
	SourceBad bool `json:"source_bad,omitempty"`
}
type Event struct {
	UUID       string          `json:"uuid"`
	Type       string          `json:"type"`
	Payload    json.RawMessage `json:"payload"`
	LeaseToken string          `json:"lease_token,omitempty"`
}
type Connection struct {
	UUID             string `json:"uuid"`
	OrganizationUUID string `json:"organization_uuid"`
	GroupID          string `json:"group_id"`
	HostID           string `json:"host_id"`
	Username         string `json:"username"`
	Password         string `json:"password"`
	BrokerURL        string `json:"broker_url"`
}
type DeviceState struct {
	OperationUUID    string `json:"operation_uuid"`
	UUID             string `json:"uuid"`
	OrganizationUUID string `json:"organization_uuid"`
	Generation       int    `json:"generation"`
	Lifecycle        string `json:"lifecycle"`
	DeploymentStatus string `json:"deployment_status"`
	// Desired is what a pending device is to run, nil to stop it. A page of the state
	// sends it for pending devices alone, so nil says nothing about any other.
	Desired *Definition `json:"desired"`
	// Applied is what the runtime saved as applied; a page of the state leaves it out.
	Applied        *Definition `json:"applied"`
	ReviewRequired bool        `json:"review_required"`
	// AppliedGeneration is the generation Applied came with. A refused activation
	// advances Generation and leaves it (ADR-027).
	AppliedGeneration int `json:"applied_generation"`
	// BirthMetrics is the source's last stored birth, sent with an adapter-fed
	// Desired configuration (ADR-027).
	BirthMetrics []Metric `json:"birth_metrics,omitempty"`
	// Connectivity is the device's effective offline-alert settings (spec 018); nil
	// from a control plane that predates them, which means the defaults.
	Connectivity *ConnectivitySettings `json:"connectivity,omitempty"`
}

// ConnectivitySettings are a device's effective offline-alert settings, from the
// /state snapshot and device.connectivity-settings.v1 (spec 018, D6).
type ConnectivitySettings struct {
	Generation int64  `json:"generation"`
	Enabled    bool   `json:"enabled"`
	Style      string `json:"style"`
	// OfflineAfterSeconds is nil when it is automatic (D16).
	OfflineAfterSeconds *int `json:"offline_after_seconds"`
	PollIntervalSeconds *int `json:"poll_interval_seconds"`
	GraceSeconds        int  `json:"grace_seconds"`
}

// DefaultConnectivity is what a device uses when the control plane sends no settings.
func DefaultConnectivity() ConnectivitySettings {
	return ConnectivitySettings{Enabled: true, Style: "stays_connected", GraceSeconds: 120}
}

type Retention struct {
	OrganizationUUID string `json:"organization_uuid"`
	Days             int    `json:"days"`
}
type ControlState struct {
	Connections []Connection  `json:"connections"`
	Devices     []DeviceState `json:"devices"`
	Retention   []Retention   `json:"retention"`
	// Thresholds are each device's document in effect (spec 048).
	Thresholds []thresholds.Document `json:"thresholds,omitempty"`
	// Next is the device number the next page starts after; nil on the last page and
	// from a control plane that answers with everything at once.
	Next *int64 `json:"next,omitempty"`
}
type Telemetry struct {
	CaptureID  string     `json:"capture_id,omitempty"`
	Generation int        `json:"generation"`
	UUID       string     `json:"uuid"`
	Definition Definition `json:"definition"`
	SessionID  string     `json:"session_id"`
	Readings   []Reading  `json:"readings"`
}
type Command struct {
	AutomationActionID string    `json:"automation_action_id,omitempty"`
	Generation         int       `json:"generation"`
	UUID               string    `json:"command_uuid"`
	OrganizationUUID   string    `json:"organization_uuid"`
	DeviceUUID         string    `json:"device_uuid"`
	ConfigurationUUID  string    `json:"configuration_uuid"`
	ParameterUUID      string    `json:"parameter_uuid"`
	Value              any       `json:"value"`
	SessionID          string    `json:"session_id"`
	ConfirmedAt        time.Time `json:"confirmed_at"`
	ExpiresAt          time.Time `json:"expires_at"`
}

// UsageDataPoints is the usage.data_points.v1 payload (spec 029 US3, ADR-036):
// cumulative counts of stored readings per organization and UTC hour.
type UsageDataPoints struct {
	SchemaVersion int           `json:"schema_version"`
	GeneratedAt   time.Time     `json:"generated_at"`
	FinalThrough  time.Time     `json:"final_through"`
	Buckets       []UsageBucket `json:"buckets"`
}

// UsageBucket is one organization's hour. Count is cumulative, not an increment, and
// Final means the hour ended more than a minute before the event was built.
type UsageBucket struct {
	OrganizationUUID string    `json:"organization_uuid"`
	Hour             time.Time `json:"hour"`
	Count            int64     `json:"count"`
	Final            bool      `json:"final"`
}
