// End-user console shell (feature-17): owns the user realm's navigation,
// session guard and transitional banner. It never reads the admin realm's
// keys (AD12).

import { Fragment, useEffect, useState, type ReactNode } from 'react';
import { ArrowsLeftRight, MagnifyingGlass, SignOut } from '@phosphor-icons/react';
import { Router, navigate } from '../router';
import { getSessionToken, setSessionToken, type SessionInfo } from '../api';
import { useApi, useRealm } from '../surface';
import { realmLoginPath } from '../surface-routes';
import { OrgIdentity } from '../org';
import QuotaBar from '../pages/user/quotas/QuotaBar';
import { useI18n } from '../i18n';
import NotificationBell from '../components/NotificationBell';
import LanguageSwitcher from '../components/LanguageSwitcher';
import ThemeToggle from '../components/ThemeToggle';
import brandLogo from '../assets/brand/logo.svg';
import { Avatar, ErrorBoundary } from '../components';
import { CommandPalette } from '../components/CommandPalette';
import { useAvatar, useProfile } from '../profile';
import { USER_NAV_CATEGORIES, categoryForPath } from './nav';

// adminRoles is the set of session roles that make a user an
// administrator (feature-22 AD3). It mirrors the server-side default so
// the switch-to-admin button is shown only to admins.
const adminRoles = ['platform-admin', 'org-admin', 'admin', 'owner'];

function isActive(path: string, current: string): boolean {
  return current === path || current.startsWith(`${path}/`);
}

