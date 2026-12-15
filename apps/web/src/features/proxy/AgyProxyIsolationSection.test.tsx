import { createElement, type ReactNode } from 'react';
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { AgyProxyIsolationSection } from './AgyProxyIsolationSection';
import { proxyControlApi } from '@/services/api/proxyControl';
import type { AgyBindingsOverview, AgyProxyPolicy } from '@/types/proxyControl';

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

vi.mock('@/components/ui/Modal', () => ({
  Modal: ({
    open,
    title,
    children,
    footer,
  }: {
    open: boolean;
    title?: ReactNode;
    children?: ReactNode;
    footer?: ReactNode;
  }) => (open ? createElement('div', { 'data-mock-modal': true }, title, children, footer) : null),
}));

vi.mock('@/components/ui/Select', () => ({
  Select: ({
    value,
    onChange,
    options,
    ariaLabel,
  }: {
    value: string;
    onChange: (val: string) => void;
    options: Array<{ value: string; label: string }>;
    ariaLabel?: string;
  }) =>
    createElement(
      'select',
      {
        'aria-label': ariaLabel,
        value,
        onChange: (e: { target: { value: string } }) => onChange(e.target.value),
      },
      options.map((o) => createElement('option', { key: o.value, value: o.value }, o.label))
    ),
}));

vi.mock('@/services/api/proxyControl', () => ({
  proxyControlApi: {
    getAgyBindings: vi.fn(),
    getAgyCandidateNodes: vi.fn(),
    probeAgyBindings: vi.fn(),
    bindAgyAccount: vi.fn(),
    unbindAgyAccount: vi.fn(),
    autoAssignAgyBindings: vi.fn(),
    getAgyPolicy: vi.fn(),
    updateAgyPolicy: vi.fn(),
    updateAgyAccountRule: vi.fn(),
    triggerAgyFallback: vi.fn(),
  },
}));

const samplePolicy: AgyProxyPolicy = {
  auto_fallback_enabled: true,
  probe_interval_seconds: 180,
  failure_threshold: 2,
  cooldown_seconds: 300,
  fail_closed: true,
  default_fallback_mode: 'standby_then_filter',
  default_countries: ['US', 'SG'],
  default_node_types: ['vless', 'hysteria2'],
  default_node_categories: ['direct', 'residential'],
  excluded_domains: ['skyapp.me'],
  standby_pool: ['SG-STANDBY-01'],
  account_rules: {
    mierzwavernita: {
      locked: true,
      fallback_mode: 'disabled',
      notes: 'Ultra static residential',
    },
  },
};

const sampleOverview: AgyBindingsOverview = {
  enabled: true,
  subscription_available: true,
  summary: {
    total_accounts: 2,
    active_accounts: 2,
    bound_accounts: 2,
    unbound_active_accounts: 0,
    unique_exit_ips: 2,
    collision_count: 0,
    healthy_count: 1,
  },
  hardening: { available: false, checks: [] },
  policy: samplePolicy,
  fallback_history: [],
  bindings: [
    {
      account: 'mierzwavernita',
      auth_file_name: 'agy-mierzwavernita.json',
      email: 'mierzwavernita@gmail.com',
      disabled: false,
      bound: true,
      port: 2408,
      proxy_url: 'http://127.0.0.1:2408',
      node_tag: 'JP-TOK-05.ALL.ALL.1X.WS § 182',
      node_display_name: 'JP-TOK-05',
      node_server: 'jp-tok-05.skyvpn.uk',
      node_type: 'vless',
      node_category: 'residential',
      domain_group: 'skyvpn.uk',
      node_country: 'JP',
      exit_ip: '133.157.88.86',
      ip_collision: false,
      google_reachable: true,
      port_listening: true,
      health: 'healthy',
      consecutive_failures: 0,
      rule: samplePolicy.account_rules?.mierzwavernita,
    },
    {
      account: 'berggrenoram975',
      auth_file_name: 'agy-berggrenoram975.json',
      email: 'berggrenoram975@gmail.com',
      disabled: false,
      bound: true,
      port: 2401,
      proxy_url: 'http://127.0.0.1:2401',
      node_tag: 'US-LAX-01',
      node_display_name: 'US-LAX-01',
      node_server: 'us-lax-01.skyvpn.uk',
      node_type: 'vless',
      node_category: 'direct',
      domain_group: 'skyvpn.uk',
      node_country: 'US',
      exit_ip: '45.76.75.198',
      ip_collision: false,
      google_reachable: false,
      port_listening: true,
      health: 'failed',
      consecutive_failures: 2,
    },
  ],
  updated_at: '2026-12-15T02:00:00Z',
};

