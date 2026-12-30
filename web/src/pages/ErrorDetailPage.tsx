// Admin Error Detail page (feature #31): a single error code's analysis
// — summary cards and an inline-SVG error-rate trend chart with a metric
// switcher. Admin surface: route /admin/errors/:errorCode, API
// /api/v1/admin/errors/{error_code}.

import { useCallback, useEffect, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { BackLink, ErrorBanner } from '../components';
import OpsRangeControls from '../components/OpsRangeControls';
import ErrorChart, { type ErrorMetric } from '../components/ErrorChart';
import ErrorCards from '../components/ErrorCards';
import { useOpsRange } from '../ops';
import { type GetErrorAnalysisResponse } from '../api';

export default function ErrorDetailPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const errorCode = window.location.pathname.split('/').pop() || '';
  const { preset, since, until, range, setPreset, setCustom } = useOpsRange();
  const [metric, setMetric] = useState<ErrorMetric>('errorCount');
  const [data, setData] = useState<GetErrorAnalysisResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notFound, setNotFound] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    setNotFound(false);
    try {
      const params = new URLSearchParams({
        since: String(range.since),
        until: String(range.until),
      });
      const next = await api.get<GetErrorAnalysisResponse>(
        `/api/v1/admin/errors/${errorCode}?${params.toString()}`,
        orgId,
      );
      setData(next);
    } catch (e) {
      const code = e && (e as { code?: number }).code;
      if (code === 11501) {
        setNotFound(true);
      } else {
        setError(e instanceof Error ? e.message : t('errors.loadFailed'));
      }
    } finally {
      setLoading(false);
    }
  }, [api, orgId, errorCode, range.since, range.until, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const cards = data?.cards || null;
  const series = data?.series || [];

  const dataThrough = cards ? parseInt(cards.dataThrough || '0', 10) : 0;
  const pending = dataThrough > 0 && range.until > dataThrough + 3600;

  if (notFound) {
    return (
      <div data-testid="error-detail-notfound">
        <BackLink to="/admin/errors" label={t('errors.backOverview')} />
        <div className="empty-state">{t('errors.notFound')}</div>
      </div>
    );
  }

  return (
    <div data-testid="error-detail-page">
      <BackLink to="/admin/errors" label={t('errors.backOverview')} />
      <div className="page-header">
        <div>
          <h1>{t('errors.detailTitle')}</h1>
          <div className="subtitle mono">{errorCode}</div>
        </div>
        <button
          className="secondary"
          data-testid="error-detail-refresh"
          disabled={loading}
          onClick={() => void load()}
        >
          {t('errors.refresh')}
        </button>
      </div>

      {error && <ErrorBanner message={error} />}
      {pending && (
        <div className="pending-badge" data-testid="error-detail-pending-badge">
          {t('errors.pending')}
        </div>
      )}

      <OpsRangeControls
        preset={preset}
        since={since}
        until={until}
        labelPrefix="errors"
        testIdPrefix="error-detail"
        testId="error-detail-filter-range"
        onPreset={setPreset}
        onCustom={setCustom}
      />

      {cards && <ErrorCards cards={cards} />}

      <div className="panel" style={{ marginTop: 16 }}>
        <div className="toolbar" style={{ marginBottom: 8 }}>
          <span className="muted">{t('errors.chartTitle')}</span>
          <span className="toolbar-spacer" />
          <div data-testid="error-detail-metric-toggle">
            {(['errorCount', 'errorRate'] as ErrorMetric[]).map((m) => (
              <button
                key={m}
                className={metric === m ? '' : 'secondary'}
                data-testid={`error-detail-metric-${m}`}
                disabled={loading}
                onClick={() => setMetric(m)}
              >
                {t(`errors.metric.${m}`)}
              </button>
            ))}
          </div>
        </div>
        <ErrorChart series={series} metric={metric} />
      </div>
    </div>
  );
}