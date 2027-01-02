// Project workspace: the landing page of the project console.
//
// It answers "what needs attention in this project" before the project
// administrator opens a roster or list: pending project join requests, the
// project roster size, the current cycle's budget position and the
// optimization opportunity. Each panel reads an existing project-scoped API
// and degrades independently: a failed source is shown as an unknown value
// with a partial-failure banner, never as a misleading zero.

import { useCallback, useEffect, useState } from 'react';
import {
  Coins,
  TrendDown,
  UserPlus,
  Users,
} from '@phosphor-icons/react';
import { api, type OptimizationOverview } from '../api';
import { useOrg } from '../org';
import { useAdminScope } from '../admin-scope';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { ErrorBanner } from '../components';
import { displayCurrencyLabel, formatMajor, formatMoney } from '../display';

interface PageResponse {
  response: { code: number; message: string };
  pageMeta?: { total?: string | number };
}

interface ProjectQuotaSummary {
  monthlySpendLimitCents?: string | number;
  spentThisCycleCents?: string | number;
  remainingCents?: string | number;
}

interface WorkspaceState {
  pendingJoinRequests?: number;
  memberCount?: number;
  quota?: ProjectQuotaSummary | null;
  overview?: OptimizationOverview | null;
  unavailable: string[];
}

function totalOf(value: PageResponse | undefined): number | undefined {
  if (!value) return undefined;
  const raw = value.pageMeta?.total;
  if (raw === undefined) return undefined;
  const parsed = Number.parseInt(String(raw), 10);
  return Number.isNaN(parsed) ? undefined : parsed;
}

function toNumber(value: string | number | undefined): number {
  if (value === undefined || value === null || value === '') return 0;
  const parsed = typeof value === 'number' ? value : Number.parseInt(String(value), 10);
  return Number.isFinite(parsed) ? parsed : 0;
}

