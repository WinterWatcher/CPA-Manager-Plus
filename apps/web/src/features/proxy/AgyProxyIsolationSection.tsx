import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { Select } from '@/components/ui/Select';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { Modal } from '@/components/ui/Modal';
import { LoadingSpinner } from '@/components/ui/LoadingSpinner';
import { IconCopy, IconDownload, IconExternalLink, IconGlobe, IconRefreshCw, IconShieldCheck } from '@/components/ui/icons';
import { useNotificationStore } from '@/stores';
import { proxyControlApi } from '@/services/api/proxyControl';
import type {
  AgyAccountBinding,
  AgyAccountProxyRule,
  AgyAutoAssignRequest,
  AgyBindingsOverview,
  AgyCandidateNode,
  AgyDirectLaunchTicketResponse,
  AgyDirectStatusResponse,
  AgyFallbackMode,
  AgyFallbackResult,
  AgyProxyPolicy,
} from '@/types/proxyControl';
import styles from './ProxyManagementPage.module.scss';

const COUNTRY_PRESETS = ['US', 'SG', 'JP', 'DE', 'GB', 'CA', 'AU', 'KR', 'TW', 'NL', 'FR'];
const TYPE_PRESETS = ['vless', 'hysteria2', 'tuic', 'vmess', 'trojan', 'shadowsocks'];
const CATEGORY_PRESETS: Array<{ value: string; label: string }> = [
  { value: 'direct', label: '直连' },
  { value: 'residential', label: '住宅' },
  { value: 'dedicated', label: '专线' },
  { value: 'cdn', label: 'CDN' },
];

const CATEGORY_LABEL_MAP: Record<string, string> = {
  direct: '直连',
  residential: '住宅',
  dedicated: '专线',
  cdn: 'CDN',
};

const FALLBACK_MODE_LABEL_MAP: Record<string, string> = {
  inherit: '继承全局',
  disabled: '禁止切换',
  standby_only: '仅限备用池',
  standby_then_filter: '备用池优先 + 条件兜底',
};

const SOURCE_LABEL_MAP: Record<string, string> = {
  account_backup: '账号备用池',
  global_standby: '全局备用池',
  dynamic_filter: '条件筛选池',
  none: '无匹配节点',
};

const DEFAULT_POLICY: AgyProxyPolicy = {
  auto_fallback_enabled: false,
  probe_interval_seconds: 300,
  failure_threshold: 2,
  cooldown_seconds: 300,
  fail_closed: true,
  default_fallback_mode: 'standby_then_filter',
  default_countries: ['US', 'SG', 'JP', 'DE', 'GB'],
  default_node_types: ['vless', 'hysteria2', 'tuic'],
  default_node_categories: ['direct', 'residential'],
  excluded_domains: [],
  standby_pool: [],
  account_rules: {},
};

function parseCsvList(input: string, upper = false): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  input
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
    .forEach((raw) => {
      const val = upper ? raw.toUpperCase() : raw.toLowerCase();
      if (!seen.has(val)) {
        seen.add(val);
        out.push(val);
      }
    });
  return out;
}

function toggleChip(list: string[] | undefined, value: string): string[] {
  const current = list ?? [];
  if (current.includes(value)) {
    return current.filter((item) => item !== value);
  }
  return [...current, value];
}

function domainIsExcluded(node: AgyCandidateNode, excludedDomains: string[]): boolean {
  if (excludedDomains.length === 0) return false;
  const srv = (node.server || '').toLowerCase();
  const grp = (node.domain_group || '').toLowerCase();
  return excludedDomains.some((raw) => {
    const d = raw.trim().toLowerCase();
    return d && (grp === d || srv === d || srv.endsWith(`.${d}`) || srv.includes(d));
  });
}

