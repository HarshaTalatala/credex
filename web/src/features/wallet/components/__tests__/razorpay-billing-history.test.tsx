/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the License,
or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { render, screen, waitFor } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import { api } from '@/lib/api'
import { formatQuota } from '@/lib/format'

describe('Razorpay billing history', () => {
  test('shows credited quota and INR payment, and refreshes on settlement', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          total: 1,
          items: [
            {
              id: 1,
              user_id: 42,
              amount: 500000,
              money: 100.5,
              trade_no: 'order_test123',
              payment_method: 'razorpay',
              payment_provider: 'razorpay',
              create_time: 1,
              status: 'success',
            },
          ],
        },
      },
    })
    const { rerender } = render(
      <BillingHistoryDialog open onOpenChange={vi.fn()} refreshVersion={0} />
    )

    await screen.findByText('order_test123')
    expect(screen.getByText('Razorpay')).toBeVisible()
    expect(screen.getByText(formatQuota(500000))).toBeVisible()
    expect(screen.getByText('₹100.50')).toBeVisible()

    rerender(
      <BillingHistoryDialog open onOpenChange={vi.fn()} refreshVersion={1} />
    )
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2))
  })
})
