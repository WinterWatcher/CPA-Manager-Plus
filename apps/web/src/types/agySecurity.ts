export interface AgyProxySlot {
  proxy_url: string;
  listen: string;
  port: number;
  node_tag: string;
  exit_ip: string;
  reachable: boolean;
  assigned_to: string[];
}

export interface AgyAccountSecurityInfo {
  name: string;
  id: string;
  account_key: string;
  email: string;
  label: string;
  home: string;
  disabled: boolean;
  status: string;
  status_message: string;
  proxy_url: string;
  exit_ip: string;
  node_tag: string;
  proxy_reachable: boolean;
  proxy_conflict: boolean;
  sandbox_enabled: boolean;
  auth_index?: string;
}

export interface AgySecuritySettings {
  routing_strategy: string;
  max_retry_credentials: number;
  plugin_id: string;
  mode: string;
  acp_max_workers: number;
  limits_refresh_interval: string;
  auto_disable_tos: boolean;
  enforce_limits: boolean;
  model_api_max_retries: number;
  sandbox: boolean;
  dangerously_skip_permissions: boolean;
  binary_path: string;
  proxy_map_file: string;
  proxy_mux_config: string;
}

export interface AgySecuritySummary {
  total_accounts: number;
  active_accounts: number;
  disabled_accounts: number;
  bound_accounts: number;
  unique_active_proxies: number;
  conflict_count: number;
  healthy_slot_count: number;
  total_slot_count: number;
  sandbox_hardened_count: number;
}

export interface AgySecurityOverviewResponse {
  settings: AgySecuritySettings;
  summary: AgySecuritySummary;
  proxy_slots: AgyProxySlot[];
  accounts: AgyAccountSecurityInfo[];
  checked_at: string;
}

export type AgyProbeStatus = 'alive' | 'tos_violation' | 'quota_exhausted' | 'model_error' | 'error';

export interface AgyProbeAccountResult {
  name: string;
  account_key: string;
  email: string;
  proxy_url: string;
  exit_ip: string;
  model: string;
  status: AgyProbeStatus;
  healthy: boolean;
  auto_disabled: boolean;
  latency_ms: number;
  message: string;
  checked_at: string;
}

export interface AgyProbeResponse {
  status: string;
  total: number;
  alive_count: number;
  tos_count: number;
  results: AgyProbeAccountResult[];
}

export interface AgyBindingUpdateRequest {
  name: string;
  proxy_url: string;
  exit_ip?: string;
  node_tag?: string;
}

export interface AgyAutoAssignResponse {
  status: string;
  assigned: Array<{
    name: string;
    account_key: string;
    proxy_url: string;
    exit_ip: string;
    node_tag: string;
  }>;
  unassigned: string[];
}

export interface AgySettingsUpdateRequest {
  routing_strategy?: string;
  max_retry_credentials?: number;
  mode?: string;
  acp_max_workers?: number;
  limits_refresh_interval?: string;
  auto_disable_tos?: boolean;
  enforce_limits?: boolean;
  model_api_max_retries?: number;
  sandbox?: boolean;
  dangerously_skip_permissions?: boolean;
  sync_home_sandbox?: boolean;
}
