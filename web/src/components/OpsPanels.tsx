// Investigation panels shared by the model observability pages: baseline
// comparison, SLO targets, capacity estimates, service topology and event
// history. All panels are read-only; capacity and SLO figures are derived
// from the observability series and cards, not new backend resources.

import { useEffect, useState } from 'react';
import { navigate } from '../router';
import type {
  Incident,
  InferenceServiceSummary,
  ObservabilityCard,
  ObservabilityKeyRow,
  ObservabilitySeriesPoint,
} from '../api';
import { cardNumbers, pctDelta, type OpsRange } from '../ops';
import { useI18n } from '../i18n';

function pct(n: number): string {
  return `${n >= 0 ? '+' : ''}${n.toFixed(1)}%`;
}

export function BaselinePanel({
  enabled,
  onToggle,
  current,
  previous,
  loading,
  testId = 'observability-baseline',
  toggleTestId = 'observability-compare-toggle',
}: {
  enabled: boolean;
  onToggle: () => void;
  current: ObservabilityCard | null;
  previous: ObservabilityCard | null;
  loading: boolean;
  testId?: string;
  toggleTestId?: string;
}) {
  const { t } = useI18n();
  const cur = cardNumbers(current);
  const prev = cardNumbers(previous);
  const rows: Array<{ key: string; label: string; current: string; previous: string; delta: number | null; lowerIsBetter: boolean }> = [
    { key: 'requests', label: t('ops.baseline.requests'), current: cur.requests.toLocaleString(), previous: prev.requests.toLocaleString(), delta: pctDelta(cur.requests, prev.requests), lowerIsBetter: false },
    { key: 'errorRate', label: t('ops.baseline.errorRate'), current: `${cur.errorRate.toFixed(2)}%`, previous: `${prev.errorRate.toFixed(2)}%`, delta: pctDelta(cur.errorRate, prev.errorRate), lowerIsBetter: true },
    { key: 'p95', label: t('ops.baseline.p95'), current: `${cur.p95} ms`, previous: `${prev.p95} ms`, delta: pctDelta(cur.p95, prev.p95), lowerIsBetter: true },
    { key: 'p99', label: t('ops.baseline.p99'), current: `${cur.p99} ms`, previous: `${prev.p99} ms`, delta: pctDelta(cur.p99, prev.p99), lowerIsBetter: true },
    { key: 'throughput', label: t('ops.baseline.throughput'), current: cur.tokensPerSec.toLocaleString(), previous: prev.tokensPerSec.toLocaleString(), delta: pctDelta(cur.tokensPerSec, prev.tokensPerSec), lowerIsBetter: false },
    { key: 'ttft', label: t('ops.baseline.ttft'), current: `${cur.ttftP95} ms`, previous: `${prev.ttftP95} ms`, delta: pctDelta(cur.ttftP95, prev.ttftP95), lowerIsBetter: true },
  ];

  return (
    <div className="panel" style={{ marginTop: 16 }} data-testid={testId}>
      <div className="toolbar" style={{ marginBottom: 8 }}>
        <span className="muted">{t('ops.baseline.title')}</span>
        <span className="toolbar-spacer" />
        <button
          type="button"
          className={enabled ? '' : 'secondary'}
          aria-pressed={enabled}
          data-testid={toggleTestId}
          onClick={onToggle}
        >
          {enabled ? t('ops.baseline.hide') : t('ops.baseline.show')}
        </button>
      </div>
      {!enabled ? (
        <p className="muted small">{t('ops.baseline.hint')}</p>
      ) : loading ? (
        <div className="loading" data-testid={`${testId}-loading`}>{t('common.loading')}</div>
      ) : !previous ? (
        <p className="muted" data-testid={`${testId}-empty`}>{t('ops.baseline.empty')}</p>
      ) : (
        <table className="data" data-testid={`${testId}-table`}>
          <thead>
            <tr>
              <th>{t('ops.baseline.metric')}</th>
              <th>{t('ops.baseline.current')}</th>
              <th>{t('ops.baseline.previous')}</th>
              <th>{t('ops.baseline.change')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const good = row.delta === null ? false : row.lowerIsBetter ? row.delta <= 0 : row.delta >= 0;
              return (
                <tr key={row.key} data-testid={`${testId}-row-${row.key}`}>
                  <td>{row.label}</td>
                  <td>{row.current}</td>
                  <td>{row.previous}</td>
                  <td>
                    {row.delta === null ? '—' : (
                      <span className={good ? 'badge running' : 'badge error'}>
                        {pct(row.delta)}
                      </span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
}

interface SloTargets {
  p95: string;
  p99: string;
  errorRate: string;
}

const DEFAULT_SLO: SloTargets = { p95: '', p99: '', errorRate: '' };

function readSlo(storageKey: string): SloTargets {
  try {
    const raw = window.localStorage.getItem(`taas.slo.${storageKey}`);
    if (!raw) return DEFAULT_SLO;
    const parsed = JSON.parse(raw) as Partial<SloTargets>;
    return {
      p95: typeof parsed.p95 === 'string' ? parsed.p95 : '',
      p99: typeof parsed.p99 === 'string' ? parsed.p99 : '',
      errorRate: typeof parsed.errorRate === 'string' ? parsed.errorRate : '',
    };
  } catch {
    return DEFAULT_SLO;
  }
}

export function SloPanel({
  cards,
  storageKey,
  testId = 'observability-slo',
}: {
  cards: ObservabilityCard | null;
  storageKey: string;
  testId?: string;
}) {
  const { t } = useI18n();
  const [targets, setTargets] = useState<SloTargets>(() => readSlo(storageKey));
  useEffect(() => {
    setTargets(readSlo(storageKey));
  }, [storageKey]);

  const persist = (next: SloTargets) => {
    setTargets(next);
    try {
      window.localStorage.setItem(`taas.slo.${storageKey}`, JSON.stringify(next));
    } catch {
      // private mode: targets still apply until the page is closed
    }
  };

  const cur = cardNumbers(cards);
  const rows = [
    { key: 'p95', label: t('ops.slo.p95'), target: parseFloat(targets.p95), current: cur.p95, unit: 'ms' },
    { key: 'p99', label: t('ops.slo.p99'), target: parseFloat(targets.p99), current: cur.p99, unit: 'ms' },
    { key: 'errorRate', label: t('ops.slo.errorRate'), target: parseFloat(targets.errorRate), current: cur.errorRate, unit: '%' },
  ].filter((row) => Number.isFinite(row.target) && row.target > 0);

  return (
    <div className="panel" style={{ marginTop: 16 }} data-testid={testId}>
      <div className="toolbar" style={{ marginBottom: 8 }}>
        <span className="muted">{t('ops.slo.title')}</span>
        <span className="toolbar-spacer" />
        <span className="muted small">{t('ops.slo.hint')}</span>
      </div>
      <div className="toolbar" style={{ marginBottom: 8 }}>
        <label className="muted" htmlFor={`${testId}-p95`}>{t('ops.slo.p95Target')}</label>
        <input
          id={`${testId}-p95`}
          type="number"
          min={0}
          style={{ width: 90 }}
          data-testid={`${testId}-p95`}
          value={targets.p95}
          onChange={(e) => persist({ ...targets, p95: e.target.value })}
        />
        <label className="muted" htmlFor={`${testId}-p99`}>{t('ops.slo.p99Target')}</label>
        <input
          id={`${testId}-p99`}
          type="number"
          min={0}
          style={{ width: 90 }}
          data-testid={`${testId}-p99`}
          value={targets.p99}
          onChange={(e) => persist({ ...targets, p99: e.target.value })}
        />
        <label className="muted" htmlFor={`${testId}-error-rate`}>{t('ops.slo.errorTarget')}</label>
        <input
          id={`${testId}-error-rate`}
          type="number"
          min={0}
          step="0.01"
          style={{ width: 90 }}
          data-testid={`${testId}-error-rate`}
          value={targets.errorRate}
          onChange={(e) => persist({ ...targets, errorRate: e.target.value })}
        />
      </div>
      {rows.length === 0 ? (
        <p className="muted small" data-testid={`${testId}-none`}>{t('ops.slo.notSet')}</p>
      ) : (
        <table className="data" data-testid={`${testId}-table`}>
          <thead>
            <tr>
              <th>{t('ops.slo.metric')}</th>
              <th>{t('ops.slo.current')}</th>
              <th>{t('ops.slo.target')}</th>
              <th>{t('ops.slo.status')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const met = row.current <= row.target;
              return (
                <tr key={row.key} data-testid={`${testId}-row-${row.key}`}>
                  <td>{row.label}</td>
                  <td>{row.unit === '%' ? `${row.current.toFixed(2)}%` : `${row.current} ms`}</td>
                  <td>{row.unit === '%' ? `${row.target}%` : `${row.target} ms`}</td>
                  <td>
                    <span className={met ? 'badge running' : 'badge error'} data-testid={`${testId}-status-${row.key}`}>
                      {met ? t('ops.slo.met') : t('ops.slo.breached')}
                    </span>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
}

/** CapacityPanel summarizes observed load and serving capacity for a model. */
export function CapacityPanel({
  range,
  cards,
  series,
  services,
  modelId,
  testId = 'observability-capacity',
}: {
  range: OpsRange;
  cards: ObservabilityCard | null;
  series: ObservabilitySeriesPoint[];
  services: InferenceServiceSummary[];
  modelId?: string;
  testId?: string;
}) {
  const { t } = useI18n();
  const cur = cardNumbers(cards);
  const durationSeconds = Math.max(range.until - range.since, 1);
  const rpsAvg = cur.requests / durationSeconds;

  let peakRps = 0;
  let peakTokensPerSec = 0;
  let totalTokens = 0;
  let totalRequests = 0;
  let totalErrors = 0;
  for (let i = 0; i < series.length; i += 1) {
    const point = series[i];
    const next = series[i + 1];
    const bucketSeconds = next
      ? Math.max(parseInt(next.bucket, 10) - parseInt(point.bucket, 10), 1)
      : Math.max(parseInt(point.bucket, 10) - parseInt(series[i - 1]?.bucket || point.bucket, 10), 1);
    const requests = parseInt(point.requestCount || '0', 10) || 0;
    const errors = parseInt(point.errorCount || '0', 10) || 0;
    peakRps = Math.max(peakRps, requests / bucketSeconds);
    peakTokensPerSec = Math.max(peakTokensPerSec, parseInt(point.outputTokensPerSec || '0', 10) || 0);
    totalTokens += parseInt(point.outputTokensPerSec || '0', 10) || 0;
    totalRequests += requests;
    totalErrors += errors;
  }
  const tokAvg = series.length ? totalTokens / series.length : 0;
  const errorRate = totalRequests ? (totalErrors / totalRequests) * 100 : 0;
  const minReplicas = services.reduce((sum, s) => sum + (s.minReplicas || 0), 0);
  const maxReplicas = services.reduce((sum, s) => sum + (s.maxReplicas || 0), 0);
  const currentReplicas = services.reduce(
    (sum, s) => sum + (s.currentReplicas ?? s.replicas ?? 0),
    0,
  );
  const autoscaled = services.filter((s) => s.autoscalingEnabled).length;

  const filterServices = modelId
    ? services.filter((s) => s.modelId === modelId)
    : services;
  const scopedMin = modelId ? filterServices.reduce((sum, s) => sum + (s.minReplicas || 0), 0) : minReplicas;
  const scopedMax = modelId ? filterServices.reduce((sum, s) => sum + (s.maxReplicas || 0), 0) : maxReplicas;
  const scopedCurrent = modelId
    ? filterServices.reduce((sum, s) => sum + (s.currentReplicas ?? s.replicas ?? 0), 0)
    : currentReplicas;

  const items = [
    { key: 'avgRps', label: t('ops.capacity.avgRps'), value: rpsAvg.toFixed(2) },
    { key: 'peakRps', label: t('ops.capacity.peakRps'), value: peakRps.toFixed(2) },
    { key: 'avgTokSec', label: t('ops.capacity.avgTokSec'), value: tokAvg.toFixed(1) },
    { key: 'peakTokSec', label: t('ops.capacity.peakTokSec'), value: peakTokensPerSec.toFixed(1) },
    { key: 'errorRate', label: t('ops.capacity.errorRate'), value: `${errorRate.toFixed(2)}%` },
    { key: 'services', label: t('ops.capacity.services'), value: String(modelId ? filterServices.length : services.length) },
    { key: 'replicas', label: t('ops.capacity.replicas'), value: `${scopedCurrent} / ${scopedMin}–${scopedMax}` },
    { key: 'autoscaled', label: t('ops.capacity.autoscaled'), value: `${modelId ? filterServices.filter((s) => s.autoscalingEnabled).length : autoscaled}` },
  ];

  return (
    <div className="panel" style={{ marginTop: 16 }} data-testid={testId}>
      <h3 style={{ marginTop: 0 }}>{t('ops.capacity.title')}</h3>
      <div className="dashboard-cards">
        {items.map((item) => (
          <div className="dashboard-card" key={item.key} data-testid={`${testId}-${item.key}`}>
            <div className="label">{item.label}</div>
            <div className="value">{item.value}</div>
          </div>
        ))}
      </div>
      <p className="muted small" data-testid={`${testId}-hint`}>{t('ops.capacity.hint')}</p>
    </div>
  );
}

/** TopologyPanel shows the read-only key → model → service path. */
export function TopologyPanel({
  modelId,
  modelName,
  keys,
  services,
  testId = 'observability-topology',
}: {
  modelId: string;
  modelName: string;
  keys: ObservabilityKeyRow[];
  services: InferenceServiceSummary[];
  testId?: string;
}) {
  const { t } = useI18n();
  return (
    <div className="panel" style={{ marginTop: 16 }} data-testid={testId}>
      <h3 style={{ marginTop: 0 }}>{t('ops.topology.title')}</h3>
      <div className="toolbar" style={{ alignItems: 'flex-start', gap: 16 }} data-testid={`${testId}-columns`}>
        <div data-testid={`${testId}-keys`}>
          <div className="muted small">{t('ops.topology.keys')}</div>
          {keys.length === 0 ? <span className="muted">—</span> : keys.slice(0, 8).map((k) => (
            <div key={k.apiKeyId} className="mono">{k.apiKeyName || k.apiKeyId}</div>
          ))}
        </div>
        <div aria-hidden="true">→</div>
        <div data-testid={`${testId}-model`}>
          <div className="muted small">{t('ops.topology.model')}</div>
          <div>{modelName || modelId}</div>
          <div className="mono muted small">{modelId}</div>
        </div>
        <div aria-hidden="true">→</div>
        <div data-testid={`${testId}-services`}>
          <div className="muted small">{t('ops.topology.services')}</div>
          {services.length === 0 ? <span className="muted">—</span> : services.map((s) => (
            <div key={s.serviceId} style={{ marginBottom: 4 }}>
              <button
                type="button"
                className="link"
                data-testid={`${testId}-service-${s.serviceId}`}
                onClick={() => navigate(`/admin/inference-services/${s.serviceId}`)}
              >
                {s.name || s.serviceId}
              </button>
              {' · '}
              <button
                type="button"
                className="link"
                data-testid={`${testId}-logs-${s.serviceId}`}
                onClick={() => navigate(`/admin/services/${s.serviceId}/logs`)}
              >
                {t('ops.topology.logs')}
              </button>
              {' · '}
              <button
                type="button"
                className="link"
                data-testid={`${testId}-metrics-${s.serviceId}`}
                onClick={() => navigate(`/admin/services/${s.serviceId}/metrics`)}
              >
                {t('ops.topology.metrics')}
              </button>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

/** EventHistoryPanel lists recent incidents whose search matched a service. */
export function EventHistoryPanel({
  incidents,
  loading,
  testId = 'observability-events',
}: {
  incidents: Incident[];
  loading: boolean;
  testId?: string;
}) {
  const { t } = useI18n();
  return (
    <div className="panel" style={{ marginTop: 16 }} data-testid={testId}>
      <h3 style={{ marginTop: 0 }}>{t('ops.events.title')}</h3>
      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : incidents.length === 0 ? (
        <p className="muted" data-testid={`${testId}-empty`}>{t('ops.events.empty')}</p>
      ) : (
        <table className="data" data-testid={`${testId}-table`}>
          <thead>
            <tr>
              <th>{t('ops.events.target')}</th>
              <th>{t('ops.events.severity')}</th>
              <th>{t('ops.events.status')}</th>
              <th>{t('ops.events.started')}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {incidents.map((incident) => (
              <tr key={incident.incidentId} data-testid={`${testId}-row-${incident.incidentId}`}>
                <td>{incident.targetName || incident.targetType}</td>
                <td>{incident.severity}</td>
                <td>{incident.status}</td>
                <td>{incident.startedAt}</td>
                <td>
                  <button
                    type="button"
                    className="link"
                    data-testid={`${testId}-view-${incident.incidentId}`}
                    onClick={() => navigate(`/admin/faults/${incident.incidentId}`)}
                  >
                    {t('observability.view')}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  );
}
