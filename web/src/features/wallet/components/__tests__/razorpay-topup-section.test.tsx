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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, test, vi } from 'vitest'

import { RazorpayTopupSection } from '../razorpay-topup-section'

describe('RazorpayTopupSection', () => {
  test('keeps invalid INR input disabled and submits valid paise precision', async () => {
    const user = userEvent.setup()
    const onPay = vi.fn(async (_amount: number) => true)
    render(
      <RazorpayTopupSection minimumINR={10} processing={false} onPay={onPay} />
    )
    const amountInput = screen.getByRole('textbox', { name: 'Amount in INR' })
    const payButton = screen.getByRole('button', { name: 'Pay with Razorpay' })

    await user.type(amountInput, '10.001')
    expect(amountInput).toHaveAttribute('aria-invalid', 'true')
    expect(payButton).toBeDisabled()

    await user.clear(amountInput)
    await user.type(amountInput, '10.25')
    expect(amountInput).toHaveAttribute('aria-invalid', 'false')
    expect(payButton).toBeEnabled()
    await user.click(payButton)

    expect(onPay).toHaveBeenCalledWith(10.25)
  })

  test('disables the amount input and payment action while Checkout is open', () => {
    render(
      <RazorpayTopupSection
        minimumINR={10}
        processing
        onPay={vi.fn(async () => true)}
      />
    )

    expect(
      screen.getByRole('textbox', { name: 'Amount in INR' })
    ).toBeDisabled()
    expect(
      screen.getByRole('button', { name: 'Pay with Razorpay' })
    ).toBeDisabled()
  })
})