export function UserShell({ children }: { children: ReactNode }) {
  const realm = useRealm();
  const api = useApi();
  const { t } = useI18n();
  const [path, setPath] = useState(window.location.pathname);
  const [session, setSession] = useState<SessionInfo | null>(null);
  const avatar = useAvatar(realm);
  const { profile } = useProfile();
  const [switching, setSwitching] = useState(false);
  const [switchNotice, setSwitchNotice] = useState('');
  const [paletteOpen, setPaletteOpen] = useState(false);
  // Pending join requests for this account, shown as a count on "My
  // Requests" so a member does not have to open the page to discover that
  // an administrator is waiting to decide. A failed poll leaves the last
  // known count in place instead of showing a false zero.
  const [pendingRequests, setPendingRequests] = useState(0);
  const activeCategory = categoryForPath(USER_NAV_CATEGORIES, path);

  useEffect(() => {
    return Router.subscribe(() => setPath(window.location.pathname));
  }, []);

  // Cmd/Ctrl+K opens the destination palette from anywhere in the shell,
  // the same keyboard affordance the admin console offers.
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

  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      // The shell can mount before the session guard redirects an
      // unauthenticated visitor; skip the poll then instead of firing a
      // request that can only come back unauthorized.
      if (!getSessionToken(realm)) return;
      try {
        const data = await api.get<{ requests?: { status: string }[] }>(
          '/api/v1/tenancy/join-requests',
          '',
        );
        if (!cancelled) {
          const pending = (data.requests || []).filter((r) => r.status === 'pending').length;
          setPendingRequests(pending);
        }
      } catch {
        // Ignore poll errors; keep the last known count.
      }
    };
    void load();
    const timer = setInterval(() => void load(), 60000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [api, path]);

  useEffect(() => {
    const token = getSessionToken(realm);
    if (!token) {
      // No session: redirect to the login page, preserving the intended
      // destination so the tenant returns here after signing in.
      navigate(`${realmLoginPath(realm)}?next=${encodeURIComponent(window.location.pathname)}&reason=unauthenticated`);
      return;
    }
    api
      .get<SessionInfo>('/api/v1/auth/session', '')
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
      await api.post('/api/v1/auth/logout', '', {});
    } catch {
      // Ignore logout errors; clear the session regardless.
    }
    setSessionToken(realm, '');
    navigate(realmLoginPath(realm));
  };

  // The switch-to-admin button is shown only to users whose session has
  // an admin role (feature-22 FR3.1).
  const isAdmin = (session?.roles || []).some((r) => adminRoles.includes(r));
  // The display name is what people call the account; the badge names the
  // session's own highest role so the console never claims more than the
  // server granted.
  const displayName = profile?.displayName || '';
  const roleLabel = isAdmin ? (session?.roles || []).find((r) => adminRoles.includes(r)) || 'admin' : 'user';

  const switchToAdmin = async () => {
    setSwitching(true);
    setSwitchNotice('');
    try {
      const data = await api.post<{ sessionToken?: string }>(
        '/api/v1/auth/session:switch-to-admin',
        '',
        {},
      );
      if (data.sessionToken) {
        // Store the admin-realm token and navigate to the admin home
        // (feature-22 FR3.2).
        setSessionToken('admin', data.sessionToken);
        navigate('/admin/models');
      } else {
        setSwitchNotice(t('account.switchIncomplete'));
      }
    } catch (e) {
      const code = e && (e as { code?: number }).code;
      setSwitchNotice(code === 10036 ? t('account.switchNoPermission') : t('account.switchFailed'));
    } finally {
      setSwitching(false);
    }
  };

  return (
    <div className="app" data-testid="user-shell">
      <header className="topbar" data-testid="topbar">
        <div className="topbar-brand">
          <img src={brandLogo} alt="Go TaaS" className="brand-logo" />
          <span>Go TaaS</span>
        </div>
        <nav className="topbar-nav" aria-label={t('nav.userCategoriesAria')}>
          {USER_NAV_CATEGORIES.map((cat) => {
            const IconComp = cat.icon;
            const active = activeCategory.id === cat.id;
            return (
              <a
                key={cat.id}
                href={cat.items[0].path}
                className={active ? 'topbar-nav-item active' : 'topbar-nav-item'}
                data-testid={`user-nav-cat-${cat.id}`}
                onClick={(e) => {
                  e.preventDefault();
                  navigate(cat.items[0].path);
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
            data-testid="user-command-open"
            onClick={() => setPaletteOpen(true)}
          >
            <MagnifyingGlass size={15} aria-hidden="true" />
            <kbd>⌘K</kbd>
          </button>
          <ThemeToggle testId="user-theme-toggle" />
          <NotificationBell path="/api/v1/notifications" testId="user-bell-badge" />
          <LanguageSwitcher testId="user-lang-switcher" />
        </div>
      </header>
      <aside className="sidebar" data-testid="sidebar">
        {/* Only this region scrolls: the account block below is pinned to
            the bottom, so a long navigation list cannot push it off screen
            or drag it up and down as categories change. */}
        <div className="sidebar-scroll">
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
                    <div
                      className="sidebar-group-label"
                      data-testid={`user-nav-group-${item.groupKey}`}
                    >
                      {t(item.groupKey!)}
                    </div>
                  )}
                  <a
                    href={item.path}
                    className={isActive(item.path, path) ? 'nav-item active' : 'nav-item'}
                    data-testid={item.testid}
                    onClick={(e) => {
                      e.preventDefault();
                      navigate(item.path);
                    }}
                  >
                    <IconComp size={18} weight="duotone" aria-hidden="true" />
                    <span>{t(item.labelKey)}</span>
                    {item.path === '/my-requests' && pendingRequests > 0 && (
                      <span
                        className="nav-badge"
                        data-testid="user-nav-my-requests-badge"
                        title={t('nav.badgeJoinRequests', { count: pendingRequests })}
                      >
                        {pendingRequests}
                      </span>
                    )}
                  </a>
                </Fragment>
              );
            })}
          </nav>
          <OrgIdentity />
          <QuotaBar />
        </div>
        {getSessionToken(realm) && (
          <div className="account-card" data-testid="user-account-block">
            {session && (
              <div className="account-identity">
                <Avatar
                  avatar={avatar}
                  name={displayName || session.username}
                  size={36}
                  testId="user-account-avatar"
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
                  <span className={isAdmin ? 'account-role' : 'account-role muted'} title={roleLabel}>
                    {roleLabel}
                  </span>
                </span>
              </div>
            )}
            <div className="account-actions">
              {isAdmin && (
                <button
                  className="account-action"
                  data-testid="switch-to-admin"
                  disabled={switching}
                  onClick={() => void switchToAdmin()}
                >
                  <ArrowsLeftRight size={15} weight="bold" aria-hidden="true" />
                  <span>{switching ? t('account.switching') : t('account.switchToAdmin')}</span>
                </button>
              )}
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
        <ErrorBoundary title={t('common.pageError')}>{children}</ErrorBoundary>
      </main>
      {paletteOpen && (
        <CommandPalette categories={USER_NAV_CATEGORIES} onClose={() => setPaletteOpen(false)} />
      )}
    </div>
  );
}
