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
import { zodResolver } from '@hookform/resolvers/zod'
import axios from 'axios'
import { KeyRound, Loader2 } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { PasswordInput } from '@/components/password-input'
import {
  PasswordConfirmationStatus,
  PasswordStrength,
} from '@/components/password-strength'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { completeForcePasswordChange } from '@/features/auth/api'
import { useAuthRedirect } from '@/features/auth/hooks/use-auth-redirect'
import { isAuthBundle } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'
import { AuthOperationError } from '@/lib/secure-verification'
import {
  createServerError,
  getServerErrorMessage,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

const forcePasswordChangeSchema = z
  .object({
    newPassword: accountPasswordSchema,
    confirmPassword: z.string().min(1, 'Please confirm your password'),
  })
  .refine((data) => data.newPassword === data.confirmPassword, {
    message: 'Passwords do not match',
    path: ['confirmPassword'],
  })

type ForcePasswordChangeValues = z.infer<typeof forcePasswordChangeSchema>

const TERMINAL_FLOW_CODES = new Set([
  'AUTH_FLOW_INVALID',
  'AUTH_TOKEN_INVALID',
  'ACCOUNT_SECURITY_STATE_CHANGED',
])

export function ForcePasswordChangeForm() {
  const { t } = useTranslation()
  // Transfer the pending challenge from navigation handoff into this page's
  // lifetime so reloading or leaving the page cannot resume it from storage.
  const pending = useRef(
    useAuthStore.getState().auth.pendingPasswordChange
  ).current
  const initialSessionID = useRef(
    useAuthStore.getState().auth.session?.sid
  ).current
  const sessionID = useAuthStore((state) => state.auth.session?.sid)
  const { handleLoginSuccess, redirectToLogin } = useAuthRedirect()
  const [isSubmitting, setIsSubmitting] = useState(false)
  const completed = useRef(false)

  const form = useForm<ForcePasswordChangeValues>({
    resolver: zodResolver(forcePasswordChangeSchema),
    defaultValues: {
      newPassword: '',
      confirmPassword: '',
    },
  })

  const newPasswordValue = useWatch({
    control: form.control,
    name: 'newPassword',
  })
  const confirmPasswordValue = useWatch({
    control: form.control,
    name: 'confirmPassword',
  })

  useEffect(() => {
    if (completed.current) return
    if (!pending || pending.challenge.expires_at * 1000 <= Date.now()) {
      redirectToLogin()
      return
    }
    if (sessionID !== initialSessionID) {
      return
    }
    if (useAuthStore.getState().auth.pendingPasswordChange === pending) {
      useAuthStore.getState().auth.setPendingPasswordChange(null)
    }
  }, [pending, initialSessionID, sessionID, redirectToLogin])

  if (!pending) {
    return null
  }

  async function onSubmit(values: ForcePasswordChangeValues) {
    if (!pending) {
      redirectToLogin()
      return
    }
    if (pending.challenge.expires_at * 1000 <= Date.now()) {
      handleServerError(
        new AuthOperationError(
          'Login flow expired. Please sign in again.',
          'AUTH_FLOW_INVALID'
        )
      )
      redirectToLogin()
      return
    }

    setIsSubmitting(true)
    try {
      const res = await completeForcePasswordChange({
        flow_token: pending.challenge.flow_token,
        new_password: values.newPassword,
        passwordEncryptionEnabled: Boolean(
          pending.challenge.password_encryption_enabled
        ),
      })

      if (res.success && isAuthBundle(res.data)) {
        completed.current = true
        form.reset()
        await handleLoginSuccess(res.data, pending.redirectTo)
        toast.success(t('Password updated successfully.'))
        return
      }

      if (res.code === 'PASSWORD_POLICY_REJECTED') {
        form.setError(
          'newPassword',
          {
            type: 'server',
            message: getServerErrorMessage(
              res,
              t('Password does not meet security requirements.')
            ),
          },
          { shouldFocus: true }
        )
        return
      }

      handleServerError(createServerError(res, t('Failed to update password')))
      if (res.code && TERMINAL_FLOW_CODES.has(res.code)) {
        redirectToLogin()
      }
    } catch (error: unknown) {
      const code = axios.isAxiosError(error)
        ? (error.response?.data as { code?: string } | undefined)?.code
        : undefined
      if (code === 'PASSWORD_POLICY_REJECTED') {
        form.setError(
          'newPassword',
          {
            type: 'server',
            message: getServerErrorMessage(
              error,
              t('Password does not meet security requirements.')
            ),
          },
          { shouldFocus: true }
        )
        return
      }
      handleServerError(
        AuthOperationError.from(error, t('Failed to update password'))
      )
      if (code && TERMINAL_FLOW_CODES.has(code)) {
        redirectToLogin()
      }
    } finally {
      setIsSubmitting(false)
    }
  }

  return (
    <Form {...form}>
      <form onSubmit={form.handleSubmit(onSubmit)} className='grid gap-4'>
        <FormField
          control={form.control}
          name='newPassword'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{t('New Password')}</FormLabel>
              <FormControl describedBy='force-change-password-strength'>
                <PasswordInput
                  {...field}
                  placeholder={t('Enter strong password (15–128 characters)')}
                  autoComplete='new-password'
                  disabled={isSubmitting}
                />
              </FormControl>
              <PasswordStrength
                id='force-change-password-strength'
                value={newPasswordValue}
              />
              <FormMessage />
            </FormItem>
          )}
        />

        <FormField
          control={form.control}
          name='confirmPassword'
          render={({ field, fieldState }) => (
            <FormItem>
              <FormLabel>{t('Confirm New Password')}</FormLabel>
              <FormControl describedBy='force-change-password-confirmation'>
                <PasswordInput
                  {...field}
                  placeholder={t('Confirm new password')}
                  autoComplete='new-password'
                  disabled={isSubmitting}
                />
              </FormControl>
              <PasswordConfirmationStatus
                id='force-change-password-confirmation'
                password={newPasswordValue}
                confirmation={confirmPasswordValue}
                hasFieldError={!!fieldState.error}
              />
              <FormMessage />
            </FormItem>
          )}
        />

        <Button
          type='submit'
          className='mt-2 w-full justify-center gap-2'
          disabled={isSubmitting}
        >
          {isSubmitting ? <Loader2 className='animate-spin' /> : <KeyRound />}
          {t('Update password and sign in')}
        </Button>
      </form>
    </Form>
  )
}
