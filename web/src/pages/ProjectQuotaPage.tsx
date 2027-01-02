// Project budget and quotas: the project console's cost-control surface.
//
// Project administrators can read and edit this project's monthly spend cap
// and runtime quotas (the server authorizes the project-admin role), but the
// organization console keeps the cross-project budget view. This page states
// what is spent and what is left for the current cycle, flags an exhausted
// or nearly exhausted budget, and offers one dialog to change every limit.

import { useCallback, useEffect, useState } from 'react';
import { Coins, PencilSimple } from '@phosphor-icons/react';
import { api } from '../api';
import { navigate } from '../router';
import { useOrg } from '../org';
import { useAdminScope } from '../admin-scope';
import { useI18n } from '../i18n';
import { ErrorBanner, Toast } from '../components';
import ProjectQuotaDialog from '../components/ProjectQuotaDialog';
import { displayCurrencyLabel, formatMoney } from '../display';

interface ProjectQuota {
  projectId?: string;
  projectName?: string;
  maxConcurrentRequests?: string | number;
  maxBatchJobsPerDay?: string | number;
  maxOutputTokensPerRequest?: string | number;
  maxTokensPerMinute?: string | number;
  maxInputTokens?: string | number;
  monthlySpendLimitCents?: string | number;
  spentThisCycleCents?: string | number;
  remainingCents?: string | number;
  updatedAt?: string | number;
  updatedByDisplayName?: string;
  updatedBy?: string;
}

function toNumber(value: string | number | undefined): number {
  if (value === undefined || value === null || value === '') return 0;
  const parsed = typeof value === 'number' ? value : Number.parseInt(String(value), 10);
  return Number.isFinite(parsed) ? parsed : 0;
}

