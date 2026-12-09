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
import i18next from 'i18next'
import { useCallback, useState } from 'react'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'

import {
  isApiSuccess,
  requestRazorpayOrder,
  verifyRazorpayPayment,
} from '../api'
import {
  loadRazorpayCheckout,
  type RazorpayCheckoutResult,
} from '../lib/razorpay-checkout'
import type { RazorpayOrder } from '../types'

function isValidRazorpayOrder(
  value: unknown,
  expectedAmountPaise: number
): value is RazorpayOrder {
  if (!value || typeof value !== 'object') return false
  const order = value as Partial<RazorpayOrder>
  return (
    typeof order.key_id === 'string' &&
    order.key_id.startsWith('rzp_test_') &&
    typeof order.order_id === 'string' &&
    /^order_[A-Za-z0-9]+$/.test(order.order_id) &&
    Number.isSafeInteger(order.amount) &&
    order.amount === expectedAmountPaise &&
    order.currency === 'INR'
  )
}

export function useRazorpayPayment(onSettled: () => Promise<void>) {
  const [processing, setProcessing] = useState(false)

  const processRazorpayPayment = useCallback(
    async (amount: number): Promise<boolean> => {
      setProcessing(true)
      try {
        const expectedAmountPaise = Math.round(amount * 100)
        if (
          !Number.isFinite(amount) ||
          amount <= 0 ||
          Number(amount.toFixed(2)) !== amount ||
          expectedAmountPaise <= 0 ||
          !Number.isSafeInteger(expectedAmountPaise)
        ) {
          toast.error(
            i18next.t('Enter an amount with up to two decimal places.')
          )
          return false
        }

        const orderResponse = await requestRazorpayOrder({ amount })
        if (
          !isApiSuccess(orderResponse) ||
          !isValidRazorpayOrder(orderResponse.data, expectedAmountPaise)
        ) {
          handleServerError(
            orderResponse,
            i18next.t('Unable to start Razorpay Checkout')
          )
          return false
        }

        await loadRazorpayCheckout()
        const Checkout = window.Razorpay
        if (!Checkout) {
          throw new Error('Razorpay Checkout did not initialize')
        }

        const order = orderResponse.data
        return await new Promise<boolean>((resolve) => {
          let completed = false
          let verificationStarted = false

          const finish = (success: boolean) => {
            if (completed) return
            completed = true
            setProcessing(false)
            resolve(success)
          }

          const verifyCheckoutResult = async (
            result: RazorpayCheckoutResult
          ) => {
            if (verificationStarted || completed) return
            verificationStarted = true

            if (
              result.razorpay_order_id !== order.order_id ||
              !result.razorpay_payment_id ||
              !result.razorpay_signature
            ) {
              toast.error(i18next.t('Payment could not be verified'))
              finish(false)
              return
            }

            try {
              const verificationResponse = await verifyRazorpayPayment({
                razorpay_order_id: result.razorpay_order_id,
                razorpay_payment_id: result.razorpay_payment_id,
                razorpay_signature: result.razorpay_signature,
              })
              const verification = verificationResponse.data
              if (
                !isApiSuccess(verificationResponse) ||
                !verification?.verified ||
                !verification.settled ||
                verification.order_id !== order.order_id
              ) {
                handleServerError(
                  verificationResponse,
                  i18next.t(
                    'Payment confirmation is pending. Refresh your wallet later.'
                  )
                )
                finish(false)
                return
              }
            } catch (error) {
              handleServerError(
                error,
                i18next.t(
                  'Payment confirmation is pending. Refresh your wallet later.'
                )
              )
              finish(false)
              return
            }

            try {
              await onSettled()
            } catch {
              toast.warning(
                i18next.t(
                  'Payment was verified, but the wallet refresh failed. Reload the page and check your balance before trying again.'
                )
              )
              finish(true)
              return
            }

            toast.success(i18next.t('Wallet top-up successful'))
            finish(true)
          }

          const checkout = new Checkout({
            key: order.key_id,
            amount: order.amount,
            currency: 'INR',
            name: 'New API',
            description: i18next.t('Wallet top-up'),
            order_id: order.order_id,
            handler: (result) => {
              void verifyCheckoutResult(result)
            },
            modal: {
              ondismiss: () => {
                if (!verificationStarted && !completed) {
                  toast.info(i18next.t('Payment was cancelled'))
                  finish(false)
                }
              },
            },
          })

          checkout.on('payment.failed', () => {
            if (verificationStarted || completed) return
            toast.error(i18next.t('Payment failed. Please try again.'))
            finish(false)
          })
          checkout.open()
        })
      } catch (error) {
        handleServerError(error, i18next.t('Unable to start Razorpay Checkout'))
        return false
      } finally {
        setProcessing(false)
      }
    },
    [onSettled]
  )

  return { processing, processRazorpayPayment }
}
