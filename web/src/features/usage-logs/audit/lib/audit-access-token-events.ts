/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { TFunction } from 'i18next'

const ACCESS_TOKEN_ROUTE_LABELS: Record<string, string> = {
  // Channels
  'GET /api/channel/': 'Query channel list',
  'GET /api/channel/search': 'Search channels',
  'GET /api/channel/sync-logs': 'Query sync logs',
  'GET /api/channel/:id': 'View channel details',
  'POST /api/channel/': 'Create channel',
  'PUT /api/channel/': 'Update channel',
  'DELETE /api/channel/:id': 'Delete channel',
  'POST /api/channel/batch': 'Batch delete channels',
  'DELETE /api/channel/disabled': 'Delete disabled channels',
  'POST /api/channel/:id/key': 'View channel key',
  'POST /api/channel/:id/status': 'Update channel status',
  'POST /api/channel/status/batch': 'Batch update channel status',
  'GET /api/channel/test': 'Test all channels',
  'GET /api/channel/test/:id': 'Test channel',
  'GET /api/channel/update_balance': 'Update all channel balances',
  'GET /api/channel/update_balance/:id': 'Update channel balance',
  'GET /api/channel/models': 'Query channel models',
  'GET /api/channel/models_enabled': 'Query channel models',
  'GET /api/channel/fetch_models/:id': 'Fetch upstream channel models',
  'POST /api/channel/fetch_models': 'Fetch upstream channel models',
  'POST /api/channel/copy/:id': 'Copy channel',

  // Users
  'GET /api/user/': 'Query user list',
  'GET /api/user/search': 'Search users',
  'GET /api/user/:id': 'View user details',
  'GET /api/user/self': 'View personal profile',
  'GET /api/user/self/groups': 'Query available groups',
  'GET /api/user/models': 'Query available models',
  'PUT /api/user/self': 'Update personal profile',
  'PUT /api/user/setting': 'Update personal settings',
  'DELETE /api/user/self': 'Delete account',
  'POST /api/user/': 'Create user',
  'PUT /api/user/': 'Update user',
  'DELETE /api/user/:id': 'Delete user',
  'POST /api/user/manage': 'Manage user',

  // API tokens
  'GET /api/token/': 'Query API token list',
  'GET /api/token/search': 'Search API tokens',
  'GET /api/token/:id': 'View API token details',
  'POST /api/token/': 'Create API token',
  'PUT /api/token/': 'Update API token',
  'DELETE /api/token/:id': 'Delete API token',
  'POST /api/token/:id/key': 'View API token key',
  'POST /api/token/batch': 'Batch delete API tokens',
  'POST /api/token/batch/keys': 'View API token keys in batch',

  // Logs, audit & statistics
  'GET /api/log/': 'Query usage logs',
  'GET /api/log/search': 'Query usage logs',
  'GET /api/log/self': 'Query personal usage logs',
  'GET /api/log/self/search': 'Query personal usage logs',
  'GET /api/log/stat': 'Query usage statistics',
  'GET /api/log/self/stat': 'Query usage statistics',
  'GET /api/log/export': 'Export usage logs',
  'GET /api/log/self/export': 'Export usage logs',
  'GET /api/audit': 'Query audit logs',
  'GET /api/audit/self': 'Query personal audit logs',
  'GET /api/data/': 'Query usage statistics',
  'GET /api/data/self': 'Query usage statistics',
  'GET /api/data/channel-totals': 'Query usage statistics',
  'GET /api/data/daily-statements': 'Query usage statistics',
  'GET /api/data/settlements': 'Query usage statistics',
  'GET /api/data/users': 'Query usage statistics',
  'GET /api/data/flow': 'Query usage statistics',
  'GET /api/data/flow/self': 'Query usage statistics',

  // Models, pricing, settings, redemptions & groups
  'GET /api/models': 'Query model list',
  'GET /api/models/': 'Query model list',
  'GET /api/models/search': 'Query model list',
  'GET /api/models/:id': 'View model details',
  'GET /api/pricing': 'Query pricing',
  'GET /api/option/': 'View system settings',
  'PUT /api/option/': 'Update system settings',
  'GET /api/option/model_pricing': 'View model pricing',
  'PATCH /api/option/model_pricing': 'Update model pricing',
  'GET /api/redemption/': 'Query redemption codes',
  'GET /api/redemption/search': 'Query redemption codes',
  'GET /api/redemption/:id': 'View redemption code details',
  'GET /api/group/': 'Query groups',
}

