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
import { act, renderHook, waitFor } from '@testing-library/react'
import { toast } from 'sonner'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'

import * as walletApi from '../../api'
import * as razorpayCheckout from '../../lib/razorpay-checkout'
import type {
  RazorpayCheckoutConstructor,
  RazorpayCheckoutInstance,
  RazorpayCheckoutOptions,
} from '../../lib/razorpay-checkout'
import { useRazorpayPayment } from '../use-razorpay-payment'

describe('useRazorpayPayment', () => {
  let checkoutOptions: RazorpayCheckoutOptions | undefined
  let paymentFailedHandler: (() => void) | undefined

  beforeEach(() => {
    checkoutOptions = undefined
    paymentFailedHandler = undefined
    vi.spyOn(razorpayCheckout, 'loadRazorpayCheckout').mockResolvedValue()
  })

  afterEach(() => {
    delete window.Razorpay
    vi.restoreAllMocks()
  })

  function installCheckout(): void {
    const checkout: RazorpayCheckoutConstructor = class implements RazorpayCheckoutInstance {
      constructor(options: RazorpayCheckoutOptions) {
        checkoutOptions = options
      }

      on(_event: 'payment.failed', handler: () => void): void {
        paymentFailedHandler = handler
      }

      open(): void {}
    }
    window.Razorpay = checkout
  }

  test('verifies Checkout success on the backend before refreshing wallet data', async () => {
    installCheckout()
    vi.spyOn(walletApi, 'requestRazorpayOrder').mockResolvedValue({
      message: 'success',
      data: {
        key_id: 'rzp_test_fixture',
        order_id: 'order_test123',
        amount: 1025,
        currency: 'INR',
      },
    })
    const verifyPayment = vi
      .spyOn(walletApi, 'verifyRazorpayPayment')
      .mockResolvedValue({
        message: 'success',
        data: {
          verified: true,
          settled: true,
          already_settled: false,
          order_id: 'order_test123',
        },
      })
    const onSettled = vi.fn(async () => undefined)
      const successToast = vi.spyOn(toast, 'success')
    const { result } = renderHook(() => useRazorpayPayment(onSettled))
    let payment!: Promise<boolean>
    act(() => {
      payment = result.current.processRazorpayPayment(10.25)
    })

    await waitFor(() => expect(checkoutOptions).toBeDefined())
    await act(async () => {
      checkoutOptions?.handler({
        razorpay_order_id: 'order_test123',
        razorpay_payment_id: 'pay_test123',
        razorpay_signature: 'signature',
      })
      await expect(payment).resolves.toBe(true)
    })

    expect(walletApi.requestRazorpayOrder).toHaveBeenCalledWith({
      amount: 10.25,
    })
    expect(verifyPayment).toHaveBeenCalledWith({
      razorpay_order_id: 'order_test123',
      razorpay_payment_id: 'pay_test123',
      razorpay_signature: 'signature',
    })
    expect(onSettled).toHaveBeenCalledOnce()
    expect(successToast).toHaveBeenCalledOnce()
  })

  test('does not verify a payment when Razorpay reports checkout failure', async () => {
    installCheckout()
    vi.spyOn(walletApi, 'requestRazorpayOrder').mockResolvedValue({
      message: 'success',
      data: {
        key_id: 'rzp_test_fixture',
        order_id: 'order_test123',
        amount: 1000,
        currency: 'INR',
      },
    })
    const verifyPayment = vi.spyOn(walletApi, 'verifyRazorpayPayment')
    const { result } = renderHook(() =>
      useRazorpayPayment(vi.fn(async () => undefined))
    )
    let payment!: Promise<boolean>
    act(() => {
      payment = result.current.processRazorpayPayment(10)
    })

    await waitFor(() => expect(paymentFailedHandler).toBeDefined())
    act(() => paymentFailedHandler?.())

    await expect(payment).resolves.toBe(false)
    expect(verifyPayment).not.toHaveBeenCalled()
  })

  test('does not refresh wallet data when backend verification fails', async () => {
    installCheckout()
    vi.spyOn(walletApi, 'requestRazorpayOrder').mockResolvedValue({
      message: 'success',
      data: {
        key_id: 'rzp_test_fixture',
        order_id: 'order_test123',
        amount: 1000,
        currency: 'INR',
      },
    })
    vi.spyOn(walletApi, 'verifyRazorpayPayment').mockResolvedValue({
      success: false,
      message: 'verification failed',
    })
    const onSettled = vi.fn(async () => undefined)
    const successToast = vi.spyOn(toast, 'success')
    const { result } = renderHook(() => useRazorpayPayment(onSettled))
    let payment!: Promise<boolean>
    act(() => {
      payment = result.current.processRazorpayPayment(10)
    })

    await waitFor(() => expect(checkoutOptions).toBeDefined())
    await act(async () => {
      checkoutOptions?.handler({
        razorpay_order_id: 'order_test123',
        razorpay_payment_id: 'pay_test123',
        razorpay_signature: 'signature',
      })
      await expect(payment).resolves.toBe(false)
    })

    expect(onSettled).not.toHaveBeenCalled()
    expect(successToast).not.toHaveBeenCalled()
  })

  test('does not refresh wallet data when backend says payment is unsettled', async () => {
    installCheckout()
    vi.spyOn(walletApi, 'requestRazorpayOrder').mockResolvedValue({
      message: 'success',
      data: {
        key_id: 'rzp_test_fixture',
        order_id: 'order_test123',
        amount: 1000,
        currency: 'INR',
      },
    })
    vi.spyOn(walletApi, 'verifyRazorpayPayment').mockResolvedValue({
      message: 'success',
      data: {
        verified: true,
        settled: false,
        already_settled: false,
        order_id: 'order_test123',
      },
    })
    const onSettled = vi.fn(async () => undefined)
    const successToast = vi.spyOn(toast, 'success')
    const { result } = renderHook(() => useRazorpayPayment(onSettled))
    let payment!: Promise<boolean>
    act(() => {
      payment = result.current.processRazorpayPayment(10)
    })

    await waitFor(() => expect(checkoutOptions).toBeDefined())
    await act(async () => {
      checkoutOptions?.handler({
        razorpay_order_id: 'order_test123',
        razorpay_payment_id: 'pay_test123',
        razorpay_signature: 'signature',
      })
      await expect(payment).resolves.toBe(false)
    })

    expect(onSettled).not.toHaveBeenCalled()
    expect(successToast).not.toHaveBeenCalled()
  })

  test('reports verified payment when wallet refresh fails without retrying payment', async () => {
    installCheckout()
    vi.spyOn(walletApi, 'requestRazorpayOrder').mockResolvedValue({
      message: 'success',
      data: {
        key_id: 'rzp_test_fixture',
        order_id: 'order_test123',
        amount: 1000,
        currency: 'INR',
      },
    })
    vi.spyOn(walletApi, 'verifyRazorpayPayment').mockResolvedValue({
      message: 'success',
      data: {
        verified: true,
        settled: true,
        already_settled: false,
        order_id: 'order_test123',
      },
    })
    const onSettled = vi.fn(async () => {
      throw new Error('wallet refresh failed')
    })
    const successToast = vi.spyOn(toast, 'success')
    const warningToast = vi.spyOn(toast, 'warning')
    const { result } = renderHook(() => useRazorpayPayment(onSettled))
    let payment!: Promise<boolean>
    act(() => {
      payment = result.current.processRazorpayPayment(10)
    })

    await waitFor(() => expect(checkoutOptions).toBeDefined())
    await act(async () => {
      checkoutOptions?.handler({
        razorpay_order_id: 'order_test123',
        razorpay_payment_id: 'pay_test123',
        razorpay_signature: 'signature',
      })
      await expect(payment).resolves.toBe(true)
    })

    expect(onSettled).toHaveBeenCalledOnce()
    expect(walletApi.verifyRazorpayPayment).toHaveBeenCalledOnce()
    expect(walletApi.requestRazorpayOrder).toHaveBeenCalledOnce()
    expect(successToast).not.toHaveBeenCalled()
    expect(warningToast).toHaveBeenCalledWith(
      expect.stringContaining('Reload the page and check your balance')
    )
  })

  test('rejects a live key returned by the order endpoint', async () => {
    const loadCheckout = vi.spyOn(razorpayCheckout, 'loadRazorpayCheckout')
    vi.spyOn(walletApi, 'requestRazorpayOrder').mockResolvedValue({
      message: 'success',
      data: {
        key_id: 'rzp_live_fixture',
        order_id: 'order_test123',
        amount: 1000,
        currency: 'INR',
      },
    })
    const { result } = renderHook(() =>
      useRazorpayPayment(vi.fn(async () => undefined))
    )
    let payment!: Promise<boolean>
    act(() => {
      payment = result.current.processRazorpayPayment(10)
    })

    await expect(payment).resolves.toBe(false)
    expect(loadCheckout).not.toHaveBeenCalled()
  })
})
