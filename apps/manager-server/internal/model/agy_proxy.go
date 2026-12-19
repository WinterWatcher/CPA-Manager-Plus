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
	Account             string               `json:"account"`
	AuthFileName        string               `json:"auth_file_name"`
	Email               string               `json:"email,omitempty"`
	Disabled            bool                 `json:"disabled"`
	AuthStatus          string               `json:"auth_status,omitempty"`
	StatusMessage       string               `json:"status_message,omitempty"`
	AuthProxyURL        string               `json:"auth_proxy_url,omitempty"`
	Bound               bool                 `json:"bound"`
	Port                int                  `json:"port,omitempty"`
	ProxyURL            string               `json:"proxy_url,omitempty"`
	NodeTag             string               `json:"node_tag,omitempty"`
	NodeDisplayName     string               `json:"node_display_name,omitempty"`
	NodeServer          string               `json:"node_server,omitempty"`
	NodeType            string               `json:"node_type,omitempty"`
	NodeCategory        string               `json:"node_category,omitempty"`
	NodeTransport       string               `json:"node_transport,omitempty"`
	DomainGroup         string               `json:"domain_group,omitempty"`
	NodeCountry         string               `json:"node_country,omitempty"`
	ExitIP              string               `json:"exit_ip,omitempty"`
	IPCollision         bool                 `json:"ip_collision"`
	CollisionWith       []string             `json:"collision_with,omitempty"`
	GoogleReachable     *bool                `json:"google_reachable,omitempty"`
	GoogleLatencyMS     *int                 `json:"google_latency_ms,omitempty"`
	PortListening       bool                 `json:"port_listening"`
	Health              string               `json:"health"` // healthy | degraded | failed | unbound | unknown
	ConsecutiveFailures int                  `json:"consecutive_failures"`
	LastCheckedAt       string               `json:"last_checked_at,omitempty"`
	LastFallbackAt      string               `json:"last_fallback_at,omitempty"`
	LastError           string               `json:"last_error,omitempty"`
	Rule                *AgyAccountProxyRule `json:"rule,omitempty"`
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
	Policy                AgyProxyPolicy      `json:"policy"`
	FallbackHistory       []AgyFallbackEvent  `json:"fallback_history,omitempty"`
	Bindings              []AgyAccountBinding `json:"bindings"`
	UpdatedAt             string              `json:"updated_at"`
}

// AgyCandidateNode describes a sanitized candidate proxy outbound without credentials.
type AgyCandidateNode struct {
	Tag              string   `json:"tag"`
	DisplayName      string   `json:"display_name"`
	Type             string   `json:"type"`
	Category         string   `json:"category"` // direct | cdn | residential | dedicated
	Transport        string   `json:"transport,omitempty"`
	DomainGroup      string   `json:"domain_group,omitempty"`
	Server           string   `json:"server"`
	ServerPort       int      `json:"server_port,omitempty"`
	Country          string   `json:"country"`
	Region           string   `json:"region"`
	GoogleCompatible bool     `json:"google_compatible"`
	InStandbyPool    bool     `json:"in_standby_pool"`
	InUseBy          []string `json:"in_use_by,omitempty"`
}

// AgyCandidateNodesResponse lists available candidate nodes.
type AgyCandidateNodesResponse struct {
	Items                 []AgyCandidateNode `json:"items"`
	Total                 int                `json:"total"`
	SubscriptionAvailable bool               `json:"subscription_available"`
}

// AgyAccountProxyRule defines per-account proxy binding constraints, locking, and backup pool.
type AgyAccountProxyRule struct {
	Locked             bool     `json:"locked"`
	FallbackMode       string   `json:"fallback_mode,omitempty"` // inherit | disabled | standby_only | standby_then_filter
	PreferredCountries []string `json:"preferred_countries,omitempty"`
	AllowedNodeTypes   []string `json:"allowed_node_types,omitempty"`
	AllowedCategories  []string `json:"allowed_categories,omitempty"`
	ExcludedDomains    []string `json:"excluded_domains,omitempty"`
	BackupNodes        []string `json:"backup_nodes,omitempty"`
	PrimaryNodeTag     string   `json:"primary_node_tag,omitempty"`
	Notes              string   `json:"notes,omitempty"`
}

// AgyProxyPolicy defines global fallback, standby pool, and node-selection policy for agy accounts.
type AgyProxyPolicy struct {
	AutoFallbackEnabled   bool                           `json:"auto_fallback_enabled"`
	ProbeIntervalSeconds  int                            `json:"probe_interval_seconds"`
	FailureThreshold      int                            `json:"failure_threshold"`
	CooldownSeconds       int                            `json:"cooldown_seconds"`
	FailClosed            bool                           `json:"fail_closed"`
	DefaultFallbackMode   string                         `json:"default_fallback_mode"` // standby_then_filter | standby_only | disabled
	DefaultCountries      []string                       `json:"default_countries,omitempty"`
	DefaultNodeTypes      []string                       `json:"default_node_types,omitempty"`
	DefaultNodeCategories []string                       `json:"default_node_categories,omitempty"`
	ExcludedDomains       []string                       `json:"excluded_domains,omitempty"`
	StandbyPool           []string                       `json:"standby_pool,omitempty"`
	AccountRules          map[string]AgyAccountProxyRule `json:"account_rules,omitempty"`
	UpdatedAt             string                         `json:"updated_at,omitempty"`
}

