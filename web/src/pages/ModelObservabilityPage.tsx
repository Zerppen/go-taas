// Admin Model Observability page (feature #24): a single model's
// performance — summary cards, an inline-SVG time-series chart with a
// metric switcher, and a per-API-key breakdown. Admin surface: route
// /admin/observability/models/:modelId, API
// /api/v1/admin/observability/models/{model_id}.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { BackLink, ErrorBanner, Pagination, StateBadge } from '../components';
import OpsRangeControls from '../components/OpsRangeControls';
import ObservabilityChart, { type ObservabilityMetric } from '../components/ObservabilityChart';
import ObservabilityCards from '../components/ObservabilityCards';
import {
  BaselinePanel,
  CapacityPanel,
  EventHistoryPanel,
  SloPanel,
  TopologyPanel,
} from '../components/OpsPanels';
import { SavedViews } from '../components/SavedViews';
import { offsetFromParam } from '../url-state';
import { opsLink, useOpsOptions, useOpsRange } from '../ops';
import {
  type GetModelObservabilityResponse,
  type Incident,
  type ListIncidentsResponse,
  type ObservabilityKeyRow,
} from '../api';

const PAGE_SIZE = 20;
const SORT_KEYS = ['apiKeyName', 'requestCount', 'errorCount', 'avgLatencyMs', 'p95LatencyMs', 'p99LatencyMs', 'outputTokensPerSec'];

function errorRatePercent(row: ObservabilityKeyRow): string {
  const req = parseInt(row.requestCount || '0', 10);
  if (req === 0) return '0.0%';
  return `${((parseInt(row.errorCount || '0', 10) / req) * 100).toFixed(1)}%`;
}

