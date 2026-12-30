// FaultsPage: the admin incident list (feature #53, design §5.1). The
// incident table with severity, status, root cause, target,
// auto-recovered, started/resolved; a filter bar (status, severity,
// root-cause, target-type, search, pagination).

import { useCallback, useEffect, useState } from 'react';
import { ErrorBanner, FilterBar, PageHeader, PageState, Pagination, StateBadge } from '../components';
import { SavedViews } from '../components/SavedViews';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { offsetFromParam, useDebouncedValue, useUrlState } from '../url-state';
import { formatTime, type Incident, type ListIncidentsResponse } from '../api';
import SeverityBadge from './faults/SeverityBadge';

const PAGE_SIZE = 20;
const STATUSES = ['detected', 'diagnosing', 'recovering', 'resolved', 'failed'];
const SEVERITIES = ['critical', 'warning', 'info'];
const ROOT_CAUSES = [
  'service_crash_loop',
  'node_not_ready',
  'accelerator_device_plugin',
  'oom',
  'image_pull_failure',
  'unknown',
];
const TARGET_TYPES = ['service', 'node', 'accelerator'];

export default function FaultsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const url = useUrlState();
  const status = url.get('status');
  const severity = url.get('severity');
  const rootCause = url.get('rootCause');
  const targetType = url.get('targetType');
  const search = url.get('search');
  const offset = offsetFromParam(url.get('page.offset'), PAGE_SIZE);
  const [searchInput, setSearchInput] = useState(search);
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [permissionDenied, setPermissionDenied] = useState(false);
  const debouncedSearch = useDebouncedValue(searchInput, 300);

  // Keep the input in sync when the URL changes from navigation (back/forward
  // or a shared link), then write the debounced value back to the URL.
  useEffect(() => {
    setSearchInput(search);
  }, [search]);
  useEffect(() => {
    if (debouncedSearch !== search) {
      url.update({ search: debouncedSearch || null, 'page.offset': null });
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [debouncedSearch, search]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const params = new URLSearchParams();
      params.set('page.offset', String(offset));
      params.set('page.limit', String(PAGE_SIZE));
      if (status) params.set('status', status);
      if (severity) params.set('severity', severity);
      if (rootCause) params.set('root_cause', rootCause);
      if (targetType) params.set('target_type', targetType);
      if (search) params.set('search', search);
      const data = await api.get<ListIncidentsResponse>(
        `/api/v1/admin/faults?${params.toString()}`,
        orgId,
      );
      setIncidents(data.incidents || []);
      setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
    } catch (e: any) {
      if (e?.code === 10036) setPermissionDenied(true);
      else setError(e?.message || t('fault.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [api, orgId, offset, status, severity, rootCause, targetType, search, t]);

  useEffect(() => {
    void load();
  }, [load]);

  if (permissionDenied) {
    return (
      <div>
        <PageHeader title={t('fault.title')} />
        <PageState kind="permission" message={t('fault.permissionDenied')} testId="fault-permission-denied" />
      </div>
    );
  }

  return (
    <div>
      <PageHeader
        title={t('fault.title')}
        subtitle={t('fault.subtitle')}
        actions={(
          <button
            className="secondary"
            data-testid="fault-policy-link"
            onClick={() => navigate('/admin/faults/policy')}
          >
            {t('nav.faultPolicy')}
          </button>
        )}
      />

      {error && <ErrorBanner message={error} />}

      <FilterBar>
        <input
          data-testid="fault-search"
          placeholder={t('fault.search')}
          value={searchInput}
          onChange={(e) => setSearchInput(e.target.value)}
        />
        <select data-testid="fault-filter-status" value={status} onChange={(e) => url.update({ status: e.target.value || null, 'page.offset': null })}>
          <option value="">{t('fault.allStatuses')}</option>
          {STATUSES.map((s) => (
            <option key={s} value={s}>{tEnum('state', s)}</option>
          ))}
        </select>
        <select data-testid="fault-filter-severity" value={severity} onChange={(e) => url.update({ severity: e.target.value || null, 'page.offset': null })}>
          <option value="">{t('fault.allSeverities')}</option>
          {SEVERITIES.map((s) => (
            <option key={s} value={s}>{tEnum('state', s)}</option>
          ))}
        </select>
        <select data-testid="fault-filter-root-cause" value={rootCause} onChange={(e) => url.update({ rootCause: e.target.value || null, 'page.offset': null })}>
          <option value="">{t('fault.allRootCauses')}</option>
          {ROOT_CAUSES.map((r) => (
            <option key={r} value={r}>{tEnum('state', r)}</option>
          ))}
        </select>
        <select data-testid="fault-filter-target-type" value={targetType} onChange={(e) => url.update({ targetType: e.target.value || null, 'page.offset': null })}>
          <option value="">{t('fault.allTargetTypes')}</option>
          {TARGET_TYPES.map((tt) => (
            <option key={tt} value={tt}>{tEnum('state', tt)}</option>
          ))}
        </select>
        <SavedViews storageKey="faults" testId="fault-saved-views" />
      </FilterBar>

      {loading ? (
        <PageState kind="loading" />
      ) : incidents.length === 0 ? (
        <PageState kind="empty" message={t('fault.empty')} testId="fault-empty" />
      ) : (
        <table className="data-table" data-testid="fault-table">
          <thead>
            <tr>
              <th>{t('fault.severity')}</th>
              <th>{t('fault.status')}</th>
              <th>{t('fault.rootCause')}</th>
              <th>{t('fault.target')}</th>
              <th>{t('fault.alert')}</th>
              <th>{t('fault.owner')}</th>
              <th>{t('fault.autoRecovered')}</th>
              <th>{t('fault.started')}</th>
              <th>{t('fault.resolved')}</th>
            </tr>
          </thead>
          <tbody>
            {incidents.map((inc) => (
              <tr
                key={inc.incidentId}
                data-testid={`fault-row-${inc.incidentId}`}
                onClick={() => navigate(`/admin/faults/${inc.incidentId}`)}
                style={{ cursor: 'pointer' }}
              >
                <td><SeverityBadge severity={inc.severity} /></td>
                <td><StateBadge state={inc.status} /></td>
                <td><span className="badge">{inc.rootCause}</span></td>
                <td>{inc.targetType}: {inc.targetName}</td>
                <td data-testid={`fault-alert-${inc.incidentId}`}>
                  {inc.falsePositive
                    ? t('fault.falsePositive')
                    : inc.silencedUntil
                      ? t('fault.silenced')
                      : inc.acknowledgedAt
                        ? t('fault.acked')
                        : t('fault.unacked')}
                  {inc.escalationLevel ? ` · ${t('fault.escalatedCount', { count: inc.escalationLevel })}` : ''}
                </td>
                <td>{inc.owner || '—'}</td>
                <td>{inc.autoRecovered ? '✓' : '—'}</td>
                <td>{formatTime(inc.startedAt)}</td>
                <td>{inc.resolvedAt ? formatTime(inc.resolvedAt) : '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      <Pagination total={total} offset={offset} limit={PAGE_SIZE} onPageChange={url.setOffset} />
    </div>
  );
}
