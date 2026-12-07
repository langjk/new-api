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
import { api } from '@/lib/api'
import {
  AuthOperationError,
  authRequestOptions,
  authResult,
} from '@/lib/secure-verification'

import type {
  SubAccountInput,
  SubAccountList,
  SubAccountManageAction,
  SubAccountProfile,
} from './types'

const BASE_URL = '/api/supplier/sub-accounts'

// A step-up proof is single-use, so the request carrying it must never be
// replayed by the auth-refresh interceptor; it refreshes first instead.
function proofOptions(proofToken: string, signal: AbortSignal) {
  return {
    ...authRequestOptions,
    headers: { 'X-Security-Proof': proofToken },
    singleUseAuthorization: true,
    signal,
  }
}

export function listSubAccounts(): Promise<SubAccountList> {
  return authResult(
    api.get(`${BASE_URL}/`, authRequestOptions),
    'Failed to load sub-accounts'
  )
}

/** Creates a sub-account and returns its one-time initial password. */
export async function createSubAccount(
  input: SubAccountInput,
  proofToken: string,
  signal: AbortSignal
): Promise<{ id: number; username: string; password: string }> {
  const created = await authResult<{
    id: number
    username: string
    password: string
  }>(
    api.post(`${BASE_URL}/`, input, proofOptions(proofToken, signal)),
    'Failed to create sub-account'
  )
  if (!created?.password) {
    throw new AuthOperationError('Failed to create sub-account')
  }
  return created
}

export async function updateSubAccount(
  id: number,
  input: SubAccountProfile
): Promise<void> {
  await authResult(
    api.put(`${BASE_URL}/${id}`, input, authRequestOptions),
    'Failed to save sub-account'
  )
}

/**
 * Runs one action on a sub-account. A password reset returns the new
 * one-time password; the other actions return nothing.
 */
export async function manageSubAccount(
  id: number,
  action: SubAccountManageAction,
  proofToken: string,
  signal: AbortSignal
): Promise<{ password?: string }> {
  const result = await authResult<{ password?: string } | null>(
    api.post(
      `${BASE_URL}/${id}/manage`,
      { action },
      proofOptions(proofToken, signal)
    ),
    'Failed to update sub-account'
  )
  if (action === 'reset_password' && !result?.password) {
    throw new AuthOperationError('Failed to update sub-account')
  }
  return result ?? {}
}
