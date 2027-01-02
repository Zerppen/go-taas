// Navigation model for the two console shells (feature-17). Each shell's
// nav items are grouped into categories: the category is rendered as a
// top-level tab bar, and the items within the active category render in the
// left sidebar. This is a pure data model — it does not change routing or
// page logic, only how the existing items are organized and presented.

import type { Icon } from '@phosphor-icons/react';
import {
  Buildings,
  Folder,
  Users,
  Envelope,
  Key,
  LinkSimple,
  Cube,
  Rocket,
  Package,
  ChartLine,
  Tag,
  Receipt,
  UserCircle,
  UserPlus,
  CreditCard,
  FileText,
  Scroll,
  Gauge,
  Cpu,
  PuzzlePiece,
  Bell,
  Globe,
  TextT,
  ArrowsSplit,
  Shuffle,
  Pulse,
  TrendDown,
  ChartLineUp,
  SlidersHorizontal,
  ListMagnifyingGlass,
  Play,
  BookOpen,
  DownloadSimple,
  Database,
  HardDrives,
  ChartBar,
  ShieldCheck,
  Stack,
  Coins,
  Wrench,
  SquaresFour,
  House,
  ChartDonut,
  Terminal,
  User,
} from '@phosphor-icons/react';

export interface NavItem {
  path: string;
  labelKey: string;
  testid: string;
  icon: Icon;
  /** Optional task group within the sidebar; consecutive items share a header. */
  groupKey?: string;
  /** Optional capability required to see this entry (scope role mapping). */
  capability?: string;
  /** Optional extra search terms (i18n keys) for task-oriented lookup. */
  keywords?: string[];
}

export interface NavCategory {
  /** Stable id used to select the active category. */
  id: string;
  /** i18n key for the category label shown in the top tab bar. */
  labelKey: string;
  /** i18n key for the category's short label (used in the sidebar header). */
  shortLabelKey: string;
  /** Icon for the top tab bar. */
  icon: Icon;
  /** Landing path when the category tab is clicked; defaults to the first item. */
  homePath?: string;
  items: NavItem[];
}

/** activeNavPath returns the longest matching nav item path, so a detail
 * route (e.g. /admin/faults/policy) only highlights its own entry. */
export function activeNavPath(items: NavItem[], path: string): string {
  let best = '';
  for (const item of items) {
    if ((path === item.path || path.startsWith(`${item.path}/`)) && item.path.length > best.length) {
      best = item.path;
    }
  }
  return best;
}

/** Returns the category whose items contain the given path, or the first. */
export function categoryForPath(categories: NavCategory[], path: string): NavCategory {
  return (
    categories.find((c) => c.items.some((i) => path === i.path || path.startsWith(`${i.path}/`))) ||
    categories[0]
  );
}