const getText = (node: ReactTestInstance): string =>
  node.children.map((child) => (typeof child === 'string' ? child : getText(child))).join('');

describe('AgyProxyIsolationSection', () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(proxyControlApi.getAgyBindings).mockResolvedValue(sampleOverview);
    vi.mocked(proxyControlApi.getAgyCandidateNodes).mockResolvedValue({
      subscription_available: true,
      total: 1,
      items: [
        {
          tag: 'SG-STANDBY-01',
          display_name: 'SG-STANDBY-01',
          type: 'tuic',
          category: 'direct',
          domain_group: 'skyvpn.uk',
          server: 'sg-standby.skyvpn.uk',
          country: 'SG',
          region: 'SG',
          google_compatible: true,
          in_standby_pool: true,
        },
      ],
    });
    vi.mocked(proxyControlApi.triggerAgyFallback).mockResolvedValue({
      dry_run: true,
      switched: [
        {
          id: 'fb-1',
          timestamp: '2026-12-15T02:01:00Z',
          account: 'berggrenoram975',
          trigger: 'manual',
          reason: 'manual_dry_run',
          source: 'global_standby',
          from_node_tag: 'US-LAX-01',
          to_node_tag: 'SG-STANDBY-01',
          dry_run: true,
          success: true,
        },
      ],
      overview: sampleOverview,
    });
    vi.mocked(proxyControlApi.updateAgyPolicy).mockResolvedValue(samplePolicy);
  });

  it('renders policy summary, locked account rule, and triggers fallback dry-run', async () => {
    let renderer!: ReactTestRenderer;
    await act(async () => {
      renderer = create(createElement(AgyProxyIsolationSection));
    });

    const text = getText(renderer.root);
    expect(text).toContain('AGY 账号独立出口 IP 隔离与安全基线');
    expect(text).toContain('自动 Fallback: 开启');
    expect(text).toContain('排除域名: skyapp.me');
    expect(text).toContain('已锁定');
    expect(text).toContain('连续失败 2 次');

    const fbBtn = renderer.root
      .findAllByType('button')
      .find((b) => getText(b).includes('Fallback 检查'));
    expect(fbBtn).toBeDefined();

    await act(async () => {
      await fbBtn!.props.onClick();
    });

    expect(proxyControlApi.triggerAgyFallback).toHaveBeenCalledWith(
      expect.objectContaining({ dry_run: true })
    );
    expect(getText(renderer.root)).toContain('SG-STANDBY-01');
  });

  it('opens global policy & standby pool modal and saves policy', async () => {
    let renderer!: ReactTestRenderer;
    await act(async () => {
      renderer = create(createElement(AgyProxyIsolationSection));
    });

    const polBtn = renderer.root
      .findAllByType('button')
      .find((b) => getText(b).trim() === '策略与备用池');
    expect(polBtn).toBeDefined();

    await act(async () => {
      await polBtn!.props.onClick();
    });

    expect(proxyControlApi.getAgyCandidateNodes).toHaveBeenCalled();

    const saveBtn = renderer.root
      .findAllByType('button')
      .find((b) => getText(b).includes('保存全局策略与备用池'));
    expect(saveBtn).toBeDefined();

    await act(async () => {
      await saveBtn!.props.onClick();
    });

    expect(proxyControlApi.updateAgyPolicy).toHaveBeenCalledWith(
      expect.objectContaining({
        excluded_domains: ['skyapp.me'],
        standby_pool: ['SG-STANDBY-01'],
      })
    );
  });
});
