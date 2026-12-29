// Admin console shell (feature-17): owns the admin realm's navigation,
// session guard and transitional banner. It never reads the user realm's
// keys (AD12).

import { Fragment, useEffect, useMemo, useState, type ReactNode } from 'react';
import { ArrowsLeftRight, ClockCounterClockwise, MagnifyingGlass, PushPin, SignOut } from '@phosphor-icons/react';
import { Router, navigate } from '../router';
import { getSessionToken, setSessionToken, type SessionInfo } from '../api';
import { useApi, useRealm } from '../surface';
import { realmLoginPath } from '../surface-routes';
import { useI18n } from '../i18n';
import NotificationBell from '../components/NotificationBell';
import LanguageSwitcher from '../components/LanguageSwitcher';
import ThemeToggle from '../components/ThemeToggle';
import brandLogo from '../assets/brand/logo.svg';
import { Avatar, ErrorBoundary } from '../components';
import { useAvatar, useProfile } from '../profile';
import { activeNavPath, categoryForPath, navCategoriesForScope } from './nav';
import { useAdminScope } from '../admin-scope';
import { useOrg } from '../org';
import { CommandPalette } from '../components/CommandPalette';
import ScopeContextBar from './ScopeContextBar';

export function AdminShell({ children }: { children: ReactNode }) {
  const realm = useRealm();
  const api = useApi();
  const { t } = useI18n();
  const [path, setPath] = useState(window.location.pathname);
  const [session, setSession] = useState<SessionInfo | null>(null);
  const avatar = useAvatar(realm);
  const [switching, setSwitching] = useState(false);
  const [switchNotice, setSwitchNotice] = useState('');
  const { profile } = useProfile();
  const { orgId } = useOrg();
  const [badges, setBadges] = useState<Record<string, number>>({});
  // The display name is what people call the account; the role label is the
  // highest role the session actually carries, so the badge never claims
  // more than the server granted.
  const displayName = profile?.displayName || '';
  const { scope, scopes, loading: scopeLoading } = useAdminScope();
  const navCategories = navCategoriesForScope(scope?.scopeType, scope?.role);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const activeCategory = categoryForPath(navCategories, path);
  const activeItem = activeNavPath(activeCategory.items, path);
  const [pinned, setPinned] = useState<string[]>([]);
  const [recent, setRecent] = useState<string[]>([]);
  const allNavItems = useMemo(() => navCategories.flatMap((c) => c.items), [navCategories]);
  const pinnedItems = pinned.flatMap((p) => {
    const item = allNavItems.find((i) => i.path === p);
    return item ? [item] : [];
  });
  const recentItems = recent.flatMap((p) => {
    const item = allNavItems.find((i) => i.path === p);
    return item && item.path !== activeItem ? [item] : [];
  });

  // Pinned and recently visited entries are a local convenience only; they
  // never grant access and are filtered against the current scope's items.
  useEffect(() => {
    try {
      const p = JSON.parse(localStorage.getItem('go-taas.admin.nav.pinned') || '[]');
      const r = JSON.parse(localStorage.getItem('go-taas.admin.nav.recent') || '[]');
      if (Array.isArray(p)) setPinned(p.filter((v): v is string => typeof v === 'string'));
      if (Array.isArray(r)) setRecent(r.filter((v): v is string => typeof v === 'string'));
    } catch {
      // Ignore malformed quick-access storage.
    }
  }, []);

  useEffect(() => {
    if (!activeItem) return;
    setRecent((prev) => {
      const next = [activeItem, ...prev.filter((p) => p !== activeItem)].slice(0, 6);
      try {
        localStorage.setItem('go-taas.admin.nav.recent', JSON.stringify(next));
      } catch {
        // Storage is optional.
      }
      return next;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeItem]);

  const togglePinned = (target: string) => {
    setPinned((prev) => {
      const next = prev.includes(target) ? prev.filter((p) => p !== target) : [target, ...prev].slice(0, 8);
      try {
        localStorage.setItem('go-taas.admin.nav.pinned', JSON.stringify(next));
      } catch {
        // Storage is optional.
      }
      return next;
    });
  };
  // The role badge names the role in the active scope; before a scope is
  // chosen it falls back to the strongest session role.
  const roleLabel = scope?.role || highestRole(session?.roles);

  // Cmd/Ctrl+K opens the page palette from anywhere in the admin shell.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        setPaletteOpen((open) => !open);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  // Operational counts next to the navigation entries: an operator should
  // see that there are active incidents or degraded clusters without
  // opening each list. Counts refresh on a slow timer; failures leave the
  // last known badges in place instead of showing a false zero.
  useEffect(() => {
    if (!scope || scope.scopeType !== 'platform') return;
    let cancelled = false;
    const loadBadges = async () => {
      try {
        const [detected, diagnosing, recovering, clusters, loadTests] = await Promise.all([
          api.get<{ pageMeta?: { total: string } }>(
            '/api/v1/admin/faults?status=detected&page.limit=1&page.offset=0',
            orgId,
          ),
          api.get<{ pageMeta?: { total: string } }>(
            '/api/v1/admin/faults?status=diagnosing&page.limit=1&page.offset=0',
            orgId,
          ),
          api.get<{ pageMeta?: { total: string } }>(
            '/api/v1/admin/faults?status=recovering&page.limit=1&page.offset=0',
            orgId,
          ),
          api.get<{ clusters?: { health?: string }[] }>('/api/v1/admin/clusters', orgId),
          api.get<{ pageMeta?: { total: string } }>(
            '/api/v1/admin/load-tests?status=running&page.limit=1&page.offset=0',
            orgId,
          ),
        ]);
        if (cancelled) return;
        const total = [detected, diagnosing, recovering].reduce(
          (sum, page) => sum + (Number.parseInt(page.pageMeta?.total || '0', 10) || 0),
          0,
        );
        setBadges({
          '/admin/faults': total,
          '/admin/clusters': (clusters.clusters || []).filter(
            (c) => c.health && c.health !== 'healthy',
          ).length,
          '/admin/load-tests': Number.parseInt(loadTests.pageMeta?.total || '0', 10) || 0,
        });
      } catch {
        // Badges are advisory; keep the previous value when a poll fails.
      }
    };
    void loadBadges();
    const timer = window.setInterval(() => void loadBadges(), 60_000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [api, orgId, scope]);

  useEffect(() => {
    return Router.subscribe(() => setPath(window.location.pathname));
  }, []);

  // A user with several scopes must choose one; a user with none has no
  // admin console. Single-scope users are routed directly by the
  // provider, so only the multi-scope case needs the chooser.
  useEffect(() => {
    if (!scopeLoading && !scope && scopes.length !== 1) {
      navigate('/admin');
    }
  }, [scopeLoading, scope, scopes.length]);

  useEffect(() => {
    const token = getSessionToken(realm);
    if (!token) {
      // No session: redirect to the login page, preserving the intended
      // destination so the operator returns here after signing in.
      navigate(`${realmLoginPath(realm)}?next=${encodeURIComponent(window.location.pathname)}&reason=unauthenticated`);
      return;
    }
    api
      .get<SessionInfo>('/api/v1/admin/auth/session', '')
      .then((info) => setSession(info))
      .catch((e) => {
        const code = e && e.code;
        if (code === 10027 || code === 10038) {
          setSessionToken(realm, '');
          navigate(`${realmLoginPath(realm)}?next=${encodeURIComponent(path)}&reason=${code === 10038 ? 'realm' : 'expired'}`);
        }
      });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const logout = async () => {
    try {
      await api.post('/api/v1/admin/auth/logout', '', {});
    } catch {
      // Ignore logout errors; clear the session regardless.
    }
    setSessionToken(realm, '');
    navigate(realmLoginPath(realm));
  };

  const switchToUser = async () => {
    setSwitching(true);
    setSwitchNotice('');
    try {
      const data = await api.post<{ sessionToken?: string }>(
        '/api/v1/admin/auth/session:switch-to-user',
        '',
        {},
      );
      if (data.sessionToken) {
        // Store the user-realm token and navigate to the user home
        // (feature-22 FR3.3).
        setSessionToken('user', data.sessionToken);
        navigate('/usage');
      } else {
        setSwitchNotice(t('account.switchIncomplete'));
      }
    } catch {
      setSwitchNotice(t('account.switchFailed'));
    } finally {
      setSwitching(false);
    }
  };

  return (
    <div className="app" data-testid="admin-shell">
      <header className="topbar" data-testid="topbar">
        <div className="topbar-brand">
          <img src={brandLogo} alt="Go TaaS" className="brand-logo" />
          <span>Go TaaS</span>
        </div>
        <nav className="topbar-nav" aria-label={t('nav.adminCategoriesAria')}>
          {navCategories.map((cat) => {
            const IconComp = cat.icon;
            const active = activeCategory.id === cat.id;
            const home = cat.homePath || cat.items[0].path;
            return (
              <a
                key={cat.id}
                href={home}
                className={active ? 'topbar-nav-item active' : 'topbar-nav-item'}
                data-testid={`nav-cat-${cat.id}`}
                onClick={(e) => {
                  e.preventDefault();
                  navigate(home);
                }}
              >
                <IconComp size={16} weight="duotone" aria-hidden="true" />
                <span>{t(cat.labelKey)}</span>
              </a>
            );
          })}
        </nav>
        <div className="topbar-actions">
          <button
            type="button"
            className="topbar-command-button"
            aria-label={t('command.open')}
            title={t('command.open')}
            data-testid="admin-command-open"
            onClick={() => setPaletteOpen(true)}
          >
            <MagnifyingGlass size={15} aria-hidden="true" />
            <kbd>⌘K</kbd>
          </button>
          <ThemeToggle testId="admin-theme-toggle" />
          <NotificationBell path="/api/v1/admin/notifications" testId="admin-bell-badge" />
          <LanguageSwitcher testId="admin-lang-switcher" />
        </div>
      </header>
      <aside className="sidebar" data-testid="sidebar">
        {/* Only this region scrolls: the account block below is pinned to
            the bottom, so a long navigation list cannot push it off screen
            or drag it up and down as categories change. */}
        <div className="sidebar-scroll">
          {(pinnedItems.length > 0 || recentItems.length > 0) && (
            <div className="nav-quick" data-testid="nav-quick-access">
              {pinnedItems.length > 0 && (
                <div data-testid="nav-quick-pinned">
                  <div className="nav-quick-label">{t('nav.quickPinned')}</div>
                  {pinnedItems.map((item) => {
                    const IconComp = item.icon;
                    return (
                      <a
                        key={item.path}
                        href={item.path}
                        className="nav-quick-item"
                        data-testid={`nav-pinned-${item.testid}`}
                        onClick={(e) => {
                          e.preventDefault();
                          navigate(item.path);
                        }}
                      >
                        <IconComp size={15} weight="duotone" aria-hidden="true" />
                        <span>{t(item.labelKey)}</span>
                      </a>
                    );
                  })}
                </div>
              )}
              {recentItems.length > 0 && (
                <div data-testid="nav-quick-recent">
                  <div className="nav-quick-label">
                    <ClockCounterClockwise size={13} aria-hidden="true" />
                    {t('nav.quickRecent')}
                  </div>
                  {recentItems.slice(0, 4).map((item) => {
                    const IconComp = item.icon;
                    return (
                      <a
                        key={item.path}
                        href={item.path}
                        className="nav-quick-item"
                        data-testid={`nav-recent-${item.testid}`}
                        onClick={(e) => {
                          e.preventDefault();
                          navigate(item.path);
                        }}
                      >
                        <IconComp size={15} weight="duotone" aria-hidden="true" />
                        <span>{t(item.labelKey)}</span>
                      </a>
                    );
                  })}
                </div>
              )}
            </div>
          )}
          <div className="sidebar-category-label">
            {t(activeCategory.shortLabelKey)}
          </div>
          <nav>
            {activeCategory.items.map((item, index) => {
              const IconComp = item.icon;
              const showGroup =
                item.groupKey && activeCategory.items[index - 1]?.groupKey !== item.groupKey;
              return (
                <Fragment key={item.path}>
                  {showGroup && (
                    <div className="sidebar-group-label" data-testid={`nav-group-${item.groupKey}`}>
                      {t(item.groupKey!)}
                    </div>
                  )}
                  <div className="nav-item-row">
                    <a
                      href={item.path}
                      className={activeItem === item.path ? 'nav-item active' : 'nav-item'}
                      data-testid={item.testid}
                      onClick={(e) => {
                        e.preventDefault();
                        navigate(item.path);
                      }}
                    >
                      <IconComp size={18} weight="duotone" aria-hidden="true" />
                      <span>{t(item.labelKey)}</span>
                      {badges[item.path] > 0 && (
                        <span
                          className="nav-badge"
                          data-testid={`${item.testid}-badge`}
                          title={
                            item.path === '/admin/faults'
                              ? t('nav.badgeFaults', { count: badges[item.path] })
                              : item.path === '/admin/clusters'
                                ? t('nav.badgeClusters', { count: badges[item.path] })
                                : t('nav.badgeLoadTests', { count: badges[item.path] })
                          }
                        >
                          {badges[item.path]}
                        </span>
                      )}
                    </a>
                    <button
                      type="button"
                      className={pinned.includes(item.path) ? 'nav-pin-button active' : 'nav-pin-button'}
                      data-testid={`nav-pin-${item.testid}`}
                      aria-label={t(pinned.includes(item.path) ? 'nav.unpin' : 'nav.pin')}
                      title={t(pinned.includes(item.path) ? 'nav.unpin' : 'nav.pin')}
                      onClick={() => togglePinned(item.path)}
                    >
                      <PushPin size={13} weight="fill" aria-hidden="true" />
                    </button>
                  </div>
                </Fragment>
              );
            })}
          </nav>
        </div>
        {getSessionToken(realm) && (
          <div className="account-card" data-testid="admin-account-block">
            {session && (
              <div className="account-identity">
                <Avatar
                  avatar={avatar}
                  name={displayName || session.username}
                  size={36}
                  testId="admin-account-avatar"
                />
                <span className="account-meta">
                  <span className="account-username" title={`@${session.username}`}>
                    @{session.username}
                  </span>
                  {displayName && displayName !== session.username && (
                    <span className="account-display-name" title={displayName}>
                      {displayName}
                    </span>
                  )}
                  <span className="account-role" title={roleLabel}>
                    {roleLabel}
                  </span>
                </span>
              </div>
            )}
            <div className="account-actions">
              <button
                className="account-action"
                data-testid="switch-to-user"
                disabled={switching}
                onClick={() => void switchToUser()}
              >
                <ArrowsLeftRight size={15} weight="bold" aria-hidden="true" />
                <span>{switching ? t('account.switching') : t('account.switchToUser')}</span>
              </button>
              {switchNotice && (
                <div className="account-notice" data-testid="switch-notice">{switchNotice}</div>
              )}
              <button
                className="account-action account-action-danger"
                data-testid="user-menu-logout"
                onClick={() => void logout()}
              >
                <SignOut size={15} weight="bold" aria-hidden="true" />
                <span>{t('account.signOut')}</span>
              </button>
            </div>
          </div>
        )}
      </aside>
      <main className="main">
        <ScopeContextBar />
        <ErrorBoundary title={t('common.pageError')}>{children}</ErrorBoundary>
      </main>
      {paletteOpen && (
        <CommandPalette categories={navCategories} onClose={() => setPaletteOpen(false)} />
      )}
    </div>
  );
}

// adminRoleLabels orders the roles the admin console can show, most
// privileged first, so the badge names the strongest one.
const adminRoleLabels = ['platform-admin', 'org-admin', 'admin', 'owner'];

// highestRole returns the badge label for a session's roles.
function highestRole(roles: string[] | undefined): string {
  if (!roles) return 'admin';
  for (const role of adminRoleLabels) {
    if (roles.includes(role)) return role;
  }
  return 'admin';
}