/** Admin console navigation, grouped into top-level categories. */
export const ADMIN_NAV_CATEGORIES: NavCategory[] = [
  {
    id: 'ops',
    labelKey: 'nav.cat.ops',
    shortLabelKey: 'nav.cat.opsShort',
    icon: Wrench,
    items: [
      { path: '/admin/ops', labelKey: 'nav.opsOverview', testid: 'nav-ops', icon: House, groupKey: 'nav.group.overview' },
      { path: '/admin/faults', labelKey: 'nav.faults', testid: 'nav-faults', icon: Pulse, groupKey: 'nav.group.faults' },
      { path: '/admin/faults/policy', labelKey: 'nav.faultPolicy', testid: 'nav-fault-policy', icon: ShieldCheck },
      { path: '/admin/autoscaling', labelKey: 'nav.autoscaling', testid: 'nav-autoscaling', icon: Gauge, groupKey: 'nav.group.capacity' },
      { path: '/admin/clusters', labelKey: 'nav.clusters', testid: 'nav-clusters', icon: Globe },
      { path: '/admin/accelerators', labelKey: 'nav.accelerators', testid: 'nav-accelerators', icon: Cpu },
      { path: '/admin/vgpu-pools', labelKey: 'nav.vgpuPools', testid: 'nav-vgpu-pools', icon: Cpu },
      { path: '/admin/compatibility', labelKey: 'nav.compatibility', testid: 'nav-compatibility', icon: PuzzlePiece },
      { path: '/admin/storage-backends', labelKey: 'nav.storageBackends', testid: 'nav-storage-backends', icon: Database },
      { path: '/admin/model-warmup-node-groups', labelKey: 'nav.warmupNodeGroups', testid: 'nav-warmup-node-groups', icon: HardDrives },
      { path: '/admin/load-tests', labelKey: 'nav.loadTests', testid: 'nav-load-tests', icon: ChartBar, groupKey: 'nav.group.performance' },
      { path: '/admin/routing-policies', labelKey: 'nav.routingPolicies', testid: 'nav-routing-policies', icon: ArrowsSplit, groupKey: 'nav.group.traffic' },
      { path: '/admin/routing-groups', labelKey: 'nav.routingGroups', testid: 'nav-routing-groups', icon: Shuffle },
    ],
  },
  {
    id: 'inference',
    labelKey: 'nav.cat.inference',
    shortLabelKey: 'nav.cat.inferenceShort',
    icon: Stack,
    items: [
      { path: '/admin/models', labelKey: 'nav.models', testid: 'nav-models', icon: Cube, groupKey: 'nav.group.catalog' },
      { path: '/admin/images', labelKey: 'nav.images', testid: 'nav-images', icon: Package },
      { path: '/admin/engine-templates', labelKey: 'nav.engineTemplates', testid: 'nav-engine-templates', icon: SlidersHorizontal },
      { path: '/admin/inference-services', labelKey: 'nav.inferenceServices', testid: 'nav-inference-services', icon: Rocket, groupKey: 'nav.group.serving' },
      { path: '/admin/providers', labelKey: 'nav.providers', testid: 'nav-providers', icon: Cube },
      { path: '/admin/deployments', labelKey: 'nav.deployments', testid: 'nav-deployments', icon: Scroll },
      { path: '/admin/batch', labelKey: 'nav.batch', testid: 'nav-batch', icon: Cube, groupKey: 'nav.group.workloads' },
      { path: '/admin/prompts', labelKey: 'nav.prompts', testid: 'nav-prompts', icon: TextT },
    ],
  },
  {
    id: 'observe',
    labelKey: 'nav.cat.observe',
    shortLabelKey: 'nav.cat.observeShort',
    icon: ChartLine,
    items: [
      { path: '/admin/observability', labelKey: 'nav.observability', testid: 'nav-observability', icon: ChartLine, groupKey: 'nav.group.performance' },
      { path: '/admin/request-logs', labelKey: 'nav.requestLogs', testid: 'nav-request-logs', icon: ListMagnifyingGlass },
      { path: '/admin/traces', labelKey: 'nav.traces', testid: 'nav-traces', icon: ChartLineUp },
      { path: '/admin/errors', labelKey: 'nav.errors', testid: 'nav-errors', icon: Pulse },
      { path: '/admin/notifications', labelKey: 'nav.notifications', testid: 'nav-notifications', icon: Bell, groupKey: 'nav.group.signals' },
      { path: '/admin/webhooks', labelKey: 'nav.webhooks', testid: 'nav-webhooks', icon: LinkSimple },
      { path: '/admin/status', labelKey: 'nav.status', testid: 'nav-status', icon: Gauge },
    ],
  },
  {
    id: 'billing',
    labelKey: 'nav.cat.billing',
    shortLabelKey: 'nav.cat.billingShort',
    icon: Coins,
    items: [
      { path: '/admin/usage', labelKey: 'nav.usage', testid: 'nav-usage', icon: ChartLine },
      { path: '/admin/forecast', labelKey: 'nav.forecast', testid: 'nav-forecast', icon: ChartLineUp },
      { path: '/admin/pricing', labelKey: 'nav.pricing', testid: 'nav-pricing', icon: Tag },
      { path: '/admin/billing/balances', labelKey: 'nav.orgBalances', testid: 'nav-org-balances', icon: Coins },
      { path: '/admin/billing', labelKey: 'nav.bills', testid: 'nav-bills', icon: Receipt },
      { path: '/admin/billing/accounts', labelKey: 'nav.accounts', testid: 'nav-accounts', icon: UserCircle },
      { path: '/admin/billing/payments', labelKey: 'nav.payments', testid: 'nav-payments', icon: CreditCard },
      { path: '/admin/billing/invoices', labelKey: 'nav.invoices', testid: 'nav-invoices', icon: FileText },
      { path: '/admin/billing/reports', labelKey: 'nav.billingReports', testid: 'nav-billing-reports', icon: FileText },
      { path: '/admin/billing-settings', labelKey: 'nav.billingSettings', testid: 'nav-billing-settings', icon: Coins },
    ],
  },
  {
    id: 'access',
    labelKey: 'nav.cat.access',
    shortLabelKey: 'nav.cat.accessShort',
    icon: ShieldCheck,
    items: [
      { path: '/admin/users', labelKey: 'nav.users', testid: 'nav-users', icon: Users, groupKey: 'nav.group.people' },
      { path: '/admin/organizations', labelKey: 'nav.organizations', testid: 'nav-organizations', icon: Buildings },
      { path: '/admin/projects', labelKey: 'nav.projects', testid: 'nav-projects', icon: Folder },
      { path: '/admin/members', labelKey: 'nav.members', testid: 'nav-members', icon: Users },
      { path: '/admin/invitations', labelKey: 'nav.invitations', testid: 'nav-invitations', icon: Envelope },
      { path: '/admin/join-requests', labelKey: 'nav.joinRequests', testid: 'nav-join-requests', icon: UserPlus },
      { path: '/admin/quotas', labelKey: 'nav.quotas', testid: 'nav-quotas', icon: SlidersHorizontal, groupKey: 'nav.group.entitlements' },
      { path: '/admin/sso', labelKey: 'nav.ssoProviders', testid: 'nav-sso-providers', icon: Key },
      { path: '/admin/identity-bindings', labelKey: 'nav.identityBindings', testid: 'nav-identity-bindings', icon: LinkSimple },
    ],
  },
  {
    id: 'platform',
    labelKey: 'nav.cat.platform',
    shortLabelKey: 'nav.cat.platformShort',
    icon: SquaresFour,
    items: [
      { path: '/admin/settings', labelKey: 'nav.gatewaySettings', testid: 'nav-gateway-settings', icon: Wrench, groupKey: 'nav.group.settings' },
      { path: '/admin/display-settings', labelKey: 'nav.displaySettings', testid: 'nav-display-settings', icon: SlidersHorizontal },
      { path: '/admin/audit-logs', labelKey: 'nav.auditLogs', testid: 'nav-audit-logs', icon: Scroll, groupKey: 'nav.group.governance' },
    ],
  },
];

