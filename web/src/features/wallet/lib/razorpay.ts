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
export type RazorpayAmountValidation =
  | { valid: true; amount: number }
  | { valid: false; reason: 'invalid' | 'minimum' }

export function validateRazorpayINRAmount(
  value: string,
  minimumINR: number
): RazorpayAmountValidation {
  const normalized = value.trim()
  if (!/^\d+(?:\.\d{0,2})?$/.test(normalized)) {
    return { valid: false, reason: 'invalid' }
  }

  if (!Number.isFinite(minimumINR) || minimumINR <= 0) {
    return { valid: false, reason: 'invalid' }
  }

  const [wholeRupees, paise = ''] = normalized.split('.')
  const amountPaise =
    Number(wholeRupees) * 100 + Number(paise.padEnd(2, '0') || 0)
  const minimumPaise = Math.round(minimumINR * 100)
  if (
    !Number.isSafeInteger(amountPaise) ||
    !Number.isSafeInteger(minimumPaise) ||
    minimumPaise <= 0 ||
    amountPaise <= 0
  ) {
    return { valid: false, reason: 'invalid' }
  }

  if (amountPaise < minimumPaise) {
    return { valid: false, reason: 'minimum' }
  }

  return { valid: true, amount: amountPaise / 100 }
}
