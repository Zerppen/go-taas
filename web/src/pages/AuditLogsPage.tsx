// Admin Audit Logs page (feature-15): the control-plane audit trail.
//
// Rows are rendered for humans, not as raw records: the action becomes a
// sentence, the organization shows its display name, and the resource
// shows its name (the API resolves names for the resource types that have
// one) instead of a UUID.

import { useEffect, useMemo, useState } from 'react';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { formatTime, isPermissionDenied, type OrganizationSummary, type PageMeta } from '../api';
import { useI18n } from '../i18n';
import { StateBadge, Pagination, PermissionDenied } from '../components';
import { SavedViews } from '../components/SavedViews';
import { offsetFromParam, useUrlState } from '../url-state';
import { useAdminScope } from '../admin-scope';

interface AuditEvent {
  auditEventId: string;
  organizationId: string;
  organizationDisplayName?: string;
  actorUserId: string;
  actorDisplayName?: string;
  actorUsername?: string;
  actorType: string;
  action: string;
  resourceType: string;
  resourceId: string;
  resourceDisplayName?: string;
  result: string;
  ipAddress: string;
  userAgent: string;
  metadata: string;
  createdAt: string;
}

const PAGE_SIZE = 20;

// humanizeAction turns an unknown action into readable words, so a new
// backend action still reads sensibly before its translation lands.
function humanizeAction(action: string): string {
  const words = action.replace(/[._]+/g, ' ').trim();
  if (!words) return action;
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export default function AuditLogsPage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tOr } = useI18n();
  const url = useUrlState();
  const { scope, loading: scopeLoading } = useAdminScope();
  const scopeType = scope?.scopeType;
  const projectScope = scopeType === 'project';
  // An organization-scoped administrator sees only their own organization's
  // trail: the filter is fixed to the active scope and the selector is
  // hidden, so a project or URL parameter cannot widen the view.
  const scopedOrgId = scope?.scopeType === 'organization' ? scope.organizationId : '';
  const orgFilter = scopedOrgId || url.get('organizationId');
  const resourceType = url.get('resourceType');
  const action = url.get('action');
  const result = url.get('result');
  const offset = offsetFromParam(url.params.get('page.offset') || undefined, PAGE_SIZE);
  const [events, setEvents] = useState<AuditEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [permissionDenied, setPermissionDenied] = useState(false);
  const [total, setTotal] = useState(0);
  // The governance view spans every organization; the filter narrows it on
  // demand (an operator investigating one tenant's trail).
  const [orgList, setOrgList] = useState<OrganizationSummary[]>([]);

  useEffect(() => {
    // Do not query before the scope is known: an unscoped organization list
    // leaks other tenants into the console. Only a platform scope needs the
    // directory; an organization scope filters by its fixed id and has no
    // organization selector.
    if (scopeLoading || scopeType !== 'platform') {
      setOrgList([]);
      return;
    }
    api
      .get<{ organizations?: OrganizationSummary[] }>(
        '/api/v1/admin/tenancy/organizations?page.limit=100',
        orgId,
      )
      .then((data) => setOrgList(data.organizations || []))
      .catch(() => setOrgList([]));
  }, [api, orgId, scopeLoading, scopeType]);

  useEffect(() => {
    // An unscoped audit query returns every tenant's trail, so it must wait
    // for the scope to resolve. The project console has no audit surface.
    if (scopeLoading || !scope || projectScope) return;
    const query = new URLSearchParams();
    if (orgFilter) query.set('organizationId', orgFilter);
    if (resourceType) query.set('resourceType', resourceType);
    if (action) query.set('action', action);
    if (result) query.set('result', result);
    query.set('page.offset', String(offset));
    query.set('page.limit', String(PAGE_SIZE));
    setLoading(true);
    setError('');
    api
      .get<{ auditEvents?: AuditEvent[]; pageMeta?: PageMeta }>(
        `/api/v1/admin/audit/events?${query.toString()}`,
        orgId,
      )
      .then((data) => {
        setEvents(data.auditEvents || []);
        setTotal(parseInt(data.pageMeta?.total || '0', 10) || 0);
      })
      .catch((e) => {
        if (isPermissionDenied(e)) setPermissionDenied(true);
        else setError(e instanceof Error ? e.message : t('audit.loadFailed'));
      })
      .finally(() => setLoading(false));
  }, [
    api,
    orgId,
    orgFilter,
    resourceType,
    action,
    result,
    offset,
    t,
    projectScope,
    scope,
    scopeLoading,
  ]);

  // Any filter change starts a new result set. The filters live in the URL
  // so a review link copied from here opens the same slice.
  const setFilter = (key: string, value: string) => {
    url.update({ [key]: value || null, 'page.offset': null }, { replace: true });
  };
  const clearFilters = () => {
    url.update(
      {
        organizationId: null,
        resourceType: null,
        action: null,
        result: null,
        'page.offset': null,
      },
      { replace: true },
    );
  };
  const hasFilters = Boolean((!scopedOrgId && orgFilter) || resourceType || action || result);

  // Organization display names by id: the event carries one, and the
  // organization list backfills it for rows recorded before the backend
  // resolved the name.
  const orgNameById = useMemo(() => {
    const map = new Map<string, string>();
    for (const org of orgList) {
      if (org.displayName) map.set(org.organizationId, org.displayName);
    }
    return map;
  }, [orgList]);

  const orgLabel = (e: AuditEvent): string => {
    if (!e.organizationId) return t('audit.platformLevel');
    return e.organizationDisplayName || orgNameById.get(e.organizationId) || e.organizationId;
  };

  const actionLabel = (action: string): string =>
    tOr(`audit.action.${action}`, humanizeAction(action));

  const resourceTypeLabel = (resourceType: string): string =>
    tOr(`audit.resource.${resourceType}`, humanizeAction(resourceType));

  if (permissionDenied) {
    return <PermissionDenied title={t('audit.title')} testId="audit-logs-page" />;
  }
  if (scopeLoading) {
    return <div className="loading">{t('common.loading')}</div>;
  }
  if (projectScope) {
    return <PermissionDenied title={t('audit.title')} testId="audit-logs-page" />;
  }

  return (
    <div className="page">
      <h1>{t('audit.title')}</h1>
      <div className="toolbar" style={{ marginBottom: 14 }} data-testid="audit-filters">
        {scopedOrgId ? (
          <div className="field" data-testid="audit-org-fixed">
            <span>{t('audit.filterOrganization')}</span>
            <strong>{t('audit.scopedOrganization')}</strong>
          </div>
        ) : (
          <label className="field">
            <span>{t('audit.filterOrganization')}</span>
            <select
              data-testid="audit-org-filter"
              value={orgFilter}
              onChange={(e) => setFilter('organizationId', e.target.value)}
            >
              <option value="">{t('audit.allOrganizations')}</option>
              {orgList.map((o) => (
                <option key={o.organizationId} value={o.organizationId}>
                  {o.displayName || o.organizationId}
                </option>
              ))}
            </select>
          </label>
        )}
        <label className="field">
          <span>{t('audit.filterResourceType')}</span>
          <input
            data-testid="audit-resource-filter"
            value={resourceType}
            placeholder={t('audit.filterResourceTypePlaceholder')}
            onChange={(e) => setFilter('resourceType', e.target.value)}
          />
        </label>
        <label className="field">
          <span>{t('audit.filterAction')}</span>
          <input
            data-testid="audit-action-filter"
            value={action}
            placeholder={t('audit.filterActionPlaceholder')}
            onChange={(e) => setFilter('action', e.target.value)}
          />
        </label>
        <label className="field">
          <span>{t('audit.filterResult')}</span>
          <select
            data-testid="audit-result-filter"
            value={result}
            onChange={(e) => setFilter('result', e.target.value)}
          >
            <option value="">{t('audit.allResults')}</option>
            <option value="AUDIT_RESULT_SUCCESS">{t('audit.result.success')}</option>
            <option value="AUDIT_RESULT_FAILURE">{t('audit.result.failure')}</option>
          </select>
        </label>
        {hasFilters && (
          <button type="button" className="btn ghost" onClick={clearFilters}>
            {t('audit.clearFilters')}
          </button>
        )}
        <SavedViews storageKey="audit-logs" testId="audit-saved-views" />
      </div>
      {error && <div className="error">{error}</div>}
      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : events.length === 0 ? (
        <div className="empty" data-testid="audit-logs-empty">{t('audit.empty')}</div>
      ) : (
        <table className="table" data-testid="audit-logs-table">
          <thead>
            <tr>
              <th>{t('audit.colTime')}</th>
              <th>{t('audit.colAction')}</th>
              <th>{t('audit.colOrganization')}</th>
              <th>{t('audit.colActor')}</th>
              <th>{t('audit.colResource')}</th>
              <th>{t('audit.colResult')}</th>
              <th>{t('audit.colIp')}</th>
            </tr>
          </thead>
          <tbody>
            {events.map((e) => (
              <tr key={e.auditEventId} data-testid={`audit-event-row-${e.auditEventId}`}>
                <td>{formatTime(e.createdAt)}</td>
                <td data-testid={`audit-action-${e.auditEventId}`}>{actionLabel(e.action)}</td>
                <td>{orgLabel(e)}</td>
                <td data-testid={`audit-actor-${e.auditEventId}`}>
                  {e.actorDisplayName || e.actorUsername || e.actorUserId || t('audit.systemActor')}
                  {e.actorDisplayName && e.actorUsername && e.actorUsername !== e.actorDisplayName && (
                    <div className="muted small mono">{e.actorUsername}</div>
                  )}
                </td>
                <td>
                  <span data-testid={`audit-resource-${e.auditEventId}`}>
                    {resourceTypeLabel(e.resourceType)}
                    {e.resourceId && <> {e.resourceDisplayName || e.resourceId}</>}
                  </span>
                  {e.resourceDisplayName && e.resourceId && (
                    <div className="muted small mono">{e.resourceId}</div>
                  )}
                </td>
                <td><StateBadge state={e.result} /></td>
                <td className="mono">{e.ipAddress || '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {!loading && total > 0 && (
        <Pagination
          offset={offset}
          limit={PAGE_SIZE}
          total={total}
          onPageChange={url.setOffset}
        />
      )}
    </div>
  );
}
