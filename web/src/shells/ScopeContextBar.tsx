// Persistent scope context: names the active admin scope, its role, the
// data boundary and the live impact counts, and offers the scope switch
// from every page. It replaces the scope hint that used to live only in
// the account block.
import { useEffect, useState } from 'react';
import {
  ArrowsLeftRight,
  Buildings,
  Envelope,
  Folder,
  Pulse,
  SquaresFour,
  UserPlus,
  Users,
} from '@phosphor-icons/react';
import { navigate } from '../router';
import { useApi } from '../surface';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { scopeTypeLabelKey, useAdminScope } from '../admin-scope';

interface Counts {
  organizations?: number;
  projects?: number;
  users?: number;
  members?: number;
  alerts?: number;
  pendingJoinRequests?: number;
  pendingInvitations?: number;
}

function totalOf(value: unknown): number | undefined {
  if (!value || typeof value !== 'object') return undefined;
  const v = value as { pageMeta?: { total?: string | number }; total?: string | number };
  const raw = v.pageMeta?.total ?? v.total;
  if (raw === undefined) return undefined;
  const n = Number.parseInt(String(raw), 10);
  return Number.isNaN(n) ? undefined : n;
}

export default function ScopeContextBar() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t, tEnum } = useI18n();
  const { scope, scopes } = useAdminScope();
  const [counts, setCounts] = useState<Counts>({});

  useEffect(() => {
    if (!scope) return;
    // Counts belong to one scope; clear the previous scope's figures before
    // the new requests settle so a switch never shows stale totals.
    setCounts({});
    let cancelled = false;
    const activeAlerts = async (): Promise<number | undefined> => {
      const pages = await Promise.allSettled(
        ['detected', 'diagnosing', 'recovering'].map((status) =>
          api.get<unknown>(`/api/v1/admin/faults?status=${status}&page.limit=1&page.offset=0`, orgId),
        ),
      );
      const values = pages.map((p) => (p.status === 'fulfilled' ? totalOf(p.value) : undefined));
      if (values.every((v) => v === undefined)) return undefined;
      return values.reduce<number>((sum, v) => sum + (v || 0), 0);
    };
    const load = async () => {
      const [alerts] = await Promise.all([
        scope.scopeType === 'platform' ? activeAlerts() : Promise.resolve(undefined),
      ]);
      if (cancelled) return;
      const next: Counts = { alerts };
      if (scope.scopeType === 'platform') {
        const [orgs, projects, users] = await Promise.allSettled([
          api.get<unknown>('/api/v1/admin/tenancy/organizations?page.limit=1', orgId),
          api.get<unknown>('/api/v1/admin/tenancy/projects?page.limit=1', orgId),
          api.get<unknown>('/api/v1/admin/auth/users?page.limit=1', orgId),
        ]);
        if (!cancelled) {
          if (orgs.status === 'fulfilled') next.organizations = totalOf(orgs.value);
          if (projects.status === 'fulfilled') next.projects = totalOf(projects.value);
          if (users.status === 'fulfilled') next.users = totalOf(users.value);
        }
      } else if (scope.scopeType === 'organization' && scope.organizationId) {
        const organizationId = encodeURIComponent(scope.organizationId);
        const [projects, members, joinRequests, invitations] = await Promise.allSettled([
          api.get<unknown>(`/api/v1/admin/tenancy/projects?organizationId=${scope.organizationId}&page.limit=1`, orgId),
          api.get<unknown>(`/api/v1/admin/tenancy/organizations/${scope.organizationId}/members?page.limit=1`, orgId),
          api.get<unknown>(
            `/api/v1/admin/tenancy/join-requests?targetType=organization&targetId=${organizationId}&status=pending&page.limit=1&page.offset=0`,
            orgId,
          ),
          api.get<unknown>(
            `/api/v1/admin/tenancy/organizations/${organizationId}/invitations?status=pending&page.limit=1&page.offset=0`,
            orgId,
          ),
        ]);
        if (!cancelled) {
          if (projects.status === 'fulfilled') next.projects = totalOf(projects.value);
          if (members.status === 'fulfilled') next.members = totalOf(members.value);
          if (joinRequests.status === 'fulfilled') next.pendingJoinRequests = totalOf(joinRequests.value);
          if (invitations.status === 'fulfilled') next.pendingInvitations = totalOf(invitations.value);
        }
      } else if (scope.scopeType === 'project' && scope.projectId) {
        const projectId = encodeURIComponent(scope.projectId);
        const [members, joinRequests] = await Promise.allSettled([
          api.get<unknown>(
            `/api/v1/admin/tenancy/projects/${projectId}/members?page.limit=1`,
            orgId,
          ),
          api.get<unknown>(
            `/api/v1/admin/tenancy/join-requests?targetType=project&targetId=${projectId}&status=pending&page.limit=1&page.offset=0`,
            orgId,
          ),
        ]);
        if (!cancelled) {
          if (members.status === 'fulfilled') next.members = totalOf(members.value);
          if (joinRequests.status === 'fulfilled') {
            next.pendingJoinRequests = totalOf(joinRequests.value);
          }
        }
      }
      if (!cancelled) setCounts(next);
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [api, orgId, scope]);

  if (!scope) return null;
  const Icon = scope.scopeType === 'organization' ? Buildings : scope.scopeType === 'project' ? Folder : SquaresFour;
  const name = scope.displayName || t(scopeTypeLabelKey(scope.scopeType));
  const boundaryKey =
    scope.scopeType === 'platform'
      ? 'adminScope.boundaryPlatform'
      : scope.scopeType === 'organization'
        ? 'adminScope.boundaryOrganization'
        : 'adminScope.boundaryProject';
  const capabilityKey =
    scope.scopeType === 'platform'
      ? 'adminScope.rolePlatform'
      : scope.scopeType === 'organization'
        ? scope.role === 'owner'
          ? 'adminScope.roleOwner'
          : 'adminScope.roleAdmin'
        : 'adminScope.roleProject';

  return (
    <section className="scope-context" data-testid="scope-context-bar" aria-label={t('adminScope.contextAria')}>
      <div className="scope-context-main">
        <span className="scope-context-icon" aria-hidden="true">
          <Icon size={18} weight="duotone" />
        </span>
        <div className="scope-context-text">
          <div className="scope-context-title">
            <span className="scope-context-name" data-testid="scope-context-name">{name}</span>
            <span className="scope-context-type" data-testid="scope-context-type">
              {t(scopeTypeLabelKey(scope.scopeType))}
            </span>
            <span className="scope-context-role" data-testid="scope-context-role">
              {tEnum('state', scope.role)}
            </span>
          </div>
          <div className="scope-context-boundary" data-testid="scope-context-boundary">
            {t(boundaryKey, { name })}
          </div>
          <div className="scope-context-capabilities" data-testid="scope-context-capabilities">
            {t(capabilityKey)}
          </div>
        </div>
      </div>
      <div className="scope-context-metrics" data-testid="scope-context-metrics">
        {counts.organizations !== undefined && (
          <span><Buildings size={14} aria-hidden="true" />{t('adminScope.countOrganizations', { count: counts.organizations })}</span>
        )}
        {counts.projects !== undefined && (
          <span><Folder size={14} aria-hidden="true" />{t('adminScope.countProjects', { count: counts.projects })}</span>
        )}
        {counts.users !== undefined && (
          <span><Users size={14} aria-hidden="true" />{t('adminScope.countUsers', { count: counts.users })}</span>
        )}
        {counts.members !== undefined && (
          <span><Users size={14} aria-hidden="true" />{t('adminScope.countMembers', { count: counts.members })}</span>
        )}
        {counts.alerts !== undefined && (
          <span><Pulse size={14} aria-hidden="true" />{t('adminScope.countAlerts', { count: counts.alerts })}</span>
        )}
        {counts.pendingJoinRequests !== undefined && (
          <span data-testid="scope-count-pending-join-requests">
            <UserPlus size={14} aria-hidden="true" />
            {t('adminScope.countPendingJoinRequests', { count: counts.pendingJoinRequests })}
          </span>
        )}
        {counts.pendingInvitations !== undefined && (
          <span data-testid="scope-count-pending-invitations">
            <Envelope size={14} aria-hidden="true" />
            {t('adminScope.countPendingInvitations', { count: counts.pendingInvitations })}
          </span>
        )}
      </div>
      {scopes.length > 1 && (
        <button
          type="button"
          className="secondary scope-context-switch"
          data-testid="admin-scope-switch"
          onClick={() =>
            navigate(`/admin?next=${encodeURIComponent(`${window.location.pathname}${window.location.search}`)}`)
          }
        >
          <ArrowsLeftRight size={15} aria-hidden="true" />
          {t('adminScope.switch')}
        </button>
      )}
    </section>
  );
}
