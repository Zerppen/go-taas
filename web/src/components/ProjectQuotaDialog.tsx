// ProjectQuotaDialog edits a project's spend cap and runtime quotas. It is
// shared by the organization project registry and the project console's
// budget page so both surfaces edit the same server contract.

import { useEffect, useState } from 'react';
import { api } from '../api';
import { useI18n } from '../i18n';
import { Dialog, ErrorBanner } from '../components';
import {
  QUOTA_BOUNDS,
  QUOTA_FIELDS,
  parseQuotaValue,
  type QuotaFieldKey,
} from '../quota';

const FIELDS: Array<{ key: QuotaFieldKey; labelKey: string; testId: string }> = [
  { key: 'maxConcurrentRequests', labelKey: 'projects.quotaConcurrent', testId: 'quota-concurrent' },
  { key: 'maxBatchJobsPerDay', labelKey: 'projects.quotaBatch', testId: 'quota-batch' },
  { key: 'maxOutputTokensPerRequest', labelKey: 'projects.quotaTokens', testId: 'quota-tokens' },
  { key: 'maxTokensPerMinute', labelKey: 'projects.quotaTpm', testId: 'quota-tpm' },
  { key: 'maxInputTokens', labelKey: 'projects.quotaInput', testId: 'quota-input' },
  { key: 'monthlySpendLimitCents', labelKey: 'projects.quotaSpend', testId: 'quota-spend' },
];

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
  const [values, setValues] = useState<Record<QuotaFieldKey, string>>({
    maxConcurrentRequests: '',
    maxBatchJobsPerDay: '',
    maxOutputTokensPerRequest: '',
    maxTokensPerMinute: '',
    maxInputTokens: '',
    monthlySpendLimitCents: '',
  });
  const [fieldErrors, setFieldErrors] = useState<Partial<Record<QuotaFieldKey, string>>>({});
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
        setValues({
          maxConcurrentRequests: String(d.quota.maxConcurrentRequests || '0'),
          maxBatchJobsPerDay: String(d.quota.maxBatchJobsPerDay || '0'),
          maxOutputTokensPerRequest: String(d.quota.maxOutputTokensPerRequest || '0'),
          maxTokensPerMinute: String(d.quota.maxTokensPerMinute || '0'),
          maxInputTokens: String(d.quota.maxInputTokens || '0'),
          monthlySpendLimitCents: String(d.quota.monthlySpendLimitCents || '0'),
        });
      })
      .catch((e) => setError(e instanceof Error ? e.message : t('projects.quotaLoadFailed')))
      .finally(() => setLoading(false));
  }, [api, orgId, projectId, t]);

  const setField = (key: QuotaFieldKey, value: string) => {
    setValues((previous) => ({ ...previous, [key]: value }));
    setFieldErrors((previous) => {
      if (!previous[key]) return previous;
      const next = { ...previous };
      delete next[key];
      return next;
    });
  };

  // validate mirrors the server's ValidateQuota ranges. Returning null keeps
  // the PATCH from firing: an empty or malformed field must never be sent as
  // 0, which the server reads as "unlimited".
  const validate = (): Record<QuotaFieldKey, number> | null => {
    const nextErrors: Partial<Record<QuotaFieldKey, string>> = {};
    const parsed: Partial<Record<QuotaFieldKey, number>> = {};
    for (const key of QUOTA_FIELDS) {
      const result = parseQuotaValue(key, values[key]);
      if (!result.ok) {
        if (result.kind === 'range') {
          const bounds = QUOTA_BOUNDS[key];
          nextErrors[key] = t('quota.rangeError', {
            lo: bounds.min,
            hi: bounds.max ?? 0,
          });
        } else {
          nextErrors[key] = t('quota.nonNegativeInteger');
        }
        continue;
      }
      parsed[key] = result.value;
    }
    setFieldErrors(nextErrors);
    if (Object.keys(nextErrors).length > 0) return null;
    return parsed as Record<QuotaFieldKey, number>;
  };

  const save = async () => {
    setError('');
    const payload = validate();
    if (!payload) return;
    setSaving(true);
    try {
      await api.patch(`/api/v1/admin/tenancy/projects/${projectId}/quota`, orgId, payload);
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
          {FIELDS.map((field) => (
            <label key={field.key}>
              {t(field.labelKey)}
              <input
                data-testid={field.testId}
                value={values[field.key]}
                aria-invalid={fieldErrors[field.key] ? true : undefined}
                onChange={(e) => setField(field.key, e.target.value)}
              />
              {fieldErrors[field.key] && (
                <span
                  className="error-text"
                  role="alert"
                  data-testid={`${field.testId}-error`}
                >
                  {fieldErrors[field.key]}
                </span>
              )}
            </label>
          ))}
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