/** End-user console navigation, grouped into top-level categories. */
export const USER_NAV_CATEGORIES: NavCategory[] = [
  {
    id: 'start',
    labelKey: 'nav.cat.start',
    shortLabelKey: 'nav.cat.startShort',
    icon: House,
    items: [
      {
        path: '/home',
        labelKey: 'nav.home',
        testid: 'user-nav-home',
        icon: House,
        keywords: ['nav.keyword.home'],
      },
      { path: '/quickstart', labelKey: 'nav.quickstart', testid: 'user-nav-quickstart', icon: Rocket },
      { path: '/models', labelKey: 'nav.models', testid: 'user-nav-models', icon: Cube },
      { path: '/docs', labelKey: 'nav.apiDocs', testid: 'user-nav-api-docs', icon: BookOpen },
    ],
  },
  {
    id: 'usage',
    labelKey: 'nav.cat.usage',
    shortLabelKey: 'nav.cat.usageShort',
    icon: ChartDonut,
    items: [
      { path: '/usage', labelKey: 'nav.usage', testid: 'user-nav-usage', icon: ChartLine },
      { path: '/cost', labelKey: 'nav.cost', testid: 'user-nav-cost', icon: ChartLine },
      { path: '/forecast', labelKey: 'nav.forecast', testid: 'user-nav-forecast', icon: ChartLineUp },
      { path: '/quotas', labelKey: 'nav.quotas', testid: 'user-nav-quotas', icon: Gauge },
      { path: '/optimization', labelKey: 'nav.optimization', testid: 'user-nav-optimization', icon: TrendDown },
    ],
  },
  {
    id: 'api',
    labelKey: 'nav.cat.api',
    shortLabelKey: 'nav.cat.apiShort',
    icon: Terminal,
    items: [
      { path: '/api-keys', labelKey: 'nav.apiKeys', testid: 'user-nav-api-keys', icon: Key },
      { path: '/request-logs', labelKey: 'nav.requestLogs', testid: 'user-nav-request-logs', icon: ListMagnifyingGlass },
      { path: '/playground', labelKey: 'nav.playground', testid: 'user-nav-playground', icon: Play },
    ],
  },
  {
    id: 'workloads',
    labelKey: 'nav.cat.workloads',
    shortLabelKey: 'nav.cat.workloadsShort',
    icon: Stack,
    items: [
      { path: '/batch', labelKey: 'nav.batch', testid: 'user-nav-batch', icon: Cube },
      { path: '/prompts', labelKey: 'nav.prompts', testid: 'user-nav-prompts', icon: TextT },
      { path: '/evaluations', labelKey: 'nav.evaluations', testid: 'user-nav-evaluations', icon: ChartBar },
    ],
  },
  {
    id: 'billing',
    labelKey: 'nav.cat.billing',
    shortLabelKey: 'nav.cat.billingShort',
    icon: Coins,
    items: [
      { path: '/billing', labelKey: 'nav.billing', testid: 'user-nav-billing', icon: Receipt },
      { path: '/billing/reports', labelKey: 'nav.billingReports', testid: 'user-nav-billing-reports', icon: FileText },
    ],
  },
  {
    id: 'account',
    labelKey: 'nav.cat.account',
    shortLabelKey: 'nav.cat.accountShort',
    icon: User,
    items: [
      {
        path: '/my-org',
        labelKey: 'nav.myOrganizations',
        testid: 'user-nav-my-org',
        icon: Buildings,
        groupKey: 'nav.group.organization',
      },
      {
        path: '/my-projects',
        labelKey: 'nav.myProjects',
        testid: 'user-nav-my-projects',
        icon: Folder,
        groupKey: 'nav.group.organization',
      },
      {
        path: '/my-requests',
        labelKey: 'nav.myRequests',
        testid: 'user-nav-my-requests',
        icon: UserPlus,
        groupKey: 'nav.group.organization',
      },
      {
        path: '/account/profile',
        labelKey: 'nav.profile',
        testid: 'user-nav-profile',
        icon: UserCircle,
        groupKey: 'nav.group.personal',
      },
      {
        path: '/account/export',
        labelKey: 'nav.dataExport',
        testid: 'user-nav-data-export',
        icon: DownloadSimple,
        groupKey: 'nav.group.personal',
      },
      {
        path: '/activity',
        labelKey: 'nav.activity',
        testid: 'user-nav-activity',
        icon: Pulse,
        groupKey: 'nav.group.signals',
      },
      {
        path: '/webhooks',
        labelKey: 'nav.webhooks',
        testid: 'user-nav-webhooks',
        icon: LinkSimple,
        groupKey: 'nav.group.signals',
      },
      {
        path: '/notifications',
        labelKey: 'nav.notifications',
        testid: 'user-nav-notifications',
        icon: Bell,
        groupKey: 'nav.group.signals',
      },
      {
        path: '/traces',
        labelKey: 'nav.traces',
        testid: 'user-nav-traces',
        icon: ChartLine,
        groupKey: 'nav.group.signals',
      },
      {
        path: '/errors',
        labelKey: 'nav.errors',
        testid: 'user-nav-errors',
        icon: ChartLine,
        groupKey: 'nav.group.signals',
      },
    ],
  },
];
// ---- Scope-aware admin navigation (feature #54) ------------------------
// The admin console has three management scopes: platform, organization
// and project. Each scope sees only its own functions. A multi-role user
// chooses the scope at /admin; the shell renders the matching categories.

