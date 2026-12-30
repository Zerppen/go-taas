// Shared helpers for the observability workspace: URL-backed time ranges,
// paged reference lists, cross-page links and baseline math.

import { useCallback, useEffect, useMemo, useState } from 'react';
import type {
  ApiKeySummary,
  InferenceServiceSummary,
  ModelSummary,
  ObservabilityCard,
} from './api';
import type { SurfaceApi } from './surface';
import { useUrlState } from './url-state';

export const OPS_RANGE_PRESETS = [
  { id: '24h', hours: 24 },
  { id: '7d', hours: 7 * 24 },
  { id: '30d', hours: 30 * 24 },
  { id: 'custom', hours: 0 },
] as const;

export type OpsRange = { since: number; until: number; preset: string };

function parseRangeInstant(value: string, fallback: number): number {
  if (/^\d{9,}$/.test(value)) return parseInt(value, 10);
  const parsed = new Date(value).getTime();
  return Number.isFinite(parsed) ? Math.floor(parsed / 1000) : fallback;
}

/** toLocalInput formats unix seconds for a datetime-local input. */
export function toLocalInput(seconds: number): string {
  const date = new Date(seconds * 1000);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/** resolveRange turns a preset or custom pair into unix seconds. */
export function resolveOpsRange(preset: string, customSince: string, customUntil: string): OpsRange {
  const now = Math.floor(Date.now() / 1000);
  if (preset === 'custom') {
    // Cross-page links carry exact unix seconds; the datetime-local inputs
    // carry local wall-clock strings. Accept both.
    const until = parseRangeInstant(customUntil, now);
    const since = parseRangeInstant(customSince, until - 24 * 3600);
    return { preset, since, until };
  }
  const hours = OPS_RANGE_PRESETS.find((p) => p.id === preset)?.hours || 24;
  return { preset, since: now - hours * 3600, until: now };
}

/** useOpsRange keeps the selected range in the URL so it survives refresh. */
export function useOpsRange() {
  const url = useUrlState();
  const preset = url.get('range', '24h');
  const since = url.get('since');
  const until = url.get('until');
  const range = useMemo(() => resolveOpsRange(preset, since, until), [preset, since, until]);
  const sinceInput = toLocalInput(range.since);
  const untilInput = toLocalInput(range.until);

  const setPreset = useCallback(
    (next: string) => {
      url.update({
        range: next === '24h' ? null : next,
        since: null,
        until: null,
        'page.offset': null,
      });
    },
    [url],
  );

  const setCustom = useCallback(
    (nextSince: string, nextUntil: string) => {
      url.update({ range: 'custom', since: nextSince, until: nextUntil, 'page.offset': null });
    },
    [url],
  );

  return { url, preset, since: sinceInput, until: untilInput, range, setPreset, setCustom };
}

/** queryForRange writes the active range into a link/request query string. */
export function queryForRange(range: OpsRange): URLSearchParams {
  return new URLSearchParams({
    // Carry the exact resolved window so the next page shows the same
    // evidence, not a freshly recomputed relative range.
    range: 'custom',
    since: String(range.since),
    until: String(range.until),
  });
}

/** opsLink builds an in-console link with the current range and filters. */
export function opsLink(
  path: string,
  range: OpsRange,
  filters: Record<string, string | number | null | undefined> = {},
): string {
  const params = queryForRange(range);
  for (const [key, value] of Object.entries(filters)) {
    if (value !== null && value !== undefined && value !== '') params.set(key, String(value));
  }
  return `${path}?${params.toString()}`;
}

/** fetchAllPages walks a paged admin list until all rows are loaded. */
export async function fetchAllPages<T>(
  api: SurfaceApi,
  orgId: string,
  path: string,
  listKey: string,
  maxPages = 50,
): Promise<T[]> {
  const limit = 100;
  const out: T[] = [];
  for (let page = 0; page < maxPages; page += 1) {
    const offset = page * limit;
    const sep = path.includes('?') ? '&' : '?';
    const body = await api.get<Record<string, unknown>>(
      `${path}${sep}page.offset=${offset}&page.limit=${limit}`,
      orgId,
    );
    const rows = (body[listKey] as T[] | undefined) || [];
    out.push(...rows);
    const total = parseInt(String((body.pageMeta as { total?: string } | undefined)?.total || '0'), 10);
    if (rows.length < limit || out.length >= total) break;
  }
  return out;
}

export interface OpsOptions {
  models: ModelSummary[];
  keys: ApiKeySummary[];
  services: InferenceServiceSummary[];
  loading: boolean;
}

/** useOpsOptions loads complete model, API key and service option lists. */
export function useOpsOptions(api: SurfaceApi, orgId: string): OpsOptions {
  const [options, setOptions] = useState<OpsOptions>({
    models: [],
    keys: [],
    services: [],
    loading: true,
  });

  useEffect(() => {
    let cancelled = false;
    setOptions((prev) => ({ ...prev, loading: true }));
    Promise.all([
      fetchAllPages<ModelSummary>(api, orgId, '/api/v1/admin/models', 'models'),
      fetchAllPages<ApiKeySummary>(
        api,
        orgId,
        '/api/v1/admin/auth/api-keys?scope=all',
        'keys',
      ),
      fetchAllPages<InferenceServiceSummary>(
        api,
        orgId,
        '/api/v1/admin/inference-services',
        'services',
      ),
    ])
      .then(([models, keys, services]) => {
        if (!cancelled) setOptions({ models, keys, services, loading: false });
      })
      .catch(() => {
        if (!cancelled) setOptions((prev) => ({ ...prev, loading: false }));
      });
    return () => {
      cancelled = true;
    };
  }, [api, orgId]);

  return options;
}

/** pctDelta returns the relative change, or null when the baseline is 0. */
export function pctDelta(current: number, previous: number): number | null {
  if (previous === 0) return current === 0 ? 0 : null;
  return ((current - previous) / previous) * 100;
}

/** cardNumbers converts wire strings into baseline-comparable numbers. */
export function cardNumbers(cards: ObservabilityCard | null | undefined) {
  const requests = parseInt(cards?.requestCount || '0', 10) || 0;
  const errors = parseInt(cards?.errorCount || '0', 10) || 0;
  return {
    requests,
    errors,
    errorRate: requests ? (errors / requests) * 100 : 0,
    p95: parseInt(cards?.p95LatencyMs || '0', 10) || 0,
    p99: parseInt(cards?.p99LatencyMs || '0', 10) || 0,
    avg: parseInt(cards?.avgLatencyMs || '0', 10) || 0,
    tokensPerSec: parseInt(cards?.outputTokensPerSec || '0', 10) || 0,
    ttftP50: parseInt(cards?.ttftP50Ms || '0', 10) || 0,
    ttftP95: parseInt(cards?.ttftP95Ms || '0', 10) || 0,
  };
}
