import { apiClient } from './client';
import type {
  AgyAccountBinding,
  AgyAccountProxyRule,
  AgyAutoAssignRequest,
  AgyAutoAssignResult,
  AgyBindingsOverview,
  AgyBindRequest,
  AgyCandidateNodesResponse,
  AgyDirectClientBundle,
  AgyDirectControlResponse,
  AgyDirectLaunchTicketRequest,
  AgyDirectLaunchTicketResponse,
  AgyDirectStatusResponse,
  AgyFallbackRequest,
  AgyFallbackResult,
  AgyProbeRequest,
  AgyProxyPolicy,
  HealthCheckRequest,
  HealthCheckResult,
  NodeFilterParams,
  NodeListResponse,
  ProxyHistoryPage,
  ProxyPolicy,
  ProxyStatus,
  RollbackRequest,
  SelectRequest,
  SelectResult,
} from '@/types/proxyControl';

export const proxyControlApi = {
  getStatus: async (): Promise<ProxyStatus> => {
    return apiClient.get('/proxy/status');
  },

  getNodes: async (filter?: NodeFilterParams): Promise<NodeListResponse> => {
    return apiClient.get('/proxy/nodes', { params: filter });
  },

  getPolicy: async (): Promise<ProxyPolicy> => {
    return apiClient.get('/proxy/policy');
  },

  updatePolicy: async (policy: ProxyPolicy): Promise<ProxyPolicy> => {
    return apiClient.put('/proxy/policy', policy);
  },

  healthCheck: async (req?: HealthCheckRequest): Promise<HealthCheckResult> => {
    return apiClient.post('/proxy/health-check', req ?? { dry_run: true });
  },

  dryRunSelect: async (req?: Partial<SelectRequest>): Promise<SelectResult> => {
    return apiClient.post('/proxy/select/dry-run', req ?? {});
  },

  select: async (req: SelectRequest): Promise<SelectResult> => {
    return apiClient.post('/proxy/select', req);
  },

  rollback: async (req: RollbackRequest): Promise<{ ok: boolean; rolled_back: boolean }> => {
    return apiClient.post('/proxy/rollback', req);
  },

  getHistory: async (operation?: string, page = 1, pageSize = 20): Promise<ProxyHistoryPage> => {
    return apiClient.get('/proxy/history', {
      params: { operation, page, page_size: pageSize },
    });
  },

  getAgyBindings: async (): Promise<AgyBindingsOverview> => {
    return apiClient.get('/proxy/agy-bindings');
  },

  getAgyCandidateNodes: async (params?: {
    include_incompatible?: boolean;
    dedupe_server?: boolean;
  }): Promise<AgyCandidateNodesResponse> => {
    return apiClient.get('/proxy/agy-bindings/nodes', { params });
  },

  probeAgyBindings: async (req?: AgyProbeRequest): Promise<AgyBindingsOverview> => {
    return apiClient.post('/proxy/agy-bindings/probe', req ?? {});
  },

  bindAgyAccount: async (account: string, req: AgyBindRequest): Promise<AgyAccountBinding> => {
    return apiClient.put(`/proxy/agy-bindings/${encodeURIComponent(account)}`, req);
  },

  unbindAgyAccount: async (account: string): Promise<{ ok: boolean; account: string }> => {
    return apiClient.delete(`/proxy/agy-bindings/${encodeURIComponent(account)}`);
  },

  autoAssignAgyBindings: async (req?: AgyAutoAssignRequest): Promise<AgyAutoAssignResult> => {
    return apiClient.post('/proxy/agy-bindings/auto-assign', req ?? {});
  },

  getAgyPolicy: async (): Promise<AgyProxyPolicy> => {
    return apiClient.get('/proxy/agy-bindings/policy');
  },

  updateAgyPolicy: async (policy: AgyProxyPolicy): Promise<AgyProxyPolicy> => {
    return apiClient.put('/proxy/agy-bindings/policy', policy);
  },

  updateAgyAccountRule: async (
    account: string,
    rule: AgyAccountProxyRule
  ): Promise<AgyProxyPolicy> => {
    return apiClient.put(`/proxy/agy-bindings/${encodeURIComponent(account)}/rule`, rule);
  },

  triggerAgyFallback: async (req?: AgyFallbackRequest): Promise<AgyFallbackResult> => {
    return apiClient.post('/proxy/agy-bindings/fallback', req ?? {});
  },

  getAgyDirectStatus: async (): Promise<AgyDirectStatusResponse> => {
    return apiClient.get('/proxy/agy-direct/status');
  },

  downloadAgyDirectCACert: async (): Promise<Blob> => {
    const response = await apiClient.getRaw('/proxy/agy-direct/ca.crt', {
      responseType: 'blob',
    });
    return response.data as Blob;
  },

  getAgyDirectClientBundle: async (): Promise<AgyDirectClientBundle> => {
    return apiClient.get('/proxy/agy-direct/client-bundle');
  },

  downloadAgyDirectBootstrapScript: async (): Promise<Blob> => {
    const response = await apiClient.getRaw('/proxy/agy-direct/bootstrap-script', {
      responseType: 'blob',
    });
    return response.data as Blob;
  },

  downloadAgyDirectLauncherScript: async (): Promise<Blob> => {
    const response = await apiClient.getRaw('/proxy/agy-direct/launcher-script', {
      responseType: 'blob',
    });
    return response.data as Blob;
  },

  createAgyDirectLaunchTicket: async (
    req: AgyDirectLaunchTicketRequest
  ): Promise<AgyDirectLaunchTicketResponse> => {
    return apiClient.post('/proxy/agy-direct/launch-ticket', req);
  },

  reloadAgyDirectSlots: async (): Promise<AgyDirectControlResponse> => {
    return apiClient.post('/proxy/agy-direct/reload');
  },

  resetAgyDirectCooldown: async (slot?: string): Promise<AgyDirectControlResponse> => {
    return apiClient.post('/proxy/agy-direct/reset-cooldown', { slot: slot ?? '' });
  },
};
