// Admin Billing Reports page (feature-25): fleet-wide report builder,
// report history with CSV download, and scheduled reports with a run
// history. Admin surface: route /admin/billing/reports, API prefix
// /api/v1/admin/billing/reports/*. Implements
// docs/design/billing-reports.md §5.1 and docs/architecture/billing-reports.md
// §6.5.

import { useCallback, useEffect, useState } from 'react';
import {
  api,
  formatTime,
  type CreateReportResponse,
  type CreateScheduleResponse,
  type DownloadReportResponse,
  type GetReportResponse,
  type ListReportsResponse,
  type ListScheduleRunsResponse,
  type ListSchedulesResponse,
  type OrganizationSummary,
  type Report,
  type ReportSchedule,
} from '../api';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { Dialog, ErrorBanner, PageHeader, Pagination, RowActionsMenu, StateBadge, Toast, usePolling } from '../components';

const PAGE_SIZE = 20;
const RANGE_PRESETS = [
  { id: '24h', labelKey: 'reports.range24h', hours: 24 },
  { id: '7d', labelKey: 'reports.range7d', hours: 7 * 24 },
  { id: '30d', labelKey: 'reports.range30d', hours: 30 * 24 },
  { id: '90d', labelKey: 'reports.range90d', hours: 90 * 24 },
  { id: 'custom', labelKey: 'reports.rangeCustom', hours: 0 },
];

const DIMENSIONS = [
  { id: 'organization', labelKey: 'reports.dimOrganization' },
  { id: 'api_key', labelKey: 'reports.dimApiKey' },
  { id: 'model', labelKey: 'reports.dimModel' },
];

const GRANULARITIES = [
  { id: 'daily', labelKey: 'reports.granDaily' },
  { id: 'hourly', labelKey: 'reports.granHourly' },
];

const FREQUENCIES = [
  { id: 'daily', labelKey: 'reports.freqDaily' },
  { id: 'weekly', labelKey: 'reports.freqWeekly' },
  { id: 'monthly', labelKey: 'reports.freqMonthly' },
];

const RELATIVE_RANGES = [
  { id: 'last_7_days', labelKey: 'reports.relLast7Days' },
  { id: 'last_30_days', labelKey: 'reports.relLast30Days' },
  { id: 'last_month', labelKey: 'reports.relLastMonth' },
];

const TIMEZONES = ['UTC', 'Asia/Shanghai', 'America/New_York', 'Europe/London', 'Asia/Tokyo'];

// rangeFor resolves the since/until unix seconds for the selected preset.
function rangeFor(preset: string, customSince: string, customUntil: string): { since: number; until: number } {
  const now = Math.floor(Date.now() / 1000);
  if (preset === 'custom') {
    const until = customUntil ? Math.floor(new Date(customUntil).getTime() / 1000) : now;
    const since = customSince
      ? Math.floor(new Date(customSince).getTime() / 1000)
      : until - 24 * 3600;
    return { since, until };
  }
  const hours = RANGE_PRESETS.find((p) => p.id === preset)?.hours || 24;
  return { since: now - hours * 3600, until: now };
}

