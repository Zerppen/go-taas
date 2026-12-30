// Admin Traces page (feature #27): the fleet-wide trace explorer —
// request-id lookup, filters (time range, model, API key, status), a
// trace table, and drill-down to the per-trace detail. Admin surface:
// route /admin/traces, API /api/v1/admin/traces.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { ErrorBanner, Pagination } from '../components';
import OpsRangeControls from '../components/OpsRangeControls';
import { SavedViews } from '../components/SavedViews';
import { offsetFromParam } from '../url-state';
import { opsLink, useOpsOptions, useOpsRange } from '../ops';
import { formatTime, type ListTracesResponse } from '../api';

const PAGE_SIZE = 20;

export default function TracesPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const { url, preset, since, until, range, setPreset, setCustom } = useOpsRange();
  const options = useOpsOptions(api, orgId);
  const modelFilter = url.get('model_id');
  const keyFilter = url.get('api_key_id');
  const statusFilter = url.get('status');
  const offset = offsetFromParam(url.get('page.offset'), PAGE_SIZE);
  const [lookupId, setLookupId] = useState('');
  const [lookupNotFound, setLookupNotFound] = useState('');
  const [data, setData] = useState<ListTracesResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [stale, setStale] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    setLookupNotFound('');
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
      });
      if (modelFilter) params.set('model_id', modelFilter);
      if (keyFilter) params.set('api_key_id', keyFilter);
      if (statusFilter) params.set('status', statusFilter);
      const next = await api.get<ListTracesResponse>(
        `/api/v1/admin/traces?${params.toString()}`,
        orgId,
      );
      setData(next);
      setStale(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('traces.loadFailed'));
      setStale(true);
    } finally {
      setLoading(false);
    }
  }, [api, orgId, range.since, range.until, modelFilter, keyFilter, statusFilter, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const doLookup = async () => {
    const id = lookupId.trim();
    if (!id) return;
    setLoading(true);
    setError('');
    setLookupNotFound('');
    try {
      const params = new URLSearchParams({ request_id: id });
      const next = await api.get<ListTracesResponse>(
        `/api/v1/admin/traces?${params.toString()}`,
        orgId,
      );
      if (next.traces && next.traces.length > 0) {
        navigate(`/admin/traces/${next.traces[0].traceId}`);
      } else {
        setLookupNotFound(id);
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : t('traces.loadFailed'));
    } finally {
      setLoading(false);
    }
  };

  const traces = data?.traces || [];
  const pageRows = traces.slice(offset, offset + PAGE_SIZE);

  return (
    <div data-testid="traces-page">
      <div className="page-header">
        <div>
          <h1>{t('traces.title')}</h1>
          <div className="subtitle">{t('traces.subtitle')}</div>
        </div>
        <button
          className="secondary"
          data-testid="traces-refresh"
          disabled={loading}
          onClick={() => void load()}
        >
          {t('traces.refresh')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      {stale && data && (
        <div className="error-banner" data-testid="traces-stale-banner">
          {t('traces.staleData')}
        </div>
      )}
      {lookupNotFound && (
        <div className="error-banner" data-testid="traces-lookup-notfound">
          {t('traces.lookupNotFound', { id: lookupNotFound })}
        </div>
      )}

      <div className="toolbar" style={{ marginBottom: 14 }} data-testid="traces-lookup">
        <input
          type="text"
          placeholder={t('traces.lookupPlaceholder')}
          data-testid="traces-lookup-input"
          value={lookupId}
          onChange={(e) => setLookupId(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') void doLookup();
          }}
        />
        <button
          className="primary"
          data-testid="traces-lookup-button"
          disabled={loading || !lookupId.trim()}
          onClick={() => void doLookup()}
        >
          {t('traces.lookup')}
        </button>
      </div>

      <OpsRangeControls
        preset={preset}
        since={since}
        until={until}
        labelPrefix="traces"
        testIdPrefix="traces"
        testId="traces-filter-range"
        onPreset={setPreset}
        onCustom={setCustom}
      >
        <span className="toolbar-spacer" />
        <select
          data-testid="traces-filter-model"
          value={modelFilter}
          onChange={(e) => url.update({ model_id: e.target.value || null, 'page.offset': null })}
        >
          <option value="">{t('traces.allModels')}</option>
          {options.models.map((m) => (
            <option key={m.modelId} value={m.modelId}>
              {m.name || m.modelId}
            </option>
          ))}
        </select>
        <select
          data-testid="traces-filter-key"
          value={keyFilter}
          onChange={(e) => url.update({ api_key_id: e.target.value || null, 'page.offset': null })}
        >
          <option value="">{t('traces.allKeys')}</option>
          {options.keys.map((k) => (
            <option key={k.keyId} value={k.keyId}>
              {k.name || k.keyId}
            </option>
          ))}
        </select>
        <select
          data-testid="traces-filter-status"
          value={statusFilter}
          onChange={(e) => url.update({ status: e.target.value || null, 'page.offset': null })}
        >
          <option value="">{t('traces.allStatus')}</option>
          <option value="success">{t('traces.statusSuccess')}</option>
          <option value="error">{t('traces.statusError')}</option>
        </select>
      </OpsRangeControls>

      <div className="toolbar" style={{ marginBottom: 14 }}>
        <span className="toolbar-spacer" />
        <SavedViews storageKey="traces" testId="traces-saved-views" />
      </div>

      <div className="panel">
        {traces.length === 0 ? (
          <p className="muted" data-testid="traces-empty">
            {t('traces.empty')}
          </p>
        ) : (
          <>
            <table className="data" data-testid="traces-table">
              <thead>
                <tr>
                  <th>{t('traces.colTraceId')}</th>
                  <th>{t('traces.colTime')}</th>
                  <th>{t('traces.colModel')}</th>
                  <th>{t('traces.colKey')}</th>
                  <th>{t('traces.colStatus')}</th>
                  <th>{t('traces.colTotal')}</th>
                  <th>{t('traces.colTTFT')}</th>
                  <th>{t('traces.colGeneration')}</th>
                  <th>{t('traces.colError')}</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {pageRows.map((tr) => (
                  <tr key={tr.traceId} data-testid={`traces-row-${tr.traceId}`}>
                    <td>
                      <a
                        href={`/admin/traces/${tr.traceId}`}
                        onClick={(e) => {
                          e.preventDefault();
                          navigate(`/admin/traces/${tr.traceId}`);
                        }}
                      >
                        {tr.traceId}
                      </a>
                    </td>
                    <td>{formatTime(tr.createdAt)}</td>
                    <td>{tr.modelName || tr.modelId}</td>
                    <td>{tr.apiKeyName || tr.apiKeyId}</td>
                    <td>
                      <span className={`status-badge ${tr.status}`}>{tEnum('state', tr.status)}</span>
                    </td>
                    <td>{tr.totalLatencyMs} ms</td>
                    <td>{tr.ttftMs} ms</td>
                    <td>{tr.generationMs} ms</td>
                    <td className="muted">{tr.error}</td>
                    <td>
                      <button
                        className="link"
                        data-testid={`traces-view-${tr.traceId}`}
                        onClick={() => navigate(`/admin/traces/${tr.traceId}`)}
                      >
                        {t('traces.view')}
                      </button>
                      {' / '}
                      <button
                        className="link"
                        data-testid={`traces-request-log-${tr.traceId}`}
                        onClick={() => navigate(opsLink('/admin/request-logs', range, {
                          request_id: tr.traceId,
                          model_id: tr.modelId,
                          api_key_id: tr.apiKeyId,
                        }))}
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
              total={traces.length}
              onPageChange={(next) => url.update({ 'page.offset': next > 0 ? String(next) : null })}
            />
          </>
        )}
      </div>
    </div>
  );
}
