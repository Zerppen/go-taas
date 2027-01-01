// Command palette: a keyboard-first way to jump to any console page.
//
// The palette reads the same navigation model the shell renders, so a page
// added to the admin navigation is searchable without a second registry.
// It is global within the shell, and only navigates: it never executes an
// action or changes data.

import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react';
import { MagnifyingGlass } from '@phosphor-icons/react';
import { Dialog } from '../components';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import type { NavCategory, NavItem } from '../shells/nav';

interface CommandEntry {
  category: NavCategory;
  item: NavItem;
}

export function CommandPalette({
  categories,
  onClose,
}: {
  categories: NavCategory[];
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const listRef = useRef<HTMLDivElement>(null);

  const entries = useMemo<CommandEntry[]>(() => {
    const needle = query.trim().toLowerCase();
    const all = categories.flatMap((category) =>
      category.items.map((item) => ({ category, item })),
    );
    if (!needle) return all;
    return all.filter(({ category, item }) => {
      const haystack = [
        t(item.labelKey),
        t(category.labelKey),
        item.path,
        item.groupKey ? t(item.groupKey) : '',
        ...(item.keywords || []).map((key) => t(key)),
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(needle);
    });
  }, [categories, query, t]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-command-index="${activeIndex}"]`)
      ?.scrollIntoView({ block: 'nearest' });
  }, [activeIndex]);

  const choose = (item: NavItem) => {
    onClose();
    navigate(item.path);
  };

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      setActiveIndex((index) => Math.min(index + 1, entries.length - 1));
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      setActiveIndex((index) => Math.max(index - 1, 0));
    } else if (event.key === 'Enter') {
      const entry = entries[activeIndex];
      if (entry) {
        event.preventDefault();
        choose(entry.item);
      }
    }
  };

  return (
    <Dialog title={t('command.title')} onClose={onClose} testId="command-palette">
      <div className="command-palette" onKeyDown={onKeyDown}>
        <div className="command-search">
          <MagnifyingGlass size={17} aria-hidden="true" />
          <input
            type="search"
            autoFocus
            value={query}
            placeholder={t('command.placeholder')}
            aria-label={t('command.placeholder')}
            data-testid="command-palette-input"
            onChange={(e) => setQuery(e.target.value)}
          />
          <kbd>Esc</kbd>
        </div>
        <div className="command-list" role="listbox" ref={listRef}>
          {entries.length === 0 ? (
            <div className="command-empty" data-testid="command-palette-empty">
              {t('command.empty')}
            </div>
          ) : (
            entries.slice(0, 40).map(({ category, item }, index) => {
              const IconComp = item.icon;
              const active = index === activeIndex;
              return (
                <button
                  key={`${category.id}-${item.path}`}
                  type="button"
                  role="option"
                  aria-selected={active}
                  className={active ? 'command-item active' : 'command-item'}
                  data-command-index={index}
                  data-testid={`command-item-${item.testid}`}
                  onMouseEnter={() => setActiveIndex(index)}
                  onClick={() => choose(item)}
                >
                  <IconComp size={17} weight="duotone" aria-hidden="true" />
                  <span className="command-item-label">{t(item.labelKey)}</span>
                  <span className="command-item-path mono">{item.path}</span>
                </button>
              );
            })
          )}
        </div>
        <div className="command-hint">{t('command.hint')}</div>
      </div>
    </Dialog>
  );
}
