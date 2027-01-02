// Quota input validation shared by the project budget dialog and the
// project member quota dialog. The bounds mirror ValidateQuota in
// services/tenancy/quota.go: a value is either 0 (unlimited) or inside the
// documented range. Rejecting bad input in the console matters because
// coercing an empty or malformed field to 0 would silently switch a guard
// rail to "unlimited".

export type QuotaFieldKey =
  | 'maxConcurrentRequests'
  | 'maxBatchJobsPerDay'
  | 'maxOutputTokensPerRequest'
  | 'maxTokensPerMinute'
  | 'maxInputTokens'
  | 'monthlySpendLimitCents';

export interface QuotaBounds {
  // The smallest positive value allowed; 0 always means unlimited.
  min: number;
  // The largest positive value allowed; null means no upper bound.
  max: number | null;
}

export const QUOTA_FIELDS: QuotaFieldKey[] = [
  'maxConcurrentRequests',
  'maxBatchJobsPerDay',
  'maxOutputTokensPerRequest',
  'maxTokensPerMinute',
  'maxInputTokens',
  'monthlySpendLimitCents',
];

export const QUOTA_BOUNDS: Record<QuotaFieldKey, QuotaBounds> = {
  maxConcurrentRequests: { min: 1, max: 10000 },
  maxBatchJobsPerDay: { min: 1, max: 10000 },
  maxOutputTokensPerRequest: { min: 64, max: 32768 },
  maxTokensPerMinute: { min: 1, max: 10000000 },
  maxInputTokens: { min: 1, max: 1000000 },
  monthlySpendLimitCents: { min: 0, max: null },
};

export type ParsedQuota =
  | { ok: true; value: number }
  | { ok: false; kind: 'integer' | 'range' };

// parseQuotaValue parses one raw input into a quota value. It only accepts
// plain non-negative integers: empty input, negative numbers, decimals and
// garbage are rejected instead of being coerced through Number().
export function parseQuotaValue(key: QuotaFieldKey, raw: string): ParsedQuota {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) {
    return { ok: false, kind: 'integer' };
  }
  const value = Number(trimmed);
  if (!Number.isSafeInteger(value)) {
    return { ok: false, kind: 'integer' };
  }
  if (value === 0) {
    return { ok: true, value };
  }
  const { min, max } = QUOTA_BOUNDS[key];
  if (value < min || (max !== null && value > max)) {
    return { ok: false, kind: 'range' };
  }
  return { ok: true, value };
}