// platformHiddenItems are the pages a platform administrator does not
// use: project management (projects belong to organizations) and the
// per-organization member/invitation/join-request pipelines, which
// organization administrators own. The platform keeps the user directory:
// a platform administrator manages users and places them into any
// organization. Billing pages, including the org-scoped Bills view, stay
// reachable because a platform administrator also acts with an organization
// context when inspecting bills.
const platformHiddenItems = new Set([
  '/admin/projects',
  '/admin/members',
  '/admin/invitations',
  '/admin/join-requests',
]);

/** Platform console navigation: the operator surface minus project
 * management and the per-organization membership pipelines. */
export function platformNavCategories(): NavCategory[] {
  return ADMIN_NAV_CATEGORIES.map((c) => ({
    ...c,
    items: c.items.filter((i) => !platformHiddenItems.has(i.path)),
  })).filter((c) => c.items.length > 0);
}

/** Organization console navigation: metadata, projects, roster,
 * invitations, join requests and project quotas. No inference/platform
 * pages. */
export function organizationNavCategories(): NavCategory[] {
  return [
    {
      id: 'org',
      labelKey: 'nav.cat.org',
      shortLabelKey: 'nav.cat.orgShort',
      icon: Buildings,
      items: [
        {
          path: '/admin/org-home',
          labelKey: 'nav.orgHome',
          testid: 'nav-org-home',
          icon: House,
          groupKey: 'nav.group.workbench',
          keywords: ['nav.keyword.orgHome'],
        },
        {
          path: '/admin/members',
          labelKey: 'nav.members',
          testid: 'nav-members',
          icon: Users,
          groupKey: 'nav.group.access',
          keywords: ['nav.keyword.members'],
        },
        {
          path: '/admin/invitations',
          labelKey: 'nav.invitations',
          testid: 'nav-invitations',
          icon: Envelope,
          groupKey: 'nav.group.access',
          keywords: ['nav.keyword.invitations'],
        },
        {
          path: '/admin/join-requests',
          labelKey: 'nav.joinRequests',
          testid: 'nav-join-requests',
          icon: UserPlus,
          groupKey: 'nav.group.access',
          keywords: ['nav.keyword.joinRequests'],
        },
        {
          path: '/admin/user-quotas',
          labelKey: 'nav.userQuotas',
          testid: 'nav-user-quotas',
          icon: SlidersHorizontal,
          groupKey: 'nav.group.access',
          keywords: ['nav.keyword.userQuotas'],
        },
        {
          path: '/admin/projects',
          labelKey: 'nav.projects',
          testid: 'nav-projects',
          icon: Folder,
          groupKey: 'nav.group.projects',
          keywords: ['nav.keyword.projects'],
        },
        {
          path: '/admin/audit-logs',
          labelKey: 'nav.auditLogs',
          testid: 'nav-audit-logs',
          icon: Scroll,
          groupKey: 'nav.group.governance',
          keywords: ['nav.keyword.auditLogs'],
        },
        {
          path: '/admin/org-settings',
          labelKey: 'nav.orgSettings',
          testid: 'nav-org-settings',
          icon: Buildings,
          groupKey: 'nav.group.settings',
          capability: 'org.owner',
          keywords: ['nav.keyword.orgSettings'],
        },
      ],
    },
    {
      id: 'orgbilling',
      labelKey: 'nav.cat.billing',
      shortLabelKey: 'nav.cat.billingShort',
      icon: Coins,
      items: [
        { path: '/admin/usage', labelKey: 'nav.usage', testid: 'nav-usage', icon: ChartLine },
        { path: '/admin/optimization', labelKey: 'nav.optimization', testid: 'nav-optimization', icon: TrendDown },
        { path: '/admin/budgets', labelKey: 'nav.budgets', testid: 'nav-budgets', icon: Coins },
        { path: '/admin/billing', labelKey: 'nav.bills', testid: 'nav-bills', icon: Receipt },
      ],
    },
  ];
}