// AgyFallbackEvent records a fallback switch or dry-run evaluation.
type AgyFallbackEvent struct {
	ID          string `json:"id"`
	Timestamp   string `json:"timestamp"`
	Account     string `json:"account"`
	Trigger     string `json:"trigger"` // manual | watchdog | probe
	Reason      string `json:"reason"`
	Source      string `json:"source"` // account_backup | global_standby | dynamic_filter | none
	FromNodeTag string `json:"from_node_tag,omitempty"`
	ToNodeTag   string `json:"to_node_tag,omitempty"`
	FromExitIP  string `json:"from_exit_ip,omitempty"`
	ToExitIP    string `json:"to_exit_ip,omitempty"`
	DryRun      bool   `json:"dry_run"`
	Success     bool   `json:"success"`
	Error       string `json:"error,omitempty"`
}

// AgyFallbackRequest triggers fallback evaluation/execution for one or all unhealthy bound accounts.
type AgyFallbackRequest struct {
	Account string `json:"account,omitempty"`
	DryRun  bool   `json:"dry_run"`
	Force   bool   `json:"force"`
	Trigger string `json:"trigger,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// AgyFallbackResult summarizes a fallback evaluation/execution pass.
type AgyFallbackResult struct {
	DryRun   bool                `json:"dry_run"`
	Switched []AgyFallbackEvent  `json:"switched"`
	Skipped  []string            `json:"skipped,omitempty"`
	Errors   []string            `json:"errors,omitempty"`
	Overview AgyBindingsOverview `json:"overview"`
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
	AllowedNodeTypes    []string `json:"allowed_node_types,omitempty"`
	AllowedCategories   []string `json:"allowed_categories,omitempty"`
	ExcludedDomains     []string `json:"excluded_domains,omitempty"`
	UseStandbyPoolFirst bool     `json:"use_standby_pool_first"`
}

// AgyAutoAssignResult summarizes an auto-assignment pass.
type AgyAutoAssignResult struct {
	Assigned []AgyAccountBinding `json:"assigned"`
	Skipped  []string            `json:"skipped,omitempty"`
	Errors   []string            `json:"errors,omitempty"`
	Overview AgyBindingsOverview `json:"overview"`
}

// AgyDirectPoolSlot represents a sanitized upstream slot in CLIProxyAPI's agy direct gateway.
type AgyDirectPoolSlot struct {
	Slot                     string `json:"slot"`
	Plan                     string `json:"plan"`
	Status                   string `json:"status"`
	CooldownRemainingSeconds int64  `json:"cooldown_remaining_seconds,omitempty"`
	OKCount                  int64  `json:"ok_count"`
	ErrCount                 int64  `json:"err_count"`
}

// AgyDirectPoolSummary summarizes sanitized pool health without exposing upstream emails/tokens.
type AgyDirectPoolSummary struct {
	Total         int                 `json:"total"`
	Healthy       int                 `json:"healthy"`
	Cooling       int                 `json:"cooling"`
	TotalRequests int64               `json:"total_requests"`
	Slots         []AgyDirectPoolSlot `json:"slots"`
}

// AgyDirectStatusResponse describes the status of the zero-proxy server direct gateway.
type AgyDirectStatusResponse struct {
	Enabled          bool                  `json:"enabled"`
	ServerHost       string                `json:"server_host"`
	ServerPort       int                   `json:"server_port,omitempty"`
	SyncDomain       string                `json:"sync_domain"`
	CACertAvailable  bool                  `json:"ca_cert_available"`
	GatewayReachable bool                  `json:"gateway_reachable"`
	Pool             *AgyDirectPoolSummary `json:"pool,omitempty"`
	TargetHosts      []string              `json:"target_hosts"`
	Error            string                `json:"error,omitempty"`
	CheckedAt        string                `json:"checked_at"`
}

// AgyDirectClientBundle provides CA & routing metadata for local Antigravity plugins.
type AgyDirectClientBundle struct {
	ServerHost  string                `json:"server_host"`
	ServerPort  int                   `json:"server_port"`
	SyncDomain  string                `json:"sync_domain"`
	SyncPath    string                `json:"sync_path"`
	CAPEM       string                `json:"ca_pem,omitempty"`
	TargetHosts []string              `json:"target_hosts"`
	Pool        *AgyDirectPoolSummary `json:"pool,omitempty"`
}

// AgyDirectResetCooldownRequest specifies which slot(s) to clear cooldown on.
type AgyDirectResetCooldownRequest struct {
	Slot string `json:"slot,omitempty"`
}

// AgyDirectControlResponse wraps slot pool reload/reset responses from CLIProxyAPI.
type AgyDirectControlResponse struct {
	Status     string                `json:"status"`
	ResetCount int                   `json:"reset_count,omitempty"`
	Pool       *AgyDirectPoolSummary `json:"pool,omitempty"`
}

// AgyDirectLaunchTicketRequest asks CPA to issue a short-lived one-time web launch ticket.
type AgyDirectLaunchTicketRequest struct {
	Slot   string `json:"slot,omitempty"`
	Client string `json:"client,omitempty"`
}

// AgyDirectLaunchTicketResponse returns the agy-direct:// launch URI without exposing gateway SKs.
type AgyDirectLaunchTicketResponse struct {
	Status     string `json:"status"`
	Ticket     string `json:"ticket"`
	Slot       string `json:"slot,omitempty"`
	Client     string `json:"client"`
	ServerHost string `json:"server_host"`
	ServerPort int    `json:"server_port"`
	SyncDomain string `json:"sync_domain"`
	ExpiresAt  string `json:"expires_at"`
	ExpiresIn  int    `json:"expires_in"`
	LaunchURI  string `json:"launch_uri"`
}
