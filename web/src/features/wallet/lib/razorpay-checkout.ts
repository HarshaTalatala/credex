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
export interface RazorpayCheckoutResult {
  razorpay_order_id: string
  razorpay_payment_id: string
  razorpay_signature: string
}

export interface RazorpayCheckoutOptions {
  key: string
  amount: number
  currency: 'INR'
  name: string
  description: string
  order_id: string
  handler: (result: RazorpayCheckoutResult) => void
  modal: {
    ondismiss: () => void
  }
}

export interface RazorpayCheckoutInstance {
  on: (event: 'payment.failed', handler: () => void) => void
  open: () => void
}

export type RazorpayCheckoutConstructor = new (
  options: RazorpayCheckoutOptions
) => RazorpayCheckoutInstance

declare global {
  interface Window {
    Razorpay?: RazorpayCheckoutConstructor
  }
}

const RAZORPAY_CHECKOUT_SCRIPT = 'https://checkout.razorpay.com/v1/checkout.js'
const RAZORPAY_CHECKOUT_SCRIPT_ID = 'razorpay-checkout-script'

export async function loadRazorpayCheckout(): Promise<void> {
  if (typeof window === 'undefined') {
    throw new Error('Razorpay Checkout is only available in a browser')
  }
  if (window.Razorpay) return

  let existingScript = document.querySelector<HTMLScriptElement>(
    `#${RAZORPAY_CHECKOUT_SCRIPT_ID}`
  )
  if (
    existingScript?.dataset.loadState === 'failed' ||
    existingScript?.dataset.loadState === 'loaded'
  ) {
    existingScript.remove()
    existingScript = null
  }

  const script = existingScript ?? document.createElement('script')
  await new Promise<void>((resolve, reject) => {
    const cleanup = () => {
      script.removeEventListener('load', onLoad)
      script.removeEventListener('error', onError)
    }
    const onLoad = () => {
      cleanup()
      script.dataset.loadState = 'loaded'
      if (window.Razorpay) {
        resolve()
      } else {
        reject(new Error('Razorpay Checkout did not initialize'))
      }
    }
    const onError = () => {
      cleanup()
      script.remove()
      reject(new Error('Razorpay Checkout failed to load'))
    }

    script.addEventListener('load', onLoad, { once: true })
    script.addEventListener('error', onError, { once: true })

    if (!existingScript) {
      script.id = RAZORPAY_CHECKOUT_SCRIPT_ID
      script.src = RAZORPAY_CHECKOUT_SCRIPT
      script.async = true
      script.dataset.loadState = 'loading'
      document.head.appendChild(script)
    }
  })
}
