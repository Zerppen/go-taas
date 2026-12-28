// OptimizationPage is the admin console cost-optimization page for the
// organization and project consoles (feature #50): overview cards,
// filterable recommendation list and dismiss/restore lifecycle, scoped
// to the active organization or project. It is not part of the platform
// console.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { ErrorBanner, Pagination, usePolling } from '../components';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useAdminScope } from '../admin-scope';
import { useI18n } from '../i18n';
import type {
  DismissRecommendationResponse,
  GetOptimizationRecommendationResponse,
  ListOptimizationRecommendationsResponse,
  OptimizationOverview,
  OptimizationRecommendation,
} from '../api';
import SummaryCards from '../components/optimization/SummaryCards';
import RecommendationCard from '../components/optimization/RecommendationCard';
import RecommendationDrawer from '../components/optimization/RecommendationDrawer';
import DismissDialog, { type DismissReason } from '../components/optimization/DismissDialog';

const RULES = ['r1_substitution', 'r2_batch', 'r3_idle_service', 'r4_cache'] as const;
const PAGE_SIZE = 20;

export default function OptimizationPage() {
  const { t } = useI18n();
  const api = useApi();
  const { orgId } = useOrg();
  const { scope } = useAdminScope();
  const scopeType = scope?.scopeType;
  const projectId = scopeType === 'project' ? scope?.projectId || '' : '';
  const platformScope = scopeType === 'platform';

  const [overview, setOverview] = useState<OptimizationOverview | null>(null);
  const [recommendations, setRecommendations] = useState<OptimizationRecommendation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);
  const [permissionDenied, setPermissionDenied] = useState(false);

  const [rule, setRule] = useState('');
  const [status, setStatus] = useState('active');
  const [model, setModel] = useState('');
  const [minSaving, setMinSaving] = useState('');
  const [offset, setOffset] = useState(0);
  const [total, setTotal] = useState(0);

  const [selected, setSelected] = useState<OptimizationRecommendation | null>(null);
  const [dismissTarget, setDismissTarget] = useState<OptimizationRecommendation | null>(null);
  const [modelOptions, setModelOptions] = useState<Array<{ id: string; label: string }>>([]);

  const query = useMemo(() => {
    const q = new URLSearchParams();
    if (rule) q.set('rule', rule);
    if (status && status !== 'all') q.set('status', status);
    if (model) q.set('model_id', model);
    if (minSaving) q.set('min_saving', minSaving);
    if (projectId) q.set('project_id', projectId);
    q.set('page.offset', String(offset));
    q.set('page.limit', String(PAGE_SIZE));
    return q.toString();
  }, [rule, status, model, minSaving, offset, projectId]);

  const projectQuery = projectId ? `?project_id=${encodeURIComponent(projectId)}` : '';

  const load = useCallback(async () => {
    if (platformScope) {
      setLoading(false);
      return;
    }
    if (!orgId || (scopeType === 'project' && !projectId)) return;
    setLoading(true);
    setError('');
    try {
      const [ov, list] = await Promise.all([
        api.get<{ overview: OptimizationOverview }>(
          `/api/v1/admin/optimization${projectQuery}`,
          orgId,
        ),
        api.get<ListOptimizationRecommendationsResponse>(
          `/api/v1/admin/optimization/recommendations${query ? `?${query}` : ''}`,
          orgId,
        ),
      ]);
      setOverview(ov.overview);
      setRecommendations(list.recommendations || []);
      setTotal(parseInt(list.pageMeta?.total || '0', 10) || 0);
      setStale(false);
      setPermissionDenied(false);
    } catch (e: any) {
      if (e?.code === 10036 || e?.code === 10006) {
        setPermissionDenied(true);
      } else {
        setError(e?.message || t('optimization.loadFailed'));
        setStale(true);
      }
    } finally {
      setLoading(false);
    }
  }, [api, orgId, query, projectQuery, platformScope, scopeType, projectId, t]);

  useEffect(() => {
    setOffset(0);
  }, [rule, status, model, minSaving, projectId]);

  // Filter choices resolve to readable names (never raw ids) so the operator
  // can search by model name.
  useEffect(() => {
    let active = true;
    api
      .get<{ models?: Array<Record<string, unknown>> }>('/api/v1/admin/models?page.limit=200', orgId)
      .then((models) => {
        if (!active) return;
        setModelOptions(
          (models.models || [])
            .map((m) => ({ id: String(m.modelId || ''), label: String(m.name || m.modelId || '') }))
            .filter((m) => m.id !== ''),
        );
      })
      .catch(() => {
        if (active) setModelOptions([]);
      });
    return () => {
      active = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [orgId]);

  useEffect(() => {
    void load();
  }, [load]);

  usePolling(() => void load(), 30000, !loading && !platformScope);

  const applyUpdate = useCallback((updated: OptimizationRecommendation) => {
    setRecommendations((prev) => prev.map((r) => (r.recommendationId === updated.recommendationId ? updated : r)));
    setSelected((prev) => (prev && prev.recommendationId === updated.recommendationId ? updated : prev));
  }, []);

  const dismiss = useCallback(
    async (reason: DismissReason, note: string) => {
      if (!dismissTarget || !orgId) return;
      try {
        const res = await api.post<DismissRecommendationResponse>(
          `/api/v1/admin/optimization/recommendations/${dismissTarget.recommendationId}:dismiss${projectQuery}`,
          orgId,
          { reason, note },
        );
        if (res.recommendation) applyUpdate(res.recommendation);
        setDismissTarget(null);
        await load();
      } catch (e: any) {
        setError(e?.message || t('optimization.loadFailed'));
      }
    },
    [api, orgId, dismissTarget, applyUpdate, load, t],
  );

  const restore = useCallback(
    async (rec: OptimizationRecommendation) => {
      if (!orgId) return;
      try {
        const res = await api.post<GetOptimizationRecommendationResponse>(
          `/api/v1/admin/optimization/recommendations/${rec.recommendationId}:restore${projectQuery}`,
          orgId,
          {},
        );
        if (res.recommendation) applyUpdate(res.recommendation);
        await load();
      } catch (e: any) {
        setError(e?.message || t('optimization.loadFailed'));
      }
    },
    [api, orgId, applyUpdate, load, t],
  );

  if (platformScope || permissionDenied) {
    return (
      <div>
        <div className="page-header">
          <h1>{t('optimization.title')}</h1>
        </div>
        <div className="empty-state" data-testid="optimization-permission-denied">
          {t('optimization.permissionDenied')}
        </div>
      </div>
    );
  }

  return (
    <div>
      <div className="page-header">
        <div>
          <h1>{t('optimization.title')}</h1>
          <p className="subtitle">{t('optimization.subtitle')}</p>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && !error && (
        <div className="error-banner" data-testid="optimization-stale-banner">
          {t('optimization.staleData')}
        </div>
      )}

      <div className="panel usage-filters" data-testid="optimization-filter-bar">
        <label className="usage-dim-select">
          {t('optimization.filterRule')}
          <select data-testid="optimization-filter-rule" value={rule} onChange={(e) => setRule(e.target.value)}>
            <option value="">{t('optimization.allRules')}</option>
            {RULES.map((r) => (
              <option key={r} value={r}>
                {t(`optimization.rule.${r}`)}
              </option>
            ))}
          </select>
        </label>
        <label className="usage-dim-select">
          {t('optimization.filterStatus')}
          <select data-testid="optimization-filter-status" value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="active">{t('optimization.statusActive')}</option>
            <option value="dismissed">{t('optimization.statusDismissed')}</option>
            <option value="all">{t('optimization.statusAll')}</option>
          </select>
        </label>
        <label className="usage-dim-select">
          {t('optimization.filterModel')}
          <select data-testid="optimization-filter-model" value={model} onChange={(e) => setModel(e.target.value)}>
            <option value="">{t('optimization.allModels')}</option>
            {modelOptions.map((m) => (
              <option key={m.id} value={m.id}>
                {m.label}
              </option>
            ))}
          </select>
        </label>
        <label className="usage-dim-select">
          {t('optimization.minSavingLabel')}
          <input
            data-testid="optimization-filter-min-saving"
            type="number"
            min="0"
            value={minSaving}
            onChange={(e) => setMinSaving(e.target.value)}
          />
        </label>
      </div>

      {overview && <SummaryCards overview={overview} />}

      {overview && overview.countByRule.length > 0 && (
        <section className="panel optimization-rules-panel" data-testid="optimization-rule-distribution">
          <div className="usage-panel-head">
            <div>
              <h3>{t('optimization.ruleDistribution')}</h3>
              <div className="usage-panel-hint">{t('optimization.ruleDistributionHint')}</div>
            </div>
          </div>
          <div className="optimization-rule-list">
            {overview.countByRule.map((rc) => {
              const max = Math.max(...overview.countByRule.map((r) => parseInt(r.count || '0', 10)), 1);
              const width = Math.max(4, Math.round((parseInt(rc.count || '0', 10) / max) * 100));
              return (
                <div key={rc.rule} className="optimization-rule-row" data-testid={`optimization-rule-row-${rc.rule}`}>
                  <span className={`badge rule-${rc.rule}`}>{t(`optimization.rule.${rc.rule}`)}</span>
                  <span className="optimization-rule-track">
                    <span className="optimization-rule-fill" style={{ width: `${width}%` }} />
                  </span>
                  <span className="optimization-rule-count">{rc.count}</span>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {loading && recommendations.length === 0 ? (
        <div className="loading">{t('common.loading')}</div>
      ) : recommendations.length === 0 ? (
        <div className="empty-state" data-testid="optimization-empty">
          <p>{t('optimization.empty')}</p>
          <p className="muted">{t('optimization.emptyHint')}</p>
        </div>
      ) : (
        <div className="cards-row">
          {recommendations.map((rec) => (
            <RecommendationCard key={rec.recommendationId} rec={rec} onOpen={() => setSelected(rec)} />
          ))}
        </div>
      )}

      {total > PAGE_SIZE && (
        <Pagination offset={offset} limit={PAGE_SIZE} total={total} onPageChange={setOffset} />
      )}

      {selected && (
        <RecommendationDrawer
          rec={selected}
          onClose={() => setSelected(null)}
          onDismiss={(r) => {
            setDismissTarget(r);
            setSelected(null);
          }}
          onRestore={restore}
        />
      )}

      {dismissTarget && (
        <DismissDialog
          targetDisplay={dismissTarget.targetDisplay}
          onCancel={() => setDismissTarget(null)}
          onSubmit={(reason, note) => void dismiss(reason, note)}
        />
      )}
    </div>
  );
}
