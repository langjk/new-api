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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  useSecureVerification,
  type RequestVerificationOptions,
} from '@/features/auth/secure-verification'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { useAuthStore } from '@/stores/auth-store'

import {
  createSubAccount,
  listSubAccounts,
  manageSubAccount,
  updateSubAccount,
} from '../api'
import type {
  SubAccount,
  SubAccountCredential,
  SubAccountInput,
  SubAccountManageAction,
  SubAccountProfile,
} from '../types'

const MANAGE_TITLES: Record<SubAccountManageAction, string> = {
  disable: 'Verify to disable sub-account',
  enable: 'Verify to enable sub-account',
  logout: 'Verify to sign out sub-account',
  reset_password: 'Verify to reset sub-account password',
  delete: 'Verify to delete sub-account',
}

const MANAGE_SUCCESS: Record<SubAccountManageAction, string> = {
  disable: 'Sub-account disabled',
  enable: 'Sub-account enabled',
  logout: 'Sub-account signed out',
  reset_password: 'Sub-account password reset',
  delete: 'Sub-account deleted',
}

const subAccountsQueryKey = (userId: number | undefined) =>
  ['supplier', 'sub-accounts', userId] as const

export function useSubAccounts() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const userId = useAuthStore((state) => state.auth.user?.id)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  // A generated password lives only here, outside the query cache, and is
  // dropped when the signed-in account or session changes.
  const [credential, setCredential] = useState<
    | (SubAccountCredential & {
        userId: number | undefined
        sessionId: string | undefined
      })
    | null
  >(null)
  const [pending, setPending] = useState(false)
  const currentOperation = useRef<AbortController | null>(null)
  const verification = useSecureVerification()
  const requestVerification = verification.requestVerification
  const cancelVerification = verification.cancel
  const list = useQuery({
    queryKey: subAccountsQueryKey(userId),
    queryFn: listSubAccounts,
    retry: false,
  })
  useEffect(
    () => () => {
      const current = currentOperation.current
      currentOperation.current = null
      current?.abort()
      cancelVerification()
      setPending(false)
      setCredential(null)
    },
    [cancelVerification, userId, sessionId]
  )

  const invalidateList = useCallback(
    () => client.invalidateQueries({ queryKey: subAccountsQueryKey(userId) }),
    [client, userId]
  )

  // Runs one verified action at a time; the proof never leaves this call.
  const runVerified = useCallback(
    async <T>(
      operation: RequestVerificationOptions,
      action: (proofToken: string, signal: AbortSignal) => Promise<T>
    ): Promise<T | undefined> => {
      if (currentOperation.current) return undefined
      const controller = new AbortController()
      currentOperation.current = controller
      setPending(true)
      try {
        const proof = await requestVerification(operation)
        if (currentOperation.current !== controller || !proof) return undefined
        const result = await action(proof.proof_token, controller.signal)
        if (currentOperation.current !== controller) return undefined
        void invalidateList()
        return result
      } catch (error) {
        if (currentOperation.current !== controller) return undefined
        const failure = AuthOperationError.from(error)
        if (failure.code !== 'AUTH_CANCELLED') handleServerError(failure)
        void invalidateList()
        return undefined
      } finally {
        if (currentOperation.current === controller) {
          currentOperation.current = null
          setPending(false)
        }
      }
    },
    [requestVerification, invalidateList]
  )

  const create = useCallback(
    async (input: SubAccountInput) => {
      const created = await runVerified(
        {
          scope: 'supplier.sub_account.create',
          context: { username: input.username },
          title: t('Verify to create sub-account'),
          description: t(
            'Confirm your identity before creating the sub-account {{username}}.',
            { username: input.username }
          ),
        },
        (proofToken, signal) => createSubAccount(input, proofToken, signal)
      )
      if (!created) return false
      setCredential({
        username: created.username,
        password: created.password,
        userId,
        sessionId,
      })
      toast.success(t('Sub-account created'))
      return true
    },
    [runVerified, t, userId, sessionId]
  )

  const manage = useCallback(
    async (account: SubAccount, action: SubAccountManageAction) => {
      const result = await runVerified(
        {
          scope: 'supplier.sub_account.manage',
          context: { user_id: account.id, action },
          title: t(MANAGE_TITLES[action]),
          description: t(
            'Confirm your identity before changing the sub-account {{username}}.',
            { username: account.username }
          ),
        },
        (proofToken, signal) =>
          manageSubAccount(account.id, action, proofToken, signal)
      )
      if (!result) return false
      if (action === 'reset_password' && result.password) {
        setCredential({
          username: account.username,
          password: result.password,
          userId,
          sessionId,
        })
      }
      toast.success(t(MANAGE_SUCCESS[action]))
      return true
    },
    [runVerified, t, userId, sessionId]
  )

  const updateMutation = useMutation({
    mutationFn: (input: { id: number; profile: SubAccountProfile }) =>
      updateSubAccount(input.id, input.profile),
    onSuccess: () => {
      toast.success(t('Saved successfully'))
      void invalidateList()
    },
    onError: (error) => handleServerError(error),
  })
  const updateProfile = updateMutation.mutateAsync
  const update = useCallback(
    async (id: number, profile: SubAccountProfile) => {
      try {
        await updateProfile({ id, profile })
        return true
      } catch {
        return false
      }
    },
    [updateProfile]
  )

  return {
    list,
    pending: pending || updateMutation.isPending,
    create,
    manage,
    update,
    credential:
      credential &&
      credential.userId === userId &&
      credential.sessionId === sessionId
        ? { username: credential.username, password: credential.password }
        : null,
    clearCredential: () => setCredential(null),
    /** True while the step-up dialog runs; other dialogs hide behind it. */
    verificationActive: verification.isActive,
    verificationDialogProps: verification.dialogProps,
  }
}
