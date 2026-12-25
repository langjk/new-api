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
import { createFileRoute, redirect } from '@tanstack/react-router'
import z from 'zod'

import { SyncLogs } from '@/features/usage-logs/sync'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

const positiveIntSchema = z
  .preprocess((value) => {
    if (value == null || value === '') return undefined
    const parsed = Number(value)
    return Number.isInteger(parsed) && parsed > 0 ? parsed : undefined
  }, z.number().int().positive().optional())
  .catch(undefined)

export const syncLogsSearchSchema = z.object({
  channelId: positiveIntSchema,
  onlyDelta: z.boolean().optional().catch(undefined),
})

function SyncLogsRouteComponent() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()

  return (
    <SyncLogs
      initialChannelId={
        search.channelId !== undefined ? String(search.channelId) : undefined
      }
      initialOnlyDelta={search.onlyDelta}
      onResetSearch={() => {
        if (search.channelId !== undefined || search.onlyDelta !== undefined) {
          void navigate({ search: {}, replace: true })
        }
      }}
    />
  )
}

export const Route = createFileRoute('/_authenticated/usage-logs/sync')({
  beforeLoad: () => {
    const { auth } = useAuthStore.getState()
    if (!auth.user || auth.user.role < ROLE.ADMIN) {
      throw redirect({
        to: '/403',
      })
    }
  },
  validateSearch: syncLogsSearchSchema,
  component: SyncLogsRouteComponent,
})