export default function ProjectHomePage() {
  const { orgId } = useOrg();
  const { scope } = useAdminScope();
  const { t } = useI18n();
  const projectId = scope?.scopeType === 'project' ? scope.projectId || '' : '';
  const projectName = scope?.displayName || projectId;
  const [state, setState] = useState<WorkspaceState>({ unavailable: [] });
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    if (!projectId) {
      setState({ unavailable: [] });
      setLoading(false);
      return;
    }
    setLoading(true);
    setState({ unavailable: [] });
    const id = encodeURIComponent(projectId);
    const [joinResult, memberResult, quotaResult, optimizationResult] = await Promise.allSettled([
      api.get<PageResponse>(
        `/api/v1/admin/tenancy/join-requests?targetType=project&targetId=${id}&status=pending&page.limit=1&page.offset=0`,
        orgId,
      ),
      api.get<PageResponse>(
        `/api/v1/admin/tenancy/projects/${id}/members?page.limit=1&page.offset=0`,
        orgId,
      ),
      api.get<{ quota: ProjectQuotaSummary }>(
        `/api/v1/admin/tenancy/projects/${id}/quota`,
        orgId,
      ),
      api.get<{ overview: OptimizationOverview }>(
        `/api/v1/admin/optimization?project_id=${id}`,
        orgId,
      ),
    ]);

    const unavailable: string[] = [];
    const next: WorkspaceState = { unavailable };
    if (joinResult.status === 'fulfilled') {
      next.pendingJoinRequests = totalOf(joinResult.value);
      if (next.pendingJoinRequests === undefined) unavailable.push(t('projectHome.sourceJoinRequests'));
    } else {
      unavailable.push(t('projectHome.sourceJoinRequests'));
    }
    if (memberResult.status === 'fulfilled') {
      next.memberCount = totalOf(memberResult.value);
      if (next.memberCount === undefined) unavailable.push(t('projectHome.sourceMembers'));
    } else {
      unavailable.push(t('projectHome.sourceMembers'));
    }
    if (quotaResult.status === 'fulfilled') {
      next.quota = quotaResult.value.quota || null;
    } else {
      unavailable.push(t('projectHome.sourceBudget'));
    }
    if (optimizationResult.status === 'fulfilled') {
      next.overview = optimizationResult.value.overview || null;
    } else {
      unavailable.push(t('projectHome.sourceOptimization'));
    }
    setState(next);
    setLoading(false);
  }, [orgId, projectId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const quota = state.quota;
  const limit = toNumber(quota?.monthlySpendLimitCents);
  const spent = toNumber(quota?.spentThisCycleCents);
  const remaining = limit > 0 ? Math.max(limit - spent, 0) : 0;
  const percent = limit > 0 ? Math.min(100, Math.round((spent / limit) * 100)) : 0;
  const budgetExceeded = limit > 0 && spent >= limit;
  const budgetNear = limit > 0 && !budgetExceeded && spent >= limit * 0.8;
  const currency = displayCurrencyLabel();
  const overview = state.overview;
  const activeOptimizations = overview ? toNumber(overview.activeCount) : undefined;
  const estimatedSaving = overview?.totalEstimatedMonthlySaving;

  return (
    <div className="page" data-testid="project-home-page">
      <div className="page-header">
        <div>
          <h1>{t('projectHome.title')}</h1>
          <div className="subtitle">{t('projectHome.subtitle', { name: projectName })}</div>
        </div>
        <div className="deploy-actions">
          <button
            className="secondary"
            data-testid="project-home-open-join-requests-header"
            onClick={() => navigate('/admin/join-requests')}
          >
            <UserPlus size={15} aria-hidden="true" />
            {t('projectHome.reviewJoinRequests')}
          </button>
          <button
            data-testid="project-home-open-quota-header"
            onClick={() => navigate('/admin/project-quota')}
          >
            <Coins size={15} aria-hidden="true" />
            {t('projectHome.openBudget')}
          </button>
        </div>
      </div>

      {state.unavailable.length > 0 && (
        <ErrorBanner
          message={t('projectHome.partialFailure', { sources: state.unavailable.join(', ') })}
        />
      )}

      <div className="usage-summary-row" data-testid="project-home-summary">
        <div className="card usage-summary-card">
          <div className="card-label">{t('projectHome.pendingJoinRequests')}</div>
          <div className="card-value" data-testid="project-home-count-join-requests">
            {loading ? '—' : state.pendingJoinRequests ?? '—'}
          </div>
          <div className="card-note">{t('projectHome.pendingJoinRequestsNote')}</div>
          <button
            className="secondary"
            data-testid="project-home-open-join-requests"
            onClick={() => navigate('/admin/join-requests')}
          >
            <UserPlus size={14} aria-hidden="true" />
            {t('projectHome.reviewJoinRequests')}
          </button>
        </div>
        <div className="card usage-summary-card">
          <div className="card-label">{t('projectHome.members')}</div>
          <div className="card-value" data-testid="project-home-count-members">
            {loading ? '—' : state.memberCount ?? '—'}
          </div>
          <div className="card-note">{t('projectHome.membersNote')}</div>
          <button
            className="secondary"
            data-testid="project-home-open-members"
            onClick={() => navigate('/admin/project-members')}
          >
            <Users size={14} aria-hidden="true" />
            {t('projectHome.reviewMembers')}
          </button>
        </div>
        <div className="card usage-summary-card">
          <div className="card-label">{t('projectHome.spent')}</div>
          <div className="card-value" data-testid="project-home-count-spent">
            {loading ? '—' : quota ? formatMoney(String(spent), currency) : '—'}
          </div>
          <div className="card-note">
            {quota
              ? limit > 0
                ? t('projectHome.spentOfLimit', {
                    limit: formatMoney(String(limit), currency),
                  })
                : t('projectHome.noSpendLimit')
              : t('projectHome.spentUnknown')}
          </div>
          <button
            className="secondary"
            data-testid="project-home-open-budget"
            onClick={() => navigate('/admin/project-quota')}
          >
            <Coins size={14} aria-hidden="true" />
            {t('projectHome.openBudget')}
          </button>
        </div>
        <div className="card usage-summary-card">
          <div className="card-label">{t('projectHome.optimization')}</div>
          <div className="card-value" data-testid="project-home-count-optimization">
            {loading ? '—' : activeOptimizations ?? '—'}
          </div>
          <div className="card-note">
            {overview
              ? t('projectHome.optimizationNote', { saving: formatMajor(estimatedSaving) })
              : t('projectHome.optimizationUnknown')}
          </div>
          <button
            className="secondary"
            data-testid="project-home-open-optimization"
            onClick={() => navigate('/admin/optimization')}
          >
            <TrendDown size={14} aria-hidden="true" />
            {t('projectHome.reviewOptimization')}
          </button>
        </div>
      </div>

      <div className="panel" data-testid="project-home-budget">
        <div className="panel-header">
          <h2>{t('projectHome.budgetTitle')}</h2>
        </div>
        {loading ? (
          <div className="loading">{t('common.loading')}</div>
        ) : quota ? (
          <>
            <p className="muted">
              {limit > 0
                ? t('projectHome.budgetSummary', {
                    spent: formatMoney(String(spent), currency),
                    limit: formatMoney(String(limit), currency),
                    remaining: formatMoney(String(remaining), currency),
                  })
                : t('projectHome.noSpendLimit')}
            </p>
            {limit > 0 && (
              <progress
                value={percent}
                max={100}
                data-testid="project-home-budget-progress"
                aria-label={t('projectHome.budgetProgress', { percent })}
              />
            )}
            {budgetExceeded && (
              <div className="error" data-testid="project-home-budget-exceeded">
                {t('projectHome.budgetExceeded')}
              </div>
            )}
            {budgetNear && (
              <div className="warning-banner" data-testid="project-home-budget-near">
                {t('projectHome.budgetNear', { percent })}
              </div>
            )}
            <div className="deploy-actions">
              <button
                className="secondary"
                data-testid="project-home-open-quota"
                onClick={() => navigate('/admin/project-quota')}
              >
                <Coins size={14} aria-hidden="true" />
                {t('projectHome.openBudget')}
              </button>
            </div>
          </>
        ) : (
          <div className="empty-state" data-testid="project-home-budget-unavailable">
            {t('projectHome.budgetUnknown')}
          </div>
        )}
      </div>

      <div className="panel" data-testid="project-home-shortcuts">
        <div className="panel-header">
          <h2>{t('projectHome.shortcutsTitle')}</h2>
        </div>
        <div className="deploy-actions">
          <button
            className="secondary"
            data-testid="project-home-open-members-shortcut"
            onClick={() => navigate('/admin/project-members')}
          >
            <Users size={14} aria-hidden="true" />
            {t('projectHome.reviewMembers')}
          </button>
          <button
            className="secondary"
            data-testid="project-home-open-join-requests-shortcut"
            onClick={() => navigate('/admin/join-requests')}
          >
            <UserPlus size={14} aria-hidden="true" />
            {t('projectHome.reviewJoinRequests')}
          </button>
          <button
            className="secondary"
            data-testid="project-home-open-quota-shortcut"
            onClick={() => navigate('/admin/project-quota')}
          >
            <Coins size={14} aria-hidden="true" />
            {t('projectHome.openBudget')}
          </button>
        </div>
      </div>
    </div>
  );
}
