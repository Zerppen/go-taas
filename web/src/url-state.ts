// URL-backed list state. Filters, paging and sorting live in the query string
// so a filtered list is shareable, survives a refresh and works with the
// browser's back and forward buttons.

import { useCallback, useEffect, useMemo, useState } from 'react';
import { navigate, replace, useLocationSearch } from './router';

export type QueryValue = string | number | null | undefined;

export interface UrlState {
  /** Current query parameters. */
  params: URLSearchParams;
  /** get returns a string parameter, or the fallback when it is absent. */
  get: (key: string, fallback?: string) => string;
  /** update writes several parameters at once; empty values remove them. */
  update: (changes: Record<string, QueryValue>, options?: { replace?: boolean }) => void;
  /** setPage writes page.offset and clears it on the first page. */
  setOffset: (offset: number) => void;
}

/** useUrlState exposes the query string as list state. */
export function useUrlState(): UrlState {
  const search = useLocationSearch();
  const params = useMemo(() => new URLSearchParams(search), [search]);

  const update = useCallback(
    (changes: Record<string, QueryValue>, options?: { replace?: boolean }) => {
      const next = new URLSearchParams(window.location.search);
      for (const [key, value] of Object.entries(changes)) {
        if (value === null || value === undefined || value === '') next.delete(key);
        else next.set(key, String(value));
      }
      const query = next.toString();
      const url = `${window.location.pathname}${query ? `?${query}` : ''}`;
      if (options?.replace) replace(url);
      else navigate(url);
    },
    [],
  );

  const setOffset = useCallback(
    (offset: number) => {
      update({ 'page.offset': offset > 0 ? String(offset) : null });
    },
    [update],
  );

  const get = useCallback((key: string, fallback = '') => params.get(key) ?? fallback, [params]);

  return { params, get, update, setOffset };
}

/** useDebouncedValue delays a fast-changing value, such as a search box. */
export function useDebouncedValue<T>(value: T, delayMs = 250): T {
  const [debounced, setDebounced] = useState(value);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(value), delayMs);
    return () => window.clearTimeout(timer);
  }, [value, delayMs]);
  return debounced;
}

/** offsetFromParam parses page.offset defensively. */
export function offsetFromParam(value: string | undefined, limit: number): number {
  const parsed = Number.parseInt(value || '0', 10);
  if (!Number.isFinite(parsed) || parsed < 0) return 0;
  // Snap to a page boundary so a hand-edited URL cannot request a partial page.
  return Math.floor(parsed / limit) * limit;
}
