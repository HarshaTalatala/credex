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

import { formatAmountInCurrency } from '../currency'

describe('formatAmountInCurrency', () => {
  test('formats explicit INR with paise and Indian grouping', () => {
    expect(
      formatAmountInCurrency(123456.7, 'INR', {
        locale: 'en-IN',
        digitsLarge: 2,
        digitsSmall: 2,
        minimumFractionDigits: 2,
      })
    ).toBe('₹1,23,456.70')
  })

  test('does not format missing or non-finite amounts', () => {
    expect(formatAmountInCurrency(null, 'INR')).toBe('-')
    expect(formatAmountInCurrency(Number.POSITIVE_INFINITY, 'INR')).toBe('-')
  })
})
