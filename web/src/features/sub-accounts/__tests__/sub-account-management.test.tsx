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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SubAccounts } from '..'
import { SubAccountPasswordDialog } from '../components/sub-account-password-dialog'
import type { SubAccount, SubAccountList } from '../types'

const LIST_URL = '/api/supplier/sub-accounts/'

const existing: SubAccount = {
  id: 7,
  username: 'sub-seven',
  display_name: 'Sub Seven',
  remark: '',
  status: 1,
  created_at: 1_700_000_000,
  last_login_at: 0,
  must_change_password: true,
  channel_count: 3,
}

function mockReads(scope: string, list: SubAccountList) {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/verify/methods') {
      return {
        data: {
          success: true,
          data: {
            scope,
            methods: [{ method: '2fa', available: true }],
            oauth_providers: [],
            password_encryption_enabled: false,
          },
        },
      }
    }
    if (url === LIST_URL) return { data: { success: true, data: list } }
    throw new Error(`Unexpected GET ${url}`)
  })
}

function proofResponse(scope: string, proofToken: string) {
  return {
    data: {
      success: true,
      data: {
        proof_token: proofToken,
        method: '2fa',
        scope,
        expires_at: Math.floor(Date.now() / 1000) + 60,
      },
    },
  }
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <SubAccounts />
    </QueryClientProvider>
  )
}

async function completeTwoFactorVerification() {
  await userEvent.type(
    await screen.findByLabelText('Authenticator code or backup code'),
    '123456'
  )
  await userEvent.click(screen.getByRole('button', { name: 'Verify' }))
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('creating a sub-account binds the proof to the username and shows the generated password once', async () => {
  mockReads('supplier.sub_account.create', { items: [], limit: 2 })
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/verify') {
      return proofResponse('supplier.sub_account.create', 'create-proof')
    }
    if (url === LIST_URL) {
      return {
        data: {
          success: true,
          data: { id: 9, username: 'sub-one', password: 'Gen3rated-Secret' },
        },
      }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderPage()

  await userEvent.click(
    await screen.findByRole('button', { name: 'Create sub-account' })
  )
  await userEvent.type(screen.getByLabelText('Username'), '  sub-one ')
  await userEvent.click(screen.getByRole('button', { name: 'Create' }))
  await completeTwoFactorVerification()

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      LIST_URL,
      { username: 'sub-one', display_name: '', remark: '' },
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'create-proof' },
        singleUseAuthorization: true,
      })
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope: 'supplier.sub_account.create',
      context: { username: 'sub-one' },
    }),
    expect.anything()
  )
  expect(await screen.findByLabelText('Password')).toHaveValue(
    'Gen3rated-Secret'
  )

  await userEvent.keyboard('{Escape}')
  await waitFor(() =>
    expect(screen.queryByDisplayValue('Gen3rated-Secret')).toBeNull()
  )
})

it('resetting a password is confirmed first, bound to the sub-account and action, and reveals the new password', async () => {
  mockReads('supplier.sub_account.manage', { items: [existing], limit: 2 })
  const post = vi.spyOn(api, 'post').mockImplementation(async (url) => {
    if (url === '/api/verify') {
      return proofResponse('supplier.sub_account.manage', 'reset-proof')
    }
    if (url === '/api/supplier/sub-accounts/7/manage') {
      return { data: { success: true, data: { password: 'N3w-Secret-Pass' } } }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
  renderPage()

  await userEvent.click(
    await screen.findByRole('button', { name: 'Actions for sub-seven' })
  )
  await userEvent.click(
    await screen.findByRole('menuitem', { name: 'Reset password' })
  )
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(
    await screen.findByRole('button', { name: 'Reset password' })
  )
  await completeTwoFactorVerification()

  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/supplier/sub-accounts/7/manage',
      { action: 'reset_password' },
      expect.objectContaining({
        headers: { 'X-Security-Proof': 'reset-proof' },
        singleUseAuthorization: true,
      })
    )
  )
  expect(post).toHaveBeenCalledWith(
    '/api/verify',
    expect.objectContaining({
      scope: 'supplier.sub_account.manage',
      context: { user_id: 7, action: 'reset_password' },
    }),
    expect.anything()
  )
  expect(await screen.findByLabelText('Password')).toHaveValue(
    'N3w-Secret-Pass'
  )
})

it('creation is unavailable once the supplier reaches its sub-account limit', async () => {
  mockReads('supplier.sub_account.create', { items: [existing], limit: 1 })
  renderPage()

  expect(await screen.findByText('sub-seven')).toBeInTheDocument()
  expect(screen.getByText('1 of 1 sub-accounts used')).toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: 'Create sub-account' })
  ).toBeDisabled()
})

it('copies site URL, username, and password together from the password dialog', async () => {
  const user = userEvent.setup()
  const writeText = vi
    .spyOn(navigator.clipboard, 'writeText')
    .mockResolvedValue()

  render(
    <SubAccountPasswordDialog
      credential={{ username: 'sky', password: 'Gen3rated-Secret' }}
      onClose={vi.fn()}
    />
  )

  await user.click(screen.getByRole('button', { name: 'Copy All' }))

  expect(writeText).toHaveBeenCalledWith(
    `Site URL: ${window.location.origin}\nUsername: sky\nPassword: Gen3rated-Secret`
  )
  expect(screen.getByRole('button', { name: 'Copied' })).toBeInTheDocument()
})