export default function ProjectQuotaPage() {
  const { orgId } = useOrg();
  const { scope } = useAdminScope();
  const { t } = useI18n();
  const projectId = scope?.scopeType === 'project' ? scope.projectId || '' : '';
  const projectName = scope?.displayName || projectId;
  const [quota, setQuota] = useState<ProjectQuota | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [editing, setEditing] = useState(false);
  const [notice, setNotice] = useState('');

  const load = useCallback(async () => {
    if (!projectId) {
      setQuota(null);
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const data = await api.get<{ quota: ProjectQuota }>(
        `/api/v1/admin/tenancy/projects/${encodeURIComponent(projectId)}/quota`,
        orgId,
      );
      setQuota(data.quota || null);
    } catch (e) {
      setError(e instanceof Error ? e.message : t('projectBudget.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [orgId, projectId, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const limit = toNumber(quota?.monthlySpendLimitCents);
  const spent = toNumber(quota?.spentThisCycleCents);
  const remaining = limit > 0 ? Math.max(limit - spent, 0) : 0;
  const percent = limit > 0 ? Math.min(100, Math.round((spent / limit) * 100)) : 0;
  const exceeded = limit > 0 && spent >= limit;
  const near = limit > 0 && !exceeded && spent >= limit * 0.8;
  const currency = displayCurrencyLabel();

  const runtimeLimits: Array<{ testid: string; labelKey: string; value?: string | number }> = [
    { testid: 'concurrent', labelKey: 'projectBudget.concurrent', value: quota?.maxConcurrentRequests },
    { testid: 'batch', labelKey: 'projectBudget.batch', value: quota?.maxBatchJobsPerDay },
    { testid: 'output-tokens', labelKey: 'projectBudget.outputTokens', value: quota?.maxOutputTokensPerRequest },
    { testid: 'tpm', labelKey: 'projectBudget.tpm', value: quota?.maxTokensPerMinute },
    { testid: 'input-tokens', labelKey: 'projectBudget.inputTokens', value: quota?.maxInputTokens },
  ];

  return (
    <div className="page" data-testid="project-quota-page">
      <div className="page-header">
        <div>
          <h1>{t('projectBudget.title')}</h1>
          <div className="subtitle">{t('projectBudget.subtitle', { name: projectName })}</div>
        </div>
        <div className="deploy-actions">
          <button
            data-testid="project-quota-edit"
            disabled={!projectId || loading}
            onClick={() => setEditing(true)}
          >
            <PencilSimple size={15} aria-hidden="true" />
            {t('projectBudget.edit')}
          </button>
        </div>
      </div>

      {error && <ErrorBanner message={error} />}
      {!projectId && (
        <div className="empty-state" data-testid="project-quota-no-project">
          {t('projectBudget.noProject')}
        </div>
      )}

      {projectId && (
        <>
          <div className="panel" data-testid="project-quota-budget">
            <div className="panel-header">
              <h2>{t('projectBudget.budgetTitle')}</h2>
            </div>
            {loading ? (
              <div className="loading">{t('common.loading')}</div>
            ) : quota ? (
              <>
                <div className="usage-summary-row">
                  <div className="card usage-summary-card">
                    <div className="card-label">{t('projectBudget.monthlyLimit')}</div>
                    <div className="card-value" data-testid="project-quota-limit">
                      {limit > 0 ? formatMoney(String(limit), currency) : t('common.unlimited')}
                    </div>
                    <div className="card-note">{t('projectBudget.monthlyLimitNote')}</div>
                  </div>
                  <div className="card usage-summary-card">
                    <div className="card-label">{t('projectBudget.spent')}</div>
                    <div className="card-value" data-testid="project-quota-spent">
                      {formatMoney(String(spent), currency)}
                    </div>
                    <div className="card-note">{t('projectBudget.spentNote')}</div>
                  </div>
                  <div className="card usage-summary-card">
                    <div className="card-label">{t('projectBudget.remaining')}</div>
                    <div className="card-value" data-testid="project-quota-remaining">
                      {limit > 0 ? formatMoney(String(remaining), currency) : t('common.unlimited')}
                    </div>
                    <div className="card-note">{t('projectBudget.remainingNote')}</div>
                  </div>
                </div>
                {limit > 0 ? (
                  <>
                    <p className="muted" data-testid="project-quota-summary">
                      {t('projectBudget.budgetSummary', {
                        spent: formatMoney(String(spent), currency),
                        limit: formatMoney(String(limit), currency),
                      })}
                    </p>
                    <progress
                      value={percent}
                      max={100}
                      data-testid="project-quota-progress"
                      aria-label={t('projectBudget.progressAria', { percent })}
                    />
                    {exceeded && (
                      <div className="error" data-testid="project-quota-exceeded">
                        {t('projectBudget.exceeded')}
                      </div>
                    )}
                    {near && (
                      <div className="warning-banner" data-testid="project-quota-near">
                        {t('projectBudget.near', { percent })}
                      </div>
                    )}
                  </>
                ) : (
                  <div className="muted" data-testid="project-quota-no-limit">
                    {t('projectBudget.noLimit')}
                  </div>
                )}
                {quota.updatedAt && Number(quota.updatedAt) > 0 && (
                  <div className="muted small" data-testid="project-quota-updated">
                    {t('projectBudget.updatedBy', {
                      name: quota.updatedByDisplayName || quota.updatedBy || '—',
                      time: new Date(Number(quota.updatedAt) * 1000).toLocaleString(),
                    })}
                  </div>
                )}
              </>
            ) : (
              <div className="empty-state">{t('projectBudget.loadFailed')}</div>
            )}
          </div>

          <div className="panel" data-testid="project-quota-limits">
            <div className="panel-header">
              <h2>{t('projectBudget.limitsTitle')}</h2>
            </div>
            <p className="muted">{t('projectBudget.limitsNote')}</p>
            {loading ? (
              <div className="loading">{t('common.loading')}</div>
            ) : quota ? (
              <div className="usage-summary-row">
                {runtimeLimits.map((item) => {
                  const value = toNumber(item.value);
                  return (
                    <div className="card usage-summary-card" key={item.testid}>
                      <div className="card-label">{t(item.labelKey)}</div>
                      <div
                        className="card-value"
                        data-testid={`project-quota-limit-${item.testid}`}
                      >
                        {value > 0 ? value : t('common.unlimited')}
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : (
              <div className="empty-state">{t('projectBudget.loadFailed')}</div>
            )}
          </div>

          <div className="panel" data-testid="project-quota-open-optimization">
            <div className="panel-header">
              <h2>{t('projectBudget.optimizationTitle')}</h2>
            </div>
            <p className="muted">{t('projectBudget.optimizationNote')}</p>
            <div className="deploy-actions">
              <button
                className="secondary"
                data-testid="project-quota-open-optimization-button"
                onClick={() => navigate('/admin/optimization')}
              >
                <Coins size={14} aria-hidden="true" />
                {t('projectBudget.openOptimization')}
              </button>
            </div>
          </div>
        </>
      )}

      {editing && projectId && (
        <ProjectQuotaDialog
          orgId={orgId}
          projectId={projectId}
          projectName={projectName}
          onClose={() => setEditing(false)}
          onDone={() => {
            setNotice(t('projectBudget.saved'));
            void load();
          }}
        />
      )}
      <Toast message={notice} onDismiss={() => setNotice('')} testId="project-quota-toast" />
    </div>
  );
}
