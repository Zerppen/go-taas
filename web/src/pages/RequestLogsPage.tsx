// Admin Request Logs page: per-request metadata with URL-backed filters,
// full model/API-key options, drill-down and links into traces/errors.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { formatTime, requestLogStatusParam, type PageMeta, type RequestLog } from '../api';
import { navigate } from '../router';
import { Dialog, ErrorBanner, Pagination, StateBadge, usePolling } from '../components';
import OpsRangeControls from '../components/OpsRangeControls';
import { SavedViews } from '../components/SavedViews';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { offsetFromParam, useDebouncedValue } from '../url-state';
import { opsLink, useOpsOptions, useOpsRange } from '../ops';

interface ListResponse {
  response: { code: number; message: string };
  requestLogs: RequestLog[];
  pageMeta?: PageMeta;
}

const PAGE_SIZE = 20;

export default function RequestLogsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const { url, preset, since, until, range, setPreset, setCustom } = useOpsRange();
  const options = useOpsOptions(api, orgId);
  const statusFilter = url.get('status');
  const keyFilter = url.get('api_key_id');
  const modelFilter = url.get('model_id');
  const requestIdFilter = url.get('request_id');
  const offset = offsetFromParam(url.get('page.offset'), PAGE_SIZE);

  const [keyInput, setKeyInput] = useState(keyFilter);
  const [modelInput, setModelInput] = useState(modelFilter);
  const debouncedKey = useDebouncedValue(keyInput, 300);
  const debouncedModel = useDebouncedValue(modelInput, 300);
  const [logs, setLogs] = useState<RequestLog[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [detail, setDetail] = useState<RequestLog | null>(null);

  useEffect(() => setKeyInput(keyFilter), [keyFilter]);
  useEffect(() => setModelInput(modelFilter), [modelFilter]);

  useEffect(() => {
    if (debouncedKey !== keyFilter) {
      url.update({ api_key_id: debouncedKey || null, 'page.offset': null });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [debouncedKey]);
  useEffect(() => {
    if (debouncedModel !== modelFilter) {
      url.update({ model_id: debouncedModel || null, 'page.offset': null });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [debouncedModel]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
        'page.offset': String(offset),
        'page.limit': String(PAGE_SIZE),
      });
      const status = requestLogStatusParam(statusFilter);
      if (status) params.set('status', status);
      if (keyFilter) params.set('api_key_id', keyFilter);
      if (modelFilter) params.set('model_id', modelFilter);
      if (requestIdFilter) params.set('request_id', requestIdFilter);
      const data = await api.get<ListResponse>(
        `/api/v1/admin/metering/request-logs?${params.toString()}`,
        orgId,
      );
      setLogs(data.requestLogs || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('reqlogs.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, orgId, range.since, range.until, offset, statusFilter, keyFilter, modelFilter, requestIdFilter, t]);

  useEffect(() => {
    void load();
  }, [load]);

  usePolling(() => void load(), 60_000, true);

  return (
    <div>
      <div className="page-header">
        <div>
          <h1>{t('reqlogs.title')}</h1>
          <div className="subtitle">{t('reqlogs.subtitle')}</div>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}

      <OpsRangeControls
        preset={preset}
        since={since}
        until={until}
        labelPrefix="reqlogs"
        testIdPrefix="request-log"
        testId="request-log-filters"
        onPreset={setPreset}
        onCustom={setCustom}
      >
        <select
          data-testid="request-log-filter-status"
          value={statusFilter}
          onChange={(e) => url.update({ status: e.target.value || null, 'page.offset': null })}
        >
          <option value="">{t('common.allStatuses')}</option>
          <option value="success">{t('reqlogs.filterSuccess')}</option>
          <option value="error">{t('reqlogs.filterError')}</option>
          <option value="streaming">{t('reqlogs.filterStreaming')}</option>
        </select>
        <input
          list="request-log-key-options"
          data-testid="request-log-filter-key"
          placeholder={t('reqlogs.placeholderApiKey')}
          value={keyInput}
          onChange={(e) => setKeyInput(e.target.value)}
        />
        <datalist id="request-log-key-options">
          {options.keys.map((k) => (
            <option key={k.keyId} value={k.keyId}>{k.name}</option>
          ))}
        </datalist>
        <input
          list="request-log-model-options"
          data-testid="request-log-filter-model"
          placeholder={t('reqlogs.placeholderModel')}
          value={modelInput}
          onChange={(e) => setModelInput(e.target.value)}
        />
        <datalist id="request-log-model-options">
          {options.models.map((m) => (
            <option key={m.modelId} value={m.modelId}>{m.name}</option>
          ))}
        </datalist>
      </OpsRangeControls>

      <div className="toolbar" style={{ marginBottom: 14 }} data-testid="request-log-investigate">
        <span className="muted">{t('ops.investigate.title')}</span>
        <button
          className="secondary"
          data-testid="request-log-open-traces"
          onClick={() => navigate(opsLink('/admin/traces', range, {
            model_id: modelFilter || null,
            api_key_id: keyFilter || null,
            status: statusFilter || null,
          }))}
        >
          {t('traces.title')}
        </button>
        <button
          className="secondary"
          data-testid="request-log-open-errors"
          onClick={() => navigate(opsLink('/admin/errors', range, { model_id: modelFilter || null }))}
        >
          {t('errors.title')}
        </button>
        <button
          className="secondary"
          data-testid="request-log-open-observability"
          onClick={() => navigate(opsLink('/admin/observability', range, { model_id: modelFilter || null }))}
        >
          {t('observability.title')}
        </button>
        <span className="toolbar-spacer" />
        <SavedViews storageKey="request-logs" testId="request-log-saved-views" />
      </div>

      <div className="panel">
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : logs.length === 0 ? (
          <div className="empty-state" data-testid="request-logs-empty">
            {t('reqlogs.empty')}
          </div>
        ) : (
          <table className="data" data-testid="request-logs-table">
            <thead>
              <tr>
                <th>{t('reqlogs.colTime')}</th>
                <th>{t('reqlogs.colRequest')}</th>
                <th>{t('reqlogs.colKey')}</th>
                <th>{t('reqlogs.colModel')}</th>
                <th>{t('reqlogs.colTokens')}</th>
                <th>{t('reqlogs.colLatency')}</th>
                <th>{t('reqlogs.colStatus')}</th>
                <th>{t('common.actions')}</th>
              </tr>
            </thead>
            <tbody>
              {logs.map((log) => (
                <tr key={log.requestLogId} data-testid={`request-log-row-${log.requestLogId}`}>
                  <td>{formatTime(log.createdAt)}</td>
                  <td className="mono">
                    <a
                      href={`/admin/traces/${encodeURIComponent(log.requestId)}`}
                      onClick={(e) => {
                        e.preventDefault();
                        navigate(`/admin/traces/${encodeURIComponent(log.requestId)}`);
                      }}
                    >
                      {log.requestId}
                    </a>
                  </td>
                  <td className="mono">{log.apiKeyId}</td>
                  <td className="mono">{log.modelId}</td>
                  <td>
                    {log.promptTokens} / {log.completionTokens}
                  </td>
                  <td>{t('reqlogs.latencyMs', { latencyMs: log.latencyMs })}</td>
                  <td>
                    <StateBadge state={log.status} />
                  </td>
                  <td>
                    <button
                      className="link"
                      data-testid={`request-log-detail-${log.requestLogId}`}
                      onClick={() => setDetail(log)}
                    >
                      {t('common.detail')}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
        {total > PAGE_SIZE && (
          <Pagination
            offset={offset}
            limit={PAGE_SIZE}
            total={total}
            onPageChange={(next) => url.update({ 'page.offset': next > 0 ? String(next) : null })}
          />
        )}
      </div>

      {detail && (
        <Dialog title={t('reqlogs.detailTitle')} onClose={() => setDetail(null)}>
          <div className="detail-grid">
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldRequestId')}</div>
              <div className="value mono">{detail.requestId}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldStatus')}</div>
              <div className="value">
                <StateBadge state={detail.status} />
              </div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldModel')}</div>
              <div className="value mono">{detail.modelId}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldService')}</div>
              <div className="value mono">{detail.serviceId || '—'}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldApiKey')}</div>
              <div className="value mono">{detail.apiKeyId}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldLatency')}</div>
              <div className="value">{t('reqlogs.latencyMs', { latencyMs: detail.latencyMs })}</div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldTokens')}</div>
              <div className="value">
                {t('reqlogs.tokensText', {
                  in: detail.promptTokens,
                  out: detail.completionTokens,
                  cached: detail.cachedTokens,
                  reasoning: detail.reasoningTokens,
                })}
              </div>
            </div>
            <div className="detail-item">
              <div className="label">{t('reqlogs.fieldCreated')}</div>
              <div className="value">{formatTime(detail.createdAt)}</div>
            </div>
            {detail.error && (
              <div className="detail-item">
                <div className="label">{t('reqlogs.fieldError')}</div>
                <div className="value">{detail.error}</div>
              </div>
            )}
          </div>
        </Dialog>
      )}
    </div>
  );
}
