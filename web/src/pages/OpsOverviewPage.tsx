// OpsOverviewPage: the platform administrator's landing page. It answers
// "what needs attention right now" with a small number of live counts and
// links into the operational workspaces, instead of making the operator
// visit every list page to discover incidents, degraded clusters or
// exhausted capacity.

import { useCallback, useEffect, useState } from 'react';
import { navigate } from '../router';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { ErrorBanner, PermissionDenied, StateBadge, usePolling } from '../components';
import {
  formatTime,
  isPermissionDenied,
  type GetSystemStatusResponse,
  type Incident,
  type ListClustersResponse,
  type ListIncidentsResponse,
  type ListLoadTestsResponse,
  type ListVGPUPoolsResponse,
} from '../api';
import SeverityBadge from './faults/SeverityBadge';

interface AcceleratorNodesResponse {
  nodes: { nodeId: string; name: string; vendor: string; health: string; readiness: string }[];
  pageMeta?: { total: string; offset: string; limit: string };
}

interface Overview {
  overallStatus: string;
  statusCheckedAt: string;
  activeFaults: number;
  criticalFaults: number;
  recentIncidents: Incident[];
  clusters: number;
  degradedClusters: { clusterId: string; name: string; health: string }[];
  degradedNodes: number;
  activeLoadTests: number;
  vgpuPools: number;
}

const ACTIVE_STATUSES = ['detected', 'diagnosing', 'recovering'];
const POLL_MS = 30_000;

