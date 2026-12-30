// Saved list filters, stored per browser.
//
// A saved view is a named query string for one list page. It is deliberately
// local to the browser: filters often include a personal investigation
// slice, and the backend has no saved-view resource. Applying a view writes
// the URL, so the page's existing URL-state logic loads it exactly like a
// shared link.

import { useEffect, useMemo, useState } from 'react';
import { BookmarkSimple, Trash } from '@phosphor-icons/react';
import { Dialog } from '../components';
import { useI18n } from '../i18n';
import { navigate } from '../router';

interface SavedView {
  id: string;
  name: string;
  query: string;
}

function storageKeyFor(key: string): string {
  return `taas.savedViews.${key}`;
}

function readViews(key: string): SavedView[] {
  try {
    const raw = window.localStorage.getItem(storageKeyFor(key));
    const parsed = raw ? (JSON.parse(raw) as unknown) : [];
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(
      (view): view is SavedView =>
        !!view &&
        typeof view === 'object' &&
        typeof (view as SavedView).id === 'string' &&
        typeof (view as SavedView).name === 'string' &&
        typeof (view as SavedView).query === 'string',
    );
  } catch {
    return [];
  }
}

export function SavedViews({ storageKey, testId }: { storageKey: string; testId?: string }) {
  const { t } = useI18n();
  const [views, setViews] = useState<SavedView[]>(() => readViews(storageKey));
  const [selected, setSelected] = useState('');
  const [naming, setNaming] = useState(false);
  const [name, setName] = useState('');
  const [error, setError] = useState('');

  useEffect(() => {
    setViews(readViews(storageKey));
    setSelected('');
  }, [storageKey]);

  const currentQuery = useMemo(() => {
    if (typeof window === 'undefined') return '';
    const params = new URLSearchParams(window.location.search);
    params.delete('page.offset');
    const query = params.toString();
    return query ? `?${query}` : '';
  }, [naming]);

  const persist = (next: SavedView[]) => {
    setViews(next);
    try {
      window.localStorage.setItem(storageKeyFor(storageKey), JSON.stringify(next));
    } catch {
      // Private mode or a full quota: the views still apply for this
      // session, they just do not survive a reload.
    }
  };

  const apply = (id: string) => {
    setSelected(id);
    const view = views.find((v) => v.id === id);
    if (view) navigate(`${window.location.pathname}${view.query}`);
  };

  const save = () => {
    const trimmed = name.trim();
    if (!trimmed) {
      setError(t('savedViews.nameRequired'));
      return;
    }
    const next = [
      ...views.filter((v) => v.name !== trimmed),
      { id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`, name: trimmed, query: currentQuery },
    ];
    persist(next);
    setSelected(next.find((v) => v.name === trimmed)?.id || '');
    setNaming(false);
    setName('');
    setError('');
  };

  const remove = () => {
    if (!selected) return;
    const next = views.filter((v) => v.id !== selected);
    persist(next);
    setSelected('');
  };

  return (
    <div className="saved-views" data-testid={testId || 'saved-views'}>
      <BookmarkSimple size={16} aria-hidden="true" />
      <select
        aria-label={t('savedViews.select')}
        value={selected}
        data-testid="saved-view-select"
        onChange={(e) => apply(e.target.value)}
      >
        <option value="">{t('savedViews.select')}</option>
        {views.map((view) => (
          <option key={view.id} value={view.id}>
            {view.name}
          </option>
        ))}
      </select>
      <button
        type="button"
        className="secondary"
        data-testid="saved-view-save"
        onClick={() => {
          setName('');
          setError('');
          setNaming(true);
        }}
      >
        {t('savedViews.save')}
      </button>
      {selected && (
        <button
          type="button"
          className="ghost"
          aria-label={t('savedViews.remove')}
          title={t('savedViews.remove')}
          data-testid="saved-view-delete"
          onClick={remove}
        >
          <Trash size={15} aria-hidden="true" />
        </button>
      )}
      {naming && (
        <Dialog title={t('savedViews.saveTitle')} onClose={() => setNaming(false)} testId="saved-view-dialog">
          <label>
            <span>{t('savedViews.nameLabel')}</span>
            <input
              autoFocus
              value={name}
              placeholder={t('savedViews.namePlaceholder')}
              data-testid="saved-view-name-input"
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') save();
              }}
            />
          </label>
          {error && <div className="error">{error}</div>}
          <p className="muted small">{t('savedViews.saveHint')}</p>
          <div className="dialog-actions">
            <button type="button" className="secondary" onClick={() => setNaming(false)}>
              {t('common.cancel')}
            </button>
            <button type="button" onClick={save} data-testid="saved-view-confirm">
              {t('savedViews.confirm')}
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
