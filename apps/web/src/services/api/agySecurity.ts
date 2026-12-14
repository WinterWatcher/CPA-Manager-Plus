import { apiClient } from './client';
import { authFilesApi } from './authFiles';
import type {
  AgyAccountSecurityInfo,
  AgyAutoAssignResponse,
  AgyBindingUpdateRequest,
  AgyProbeResponse,
  AgySecurityOverviewResponse,
  AgySecuritySettings,
  AgySettingsUpdateRequest,
} from '@/types/agySecurity';

export interface AgyProbeRequest {
  name?: string;
  model?: string;
  auto_disable_tos?: boolean;
  include_disabled?: boolean;
}

export const agySecurityApi = {
  getOverview: async (): Promise<AgySecurityOverviewResponse> => {
    return apiClient.get<AgySecurityOverviewResponse>('/agy-security/overview');
  },

  updateBinding: async (
    req: AgyBindingUpdateRequest
  ): Promise<{ status: string; name: string; account_key: string; proxy_url: string }> => {
    return apiClient.put('/agy-security/binding', req);
  },

  autoAssign: async (): Promise<AgyAutoAssignResponse> => {
    return apiClient.post('/agy-security/auto-assign', {});
  },

  probe: async (req?: AgyProbeRequest): Promise<AgyProbeResponse> => {
    return apiClient.post('/agy-security/probe', req ?? {});
  },

  updateSettings: async (
    req: AgySettingsUpdateRequest
  ): Promise<{ status: string; synced_homes: number; settings: AgySecuritySettings }> => {
    return apiClient.put('/agy-security/settings', req);
  },

  setAccountDisabled: async (account: AgyAccountSecurityInfo, disabled: boolean) => {
    return authFilesApi.setStatus(
      {
        name: account.name,
        runtimeId: account.id,
        authIndex: account.auth_index ?? null,
        provider: 'agy',
      },
      disabled
    );
  },
};
