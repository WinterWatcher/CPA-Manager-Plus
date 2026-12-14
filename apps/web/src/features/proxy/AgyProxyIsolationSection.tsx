import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Card } from '@/components/ui/Card';
import { Button } from '@/components/ui/Button';
import { Input } from '@/components/ui/Input';
import { Select } from '@/components/ui/Select';
import { Modal } from '@/components/ui/Modal';
import { LoadingSpinner } from '@/components/ui/LoadingSpinner';
import { IconRefreshCw, IconShieldCheck } from '@/components/ui/icons';
import { useNotificationStore } from '@/stores';
import { proxyControlApi } from '@/services/api/proxyControl';
import type {
  AgyAccountBinding,
  AgyBindingsOverview,
  AgyCandidateNode,
} from '@/types/proxyControl';
import styles from './ProxyManagementPage.module.scss';

export function AgyProxyIsolationSection() {
  const { t } = useTranslation();
  const showNotification = useNotificationStore((state) => state.showNotification);

  const [overview, setOverview] = useState<AgyBindingsOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [probingAccount, setProbingAccount] = useState<string | null>(null);
  const [autoAssigning, setAutoAssigning] = useState(false);

  // Bind / Switch modal state
  const [bindTarget, setBindTarget] = useState<AgyAccountBinding | null>(null);
  const [candidateNodes, setCandidateNodes] = useState<AgyCandidateNode[]>([]);
  const [nodesLoading, setNodesLoading] = useState(false);
  const [includeIncompatible, setIncludeIncompatible] = useState(false);
  const [dedupeByServer, setDedupeByServer] = useState(true);
  const [nodeSearch, setNodeSearch] = useState('');
  const [nodeCountryFilter, setNodeCountryFilter] = useState('ALL');
  const [selectedNodeTag, setSelectedNodeTag] = useState('');
  const [customPort, setCustomPort] = useState('');
  const [probeAfterBind, setProbeAfterBind] = useState(true);
  const [bindingSaving, setBindingSaving] = useState(false);

  // Unbind confirmation modal state
  const [unbindTarget, setUnbindTarget] = useState<AgyAccountBinding | null>(null);
  const [unbinding, setUnbinding] = useState(false);

  const loadOverview = useCallback(async () => {
    try {
      const data = await proxyControlApi.getAgyBindings();
      setOverview(data);
    } catch {
      setOverview(null);
    } finally {
      setLoading(false);
    }
  }, []);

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

  const handleOpenBindModal = useCallback(
    (binding: AgyAccountBinding) => {
      setBindTarget(binding);
      setSelectedNodeTag(binding.node_tag || '');
      setCustomPort(binding.port ? String(binding.port) : '');
      setNodeSearch('');
      setNodeCountryFilter('ALL');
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

  const handleAutoAssign = useCallback(
    async (rebalanceCollisions: boolean) => {
      setAutoAssigning(true);
      try {
        const res = await proxyControlApi.autoAssignAgyBindings({
          rebalance_collisions: rebalanceCollisions,
          include_disabled: false,
        });
        setOverview(res.overview);
        if (res.errors && res.errors.length > 0) {
          showNotification(res.errors[0], 'warning');
        } else {
          showNotification(
            t('proxy_management.agy_auto_assign_success', {
              defaultValue: `已分配 ${res.assigned.length} 个独立出口 IP`,
            }),
            'success'
          );
        }
      } catch (err: unknown) {
        showNotification(err instanceof Error ? err.message : String(err), 'error');
      } finally {
        setAutoAssigning(false);
      }
    },
    [showNotification, t]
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
      { value: 'ALL', label: t('proxy_management.filter_all_countries') },
      ...Array.from(set)
        .sort()
        .map((c) => ({ value: c, label: c })),
    ];
  }, [candidateNodes, t]);

  const filteredCandidates = useMemo(() => {
    const q = nodeSearch.trim().toLowerCase();
    return candidateNodes.filter((n) => {
      if (nodeCountryFilter !== 'ALL' && n.country.toUpperCase() !== nodeCountryFilter) {
        return false;
      }
      if (!q) return true;
      return (
        n.display_name.toLowerCase().includes(q) ||
        n.tag.toLowerCase().includes(q) ||
        n.server.toLowerCase().includes(q) ||
        n.country.toLowerCase().includes(q)
      );
    });
  }, [candidateNodes, nodeCountryFilter, nodeSearch]);

  if (loading) {
    return null;
  }

  if (!overview || (!overview.enabled && overview.bindings.length === 0)) {
    return null;
  }

  const { summary, hardening, bindings } = overview;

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
                '为每个 Antigravity (agy) 账号分配独立 sing-box 本地出口端口与真实公网 IP，防止同 IP 关联封号。',
            })}
          </p>
        </div>
        <div className={styles.headerActions}>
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
            variant="primary"
            disabled={autoAssigning || !overview.subscription_available}
            onClick={() => handleAutoAssign(false)}
          >
            {autoAssigning ? <LoadingSpinner size={14} /> : <IconRefreshCw size={14} />}
            <span>
              {t('proxy_management.agy_btn_auto_assign', { defaultValue: '自动分配独立 IP' })}
            </span>
          </Button>
          {summary.collision_count > 0 && (
            <Button
              size="sm"
              variant="danger"
              disabled={autoAssigning || !overview.subscription_available}
              onClick={() => handleAutoAssign(true)}
            >
              <span>
                {t('proxy_management.agy_btn_rebalance', { defaultValue: '重排碰撞 IP' })}
              </span>
            </Button>
          )}
        </div>
      </div>

      {/* KPI Summary Strip */}
      <div className={styles.agySummaryRow}>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>
            {t('proxy_management.agy_kpi_bound', { defaultValue: '已隔离 / 总账号' })}
          </span>
          <span className={styles.agyKpiValue}>
            {summary.bound_accounts} / {summary.total_accounts}
          </span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>
            {t('proxy_management.agy_kpi_unique_ips', { defaultValue: '独立出口 IP 数' })}
          </span>
          <span className={styles.agyKpiValue}>{summary.unique_exit_ips}</span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>
            {t('proxy_management.agy_kpi_healthy', { defaultValue: 'Google 连通正常' })}
          </span>
          <span className={styles.agyKpiValue}>{summary.healthy_count}</span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>
            {t('proxy_management.agy_kpi_collisions', { defaultValue: 'IP 碰撞账号' })}
          </span>
          <span
            className={`${styles.agyKpiValue} ${
              summary.collision_count > 0 ? styles.agyDangerText : styles.agySuccessText
            }`}
          >
            {summary.collision_count}
          </span>
        </div>
        <div className={styles.agyKpiBox}>
          <span className={styles.agyKpiLabel}>
            {t('proxy_management.agy_kpi_unbound_active', { defaultValue: '未隔离启用账号' })}
          </span>
          <span
            className={`${styles.agyKpiValue} ${
              summary.unbound_active_accounts > 0 ? styles.agyDangerText : styles.agySuccessText
            }`}
          >
            {summary.unbound_active_accounts}
          </span>
        </div>
      </div>

      {/* CPA Hardening Posture Checks */}
      {hardening.available && hardening.checks.length > 0 && (
        <div className={styles.agyChecksBar}>
          <span className={styles.agyChecksTitle}>
            {t('proxy_management.agy_hardening_title', { defaultValue: 'CPA 安全策略基线:' })}
          </span>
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
              <th>{t('proxy_management.agy_col_account', { defaultValue: '账号 / 邮箱' })}</th>
              <th>{t('proxy_management.agy_col_cred_status', { defaultValue: '凭证状态' })}</th>
              <th>{t('proxy_management.agy_col_local_proxy', { defaultValue: '本地端口' })}</th>
              <th>{t('proxy_management.agy_col_node', { defaultValue: '绑定节点' })}</th>
              <th>{t('proxy_management.agy_col_exit_ip', { defaultValue: '实测出口 IP' })}</th>
              <th>{t('proxy_management.agy_col_google', { defaultValue: 'Google 连通' })}</th>
              <th>{t('proxy_management.col_actions')}</th>
            </tr>
          </thead>
          <tbody>
            {bindings.map((b) => (
              <tr key={b.account}>
                <td>
                  <div className={styles.agyAccountCell}>
                    <span className={styles.propValue}>{b.account}</span>
                    {b.email && <span className={styles.agySubMeta}>{b.email}</span>}
                  </div>
                </td>
                <td>
                  <span
                    className={`${styles.healthPill} ${
                      b.disabled ? styles.unknown : styles.healthy
                    }`}
                  >
                    {b.disabled
                      ? t('proxy_management.agy_cred_disabled', { defaultValue: '已停用' })
                      : t('proxy_management.agy_cred_active', { defaultValue: '启用中' })}
                  </span>
                </td>
                <td>
                  {b.bound ? (
                    <div className={styles.agyAccountCell}>
                      <code>{b.proxy_url || `http://127.0.0.1:${b.port}`}</code>
                      <span
                        className={
                          b.port_listening ? styles.agySuccessMeta : styles.agyDangerMeta
                        }
                      >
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
                        {[b.node_country, b.node_type, b.node_server].filter(Boolean).join(' · ')}
                      </span>
                    </div>
                  ) : (
                    <span className={styles.agySubMeta}>
                      {t('proxy_management.agy_unbound', { defaultValue: '未绑定' })}
                    </span>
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
                          {t('proxy_management.agy_collision_with', { defaultValue: '冲突:' })}{' '}
                          {b.collision_with.join(', ')}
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
                    {b.last_error && <span className={styles.agyDangerMeta}>{b.last_error}</span>}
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
                      {probingAccount === b.account ? (
                        <LoadingSpinner size={14} />
                      ) : (
                        t('proxy_management.agy_btn_probe', { defaultValue: '检测' })
                      )}
                    </Button>
                    <Button
                      size="sm"
                      variant="secondary"
                      disabled={!overview.subscription_available}
                      onClick={() => handleOpenBindModal(b)}
                    >
                      {b.bound
                        ? t('proxy_management.agy_btn_switch', { defaultValue: '切换节点' })
                        : t('proxy_management.agy_btn_bind', { defaultValue: '绑定节点' })}
                    </Button>
                    {b.bound && (
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setUnbindTarget(b)}
                      >
                        {t('proxy_management.agy_btn_unbind', { defaultValue: '解绑' })}
                      </Button>
                    )}
                  </div>
                </td>
              </tr>
            ))}
            {bindings.length === 0 && (
              <tr>
                <td colSpan={7} style={{ textAlign: 'center', padding: '24px', color: 'var(--text-tertiary)' }}>
                  {t('proxy_management.agy_empty', { defaultValue: '未检测到 agy 账号或代理映射' })}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>

      {/* Bind / Switch Node Modal */}
      <Modal
        open={Boolean(bindTarget)}
        onClose={() => setBindTarget(null)}
        title={t('proxy_management.agy_modal_bind_title', {
          defaultValue: `为 ${bindTarget?.account ?? ''} 绑定独立出口节点`,
        })}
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
              {bindingSaving ? (
                <LoadingSpinner size={16} />
              ) : (
                t('proxy_management.agy_modal_bind_confirm', { defaultValue: '保存并生效' })
              )}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <div className={styles.agyModalFilters}>
            <Input
              placeholder={t('proxy_management.filter_search_placeholder')}
              value={nodeSearch}
              onChange={(e) => setNodeSearch(e.target.value)}
            />
            <Select
              value={nodeCountryFilter}
              onChange={(val) => setNodeCountryFilter(val)}
              options={modalCountryOptions}
              ariaLabel={t('proxy_management.filter_all_countries')}
            />
          </div>

          <div className={styles.agyModalToggles}>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={!includeIncompatible}
                onChange={(e) => handleToggleIncompatible(!e.target.checked)}
              />
              <span>
                {t('proxy_management.agy_only_google_compat', {
                  defaultValue: '仅显示 Google 兼容区域 (排除 HK/CN/MO)',
                })}
              </span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={dedupeByServer}
                onChange={(e) => handleToggleDedupe(e.target.checked)}
              />
              <span>
                {t('proxy_management.agy_dedupe_server', { defaultValue: '按服务器主机去重' })}
              </span>
            </label>
            <label className={styles.agyCheckboxLabel}>
              <input
                type="checkbox"
                checked={probeAfterBind}
                onChange={(e) => setProbeAfterBind(e.target.checked)}
              />
              <span>
                {t('proxy_management.agy_probe_after_bind', {
                  defaultValue: '绑定后立即检测出口 IP',
                })}
              </span>
            </label>
          </div>

          <Input
            type="number"
            label={t('proxy_management.agy_port_label', {
              defaultValue: '本地 HTTP 代理端口 (留空则自动分配)',
            })}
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
                        {node.country} · {node.type} · {node.server}
                      </span>
                    </div>
                    <div className={styles.agyNodeOptionBadges}>
                      {!node.google_compatible && (
                        <span className={`${styles.healthPill} ${styles.failed}`}>
                          {t('proxy_management.agy_not_compat', { defaultValue: '非兼容区' })}
                        </span>
                      )}
                      {usedByOther.length > 0 && (
                        <span className={`${styles.healthPill} ${styles.degraded}`}>
                          {t('proxy_management.agy_in_use_by', { defaultValue: '已占用:' })}{' '}
                          {usedByOther.join(', ')}
                        </span>
                      )}
                    </div>
                  </button>
                );
              })
            )}
            {!nodesLoading && filteredCandidates.length === 0 && (
              <div style={{ padding: 16, textAlign: 'center', color: 'var(--text-tertiary)' }}>
                {t('proxy_management.no_nodes_found')}
              </div>
            )}
          </div>
        </div>
      </Modal>

      {/* Unbind Confirmation Modal */}
      <Modal
        open={Boolean(unbindTarget)}
        onClose={() => setUnbindTarget(null)}
        title={t('proxy_management.agy_modal_unbind_title', { defaultValue: '确认解除代理绑定' })}
        footer={
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <Button variant="secondary" onClick={() => setUnbindTarget(null)}>
              {t('proxy_management.modal_cancel')}
            </Button>
            <Button variant="danger" disabled={unbinding} onClick={handleConfirmUnbind}>
              {unbinding ? (
                <LoadingSpinner size={16} />
              ) : (
                t('proxy_management.agy_btn_unbind', { defaultValue: '解绑' })
              )}
            </Button>
          </div>
        }
      >
        <div className={styles.modalContent}>
          <p>
            {t('proxy_management.agy_modal_unbind_desc', {
              defaultValue: `确定移除 ${unbindTarget?.account ?? ''} 的独立本地代理监听端口与绑定记录吗？`,
            })}
          </p>
        </div>
      </Modal>
    </Card>
  );
}
