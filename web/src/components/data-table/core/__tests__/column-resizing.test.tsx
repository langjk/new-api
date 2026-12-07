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
import type { ColumnDef } from '@tanstack/react-table'
import { fireEvent, render, screen, within } from '@testing-library/react'
import { expect, it } from 'vitest'

import { useDataTable } from '../../hooks/use-data-table'
import { DataTableView } from '../data-table-view'

type SampleRow = {
  id: number
  vendor: string
}

const sampleRows: SampleRow[] = [{ id: 1, vendor: 'fengyue_long_vendor_name' }]

const sampleColumns: ColumnDef<SampleRow>[] = [
  {
    accessorKey: 'id',
    header: 'ID',
    size: 80,
    minSize: 64,
  },
  {
    accessorKey: 'vendor',
    header: 'Vendor',
    size: 160,
    minSize: 100,
    cell: ({ row }) => <span>{row.original.vendor}</span>,
  },
  {
    id: 'actions',
    header: () => 'Actions',
    size: 150,
    enableResizing: false,
    cell: () => <button type='button'>Edit</button>,
  },
]

function ResizableTableFixture(props: { enableColumnResizing: boolean }) {
  const { table } = useDataTable({
    data: sampleRows,
    columns: sampleColumns,
    enableColumnResizing: props.enableColumnResizing,
  })

  return <DataTableView table={table} applyHeaderSize splitHeader />
}

it('uses fixed table layout with explicit pixel widths for all columns including actions when resizing is enabled', () => {
  const { container } = render(<ResizableTableFixture enableColumnResizing />)

  const table = screen.getByRole('table')
  expect(table).toHaveStyle({
    tableLayout: 'fixed',
    minWidth: 'max(100%, 390px)',
    width: '100%',
  })

  const cols = [...container.querySelectorAll('colgroup col')]
  expect(cols.map((col) => (col as HTMLElement).style.width)).toEqual([
    '80px',
    '160px',
    '150px',
  ])

  const vendorHeader = screen.getByRole('columnheader', { name: /Vendor/ })
  const actionsHeader = screen.getByRole('columnheader', { name: 'Actions' })
  expect(vendorHeader).toHaveStyle({ width: '160px' })
  expect(actionsHeader).toHaveStyle({ width: '150px' })
  expect(vendorHeader).toHaveClass('overflow-hidden')

  const vendorCell = container.querySelector<HTMLElement>(
    'td[data-column-id="vendor"]'
  )
  expect(vendorCell).not.toBeNull()
  expect(vendorCell).toHaveClass('overflow-hidden')
})

it('updates table, colgroup, and header widths when resizing a column via keyboard and respects minSize', () => {
  const { container } = render(<ResizableTableFixture enableColumnResizing />)

  const vendorHeader = screen.getByRole('columnheader', { name: /Vendor/ })
  const resizer = within(vendorHeader).getByRole('separator', {
    name: 'Resize column',
  })

  fireEvent.keyDown(resizer, { key: 'ArrowRight', shiftKey: true })

  expect(vendorHeader).toHaveStyle({ width: '210px' })
  expect(screen.getByRole('table')).toHaveStyle({
    minWidth: 'max(100%, 440px)',
  })
  const colsAfterGrow = [...container.querySelectorAll('colgroup col')]
  expect((colsAfterGrow[1] as HTMLElement).style.width).toBe('210px')

  fireEvent.keyDown(resizer, { key: 'ArrowLeft', shiftKey: true })
  fireEvent.keyDown(resizer, { key: 'ArrowLeft', shiftKey: true })
  fireEvent.keyDown(resizer, { key: 'ArrowLeft', shiftKey: true })

  expect(vendorHeader).toHaveStyle({ width: '100px' })
  expect(screen.getByRole('table')).toHaveStyle({
    minWidth: 'max(100%, 330px)',
  })
})

it('preserves auto table layout and content-sized actions column when resizing is disabled', () => {
  const { container } = render(
    <ResizableTableFixture enableColumnResizing={false} />
  )

  const table = screen.getByRole('table')
  expect(table).toHaveStyle({
    tableLayout: 'auto',
    minWidth: 'max(100%, 240px)',
    width: '100%',
  })

  const cols = [...container.querySelectorAll('colgroup col')]
  expect((cols[2] as HTMLElement).style.width).toBe('1%')
  expect(screen.queryByRole('separator')).not.toBeInTheDocument()
})
