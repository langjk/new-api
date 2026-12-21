import { expect, test } from 'vitest'

import {
  ANTHROPIC_DEFAULT_MODELS,
  GPT_DEFAULT_MODELS,
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  createChannelFormSchema,
  transformFormDataToCreatePayload,
  transformFormDataToUpdatePayload,
} from '../channel-form'

test.each([
  { type: 1, defaults: GPT_DEFAULT_MODELS },
  { type: 14, defaults: ANTHROPIC_DEFAULT_MODELS },
])('channel type $type uses defaults only when blank', ({ type, defaults }) => {
  for (const models of ['', '  ', 'custom-model']) {
    const form = channelFormSchema.parse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'Channel',
      type,
      key: 'test',
      models,
    })
    expect(transformFormDataToCreatePayload(form).channel.models).toBe(
      models.trim() || defaults
    )
    expect(transformFormDataToUpdatePayload(form, 123).models).toBe(
      models.trim() || defaults
    )
  }
})
test('other providers still require models', () => {
  expect(
    channelFormSchema.safeParse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'Gemini',
      type: 24,
      key: 'test',
      models: '',
    }).success
  ).toBe(false)
})

test('server-configured default models override built-in defaults and allow clearing', () => {
  const customDefaults = { 24: 'gemini-2.5-pro,gemini-2.5-flash' }
  const schema = createChannelFormSchema(customDefaults)

  // OpenAI was removed from customDefaults, so blank models must now fail validation.
  expect(
    schema.safeParse({
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'OpenAI',
      type: 1,
      key: 'test',
      models: '',
    }).success
  ).toBe(false)

  // Gemini has custom defaults, so blank models pass and expand in payloads.
  const geminiForm = schema.parse({
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Gemini',
    type: 24,
    key: 'test',
    models: '',
  })
  expect(
    transformFormDataToCreatePayload(geminiForm, customDefaults).channel.models
  ).toBe('gemini-2.5-pro,gemini-2.5-flash')
  expect(
    transformFormDataToUpdatePayload(geminiForm, 99, customDefaults).models
  ).toBe('gemini-2.5-pro,gemini-2.5-flash')
})
