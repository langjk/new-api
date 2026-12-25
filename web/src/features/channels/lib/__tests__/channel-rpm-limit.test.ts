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
import { describe, expect, test } from 'vitest'

import { ERROR_MESSAGES } from '../../constants'
import { channelSchema } from '../../types'
import { getChannelConfigurationState } from '../channel-configuration'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  MAX_CHANNEL_RPM_LIMIT,
  channelFormSchema,
  transformChannelToFormDefaults,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
} from '../channel-form'

describe('channel RPM limit form contract', () => {
  test('defaults to unlimited and omits rpm_limit from serialized settings when unset or 0', () => {
    expect(CHANNEL_FORM_DEFAULT_VALUES.rpm_limit).toBeUndefined()

    const defaultForm = channelFormSchema.parse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'OpenAI',
      type: 1,
      key: 'sk-test',
      models: 'gpt-4o',
    })
    const createSettings = JSON.parse(
      transformFormDataToCreatePayload(defaultForm).channel.settings ?? '{}'
    )
    expect(createSettings).not.toHaveProperty('rpm_limit')

    const zeroForm = channelFormSchema.parse({
      ...defaultForm,
      rpm_limit: 0,
      settings: '{"rpm_limit":120}',
    })
    const updateSettings = JSON.parse(
      transformFormDataToUpdatePayload(zeroForm, 10).settings ?? '{}'
    )
    expect(updateSettings).not.toHaveProperty('rpm_limit')
  })

  test('round-trips positive rpm_limit and marks routingStrategy configured', () => {
    const form = channelFormSchema.parse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'OpenAI',
      type: 1,
      key: 'sk-test',
      models: 'gpt-4o',
      rpm_limit: 120,
    })

    const payload = transformFormDataToCreatePayload(form).channel
    expect(JSON.parse(payload.settings ?? '{}')).toMatchObject({
      rpm_limit: 120,
    })

    const channel = channelSchema.parse({
      ...payload,
      other: '',
      remark: '',
      id: 42,
      status: 1,
      created_time: 1,
      test_time: 0,
      response_time: 0,
      balance_updated_time: 0,
    })
    expect(transformChannelToFormDefaults(channel).rpm_limit).toBe(120)

    const configState = getChannelConfigurationState(form, {}, false)
    expect(configState.blocks.routingStrategy).toBe('configured')
    expect(configState.sections.routing).toBe('configured')
  })

  test.each([-1, 1.5, MAX_CHANNEL_RPM_LIMIT + 1])(
    'rejects invalid rpm_limit value %s',
    (invalidValue) => {
      const result = channelFormSchema.safeParse({
        ...CHANNEL_FORM_DEFAULT_VALUES,
        name: 'OpenAI',
        type: 1,
        key: 'sk-test',
        models: 'gpt-4o',
        rpm_limit: invalidValue,
      })
      expect(result.success).toBe(false)
      if (!result.success) {
        expect(result.error.issues[0]?.message).toBe(
          ERROR_MESSAGES.INVALID_RPM_LIMIT
        )
      }
    }
  )
})
