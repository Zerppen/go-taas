// End-user workspace: the landing page of the end-user console.
//
// The end-user console used to open on the usage report, which answers
// "what did I spend" but not "what should I do next". This workspace
// answers the next-step questions before the report does: whether an
// organization and an API key are in place, what balance and this month's
// usage look like, and whether join requests or notifications need
// attention. Every panel reads an existing user-surface endpoint and
// degrades independently: a failed source is shown as an unknown value
// with a partial-failure banner, never as a misleading zero.

import { useCallback, useEffect, useState } from 'react';
import {
  Bell,
  BookOpen,
  Coins,
  Key,
  Play,
  Rocket,
  UserPlus,
} from '@phosphor-icons/react';
import { useApi } from '../../surface';
import { useOrg } from '../../org';
import { useI18n } from '../../i18n';
import { navigate } from '../../router';
import { ErrorBanner } from '../../components';
import {
  formatMoney,
  formatMicros,
  displayCurrencyLabel,
} from '../../display';
import type {
  ApiKeySummary,
  BalanceResponse,
  MyOrganization,
  MyProject,
  UsageDashboardResponse,
} from '../../api';
import { rangeFor } from './UsagePage';

interface JoinRequestSummary {
  requestId: string;
  targetType: string;
  targetId: string;
  status: string;
  message: string;
  createdAt: string;
}

interface UnreadResponse {
  unreadCount: string;
}

interface WorkspaceState {
  organizations?: MyOrganization[];
  projects?: MyProject[];
  requests?: JoinRequestSummary[];
  keys?: ApiKeySummary[];
  balance?: BalanceResponse | null;
  usage?: UsageDashboardResponse | null;
  unread?: number;
  unavailable: string[];
}

// toNumber reads the int64-as-decimal-string fields the user APIs return.
function toNumber(value: string | number | undefined): number {
  if (value === undefined || value === null || value === '') return 0;
  const parsed = typeof value === 'number' ? value : Number.parseInt(String(value), 10);
  return Number.isFinite(parsed) ? parsed : 0;
}

function isUsableKey(key: ApiKeySummary): boolean {
  if (key.revoked) return false;
  if (!key.expiresAt || key.expiresAt === '0') return true;
  const expires = Number.parseInt(key.expiresAt, 10);
  return Number.isFinite(expires) ? expires * 1000 > Date.now() : true;
}

