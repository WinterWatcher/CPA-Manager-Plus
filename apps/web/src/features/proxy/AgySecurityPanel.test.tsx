import { createElement } from 'react';
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AgySecurityPanel } from './AgySecurityPanel';
import { agySecurityApi } from '@/services/api/agySecurity';
import type { AgySecurityOverviewResponse } from '@/types/agySecurity';

const { showNotification } = vi.hoisted(() => ({ showNotification: vi.fn() }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { defaultValue?: string }) => options?.defaultValue || key,
  }),
}));

vi.mock('@/stores', () => ({
  useNotificationStore: (selector?: (state: { showNotification: typeof showNotification }) => unknown) => {
    const state = { showNotification };
    return selector ? selector(state) : state;
  },
}));

vi.mock('@/services/api/agySecurity', () => ({
  agySecurityApi: {
    getOverview: vi.fn(),
    updateBinding: vi.fn(),
    autoAssign: vi.fn(),
    probe: vi.fn(),
    updateSettings: vi.fn(),
    setAccountDisabled: vi.fn(),
  },
}));

const sampleOverview: AgySecurityOverviewResponse = {
  settings: {
    routing_strategy: 'round-robin',
    max_retry_credentials: 3,
    plugin_id: 'cliproxy-antigravity',
    mode: 'acp',
    acp_max_workers: 4,
    limits_refresh_interval: '15m',
    auto_disable_tos: true,
    enforce_limits: true,
    model_api_max_retries: 0,
    sandbox: true,
    dangerously_skip_permissions: false,
    binary_path: '/usr/local/bin/agy',
    proxy_map_file: '/etc/agy-account-proxies.conf',
    proxy_mux_config: '/etc/agy-proxy-mux/config.json',
  },
  summary: {
    total_accounts: 2,
    active_accounts: 1,
    disabled_accounts: 1,
    bound_accounts: 2,
    unique_active_proxies: 1,
    conflict_count: 0,
    healthy_slot_count: 2,
    total_slot_count: 2,
    sandbox_hardened_count: 2,
  },
  proxy_slots: [
    {
      proxy_url: 'http://127.0.0.1:2401',
      listen: '127.0.0.1',
      port: 2401,
      node_tag: 'jp-1',
      exit_ip: '54.238.1.10',
      reachable: true,
      assigned_to: ['acc1'],
    },
    {
      proxy_url: 'http://127.0.0.1:2402',
      listen: '127.0.0.1',
      port: 2402,
      node_tag: 'sg-1',
      exit_ip: '52.74.2.20',
      reachable: true,
      assigned_to: ['acc2'],
    },
  ],
  accounts: [
    {
      name: 'agy-acc1.json',
      id: 'agy-acc1.json',
      account_key: 'acc1',
      email: 'acc1@gmail.com',
      label: 'agy-acc1',
      home: '/opt/agy-homes/acc1',
      disabled: false,
      status: 'active',
      status_message: '',
      proxy_url: 'http://127.0.0.1:2401',
      exit_ip: '54.238.1.10',
      node_tag: 'jp-1',
      proxy_reachable: true,
      proxy_conflict: false,
      sandbox_enabled: true,
      auth_index: 'idx-1',
    },
    {
      name: 'agy-acc2.json',
      id: 'agy-acc2.json',
      account_key: 'acc2',
      email: 'acc2@gmail.com',
      label: 'agy-acc2',
      home: '/opt/agy-homes/acc2',
      disabled: true,
      status: 'disabled',
      status_message: 'disabled by operator',
      proxy_url: 'http://127.0.0.1:2402',
      exit_ip: '52.74.2.20',
      node_tag: 'sg-1',
      proxy_reachable: true,
      proxy_conflict: false,
      sandbox_enabled: true,
      auth_index: 'idx-2',
    },
  ],
  checked_at: '2026-12-14T14:00:00Z',
};

const getText = (node: ReactTestInstance): string =>
  node.children.map((child) => (typeof child === 'string' ? child : getText(child))).join('');

describe('AgySecurityPanel UI', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(agySecurityApi.getOverview).mockResolvedValue(sampleOverview);
    vi.mocked(agySecurityApi.autoAssign).mockResolvedValue({
      status: 'ok',
      assigned: [],
      unassigned: [],
    });
    vi.mocked(agySecurityApi.probe).mockResolvedValue({
      status: 'ok',
      total: 1,
      alive_count: 1,
      tos_count: 0,
      results: [
        {
          name: 'agy-acc1.json',
          account_key: 'acc1',
          email: 'acc1@gmail.com',
          proxy_url: 'http://127.0.0.1:2401',
          exit_ip: '54.238.1.10',
          model: 'gemini-4-carbon-low',
          status: 'alive',
          healthy: true,
          auto_disabled: false,
          latency_ms: 420,
          message: 'OK',
          checked_at: '2026-12-14T14:01:00Z',
        },
      ],
    });
    vi.mocked(agySecurityApi.updateSettings).mockResolvedValue({
      status: 'ok',
      synced_homes: 2,
      settings: sampleOverview.settings,
    });
  });

  it('renders native overview, accounts, and triggers probe & settings save', async () => {
    let renderer!: ReactTestRenderer;
    await act(async () => {
      renderer = create(createElement(AgySecurityPanel));
    });

    const text = getText(renderer.root);
    expect(text).toContain('Antigravity (agy) 安全隔离与独立出口管理');
    expect(text).toContain('acc1@gmail.com');
    expect(text).toContain('54.238.1.10');

    const probeBtn = renderer.root
      .findAllByType('button')
      .find((b) => getText(b).includes('全量推理验活'));
    expect(probeBtn).toBeDefined();

    await act(async () => {
      await probeBtn!.props.onClick();
    });
    expect(agySecurityApi.probe).toHaveBeenCalledWith({ auto_disable_tos: true });
    expect(getText(renderer.root)).toContain('gemini-4-carbon-low');

    const syncBtn = renderer.root
      .findAllByType('button')
      .find((b) => getText(b).includes('保存并同步所有账号沙箱'));
    expect(syncBtn).toBeDefined();

    await act(async () => {
      await syncBtn!.props.onClick();
    });
    expect(agySecurityApi.updateSettings).toHaveBeenCalledWith(
      expect.objectContaining({
        routing_strategy: 'round-robin',
        sync_home_sandbox: true,
      })
    );
  });

  it('renders graceful notice when CLIProxyAPI backend returns 404', async () => {
    vi.mocked(agySecurityApi.getOverview).mockRejectedValueOnce({ status: 404 });

    let renderer!: ReactTestRenderer;
    await act(async () => {
      renderer = create(createElement(AgySecurityPanel));
    });

    expect(getText(renderer.root)).toContain('/v0/management/agy-security');
  });
});
