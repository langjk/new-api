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

export type VendorFilterOption = {
  value: string
  label: string
}

export function buildVendorFilterOptions(params: {
  creatorUsernames?: string[]
  creatorParents?: Record<string, string>
  selectedPrimary?: string
  selectedSecondary?: string
  mask?: boolean
}): {
  primaryOptions: VendorFilterOption[]
  secondaryOptions: VendorFilterOption[]
} {
  const creatorUsernames = params.creatorUsernames ?? []
  const creatorParents = params.creatorParents ?? {}
  const selectedPrimary = params.selectedPrimary?.trim() ?? ''
  const selectedSecondary = params.selectedSecondary?.trim() ?? ''
  const mask = params.mask ?? false

  const primarySet = new Set<string>()
  for (const username of creatorUsernames) {
    const primary = creatorParents[username] || username
    if (primary) primarySet.add(primary)
  }
  if (selectedPrimary) primarySet.add(selectedPrimary)

  const primaryOptions = [...primarySet]
    .sort((a, b) => a.localeCompare(b))
    .map((vendor) => ({
      value: vendor,
      label: mask ? '••••' : vendor,
    }))

  const secondarySet = new Set<string>()
  for (const username of creatorUsernames) {
    const parent = creatorParents[username]
    if (!parent) continue
    if (selectedPrimary && parent !== selectedPrimary) continue
    secondarySet.add(username)
  }
  if (selectedSecondary) secondarySet.add(selectedSecondary)

  const secondaryOptions = [...secondarySet]
    .sort((a, b) => {
      const parentA = creatorParents[a] || ''
      const parentB = creatorParents[b] || ''
      if (parentA !== parentB) return parentA.localeCompare(parentB)
      return a.localeCompare(b)
    })
    .map((vendor) => {
      const parent = creatorParents[vendor]
      const displayLabel = parent ? `${parent} / ${vendor}` : vendor
      return {
        value: vendor,
        label: mask ? '••••' : displayLabel,
      }
    })

  return { primaryOptions, secondaryOptions }
}

export function shouldClearSecondaryVendor(
  nextPrimary: string,
  currentSecondary: string,
  creatorParents?: Record<string, string>
): boolean {
  if (!nextPrimary || !currentSecondary) return false
  const parent = creatorParents?.[currentSecondary]
  return Boolean(parent && parent !== nextPrimary)
}
