package model

import (
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	razorpayPaymentCurrency = "INR"
	razorpayCapturedStatus  = "captured"
)

var ErrRazorpayPaymentMismatch = errors.New("Razorpay payment mismatch")

type RazorpayPaymentProof struct {
	PaymentID   string
	OrderID     string
	AmountPaise int64
	Currency    string
	Status      string
	Captured    bool
}

func RazorpayMoneyToPaise(money float64) (int64, error) {
	if money <= 0 || math.IsNaN(money) || math.IsInf(money, 0) {
		return 0, errors.New("invalid stored Razorpay amount")
	}
	paise := decimal.NewFromFloat(money).Mul(decimal.NewFromInt(100))
	if !paise.Equal(paise.Truncate(0)) {
		return 0, errors.New("stored Razorpay amount is not in paise")
	}
	paiseInteger := paise.BigInt()
	if !paiseInteger.IsInt64() || paiseInteger.Sign() <= 0 {
		return 0, errors.New("stored Razorpay amount is out of range")
	}
	return paiseInteger.Int64(), nil
}

func SettleRazorpayTopUp(tradeNo string, payment RazorpayPaymentProof, callerIP string) (alreadyDone bool, err error) {
	if tradeNo == "" || payment.PaymentID == "" || payment.OrderID != tradeNo ||
		payment.AmountPaise <= 0 || payment.Currency != razorpayPaymentCurrency ||
		payment.Status != razorpayCapturedStatus || !payment.Captured {
		return false, ErrRazorpayPaymentMismatch
	}

	var topUp *TopUp
	var quotaToAdd int
	err = DB.Transaction(func(tx *gorm.DB) error {
		topUp = &TopUp{}
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).First(topUp).Error; err != nil {
			return ErrTopUpNotFound
		}
		if topUp.PaymentProvider != PaymentProviderRazorpay {
			return ErrPaymentMethodMismatch
		}

		expectedAmountPaise, err := RazorpayMoneyToPaise(topUp.Money)
		if err != nil || expectedAmountPaise != payment.AmountPaise {
			return ErrRazorpayPaymentMismatch
		}
		if topUp.Status == common.TopUpStatusSuccess {
			alreadyDone = true
			return nil
		}
		if topUp.Status != common.TopUpStatusPending {
			return ErrTopUpStatusInvalid
		}

		quotaToAdd, err = common.WalletQuotaFromDecimalStrict(decimal.NewFromInt(topUp.Amount))
		if err != nil || quotaToAdd <= 0 {
			return ErrInvalidTopUpQuota
		}

		topUp.CompleteTime = common.GetTimestamp()
		topUp.Status = common.TopUpStatusSuccess
		if err := tx.Save(topUp).Error; err != nil {
			return err
		}
		return creditTopUpQuota(tx, topUp.UserId, quotaToAdd, nil)
	})
	if err != nil {
		if !errors.Is(err, ErrTopUpNotFound) &&
			!errors.Is(err, ErrPaymentMethodMismatch) &&
			!errors.Is(err, ErrRazorpayPaymentMismatch) &&
			!errors.Is(err, ErrTopUpStatusInvalid) {
			common.SysError(common.LogText("Razorpay top-up settlement failed trade_no=%s error=%q", tradeNo, err.Error()))
		}
		return false, err
	}
	if alreadyDone {
		return true, nil
	}

	syncCreditUserQuotaCache(topUp.UserId, quotaToAdd, common.LogText("Razorpay top-up"))
	RecordTopupLog(
		topUp.UserId,
		common.NewMessage("Razorpay top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{
			"quota":  logger.FormatQuota(quotaToAdd),
			"amount": fmt.Sprintf("INR %.2f", topUp.Money),
		}),
		callerIP,
		topUp.PaymentMethod,
		PaymentProviderRazorpay,
	)
	return false, nil
}
