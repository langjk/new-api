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
import type { StatusVariant } from '@/components/status-badge'

import type { AuditSeverity } from '../api'

export type AuditSeverityMeta = {
  severity: AuditSeverity
  labelKey: string
  variant: StatusVariant
  rowClassName: string
  mobileRowClassName: string
}

export const AUDIT_SEVERITY_META: Record<AuditSeverity, AuditSeverityMeta> = {
  critical: {
    severity: 'critical',
    labelKey: 'Critical',
    variant: 'danger',
    rowClassName: 'bg-rose-50/50 dark:bg-rose-950/25',
    mobileRowClassName: 'border-l-2 border-l-destructive',
  },
  high: {
    severity: 'high',
    labelKey: 'High risk',
    variant: 'warning',
    rowClassName: 'bg-amber-50/45 dark:bg-amber-950/20',
    mobileRowClassName: 'border-l-2 border-l-amber-500',
  },
  medium: {
    severity: 'medium',
    labelKey: 'Medium risk',
    variant: 'info',
    rowClassName: '',
    mobileRowClassName: '',
  },
  info: {
    severity: 'info',
    labelKey: 'Routine',
    variant: 'neutral',
    rowClassName: '',
    mobileRowClassName: '',
  },
}

export const AUDIT_SEVERITY_FILTER_OPTIONS = [
  { value: 'all', labelKey: 'All severities' },
  { value: 'critical', labelKey: 'Critical' },
  { value: 'critical,high', labelKey: 'High & above' },
  { value: 'critical,high,medium', labelKey: 'Medium & above' },
  { value: 'high', labelKey: 'High risk' },
  { value: 'medium', labelKey: 'Medium risk' },
  { value: 'info', labelKey: 'Routine' },
] as const

const AUDIT_CATEGORY_LABEL_KEYS: Record<string, string> = {
  login: 'Login',
  security: 'Account security',
  operation: 'Operation audit',
  access_token: 'Access token calls',
}

export function normalizeAuditSeverity(
  severity?: string,
  success?: boolean
): AuditSeverity {
  if (
    severity === 'critical' ||
    severity === 'high' ||
    severity === 'medium' ||
    severity === 'info'
  ) {
    return severity
  }
  return success === false ? 'medium' : 'info'
}

export function getAuditSeverityMeta(
  severity?: string,
  success?: boolean
): AuditSeverityMeta {
  return AUDIT_SEVERITY_META[normalizeAuditSeverity(severity, success)]
}

export function getAuditCategoryLabelKey(category?: string): string | null {
  if (!category) return null
  return AUDIT_CATEGORY_LABEL_KEYS[category] ?? null
}