// Ordered from most-specific prefix to least-specific so nested routes resolve
// to the right resource label before falling back to their parent group.
const ACCESS_TOKEN_RESOURCE_PREFIXES: Array<{
  prefix: string
  resourceKey: string
}> = [
  { prefix: '/api/user/access_tokens', resourceKey: 'Access tokens' },
  { prefix: '/api/user/passkey', resourceKey: 'Passkey' },
  { prefix: '/api/user/2fa', resourceKey: 'Two-Factor Authentication' },
  { prefix: '/api/user/topup', resourceKey: 'Top-up' },
  { prefix: '/api/user/sessions', resourceKey: 'Account security' },
  { prefix: '/api/user/oauth', resourceKey: 'Account security' },
  { prefix: '/api/user/aff', resourceKey: 'Wallet' },
  { prefix: '/api/user/checkin', resourceKey: 'Wallet' },
  { prefix: '/api/user/pay', resourceKey: 'Wallet' },
  { prefix: '/api/user/amount', resourceKey: 'Wallet' },
  { prefix: '/api/user/stripe', resourceKey: 'Wallet' },
  { prefix: '/api/user/creem', resourceKey: 'Wallet' },
  { prefix: '/api/user/waffo', resourceKey: 'Wallet' },
  { prefix: '/api/user', resourceKey: 'Users' },
  { prefix: '/api/channel', resourceKey: 'Channels' },
  { prefix: '/api/token', resourceKey: 'API keys' },
  { prefix: '/api/log', resourceKey: 'Logs' },
  { prefix: '/api/audit', resourceKey: 'Audit Logs' },
  { prefix: '/api/data', resourceKey: 'Dashboard' },
  { prefix: '/api/redemption', resourceKey: 'Redemption codes' },
  { prefix: '/api/models', resourceKey: 'Models' },
  { prefix: '/api/vendors', resourceKey: 'Vendors' },
  { prefix: '/api/group', resourceKey: 'Groups' },
  { prefix: '/api/prefill_group', resourceKey: 'Groups' },
  { prefix: '/api/subscription', resourceKey: 'Subscriptions' },
  { prefix: '/api/deployments', resourceKey: 'Deployments' },
  { prefix: '/api/plugin', resourceKey: 'Plugins' },
  { prefix: '/api/request_plugin', resourceKey: 'Plugins' },
  { prefix: '/api/task_plugin_options', resourceKey: 'Plugins' },
  { prefix: '/api/option', resourceKey: 'System settings' },
  { prefix: '/api/custom-oauth-provider', resourceKey: 'System settings' },
  { prefix: '/api/ratio_sync', resourceKey: 'System settings' },
  { prefix: '/api/azure-tiers', resourceKey: 'System settings' },
  { prefix: '/api/openai-tiers', resourceKey: 'System settings' },
  { prefix: '/api/proxy-pool', resourceKey: 'System settings' },
  { prefix: '/api/dispatcher', resourceKey: 'System settings' },
  { prefix: '/api/performance', resourceKey: 'Operations' },
  { prefix: '/api/system-task', resourceKey: 'Operations' },
  { prefix: '/api/system-info', resourceKey: 'Operations' },
  { prefix: '/api/task', resourceKey: 'Task Logs' },
  { prefix: '/api/mj', resourceKey: 'Task Logs' },
  { prefix: '/api/pricing', resourceKey: 'Pricing' },
  { prefix: '/api/authz', resourceKey: 'Permissions' },
  { prefix: '/api/oauth', resourceKey: 'Account security' },
  { prefix: '/api/verify', resourceKey: 'Account security' },
]

function matchesRoutePrefix(route: string, prefix: string): boolean {
  return route === prefix || route.startsWith(`${prefix}/`)
}

function describeAccessTokenRoute(
  method: string,
  route: string,
  t: TFunction
): string | null {
  const normalizedMethod = method.trim().toUpperCase()
  const normalizedRoute = route.trim()
  if (!normalizedRoute) return null

  if (normalizedMethod) {
    const exactKey =
      ACCESS_TOKEN_ROUTE_LABELS[`${normalizedMethod} ${normalizedRoute}`]
    if (exactKey) return t(exactKey)
  }

  for (const item of ACCESS_TOKEN_RESOURCE_PREFIXES) {
    if (!matchesRoutePrefix(normalizedRoute, item.prefix)) continue
    const resource = t(item.resourceKey)
    if (normalizedMethod === 'GET' || normalizedMethod === 'HEAD') {
      return t('Query {{resource}}', { resource })
    }
    if (normalizedMethod === 'PUT' || normalizedMethod === 'PATCH') {
      return t('Update {{resource}}', { resource })
    }
    if (normalizedMethod === 'DELETE') {
      return t('Delete {{resource}}', { resource })
    }
    if (normalizedMethod === 'POST') {
      return t('Operate on {{resource}}', { resource })
    }
  }

  if (normalizedMethod) {
    return t('Request {{method}} {{route}}', {
      method: normalizedMethod,
      route: normalizedRoute,
      interpolation: { escapeValue: false },
    })
  }
  return t('Request {{route}}', {
    route: normalizedRoute,
    interpolation: { escapeValue: false },
  })
}

export function describeAccessTokenFailureReason(
  reason: string,
  t: TFunction
): string {
  switch (reason) {
    case 'expired':
      return t('Access token expired')
    case 'scope_denied':
      return t('The access token lacks the required permission')
    case 'route_undeclared':
      return t('Access tokens cannot use this feature')
    case 'session_required':
      return t('This feature requires signing in to the dashboard')
    default:
      return reason
  }
}

export function describeAccessTokenRequest(
  method: string,
  route: string,
  failureReason: string | undefined,
  t: TFunction
): { summary: string; description: string } {
  const routeSummary = describeAccessTokenRoute(method, route, t)
  const reasonLabel = failureReason
    ? describeAccessTokenFailureReason(failureReason, t)
    : ''
  if (!routeSummary) {
    return {
      summary: t('Access token call'),
      description: reasonLabel,
    }
  }
  const viaToken = t('Via access token')
  return {
    summary: routeSummary,
    description: reasonLabel ? `${viaToken} · ${reasonLabel}` : viaToken,
  }
}
