// Organization workspace: the landing page of the organization console.
//
// It answers "what needs attention in this organization right now" before
// the administrator opens a resource list: pending join requests and
// invitations, roster/project size, the billing cycle and shortcuts to the
// next actions. Every panel is sourced from an existing org-scoped API and
// degrades independently: a failed request shows an unknown value rather
// than a misleading zero.

import { useCallback, useEffect, useState } from 'react';
import {
  ChartLine,
  Coins,
  Envelope,
  Folder,
  Scroll,
  UserPlus,
  Users,
} from '@phosphor-icons/react';
import { api, type BalanceResponse, type OrganizationSummary } from '../api';
import { useOrg } from '../org';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { ErrorBanner } from '../components';
import { formatMoney } from '../display';

interface OrganizationResponse {
  response: { code: number; message: string };
  organization: OrganizationSummary;
}

interface PageResponse {
  response: { code: number; message: string };
  pageMeta?: { total?: string | number };
}

interface WorkspaceState {
  organization?: OrganizationSummary;
  pendingJoinRequests?: number;
  pendingInvitations?: number;
  balance?: BalanceResponse | null;
  unavailable: string[];
}

function totalOf(value: PageResponse | undefined): number | undefined {
  if (!value) return undefined;
  const raw = value.pageMeta?.total;
  if (raw === undefined) return undefined;
  const parsed = Number.parseInt(String(raw), 10);
  return Number.isNaN(parsed) ? undefined : parsed;
}