// downloadCSV triggers a browser download of the report CSV.
function downloadCSV(csv: string, filename: string) {
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

// normalizeReportEnum strips a proto enum prefix so both the canonical
// lowercase wire value (model) and the enum name (REPORT_DIMENSION_MODEL)
// map to the same lookup key.
function normalizeReportEnum(value: string, prefix: string): string {
  const upper = value.toUpperCase();
  const full = `${prefix}_`;
  const bare = upper.startsWith(full) ? value.slice(full.length) : value;
  return bare.toLowerCase();
}

// dimensionLabel maps a wire dimension to a display label.
function dimensionLabel(d: string, t: (k: string) => string): string {
  switch (normalizeReportEnum(d, 'REPORT_DIMENSION')) {
    case 'organization':
      return t('reports.dimOrganization');
    case 'api_key':
      return t('reports.dimApiKey');
    case 'model':
      return t('reports.dimModel');
    default:
      return d;
  }
}

// granularityLabel maps a wire granularity to a display label.
function granularityLabel(g: string, t: (k: string) => string): string {
  switch (normalizeReportEnum(g, 'REPORT_GRANULARITY')) {
    case 'daily':
      return t('reports.granDaily');
    case 'hourly':
      return t('reports.granHourly');
    default:
      return g;
  }
}

// frequencyLabel maps a schedule frequency to a display label.
function frequencyLabel(f: string, t: (k: string) => string): string {
  switch (normalizeReportEnum(f, 'REPORT_FREQUENCY')) {
    case 'daily':
      return t('reports.freqDaily');
    case 'weekly':
      return t('reports.freqWeekly');
    case 'monthly':
      return t('reports.freqMonthly');
    default:
      return f;
  }
}

// relativeRangeLabel maps a schedule relative range to a display label.
function relativeRangeLabel(range: string, t: (k: string) => string): string {
  switch (normalizeReportEnum(range, 'RELATIVE_RANGE')) {
    case 'last_7_days':
      return t('reports.relLast7Days');
    case 'last_30_days':
      return t('reports.relLast30Days');
    case 'last_month':
      return t('reports.relLastMonth');
    default:
      return range;
  }
}

// rangeLabel renders a report's since/until as a compact range string.
function rangeLabel(r: Report): string {
  const since = parseInt(r.since || '0', 10);
  const until = parseInt(r.until || '0', 10);
  if (!since || !until) return '—';
  return `${new Date(since * 1000).toLocaleDateString()} – ${new Date(until * 1000).toLocaleDateString()}`;
}

export default function BillingReportsPage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [tab, setTab] = useState<'reports' | 'schedules'>('reports');
  const [notice, setNotice] = useState('');
  // Full organization directory for the report/schedule org pickers.
  const [organizations, setOrganizations] = useState<OrganizationSummary[]>([]);

  useEffect(() => {
    let active = true;
    api
      .get<{ organizations?: OrganizationSummary[] }>(
        '/api/v1/admin/tenancy/organizations?page.limit=100',
        orgId,
      )
      .then((data) => {
        if (active) setOrganizations(data.organizations || []);
      })
      .catch(() => {
        // The current organization remains selectable when the directory fails.
      });
    return () => {
      active = false;
    };
  }, [orgId]);

  // Reports state.
  const [reports, setReports] = useState<Report[]>([]);
  const [reportsTotal, setReportsTotal] = useState(0);
  const [reportsOffset, setReportsOffset] = useState(0);
  const [reportsLoading, setReportsLoading] = useState(true);
  const [reportsError, setReportsError] = useState('');
  const [lastUpdated, setLastUpdated] = useState<number | null>(null);
  const [detailReport, setDetailReport] = useState<Report | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState('');

  // Report builder state.
  const [builderOpen, setBuilderOpen] = useState(true);
  const [reportName, setReportName] = useState('');
  const [reportDimension, setReportDimension] = useState('model');
  const [reportOrg, setReportOrg] = useState('');
  const [reportPreset, setReportPreset] = useState('30d');
  const [reportCustomSince, setReportCustomSince] = useState('');
  const [reportCustomUntil, setReportCustomUntil] = useState('');
  const [reportGranularity, setReportGranularity] = useState('daily');
  const [reportTimezone, setReportTimezone] = useState('UTC');
  const [generating, setGenerating] = useState(false);
  const [generatingId, setGeneratingId] = useState<string | null>(null);

  // Schedules state.
  const [schedules, setSchedules] = useState<ReportSchedule[]>([]);
  const [schedulesTotal, setSchedulesTotal] = useState(0);
  const [schedulesOffset, setSchedulesOffset] = useState(0);
  const [schedulesLoading, setSchedulesLoading] = useState(true);
  const [schedulesError, setSchedulesError] = useState('');

  // Schedule builder state.
  const [scheduleName, setScheduleName] = useState('');
  const [scheduleDimension, setScheduleDimension] = useState('model');
  const [scheduleOrg, setScheduleOrg] = useState('');
  const [scheduleRelativeRange, setScheduleRelativeRange] = useState('last_7_days');
  const [scheduleGranularity, setScheduleGranularity] = useState('daily');
  const [scheduleFrequency, setScheduleFrequency] = useState('weekly');
  const [scheduleTimezone, setScheduleTimezone] = useState('UTC');
  const [creatingSchedule, setCreatingSchedule] = useState(false);
  const [editingScheduleId, setEditingScheduleId] = useState<string | null>(null);

  // Runs drawer state.
  const [runsSchedule, setRunsSchedule] = useState<ReportSchedule | null>(null);
  const [runs, setRuns] = useState<Report[]>([]);
  const [runsLoading, setRunsLoading] = useState(false);
  const [runsError, setRunsError] = useState('');

  // Delete confirmation state.
  const [deleteTarget, setDeleteTarget] = useState<ReportSchedule | null>(null);
  const [deleting, setDeleting] = useState(false);

  const loadReports = useCallback(
    async (offset: number) => {
      setReportsLoading(true);
      setReportsError('');
      try {
        const params = new URLSearchParams({ 'page.offset': String(offset), 'page.limit': String(PAGE_SIZE) });
        const data = await api.get<ListReportsResponse>(`/api/v1/admin/billing/reports?${params}`, orgId);
        setReports(data.reports || []);
        setReportsTotal(parseInt(data.pageMeta?.total || '0', 10));
        setLastUpdated(Date.now());
      } catch (e) {
        setReportsError(e instanceof Error ? e.message : t('reports.loadFailed'));
      } finally {
        setReportsLoading(false);
      }
    },
    [orgId, t],
  );

  const loadSchedules = useCallback(
    async (offset: number) => {
      setSchedulesLoading(true);
      setSchedulesError('');
      try {
        const params = new URLSearchParams({ 'page.offset': String(offset), 'page.limit': String(PAGE_SIZE) });
        const data = await api.get<ListSchedulesResponse>(`/api/v1/admin/billing/reports/schedules?${params}`, orgId);
        setSchedules(data.schedules || []);
        setSchedulesTotal(parseInt(data.pageMeta?.total || '0', 10));
      } catch (e) {
        setSchedulesError(e instanceof Error ? e.message : t('reports.schedulesLoadFailed'));
      } finally {
        setSchedulesLoading(false);
      }
    },
    [orgId, t],
  );

  useEffect(() => {
    void loadReports(0);
    void loadSchedules(0);
  }, [loadReports, loadSchedules]);

  // Poll a generating report until it is ready or failed.
  const pollGenerating = useCallback(() => {
    if (!generatingId) return;
    api
      .get<GetReportResponse>(`/api/v1/admin/billing/reports/${generatingId}`, orgId)
      .then((data) => {
        const status = data.report?.status;
        if (status === 'ready' || status === 'failed') {
          setGeneratingId(null);
          setGenerating(false);
          void loadReports(reportsOffset);
        }
      })
      .catch(() => {
        // Keep polling; a transient failure is not terminal.
      });
  }, [generatingId, orgId, loadReports, reportsOffset]);

  usePolling(pollGenerating, 3000, generatingId !== null);

  const generate = async () => {
    if (!reportName.trim()) {
      setReportsError(t('reports.nameRequired'));
      return;
    }
    const range = rangeFor(reportPreset, reportCustomSince, reportCustomUntil);
    if (range.since > range.until) {
      setReportsError(t('reports.rangeInvalid'));
      return;
    }
    const name = reportName.trim();
    setGenerating(true);
    setReportsError('');
    try {
      const body: Record<string, unknown> = {
        name,
        dimension: `REPORT_DIMENSION_${reportDimension.toUpperCase()}`,
        since: range.since,
        until: range.until,
        granularity: `REPORT_GRANULARITY_${reportGranularity.toUpperCase()}`,
        timezone: reportTimezone,
      };
      if (reportOrg) body.organizationId = reportOrg;
      const data = await api.post<CreateReportResponse>('/api/v1/admin/billing/reports', orgId, body);
      setGeneratingId(data.report.reportId);
      setReportName('');
      setBuilderOpen(false);
      setNotice(t('reports.generateSuccess', { name }));
      void loadReports(0);
    } catch (e) {
      setReportsError(e instanceof Error ? e.message : t('reports.generateFailed'));
      setGenerating(false);
    }
  };

  const download = async (reportId: string, name: string) => {
    try {
      const data = await api.get<DownloadReportResponse>(
        `/api/v1/admin/billing/reports/${reportId}/download`,
        orgId,
      );
      downloadCSV(data.csv, data.filename || `billing-report-${reportId}.csv`);
      setNotice(t('reports.downloadSuccess', { name }));
    } catch (e) {
      setReportsError(e instanceof Error ? e.message : t('reports.downloadFailed'));
    }
  };

  // openReport shows the row's data immediately, then refreshes it from
  // GetReport so the detail drawer reflects the latest status and row count.
  const openReport = async (report: Report) => {
    setDetailReport(report);
    setDetailError('');
    setDetailLoading(true);
    try {
      const data = await api.get<GetReportResponse>(
        `/api/v1/admin/billing/reports/${report.reportId}`,
        orgId,
      );
      setDetailReport(data.report);
    } catch (e) {
      setDetailError(e instanceof Error ? e.message : t('reports.detailLoadFailed'));
    } finally {
      setDetailLoading(false);
    }
  };

  const submitSchedule = async () => {
    if (!scheduleName.trim()) {
      setSchedulesError(t('reports.nameRequired'));
      return;
    }
    const name = scheduleName.trim();
    setCreatingSchedule(true);
    setSchedulesError('');
    try {
      const body: Record<string, unknown> = {
        name,
        dimension: `REPORT_DIMENSION_${scheduleDimension.toUpperCase()}`,
        relativeRange: `RELATIVE_RANGE_${scheduleRelativeRange.toUpperCase()}`,
        granularity: `REPORT_GRANULARITY_${scheduleGranularity.toUpperCase()}`,
        frequency: `REPORT_FREQUENCY_${scheduleFrequency.toUpperCase()}`,
        timezone: scheduleTimezone,
      };
      if (scheduleOrg) body.organizationId = scheduleOrg;
      if (editingScheduleId) {
        // FR3.3: only name, frequency and relative range are mutable.
        await api.patch(`/api/v1/admin/billing/reports/schedules/${editingScheduleId}`, orgId, {
          name,
          frequency: body.frequency,
          relativeRange: body.relativeRange,
        });
        setNotice(t('reports.scheduleUpdateSuccess', { name }));
        setEditingScheduleId(null);
      } else {
        await api.post<CreateScheduleResponse>('/api/v1/admin/billing/reports/schedules', orgId, body);
        setNotice(t('reports.scheduleCreateSuccess', { name }));
      }
      setScheduleName('');
      void loadSchedules(0);
    } catch (e) {
      setSchedulesError(
        e instanceof Error
          ? e.message
          : t(editingScheduleId ? 'reports.scheduleUpdateFailed' : 'reports.scheduleCreateFailed'),
      );
    } finally {
      setCreatingSchedule(false);
    }
  };

  const cancelScheduleEdit = () => {
    setEditingScheduleId(null);
    setScheduleName('');
    setScheduleRelativeRange('last_7_days');
    setScheduleFrequency('weekly');
  };

  const openRuns = async (schedule: ReportSchedule) => {
    setRunsSchedule(schedule);
    setRuns([]);
    setRunsError('');
    setRunsLoading(true);
    try {
      const data = await api.get<ListScheduleRunsResponse>(
        `/api/v1/admin/billing/reports/schedules/${schedule.scheduleId}/runs?page.limit=100`,
        orgId,
      );
      setRuns(data.runs || []);
    } catch (e) {
      setRunsError(e instanceof Error ? e.message : t('reports.runsLoadFailed'));
    } finally {
      setRunsLoading(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    setSchedulesError('');
    try {
      await api.del(`/api/v1/admin/billing/reports/schedules/${deleteTarget.scheduleId}`, orgId);
      setNotice(t('reports.scheduleDeleteSuccess', { name: deleteTarget.name }));
      setDeleteTarget(null);
      void loadSchedules(0);
    } catch (e) {
      setSchedulesError(e instanceof Error ? e.message : t('reports.scheduleDeleteFailed'));
    } finally {
      setDeleting(false);
    }
  };

  const editSchedule = (schedule: ReportSchedule) => {
    // The API serializes proto enums by name (REPORT_DIMENSION_MODEL); the
    // builder's radios hold the canonical short values.
    setScheduleName(schedule.name);
    setScheduleDimension(normalizeReportEnum(schedule.dimension, 'REPORT_DIMENSION'));
    setScheduleRelativeRange(normalizeReportEnum(schedule.relativeRange, 'RELATIVE_RANGE'));
    setScheduleGranularity(normalizeReportEnum(schedule.granularity, 'REPORT_GRANULARITY'));
    setScheduleFrequency(normalizeReportEnum(schedule.frequency, 'REPORT_FREQUENCY'));
    setScheduleTimezone(schedule.timezone);
    setEditingScheduleId(schedule.scheduleId);
    setTab('schedules');
  };

  // Current-org option is retained even when the directory omitted it.
  const organizationOptions = organizations.map((org) => ({
    id: org.organizationId,
    label: org.displayName ? `${org.displayName} — ${org.organizationId}` : org.organizationId,
  }));
  if (orgId && !organizationOptions.some((org) => org.id === orgId)) {
    organizationOptions.unshift({ id: orgId, label: orgId });
  }

  return (
    <div className="page" data-testid="billing-reports-page">
      <PageHeader
        title={t('reports.title')}
        subtitle={t('reports.subtitle')}
        actions={(
          <button className="primary" data-testid="new-report" onClick={() => setBuilderOpen(true)}>
            {t('reports.newReport')}
          </button>
        )}
      />

      <Toast message={notice} onDismiss={() => setNotice('')} testId="reports-toast" />

      <div className="segmented" data-testid="reports-tabs">
        <button
          className={tab === 'reports' ? 'active' : ''}
          data-testid="reports-tab"
          onClick={() => setTab('reports')}
        >
          {t('reports.tabReports')}
        </button>
        <button
          className={tab === 'schedules' ? 'active' : ''}
          data-testid="schedules-tab"
          onClick={() => setTab('schedules')}
        >
          {t('reports.tabSchedules')}
        </button>
      </div>

      {tab === 'reports' && (
        <>
          {builderOpen && (
            <div className="panel" data-testid="report-builder">
              <div className="panel-header">
                <h2>{t('reports.builderTitle')}</h2>
              </div>
              <div className="form-row">
                <label>{t('reports.fieldName')}</label>
                <input
                  data-testid="report-name"
                  value={reportName}
                  onChange={(e) => setReportName(e.target.value)}
                  placeholder={t('reports.fieldName')}
                />
              </div>
              <div className="form-row">
                <label>{t('reports.fieldDimension')}</label>
                <div className="radio-group">
                  {DIMENSIONS.map((d) => (
                    <label key={d.id} className="radio">
                      <input
                        type="radio"
                        name="report-dimension"
                        data-testid={`report-dimension-${d.id}`}
                        checked={reportDimension === d.id}
                        onChange={() => setReportDimension(d.id)}
                      />
                      {t(d.labelKey)}
                    </label>
                  ))}
                </div>
              </div>
              <div className="form-row">
                <label>{t('reports.fieldOrg')}</label>
                <select
                  data-testid="report-org"
                  value={reportOrg}
                  onChange={(e) => setReportOrg(e.target.value)}
                >
                  <option value="">{t('reports.allOrganizations')}</option>
                  {organizationOptions.map((org) => (
                    <option key={org.id} value={org.id}>
                      {org.label}
                    </option>
                  ))}
                </select>
              </div>
              <div className="form-row">
                <label>{t('reports.fieldRange')}</label>
                <div className="radio-group">
                  {RANGE_PRESETS.map((p) => (
                    <label key={p.id} className="radio">
                      <input
                        type="radio"
                        name="report-range"
                        data-testid={`report-range-${p.id}`}
                        checked={reportPreset === p.id}
                        onChange={() => setReportPreset(p.id)}
                      />
                      {t(p.labelKey)}
                    </label>
                  ))}
                </div>
                {reportPreset === 'custom' && (
                  <div className="toolbar">
                    <input
                      type="datetime-local"
                      data-testid="report-custom-since"
                      value={reportCustomSince}
                      onChange={(e) => setReportCustomSince(e.target.value)}
                    />
                    <input
                      type="datetime-local"
                      data-testid="report-custom-until"
                      value={reportCustomUntil}
                      onChange={(e) => setReportCustomUntil(e.target.value)}
                    />
                  </div>
                )}
              </div>
              <div className="form-row">
                <label>{t('reports.fieldGranularity')}</label>
                <div className="radio-group">
                  {GRANULARITIES.map((g) => (
                    <label key={g.id} className="radio">
                      <input
                        type="radio"
                        name="report-granularity"
                        data-testid={`report-granularity-${g.id}`}
                        checked={reportGranularity === g.id}
                        onChange={() => setReportGranularity(g.id)}
                      />
                      {t(g.labelKey)}
                    </label>
                  ))}
                </div>
              </div>
              <div className="form-row">
                <label>{t('reports.fieldTimezone')}</label>
                <select
                  data-testid="report-timezone"
                  value={reportTimezone}
                  onChange={(e) => setReportTimezone(e.target.value)}
                >
                  {TIMEZONES.map((tz) => (
                    <option key={tz} value={tz}>
                      {tz}
                    </option>
                  ))}
                </select>
              </div>
              <div className="toolbar" style={{ marginTop: 16 }}>
                <button
                  className="primary"
                  data-testid="generate-report"
                  disabled={generating}
                  onClick={() => void generate()}
                >
                  {generating ? t('reports.generating') : t('reports.generate')}
                </button>
                <button className="secondary" data-testid="report-builder-cancel" onClick={() => setBuilderOpen(false)}>
                  {t('reports.cancel')}
                </button>
              </div>
            </div>
          )}

          {reportsError && <ErrorBanner message={reportsError} />}

          <div className="page-header" style={{ marginTop: 16 }}>
            <div>
              <h2>{t('reports.tabReports')}</h2>
              {lastUpdated && <div className="muted">{t('common.lastUpdated', { time: new Date(lastUpdated).toLocaleTimeString() })}</div>}
            </div>
            <button className="secondary" data-testid="reports-refresh" onClick={() => void loadReports(reportsOffset)}>
              {t('reports.refresh')}
            </button>
          </div>

          {reportsLoading ? (
            <div className="loading" data-testid="reports-loading">{t('common.loading')}</div>
          ) : reports.length === 0 ? (
            <div className="empty" data-testid="reports-empty">
              <div>{t('reports.empty')}</div>
              <div className="muted">{t('reports.emptyHint')}</div>
            </div>
          ) : (
            <>
              <table className="data" data-testid="reports-table">
                <thead>
                  <tr>
                    <th>{t('reports.colName')}</th>
                    <th>{t('reports.colDimension')}</th>
                    <th>{t('reports.colRange')}</th>
                    <th>{t('reports.colGranularity')}</th>
                    <th>{t('reports.colStatus')}</th>
                    <th>{t('reports.colRows')}</th>
                    <th>{t('reports.colCreated')}</th>
                    <th>{t('reports.colActions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {reports.map((r) => (
                    <tr key={r.reportId} data-testid={`report-row-${r.reportId}`}>
                      <td>{r.name}</td>
                      <td>{dimensionLabel(r.dimension, t)}</td>
                      <td>{rangeLabel(r)}</td>
                      <td>{granularityLabel(r.granularity, t)}</td>
                      <td data-testid={`report-status-${r.reportId}`}>
                        <StateBadge state={r.status} />
                        {generatingId === r.reportId && (
                          <span className="muted" data-testid={`report-generating-${r.reportId}`}>
                            {' '}
                            {t('reports.generating')}
                          </span>
                        )}
                      </td>
                      <td data-testid={`report-rows-${r.reportId}`}>{r.rowCount}</td>
                      <td>{formatTime(r.createdAt)}</td>
                      <td>
                        <RowActionsMenu
                          label={t('common.actionsFor', { name: r.name || r.reportId })}
                          testId={`report-actions-${r.reportId}`}
                          actions={[
                            {
                              key: `report-view-${r.reportId}`,
                              label: t('reports.view'),
                              onClick: () => void openReport(r),
                            },
                            {
                              key: `report-download-${r.reportId}`,
                              label: t('reports.download'),
                              disabled: r.status !== 'ready',
                              title:
                                r.status !== 'ready' ? t('reports.downloadNotReady') : undefined,
                              onClick: () => void download(r.reportId, r.name),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              <Pagination
                offset={reportsOffset}
                limit={PAGE_SIZE}
                total={reportsTotal}
                onPageChange={(o) => {
                  setReportsOffset(o);
                  void loadReports(o);
                }}
              />
            </>
          )}
        </>
      )}

      {tab === 'schedules' && (
        <>
          <div className="panel" data-testid="schedule-builder">
            <div className="panel-header">
              <h2>
                {t(editingScheduleId ? 'reports.editScheduleTitle' : 'reports.scheduleBuilderTitle')}
              </h2>
            </div>
            {editingScheduleId && (
              <div className="muted small" data-testid="schedule-edit-hint">
                {t('reports.editScheduleHint')}
              </div>
            )}
            <div className="form-row">
              <label>{t('reports.fieldName')}</label>
              <input
                data-testid="schedule-name"
                value={scheduleName}
                onChange={(e) => setScheduleName(e.target.value)}
                placeholder={t('reports.fieldName')}
              />
            </div>
            <div className="form-row">
              <label>{t('reports.fieldDimension')}</label>
              <div className="radio-group">
                {DIMENSIONS.map((d) => (
                  <label key={d.id} className="radio">
                    <input
                      type="radio"
                      name="schedule-dimension"
                      data-testid={`schedule-dimension-${d.id}`}
                      checked={scheduleDimension === d.id}
                      disabled={editingScheduleId !== null}
                      onChange={() => setScheduleDimension(d.id)}
                    />
                    {t(d.labelKey)}
                  </label>
                ))}
              </div>
            </div>
            <div className="form-row">
              <label>{t('reports.fieldOrg')}</label>
              <select
                data-testid="schedule-org"
                value={scheduleOrg}
                disabled={editingScheduleId !== null}
                onChange={(e) => setScheduleOrg(e.target.value)}
              >
                <option value="">{t('reports.allOrganizations')}</option>
                {organizationOptions.map((org) => (
                  <option key={org.id} value={org.id}>
                    {org.label}
                  </option>
                ))}
              </select>
            </div>
            <div className="form-row">
              <label>{t('reports.fieldRelativeRange')}</label>
              <select
                data-testid="schedule-relative-range"
                value={scheduleRelativeRange}
                onChange={(e) => setScheduleRelativeRange(e.target.value)}
              >
                {RELATIVE_RANGES.map((rr) => (
                  <option key={rr.id} value={rr.id}>
                    {t(rr.labelKey)}
                  </option>
                ))}
              </select>
            </div>
            <div className="form-row">
              <label>{t('reports.fieldGranularity')}</label>
              <div className="radio-group">
                {GRANULARITIES.map((g) => (
                  <label key={g.id} className="radio">
                    <input
                      type="radio"
                      name="schedule-granularity"
                      data-testid={`schedule-granularity-${g.id}`}
                      checked={scheduleGranularity === g.id}
                      disabled={editingScheduleId !== null}
                      onChange={() => setScheduleGranularity(g.id)}
                    />
                    {t(g.labelKey)}
                  </label>
                ))}
              </div>
            </div>
            <div className="form-row">
              <label>{t('reports.fieldFrequency')}</label>
              <div className="radio-group">
                {FREQUENCIES.map((f) => (
                  <label key={f.id} className="radio">
                    <input
                      type="radio"
                      name="schedule-frequency"
                      data-testid={`schedule-frequency-${f.id}`}
                      checked={scheduleFrequency === f.id}
                      onChange={() => setScheduleFrequency(f.id)}
                    />
                    {t(f.labelKey)}
                  </label>
                ))}
              </div>
            </div>
            <div className="form-row">
              <label>{t('reports.fieldTimezone')}</label>
              <select
                data-testid="schedule-timezone"
                value={scheduleTimezone}
                disabled={editingScheduleId !== null}
                onChange={(e) => setScheduleTimezone(e.target.value)}
              >
                {TIMEZONES.map((tz) => (
                  <option key={tz} value={tz}>
                    {tz}
                  </option>
                ))}
              </select>
            </div>
            <div className="toolbar" style={{ marginTop: 16 }}>
              <button
                className="primary"
                data-testid="create-schedule"
                disabled={creatingSchedule}
                onClick={() => void submitSchedule()}
              >
                {creatingSchedule
                  ? t(editingScheduleId ? 'reports.savingSchedule' : 'reports.creatingSchedule')
                  : t(editingScheduleId ? 'reports.saveSchedule' : 'reports.createSchedule')}
              </button>
              {editingScheduleId && (
                <button
                  className="secondary"
                  data-testid="cancel-schedule-edit"
                  disabled={creatingSchedule}
                  onClick={cancelScheduleEdit}
                >
                  {t('reports.cancel')}
                </button>
              )}
            </div>
          </div>

          {schedulesError && <ErrorBanner message={schedulesError} />}

          {schedulesLoading ? (
            <div className="loading" data-testid="schedules-loading">{t('common.loading')}</div>
          ) : schedules.length === 0 ? (
            <div className="empty" data-testid="schedules-empty">
              <div>{t('reports.noSchedules')}</div>
              <div className="muted">{t('reports.noSchedulesHint')}</div>
            </div>
          ) : (
            <>
              <table className="data" data-testid="schedules-table">
                <thead>
                  <tr>
                    <th>{t('reports.scheduleColName')}</th>
                    <th>{t('reports.scheduleColDimension')}</th>
                    <th>{t('reports.scheduleColRelativeRange')}</th>
                    <th>{t('reports.scheduleColFrequency')}</th>
                    <th>{t('reports.scheduleColStatus')}</th>
                    <th>{t('reports.scheduleColLastRun')}</th>
                    <th className="col-actions">{t('reports.scheduleColActions')}</th>
                  </tr>
                </thead>
                <tbody>
                  {schedules.map((sc) => (
                    <tr key={sc.scheduleId} data-testid={`schedule-row-${sc.scheduleId}`}>
                      <td>{sc.name}</td>
                      <td>{dimensionLabel(sc.dimension, t)}</td>
                      <td>{relativeRangeLabel(sc.relativeRange, t)}</td>
                      <td>{frequencyLabel(sc.frequency, t)}</td>
                      <td>
                        <StateBadge state={sc.status} />
                      </td>
                      <td>{formatTime(sc.lastRunAt)}</td>
                      <td>
                        <RowActionsMenu
                          label={t('common.actionsFor', { name: sc.name || sc.scheduleId })}
                          testId={`schedule-actions-${sc.scheduleId}`}
                          actions={[
                            {
                              key: `schedule-runs-${sc.scheduleId}`,
                              label: t('reports.viewRuns'),
                              onClick: () => void openRuns(sc),
                            },
                            {
                              key: `schedule-edit-${sc.scheduleId}`,
                              label: t('reports.edit'),
                              onClick: () => editSchedule(sc),
                            },
                            {
                              key: `schedule-delete-${sc.scheduleId}`,
                              label: t('reports.delete'),
                              danger: true,
                              onClick: () => setDeleteTarget(sc),
                            },
                          ]}
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
              <Pagination
                offset={schedulesOffset}
                limit={PAGE_SIZE}
                total={schedulesTotal}
                onPageChange={(o) => {
                  setSchedulesOffset(o);
                  void loadSchedules(o);
                }}
              />
            </>
          )}
        </>
      )}

      {deleteTarget && (
        <Dialog title={t('reports.deleteTitle')} onClose={() => setDeleteTarget(null)} testId="delete-schedule-dialog">
          <p dangerouslySetInnerHTML={{ __html: t('reports.deleteBody', { name: deleteTarget.name }) }} />
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setDeleteTarget(null)}>
              {t('common.cancel')}
            </button>
            <button className="danger" data-testid="confirm-delete-schedule" disabled={deleting} onClick={() => void confirmDelete()}>
              {deleting ? t('common.deleting') : t('common.delete')}
            </button>
          </div>
        </Dialog>
      )}

      {detailReport && (
        <Dialog
          title={t('reports.detailTitle')}
          onClose={() => setDetailReport(null)}
          testId="report-detail-dialog"
        >
          {detailError && <ErrorBanner message={detailError} />}
          {detailLoading && <div className="muted small" data-testid="report-detail-loading">{t('common.loading')}</div>}
          <div className="detail-grid" data-testid="report-detail">
            <div className="detail-item">
              <div className="muted">{t('reports.colName')}</div>
              <div data-testid="report-detail-name">{detailReport.name}</div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.detailId')}</div>
              <div data-testid="report-detail-id">{detailReport.reportId}</div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.colDimension')}</div>
              <div data-testid="report-detail-dimension">
                {dimensionLabel(detailReport.dimension, t)}
              </div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.colRange')}</div>
              <div data-testid="report-detail-range">{rangeLabel(detailReport)}</div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.colGranularity')}</div>
              <div data-testid="report-detail-granularity">
                {granularityLabel(detailReport.granularity, t)}
              </div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.fieldTimezone')}</div>
              <div data-testid="report-detail-timezone">{detailReport.timezone || 'UTC'}</div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.colStatus')}</div>
              <div data-testid="report-detail-status">
                <StateBadge state={detailReport.status} />
              </div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.colRows')}</div>
              <div data-testid="report-detail-rows">{detailReport.rowCount}</div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.detailDataThrough')}</div>
              <div data-testid="report-detail-data-through">
                {detailReport.dataThrough ? formatTime(detailReport.dataThrough) : '—'}
              </div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.colCreated')}</div>
              <div data-testid="report-detail-created">{formatTime(detailReport.createdAt)}</div>
            </div>
            <div className="detail-item">
              <div className="muted">{t('reports.detailSchedule')}</div>
              <div data-testid="report-detail-schedule">{detailReport.scheduleId || '—'}</div>
            </div>
          </div>
          <div className="dialog-actions">
            <button className="secondary" data-testid="report-detail-close" onClick={() => setDetailReport(null)}>
              {t('common.close')}
            </button>
            <button
              className="primary"
              data-testid="report-detail-download"
              disabled={detailReport.status !== 'ready'}
              title={detailReport.status !== 'ready' ? t('reports.downloadNotReady') : undefined}
              onClick={() => void download(detailReport.reportId, detailReport.name)}
            >
              {t('reports.download')}
            </button>
          </div>
        </Dialog>
      )}

      {runsSchedule && (
        <Dialog title={t('reports.runsTitle')} onClose={() => setRunsSchedule(null)} testId="schedule-runs-drawer">
          <p className="muted">{runsSchedule.name}</p>
          {runsError && <ErrorBanner message={runsError} />}
          {runsLoading ? (
            <div className="loading">{t('common.loading')}</div>
          ) : runs.length === 0 ? (
            <div className="empty" data-testid="runs-empty">{t('reports.runsEmpty')}</div>
          ) : (
            <table className="data" data-testid="schedule-runs-table">
              <thead>
                <tr>
                  <th>{t('reports.colCreated')}</th>
                  <th>{t('reports.colStatus')}</th>
                  <th>{t('reports.colRows')}</th>
                  <th>{t('reports.colActions')}</th>
                </tr>
              </thead>
              <tbody>
                {runs.map((r) => (
                  <tr key={r.reportId} data-testid={`run-row-${r.reportId}`}>
                    <td>{formatTime(r.createdAt)}</td>
                    <td>
                      <StateBadge state={r.status} />
                    </td>
                    <td>{r.rowCount}</td>
                    <td>
                      <RowActionsMenu
                        label={t('common.actionsFor', { name: r.name || runsSchedule.name })}
                        testId={`run-actions-${r.reportId}`}
                        actions={[
                          {
                            key: `run-download-${r.reportId}`,
                            label: t('reports.download'),
                            disabled: r.status !== 'ready',
                            title:
                              r.status !== 'ready' ? t('reports.downloadNotReady') : undefined,
                            onClick: () => void download(r.reportId, r.name || runsSchedule.name),
                          },
                        ]}
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <div className="dialog-actions">
            <button className="secondary" onClick={() => setRunsSchedule(null)}>
              {t('common.close')}
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