export default function ModelObservabilityPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const modelId = window.location.pathname.split('/').pop() || '';
  const { url, preset, since, until, range, setPreset, setCustom } = useOpsRange();
  const options = useOpsOptions(api, orgId);
  const metric = url.get('metric', 'latency') as ObservabilityMetric;
  const sortParam = url.get('sort', 'requestCount');
  const sortKey = SORT_KEYS.includes(sortParam) ? sortParam : 'requestCount';
  const sortDir = url.get('dir', 'desc') === 'asc' ? 'asc' : 'desc';
  const offset = offsetFromParam(url.get('page.offset'), PAGE_SIZE);
  const compare = url.get('compare') === '1';

  const [data, setData] = useState<GetModelObservabilityResponse | null>(null);
  const [previous, setPrevious] = useState<GetModelObservabilityResponse | null>(null);
  const [previousLoading, setPreviousLoading] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notFound, setNotFound] = useState(false);
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [eventsLoading, setEventsLoading] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    setNotFound(false);
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
      });
      const next = await api.get<GetModelObservabilityResponse>(
        `/api/v1/admin/observability/models/${modelId}?${params.toString()}`,
        orgId,
      );
      setData(next);
    } catch (e) {
      const code = e && (e as { code?: number }).code;
      if (code === 10801) {
        setNotFound(true);
      } else {
        setError(e instanceof Error ? e.message : t('observability.loadFailed'));
      }
    } finally {
      setLoading(false);
    }
  }, [api, orgId, modelId, range.since, range.until, t]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    if (!compare) {
      setPrevious(null);
      return;
    }
    let cancelled = false;
    setPreviousLoading(true);
    const span = range.until - range.since;
    api
      .get<GetModelObservabilityResponse>(
        `/api/v1/admin/observability/models/${modelId}?since=${range.since - span}&until=${range.since}`,
        orgId,
      )
      .then((res) => {
        if (!cancelled) setPrevious(res);
      })
      .catch(() => {
        if (!cancelled) setPrevious(null);
      })
      .finally(() => {
        if (!cancelled) setPreviousLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [api, orgId, modelId, compare, range.since, range.until]);

  const cards = data?.cards || null;
  const series = data?.series || [];
  const keys = data?.keys || [];
  const modelServices = useMemo(
    () => options.services.filter((s) => s.modelId === modelId),
    [options.services, modelId],
  );
  const modelName = options.models.find((m) => m.modelId === modelId)?.name || modelId;

  // Recent incidents for the model's services. The fault search is a
  // server-side text match; failures simply leave the panel empty.
  useEffect(() => {
    let cancelled = false;
    if (modelServices.length === 0) {
      setIncidents([]);
      return;
    }
    setEventsLoading(true);
    Promise.all(
      modelServices.slice(0, 8).map((svc) =>
        api
          .get<ListIncidentsResponse>(
            `/api/v1/admin/faults?search=${encodeURIComponent(svc.name || svc.serviceId)}&page.limit=5`,
            orgId,
          )
          .then((res) => res.incidents || [])
          .catch(() => [] as Incident[]),
      ),
    )
      .then((lists) => {
        if (cancelled) return;
        const seen = new Map<string, Incident>();
        for (const incident of lists.flat()) seen.set(incident.incidentId, incident);
        const all = Array.from(seen.values());
        all.sort((a, b) => parseInt(b.startedAt || '0', 10) - parseInt(a.startedAt || '0', 10));
        setIncidents(all.slice(0, 10));
      })
      .finally(() => {
        if (!cancelled) setEventsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [api, orgId, modelServices]);

  const sortedKeys = useMemo(() => {
    const arr = [...keys];
    arr.sort((a, b) => {
      const av = parseInt(a[sortKey as keyof ObservabilityKeyRow] as string || '0', 10);
      const bv = parseInt(b[sortKey as keyof ObservabilityKeyRow] as string || '0', 10);
      const cmp = av - bv;
      return sortDir === 'asc' ? cmp : -cmp;
    });
    return arr;
  }, [keys, sortKey, sortDir]);

  const pageRows = sortedKeys.slice(offset, offset + PAGE_SIZE);

  const toggleSort = (key: string) => {
    const nextDir = sortKey === key ? (sortDir === 'asc' ? 'desc' : 'asc') : 'desc';
    url.update({ sort: key === 'requestCount' ? null : key, dir: nextDir === 'desc' ? null : nextDir, 'page.offset': null });
  };

  const dataThrough = cards ? parseInt(cards.dataThrough || '0', 10) : 0;
  const pending = dataThrough > 0 && range.until > dataThrough + 3600;

  if (notFound) {
    return (
      <div data-testid="observability-model-notfound">
        <BackLink to="/admin/observability" label={t('observability.backOverview')} />
        <div className="error" data-testid="observability-model-notfound-message">
          {t('observability.modelNotFound')}
        </div>
      </div>
    );
  }

  return (
    <div data-testid="observability-model-page">
      <BackLink to="/admin/observability" label={t('observability.backOverview')} />
      <div className="page-header">
        <div>
          <h1 data-testid="observability-model-name">{modelName}</h1>
          <div className="subtitle mono">{modelId}</div>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      {pending && (
        <div className="pending-badge" data-testid="observability-pending-badge">
          {t('observability.pending')}
        </div>
      )}

      <OpsRangeControls
        preset={preset}
        since={since}
        until={until}
        labelPrefix="observability"
        testIdPrefix="observability"
        testId="observability-filter-range"
        onPreset={setPreset}
        onCustom={setCustom}
      />

      <div className="toolbar" style={{ marginBottom: 14 }} data-testid="observability-model-investigate">
        <span className="muted">{t('ops.investigate.title')}</span>
        <button
          className="secondary"
          data-testid="observability-open-request-logs"
          onClick={() => navigate(opsLink('/admin/request-logs', range, { model_id: modelId }))}
        >
          {t('reqlogs.title')}
        </button>
        <button
          className="secondary"
          data-testid="observability-open-traces"
          onClick={() => navigate(opsLink('/admin/traces', range, { model_id: modelId }))}
        >
          {t('traces.title')}
        </button>
        <button
          className="secondary"
          data-testid="observability-open-errors"
          onClick={() => navigate(opsLink('/admin/errors', range, { model_id: modelId }))}
        >
          {t('errors.title')}
        </button>
        <span className="toolbar-spacer" />
        <SavedViews storageKey="observability-model" testId="observability-model-saved-views" />
      </div>

      <ObservabilityCards
        cards={cards}
        dataThroughLabel={t('observability.dataThrough')}
      />

      <BaselinePanel
        enabled={compare}
        onToggle={() => url.update({ compare: compare ? null : '1' })}
        current={cards}
        previous={previous?.cards || null}
        loading={previousLoading}
        testId="observability-model-baseline"
        toggleTestId="observability-model-compare-toggle"
      />

      <SloPanel cards={cards} storageKey="global" testId="observability-model-slo" />

      <div className="panel" style={{ marginTop: 16 }}>
        <div className="toolbar" style={{ marginBottom: 8 }}>
          <span className="muted">{t('observability.chartTitle')}</span>
          <span className="toolbar-spacer" />
          <div data-testid="observability-metric-toggle">
            {(['latency', 'throughput', 'errorRate', 'tokens'] as ObservabilityMetric[]).map((m) => (
              <button
                key={m}
                className={metric === m ? '' : 'secondary'}
                data-testid={`observability-metric-${m}`}
                disabled={loading}
                onClick={() => url.update({ metric: m === 'latency' ? null : m })}
              >
                {t(`observability.metric.${m}`)}
              </button>
            ))}
          </div>
        </div>
        <ObservabilityChart series={series} metric={metric} />
      </div>

      <CapacityPanel
        range={range}
        cards={cards}
        series={series}
        services={options.services}
        modelId={modelId}
        testId="observability-model-capacity"
      />

      <div className="panel" style={{ marginTop: 16 }} id="services">
        <h3 style={{ marginTop: 0 }}>{t('ops.services.title')}</h3>
        {modelServices.length === 0 ? (
          <p className="muted" data-testid="observability-model-services-empty">{t('ops.services.empty')}</p>
        ) : (
          <table className="data" data-testid="observability-model-services">
            <thead>
              <tr>
                <th>{t('ops.services.name')}</th>
                <th>{t('ops.services.state')}</th>
                <th>{t('ops.services.replicas')}</th>
                <th>{t('ops.services.autoscaling')}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {modelServices.map((svc) => (
                <tr key={svc.serviceId} data-testid={`observability-model-service-${svc.serviceId}`}>
                  <td>{svc.name || svc.serviceId}</td>
                  <td><StateBadge state={svc.state} /></td>
                  <td>{svc.currentReplicas ?? svc.replicas} / {svc.minReplicas ?? '—'}–{svc.maxReplicas ?? '—'}</td>
                  <td>{svc.autoscalingEnabled ? t('ops.services.enabled') : t('ops.services.disabled')}</td>
                  <td>
                    <button
                      className="link"
                      data-testid={`observability-model-service-view-${svc.serviceId}`}
                      onClick={() => navigate(`/admin/inference-services/${svc.serviceId}`)}
                    >
                      {t('observability.view')}
                    </button>
                    {' / '}
                    <button
                      className="link"
                      data-testid={`observability-model-service-logs-${svc.serviceId}`}
                      onClick={() => navigate(`/admin/services/${svc.serviceId}/logs`)}
                    >
                      {t('ops.topology.logs')}
                    </button>
                    {' / '}
                    <button
                      className="link"
                      data-testid={`observability-model-service-metrics-${svc.serviceId}`}
                      onClick={() => navigate(`/admin/services/${svc.serviceId}/metrics`)}
                    >
                      {t('ops.topology.metrics')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      <TopologyPanel
        modelId={modelId}
        modelName={modelName}
        keys={keys}
        services={modelServices}
      />

      <EventHistoryPanel
        incidents={incidents}
        loading={eventsLoading}
      />

      <div className="panel" style={{ marginTop: 16 }}>
        <h3 style={{ marginTop: 0 }}>{t('observability.keysTitle')}</h3>
        {keys.length === 0 ? (
          <p className="muted" data-testid="observability-key-empty">
            {t('observability.emptyModel')}
          </p>
        ) : (
          <>
            <table className="data" data-testid="observability-key-table">
              <thead>
                <tr>
                  <th>{t('observability.colApiKey')}</th>
                  <th>
                    <button className="sortable" data-testid="observability-key-sort-requests" onClick={() => toggleSort('requestCount')}>
                      {t('observability.colRequests')}
                    </button>
                  </th>
                  <th>
                    <button className="sortable" data-testid="observability-key-sort-error" onClick={() => toggleSort('errorCount')}>
                      {t('observability.colErrorRate')}
                    </button>
                  </th>
                  <th>
                    <button className="sortable" data-testid="observability-key-sort-avg" onClick={() => toggleSort('avgLatencyMs')}>
                      {t('observability.colAvgLatency')}
                    </button>
                  </th>
                  <th>
                    <button className="sortable" data-testid="observability-key-sort-p95" onClick={() => toggleSort('p95LatencyMs')}>
                      {t('observability.colP95')}
                    </button>
                  </th>
                  <th>
                    <button className="sortable" data-testid="observability-key-sort-p99" onClick={() => toggleSort('p99LatencyMs')}>
                      {t('observability.colP99')}
                    </button>
                  </th>
                  <th>
                    <button className="sortable" data-testid="observability-key-sort-tokens" onClick={() => toggleSort('outputTokensPerSec')}>
                      {t('observability.colTokensSec')}
                    </button>
                  </th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {pageRows.map((k) => (
                  <tr key={k.apiKeyId} data-testid={`observability-key-row-${k.apiKeyId}`}>
                    <td>{k.apiKeyName || k.apiKeyId}</td>
                    <td>{parseInt(k.requestCount || '0', 10).toLocaleString()}</td>
                    <td>{errorRatePercent(k)}</td>
                    <td>{k.avgLatencyMs || '0'} ms</td>
                    <td>{k.p95LatencyMs || '0'} ms</td>
                    <td>{k.p99LatencyMs || '0'} ms</td>
                    <td>{(k.outputTokensPerSec || '0').toLocaleString()}</td>
                    <td>
                      <button
                        className="link"
                        data-testid={`observability-key-logs-${k.apiKeyId}`}
                        onClick={() => navigate(opsLink('/admin/request-logs', range, { model_id: modelId, api_key_id: k.apiKeyId }))}
                      >
                        {t('nav.requestLogs')}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <Pagination
              offset={offset}
              limit={PAGE_SIZE}
              total={sortedKeys.length}
              onPageChange={(next) => url.update({ 'page.offset': next > 0 ? String(next) : null })}
            />
          </>
        )}
      </div>
    </div>
  );
}