export default function OrgHomePage() {
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [state, setState] = useState<WorkspaceState>({ unavailable: [] });
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    if (!orgId) {
      setState({ unavailable: [] });
      setLoading(false);
      return;
    }
    setLoading(true);
    setState({ unavailable: [] });
    const [orgResult, joinResult, invitationResult, balanceResult] = await Promise.allSettled([
      api.get<OrganizationResponse>(
        `/api/v1/admin/tenancy/organizations/${encodeURIComponent(orgId)}`,
        orgId,
      ),
      api.get<PageResponse>(
        `/api/v1/admin/tenancy/join-requests?targetType=organization&targetId=${encodeURIComponent(orgId)}&status=pending&page.limit=1&page.offset=0`,
        orgId,
      ),
      api.get<PageResponse>(
        `/api/v1/admin/tenancy/organizations/${encodeURIComponent(orgId)}/invitations?status=pending&page.limit=1&page.offset=0`,
        orgId,
      ),
      api.get<BalanceResponse>('/api/v1/admin/billing/balance', orgId),
    ]);

    const unavailable: string[] = [];
    const next: WorkspaceState = { unavailable };
    if (orgResult.status === 'fulfilled') {
      next.organization = orgResult.value.organization;
    } else {
      unavailable.push(t('orgHome.sourceOrganization'));
    }
    if (joinResult.status === 'fulfilled') {
      next.pendingJoinRequests = totalOf(joinResult.value);
      if (next.pendingJoinRequests === undefined) unavailable.push(t('orgHome.sourceJoinRequests'));
    } else {
      unavailable.push(t('orgHome.sourceJoinRequests'));
    }
    if (invitationResult.status === 'fulfilled') {
      next.pendingInvitations = totalOf(invitationResult.value);
      if (next.pendingInvitations === undefined) unavailable.push(t('orgHome.sourceInvitations'));
    } else {
      unavailable.push(t('orgHome.sourceInvitations'));
    }
    if (balanceResult.status === 'fulfilled') {
      // An unfunded organization is a normal onboarding state: the billing
      // service reports hasAccount=false rather than failing the request.
      next.balance = balanceResult.value.hasAccount === false ? null : balanceResult.value;
    } else {
      unavailable.push(t('orgHome.sourceBilling'));
    }
    setState(next);
    setLoading(false);
  }, [orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const organization = state.organization;
  const memberCount = organization?.memberCount;
  const projectCount = organization?.projectCount;
  const balance = state.balance;
  const quota = Number(balance?.monthlyQuotaCents || 0);
  const spent = Number(balance?.spentThisCycleCents ?? balance?.usedThisCycleCents ?? 0);
  const budgetPercent = quota > 0 ? Math.min(100, Math.round((spent / quota) * 100)) : 0;
  const budgetAlert = quota > 0 && spent >= quota;
  const budgetNear = quota > 0 && !budgetAlert && spent >= quota * 0.8;

  return (
    <div className="page" data-testid="org-home-page">
      <div className="page-header">
        <div>
          <h1>{t('orgHome.title')}</h1>
          <div className="subtitle">
            {t('orgHome.subtitle', { name: organization?.displayName || orgId || '' })}
          </div>
        </div>
        <div className="deploy-actions">
          <button
            className="secondary"
            data-testid="org-home-invite"
            onClick={() => navigate('/admin/invitations')}
          >
            <Envelope size={15} aria-hidden="true" />
            {t('orgHome.actionInvite')}
          </button>
          <button data-testid="org-home-create-project" onClick={() => navigate('/admin/projects')}>
            <Folder size={15} aria-hidden="true" />
            {t('orgHome.actionProject')}
          </button>
        </div>
      </div>

      {state.unavailable.length > 0 && (
        <ErrorBanner
          message={t('orgHome.partialFailure', { sources: state.unavailable.join(', ') })}
        />
      )}

      <div className="usage-summary-row" data-testid="org-home-summary">
        <div className="card usage-summary-card">
          <div className="card-label">{t('orgHome.pendingJoinRequests')}</div>
          <div className="card-value" data-testid="org-home-pending-join-requests">
            {loading ? '—' : state.pendingJoinRequests ?? '—'}
          </div>
          <div className="card-note">{t('orgHome.pendingJoinRequestsNote')}</div>
          <button
            className="secondary"
            data-testid="org-home-open-join-requests"
            onClick={() => navigate('/admin/join-requests')}
          >
            <UserPlus size={14} aria-hidden="true" />
            {t('orgHome.reviewJoinRequests')}
          </button>
        </div>
        <div className="card usage-summary-card">
          <div className="card-label">{t('orgHome.pendingInvitations')}</div>
          <div className="card-value" data-testid="org-home-pending-invitations">
            {loading ? '—' : state.pendingInvitations ?? '—'}
          </div>
          <div className="card-note">{t('orgHome.pendingInvitationsNote')}</div>
          <button
            className="secondary"
            data-testid="org-home-open-invitations"
            onClick={() => navigate('/admin/invitations')}
          >
            <Envelope size={14} aria-hidden="true" />
            {t('orgHome.reviewInvitations')}
          </button>
        </div>
        <div className="card usage-summary-card">
          <div className="card-label">{t('orgHome.members')}</div>
          <div className="card-value" data-testid="org-home-members">
            {loading ? '—' : memberCount ?? '—'}
          </div>
          <div className="card-note">{t('orgHome.membersNote')}</div>
          <button
            className="secondary"
            data-testid="org-home-open-members"
            onClick={() => navigate('/admin/members')}
          >
            <Users size={14} aria-hidden="true" />
            {t('orgHome.reviewMembers')}
          </button>
        </div>
        <div className="card usage-summary-card">
          <div className="card-label">{t('orgHome.projects')}</div>
          <div className="card-value" data-testid="org-home-projects">
            {loading ? '—' : projectCount ?? '—'}
          </div>
          <div className="card-note">{t('orgHome.projectsNote')}</div>
          <button
            className="secondary"
            data-testid="org-home-open-projects"
            onClick={() => navigate('/admin/projects')}
          >
            <Folder size={14} aria-hidden="true" />
            {t('orgHome.reviewProjects')}
          </button>
        </div>
      </div>

      <div className="panel" data-testid="org-home-budget">
        <div className="panel-header">
          <h2>{t('orgHome.budgetTitle')}</h2>
        </div>
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : balance ? (
          <>
            <p className="muted">{t('orgHome.budgetSummary', {
              spent: formatMoney(String(spent), balance.currency),
              quota: quota > 0 ? formatMoney(String(quota), balance.currency) : t('common.unlimited'),
            })}</p>
            {quota > 0 && (
              <progress
                value={budgetPercent}
                max={100}
                data-testid="org-home-budget-progress"
                aria-label={t('orgHome.budgetProgress', { percent: budgetPercent })}
              />
            )}
            {budgetAlert && (
              <div className="error" data-testid="org-home-budget-alert">
                {t('orgHome.budgetExceeded')}
              </div>
            )}
            {budgetNear && (
              <div className="warning-banner" data-testid="org-home-budget-near">
                {t('orgHome.budgetNear', { percent: budgetPercent })}
              </div>
            )}
            <div className="deploy-actions">
              <button
                className="secondary"
                data-testid="org-home-open-budgets"
                onClick={() => navigate('/admin/budgets')}
              >
                <Coins size={14} aria-hidden="true" />
                {t('orgHome.openBudgets')}
              </button>
              <button
                className="secondary"
                data-testid="org-home-open-usage"
                onClick={() => navigate('/admin/usage')}
              >
                <ChartLine size={14} aria-hidden="true" />
                {t('orgHome.openUsage')}
              </button>
            </div>
          </>
        ) : (
          <div className="empty-state" data-testid="org-home-no-billing">
            {t('orgHome.noBilling')}
          </div>
        )}
      </div>

      <div className="panel" data-testid="org-home-shortcuts">
        <div className="panel-header">
          <h2>{t('orgHome.shortcutsTitle')}</h2>
        </div>
        <div className="deploy-actions">
          <button
            className="secondary"
            data-testid="org-home-open-audit"
            onClick={() => navigate('/admin/audit-logs')}
          >
            <Scroll size={14} aria-hidden="true" />
            {t('orgHome.openAudit')}
          </button>
          <button
            className="secondary"
            data-testid="org-home-open-quotas"
            onClick={() => navigate('/admin/user-quotas')}
          >
            <Users size={14} aria-hidden="true" />
            {t('orgHome.openUserQuotas')}
          </button>
        </div>
      </div>
    </div>
  );
}
