// Clusters page (admin): the cluster registry with health and workload
// counts, and the Register cluster action.
// Implements docs/design/multi-cluster-management.md FR1-FR2 and
// docs/architecture/multi-cluster-management.md §6.5.

import { useCallback, useEffect, useState } from 'react';
import { api, errorCode, isPermissionDenied, type ClusterSummary } from '../api';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { BackLink, Dialog, ErrorBanner, Pagination, PermissionDenied, StateBadge, Toast } from '../components';
import { FieldLabel, FormLegend } from '../components/FormField';
import { SavedViews } from '../components/SavedViews';
import { navigate } from '../router';
import { offsetFromParam, useUrlState } from '../url-state';

const STATE_FILTERS = ['', 'active', 'disabled'];
const HEALTH_FILTERS = ['', 'healthy', 'degraded', 'unknown'];
const PAGE_SIZE = 20;

export default function ClustersPage() {
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const url = useUrlState();
  const stateFilter = url.get('state');
  const healthFilter = url.get('health');
  const offset = offsetFromParam(url.get('page.offset'), PAGE_SIZE);
  const [clusters, setClusters] = useState<ClusterSummary[]>([]);
  const [discovering, setDiscovering] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [stale, setStale] = useState(false);
  const [permissionDenied, setPermissionDenied] = useState(false);

  // Register dialog.
  const [regOpen, setRegOpen] = useState(false);
  const [regName, setRegName] = useState('');
  const [regRegion, setRegRegion] = useState('');
  const [regKubeconfig, setRegKubeconfig] = useState('');
  const [regError, setRegError] = useState('');

  const discover = async (auto = false) => {
    setDiscovering(true);
    try {
      await api.post('/api/v1/admin/clusters:discover', orgId, {});
      const data = await api.get<{ clusters?: ClusterSummary[] }>('/api/v1/admin/clusters', orgId);
      setClusters(data.clusters || []);
      setError('');
      setStale(false);
    } catch (e) {
      // Automatic discovery stays silent (the page keeps its empty
      // state); an explicit click surfaces the failure.
      if (!auto) setError(e instanceof Error ? e.message : t('clusters.discoverFailed'));
    } finally {
      setDiscovering(false);
    }
  };

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await api.get<{ clusters?: ClusterSummary[] }>('/api/v1/admin/clusters', orgId);
      const rows = data.clusters || [];
      setClusters(rows);
      setError('');
      setStale(false);
      // A single-cluster install should never show an empty page: when no
      // cluster is registered yet, discover the one the platform runs in.
      if (rows.length === 0) {
        void discover(true);
      }
    } catch (e) {
      if (isPermissionDenied(e)) setPermissionDenied(true);
      else {
        setError(e instanceof Error ? e.message : t('clusters.loadFailed'));
        setStale(true);
      }
    } finally {
      setLoading(false);
    }
  }, [orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const register = async () => {
    if (!regName.trim() || !regRegion.trim() || !regKubeconfig.trim()) {
      setRegError(t('clusters.requiredFields'));
      return;
    }
    try {
      await api.post<{ clusterId: string }>('/api/v1/admin/clusters', orgId, {
        name: regName.trim(),
        region: regRegion.trim(),
        kubeconfigRef: regKubeconfig.trim(),
      });
      setNotice(t('clusters.registerSuccess', { name: regName.trim() }));
      setRegError('');
      setRegOpen(false);
      setRegName('');
      setRegRegion('');
      setRegKubeconfig('');
      void load();
    } catch (e) {
      const code = errorCode(e);
      if (code === 12402) setRegError(t('clusters.nameConflict'));
      else if (code === 12404) setRegError(t('clusters.kubeconfigInvalid'));
      else setRegError(e instanceof Error ? e.message : t('clusters.registerFailed'));
    }
  };

  const filtered = clusters.filter(
    (c) => (!stateFilter || c.state === stateFilter) && (!healthFilter || c.health === healthFilter),
  );
  // The cluster registry endpoint has no filter parameters yet, so the page
  // slices the filtered rows itself and keeps the same Pagination contract.
  const pageRows = filtered.slice(offset, offset + PAGE_SIZE);

  if (permissionDenied) {
    return <PermissionDenied title={t('clusters.title')} testId="clusters-page" />;
  }

  return (
    <div>
      <BackLink to="/admin/ops" label={t('clusters.backToOps')} />
      <div className="page-header">
        <div>
          <h1 data-testid="clusters-title">{t('clusters.title')}</h1>
          <div className="subtitle">{t('clusters.subtitle')}</div>
        </div>
        {/* One action group, not three siblings of the flex header: the
            header spreads its children apart, which pushed these buttons to
            opposite edges. */}
        <div className="toolbar">
          <button
            className="secondary"
            data-testid="clusters-discover"
            onClick={() => void discover()}
            disabled={discovering || loading}
          >
            {discovering ? t('clusters.discovering') : t('clusters.discover')}
          </button>
          <button
            className="secondary"
            data-testid="clusters-refresh"
            onClick={() => void load()}
            disabled={loading}
          >
            {t('clusters.refresh')}
          </button>
          <button
            className="primary"
            data-testid="clusters-register"
            onClick={() => {
              setRegError('');
              setRegOpen(true);
            }}
          >
            {t('clusters.register')}
          </button>
        </div>
      </div>

      {error && (
        <div>
          <ErrorBanner message={error} />
          {stale && <div className="muted">{t('clusters.stale')}</div>}
          <button className="secondary" data-testid="clusters-retry" onClick={() => void load()}>
            {t('clusters.retry')}
          </button>
        </div>
      )}

      <Toast message={notice} onDismiss={() => setNotice('')} testId="clusters-toast" />

      <div className="filter-bar" data-testid="clusters-filter-bar">
        <label>
          {t('clusters.stateFilter')}
          <select data-testid="clusters-state-filter" value={stateFilter} onChange={(e) => url.update({ state: e.target.value || null, 'page.offset': null })}>
            {STATE_FILTERS.map((s) => (
              <option key={s} value={s}>
                {s === '' ? t('clusters.allStates') : tEnum('state', s)}
              </option>
            ))}
          </select>
        </label>
        <label>
          {t('clusters.healthFilter')}
          <select data-testid="clusters-health-filter" value={healthFilter} onChange={(e) => url.update({ health: e.target.value || null, 'page.offset': null })}>
            {HEALTH_FILTERS.map((h) => (
              <option key={h} value={h}>
                {h === '' ? t('clusters.allHealth') : tEnum('state', h)}
              </option>
            ))}
          </select>
        </label>
        <SavedViews storageKey="clusters" testId="clusters-saved-views" />
      </div>

      {!loading && !error && filtered.length === 0 && (
        <div className="panel" data-testid="clusters-empty">
          <p>{t('clusters.empty')}</p>
          <p className="muted">{t('clusters.emptyHint')}</p>
        </div>
      )}

      {!loading && filtered.length > 0 && (
        <div className="panel" data-testid="clusters-list">
          <table className="table">
            <thead>
              <tr>
                <th>{t('clusters.name')}</th>
                <th>{t('clusters.region')}</th>
                <th>{t('clusters.state')}</th>
                <th>{t('clusters.health')}</th>
                <th>{t('clusters.nodes')}</th>
                <th>{t('clusters.services')}</th>
                <th>{t('clusters.lastChecked')}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              {pageRows.map((c) => (
                <tr key={c.clusterId} data-testid={`clusters-cluster-${c.clusterId}`}>
                  <td>
                    <a
                      href={`/admin/clusters/${c.clusterId}`}
                      onClick={(e) => {
                        e.preventDefault();
                        navigate(`/admin/clusters/${c.clusterId}`);
                      }}
                    >
                      {c.name}
                    </a>
                    {c.local && (
                      <span className="badge active" data-testid="clusters-local-badge">
                        {t('clusters.local')}
                      </span>
                    )}
                  </td>
                  <td>{c.region || '—'}</td>
                  <td>
                    <StateBadge state={c.state} />
                  </td>
                  <td>
                    <span className={`badge ${c.health}`} data-testid={`clusters-health-${c.health}`}>
                      {tEnum('state', c.health)}
                    </span>
                  </td>
                  <td>{c.nodeCount}</td>
                  <td>{c.serviceCount}</td>
                  <td>{c.lastCheckedAt ? new Date(parseInt(c.lastCheckedAt, 10) * 1000).toLocaleString() : '—'}</td>
                  <td>
                    <a
                      className="link"
                      href={`/admin/clusters/${c.clusterId}`}
                      data-testid={`clusters-view-${c.clusterId}`}
                      onClick={(e) => {
                        e.preventDefault();
                        navigate(`/admin/clusters/${c.clusterId}`);
                      }}
                    >
                      {t('clusters.view')}
                    </a>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
          {filtered.length > PAGE_SIZE && (
            <Pagination
              offset={offset}
              limit={PAGE_SIZE}
              total={filtered.length}
              onPageChange={url.setOffset}
            />
          )}
        </div>
      )}

      {regOpen && (
        <Dialog
          title={t('clusters.register')}
          onClose={() => {
            setRegOpen(false);
            setRegError('');
          }}
          testId="clusters-register-dialog"
        >
          <FormLegend />
          <FieldLabel htmlFor="cluster-reg-name" text={t('clusters.name')} requirement="required" />
          <input id="cluster-reg-name" data-testid="clusters-reg-name" value={regName} onChange={(e) => setRegName(e.target.value)} />
          <FieldLabel htmlFor="cluster-reg-region" text={t('clusters.region')} requirement="required" />
          <input id="cluster-reg-region" data-testid="clusters-reg-region" value={regRegion} onChange={(e) => setRegRegion(e.target.value)} />
          <FieldLabel htmlFor="cluster-reg-kubeconfig" text={t('clusters.kubeconfigRef')} requirement="required" />
          <input id="cluster-reg-kubeconfig" data-testid="clusters-reg-kubeconfig" value={regKubeconfig} onChange={(e) => setRegKubeconfig(e.target.value)} />
          {regError && (
            <div data-testid="clusters-reg-error">
              <ErrorBanner message={regError} />
            </div>
          )}
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setRegOpen(false)}>
              {t('common.cancel')}
            </button>
            <button className="primary" data-testid="clusters-reg-submit" onClick={() => void register()}>
              {t('clusters.register')}
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
