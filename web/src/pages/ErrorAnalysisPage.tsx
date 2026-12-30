// Admin Error Analysis page (feature #31): the fleet-wide error analysis
// — summary cards, an error-rate trend chart with a metric switcher, and
// a top-causes table. Admin surface: route /admin/errors, API
// /api/v1/admin/errors.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { ErrorBanner, Pagination } from '../components';
import OpsRangeControls from '../components/OpsRangeControls';
import ErrorChart, { type ErrorMetric } from '../components/ErrorChart';
import ErrorCards from '../components/ErrorCards';
import ErrorCausesTable from '../components/ErrorCausesTable';
import { SavedViews } from '../components/SavedViews';
import { offsetFromParam } from '../url-state';
import { opsLink, useOpsOptions, useOpsRange } from '../ops';
import { type GetErrorAnalysisOverviewResponse } from '../api';

const PAGE_SIZE = 20;

export default function ErrorAnalysisPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const { url, preset, since, until, range, setPreset, setCustom } = useOpsRange();
  const options = useOpsOptions(api, orgId);
  const modelFilter = url.get('model_id');
  const metric = url.get('metric') === 'errorRate' ? 'errorRate' : 'errorCount';
  const offset = offsetFromParam(url.get('page.offset'), PAGE_SIZE);
  const [data, setData] = useState<GetErrorAnalysisOverviewResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
      });
      if (modelFilter) params.set('model_id', modelFilter);
      const next = await api.get<GetErrorAnalysisOverviewResponse>(
        `/api/v1/admin/errors?${params.toString()}`,
        orgId,
      );
      setData(next);
      setStale(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('errors.loadFailed'));
      setStale(true);
    } finally {
      setLoading(false);
    }
  }, [api, orgId, range.since, range.until, modelFilter, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const cards = data?.cards || null;
  const series = data?.series || [];
  const causes = data?.causes || [];
  const pageRows = causes.slice(offset, offset + PAGE_SIZE);

  const dataThrough = cards ? parseInt(cards.dataThrough || '0', 10) : 0;
  const pending = dataThrough > 0 && range.until > dataThrough + 3600;

  return (
    <div data-testid="errors-page">
      <div className="page-header">
        <div>
          <h1>{t('errors.title')}</h1>
          <div className="subtitle">{t('errors.subtitle')}</div>
        </div>
        <button
          className="secondary"
          data-testid="errors-refresh"
          disabled={loading}
          onClick={() => void load()}
        >
          {t('errors.refresh')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && data && (
        <div className="error-banner" data-testid="errors-stale-banner">
          {t('errors.staleData')}
        </div>
      )}
      {pending && (
        <div className="pending-badge" data-testid="errors-pending-badge">
          {t('errors.pending')}
        </div>
      )}

      <OpsRangeControls
        preset={preset}
        since={since}
        until={until}
        labelPrefix="errors"
        testIdPrefix="errors"
        testId="errors-filter-range"
        onPreset={setPreset}
        onCustom={setCustom}
      >
        <span className="toolbar-spacer" />
        <label className="muted" htmlFor="errors-model-filter">
          {t('errors.modelFilter')}
        </label>
        <select
          id="errors-model-filter"
          data-testid="errors-filter-model"
          value={modelFilter}
          onChange={(e) => url.update({ model_id: e.target.value || null, 'page.offset': null })}
        >
          <option value="">{t('errors.allModels')}</option>
          {options.models.map((m) => (
            <option key={m.modelId} value={m.modelId}>
              {m.name || m.modelId}
            </option>
          ))}
        </select>
      </OpsRangeControls>

      <div className="toolbar" style={{ marginBottom: 14 }} data-testid="errors-investigate">
        <span className="muted">{t('ops.investigate.title')}</span>
        <button
          className="secondary"
          data-testid="errors-open-request-logs"
          onClick={() => navigate(opsLink('/admin/request-logs', range, { model_id: modelFilter || null, status: 'error' }))}
        >
          {t('reqlogs.title')}
        </button>
        <button
          className="secondary"
          data-testid="errors-open-traces"
          onClick={() => navigate(opsLink('/admin/traces', range, { model_id: modelFilter || null, status: 'error' }))}
        >
          {t('traces.title')}
        </button>
        <button
          className="secondary"
          data-testid="errors-open-observability"
          onClick={() => navigate(opsLink('/admin/observability', range, { model_id: modelFilter || null }))}
        >
          {t('observability.title')}
        </button>
        <span className="toolbar-spacer" />
        <SavedViews storageKey="errors" testId="errors-saved-views" />
      </div>

      {cards && <ErrorCards cards={cards} />}

      <div className="panel" style={{ marginTop: 16 }}>
        <div className="toolbar" style={{ marginBottom: 8 }}>
          <span className="muted">{t('errors.chartTitle')}</span>
          <span className="toolbar-spacer" />
          <div data-testid="errors-metric-toggle">
            {(['errorCount', 'errorRate'] as ErrorMetric[]).map((m) => (
              <button
                key={m}
                className={metric === m ? '' : 'secondary'}
                data-testid={`errors-metric-${m}`}
                disabled={loading}
                onClick={() => url.update({ metric: m === 'errorCount' ? null : m })}
              >
                {t(`errors.metric.${m}`)}
              </button>
            ))}
          </div>
        </div>
        <ErrorChart series={series} metric={metric} />
      </div>

      <div className="panel" style={{ marginTop: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('errors.causesTitle')}</h3>
        {causes.length === 0 ? (
          <p className="muted" data-testid="errors-empty">
            {t('errors.empty')}
          </p>
        ) : (
          <>
            <ErrorCausesTable
              rows={pageRows}
              onSelect={(code) => navigate(opsLink(`/admin/errors/${encodeURIComponent(code)}`, range, { model_id: modelFilter || null }))}
            />
            <Pagination
              offset={offset}
              limit={PAGE_SIZE}
              total={causes.length}
              onPageChange={(next) => url.update({ 'page.offset': next > 0 ? String(next) : null })}
            />
          </>
        )}
      </div>
    </div>
  );
}