/** Project console navigation: task groups for the workspace landing
 * page, access (members and join requests) and cost control (budget and
 * optimization). Every entry is authorized for the project-admin role. */
export function projectNavCategories(): NavCategory[] {
  return [
    {
      id: 'project',
      labelKey: 'nav.cat.project',
      shortLabelKey: 'nav.cat.projectShort',
      icon: Folder,
      items: [
        {
          path: '/admin/project-home',
          labelKey: 'nav.projectHome',
          testid: 'nav-project-home',
          icon: House,
          groupKey: 'nav.group.workbench',
          keywords: ['nav.keyword.projectHome'],
        },
        {
          path: '/admin/project-members',
          labelKey: 'nav.projectMembers',
          testid: 'nav-project-members',
          icon: Users,
          groupKey: 'nav.group.access',
          keywords: ['nav.keyword.projectMembers'],
        },
        {
          path: '/admin/join-requests',
          labelKey: 'nav.joinRequests',
          testid: 'nav-join-requests',
          icon: UserPlus,
          groupKey: 'nav.group.access',
          keywords: ['nav.keyword.joinRequests'],
        },
        {
          path: '/admin/project-quota',
          labelKey: 'nav.projectBudget',
          testid: 'nav-project-quota',
          icon: Coins,
          groupKey: 'nav.group.cost',
          keywords: ['nav.keyword.projectBudget'],
        },
        {
          path: '/admin/optimization',
          labelKey: 'nav.optimization',
          testid: 'nav-optimization',
          icon: TrendDown,
          groupKey: 'nav.group.cost',
          keywords: ['nav.keyword.optimization'],
        },
      ],
    },
  ];
}

