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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore, type AuthBundle } from '@/stores/auth-store'

import { useAuthRedirect } from '../../hooks/use-auth-redirect'
import type { ForcePasswordChangeChallenge } from '../../secure-verification/types'
import { ForcePasswordChangeForm } from '../components/force-password-change-form'

const navigate = vi.fn().mockResolvedValue(undefined)

vi.mock('@tanstack/react-router', async () => {
  const actual = await vi.importActual<typeof import('@tanstack/react-router')>(
    '@tanstack/react-router'
  )
  return {
    ...actual,
    useNavigate: () => navigate,
  }
})

function buildChallenge(
  overrides?: Partial<ForcePasswordChangeChallenge>
): ForcePasswordChangeChallenge {
  return {
    require_password_change: true,
    flow_token: 'force-pw-flow-token',
    expires_at: Math.floor(Date.now() / 1000) + 600,
    password_encryption_enabled: false,
    ...overrides,
  }
}

function buildAuthBundle(): AuthBundle {
  const now = Math.floor(Date.now() / 1000)
  return {
    access_token: 'access-token-after-change',
    token_type: 'Bearer',
    access_expires_at: now + 900,
    user: {
      id: 7,
      username: 'new-user',
      role: 1,
      has_password: true,
      must_change_password: false,
    },
    session: {
      sid: 'sid-after-change',
      current: true,
      login_method: 'password',
      ip: '127.0.0.1',
      user_agent: 'vitest',
      created_at: now,
      last_active_at: now,
      expires_at: now + 86400,
    },
  }
}

function LoginHandoffHarness(props: { result: unknown; redirectTo?: string }) {
  const { handleLoginResult } = useAuthRedirect()
  return (
    <button
      type='button'
      onClick={() => void handleLoginResult(props.result, props.redirectTo)}
    >
      Process login
    </button>
  )
}

describe('ForcePasswordChangeForm and login handoff', () => {
  beforeEach(() => {
    navigate.mockClear()
    useAuthStore.getState().auth.reset('complete')
  })

  afterEach(() => {
    vi.restoreAllMocks()
    useAuthStore.getState().auth.reset('complete')
  })

  it('stores pendingPasswordChange and routes to /change-password on login challenge', async () => {
    const user = userEvent.setup()
    const challenge = buildChallenge()

    render(<LoginHandoffHarness result={challenge} redirectTo='/pricing' />)
    await user.click(screen.getByRole('button', { name: 'Process login' }))

    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/change-password',
        replace: true,
      })
    )
    expect(useAuthStore.getState().auth.pendingPasswordChange).toEqual({
      challenge,
      redirectTo: '/pricing',
    })
    expect(useAuthStore.getState().auth.accessToken).toBeNull()
  })

  it('redirects back to /sign-in when no pending password change flow exists', async () => {
    render(<ForcePasswordChangeForm />)

    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        to: '/sign-in',
        replace: true,
      })
    )
  })

  it('rejects weak passwords client-side and allows retrying with a strong password', async () => {
    const user = userEvent.setup()
    const bundle = buildAuthBundle()
    const post = vi
      .spyOn(api, 'post')
      .mockResolvedValueOnce({
        data: {
          success: false,
          code: 'PASSWORD_POLICY_REJECTED',
          message: 'New password must be different from current password',
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          message: '',
          data: bundle,
        },
      })

    useAuthStore.getState().auth.setPendingPasswordChange({
      challenge: buildChallenge(),
      redirectTo: '/keys',
    })

    render(<ForcePasswordChangeForm />)

    // First attempt: weak password blocked by client validation.
    await user.type(screen.getByLabelText('New Password'), 'WeakPass123!')
    await user.type(
      screen.getByLabelText('Confirm New Password'),
      'WeakPass123!'
    )
    await user.click(
      screen.getByRole('button', { name: 'Update password and sign in' })
    )
    await waitFor(() =>
      expect(screen.getByLabelText('New Password')).toHaveAttribute(
        'aria-invalid',
        'true'
      )
    )
    expect(post).not.toHaveBeenCalled()

    // Second attempt: server rejects reusing current password -> stays on form.
    await user.clear(screen.getByLabelText('New Password'))
    await user.clear(screen.getByLabelText('Confirm New Password'))
    await user.type(
      screen.getByLabelText('New Password'),
      'Initial-Temp-Pass-2026!'
    )
    await user.type(
      screen.getByLabelText('Confirm New Password'),
      'Initial-Temp-Pass-2026!'
    )
    await user.click(
      screen.getByRole('button', { name: 'Update password and sign in' })
    )

    await waitFor(() =>
      expect(
        screen.getByText('New password must be different from current password')
      ).toBeVisible()
    )
    expect(navigate).not.toHaveBeenCalled()

    // Third attempt: strong new password succeeds and logs in.
    await user.clear(screen.getByLabelText('New Password'))
    await user.clear(screen.getByLabelText('Confirm New Password'))
    await user.type(
      screen.getByLabelText('New Password'),
      'Fresh-Strong-Pass-2026!'
    )
    await user.type(
      screen.getByLabelText('Confirm New Password'),
      'Fresh-Strong-Pass-2026!'
    )
    await user.click(
      screen.getByRole('button', { name: 'Update password and sign in' })
    )

    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({
        href: '/keys',
        replace: true,
      })
    )
    expect(post).toHaveBeenLastCalledWith(
      '/api/user/login/change-password',
      {
        flow_token: 'force-pw-flow-token',
        new_password: 'Fresh-Strong-Pass-2026!',
      },
      expect.objectContaining({ skipAuthRefresh: true })
    )
    expect(useAuthStore.getState().auth.accessToken).toBe(
      'access-token-after-change'
    )
    expect(useAuthStore.getState().auth.pendingPasswordChange).toBeNull()
  })
})
