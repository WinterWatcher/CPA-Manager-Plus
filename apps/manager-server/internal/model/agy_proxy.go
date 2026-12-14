package model

import "errors"

var (
	ErrAgyProxyDisabled     = errors.New("agy proxy isolation is not configured")
	ErrAgyInvalidAccount    = errors.New("invalid agy account name")
	ErrAgyNodeNotFound      = errors.New("candidate proxy node not found")
	ErrAgyPortConflict      = errors.New("requested local proxy port is out of range or already in use")
	ErrAgyNoAvailablePort   = errors.New("no available local proxy port in configured range")
)

// AgyAccountBinding represents the isolation, proxy binding, and probe status of an agy credential.
type AgyAccountBinding struct {
	Account         string   `json:"account"`
	AuthFileName    string   `json:"auth_file_name"`
	Email           string   `json:"email,omitempty"`
	Disabled        bool     `json:"disabled"`
	AuthStatus      string   `json:"auth_status,omitempty"`
	StatusMessage   string   `json:"status_message,omitempty"`
	AuthProxyURL    string   `json:"auth_proxy_url,omitempty"`
	Bound           bool     `json:"bound"`
	Port            int      `json:"port,omitempty"`
	ProxyURL        string   `json:"proxy_url,omitempty"`
	NodeTag         string   `json:"node_tag,omitempty"`
	NodeDisplayName string   `json:"node_display_name,omitempty"`
	NodeServer      string   `json:"node_server,omitempty"`
	NodeType        string   `json:"node_type,omitempty"`
	NodeCountry     string   `json:"node_country,omitempty"`
	ExitIP          string   `json:"exit_ip,omitempty"`
	IPCollision     bool     `json:"ip_collision"`
	CollisionWith   []string `json:"collision_with,omitempty"`
	GoogleReachable *bool    `json:"google_reachable,omitempty"`
	GoogleLatencyMS *int     `json:"google_latency_ms,omitempty"`
	PortListening   bool     `json:"port_listening"`
	Health          string   `json:"health"` // healthy | degraded | failed | unbound | unknown
	LastCheckedAt   string   `json:"last_checked_at,omitempty"`
	LastError       string   `json:"last_error,omitempty"`
}

// AgyHardeningCheck represents a single hardening rule audit item parsed from CPA config.yaml.
type AgyHardeningCheck struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Passed   bool   `json:"passed"`
	Actual   string `json:"actual,omitempty"`
	Expected string `json:"expected,omitempty"`
}

// AgyHardeningAudit summarizes agy security hardening posture from CPA config.yaml.
type AgyHardeningAudit struct {
	Available                bool                `json:"available"`
	RoutingStrategy          string              `json:"routing_strategy,omitempty"`
	Mode                     string              `json:"mode,omitempty"`
	BinaryPath               string              `json:"binary_path,omitempty"`
	Sandbox                  *bool               `json:"sandbox,omitempty"`
	DangerouslySkipPermissions *bool             `json:"dangerously_skip_permissions,omitempty"`
	AutoDisableTOS           *bool               `json:"auto_disable_tos,omitempty"`
	EnforceLimits            *bool               `json:"enforce_limits,omitempty"`
	LimitsRefreshInterval    string              `json:"limits_refresh_interval,omitempty"`
	ACPMaxWorkers            *int                `json:"acp_max_workers,omitempty"`
	ModelAPIMaxRetries       *int                `json:"model_api_max_retries,omitempty"`
	Checks                   []AgyHardeningCheck `json:"checks"`
}

// AgyBindingsSummary provides KPI counts across all known agy credentials.
type AgyBindingsSummary struct {
	TotalAccounts         int `json:"total_accounts"`
	ActiveAccounts        int `json:"active_accounts"`
	BoundAccounts         int `json:"bound_accounts"`
	UnboundActiveAccounts int `json:"unbound_active_accounts"`
	UniqueExitIPs         int `json:"unique_exit_ips"`
	CollisionCount        int `json:"collision_count"`
	HealthyCount          int `json:"healthy_count"`
}

// AgyBindingsOverview is the top-level response for GET /v0/management/proxy/agy-bindings.
type AgyBindingsOverview struct {
	Enabled               bool                `json:"enabled"`
	MuxConfigPath         string              `json:"mux_config_path,omitempty"`
	SubscriptionAvailable bool                `json:"subscription_available"`
	Summary               AgyBindingsSummary  `json:"summary"`
	Hardening             AgyHardeningAudit   `json:"hardening"`
	Bindings              []AgyAccountBinding `json:"bindings"`
	UpdatedAt             string              `json:"updated_at"`
}

// AgyCandidateNode describes a sanitized candidate proxy outbound without credentials.
type AgyCandidateNode struct {
	Tag              string   `json:"tag"`
	DisplayName      string   `json:"display_name"`
	Type             string   `json:"type"`
	Server           string   `json:"server"`
	ServerPort       int      `json:"server_port,omitempty"`
	Country          string   `json:"country"`
	Region           string   `json:"region"`
	GoogleCompatible bool     `json:"google_compatible"`
	InUseBy          []string `json:"in_use_by,omitempty"`
}

// AgyCandidateNodesResponse lists available candidate nodes.
type AgyCandidateNodesResponse struct {
	Items                 []AgyCandidateNode `json:"items"`
	Total                 int                `json:"total"`
	SubscriptionAvailable bool               `json:"subscription_available"`
}

// AgyBindRequest binds or switches an agy account's dedicated proxy node.
type AgyBindRequest struct {
	NodeTag        string `json:"node_tag"`
	Port           int    `json:"port,omitempty"`
	ProbeAfterBind *bool  `json:"probe_after_bind,omitempty"`
	SyncAuthFile   *bool  `json:"sync_auth_file,omitempty"`
}

// AgyProbeRequest probes one or all bound agy accounts.
type AgyProbeRequest struct {
	Account string `json:"account,omitempty"`
}

// AgyAutoAssignRequest automatically assigns distinct exit-IP nodes to unbound/colliding accounts.
type AgyAutoAssignRequest struct {
	RebalanceCollisions bool     `json:"rebalance_collisions"`
	IncludeDisabled     bool     `json:"include_disabled"`
	PreferredCountries  []string `json:"preferred_countries,omitempty"`
}

// AgyAutoAssignResult summarizes an auto-assignment pass.
type AgyAutoAssignResult struct {
	Assigned []AgyAccountBinding `json:"assigned"`
	Skipped  []string            `json:"skipped,omitempty"`
	Errors   []string            `json:"errors,omitempty"`
	Overview AgyBindingsOverview `json:"overview"`
}