export default function UserHomePage() {
  const api = useApi();
  const { orgId } = useOrg();
  const { t } = useI18n();
  const [state, setState] = useState<WorkspaceState>({ unavailable: [] });
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    setLoading(true);
    const month = rangeFor('month', '', '');
    const usagePath = `/api/v1/metering/usage-dashboard?since=${month.since}&until=${month.until}&group_by=model`;

    const [orgResult, projectResult, requestResult, keyResult, balanceResult, usageResult, unreadResult] =
      await Promise.allSettled([
        api.get<{ organizations?: MyOrganization[] }>('/api/v1/tenancy/my-organizations', orgId),
        orgId
          ? api.get<{ projects?: MyProject[] }>('/api/v1/tenancy/my-projects', orgId)
          : Promise.resolve(null),
        api.get<{ requests?: JoinRequestSummary[] }>('/api/v1/tenancy/join-requests', orgId),
        orgId
          ? api.get<{ keys?: ApiKeySummary[] }>('/api/v1/auth/api-keys?page.limit=100', orgId)
          : Promise.resolve(null),
        orgId
          ? api.get<BalanceResponse>('/api/v1/billing/balance', orgId)
          : Promise.resolve(null),
        orgId
          ? api.get<UsageDashboardResponse>(usagePath, orgId)
          : Promise.resolve(null),
        orgId
          ? api.get<UnreadResponse>('/api/v1/notifications/unread-count', orgId)
          : Promise.resolve(null),
      ]);

    const unavailable: string[] = [];
    const next: WorkspaceState = { unavailable };

    if (orgResult.status === 'fulfilled') {
      next.organizations = orgResult.value.organizations || [];
    } else {
      unavailable.push(t('userHome.sourceOrganizations'));
    }

    if (orgId) {
      if (projectResult.status === 'fulfilled') {
        if (projectResult.value) next.projects = projectResult.value.projects || [];
      } else {
        unavailable.push(t('userHome.sourceProjects'));
      }
      if (requestResult.status === 'fulfilled') {
        next.requests = requestResult.value.requests || [];
      } else {
        unavailable.push(t('userHome.sourceRequests'));
      }
      if (keyResult.status === 'fulfilled') {
        if (keyResult.value) next.keys = keyResult.value.keys || [];
      } else {
        unavailable.push(t('userHome.sourceKeys'));
      }
      if (balanceResult.status === 'fulfilled') {
        // An unfunded account is a normal onboarding state: the billing
        // service reports hasAccount=false instead of failing the request.
        if (balanceResult.value) {
          next.balance = balanceResult.value.hasAccount === false ? null : balanceResult.value;
        }
      } else {
        unavailable.push(t('userHome.sourceBilling'));
      }
      if (usageResult.status === 'fulfilled') {
        if (usageResult.value) next.usage = usageResult.value;
      } else {
        unavailable.push(t('userHome.sourceUsage'));
      }
      if (unreadResult.status === 'fulfilled') {
        if (unreadResult.value) next.unread = toNumber(unreadResult.value.unreadCount);
      } else {
        unavailable.push(t('userHome.sourceNotifications'));
      }
    }

    setState(next);
    setLoading(false);
  }, [api, orgId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const currentOrg = (state.organizations || []).find((o) => o.organizationId === orgId);
  const currentProject =
    (state.projects || []).find((p) => p.organizationId === orgId) || (state.projects || [])[0];
  const activeKeys = state.keys ? state.keys.filter(isUsableKey).length : undefined;
  const pendingRequests = state.requests
    ? state.requests.filter((r) => r.status === 'pending')
    : undefined;
  const balance = state.balance;
  const balanceAvailable = Boolean(balance && balance.hasAccount !== false);
  const currency = balance?.currency || state.usage?.cards?.currency || displayCurrencyLabel();
  const cycleSpent = balance?.spentThisCycleCents ?? balance?.usedThisCycleCents;
  const balanceValue = balanceAvailable
    ? balance!.mode === 'postpaid'
      ? formatMoney(balance!.monthlyQuotaCents, currency)
      : formatMoney(balance!.balanceCents, currency)
    : '—';
  const balanceEmpty =
    balanceAvailable &&
    balance!.mode !== 'postpaid' &&
    toNumber(balance!.balanceCents) <= 0;
  const balanceLabelKey = balance?.mode === 'postpaid'
    ? 'userHome.monthlyQuota'
    : 'userHome.availableBalance';

  const cards = state.usage?.cards;
  const monthCost = cards ? formatMicros(cards.totalCostMicros, cards.currency) : '—';
  const monthTokens = cards
    ? toNumber(cards.promptTokens) + toNumber(cards.completionTokens)
    : undefined;
  const monthRequests = cards ? toNumber(cards.requestCount) : undefined;

  const subtitle = currentOrg
    ? currentProject
      ? t('userHome.subtitleWithProject', {
          org: currentOrg.displayName || currentOrg.organizationId,
          project: currentProject.displayName || currentProject.projectId,
        })
      : t('userHome.subtitleWithOrg', {
          org: currentOrg.displayName || currentOrg.organizationId,
        })
    : t('userHome.subtitle');

  return (
    <div className="page" data-testid="user-home-page">
      <div className="page-header">
        <div>
          <h1>{t('userHome.title')}</h1>
          <div className="subtitle">{subtitle}</div>
        </div>
        <div className="deploy-actions">
          <button
            className="secondary"
            data-testid="user-home-open-playground"
            onClick={() => navigate('/playground')}
          >
            <Play size={15} aria-hidden="true" />
            {t('userHome.openPlayground')}
          </button>
          <button
            data-testid="user-home-open-quickstart"
            onClick={() => navigate('/quickstart')}
          >
            <Rocket size={15} aria-hidden="true" />
            {t('userHome.openQuickstart')}
          </button>
        </div>
      </div>

      {state.unavailable.length > 0 && (
        <ErrorBanner
          message={t('userHome.partialFailure', { sources: state.unavailable.join(', ') })}
        />
      )}

      {!orgId && (
        <div className="panel" data-testid="user-home-no-org">
          <h2>{t('userHome.noOrgTitle')}</h2>
          <p className="muted">{t('userHome.noOrgBody')}</p>
          <div className="actions">
            <button
              data-testid="user-home-request-org"
              onClick={() => navigate('/my-requests')}
            >
              <UserPlus size={15} aria-hidden="true" />
              {t('userHome.requestOrg')}
            </button>
            <button
              className="secondary"
              data-testid="user-home-open-my-org"
              onClick={() => navigate('/my-org')}
            >
              {t('userHome.openMyOrg')}
            </button>
          </div>
        </div>
      )}

      {orgId && (
        <div className="usage-summary-row" data-testid="user-home-summary">
          <div className="card usage-summary-card">
            <div className="card-label">{t(balanceLabelKey)}</div>
            <div className="card-value" data-testid="user-home-balance">
              {loading ? '—' : balanceValue}
            </div>
            <div
              className={balanceEmpty ? 'card-note home-warn' : 'card-note'}
              data-testid="user-home-balance-note"
            >
              {loading
                ? t('common.loading')
                : balanceAvailable
                  ? cycleSpent !== undefined
                    ? t('userHome.balanceSpentNote', {
                        spent: formatMoney(cycleSpent, currency),
                      })
                    : t('userHome.balanceReady')
                  : t('userHome.noBillingAccount')}
            </div>
            <button
              className="secondary"
              data-testid="user-home-open-billing"
              onClick={() => navigate('/billing')}
            >
              <Coins size={14} aria-hidden="true" />
              {t('userHome.openBilling')}
            </button>
          </div>

          <div className="card usage-summary-card">
            <div className="card-label">{t('userHome.thisMonth')}</div>
            <div className="card-value" data-testid="user-home-month-spend">
              {loading ? '—' : monthCost}
            </div>
            <div className="card-note">
              {loading
                ? t('common.loading')
                : cards
                  ? t('userHome.monthUsageNote', {
                      tokens: (monthTokens || 0).toLocaleString(),
                      requests: (monthRequests || 0).toLocaleString(),
                    })
                  : t('userHome.usageUnknown')}
            </div>
            <button
              className="secondary"
              data-testid="user-home-open-usage"
              onClick={() => navigate('/usage')}
            >
              {t('userHome.openUsage')}
            </button>
          </div>

          <div className="card usage-summary-card">
            <div className="card-label">{t('userHome.pendingRequests')}</div>
            <div
              className="card-value"
              data-testid="user-home-pending-requests"
            >
              {loading ? '—' : pendingRequests?.length ?? '—'}
            </div>
            <div className="card-note">
              {loading
                ? t('common.loading')
                : pendingRequests === undefined
                  ? t('userHome.requestsUnknown')
                  : pendingRequests.length > 0
                    ? t('userHome.pendingRequestsNote')
                    : t('userHome.noPendingRequests')}
            </div>
            <button
              className="secondary"
              data-testid="user-home-open-requests"
              onClick={() => navigate('/my-requests')}
            >
              <UserPlus size={14} aria-hidden="true" />
              {t('userHome.manageRequests')}
            </button>
          </div>

          <div className="card usage-summary-card">
            <div className="card-label">{t('userHome.notifications')}</div>
            <div className="card-value" data-testid="user-home-unread">
              {loading ? '—' : state.unread ?? '—'}
            </div>
            <div className="card-note">
              {loading
                ? t('common.loading')
                : state.unread === undefined
                  ? t('userHome.notificationsUnknown')
                  : state.unread > 0
                    ? t('userHome.unreadNote')
                    : t('userHome.noUnread')}
            </div>
            <button
              className="secondary"
              data-testid="user-home-open-notifications"
              onClick={() => navigate('/notifications')}
            >
              <Bell size={14} aria-hidden="true" />
              {t('userHome.openNotifications')}
            </button>
          </div>
        </div>
      )}

      {orgId && (
        <div className="panel" data-testid="user-home-setup">
          <div className="panel-header">
            <h2>{t('userHome.setupTitle')}</h2>
          </div>
          <div className="home-setup">
            <div
              className={activeKeys ? 'home-setup-row done' : 'home-setup-row'}
              data-testid="user-home-setup-key"
            >
              <span className={activeKeys ? 'home-setup-icon done' : 'home-setup-icon'}>
                <Key size={17} weight="duotone" aria-hidden="true" />
              </span>
              <div className="home-setup-body">
                <div className="home-setup-title">
                  {activeKeys === undefined
                    ? t('userHome.setupKeyLoading')
                    : activeKeys > 0
                      ? t('userHome.setupKeyReady')
                      : t('userHome.setupKeyTodo')}
                </div>
                <div className="muted small">
                  {activeKeys === undefined
                    ? t('userHome.setupKeyUnknown')
                    : activeKeys > 0
                      ? t('userHome.setupKeyReadyNote', { count: activeKeys })
                      : t('userHome.setupKeyTodoNote')}
                </div>
              </div>
              <div className="actions">
                <button
                  className="secondary"
                  data-testid="user-home-setup-manage-keys"
                  onClick={() => navigate('/api-keys')}
                >
                  {t('userHome.manageKeys')}
                </button>
                {activeKeys === 0 && (
                  <button
                    data-testid="user-home-setup-create-key"
                    onClick={() => navigate('/quickstart')}
                  >
                    {t('userHome.createKey')}
                  </button>
                )}
              </div>
            </div>

            <div className="home-setup-row" data-testid="user-home-setup-call">
              <span className="home-setup-icon">
                <Play size={17} weight="duotone" aria-hidden="true" />
              </span>
              <div className="home-setup-body">
                <div className="home-setup-title">{t('userHome.setupCallTitle')}</div>
                <div className="muted small">{t('userHome.setupCallNote')}</div>
              </div>
              <div className="actions">
                <button
                  className="secondary"
                  data-testid="user-home-setup-docs"
                  onClick={() => navigate('/docs')}
                >
                  <BookOpen size={14} aria-hidden="true" />
                  {t('userHome.openDocs')}
                </button>
                <button
                  data-testid="user-home-setup-playground"
                  onClick={() => navigate('/playground')}
                >
                  <Play size={14} aria-hidden="true" />
                  {t('userHome.openPlayground')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