export default function OpsOverviewPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [data, setData] = useState<Overview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);
  const [permissionDenied, setPermissionDenied] = useState(false);
  const [updatedAt, setUpdatedAt] = useState<number | null>(null);

  const load = useCallback(async () => {
    setError('');
    try {
      const activeTotal = Promise.all(
        ACTIVE_STATUSES.map((status) =>
          api.get<ListIncidentsResponse>(
            `/api/v1/admin/faults?status=${status}&page.limit=1&page.offset=0`,
            orgId,
          ),
        ),
      );
      const [status, recent, clusters, degraded, loadTests, vgpu, activePages] = await Promise.all([
        api.get<GetSystemStatusResponse>('/api/v1/admin/status', orgId),
        api.get<ListIncidentsResponse>(
          '/api/v1/admin/faults?page.limit=5&page.offset=0&sort=started_at.desc',
          orgId,
        ),
        api.get<ListClustersResponse>('/api/v1/admin/clusters', orgId),
        api.get<AcceleratorNodesResponse>(
          '/api/v1/admin/accelerators/nodes?health=degraded&page.limit=1&page.offset=0',
          orgId,
        ),
        api.get<ListLoadTestsResponse>(
          '/api/v1/admin/load-tests?status=running&page.limit=1&page.offset=0',
          orgId,
        ),
        api.get<ListVGPUPoolsResponse>('/api/v1/admin/vgpu-pools?page.limit=1&page.offset=0', orgId),
        activeTotal,
      ]);
      const clusterList = clusters.clusters || [];
      setData({
        overallStatus: status.overallStatus || 'unknown',
        statusCheckedAt: status.lastCheckedAt || status.statusPage?.lastCheckedAt || '',
        activeFaults: activePages.reduce(
          (sum, page) => sum + (Number.parseInt(page.pageMeta?.total || '0', 10) || 0),
          0,
        ),
        criticalFaults: 0,
        recentIncidents: recent.incidents || [],
        clusters: clusterList.length,
        degradedClusters: clusterList
          .filter((c) => c.health && c.health !== 'healthy')
          .map((c) => ({ clusterId: c.clusterId, name: c.name, health: c.health })),
        degradedNodes: Number.parseInt(degraded.pageMeta?.total || '0', 10) || 0,
        activeLoadTests: Number.parseInt(loadTests.pageMeta?.total || '0', 10) || 0,
        vgpuPools: Number.parseInt(vgpu.pageMeta?.total || '0', 10) || 0,
      });
      setUpdatedAt(Math.floor(Date.now() / 1000));
      setStale(false);
    } catch (e) {
      if (isPermissionDenied(e)) {
        setPermissionDenied(true);
      } else {
        setError(e instanceof Error ? e.message : t('ops.loadFailed'));
        setStale(true);
      }
    } finally {
      setLoading(false);
    }
  }, [api, orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  usePolling(() => void load(), POLL_MS, !loading);

  if (permissionDenied) {
    return <PermissionDenied title={t('ops.title')} testId="ops-overview-page" />;
  }

  if (loading && !data) return <div className="loading">{t('common.loading')}</div>;

  const activeIncidents = (data?.recentIncidents || []).filter((inc) =>
    ACTIVE_STATUSES.includes(inc.status),
  );

  return (
    <div data-testid="ops-overview-page">
      <div className="page-header">
        <div>
          <h1>{t('ops.title')}</h1>
          <div className="subtitle">{t('ops.subtitle')}</div>
        </div>
        <div className="toolbar">
          <span className="muted" data-testid="ops-last-updated">
            {t('common.lastUpdated', { time: updatedAt ? formatTime(updatedAt) : '—' })}
          </span>
          <button className="secondary" data-testid="ops-refresh" onClick={() => void load()}>
            {t('common.refresh')}
          </button>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && (
        <div className="warning-banner" data-testid="ops-stale-banner">
          {t('common.staleData')}
        </div>
      )}

      {data && (
        <>
          <div className="dashboard-cards" data-testid="ops-stats">
            <button
              className="dashboard-card"
              data-testid="ops-stat-faults"
              onClick={() => navigate('/admin/faults')}
            >
              <div className="label">{t('ops.activeFaults')}</div>
              <div className="value">{data.activeFaults}</div>
              <div className="muted">{t('ops.activeFaultsHint')}</div>
            </button>
            <button
              className="dashboard-card"
              data-testid="ops-stat-clusters"
              onClick={() => navigate('/admin/clusters')}
            >
              <div className="label">{t('ops.degradedClusters')}</div>
              <div className="value">
                {data.degradedClusters.length} / {data.clusters}
              </div>
              <div className="muted">{t('ops.degradedClustersHint')}</div>
            </button>
            <button
              className="dashboard-card"
              data-testid="ops-stat-nodes"
              onClick={() => navigate('/admin/accelerators?health=degraded')}
            >
              <div className="label">{t('ops.degradedNodes')}</div>
              <div className="value">{data.degradedNodes}</div>
              <div className="muted">{t('ops.degradedNodesHint')}</div>
            </button>
            <button
              className="dashboard-card"
              data-testid="ops-stat-load-tests"
              onClick={() => navigate('/admin/load-tests?status=running')}
            >
              <div className="label">{t('ops.activeLoadTests')}</div>
              <div className="value">{data.activeLoadTests}</div>
              <div className="muted">{t('ops.activeLoadTestsHint')}</div>
            </button>
            <button
              className="dashboard-card"
              data-testid="ops-stat-vgpu"
              onClick={() => navigate('/admin/vgpu-pools')}
            >
              <div className="label">{t('ops.vgpuPools')}</div>
              <div className="value">{data.vgpuPools}</div>
              <div className="muted">{t('ops.vgpuPoolsHint')}</div>
            </button>
          </div>

          <div className="panel" style={{ marginTop: 16 }} data-testid="ops-attention">
            <h3 style={{ marginTop: 0 }}>{t('ops.attention')}</h3>
            <div className="detail-grid">
              <div className="detail-item">
                <div className="label">{t('ops.overallStatus')}</div>
                <div className="value">
                  <StateBadge state={data.overallStatus} />
                  {data.statusCheckedAt && (
                    <span className="muted"> · {formatTime(data.statusCheckedAt)}</span>
                  )}
                </div>
              </div>
              <div className="detail-item">
                <div className="label">{t('ops.activeIncidents')}</div>
                <div className="value">
                  {activeIncidents.length === 0 ? t('ops.noActiveIncidents') : activeIncidents.length}
                </div>
              </div>
            </div>
            {activeIncidents.length > 0 && (
              <table className="data-table">
                <thead>
                  <tr>
                    <th>{t('fault.severity')}</th>
                    <th>{t('fault.status')}</th>
                    <th>{t('fault.target')}</th>
                    <th>{t('fault.rootCause')}</th>
                    <th>{t('fault.started')}</th>
                  </tr>
                </thead>
                <tbody>
                  {activeIncidents.map((inc) => (
                    <tr
                      key={inc.incidentId}
                      data-testid={`ops-incident-${inc.incidentId}`}
                      style={{ cursor: 'pointer' }}
                      onClick={() => navigate(`/admin/faults/${inc.incidentId}`)}
                    >
                      <td><SeverityBadge severity={inc.severity} /></td>
                      <td><StateBadge state={inc.status} /></td>
                      <td>{inc.targetType}: {inc.targetName}</td>
                      <td><span className="badge">{inc.rootCause}</span></td>
                      <td>{formatTime(inc.startedAt)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
            {data.degradedClusters.length > 0 && (
              <div style={{ marginTop: 12 }}>
                <div className="label">{t('ops.degradedClusters')}</div>
                <div className="toolbar" style={{ marginTop: 6 }}>
                  {data.degradedClusters.map((c) => (
                    <button
                      key={c.clusterId}
                      className="secondary"
                      data-testid={`ops-degraded-cluster-${c.clusterId}`}
                      onClick={() => navigate(`/admin/clusters/${c.clusterId}`)}
                    >
                      {c.name} · {c.health}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </div>

          <div className="guide-grid" style={{ marginTop: 16 }} data-testid="ops-quick-actions">
            <div className="guide-card">
              <h3>{t('ops.faultGroup')}</h3>
              <p>{t('ops.faultGroupBody')}</p>
              <div className="toolbar">
                <button className="secondary" onClick={() => navigate('/admin/faults')}>
                  {t('ops.openFaults')}
                </button>
                <button className="secondary" onClick={() => navigate('/admin/faults/policy')}>
                  {t('ops.openFaultPolicy')}
                </button>
              </div>
            </div>
            <div className="guide-card">
              <h3>{t('ops.capacityGroup')}</h3>
              <p>{t('ops.capacityGroupBody')}</p>
              <div className="toolbar">
                <button className="secondary" onClick={() => navigate('/admin/accelerators')}>
                  {t('ops.openAccelerators')}
                </button>
                <button className="secondary" onClick={() => navigate('/admin/compatibility')}>
                  {t('ops.openCompatibility')}
                </button>
              </div>
            </div>
            <div className="guide-card">
              <h3>{t('ops.performanceGroup')}</h3>
              <p>{t('ops.performanceGroupBody')}</p>
              <div className="toolbar">
                <button className="secondary" onClick={() => navigate('/admin/load-tests')}>
                  {t('ops.openLoadTests')}
                </button>
                <button className="secondary" onClick={() => navigate('/admin/routing-policies')}>
                  {t('ops.openRouting')}
                </button>
              </div>
            </div>
          </div>
        </>
      )}
    </div>
  );
}
