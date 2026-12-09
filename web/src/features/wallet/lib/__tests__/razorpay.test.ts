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
import { describe, expect, test } from 'vitest'

import { validateRazorpayINRAmount } from '../razorpay'

describe('validateRazorpayINRAmount', () => {
  test('accepts whole rupees and exact paise values at the minimum', () => {
    expect(validateRazorpayINRAmount('10', 10)).toEqual({
      valid: true,
      amount: 10,
    })
    expect(validateRazorpayINRAmount('10.25', 10.25)).toEqual({
      valid: true,
      amount: 10.25,
    })
    expect(validateRazorpayINRAmount('10.29', 10)).toEqual({
      valid: true,
      amount: 10.29,
    })
  })

  test('rejects malformed, over-precision, unsafe, and non-positive amounts', () => {
    for (const value of ['', '1e2', '1.001', '-1', '0', '90071992547409.92']) {
      expect(validateRazorpayINRAmount(value, 1)).toEqual({
        valid: false,
        reason: 'invalid',
      })
    }
  })

  test('rejects amounts below the configured INR minimum', () => {
    expect(validateRazorpayINRAmount('9.99', 10)).toEqual({
      valid: false,
      reason: 'minimum',
    })
  })
})
