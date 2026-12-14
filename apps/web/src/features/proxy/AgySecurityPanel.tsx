import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { Select } from '@/components/ui/Select';
import { ToggleSwitch } from '@/components/ui/ToggleSwitch';
import { LoadingSpinner } from '@/components/ui/LoadingSpinner';
import { IconRefreshCw, IconShieldCheck } from '@/components/ui/icons';
import { useNotificationStore } from '@/stores';
import { agySecurityApi } from '@/services/api/agySecurity';
import type {
  AgyAccountSecurityInfo,
  AgyProbeAccountResult,
  AgySecurityOverviewResponse,
  AgySecuritySettings,
} from '@/types/agySecurity';
import styles from './AgySecurityPanel.module.scss';

const CUSTOM_PROXY_VALUE = '__CUSTOM__';

export function AgySecurityPanel() {
  const { t } = useTranslation();
  const showNotification = useNotificationStore((state) => state.showNotification);

  const [loading, setLoading] = useState(true);
  const [unsupported, setUnsupported] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [overview, setOverview] = useState<AgySecurityOverviewResponse | null>(null);
  const [settingsDraft, setSettingsDraft] = useState<AgySecuritySettings | null>(null);
  const [savingSettings, setSavingSettings] = useState(false);
  const [autoAssigning, setAutoAssigning] = useState(false);
  const [probingTarget, setProbingTarget] = useState<string | null>(null);
  const [savingAccount, setSavingAccount] = useState<string | null>(null);
  const [togglingAccount, setTogglingAccount] = useState<string | null>(null);
  const [probeResults, setProbeResults] = useState<Record<string, AgyProbeAccountResult>>({});
  const [proxyDrafts, setProxyDrafts] = useState<Record<string, string>>({});

  const loadOverview = useCallback(async () => {
    try {
      const data = await agySecurityApi.getOverview();
      setUnsupported(false);
      setOverview(data);
      setSettingsDraft(data.settings);
      setProxyDrafts((prev) => {
        const next: Record<string, string> = {};
        data.accounts.forEach((acc) => {
          next[acc.account_key] = prev[acc.account_key] ?? acc.proxy_url ?? '';
        });
        return next;
      });
    } catch (err: unknown) {
      const status =
        err && typeof err === 'object' && 'status' in err ? (err as { status?: number }).status : undefined;
      if (status === 404) {
        setUnsupported(true);
        setOverview(null);
      } else {
        const msg = err instanceof Error ? err.message : String(err);
        showNotification(msg, 'error');
      }
    } finally {
      setLoading(false);
      setRefreshing(false);
    }
  }, [showNotification]);

  useEffect(() => {
    void loadOverview();
  }, [loadOverview]);

  const slotOptions = useMemo(() => {
    const slots = overview?.proxy_slots ?? [];
    return [
      { value: '', label: t('agy_security.unbound_option', { defaultValue: '未绑定 (使用默认)' }) },
      ...slots.map((s) => ({
        value: s.proxy_url,
        label: `:${s.port || '?'} · ${s.node_tag || 'slot'} · ${s.exit_ip || '-'} · ${
          s.reachable ? t('agy_security.slot_online', { defaultValue: '在线' }) : t('agy_security.slot_offline', { defaultValue: '离线' })
        }`,
      })),
      { value: CUSTOM_PROXY_VALUE, label: t('agy_security.custom_proxy_option', { defaultValue: '自定义代理地址...' }) },
    ];
  }, [overview?.proxy_slots, t]);

  const slotUrlSet = useMemo(() => {
    return new Set((overview?.proxy_slots ?? []).map((s) => s.proxy_url));
  }, [overview?.proxy_slots]);

  const handleRefresh = useCallback(() => {
    setRefreshing(true);
    void loadOverview();
  }, [loadOverview]);

  const handleAutoAssign = useCallback(async () => {
    setAutoAssigning(true);
    try {
      const res = await agySecurityApi.autoAssign();
      await loadOverview();
      const count = res.assigned?.length ?? 0;
      const skipped = res.unassigned?.length ?? 0;
      showNotification(
        skipped > 0
          ? t('agy_security.auto_assign_partial', {
              count,
              skipped,
              defaultValue: `已分配 ${count} 个独立出口，${skipped} 个账号因空闲端口不足未分配`,
            })
          : t('agy_security.auto_assign_success', {
              count,
              defaultValue: `已自动分配 ${count} 个独立出口代理`,
            }),
        skipped > 0 ? 'warning' : 'success'
      );
    } catch (err: unknown) {
      showNotification(err instanceof Error ? err.message : String(err), 'error');
    } finally {
      setAutoAssigning(false);
    }
  }, [loadOverview, showNotification, t]);

  const handleProbe = useCallback(
    async (account?: AgyAccountSecurityInfo) => {
      const key = account ? account.account_key : '__ALL__';
      setProbingTarget(key);
      try {
        const res = await agySecurityApi.probe(
          account ? { name: account.name, auto_disable_tos: settingsDraft?.auto_disable_tos } : { auto_disable_tos: settingsDraft?.auto_disable_tos }
        );
        setProbeResults((prev) => {
          const next = { ...prev };
          (res.results ?? []).forEach((item) => {
            next[item.account_key] = item;
          });
          return next;
        });
        await loadOverview();
        showNotification(
          account
            ? `${account.account_key}: ${res.results?.[0]?.status ?? 'done'} (${res.results?.[0]?.latency_ms ?? 0} ms)`
            : t('agy_security.probe_all_done', {
                alive: res.alive_count,
                total: res.total,
                tos: res.tos_count,
                defaultValue: `推理验活完成：通过 ${res.alive_count}/${res.total}，ToS 封禁 ${res.tos_count}`,
              }),
          res.tos_count > 0 ? 'warning' : 'success'
        );
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setProbingTarget(null);
      }
    },
    [loadOverview, settingsDraft?.auto_disable_tos, showNotification, t]
  );

  const handleSaveBinding = useCallback(
    async (account: AgyAccountSecurityInfo) => {
      const proxyUrl = (proxyDrafts[account.account_key] ?? '').trim();
      setSavingAccount(account.account_key);
      try {
        await agySecurityApi.updateBinding({
          name: account.name,
          proxy_url: proxyUrl,
        });
        await loadOverview();
        showNotification(
          t('agy_security.binding_saved', {
            account: account.account_key,
            defaultValue: `${account.account_key} 代理绑定已保存并同步`,
          }),
          'success'
        );
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setSavingAccount(null);
      }
    },
    [loadOverview, proxyDrafts, showNotification, t]
  );

  const handleToggleAccount = useCallback(
    async (account: AgyAccountSecurityInfo, enable: boolean) => {
      setTogglingAccount(account.account_key);
      try {
        await agySecurityApi.setAccountDisabled(account, !enable);
        await loadOverview();
        showNotification(
          enable
            ? `${account.account_key} 已启用`
            : `${account.account_key} 已禁用`,
          'success'
        );
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setTogglingAccount(null);
      }
    },
    [loadOverview, showNotification]
  );

  const handleSaveSettings = useCallback(
    async (syncHomes: boolean) => {
      if (!settingsDraft) return;
      setSavingSettings(true);
      try {
        const res = await agySecurityApi.updateSettings({
          routing_strategy: settingsDraft.routing_strategy,
          max_retry_credentials: settingsDraft.max_retry_credentials,
          mode: settingsDraft.mode,
          acp_max_workers: settingsDraft.acp_max_workers,
          limits_refresh_interval: settingsDraft.limits_refresh_interval,
          auto_disable_tos: settingsDraft.auto_disable_tos,
          enforce_limits: settingsDraft.enforce_limits,
          model_api_max_retries: settingsDraft.model_api_max_retries,
          sandbox: settingsDraft.sandbox,
          dangerously_skip_permissions: settingsDraft.dangerously_skip_permissions,
          sync_home_sandbox: syncHomes,
        });
        setSettingsDraft(res.settings);
        await loadOverview();
        showNotification(
          syncHomes
            ? t('agy_security.settings_saved_synced', {
                count: res.synced_homes,
                defaultValue: `安全策略已保存，并同步 ${res.synced_homes} 个账号沙箱配置`,
              })
            : t('agy_security.settings_saved', { defaultValue: '安全策略已保存并热重载' }),
          'success'
        );
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setSavingSettings(false);
      }
    },
    [loadOverview, settingsDraft, showNotification, t]
  );

  if (loading) {
    return (
      <Card>
        <div className={styles.loadingBox}>
          <LoadingSpinner size={20} />
          <span>{t('agy_security.loading', { defaultValue: '正在加载 AGY 安全控制面...' })}</span>
        </div>
      </Card>
    );
  }

  if (unsupported) {
    return (
      <Card>
        <div className={styles.noticeBox}>
          {t('agy_security.unsupported_notice', {
            defaultValue: '当前 CLIProxyAPI 后端尚未启用 /v0/management/agy-security 接口，升级 CLIProxyAPI 后即可在此管理。',
          })}
        </div>
      </Card>
    );
  }

  if (!overview) {
    return null;
  }

  const { summary, accounts } = overview;

  return (
    <Card>
      <div className={styles.header}>
        <div className={styles.titleBlock}>
          <h3 className={styles.title}>
            {t('agy_security.title', { defaultValue: 'Antigravity (agy) 安全隔离与独立出口管理' })}
          </h3>
          <p className={styles.subtitle}>
            {t('agy_security.subtitle', {
              defaultValue: '单号独享本地出口端口与公网 IP、ToS 实时推理验活与沙箱策略热控制（同步写入 auth 文件与代理映射）。',
            })}
          </p>
        </div>
        <div className={styles.actions}>
          <Button
            size="sm"
            variant="primary"
            disabled={autoAssigning || summary.total_slot_count === 0}
            onClick={handleAutoAssign}
          >
            {autoAssigning ? <LoadingSpinner size={14} /> : null}
            <span>{t('agy_security.btn_auto_assign', { defaultValue: '一键分配独立出口' })}</span>
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={probingTarget !== null || summary.active_accounts === 0}
            onClick={() => handleProbe()}
          >
            {probingTarget === '__ALL__' ? <LoadingSpinner size={14} /> : <IconShieldCheck size={14} />}
            <span>{t('agy_security.btn_probe_all', { defaultValue: '全量推理验活' })}</span>
          </Button>
          <Button size="sm" variant="ghost" disabled={refreshing} onClick={handleRefresh} aria-label="Refresh agy security">
            <IconRefreshCw size={15} className={refreshing ? 'animate-spin' : ''} />
          </Button>
        </div>
      </div>

      {/* KPI Summary Pills */}
      <div className={styles.kpiRow}>
        <div className={styles.kpiItem}>
          <span className={styles.kpiLabel}>{t('agy_security.kpi_active', { defaultValue: '活跃账号' })}</span>
          <span className={styles.kpiValue}>
            {summary.active_accounts} / {summary.total_accounts}
          </span>
        </div>
        <div className={styles.kpiItem}>
          <span className={styles.kpiLabel}>{t('agy_security.kpi_unique_proxies', { defaultValue: '独立活跃出口' })}</span>
          <span className={styles.kpiValue}>{summary.unique_active_proxies}</span>
        </div>
        <div className={`${styles.kpiItem} ${summary.conflict_count > 0 ? styles.kpiDanger : styles.kpiSuccess}`}>
          <span className={styles.kpiLabel}>{t('agy_security.kpi_conflicts', { defaultValue: 'IP 冲突告警' })}</span>
          <span className={styles.kpiValue}>{summary.conflict_count}</span>
        </div>
        <div className={styles.kpiItem}>
          <span className={styles.kpiLabel}>{t('agy_security.kpi_mux_slots', { defaultValue: '可用 Mux 端口' })}</span>
          <span className={styles.kpiValue}>
            {summary.healthy_slot_count} / {summary.total_slot_count}
          </span>
        </div>
        <div className={styles.kpiItem}>
          <span className={styles.kpiLabel}>{t('agy_security.kpi_sandbox', { defaultValue: '沙箱已加固' })}</span>
          <span className={styles.kpiValue}>
            {summary.sandbox_hardened_count} / {summary.total_accounts}
          </span>
        </div>
      </div>

      {/* Security Policy Controls */}
      {settingsDraft && (
        <div className={styles.policySection}>
          <div className={styles.policyHeader}>
            <span className={styles.sectionLabel}>
              {t('agy_security.policy_section_title', { defaultValue: '插件与调度安全策略' })}
            </span>
            <div className={styles.actions}>
              <Button size="sm" variant="secondary" disabled={savingSettings} onClick={() => handleSaveSettings(false)}>
                {savingSettings ? <LoadingSpinner size={14} /> : t('agy_security.btn_save_settings', { defaultValue: '保存安全策略' })}
              </Button>
              <Button size="sm" variant="primary" disabled={savingSettings} onClick={() => handleSaveSettings(true)}>
                {savingSettings ? <LoadingSpinner size={14} /> : t('agy_security.btn_save_sync_homes', { defaultValue: '保存并同步所有账号沙箱' })}
              </Button>
            </div>
          </div>

          <div className={styles.policyGrid}>
            <div className={styles.fieldCol}>
              <label className={styles.fieldLabel}>{t('agy_security.field_routing_strategy', { defaultValue: '路由策略' })}</label>
              <Select
                value={settingsDraft.routing_strategy}
                onChange={(val) => setSettingsDraft({ ...settingsDraft, routing_strategy: val })}
                options={[
                  { value: 'round-robin', label: 'round-robin (均匀轮询)' },
                  { value: 'weighted-round-robin', label: 'weighted-round-robin' },
                  { value: 'fill-first', label: 'fill-first' },
                ]}
              />
            </div>

            <div className={styles.fieldCol}>
              <Input
                type="number"
                label={t('agy_security.field_max_retry_credentials', { defaultValue: '凭证切换重试次数' })}
                value={settingsDraft.max_retry_credentials}
                onChange={(e) =>
                  setSettingsDraft({
                    ...settingsDraft,
                    max_retry_credentials: parseInt(e.target.value, 10) || 0,
                  })
                }
              />
            </div>

            <div className={styles.fieldCol}>
              <Input
                type="number"
                label={t('agy_security.field_acp_workers', { defaultValue: 'ACP 最大并发 Worker' })}
                value={settingsDraft.acp_max_workers}
                onChange={(e) =>
                  setSettingsDraft({
                    ...settingsDraft,
                    acp_max_workers: parseInt(e.target.value, 10) || 1,
                  })
                }
              />
            </div>

            <div className={styles.fieldCol}>
              <Input
                label={t('agy_security.field_heartbeat', { defaultValue: '额度心跳间隔' })}
                value={settingsDraft.limits_refresh_interval}
                onChange={(e) => setSettingsDraft({ ...settingsDraft, limits_refresh_interval: e.target.value })}
              />
            </div>

            <div className={styles.fieldCol}>
              <Input
                type="number"
                label={t('agy_security.field_model_api_retries', { defaultValue: '单号模型请求重试次数' })}
                value={settingsDraft.model_api_max_retries}
                onChange={(e) =>
                  setSettingsDraft({
                    ...settingsDraft,
                    model_api_max_retries: parseInt(e.target.value, 10) || 0,
                  })
                }
              />
            </div>
          </div>

          <div className={styles.togglesRow}>
            <ToggleSwitch
              checked={settingsDraft.auto_disable_tos}
              onChange={(val) => setSettingsDraft({ ...settingsDraft, auto_disable_tos: val })}
              label={t('agy_security.toggle_auto_disable_tos', { defaultValue: 'ToS 违规自动停用' })}
            />
            <ToggleSwitch
              checked={settingsDraft.enforce_limits}
              onChange={(val) => setSettingsDraft({ ...settingsDraft, enforce_limits: val })}
              label={t('agy_security.toggle_enforce_limits', { defaultValue: '强制额度保护' })}
            />
            <ToggleSwitch
              checked={settingsDraft.sandbox}
              onChange={(val) => setSettingsDraft({ ...settingsDraft, sandbox: val })}
              label={t('agy_security.toggle_sandbox', { defaultValue: '启用 CLI 沙箱' })}
            />
            <ToggleSwitch
              checked={settingsDraft.dangerously_skip_permissions}
              onChange={(val) => setSettingsDraft({ ...settingsDraft, dangerously_skip_permissions: val })}
              label={t('agy_security.toggle_skip_perms', { defaultValue: '跳过权限检查 (建议关闭)' })}
            />
          </div>
        </div>
      )}

      {/* Per-account table */}
      <div className={styles.tableWrapper}>
        <table className={styles.table}>
          <thead>
            <tr>
              <th>{t('agy_security.col_account', { defaultValue: '账号与状态' })}</th>
              <th>{t('agy_security.col_proxy_binding', { defaultValue: '独立出口代理绑定' })}</th>
              <th>{t('agy_security.col_exit_node', { defaultValue: '公网出口 / 端口健康' })}</th>
              <th>{t('agy_security.col_probe_result', { defaultValue: '真实推理验活' })}</th>
              <th>{t('agy_security.col_actions', { defaultValue: '操作' })}</th>
            </tr>
          </thead>
          <tbody>
            {accounts.map((acc) => {
              const draftUrl = proxyDrafts[acc.account_key] ?? '';
              const isCustom = draftUrl !== '' && !slotUrlSet.has(draftUrl);
              const selectValue = isCustom ? CUSTOM_PROXY_VALUE : draftUrl;
              const dirty = draftUrl.trim() !== (acc.proxy_url || '').trim();
              const probe = probeResults[acc.account_key];

              return (
                <tr key={acc.name} className={acc.disabled ? styles.rowDisabled : acc.proxy_conflict ? styles.rowConflict : ''}>
                  <td>
                    <div className={styles.accountCell}>
                      <div className={styles.accountTitle}>
                        <span className={styles.accountKey}>{acc.account_key}</span>
                        <span className={`${styles.badge} ${acc.disabled ? styles.badgeMuted : styles.badgeSuccess}`}>
                          {acc.disabled ? t('agy_security.status_disabled', { defaultValue: '已禁用' }) : t('agy_security.status_active', { defaultValue: '活跃' })}
                        </span>
                        {acc.proxy_conflict && (
                          <span className={`${styles.badge} ${styles.badgeDanger}`}>
                            {t('agy_security.badge_conflict', { defaultValue: 'IP 冲突' })}
                          </span>
                        )}
                        {acc.sandbox_enabled && (
                          <span className={`${styles.badge} ${styles.badgeInfo}`}>
                            {t('agy_security.badge_sandbox', { defaultValue: '沙箱' })}
                          </span>
                        )}
                      </div>
                      <div className={styles.accountMeta}>{acc.email || acc.label || acc.name}</div>
                      {acc.disabled && acc.status_message && (
                        <div className={styles.statusHint}>{acc.status_message}</div>
                      )}
                    </div>
                  </td>

                  <td>
                    <div className={styles.bindingCell}>
                      <Select
                        value={selectValue}
                        onChange={(val) => {
                          if (val === CUSTOM_PROXY_VALUE) {
                            setProxyDrafts((prev) => ({
                              ...prev,
                              [acc.account_key]: isCustom ? prev[acc.account_key] : 'http://127.0.0.1:',
                            }));
                          } else {
                            setProxyDrafts((prev) => ({ ...prev, [acc.account_key]: val }));
                          }
                        }}
                        options={slotOptions}
                      />
                      {isCustom && (
                        <Input
                          value={draftUrl}
                          placeholder="http://127.0.0.1:2401"
                          onChange={(e) =>
                            setProxyDrafts((prev) => ({ ...prev, [acc.account_key]: e.target.value }))
                          }
                        />
                      )}
                      {dirty && (
                        <Button
                          size="sm"
                          variant="primary"
                          disabled={savingAccount === acc.account_key}
                          onClick={() => handleSaveBinding(acc)}
                        >
                          {savingAccount === acc.account_key ? <LoadingSpinner size={12} /> : t('common.save', { defaultValue: '保存' })}
                        </Button>
                      )}
                    </div>
                  </td>

                  <td>
                    <div className={styles.exitCell}>
                      <div className={styles.exitIp}>{acc.exit_ip || '—'}</div>
                      <div className={styles.exitMeta}>
                        <span>{acc.node_tag || '—'}</span>
                        <span className={`${styles.dot} ${acc.proxy_reachable ? styles.dotOk : styles.dotBad}`} />
                        <span>
                          {acc.proxy_url
                            ? acc.proxy_reachable
                              ? t('agy_security.port_ok', { defaultValue: '端口连通' })
                              : t('agy_security.port_down', { defaultValue: '端口不可达' })
                            : t('agy_security.port_unbound', { defaultValue: '未绑定' })}
                        </span>
                      </div>
                    </div>
                  </td>

                  <td>
                    {probe ? (
                      <div className={styles.probeCell}>
                        <span
                          className={`${styles.badge} ${
                            probe.healthy
                              ? styles.badgeSuccess
                              : probe.status === 'tos_violation'
                              ? styles.badgeDanger
                              : styles.badgeWarning
                          }`}
                        >
                          {probe.status} ({probe.latency_ms}ms)
                        </span>
                        <div className={styles.probeMeta}>
                          {probe.model} · {probe.message}
                        </div>
                      </div>
                    ) : (
                      <span className={styles.mutedText}>{t('agy_security.not_probed', { defaultValue: '未执行验活' })}</span>
                    )}
                  </td>

                  <td>
                    <div className={styles.rowActions}>
                      <Button
                        size="sm"
                        variant="secondary"
                        disabled={probingTarget !== null}
                        onClick={() => handleProbe(acc)}
                      >
                        {probingTarget === acc.account_key ? (
                          <LoadingSpinner size={13} />
                        ) : (
                          t('agy_security.btn_probe', { defaultValue: '推理验活' })
                        )}
                      </Button>
                      <ToggleSwitch
                        checked={!acc.disabled}
                        disabled={togglingAccount === acc.account_key}
                        onChange={(checked) => handleToggleAccount(acc, checked)}
                        ariaLabel={`Toggle ${acc.account_key}`}
                      />
                    </div>
                  </td>
                </tr>
              );
            })}
            {accounts.length === 0 && (
              <tr>
                <td colSpan={5} className={styles.emptyCell}>
                  {t('agy_security.no_accounts', { defaultValue: '当前未发现 agy 类型凭证' })}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
    </Card>
  );
}
