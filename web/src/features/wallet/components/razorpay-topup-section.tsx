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
import { CreditCard, Loader2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { formatAmountInCurrency } from '@/lib/currency'

import { validateRazorpayINRAmount } from '../lib/razorpay'

interface RazorpayTopupSectionProps {
  minimumINR: number
  processing: boolean
  onPay: (amount: number) => Promise<boolean>
}

export function RazorpayTopupSection(props: RazorpayTopupSectionProps) {
  const { t } = useTranslation()
  const [amountInput, setAmountInput] = useState('')
  const validation = validateRazorpayINRAmount(amountInput, props.minimumINR)
  const minimumAmount = formatAmountInCurrency(props.minimumINR, 'INR', {
    locale: 'en-IN',
    digitsLarge: 2,
    digitsSmall: 2,
    minimumFractionDigits: 2,
    abbreviate: false,
  })

  let validationMessage = ''
  if (amountInput && !validation.valid) {
    if (validation.reason === 'minimum') {
      validationMessage = t('Amount must be at least {{amount}}.', {
        amount: minimumAmount,
      })
    } else {
      validationMessage = t('Enter an amount with up to two decimal places.')
    }
  }

  return (
    <div className='space-y-2.5 border-t pt-4 sm:space-y-3 sm:pt-6'>
      <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
        {t('Razorpay top-up')}
      </Label>
      <div className='grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2'>
        <div className='space-y-1.5'>
          <Label htmlFor='razorpay-inr-amount'>{t('Amount in INR')}</Label>
          <Input
            id='razorpay-inr-amount'
            type='text'
            inputMode='decimal'
            value={amountInput}
            onChange={(event) => setAmountInput(event.target.value)}
            placeholder={minimumAmount}
            aria-invalid={!!validationMessage}
            aria-describedby={
              validationMessage
                ? 'razorpay-minimum-hint razorpay-amount-error'
                : 'razorpay-minimum-hint'
            }
            disabled={props.processing}
          />
        </div>
        <Button
          onClick={() => {
            if (validation.valid) {
              void props.onPay(validation.amount)
            }
          }}
          disabled={!validation.valid || props.processing}
          className='gap-2'
        >
          {props.processing ? (
            <Loader2 className='h-4 w-4 animate-spin' />
          ) : (
            <CreditCard className='h-4 w-4' aria-hidden='true' />
          )}
          {t('Pay with Razorpay')}
        </Button>
      </div>
      <p id='razorpay-minimum-hint' className='text-muted-foreground text-xs'>
        {t('Minimum top-up: {{amount}}', { amount: minimumAmount })}
      </p>
      {validationMessage && (
        <p
          id='razorpay-amount-error'
          className='text-destructive text-xs'
          role='alert'
        >
          {validationMessage}
        </p>
      )}
    </div>
  )
}