/** scopeCapabilities maps a scope type and role to the console
 * capabilities it grants. Capabilities are deliberately small and
 * declarative so that a role with fewer grants never sees an entry whose
 * gated action it cannot perform. */
export function scopeCapabilities(scopeType: string | undefined, role: string | undefined): Set<string> {
  const caps = new Set<string>();
  switch (scopeType) {
    case 'organization':
      caps.add('org.members');
      caps.add('org.billing');
      // The unique owner keeps the organization settings and budgets
      // surfaces; organization administrators run membership instead.
      if (role === 'owner') {
        caps.add('org.owner');
      }
      return caps;
    case 'project':
      // The console's project entries are all authorized for the project
      // administrator: roster and join requests, the project budget and its
      // optimization recommendations.
      return new Set(['project.members', 'project.budget', 'project.optimization']);
    case 'platform':
    default:
      return new Set(['platform.all']);
  }
}

function filterByCapabilities(categories: NavCategory[], caps: Set<string>): NavCategory[] {
  return categories
    .map((c) => ({
      ...c,
      items: c.items.filter((i) => !i.capability || caps.has(i.capability)),
    }))
    .filter((c) => c.items.length > 0);
}

/** navCategoriesForScope returns the categories of a scope type, filtered
 * to the capabilities granted by its role. */
export function navCategoriesForScope(scopeType: string | undefined, role?: string): NavCategory[] {
  const capabilities = scopeCapabilities(scopeType, role);
  switch (scopeType) {
    case 'organization':
      return filterByCapabilities(organizationNavCategories(), capabilities);
    case 'project':
      return filterByCapabilities(projectNavCategories(), capabilities);
    case 'platform':
      return filterByCapabilities(platformNavCategories(), capabilities);
    default:
      return filterByCapabilities(platformNavCategories(), capabilities);
  }
}
