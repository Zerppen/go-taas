// ProjectQuotaDialog edits a project's spend cap and runtime quotas. It is
// shared by the organization project registry and the project console's
// budget page so both surfaces edit the same server contract.

import { useEffect, useState } from 'react';
import { api } from '../api';
import { useI18n } from '../i18n';
import { Dialog, ErrorBanner } from '../components';

export default function ProjectQuotaDialog({
  orgId,
  projectId,
  projectName,
  onClose,
  onDone,
}: {
  orgId: string;
  projectId: string;
  projectName?: string;
  onClose: () => void;
  onDone?: (name: string) => void;
}) {
  const { t } = useI18n();
  const [maxConcurrent, setMaxConcurrent] = useState('');
  const [maxBatch, setMaxBatch] = useState('');
  const [maxTokens, setMaxTokens] = useState('');
  const [maxTpm, setMaxTpm] = useState('');
  const [maxInput, setMaxInput] = useState('');
  const [maxSpend, setMaxSpend] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const name = projectName || projectId;

  useEffect(() => {
    api
      .get<{ quota: Record<string, string> }>(
        `/api/v1/admin/tenancy/projects/${projectId}/quota`,
        orgId,
      )
      .then((d) => {
        setMaxConcurrent(String(d.quota.maxConcurrentRequests || '0'));
        setMaxBatch(String(d.quota.maxBatchJobsPerDay || '0'));
        setMaxTokens(String(d.quota.maxOutputTokensPerRequest || '0'));
        setMaxTpm(String(d.quota.maxTokensPerMinute || '0'));
        setMaxInput(String(d.quota.maxInputTokens || '0'));
        setMaxSpend(String(d.quota.monthlySpendLimitCents || '0'));
      })
      .catch((e) => setError(e instanceof Error ? e.message : t('projects.quotaLoadFailed')))
      .finally(() => setLoading(false));
  }, [api, orgId, projectId, t]);

  const save = async () => {
    setSaving(true);
    setError('');
    try {
      await api.patch(`/api/v1/admin/tenancy/projects/${projectId}/quota`, orgId, {
        maxConcurrentRequests: maxConcurrent || '0',
        maxBatchJobsPerDay: maxBatch || '0',
        maxOutputTokensPerRequest: maxTokens || '0',
        maxTokensPerMinute: maxTpm || '0',
        maxInputTokens: maxInput || '0',
        monthlySpendLimitCents: maxSpend || '0',
      });
      onDone?.(name);
      onClose();
    } catch (e) {
      setError(e instanceof Error ? e.message : t('projects.quotaSaveFailed'));
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog
      title={t('projects.quotaTitle', { name })}
      onClose={onClose}
      testId="project-quota-dialog"
    >
      {error && <ErrorBanner message={error} />}
      {loading ? (
        <div className="loading">{t('common.loading')}</div>
      ) : (
        <div className="form">
          <label>
            {t('projects.quotaConcurrent')}
            <input data-testid="quota-concurrent" value={maxConcurrent}
              onChange={(e) => setMaxConcurrent(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaBatch')}
            <input data-testid="quota-batch" value={maxBatch}
              onChange={(e) => setMaxBatch(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaTokens')}
            <input data-testid="quota-tokens" value={maxTokens}
              onChange={(e) => setMaxTokens(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaTpm')}
            <input data-testid="quota-tpm" value={maxTpm}
              onChange={(e) => setMaxTpm(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaInput')}
            <input data-testid="quota-input" value={maxInput}
              onChange={(e) => setMaxInput(e.target.value)} />
          </label>
          <label>
            {t('projects.quotaSpend')}
            <input data-testid="quota-spend" value={maxSpend}
              onChange={(e) => setMaxSpend(e.target.value)} />
          </label>
        </div>
      )}
      <div className="dialog-actions">
        <button className="secondary" onClick={onClose}>{t('common.cancel')}</button>
        <button data-testid="quota-save" disabled={saving || loading} onClick={() => void save()}>
          {saving ? t('common.working') : t('common.save')}
        </button>
      </div>
    </Dialog>
  );
}