export function AgyProxyIsolationSection() {
  const { t } = useTranslation();
  const showNotification = useNotificationStore((state) => state.showNotification);

  const [overview, setOverview] = useState<AgyBindingsOverview | null>(null);
  const [directStatus, setDirectStatus] = useState<AgyDirectStatusResponse | null>(null);
  const [directCopying, setDirectCopying] = useState(false);
  const [directDownloading, setDirectDownloading] = useState(false);
  const [directScriptDownloading, setDirectScriptDownloading] = useState(false);
  const [directSlotsModalOpen, setDirectSlotsModalOpen] = useState(false);
  const [directSlotBusy, setDirectSlotBusy] = useState<string | null>(null);
  const [launchModalOpen, setLaunchModalOpen] = useState(false);
  const [launchSlot, setLaunchSlot] = useState<string>('auto');
  const [launchClient, setLaunchClient] = useState<'app' | 'ide' | 'cli'>('app');
  const [launchBusy, setLaunchBusy] = useState(false);
  const [launcherDownloading, setLauncherDownloading] = useState(false);
  const [lastLaunchTicket, setLastLaunchTicket] = useState<AgyDirectLaunchTicketResponse | null>(null);
  const [setupGuideOpen, setSetupGuideOpen] = useState(false);
  const [setupGuideDir, setSetupGuideDir] = useState('C:\\Software\\Antigravity-jailbreak');
  const [setupGuideSk, setSetupGuideSk] = useState('');
  const [loading, setLoading] = useState(true);
  const [probingAccount, setProbingAccount] = useState<string | null>(null);

  // Bind / Switch modal state
  const [bindTarget, setBindTarget] = useState<AgyAccountBinding | null>(null);
  const [candidateNodes, setCandidateNodes] = useState<AgyCandidateNode[]>([]);
  const [nodesLoading, setNodesLoading] = useState(false);
  const [includeIncompatible, setIncludeIncompatible] = useState(false);
  const [dedupeByServer, setDedupeByServer] = useState(true);
  const [respectExcludedDomains, setRespectExcludedDomains] = useState(true);
  const [nodeSearch, setNodeSearch] = useState('');
  const [nodeCountryFilter, setNodeCountryFilter] = useState('ALL');
  const [nodeTypeFilter, setNodeTypeFilter] = useState('ALL');
  const [nodeCategoryFilter, setNodeCategoryFilter] = useState('ALL');
  const [selectedNodeTag, setSelectedNodeTag] = useState('');
  const [customPort, setCustomPort] = useState('');
  const [probeAfterBind, setProbeAfterBind] = useState(true);
  const [bindingSaving, setBindingSaving] = useState(false);

  // Unbind confirmation modal state
  const [unbindTarget, setUnbindTarget] = useState<AgyAccountBinding | null>(null);
  const [unbinding, setUnbinding] = useState(false);

  // Global policy & standby pool modal state
  const [policyModalOpen, setPolicyModalOpen] = useState(false);
  const [policyTab, setPolicyTab] = useState<'policy' | 'history'>('policy');
  const [policyDraft, setPolicyDraft] = useState<AgyProxyPolicy>(DEFAULT_POLICY);
  const [excludedDomainsInput, setExcludedDomainsInput] = useState('');
  const [standbySearch, setStandbySearch] = useState('');
  const [standbyCountryFilter, setStandbyCountryFilter] = useState('ALL');
  const [standbyTypeFilter, setStandbyTypeFilter] = useState('ALL');
  const [standbyCategoryFilter, setStandbyCategoryFilter] = useState('ALL');
  const [savingPolicy, setSavingPolicy] = useState(false);

  // Per-account rule modal state
  const [ruleTarget, setRuleTarget] = useState<AgyAccountBinding | null>(null);
  const [ruleDraft, setRuleDraft] = useState<AgyAccountProxyRule>({ locked: false, fallback_mode: 'inherit' });
  const [ruleExcludedInput, setRuleExcludedInput] = useState('');
  const [ruleBackupSearch, setRuleBackupSearch] = useState('');
  const [ruleBackupCountry, setRuleBackupCountry] = useState('ALL');
  const [savingRule, setSavingRule] = useState(false);

  // Strategy Auto-Assign modal state
  const [autoAssignModalOpen, setAutoAssignModalOpen] = useState(false);
  const [autoAssignDraft, setAutoAssignDraft] = useState<AgyAutoAssignRequest>({
    rebalance_collisions: true,
    include_disabled: false,
    preferred_countries: ['US', 'SG', 'JP'],
    allowed_node_types: ['vless', 'hysteria2', 'tuic'],
    allowed_categories: ['direct', 'residential'],
    excluded_domains: [],
    use_standby_pool_first: false,
  });
  const [autoAssignExcludedInput, setAutoAssignExcludedInput] = useState('');
  const [autoAssigning, setAutoAssigning] = useState(false);

  // Fallback evaluation/execution modal state
  const [fallbackModalOpen, setFallbackModalOpen] = useState(false);
  const [fallbackAccount, setFallbackAccount] = useState<string>('');
  const [fallbackRunning, setFallbackRunning] = useState(false);
  const [fallbackResult, setFallbackResult] = useState<AgyFallbackResult | null>(null);

  const loadOverview = useCallback(async () => {
    try {
      const [data, direct] = await Promise.all([
        proxyControlApi.getAgyBindings(),
        proxyControlApi.getAgyDirectStatus().catch(() => null),
      ]);
      setOverview(data);
      setDirectStatus(direct);
    } catch {
      setOverview(null);
    } finally {
      setLoading(false);
    }
  }, []);

  const copyTextWithFallback = useCallback(async (text: string): Promise<void> => {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      try {
        await navigator.clipboard.writeText(text);
        return;
      } catch {
        // Fallback below for non-HTTPS or denied clipboard permissions.
      }
    }
    if (typeof document === 'undefined') {
      throw new Error('当前环境不支持剪贴板写入');
    }
    const textarea = document.createElement('textarea');
    textarea.value = text;
    textarea.setAttribute('readonly', 'true');
    textarea.style.position = 'fixed';
    textarea.style.opacity = '0';
    textarea.style.pointerEvents = 'none';
    document.body.appendChild(textarea);
    textarea.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(textarea);
    if (!ok) {
      throw new Error('浏览器拒绝了剪贴板复制操作');
    }
  }, []);

  const handleCopyDirectBundle = useCallback(async () => {
    setDirectCopying(true);
    try {
      const bundle = await proxyControlApi.getAgyDirectClientBundle();
      await copyTextWithFallback(JSON.stringify(bundle, null, 2));
      showNotification('已复制 AGY 客户端直连配置包（含 CA 证书与目标域名）', 'success');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      showNotification(`导出配置失败: ${msg}`, 'error');
    } finally {
      setDirectCopying(false);
    }
  }, [copyTextWithFallback, showNotification]);

  const handleDownloadDirectCA = useCallback(async () => {
    setDirectDownloading(true);
    try {
      const blob = await proxyControlApi.downloadAgyDirectCACert();
      if (!blob || blob.size === 0) {
        showNotification('服务端尚未挂载 CA 根证书', 'error');
        return;
      }
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'agy-direct-ca.crt';
      a.click();
      URL.revokeObjectURL(url);
      showNotification('已下载私有 CA 根证书 (agy-direct-ca.crt)', 'success');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      showNotification(`下载失败: ${msg}`, 'error');
    } finally {
      setDirectDownloading(false);
    }
  }, [showNotification]);

  const handleDownloadDirectBootstrap = useCallback(async () => {
    setDirectScriptDownloading(true);
    try {
      const blob = await proxyControlApi.downloadAgyDirectBootstrapScript();
      if (!blob || blob.size === 0) {
        showNotification('生成安装脚本失败', 'error');
        return;
      }
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'setup-agy-direct.ps1';
      a.click();
      URL.revokeObjectURL(url);
      showNotification('已下载客户端一键接入脚本 (setup-agy-direct.ps1)', 'success');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      showNotification(`下载脚本失败: ${msg}`, 'error');
    } finally {
      setDirectScriptDownloading(false);
    }
  }, [showNotification]);

  const handleReloadDirectSlots = useCallback(async () => {
    setDirectSlotBusy('reload');
    try {
      const res = await proxyControlApi.reloadAgyDirectSlots();
      if (res.pool) {
        setDirectStatus((prev) => (prev ? { ...prev, gateway_reachable: true, pool: res.pool } : prev));
      }
      showNotification('已刷新服务端免代理直连槽位池', 'success');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      showNotification(`刷新槽位失败: ${msg}`, 'error');
    } finally {
      setDirectSlotBusy(null);
    }
  }, [showNotification]);

  const handleDownloadDirectLauncher = useCallback(async () => {
    setLauncherDownloading(true);
    try {
      const blob = await proxyControlApi.downloadAgyDirectLauncherScript();
      if (!blob || blob.size === 0) {
        showNotification('生成启动器安装脚本失败', 'error');
        return;
      }
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = 'install-agy-launcher.ps1';
      a.click();
      URL.revokeObjectURL(url);
      showNotification('已下载启动器安装脚本 (install-agy-launcher.ps1)，免管理员运行即可注册 agy-direct://', 'success');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      showNotification(`下载启动器失败: ${msg}`, 'error');
    } finally {
      setLauncherDownloading(false);
    }
  }, [showNotification]);

  const handleCopyCommand = useCallback(
    async (cmd: string, label: string) => {
      try {
        await copyTextWithFallback(cmd);
        showNotification(`已复制${label}`, 'success');
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : String(err);
        showNotification(`复制失败: ${msg}`, 'error');
      }
    },
    [copyTextWithFallback, showNotification]
  );

  const normalizedKitDir = useMemo(() => {
    const trimmed = setupGuideDir.trim().replace(/[\\/]+$/, '');
    return trimmed || 'C:\\Software\\Antigravity-jailbreak';
  }, [setupGuideDir]);

  const setupInitCommand = useMemo(() => {
    const skVal = setupGuideSk.trim() || '<你的SK>';
    const parts = [
      `powershell -NoProfile -ExecutionPolicy Bypass -File "${normalizedKitDir}\\direct\\bootstrap-new-pc.ps1"`,
      `-SK "${skVal}"`,
    ];
    if (directStatus?.server_host) {
      parts.push(`-ServerHost "${directStatus.server_host}"`);
    }
    if (directStatus?.server_port && directStatus.server_port !== 443) {
      parts.push(`-ServerPort ${directStatus.server_port}`);
    }
    if (directStatus?.sync_domain && directStatus.sync_domain !== 'agy-sync.local') {
      parts.push(`-SyncDomain "${directStatus.sync_domain}"`);
    }
    return parts.join(' ');
  }, [directStatus?.server_host, directStatus?.server_port, directStatus?.sync_domain, normalizedKitDir, setupGuideSk]);

  const setupOpsCommands = useMemo(
    () => [
      {
        label: '查状态',
        cmd: `powershell -NoProfile -ExecutionPolicy Bypass -File "${normalizedKitDir}\\direct\\agy-direct-ctl.ps1" -Action status`,
      },
      {
        label: '重启隧道与分流',
        cmd: `powershell -NoProfile -ExecutionPolicy Bypass -File "${normalizedKitDir}\\direct\\agy-direct-ctl.ps1" -Action restart`,
      },
      {
        label: '一键切回官方直连',
        cmd: `powershell -NoProfile -ExecutionPolicy Bypass -File "${normalizedKitDir}\\direct\\agy-direct-ctl.ps1" -Action restore`,
      },
      {
        label: '重新导出新机包',
        cmd: `powershell -NoProfile -ExecutionPolicy Bypass -File "${normalizedKitDir}\\direct\\agy-direct-ctl.ps1" -Action export-pack`,
      },
    ],
    [normalizedKitDir]
  );

  const triggerLaunchUri = useCallback((uri: string) => {
    const a = document.createElement('a');
    a.href = uri;
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
  }, []);

  const handleOpenLaunchModal = useCallback((slot = 'auto') => {
    setLaunchSlot(slot || 'auto');
    setLastLaunchTicket(null);
    setLaunchModalOpen(true);
  }, []);

  const handleAuthorizeAndLaunch = useCallback(
    async (overrideSlot?: string) => {
      const targetSlot = overrideSlot !== undefined ? overrideSlot : launchSlot;
      setLaunchBusy(true);
      try {
        const res = await proxyControlApi.createAgyDirectLaunchTicket({
          slot: targetSlot === 'auto' ? '' : targetSlot,
          client: launchClient,
        });
        setLastLaunchTicket(res);
        setLaunchSlot(targetSlot || 'auto');
        setLaunchModalOpen(true);
        triggerLaunchUri(res.launch_uri);
        showNotification(
          `已签发一次性授权票据并唤起本地 Antigravity（${res.slot || '自动轮询池'}）`,
          'success'
        );
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : String(err);
        showNotification(`签发启动授权失败: ${msg}`, 'error');
      } finally {
        setLaunchBusy(false);
      }
    },
    [launchClient, launchSlot, showNotification, triggerLaunchUri]
  );

  const handleCopyLaunchUri = useCallback(async () => {
    if (!lastLaunchTicket?.launch_uri) return;
    try {
      await copyTextWithFallback(lastLaunchTicket.launch_uri);
      showNotification('已复制一次性启动链接（5 分钟内有效，用后即焚）', 'success');
    } catch (err: unknown) {
      const msg = err instanceof Error ? err.message : String(err);
      showNotification(`复制失败: ${msg}`, 'error');
    }
  }, [copyTextWithFallback, lastLaunchTicket, showNotification]);

  const handleResetDirectCooldown = useCallback(
    async (slot?: string) => {
      const busyKey = slot || 'all';
      setDirectSlotBusy(busyKey);
      try {
        const res = await proxyControlApi.resetAgyDirectCooldown(slot);
        if (res.pool) {
          setDirectStatus((prev) => (prev ? { ...prev, gateway_reachable: true, pool: res.pool } : prev));
        }
        showNotification(
          slot ? `已重置槽位 ${slot} 冷却` : `已重置 ${res.reset_count ?? 0} 个冷却槽位`,
          'success'
        );
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : String(err);
        showNotification(`重置冷却失败: ${msg}`, 'error');
      } finally {
        setDirectSlotBusy(null);
      }
    },
    [showNotification]
  );

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  const loadCandidateNodes = useCallback(
    async (withIncompatible: boolean, withDedupe: boolean) => {
      setNodesLoading(true);
      try {
        const res = await proxyControlApi.getAgyCandidateNodes({
          include_incompatible: withIncompatible,
          dedupe_server: withDedupe,
        });
        setCandidateNodes(res?.items || []);
      } catch (err: unknown) {
        const msg = err instanceof Error ? err.message : String(err);
        showNotification(msg, 'error');
      } finally {
        setNodesLoading(false);
      }
    },
    [showNotification]
  );

  const ensureNodesLoaded = useCallback(async () => {
    if (candidateNodes.length === 0) {
      await loadCandidateNodes(false, false);
    }
  }, [candidateNodes.length, loadCandidateNodes]);

  const handleOpenBindModal = useCallback(
    (binding: AgyAccountBinding) => {
      setBindTarget(binding);
      setSelectedNodeTag(binding.node_tag || '');
      setCustomPort(binding.port ? String(binding.port) : '');
      setNodeSearch('');
      setNodeCountryFilter('ALL');
      setNodeTypeFilter('ALL');
      setNodeCategoryFilter('ALL');
      setRespectExcludedDomains(true);
      setProbeAfterBind(true);
      void loadCandidateNodes(includeIncompatible, dedupeByServer);
    },
    [dedupeByServer, includeIncompatible, loadCandidateNodes]
  );

  const handleToggleIncompatible = useCallback(
    (checked: boolean) => {
      setIncludeIncompatible(checked);
      if (bindTarget) {
        void loadCandidateNodes(checked, dedupeByServer);
      }
    },
    [bindTarget, dedupeByServer, loadCandidateNodes]
  );

  const handleToggleDedupe = useCallback(
    (checked: boolean) => {
      setDedupeByServer(checked);
      if (bindTarget) {
        void loadCandidateNodes(includeIncompatible, checked);
      }
    },
    [bindTarget, includeIncompatible, loadCandidateNodes]
  );

  const handleProbe = useCallback(
    async (account?: string) => {
      const key = account || '__ALL__';
      setProbingAccount(key);
      try {
        const data = await proxyControlApi.probeAgyBindings(account ? { account } : {});
        setOverview(data);
        showNotification(
          t('proxy_management.agy_probe_success', {
            defaultValue: account
              ? `${account} 出口检测完成`
              : `全量检测完成：${data.summary.unique_exit_ips} 个独立出口 IP`,
          }),
          data.summary.collision_count > 0 ? 'warning' : 'success'
        );
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setProbingAccount(null);
      }
    },
    [showNotification, t]
  );

  const handleOpenPolicyModal = useCallback(() => {
    const cur = overview?.policy ?? DEFAULT_POLICY;
    setPolicyDraft({
      ...DEFAULT_POLICY,
      ...cur,
      default_countries: cur.default_countries ?? [],
      default_node_types: cur.default_node_types ?? [],
      default_node_categories: cur.default_node_categories ?? [],
      excluded_domains: cur.excluded_domains ?? [],
      standby_pool: cur.standby_pool ?? [],
    });
    setExcludedDomainsInput((cur.excluded_domains ?? []).join(', '));
    setStandbySearch('');
    setStandbyCountryFilter('ALL');
    setStandbyTypeFilter('ALL');
    setStandbyCategoryFilter('ALL');
    setPolicyTab('policy');
    setPolicyModalOpen(true);
    void loadCandidateNodes(false, false);
  }, [loadCandidateNodes, overview?.policy]);

  const handleSavePolicy = useCallback(async () => {
    setSavingPolicy(true);
    try {
      const payload: AgyProxyPolicy = {
        ...policyDraft,
        excluded_domains: parseCsvList(excludedDomainsInput, false),
      };
      const saved = await proxyControlApi.updateAgyPolicy(payload);
      setPolicyDraft(saved);
      await loadOverview();
      setPolicyModalOpen(false);
      showNotification('代理策略与全局备用池已保存', 'success');
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setSavingPolicy(false);
    }
  }, [excludedDomainsInput, loadOverview, policyDraft, showNotification]);

  const handleOpenRuleModal = useCallback(
    (binding: AgyAccountBinding) => {
      const existing = binding.rule ?? overview?.policy?.account_rules?.[binding.account];
      setRuleTarget(binding);
      setRuleDraft({
        locked: existing?.locked ?? false,
        fallback_mode: (existing?.fallback_mode as AgyFallbackMode) || 'inherit',
        preferred_countries: existing?.preferred_countries ?? [],
        allowed_node_types: existing?.allowed_node_types ?? [],
        allowed_categories: existing?.allowed_categories ?? [],
        excluded_domains: existing?.excluded_domains ?? [],
        backup_nodes: existing?.backup_nodes ?? [],
        primary_node_tag: existing?.primary_node_tag ?? binding.node_tag ?? '',
        notes: existing?.notes ?? '',
      });
      setRuleExcludedInput((existing?.excluded_domains ?? []).join(', '));
      setRuleBackupSearch('');
      setRuleBackupCountry('ALL');
      void ensureNodesLoaded();
    },
    [ensureNodesLoaded, overview?.policy?.account_rules]
  );

  const handleSaveRule = useCallback(async () => {
    if (!ruleTarget) return;
    setSavingRule(true);
    try {
      const payload: AgyAccountProxyRule = {
        ...ruleDraft,
        excluded_domains: parseCsvList(ruleExcludedInput, false),
      };
      await proxyControlApi.updateAgyAccountRule(ruleTarget.account, payload);
      setRuleTarget(null);
      await loadOverview();
      showNotification(`${ruleTarget.account} 绑定策略与备用池已更新`, 'success');
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setSavingRule(false);
    }
  }, [loadOverview, ruleDraft, ruleExcludedInput, ruleTarget, showNotification]);

  const handleOpenAutoAssignModal = useCallback(() => {
    const pol = overview?.policy ?? DEFAULT_POLICY;
    setAutoAssignDraft({
      rebalance_collisions: true,
      include_disabled: false,
      preferred_countries: pol.default_countries ?? ['US', 'SG', 'JP'],
      allowed_node_types: pol.default_node_types ?? ['vless', 'hysteria2', 'tuic'],
      allowed_categories: pol.default_node_categories ?? ['direct', 'residential'],
      excluded_domains: pol.excluded_domains ?? [],
      use_standby_pool_first: (pol.standby_pool?.length ?? 0) > 0,
    });
    setAutoAssignExcludedInput((pol.excluded_domains ?? []).join(', '));
    setAutoAssignModalOpen(true);
  }, [overview?.policy]);

  const handleExecuteAutoAssign = useCallback(async () => {
    setAutoAssigning(true);
    try {
      const res = await proxyControlApi.autoAssignAgyBindings({
        ...autoAssignDraft,
        excluded_domains: parseCsvList(autoAssignExcludedInput, false),
      });
      setOverview(res.overview);
      setAutoAssignModalOpen(false);
      if (res.errors && res.errors.length > 0) {
        showNotification(`已分配 ${res.assigned.length} 个账号，部分跳过/失败: ${res.errors[0]}`, 'warning');
      } else {
        showNotification(`已按策略分配 ${res.assigned.length} 个独立出口 IP`, 'success');
      }
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setAutoAssigning(false);
    }
  }, [autoAssignDraft, autoAssignExcludedInput, showNotification]);

  const handleQuickRebalance = useCallback(async () => {
    setAutoAssigning(true);
    try {
      const pol = overview?.policy ?? DEFAULT_POLICY;
      const res = await proxyControlApi.autoAssignAgyBindings({
        rebalance_collisions: true,
        include_disabled: false,
        preferred_countries: pol.default_countries,
        allowed_node_types: pol.default_node_types,
        allowed_categories: pol.default_node_categories,
        excluded_domains: pol.excluded_domains,
        use_standby_pool_first: (pol.standby_pool?.length ?? 0) > 0,
      });
      setOverview(res.overview);
      showNotification(`已重排 ${res.assigned.length} 个碰撞账号`, res.errors && res.errors.length > 0 ? 'warning' : 'success');
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setAutoAssigning(false);
    }
  }, [overview?.policy, showNotification]);

  const handleOpenFallbackModal = useCallback(
    async (account = '') => {
      setFallbackAccount(account);
      setFallbackResult(null);
      setFallbackModalOpen(true);
      setFallbackRunning(true);
      try {
        const res = await proxyControlApi.triggerAgyFallback({
          account: account || undefined,
          dry_run: true,
          force: Boolean(account),
          reason: account ? 'manual_account_fallback_preview' : 'manual_global_fallback_preview',
        });
        setFallbackResult(res);
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setFallbackRunning(false);
      }
    },
    [showNotification]
  );

  const handleRunFallback = useCallback(
    async (dryRun: boolean) => {
      setFallbackRunning(true);
      try {
        const res = await proxyControlApi.triggerAgyFallback({
          account: fallbackAccount || undefined,
          dry_run: dryRun,
          force: Boolean(fallbackAccount),
          reason: dryRun ? 'manual_dry_run' : 'manual_execute_fallback',
        });
        setFallbackResult(res);
        setOverview(res.overview);
        if (!dryRun) {
          const okCount = res.switched.filter((ev) => ev.success).length;
          showNotification(
            okCount > 0 ? `Fallback 已执行：成功切换 ${okCount} 个账号` : 'Fallback 执行完成，无可切换账号或均失败',
            res.errors && res.errors.length > 0 ? 'warning' : 'success'
          );
        }
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setFallbackRunning(false);
      }
    },
    [fallbackAccount, showNotification]
  );

  const handleConfirmBind = useCallback(async () => {
    if (!bindTarget || !selectedNodeTag) return;
    setBindingSaving(true);
    try {
      const parsedPort = customPort.trim() ? parseInt(customPort.trim(), 10) : undefined;
      await proxyControlApi.bindAgyAccount(bindTarget.account, {
        node_tag: selectedNodeTag,
        port: parsedPort && !Number.isNaN(parsedPort) ? parsedPort : undefined,
        probe_after_bind: probeAfterBind,
        sync_auth_file: true,
      });
      setBindTarget(null);
      await loadOverview();
      showNotification(
        t('proxy_management.agy_bind_success', {
          defaultValue: `${bindTarget.account} 已绑定到所选节点`,
        }),
        'success'
      );
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setBindingSaving(false);
    }
  }, [bindTarget, customPort, loadOverview, probeAfterBind, selectedNodeTag, showNotification, t]);

  const handleConfirmUnbind = useCallback(async () => {
    if (!unbindTarget) return;
    setUnbinding(true);
    try {
      await proxyControlApi.unbindAgyAccount(unbindTarget.account);
      const removedAcc = unbindTarget.account;
      setUnbindTarget(null);
      await loadOverview();
      showNotification(
        t('proxy_management.agy_unbind_success', {
          defaultValue: `${removedAcc} 已解除独立代理绑定`,
        }),
        'success'
      );
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setUnbinding(false);
    }
  }, [loadOverview, showNotification, t, unbindTarget]);

  const modalCountryOptions = useMemo(() => {
    const set = new Set<string>();
    candidateNodes.forEach((n) => {
      if (n.country) set.add(n.country.toUpperCase());
    });
    return [
      { value: 'ALL', label: '全部国家' },
      ...Array.from(set)
        .sort()
        .map((c) => ({ value: c, label: c })),
    ];
  }, [candidateNodes]);

  const modalTypeOptions = useMemo(() => {
    const set = new Set<string>();
    candidateNodes.forEach((n) => {
      if (n.type) set.add(n.type.toLowerCase());
    });
    return [
      { value: 'ALL', label: '全部协议' },
      ...Array.from(set)
        .sort()
        .map((tp) => ({ value: tp, label: tp.toUpperCase() })),
    ];
  }, [candidateNodes]);

  const modalCategoryOptions = useMemo(
    () => [
      { value: 'ALL', label: '全部类别' },
      ...CATEGORY_PRESETS,
    ],
    []
  );

  const policyExcludedDomains = overview?.policy?.excluded_domains ?? [];

  const filteredCandidates = useMemo(() => {
    const q = nodeSearch.trim().toLowerCase();
    return candidateNodes.filter((n) => {
      if (nodeCountryFilter !== 'ALL' && n.country.toUpperCase() !== nodeCountryFilter) {
        return false;
      }
      if (nodeTypeFilter !== 'ALL' && n.type.toLowerCase() !== nodeTypeFilter) {
        return false;
      }
      if (nodeCategoryFilter !== 'ALL' && (n.category || 'direct').toLowerCase() !== nodeCategoryFilter) {
        return false;
      }
      if (respectExcludedDomains && domainIsExcluded(n, policyExcludedDomains)) {
        return false;
      }
      if (!q) return true;
      return (
        n.display_name.toLowerCase().includes(q) ||
        n.tag.toLowerCase().includes(q) ||
        n.server.toLowerCase().includes(q) ||
        n.country.toLowerCase().includes(q) ||
        (n.domain_group || '').toLowerCase().includes(q)
      );
    });
  }, [
    candidateNodes,
    nodeCategoryFilter,
    nodeCountryFilter,
    nodeSearch,
    nodeTypeFilter,
    policyExcludedDomains,
    respectExcludedDomains,
  ]);

  const standbyPoolCandidates = useMemo(() => {
    const q = standbySearch.trim().toLowerCase();
    return candidateNodes.filter((n) => {
      if (standbyCountryFilter !== 'ALL' && n.country.toUpperCase() !== standbyCountryFilter) {
        return false;
      }
      if (standbyTypeFilter !== 'ALL' && n.type.toLowerCase() !== standbyTypeFilter) {
        return false;
      }
      if (standbyCategoryFilter !== 'ALL' && (n.category || 'direct').toLowerCase() !== standbyCategoryFilter) {
        return false;
      }
      if (!q) return true;
      return (
        n.tag.toLowerCase().includes(q) ||
        n.server.toLowerCase().includes(q) ||
        n.country.toLowerCase().includes(q)
      );
    });
  }, [candidateNodes, standbyCategoryFilter, standbyCountryFilter, standbySearch, standbyTypeFilter]);

  const ruleBackupCandidates = useMemo(() => {
    const q = ruleBackupSearch.trim().toLowerCase();
    return candidateNodes.filter((n) => {
      if (ruleBackupCountry !== 'ALL' && n.country.toUpperCase() !== ruleBackupCountry) {
        return false;
      }
      if (!q) return true;
      return (
        n.tag.toLowerCase().includes(q) ||
        n.server.toLowerCase().includes(q) ||
        n.country.toLowerCase().includes(q)
      );
    });
  }, [candidateNodes, ruleBackupCountry, ruleBackupSearch]);

  if (loading) {
    return null;
  }

  if (!overview || (!overview.enabled && overview.bindings.length === 0)) {
    return null;
  }

  const { summary, hardening, bindings } = overview;
  const policy = overview.policy ?? DEFAULT_POLICY;
  const fallbackHistory = overview.fallback_history ?? [];

  return (
    <Card>
      <div className={styles.cardHeader}>
        <div className={styles.headerTitleGroup}>
          <h3 className={styles.cardTitle}>
            {t('proxy_management.agy_section_title', {
              defaultValue: 'AGY 账号独立出口 IP 隔离与安全基线',
            })}
          </h3>
          <p className={styles.subtitle}>
            {t('proxy_management.agy_section_subtitle', {
              defaultValue:
                '为每个 Antigravity (agy) 账号绑定独立 sing-box 本地出口端口，支持按国家/协议/节点类型筛选、全局及账号级备用池与自动 Fallback。',
            })}
          </p>
        </div>
        <div className={styles.headerActions}>
          <Button
            size="sm"
            variant="secondary"
            disabled={!overview.subscription_available}
            onClick={handleOpenPolicyModal}
          >
            <span>策略与备用池</span>
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={probingAccount !== null || bindings.length === 0}
            onClick={() => handleProbe()}
          >
            {probingAccount === '__ALL__' ? <LoadingSpinner size={14} /> : <IconShieldCheck size={14} />}
            <span>
              {t('proxy_management.agy_btn_probe_all', { defaultValue: '检测全部出口 IP' })}
            </span>
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={fallbackRunning || !overview.subscription_available}
            onClick={() => handleOpenFallbackModal('')}
          >
            <span>Fallback 检查</span>
          </Button>
          <Button
            size="sm"
            variant="primary"
            disabled={autoAssigning || !overview.subscription_available}
            onClick={handleOpenAutoAssignModal}
          >
            {autoAssigning ? <LoadingSpinner size={14} /> : <IconRefreshCw size={14} />}
            <span>
              {t('proxy_management.agy_btn_auto_assign', { defaultValue: '按策略自动分配' })}
            </span>
          </Button>
          {summary.collision_count > 0 && (
            <Button
              size="sm"
              variant="danger"
              disabled={autoAssigning || !overview.subscription_available}
              onClick={handleQuickRebalance}
            >
              <span>重排碰撞 IP</span>
            </Button>
          )}
        </div>
      </div>

      {/* KPI Summary Strip */}
      <div className={styles.agySummaryRow}>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>已隔离 / 总账号</span>
          <span className={styles.agyKpiValue}>
            {summary.bound_accounts} / {summary.total_accounts}
          </span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>独立出口 IP 数</span>
          <span className={styles.agyKpiValue}>{summary.unique_exit_ips}</span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>Google 连通正常</span>
          <span className={styles.agyKpiValue}>{summary.healthy_count}</span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>IP 碰撞账号</span>
          <span
            className={`${styles.agyKpiValue} ${
              summary.collision_count > 0 ? styles.agyDangerText : styles.agySuccessText
            }`}
          >
            {summary.collision_count}
          </span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>全局备用池节点</span>
          <span className={styles.agyKpiValue}>{policy.standby_pool?.length ?? 0}</span>
        </div>
      </div>

      {/* Two-Column Overview Cards: Direct Gateway + Fallback Policy */}
      <div
        className={`${styles.agyOverviewGrid} ${!directStatus ? styles.agyOverviewGridSingle : ''}`}
      >
        {directStatus && (
          <div className={styles.agyOverviewCard}>
            <div className={styles.agyOverviewCardHeader}>
              <div className={styles.agyOverviewCardTitle}>
                <IconGlobe size={15} />
                <span>免代理直连网关</span>
              </div>
              <div className={styles.agyOverviewCardBadges}>
                <span
                  className={`${styles.healthPill} ${
                    directStatus.gateway_reachable ? styles.healthy : styles.failed
                  }`}
                >
                  {directStatus.gateway_reachable ? '在线' : '离线'}
                </span>
                <span
                  className={`${styles.healthPill} ${
                    directStatus.ca_cert_available ? styles.healthy : styles.degraded
                  }`}
                >
                  CA {directStatus.ca_cert_available ? '已就绪' : '未配置'}
                </span>
              </div>
            </div>

            <div className={styles.agyOverviewMetrics}>
              <div className={styles.agyOverviewMetric}>
                <span className={styles.agyOverviewMetricLabel}>可用槽位</span>
                <span className={styles.agyOverviewMetricValue}>
                  {directStatus.pool
                    ? `${directStatus.pool.healthy} / ${directStatus.pool.total}`
                    : '—'}
                </span>
                {directStatus.pool && directStatus.pool.cooling > 0 && (
                  <span className={styles.agyDangerMeta}>
                    冷却中 {directStatus.pool.cooling}
                  </span>
                )}
              </div>
              <div className={styles.agyOverviewMetric}>
                <span className={styles.agyOverviewMetricLabel}>累计转发请求</span>
                <span className={styles.agyOverviewMetricValue}>
                  {directStatus.pool ? directStatus.pool.total_requests : '—'}
                </span>
              </div>
            </div>

            <div className={styles.agyOverviewMetaRow}>
              <span className={styles.agyOverviewMetaLabel}>入口</span>
              <code className={styles.agyEndpointChip}>
                {directStatus.server_host
                  ? `${directStatus.server_host}${directStatus.server_port ? `:${directStatus.server_port}` : ''}`
                  : '未配置'}
              </code>
              {directStatus.sync_domain && (
                <code className={styles.agyEndpointChip}>{directStatus.sync_domain}</code>
              )}
              {!directStatus.gateway_reachable && directStatus.error && (
                <span className={styles.agyDangerMeta}>{directStatus.error}</span>
              )}
            </div>

            <div className={styles.agyOverviewCardFooter}>
              <span className={styles.agySubMeta}>
                {directStatus.target_hosts?.length ?? 0} 个拦截域名
              </span>
              <div className={styles.agyOverviewActions}>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => setDirectSlotsModalOpen(true)}
                >
                  管理槽位 ({directStatus.pool?.total ?? 0})
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  disabled={directDownloading || !directStatus.ca_cert_available}
                  title={!directStatus.ca_cert_available ? '服务端尚未挂载私有 CA 根证书' : undefined}
                  onClick={handleDownloadDirectCA}
                >
                  <span className={styles.agyBtnInner}>
                    {directDownloading ? <LoadingSpinner size={13} /> : <IconDownload size={13} />}
                    <span>下载 CA 证书</span>
                  </span>
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  disabled={directScriptDownloading}
                  onClick={handleDownloadDirectBootstrap}
                >
                  <span className={styles.agyBtnInner}>
                    {directScriptDownloading ? <LoadingSpinner size={13} /> : <IconDownload size={13} />}
                    <span>安装脚本</span>
                  </span>
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() => setSetupGuideOpen(true)}
                >
                  <span>新机部署向导</span>
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  disabled={!directStatus.gateway_reachable}
                  title={!directStatus.gateway_reachable ? '直连网关离线，暂无法授权启动' : undefined}
                  onClick={() => handleOpenLaunchModal('auto')}
                >
                  <span className={styles.agyBtnInner}>
                    <IconExternalLink size={13} />
                    <span>打开 Antigravity</span>
                  </span>
                </Button>
                <Button
                  size="sm"
                  variant="secondary"
                  disabled={directCopying}
                  onClick={handleCopyDirectBundle}
                >
                  <span className={styles.agyBtnInner}>
                    {directCopying ? <LoadingSpinner size={13} /> : <IconCopy size={13} />}
                    <span>{directCopying ? '导出中...' : '复制插件配置包'}</span>
                  </span>
                </Button>
              </div>
            </div>
          </div>
        )}

        <div className={styles.agyOverviewCard}>
          <div className={styles.agyOverviewCardHeader}>
            <div className={styles.agyOverviewCardTitle}>
              <IconShieldCheck size={15} />
              <span>Fallback 策略基线</span>
            </div>
            <div className={styles.agyOverviewCardBadges}>
              <span
                className={`${styles.healthPill} ${
                  policy.auto_fallback_enabled ? styles.healthy : styles.unknown
                }`}
              >
                自动 Fallback:{' '}
                {policy.auto_fallback_enabled
                  ? `开启 (${policy.probe_interval_seconds}s / ${policy.failure_threshold}次)`
                  : '仅手动'}
              </span>
              <span
                className={`${styles.healthPill} ${
                  policy.fail_closed ? styles.healthy : styles.degraded
                }`}
              >
                Fail-Closed: {policy.fail_closed ? '严格禁止串IP' : '宽松'}
              </span>
            </div>
          </div>

          <div className={styles.agyPolicyTagList}>
            <span className={styles.agyPolicyTag}>
              默认模式: {FALLBACK_MODE_LABEL_MAP[policy.default_fallback_mode] || policy.default_fallback_mode}
            </span>
            {policy.default_countries && policy.default_countries.length > 0 && (
              <span className={styles.agyPolicyTag}>国家: {policy.default_countries.join(', ')}</span>
            )}
            {policy.default_node_types && policy.default_node_types.length > 0 && (
              <span className={styles.agyPolicyTag}>协议: {policy.default_node_types.join(', ')}</span>
            )}
            {policy.default_node_categories && policy.default_node_categories.length > 0 && (
              <span className={styles.agyPolicyTag}>
                类别: {policy.default_node_categories.map((c) => CATEGORY_LABEL_MAP[c] || c).join(', ')}
              </span>
            )}
            {policy.excluded_domains && policy.excluded_domains.length > 0 && (
              <span className={`${styles.agyPolicyTag} ${styles.agyPolicyTagDanger}`}>
                排除域名: {policy.excluded_domains.join(', ')}
              </span>
            )}
          </div>

          <div className={styles.agyOverviewCardFooter}>
            <span className={styles.agySubMeta}>
              备用池节点: {policy.standby_pool?.length ?? 0} · 切换记录: {fallbackHistory.length}
            </span>
            <Button size="sm" variant="secondary" onClick={handleOpenPolicyModal}>
              编辑策略 / 查看切换记录 ({fallbackHistory.length})
            </Button>
          </div>
        </div>
      </div>

      {/* CPA Hardening Posture Checks */}
      {hardening.available && hardening.checks.length > 0 && (
        <div className={styles.agyChecksBar}>
          <span className={styles.agyChecksTitle}>CPA 安全策略基线:</span>
          <div className={styles.agyChecksList}>
            {hardening.checks.map((chk) => (
              <span
                key={chk.key}
                className={`${styles.healthPill} ${chk.passed ? styles.healthy : styles.failed}`}
                title={`${chk.label}: ${chk.actual || 'unset'} (expected: ${chk.expected || '-'})`}
              >
                {chk.label}: {chk.actual || 'unset'}
              </span>
            ))}
          </div>
        </div>
      )}

      {/* Per-account Bindings Table */}
      <div className={styles.tableWrapper}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>账号 / 邮箱</th>
              <th>凭证状态</th>
              <th>本地端口</th>
              <th>绑定节点 (类别/协议)</th>
              <th>实测出口 IP</th>
              <th>Google 连通</th>
              <th>策略 / 备用池</th>
              <th>{t('proxy_management.col_actions')}</th>
            </tr>
          </thead>
          <tbody>
            {bindings.map((b) => {
              const rule = b.rule;
              const isLocked = Boolean(rule?.locked);
              const modeLabel = rule?.fallback_mode
                ? FALLBACK_MODE_LABEL_MAP[rule.fallback_mode] || rule.fallback_mode
                : '继承全局';
              const backupCount = rule?.backup_nodes?.length ?? 0;
              return (
                <tr key={b.account}>
                  <td>
                    <div className={styles.agyAccountCell}>
                      <span className={styles.propValue}>{b.account}</span>
                      {b.email && <span className={styles.agySubMeta}>{b.email}</span>}
                    </div>
                  </td>
                  <td>
                    <span className={`${styles.healthPill} ${b.disabled ? styles.unknown : styles.healthy}`}>
                      {b.disabled ? '已停用' : '启用中'}
                    </span>
                  </td>
                  <td>
                    {b.bound ? (
                      <div className={styles.agyAccountCell}>
                        <code>{b.proxy_url || `http://127.0.0.1:${b.port}`}</code>
                        <span className={b.port_listening ? styles.agySuccessMeta : styles.agyDangerMeta}>
                          {b.port_listening ? 'listening' : 'down'}
                        </span>
                      </div>
                    ) : (
                      <span className={styles.agySubMeta}>—</span>
                    )}
                  </td>
                  <td>
                    {b.bound ? (
                      <div className={styles.agyAccountCell}>
                        <span>{b.node_display_name || b.node_tag || '—'}</span>
                        <span className={styles.agySubMeta}>
                          {[
                            b.node_country,
                            b.node_category ? CATEGORY_LABEL_MAP[b.node_category] || b.node_category : '',
                            b.node_type,
                            b.domain_group || b.node_server,
                          ]
                            .filter(Boolean)
                            .join(' · ')}
                        </span>
                      </div>
                    ) : (
                      <span className={styles.agySubMeta}>未绑定</span>
                    )}
                  </td>
                  <td>
                    {b.exit_ip ? (
                      <div className={styles.agyAccountCell}>
                        <code className={b.ip_collision ? styles.agyDangerText : undefined}>
                          {b.exit_ip}
                        </code>
                        {b.ip_collision && b.collision_with && b.collision_with.length > 0 && (
                          <span className={styles.agyDangerMeta}>
                            冲突: {b.collision_with.join(', ')}
                          </span>
                        )}
                      </div>
                    ) : (
                      <span className={styles.agySubMeta}>—</span>
                    )}
                  </td>
                  <td>
                    <div className={styles.agyAccountCell}>
                      <span className={`${styles.healthPill} ${styles[b.health] || styles.unknown}`}>
                        {t(`proxy_management.agy_health_${b.health}`, { defaultValue: b.health })}
                      </span>
                      {typeof b.google_latency_ms === 'number' && b.google_latency_ms > 0 && (
                        <span className={styles.agySubMeta}>{b.google_latency_ms} ms</span>
                      )}
                      {(b.consecutive_failures ?? 0) > 0 && (
                        <span className={styles.agyDangerMeta}>连续失败 {b.consecutive_failures} 次</span>
                      )}
                      {b.last_error && <span className={styles.agyDangerMeta}>{b.last_error}</span>}
                    </div>
                  </td>
                  <td>
                    <div className={styles.agyAccountCell}>
                      <div className={styles.agyNodeOptionBadges}>
                        {isLocked && (
                          <span className={`${styles.healthPill} ${styles.healthy}`}>已锁定</span>
                        )}
                        <span className={`${styles.healthPill} ${styles.unknown}`}>{modeLabel}</span>
                      </div>
                      <span className={styles.agySubMeta}>
                        {rule?.preferred_countries && rule.preferred_countries.length > 0
                          ? `限:${rule.preferred_countries.join(',')} · `
                          : ''}
                        {rule?.allowed_categories && rule.allowed_categories.length > 0
                          ? `${rule.allowed_categories.map((c) => CATEGORY_LABEL_MAP[c] || c).join(',')} · `
                          : ''}
                        专属备用: {backupCount}
                      </span>
                    </div>
                  </td>
                  <td>
                    <div className={styles.agyRowActions}>
                      <Button
                        size="sm"
                        variant="secondary"
                        disabled={!b.bound || probingAccount !== null}
                        onClick={() => handleProbe(b.account)}
                      >
                        {probingAccount === b.account ? <LoadingSpinner size={14} /> : '检测'}
                      </Button>
                      <Button
                        size="sm"
                        variant="secondary"
                        disabled={!overview.subscription_available}
                        onClick={() => handleOpenBindModal(b)}
                      >
                        {b.bound ? '切换节点' : '绑定节点'}
                      </Button>
                      <Button
                        size="sm"
                        variant="secondary"
                        onClick={() => handleOpenRuleModal(b)}
                      >
                        策略
                      </Button>
                      {b.bound && !isLocked && (
                        <Button
                          size="sm"
                          variant="ghost"
                          disabled={!overview.subscription_available}
                          onClick={() => handleOpenFallbackModal(b.account)}
                        >
                          Fallback
                        </Button>
                      )}
                      {b.bound && (
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() => setUnbindTarget(b)}
                        >
                          解绑
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
            {bindings.length === 0 && (
              <tr>
                <td colSpan={8} style={{ textAlign: 'center', padding: '24px', color: 'var(--text-tertiary)' }}>
                  未检测到 agy 账号或代理映射
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {/* Bind / Switch Node Modal (Country / Type / Category / Domain filters) */}
      <Modal
        open={Boolean(bindTarget)}
        onClose={() => setBindTarget(null)}
        title={`为 ${bindTarget?.account ?? ''} 绑定独立出口节点`}
        width={720}
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setBindTarget(null)}>
              {t('proxy_management.modal_cancel')}
            </Button>
            <Button
              variant="primary"
              disabled={!selectedNodeTag || bindingSaving}
              onClick={handleConfirmBind}
            >
              {bindingSaving ? <LoadingSpinner size={16} /> : '保存并生效'}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div className={styles.agyModalFilters4}>
            <Input
              placeholder="搜索节点名 / 域名 / 国家"
              value={nodeSearch}
              onChange={(e) => setNodeSearch(e.target.value)}
            />
            <Select
              value={nodeCountryFilter}
              onChange={(val) => setNodeCountryFilter(val)}
              options={modalCountryOptions}
              ariaLabel="筛选国家"
            />
            <Select
              value={nodeTypeFilter}
              onChange={(val) => setNodeTypeFilter(val)}
              options={modalTypeOptions}
              ariaLabel="筛选协议"
            />
            <Select
              value={nodeCategoryFilter}
              onChange={(val) => setNodeCategoryFilter(val)}
              options={modalCategoryOptions}
              ariaLabel="筛选节点类别"
            />
          </div>

          <div className={styles.agyModalToggles}>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={!includeIncompatible}
                onChange={(e) => handleToggleIncompatible(!e.target.checked)}
              />
              <span>仅显示 Google 兼容区 (排除 HK/CN/MO)</span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={respectExcludedDomains}
                onChange={(e) => setRespectExcludedDomains(e.target.checked)}
              />
              <span>
                隐藏策略排除域名
                {policyExcludedDomains.length > 0 ? ` (${policyExcludedDomains.join(', ')})` : ''}
              </span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={dedupeByServer}
                onChange={(e) => handleToggleDedupe(e.target.checked)}
              />
              <span>按服务器主机去重</span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={probeAfterBind}
                onChange={(e) => setProbeAfterBind(e.target.checked)}
              />
              <span>绑定后立即检测出口 IP</span>
            </label>
          </div>

          <Input
            type="number"
            label="本地 HTTP 代理端口 (留空则自动分配)"
            value={customPort}
            onChange={(e) => setCustomPort(e.target.value)}
          />

          <div className={styles.agyNodePickerList}>
            {nodesLoading ? (
              <div style={{ padding: 16, textAlign: 'center' }}>
                <LoadingSpinner size={20} />
              </div>
            ) : (
              filteredCandidates.map((node) => {
                const isSelected = selectedNodeTag === node.tag;
                const usedByOther = (node.in_use_by || []).filter(
                  (acc) => acc !== bindTarget?.account
                );
                return (
                  <button
                    key={node.tag}
                    type="button"
                    className={`${styles.agyNodeOption} ${
                      isSelected ? styles.agyNodeOptionSelected : ''
                    }`}
                    onClick={() => setSelectedNodeTag(node.tag)}
                  >
                    <div className={styles.agyNodeOptionMain}>
                      <strong>{node.display_name || node.tag}</strong>
                      <span className={styles.agySubMeta}>
                        {node.country} · {CATEGORY_LABEL_MAP[node.category || 'direct'] || node.category || 'direct'} ·{' '}
                        {node.type.toUpperCase()} · {node.server}
                      </span>
                    </div>
                    <div className={styles.agyNodeOptionBadges}>
                      {node.in_standby_pool && (
                        <span className={`${styles.healthPill} ${styles.healthy}`}>全局备用池</span>
                      )}
                      {!node.google_compatible && (
                        <span className={`${styles.healthPill} ${styles.failed}`}>非兼容区</span>
                      )}
                      {usedByOther.length > 0 && (
                        <span className={`${styles.healthPill} ${styles.degraded}`}>
                          已占用: {usedByOther.join(', ')}
                        </span>
                      )}
                    </div>
                  </button>
                );
              })
            )}
            {!nodesLoading && filteredCandidates.length === 0 && (
              <div style={{ padding: 16, textAlign: 'center', color: 'var(--text-tertiary)' }}>
                当前过滤条件下无匹配节点
              </div>
            )}
          </div>
        </div>
      </Modal>

      {/* Global Policy, Standby Pool & History Modal */}
      <Modal
        open={policyModalOpen}
        onClose={() => setPolicyModalOpen(false)}
        title="AGY 代理全局策略、备用池与切换记录"
        width={760}
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setPolicyModalOpen(false)}>
              {t('proxy_management.modal_cancel')}
            </Button>
            {policyTab === 'policy' && (
              <Button variant="primary" disabled={savingPolicy} onClick={handleSavePolicy}>
                {savingPolicy ? <LoadingSpinner size={16} /> : '保存全局策略与备用池'}
              </Button>
            )}
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div className={styles.agyTabs}>
            <button
              type="button"
              className={`${styles.agyTabBtn} ${policyTab === 'policy' ? styles.agyTabBtnActive : ''}`}
              onClick={() => setPolicyTab('policy')}
            >
              全局 Fallback 策略与备用池
            </button>
            <button
              type="button"
              className={`${styles.agyTabBtn} ${policyTab === 'history' ? styles.agyTabBtnActive : ''}`}
              onClick={() => setPolicyTab('history')}
            >
              切换审计记录 ({fallbackHistory.length})
            </button>
          </div>

          {policyTab === 'policy' ? (
            <>
              <div className={styles.agyFormSection}>
                <div className={styles.toggleRow}>
                  <div className={styles.toggleInfo}>
                    <span className={styles.toggleTitle}>启用后台自动巡检与自动 Fallback</span>
                    <span className={styles.toggleDesc}>
                      按周期探测已启用且未锁定的账号出口；连续失败达到阈值时自动按「账号备用池 -&gt; 全局备用池 -&gt; 条件筛选池」切换
                    </span>
                  </div>
                  <ToggleSwitch
                    checked={policyDraft.auto_fallback_enabled}
                    onChange={(v) => setPolicyDraft((p) => ({ ...p, auto_fallback_enabled: v }))}
                    ariaLabel="启用自动 Fallback"
                  />
                </div>
                <div className={styles.toggleRow}>
                  <div className={styles.toggleInfo}>
                    <span className={styles.toggleTitle}>Fail-Closed（严格禁止串用代理）</span>
                    <span className={styles.toggleDesc}>
                      仅当找不到独立可用节点时保留原配置告警，绝不共享或回退到其他账号 IP
                    </span>
                  </div>
                  <ToggleSwitch
                    checked={policyDraft.fail_closed}
                    onChange={(v) => setPolicyDraft((p) => ({ ...p, fail_closed: v }))}
                    ariaLabel="Fail-Closed"
                  />
                </div>
                <div className={styles.agyFormGrid2}>
                  <Input
                    type="number"
                    label="巡检周期 (秒, 30-3600)"
                    value={String(policyDraft.probe_interval_seconds)}
                    onChange={(e) =>
                      setPolicyDraft((p) => ({
                        ...p,
                        probe_interval_seconds: parseInt(e.target.value || '300', 10) || 300,
                      }))
                    }
                  />
                  <Input
                    type="number"
                    label="触发 Fallback 连续失败阈值"
                    value={String(policyDraft.failure_threshold)}
                    onChange={(e) =>
                      setPolicyDraft((p) => ({
                        ...p,
                        failure_threshold: parseInt(e.target.value || '2', 10) || 2,
                      }))
                    }
                  />
                  <Input
                    type="number"
                    label="同一账号切换冷却时间 (秒)"
                    value={String(policyDraft.cooldown_seconds)}
                    onChange={(e) =>
                      setPolicyDraft((p) => ({
                        ...p,
                        cooldown_seconds: parseInt(e.target.value || '300', 10) || 0,
                      }))
                    }
                  />
                  <div>
                    <div className={styles.agyFieldLabel} style={{ marginBottom: 6 }}>
                      默认 Fallback 模式
                    </div>
                    <Select
                      value={policyDraft.default_fallback_mode}
                      onChange={(v) =>
                        setPolicyDraft((p) => ({
                          ...p,
                          default_fallback_mode: v as AgyProxyPolicy['default_fallback_mode'],
                        }))
                      }
                      options={[
                        { value: 'standby_then_filter', label: '备用池优先 + 条件筛选兜底' },
                        { value: 'standby_only', label: '仅从备用池选取' },
                        { value: 'disabled', label: '禁用自动切换' },
                      ]}
                      ariaLabel="默认 Fallback 模式"
                    />
                  </div>
                </div>
              </div>

              <div className={styles.agyFormSection}>
                <span className={styles.agyFieldLabel}>默认允许 / 优先国家（空=不限）</span>
                <div className={styles.agyChipGroup}>
                  {COUNTRY_PRESETS.map((c) => {
                    const active = (policyDraft.default_countries ?? []).includes(c);
                    return (
                      <button
                        key={c}
                        type="button"
                        className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                        onClick={() =>
                          setPolicyDraft((p) => ({
                            ...p,
                            default_countries: toggleChip(p.default_countries, c),
                          }))
                        }
                      >
                        {c}
                      </button>
                    );
                  })}
                </div>

                <span className={styles.agyFieldLabel}>默认允许协议类型（空=不限）</span>
                <div className={styles.agyChipGroup}>
                  {TYPE_PRESETS.map((tp) => {
                    const active = (policyDraft.default_node_types ?? []).includes(tp);
                    return (
                      <button
                        key={tp}
                        type="button"
                        className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                        onClick={() =>
                          setPolicyDraft((p) => ({
                            ...p,
                            default_node_types: toggleChip(p.default_node_types, tp),
                          }))
                        }
                      >
                        {tp.toUpperCase()}
                      </button>
                    );
                  })}
                </div>

                <span className={styles.agyFieldLabel}>默认允许节点类别（空=不限）</span>
                <div className={styles.agyChipGroup}>
                  {CATEGORY_PRESETS.map((cat) => {
                    const active = (policyDraft.default_node_categories ?? []).includes(cat.value);
                    return (
                      <button
                        key={cat.value}
                        type="button"
                        className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                        onClick={() =>
                          setPolicyDraft((p) => ({
                            ...p,
                            default_node_categories: toggleChip(p.default_node_categories, cat.value),
                          }))
                        }
                      >
                        {cat.label}
                      </button>
                    );
                  })}
                </div>

                <div style={{ display: 'flex', gap: 8, alignItems: 'flex-end' }}>
                  <div style={{ flex: 1 }}>
                    <Input
                      label="全局排除域名（逗号分隔，例如 skyapp.me）"
                      value={excludedDomainsInput}
                      onChange={(e) => setExcludedDomainsInput(e.target.value)}
                      placeholder="skyapp.me"
                    />
                  </div>
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => {
                      const list = parseCsvList(excludedDomainsInput, false);
                      if (!list.includes('skyapp.me')) {
                        setExcludedDomainsInput([...list, 'skyapp.me'].join(', '));
                      }
                    }}
                  >
                    + 排除 skyapp.me
                  </Button>
                </div>
              </div>

              <div className={styles.agyFormSection}>
                <span className={styles.agyFieldLabel}>
                  全局备用节点池（已选 {policyDraft.standby_pool?.length ?? 0} 个，按优先级从上到下分配）
                </span>
                {(policyDraft.standby_pool?.length ?? 0) > 0 && (
                  <div className={styles.agyStandbySelectedList}>
                    {(policyDraft.standby_pool ?? []).map((tag, idx) => (
                      <div key={tag} className={styles.agyStandbySelectedItem}>
                        <span>
                          #{idx + 1} <code>{tag}</code>
                        </span>
                        <Button
                          size="sm"
                          variant="ghost"
                          onClick={() =>
                            setPolicyDraft((p) => ({
                              ...p,
                              standby_pool: (p.standby_pool ?? []).filter((x) => x !== tag),
                            }))
                          }
                        >
                          移除
                        </Button>
                      </div>
                    ))}
                  </div>
                )}

                <div className={styles.agyModalFilters4}>
                  <Input
                    placeholder="搜索加入全局备用池的节点"
                    value={standbySearch}
                    onChange={(e) => setStandbySearch(e.target.value)}
                  />
                  <Select
                    value={standbyCountryFilter}
                    onChange={setStandbyCountryFilter}
                    options={modalCountryOptions}
                    ariaLabel="备用池国家筛选"
                  />
                  <Select
                    value={standbyTypeFilter}
                    onChange={setStandbyTypeFilter}
                    options={modalTypeOptions}
                    ariaLabel="备用池协议筛选"
                  />
                  <Select
                    value={standbyCategoryFilter}
                    onChange={setStandbyCategoryFilter}
                    options={modalCategoryOptions}
                    ariaLabel="备用池类别筛选"
                  />
                </div>
                <div className={styles.agyNodePickerList} style={{ maxHeight: 170 }}>
                  {standbyPoolCandidates.slice(0, 60).map((n) => {
                    const selected = (policyDraft.standby_pool ?? []).includes(n.tag);
                    return (
                      <button
                        key={n.tag}
                        type="button"
                        className={`${styles.agyNodeOption} ${
                          selected ? styles.agyNodeOptionSelected : ''
                        }`}
                        onClick={() =>
                          setPolicyDraft((p) => ({
                            ...p,
                            standby_pool: toggleChip(p.standby_pool, n.tag),
                          }))
                        }
                      >
                        <div className={styles.agyNodeOptionMain}>
                          <strong>{n.display_name || n.tag}</strong>
                          <span className={styles.agySubMeta}>
                            {n.country} · {CATEGORY_LABEL_MAP[n.category || 'direct'] || n.category || 'direct'} ·{' '}
                            {n.type.toUpperCase()} · {n.server}
                          </span>
                        </div>
                        <span className={`${styles.healthPill} ${selected ? styles.healthy : styles.unknown}`}>
                          {selected ? '已在备用池' : '+ 加入'}
                        </span>
                      </button>
                    );
                  })}
                </div>
              </div>
            </>
          ) : (
            <div className={styles.agyFallbackList}>
              {fallbackHistory.length === 0 ? (
                <div style={{ padding: 24, textAlign: 'center', color: 'var(--text-tertiary)' }}>
                  暂无 Fallback 切换记录
                </div>
              ) : (
                fallbackHistory.map((ev) => (
                  <div key={ev.id} className={styles.agyFallbackRow}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                      <strong>
                        {ev.account} · {SOURCE_LABEL_MAP[ev.source] || ev.source}
                      </strong>
                      <span className={`${styles.healthPill} ${ev.success ? styles.healthy : styles.failed}`}>
                        {ev.success ? '切换成功' : '切换失败'}
                      </span>
                    </div>
                    <span className={styles.agySubMeta}>
                      {ev.timestamp} · 触发: {ev.trigger} ({ev.reason})
                    </span>
                    <span>
                      节点: <code>{ev.from_node_tag || '—'}</code> -&gt;{' '}
                      <code>{ev.to_node_tag || '—'}</code>
                      {ev.to_exit_ip ? ` (IP: ${ev.to_exit_ip})` : ''}
                    </span>
                    {ev.error && <span className={styles.agyDangerMeta}>{ev.error}</span>}
                  </div>
                ))
              )}
            </div>
          )}
        </div>
      </Modal>

      {/* Per-Account Rule & Backup Pool Modal */}
      <Modal
        open={Boolean(ruleTarget)}
        onClose={() => setRuleTarget(null)}
        title={`账号 ${ruleTarget?.account ?? ''} 绑定策略与专属备用池`}
        width={700}
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setRuleTarget(null)}>
              {t('proxy_management.modal_cancel')}
            </Button>
            <Button variant="primary" disabled={savingRule} onClick={handleSaveRule}>
              {savingRule ? <LoadingSpinner size={16} /> : '保存账号策略'}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div className={styles.agyFormSection}>
            <div className={styles.toggleRow}>
              <div className={styles.toggleInfo}>
                <span className={styles.toggleTitle}>锁定当前节点（禁止自动 Fallback 与碰撞重排）</span>
                <span className={styles.toggleDesc}>
                  适合独占静态住宅 IP（如 Ultra 账号 mierzwavernita），任何自动调度都不会挪动它
                </span>
              </div>
              <ToggleSwitch
                checked={ruleDraft.locked}
                onChange={(v) => setRuleDraft((r) => ({ ...r, locked: v }))}
                ariaLabel="锁定账号节点"
              />
            </div>

            <div className={styles.agyFormGrid2}>
              <div>
                <div className={styles.agyFieldLabel} style={{ marginBottom: 6 }}>
                  账号级 Fallback 策略
                </div>
                <Select
                  value={ruleDraft.fallback_mode || 'inherit'}
                  onChange={(v) =>
                    setRuleDraft((r) => ({ ...r, fallback_mode: v as AgyFallbackMode }))
                  }
                  options={[
                    { value: 'inherit', label: '继承全局策略' },
                    { value: 'standby_then_filter', label: '备用池优先 + 条件筛选' },
                    { value: 'standby_only', label: '仅从备用池切换' },
                    { value: 'disabled', label: '禁止切换' },
                  ]}
                  ariaLabel="账号级 Fallback 策略"
                />
              </div>
              <Input
                label="备注 (可选)"
                value={ruleDraft.notes ?? ''}
                onChange={(e) => setRuleDraft((r) => ({ ...r, notes: e.target.value }))}
                placeholder="例如: Ultra 独占静态住宅 IP"
              />
            </div>
          </div>

          <div className={styles.agyFormSection}>
            <span className={styles.agyFieldLabel}>限定国家（不选则继承全局）</span>
            <div className={styles.agyChipGroup}>
              {COUNTRY_PRESETS.map((c) => {
                const active = (ruleDraft.preferred_countries ?? []).includes(c);
                return (
                  <button
                    key={c}
                    type="button"
                    className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                    onClick={() =>
                      setRuleDraft((r) => ({
                        ...r,
                        preferred_countries: toggleChip(r.preferred_countries, c),
                      }))
                    }
                  >
                    {c}
                  </button>
                );
              })}
            </div>

            <span className={styles.agyFieldLabel}>限定协议类型（不选则继承全局）</span>
            <div className={styles.agyChipGroup}>
              {TYPE_PRESETS.map((tp) => {
                const active = (ruleDraft.allowed_node_types ?? []).includes(tp);
                return (
                  <button
                    key={tp}
                    type="button"
                    className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                    onClick={() =>
                      setRuleDraft((r) => ({
                        ...r,
                        allowed_node_types: toggleChip(r.allowed_node_types, tp),
                      }))
                    }
                  >
                    {tp.toUpperCase()}
                  </button>
                );
              })}
            </div>

            <span className={styles.agyFieldLabel}>限定节点类别（不选则继承全局）</span>
            <div className={styles.agyChipGroup}>
              {CATEGORY_PRESETS.map((cat) => {
                const active = (ruleDraft.allowed_categories ?? []).includes(cat.value);
                return (
                  <button
                    key={cat.value}
                    type="button"
                    className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                    onClick={() =>
                      setRuleDraft((r) => ({
                        ...r,
                        allowed_categories: toggleChip(r.allowed_categories, cat.value),
                      }))
                    }
                  >
                    {cat.label}
                  </button>
                );
              })}
            </div>

            <Input
              label="账号级额外排除域名（逗号分隔，与全局排除叠加）"
              value={ruleExcludedInput}
              onChange={(e) => setRuleExcludedInput(e.target.value)}
              placeholder="skyapp.me"
            />
          </div>

          <div className={styles.agyFormSection}>
            <span className={styles.agyFieldLabel}>
              账号专属备用节点池（最高优先级，已选 {ruleDraft.backup_nodes?.length ?? 0} 个）
            </span>
            {(ruleDraft.backup_nodes?.length ?? 0) > 0 && (
              <div className={styles.agyStandbySelectedList}>
                {(ruleDraft.backup_nodes ?? []).map((tag, idx) => (
                  <div key={tag} className={styles.agyStandbySelectedItem}>
                    <span>
                      #{idx + 1} <code>{tag}</code>
                    </span>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() =>
                        setRuleDraft((r) => ({
                          ...r,
                          backup_nodes: (r.backup_nodes ?? []).filter((x) => x !== tag),
                        }))
                      }
                    >
                      移除
                    </Button>
                  </div>
                ))}
              </div>
            )}
            <div className={styles.agyModalFilters}>
              <Input
                placeholder="搜索专属备用节点"
                value={ruleBackupSearch}
                onChange={(e) => setRuleBackupSearch(e.target.value)}
              />
              <Select
                value={ruleBackupCountry}
                onChange={setRuleBackupCountry}
                options={modalCountryOptions}
                ariaLabel="专属备用池国家"
              />
            </div>
            <div className={styles.agyNodePickerList} style={{ maxHeight: 150 }}>
              {ruleBackupCandidates.slice(0, 50).map((n) => {
                const selected = (ruleDraft.backup_nodes ?? []).includes(n.tag);
                return (
                  <button
                    key={n.tag}
                    type="button"
                    className={`${styles.agyNodeOption} ${
                      selected ? styles.agyNodeOptionSelected : ''
                    }`}
                    onClick={() =>
                      setRuleDraft((r) => ({
                        ...r,
                        backup_nodes: toggleChip(r.backup_nodes, n.tag),
                      }))
                    }
                  >
                    <div className={styles.agyNodeOptionMain}>
                      <strong>{n.display_name || n.tag}</strong>
                      <span className={styles.agySubMeta}>
                        {n.country} · {CATEGORY_LABEL_MAP[n.category || 'direct'] || n.category || 'direct'} ·{' '}
                        {n.type.toUpperCase()} · {n.server}
                      </span>
                    </div>
                    <span className={`${styles.healthPill} ${selected ? styles.healthy : styles.unknown}`}>
                      {selected ? '已加入' : '+ 添加'}
                    </span>
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      </Modal>

      {/* Strategy Auto-Assign Modal */}
      <Modal
        open={autoAssignModalOpen}
        onClose={() => setAutoAssignModalOpen(false)}
        title="按条件策略自动分配独立出口 IP"
        width={640}
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setAutoAssignModalOpen(false)}>
              {t('proxy_management.modal_cancel')}
            </Button>
            <Button variant="primary" disabled={autoAssigning} onClick={handleExecuteAutoAssign}>
              {autoAssigning ? <LoadingSpinner size={16} /> : '开始分配'}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div className={styles.agyFormSection}>
            <span className={styles.agyFieldLabel}>筛选国家</span>
            <div className={styles.agyChipGroup}>
              {COUNTRY_PRESETS.map((c) => {
                const active = (autoAssignDraft.preferred_countries ?? []).includes(c);
                return (
                  <button
                    key={c}
                    type="button"
                    className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                    onClick={() =>
                      setAutoAssignDraft((d) => ({
                        ...d,
                        preferred_countries: toggleChip(d.preferred_countries, c),
                      }))
                    }
                  >
                    {c}
                  </button>
                );
              })}
            </div>

            <span className={styles.agyFieldLabel}>筛选协议类型</span>
            <div className={styles.agyChipGroup}>
              {TYPE_PRESETS.map((tp) => {
                const active = (autoAssignDraft.allowed_node_types ?? []).includes(tp);
                return (
                  <button
                    key={tp}
                    type="button"
                    className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                    onClick={() =>
                      setAutoAssignDraft((d) => ({
                        ...d,
                        allowed_node_types: toggleChip(d.allowed_node_types, tp),
                      }))
                    }
                  >
                    {tp.toUpperCase()}
                  </button>
                );
              })}
            </div>

            <span className={styles.agyFieldLabel}>筛选节点类别</span>
            <div className={styles.agyChipGroup}>
              {CATEGORY_PRESETS.map((cat) => {
                const active = (autoAssignDraft.allowed_categories ?? []).includes(cat.value);
                return (
                  <button
                    key={cat.value}
                    type="button"
                    className={`${styles.agyChip} ${active ? styles.agyChipActive : ''}`}
                    onClick={() =>
                      setAutoAssignDraft((d) => ({
                        ...d,
                        allowed_categories: toggleChip(d.allowed_categories, cat.value),
                      }))
                    }
                  >
                    {cat.label}
                  </button>
                );
              })}
            </div>

            <Input
              label="排除域名（逗号分隔，例如 skyapp.me）"
              value={autoAssignExcludedInput}
              onChange={(e) => setAutoAssignExcludedInput(e.target.value)}
            />
          </div>

          <div className={styles.agyModalToggles}>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={Boolean(autoAssignDraft.use_standby_pool_first)}
                onChange={(e) =>
                  setAutoAssignDraft((d) => ({ ...d, use_standby_pool_first: e.target.checked }))
                }
              />
              <span>优先从全局备用池分配</span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={Boolean(autoAssignDraft.rebalance_collisions)}
                onChange={(e) =>
                  setAutoAssignDraft((d) => ({ ...d, rebalance_collisions: e.target.checked }))
                }
              />
              <span>自动重排 IP 碰撞账号（跳过已锁定账号）</span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={Boolean(autoAssignDraft.include_disabled)}
                onChange={(e) =>
                  setAutoAssignDraft((d) => ({ ...d, include_disabled: e.target.checked }))
                }
              />
              <span>包含已停用账号</span>
            </label>
          </div>
        </div>
      </Modal>

      {/* Fallback Evaluation / Execution Modal */}
      <Modal
        open={fallbackModalOpen}
        onClose={() => setFallbackModalOpen(false)}
        title={fallbackAccount ? `账号 ${fallbackAccount} Fallback 切换` : '全量 Fallback 评估与执行'}
        width={680}
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setFallbackModalOpen(false)}>
              关闭
            </Button>
            <Button
              variant="secondary"
              disabled={fallbackRunning}
              onClick={() => handleRunFallback(true)}
            >
              重新演练 (Dry-Run)
            </Button>
            <Button
              variant="primary"
              disabled={fallbackRunning}
              onClick={() => handleRunFallback(false)}
            >
              {fallbackRunning ? <LoadingSpinner size={16} /> : '确认执行 Fallback 切换'}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          {fallbackRunning ? (
            <div style={{ padding: 24, textAlign: 'center' }}>
              <LoadingSpinner size={24} />
            </div>
          ) : fallbackResult ? (
            <>
              <div className={styles.agySubMeta}>
                模式: {fallbackResult.dry_run ? '演练预检（未修改文件）' : '已执行生效'} ·
                计划/切换: {fallbackResult.switched.length} · 跳过: {fallbackResult.skipped?.length ?? 0}
              </div>
              {fallbackResult.skipped && fallbackResult.skipped.length > 0 && (
                <div className={styles.agyFormSection}>
                  <span className={styles.agyFieldLabel}>已跳过账号:</span>
                  <span className={styles.agySubMeta}>{fallbackResult.skipped.join(' | ')}</span>
                </div>
              )}
              <div className={styles.agyFallbackList}>
                {fallbackResult.switched.length === 0 ? (
                  <div style={{ padding: 16, textAlign: 'center', color: 'var(--text-tertiary)' }}>
                    当前无失败或碰撞的未锁定账号需要 Fallback
                  </div>
                ) : (
                  fallbackResult.switched.map((ev) => (
                    <div key={ev.id} className={styles.agyFallbackRow}>
                      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                        <strong>
                          {ev.account} ({SOURCE_LABEL_MAP[ev.source] || ev.source})
                        </strong>
                        <span className={`${styles.healthPill} ${ev.success ? styles.healthy : styles.failed}`}>
                          {ev.success ? (ev.dry_run ? '拟切换' : '已切换') : '失败'}
                        </span>
                      </div>
                      <span>
                        <code>{ev.from_node_tag || '—'}</code> -&gt; <code>{ev.to_node_tag || '—'}</code>
                        {ev.to_exit_ip ? ` (新IP: ${ev.to_exit_ip})` : ''}
                      </span>
                      {ev.error && <span className={styles.agyDangerMeta}>{ev.error}</span>}
                    </div>
                  ))
                )}
              </div>
            </>
          ) : null}
        </div>
      </Modal>

      {/* Unbind Confirmation Modal */}
      <Modal
        open={Boolean(unbindTarget)}
        onClose={() => setUnbindTarget(null)}
        title="确认解除代理绑定"
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setUnbindTarget(null)}>
              {t('proxy_management.modal_cancel')}
            </Button>
            <Button variant="danger" disabled={unbinding} onClick={handleConfirmUnbind}>
              {unbinding ? <LoadingSpinner size={16} /> : '解绑'}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <p>
            确定移除 {unbindTarget?.account ?? ''} 的独立本地代理监听端口与绑定记录吗？
          </p>
        </div>
      </Modal>
      {/* Direct Gateway Slot Pool Management Modal */}
      <Modal
        open={directSlotsModalOpen}
        onClose={() => setDirectSlotsModalOpen(false)}
        title="免代理直连网关 · 脱敏槽位管理"
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end', flexWrap: 'wrap' }}>
            <Button
              variant="secondary"
              disabled={directSlotBusy !== null}
              onClick={handleReloadDirectSlots}
            >
              {directSlotBusy === 'reload' ? '刷新中...' : '刷新槽位池'}
            </Button>
            <Button
              variant="primary"
              disabled={directSlotBusy !== null || !(directStatus?.pool?.cooling)}
              onClick={() => void handleResetDirectCooldown('all')}
            >
              {directSlotBusy === 'all' ? '重置中...' : '重置全部冷却'}
            </Button>
            <Button variant="ghost" onClick={() => setDirectSlotsModalOpen(false)}>
              关闭
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div className={styles.agyOverviewMetaRow}>
            <span className={styles.agyPolicyTag}>
              总槽位: {directStatus?.pool?.total ?? 0}
            </span>
            <span className={styles.agyPolicyTag}>
              就绪: {directStatus?.pool?.healthy ?? 0}
            </span>
            <span className={styles.agyPolicyTag}>
              冷却中: {directStatus?.pool?.cooling ?? 0}
            </span>
            <span className={styles.agyPolicyTag}>
              累计请求: {directStatus?.pool?.total_requests ?? 0}
            </span>
          </div>
          <div className={styles.tableWrapper}>
            <table className={styles.table}>
              <thead>
                <tr>
                  <th>槽位</th>
                  <th>套餐</th>
                  <th>状态</th>
                  <th>成功 / 失败</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {(directStatus?.pool?.slots ?? []).length === 0 ? (
                  <tr>
                    <td colSpan={5} style={{ textAlign: 'center', color: 'var(--text-secondary)' }}>
                      暂无可用槽位（请确认服务端 agy 凭据目录并点击刷新）
                    </td>
                  </tr>
                ) : (
                  (directStatus?.pool?.slots ?? []).map((slot) => (
                    <tr key={slot.slot}>
                      <td>
                        <code className={styles.agyEndpointChip}>{slot.slot}</code>
                      </td>
                      <td>{slot.plan || 'standard'}</td>
                      <td>
                        <span
                          className={`${styles.healthPill} ${
                            slot.status === 'ready' ? styles.healthy : styles.degraded
                          }`}
                        >
                          {slot.status === 'ready'
                            ? '就绪'
                            : slot.cooldown_remaining_seconds
                              ? `冷却 (${slot.cooldown_remaining_seconds}s)`
                              : '冷却中'}
                        </span>
                      </td>
                      <td>
                        {slot.ok_count} / {slot.err_count}
                      </td>
                      <td>
                        <div style={{ display: 'flex', gap: 6, flexWrap: 'wrap' }}>
                          <Button
                            size="xs"
                            variant="secondary"
                            disabled={launchBusy}
                            onClick={() => void handleAuthorizeAndLaunch(slot.slot)}
                          >
                            打开
                          </Button>
                          <Button
                            size="xs"
                            variant="ghost"
                            disabled={slot.status === 'ready' || directSlotBusy !== null}
                            onClick={() => void handleResetDirectCooldown(slot.slot)}
                          >
                            {directSlotBusy === slot.slot ? '处理中...' : '重置冷却'}
                          </Button>
                        </div>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>
      </Modal>
      {/* Web-Authorized Local Antigravity Launch Modal */}
      <Modal
        open={launchModalOpen}
        onClose={() => setLaunchModalOpen(false)}
        title="网页授权打开本地 Antigravity（免登录 · 免开代理）"
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end', flexWrap: 'wrap' }}>
            <Button
              variant="secondary"
              disabled={launcherDownloading}
              onClick={handleDownloadDirectLauncher}
            >
              <span className={styles.agyBtnInner}>
                {launcherDownloading ? <LoadingSpinner size={13} /> : <IconDownload size={13} />}
                <span>下载启动器插件</span>
              </span>
            </Button>
            <Button
              variant="primary"
              disabled={launchBusy || !directStatus?.gateway_reachable}
              onClick={() => void handleAuthorizeAndLaunch()}
            >
              <span className={styles.agyBtnInner}>
                {launchBusy ? <LoadingSpinner size={13} /> : <IconExternalLink size={13} />}
                <span>{launchBusy ? '授权中...' : '授权并打开 Antigravity'}</span>
              </span>
            </Button>
            <Button variant="ghost" onClick={() => setLaunchModalOpen(false)}>
              关闭
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
            <div>
              <div className={styles.agyOverviewMetaLabel} style={{ marginBottom: 6 }}>
                选择账号槽位
              </div>
              <Select
                value={launchSlot}
                onChange={(val) => setLaunchSlot(String(val))}
                options={[
                  { value: 'auto', label: '自动轮询账号池（推荐）' },
                  ...(directStatus?.pool?.slots ?? []).map((s) => ({
                    value: s.slot,
                    label: `${s.slot} (${s.plan || 'standard'} · ${s.status === 'ready' ? '就绪' : '冷却中'})`,
                  })),
                ]}
              />
            </div>
            <div>
              <div className={styles.agyOverviewMetaLabel} style={{ marginBottom: 6 }}>
                目标客户端
              </div>
              <Select
                value={launchClient}
                onChange={(val) => setLaunchClient(val as 'app' | 'ide' | 'cli')}
                options={[
                  { value: 'app', label: 'Antigravity App' },
                  { value: 'ide', label: 'Antigravity IDE' },
                  { value: 'cli', label: 'agy CLI 终端' },
                ]}
              />
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              background: 'var(--bg-secondary, rgba(148,163,184,0.08))',
              fontSize: 12,
              lineHeight: 1.6,
            }}
          >
            <div>
              工作方式：签发 <strong>5 分钟一次性授权票据</strong>（URL 不包含主 SK），通过{' '}
              <code>agy-direct://</code> 唤起本地启动器兑换会话并直连{' '}
              <code>
                {directStatus?.server_host}
                {directStatus?.server_port ? `:${directStatus.server_port}` : ''}
              </code>
              ，全程免开本地代理。
            </div>
            <div style={{ marginTop: 4, color: 'var(--text-secondary)' }}>
              首次使用或浏览器未弹出？请先点击左下角 <strong>「下载启动器插件」</strong> 并运行{' '}
              <code>install-agy-launcher.ps1</code>（免管理员权限，自动导入私有 CA、注册协议并兼容无限N代插件）。
            </div>
            <div style={{ marginTop: 8, display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              <Button
                size="xs"
                variant="secondary"
                disabled={directDownloading || !directStatus?.ca_cert_available}
                onClick={handleDownloadDirectCA}
              >
                下载 CA 证书
              </Button>
              <Button
                size="xs"
                variant="secondary"
                disabled={directScriptDownloading}
                onClick={handleDownloadDirectBootstrap}
              >
                下载完整安装脚本
              </Button>
              <Button
                size="xs"
                variant="secondary"
                onClick={() => {
                  setLaunchModalOpen(false);
                  setSetupGuideOpen(true);
                }}
              >
                打开新机部署向导
              </Button>
              {lastLaunchTicket && (
                <Button size="xs" variant="ghost" onClick={handleCopyLaunchUri}>
                  复制一次性启动链接
                </Button>
              )}
            </div>
          </div>

          {lastLaunchTicket && (
            <div
              style={{
                padding: '10px 12px',
                borderRadius: 8,
                border: '1px solid var(--border-color)',
                fontSize: 12,
              }}
            >
              <div>
                已生成一次性授权（{lastLaunchTicket.slot || '自动轮询池'} /{' '}
                {lastLaunchTicket.client}，有效期 {lastLaunchTicket.expires_in}s）：
              </div>
              <code
                style={{
                  display: 'block',
                  marginTop: 6,
                  wordBreak: 'break-all',
                  fontSize: 11,
                }}
              >
                {lastLaunchTicket.launch_uri}
              </code>
            </div>
          )}
        </div>
      </Modal>
      {/* Foolproof New PC Zero-Proxy Direct Setup Wizard Modal */}
      <Modal
        open={setupGuideOpen}
        onClose={() => setSetupGuideOpen(false)}
        title="新电脑快速部署向导（零代理直连服务器）"
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end', flexWrap: 'wrap' }}>
            <Button
              variant="secondary"
              disabled={directDownloading || !directStatus?.ca_cert_available}
              onClick={handleDownloadDirectCA}
            >
              下载 CA 证书
            </Button>
            <Button
              variant="secondary"
              disabled={directScriptDownloading}
              onClick={handleDownloadDirectBootstrap}
            >
              下载安装脚本
            </Button>
            <Button
              variant="primary"
              onClick={() => void handleCopyCommand(setupInitCommand, '一键初始化命令')}
            >
              <span className={styles.agyBtnInner}>
                <IconCopy size={13} />
                <span>复制一键初始化命令</span>
              </span>
            </Button>
            <Button variant="ghost" onClick={() => setSetupGuideOpen(false)}>
              关闭
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent} style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div
            style={{
              display: 'grid',
              gridTemplateColumns: '1fr 1fr',
              gap: 10,
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              background: 'var(--bg-secondary, rgba(148,163,184,0.08))',
            }}
          >
            <div>
              <div className={styles.agyOverviewMetaLabel} style={{ marginBottom: 4 }}>
                新电脑目录位置（自动拼入命令）
              </div>
              <Input
                value={setupGuideDir}
                onChange={(e) => setSetupGuideDir(e.target.value)}
                placeholder="C:\Software\Antigravity-jailbreak"
              />
            </div>
            <div>
              <div className={styles.agyOverviewMetaLabel} style={{ marginBottom: 4 }}>
                你的 SK 密钥（仅浏览器本地拼命令，不上传）
              </div>
              <Input
                value={setupGuideSk}
                onChange={(e) => setSetupGuideSk(e.target.value)}
                placeholder="留空则生成 <你的SK> 占位符"
              />
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              fontSize: 12,
              lineHeight: 1.65,
            }}
          >
            <div style={{ fontWeight: 600, marginBottom: 4 }}>第 1 步：前置环境</div>
            <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
              <span>安装 Node.js &gt;= 20 与 Antigravity App（或 IDE）：</span>
              <code className={styles.agyEndpointChip}>winget install OpenJS.NodeJS.LTS</code>
              <Button
                size="xs"
                variant="ghost"
                onClick={() =>
                  void handleCopyCommand('winget install OpenJS.NodeJS.LTS', 'Node.js 安装命令')
                }
              >
                复制
              </Button>
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              fontSize: 12,
              lineHeight: 1.65,
            }}
          >
            <div style={{ fontWeight: 600, marginBottom: 4 }}>第 2 步：携带目录与证书</div>
            <div>
              将整份 <code>Antigravity-jailbreak</code> 目录复制到新电脑（如{' '}
              <code>{normalizedKitDir}</code>），并把{' '}
              <code>agy-direct-newpc-pack.zip</code> 中的 <code>certs</code> 放到该目录的{' '}
              <code>direct\certs\</code>（提供 <code>ca.crt</code>、<code>loopback.crt</code>、
              <code>loopback.key</code>）。
            </div>
            <div style={{ marginTop: 6, display: 'flex', gap: 8, flexWrap: 'wrap' }}>
              <Button
                size="xs"
                variant="secondary"
                disabled={directDownloading || !directStatus?.ca_cert_available}
                onClick={handleDownloadDirectCA}
              >
                下载 CA 证书
              </Button>
              <Button
                size="xs"
                variant="secondary"
                disabled={launcherDownloading}
                onClick={handleDownloadDirectLauncher}
              >
                下载启动器插件
              </Button>
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              fontSize: 12,
              lineHeight: 1.65,
            }}
          >
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 6, gap: 8 }}>
              <span style={{ fontWeight: 600 }}>第 3 步：一条命令完成初始化（PowerShell 运行，写 hosts 会弹出 UAC）</span>
              <Button
                size="xs"
                variant="primary"
                onClick={() => void handleCopyCommand(setupInitCommand, '一键初始化命令')}
              >
                复制命令
              </Button>
            </div>
            <pre
              style={{
                margin: 0,
                padding: '8px 10px',
                borderRadius: 6,
                background: 'var(--bg-secondary, rgba(148,163,184,0.1))',
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-all',
                fontSize: 11,
              }}
            >
              {setupInitCommand}
            </pre>
            <div style={{ marginTop: 6, color: 'var(--text-secondary)', fontSize: 11 }}>
              可选参数：<code>-ServerHost &quot;{directStatus?.server_host || '111.229.196.126'}&quot;</code>、
              <code>-ServerPort {directStatus?.server_port || 443}</code>、
              <code>-SyncDomain &quot;{directStatus?.sync_domain || 'agy-sync.local'}&quot;</code>、
              <code>-SkipHosts</code>、<code>-SkipSync</code>、<code>-NoAutostart</code>。
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              fontSize: 12,
              lineHeight: 1.65,
            }}
          >
            <div style={{ fontWeight: 600, marginBottom: 2 }}>第 4 步：重启生效</div>
            <div>
              完全退出并重新打开 Antigravity App / IDE（或新开终端运行 <code>agy</code>），即可免代理直连服务器并拉取完整模型列表与池化配额。
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              fontSize: 12,
              lineHeight: 1.6,
            }}
          >
            <div style={{ fontWeight: 600, marginBottom: 6 }}>第 5 步：后续常用运维命令</div>
            <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
              {setupOpsCommands.map((item) => (
                <div
                  key={item.label}
                  style={{
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'space-between',
                    gap: 8,
                    padding: '4px 8px',
                    borderRadius: 6,
                    background: 'var(--bg-secondary, rgba(148,163,184,0.08))',
                  }}
                >
                  <div style={{ minWidth: 0, flex: 1 }}>
                    <strong style={{ marginRight: 6 }}>{item.label}:</strong>
                    <code style={{ fontSize: 11, wordBreak: 'break-all' }}>{item.cmd}</code>
                  </div>
                  <Button
                    size="xs"
                    variant="ghost"
                    onClick={() => void handleCopyCommand(item.cmd, `${item.label}命令`)}
                  >
                    复制
                  </Button>
                </div>
              ))}
            </div>
          </div>

          <div
            style={{
              padding: '10px 12px',
              borderRadius: 8,
              border: '1px solid var(--border-color)',
              fontSize: 11,
              lineHeight: 1.6,
              color: 'var(--text-secondary)',
            }}
          >
            <div style={{ fontWeight: 600, color: 'var(--text-primary)', marginBottom: 4 }}>加固边界说明</div>
            <div>
              • <code>bootstrap-new-pc.ps1</code> 仅在传入的 <code>KitRoot</code>（或其父目录）存在{' '}
              <code>bin\agarmor.mjs</code> 与 <code>start-proxy.ps1</code> 时自动注册开机自启并启动 443/47800 守护；因此新机部署需携带完整{' '}
              <code>Antigravity-jailbreak</code> 目录而不仅解压 <code>agy-direct-newpc-pack.zip</code>。
            </div>
            <div>
              • <code>direct/</code> 是 <code>~/.agy-server-sync/</code> 的收拢副本，后续若升级了{' '}
              <code>sync-app-auth.ps1</code> 等文件，请同步更新两处或以 <code>direct/</code> 为基准再执行{' '}
              <code>bootstrap-new-pc.ps1 -SkipHosts</code>。
            </div>
          </div>
        </div>
      </Modal>
    </Card>
  );
}
