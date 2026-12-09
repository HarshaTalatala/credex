package controller

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const (
	razorpayAPIBaseURL           = "https://api.razorpay.com/v1"
	razorpayMaxResponseSize      = 1 << 20
	razorpayHTTPTimeout          = 15 * time.Second
	razorpayOrderPath            = "/orders"
	razorpayPaymentPath          = "/payments/"
	razorpayCheckoutCurrency     = "INR"
	razorpayCheckoutOrderState   = "created"
	razorpayCapturedState        = "captured"
	razorpayPaymentCapturedEvent = "payment.captured"
	razorpayOrderPaidEvent       = "order.paid"
)

type razorpayAPIClient struct {
	keyID      string
	keySecret  string
	baseURL    string
	httpClient *http.Client
}

type razorpayCreateOrderRequest struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type razorpayOrderResponse struct {
	ID       string `json:"id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Status   string `json:"status"`
}

type razorpayPaymentResponse struct {
	ID       string `json:"id"`
	OrderID  string `json:"order_id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Status   string `json:"status"`
	Captured bool   `json:"captured"`
}

type razorpayOrderInput struct {
	Amount json.Number `json:"amount"`
}

type razorpayPaymentVerificationInput struct {
	OrderID   string `json:"razorpay_order_id"`
	PaymentID string `json:"razorpay_payment_id"`
	Signature string `json:"razorpay_signature"`
}

type razorpayWebhookEvent struct {
	Event   string `json:"event"`
	Payload struct {
		Payment struct {
			Entity razorpayPaymentResponse `json:"entity"`
		} `json:"payment"`
	} `json:"payload"`
}

func newRazorpayAPIClient() *razorpayAPIClient {
	return &razorpayAPIClient{
		keyID:     strings.TrimSpace(setting.RazorpayKeyID),
		keySecret: setting.RazorpayKeySecret,
		baseURL:   razorpayAPIBaseURL,
		httpClient: &http.Client{
			Timeout: razorpayHTTPTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (client *razorpayAPIClient) doJSON(ctx context.Context, method string, path string, requestBody any, responseBody any) error {
	var body io.Reader
	if requestBody != nil {
		encoded, err := common.Marshal(requestBody)
		if err != nil {
			return fmt.Errorf("marshal Razorpay request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(ctx, method, client.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("create Razorpay request: %w", err)
	}
	request.SetBasicAuth(client.keyID, client.keySecret)
	request.Header.Set("Accept", "application/json")
	if requestBody != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("send Razorpay request: %w", err)
	}
	defer response.Body.Close()

	encoded, err := io.ReadAll(io.LimitReader(response.Body, razorpayMaxResponseSize+1))
	if err != nil {
		return fmt.Errorf("read Razorpay response: %w", err)
	}
	if len(encoded) > razorpayMaxResponseSize {
		return errors.New("Razorpay response exceeded the size limit")
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("Razorpay API returned HTTP %d", response.StatusCode)
	}
	if err := common.Unmarshal(encoded, responseBody); err != nil {
		return errors.New("Razorpay API returned an invalid response")
	}
	return nil
}

func (client *razorpayAPIClient) createOrder(ctx context.Context, amountPaise int64) (razorpayOrderResponse, error) {
	var order razorpayOrderResponse
	err := client.doJSON(ctx, http.MethodPost, razorpayOrderPath, razorpayCreateOrderRequest{
		Amount:   amountPaise,
		Currency: razorpayCheckoutCurrency,
	}, &order)
	if err != nil {
		return order, err
	}
	if !isRazorpayResourceID(order.ID, "order_") ||
		order.Amount != amountPaise ||
		order.Currency != razorpayCheckoutCurrency ||
		order.Status != razorpayCheckoutOrderState {
		return order, errors.New("Razorpay returned an inconsistent order")
	}
	return order, nil
}

func (client *razorpayAPIClient) fetchPayment(ctx context.Context, paymentID string) (razorpayPaymentResponse, error) {
	var payment razorpayPaymentResponse
	if !isRazorpayResourceID(paymentID, "pay_") {
		return payment, errors.New("invalid Razorpay payment ID")
	}
	if err := client.doJSON(ctx, http.MethodGet, razorpayPaymentPath+url.PathEscape(paymentID), nil, &payment); err != nil {
		return payment, err
	}
	if payment.ID != paymentID {
		return payment, errors.New("Razorpay returned a different payment")
	}
	return payment, nil
}

func isRazorpayResourceID(value string, prefix string) bool {
	suffix, ok := strings.CutPrefix(value, prefix)
	if !ok || suffix == "" {
		return false
	}
	for _, char := range suffix {
		if (char < 'a' || char > 'z') &&
			(char < 'A' || char > 'Z') &&
			(char < '0' || char > '9') {
			return false
		}
	}
	return true
}

func parseRazorpayAmount(amount json.Number) (decimal.Decimal, int64, error) {
	value := amount.String()
	if strings.ContainsAny(value, "eE") {
		return decimal.Zero, 0, common.NewMessage("Invalid INR top-up amount")
	}
	_, fractional, hasDecimalPoint := strings.Cut(value, ".")
	if hasDecimalPoint && len(fractional) > 2 {
		return decimal.Zero, 0, common.NewMessage("INR top-up amount must have no more than two decimal places")
	}

	inr, err := decimal.NewFromString(value)
	if err != nil || inr.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero, 0, common.NewMessage("Invalid INR top-up amount")
	}

	paise := inr.Mul(decimal.NewFromInt(100))
	if !paise.Equal(paise.Truncate(0)) {
		return decimal.Zero, 0, common.NewMessage("INR top-up amount must have no more than two decimal places")
	}
	paiseInteger := paise.BigInt()
	if !paiseInteger.IsInt64() || paiseInteger.Sign() <= 0 {
		return decimal.Zero, 0, common.NewMessage("Invalid INR top-up amount")
	}
	return inr, paiseInteger.Int64(), nil
}

func razorpayQuotaSnapshot(inr decimal.Decimal) (int, error) {
	rate := setting.RazorpayINRPerUSD
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) ||
		common.QuotaPerUnit <= 0 || math.IsNaN(common.QuotaPerUnit) || math.IsInf(common.QuotaPerUnit, 0) {
		return 0, common.NewMessage("Top-up quota configuration is invalid")
	}
	quota := inr.
		Div(decimal.NewFromFloat(rate)).
		Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	return validateCreditedQuota(quota)
}

func verifyRazorpayCheckoutSignature(orderID string, paymentID string, signature string, keySecret string) bool {
	if keySecret == "" || signature == "" {
		return false
	}
	receivedSignature, err := hex.DecodeString(signature)
	if err != nil || len(receivedSignature) != sha256.Size {
		return false
	}

	mac := hmac.New(sha256.New, []byte(keySecret))
	_, _ = io.WriteString(mac, orderID+"|"+paymentID)
	return hmac.Equal(mac.Sum(nil), receivedSignature)
}

func verifyRazorpayWebhookSignature(payload []byte, signature string, webhookSecret string) bool {
	if len(payload) == 0 || strings.TrimSpace(webhookSecret) == "" || signature == "" {
		return false
	}
	receivedSignature, err := hex.DecodeString(signature)
	if err != nil || len(receivedSignature) != sha256.Size {
		return false
	}

	mac := hmac.New(sha256.New, []byte(webhookSecret))
	_, _ = mac.Write(payload)
	return hmac.Equal(mac.Sum(nil), receivedSignature)
}

func RequestRazorpayOrder(c *gin.Context) {
	requestRazorpayOrder(c, newRazorpayAPIClient())
}

func requestRazorpayOrder(c *gin.Context, client *razorpayAPIClient) {
	if !isRazorpayTopUpEnabled() {
		paymentError(c, common.NewMessage("Razorpay top-up is not configured"))
		return
	}

	var request razorpayOrderInput
	if err := c.ShouldBindJSON(&request); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	inr, amountPaise, err := parseRazorpayAmount(request.Amount)
	if err != nil {
		paymentError(c, err)
		return
	}
	minimum := decimal.NewFromFloat(setting.RazorpayMinTopUpINR)
	if inr.LessThan(minimum) {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{
			"min": setting.RazorpayMinTopUpINR,
		}))
		return
	}
	money := inr.InexactFloat64()
	storedAmountPaise, err := model.RazorpayMoneyToPaise(money)
	if err != nil || storedAmountPaise != amountPaise {
		paymentError(c, common.NewMessage("INR top-up amount exceeds the supported precision"))
		return
	}

	quotaSnapshot, err := razorpayQuotaSnapshot(inr)
	if err != nil {
		paymentError(c, err)
		return
	}
	userID := c.GetInt("id")
	if err := model.ValidateTopUpQuotaCapacity(userID, quotaSnapshot); err != nil {
		paymentError(c, err)
		return
	}

	order, err := client.createOrder(c.Request.Context(), amountPaise)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Razorpay order creation failed user_id=%d amount_paise=%d error=%q", userID, amountPaise, err.Error()))
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}

	topUp := &model.TopUp{
		UserId:          userID,
		Amount:          int64(quotaSnapshot),
		Money:           money,
		TradeNo:         order.ID,
		PaymentMethod:   model.PaymentMethodRazorpay,
		PaymentProvider: model.PaymentProviderRazorpay,
		CreateTime:      common.GetTimestamp(),
		Status:          common.TopUpStatusPending,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Razorpay order persistence failed user_id=%d trade_no=%s error=%q", userID, order.ID, err.Error()))
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Razorpay top-up order created user_id=%d trade_no=%s amount_paise=%d quota_snapshot=%d", userID, order.ID, amountPaise, quotaSnapshot))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"key_id":   client.keyID,
			"order_id": order.ID,
			"amount":   amountPaise,
			"currency": razorpayCheckoutCurrency,
		},
	})
}

func VerifyRazorpayPayment(c *gin.Context) {
	verifyRazorpayPayment(c, newRazorpayAPIClient())
}

func verifyRazorpayPayment(c *gin.Context, client *razorpayAPIClient) {
	if !isRazorpayCheckoutVerificationEnabled() {
		paymentError(c, common.NewMessage("Razorpay payment verification is not configured"))
		return
	}

	var request razorpayPaymentVerificationInput
	if err := c.ShouldBindJSON(&request); err != nil ||
		!isRazorpayResourceID(request.OrderID, "order_") ||
		!isRazorpayResourceID(request.PaymentID, "pay_") {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}

	topUp := model.GetTopUpByTradeNo(request.OrderID)
	if topUp == nil ||
		topUp.UserId != c.GetInt("id") ||
		topUp.PaymentProvider != model.PaymentProviderRazorpay {
		paymentError(c, common.NewMessage("Payment order not found"))
		return
	}
	if topUp.Status != common.TopUpStatusPending && topUp.Status != common.TopUpStatusSuccess {
		paymentError(c, common.NewMessage("Payment order is not pending"))
		return
	}
	if !verifyRazorpayCheckoutSignature(request.OrderID, request.PaymentID, request.Signature, client.keySecret) {
		logger.LogWarn(c.Request.Context(), common.LogText("Razorpay Checkout signature verification failed user_id=%d trade_no=%s", c.GetInt("id"), request.OrderID))
		paymentError(c, common.NewMessage("Razorpay payment could not be verified"))
		return
	}

	alreadySettled, err := verifyAndSettleRazorpayPayment(
		c.Request.Context(),
		client,
		request.OrderID,
		request.PaymentID,
		nil,
		c.ClientIP(),
	)
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("Razorpay payment settlement failed user_id=%d trade_no=%s error=%q", c.GetInt("id"), request.OrderID, err.Error()))
		paymentError(c, common.NewMessage("Razorpay payment could not be verified"))
		return
	}

	logger.LogInfo(c.Request.Context(), common.LogText("Razorpay Checkout payment settled user_id=%d trade_no=%s already_settled=%t", c.GetInt("id"), request.OrderID, alreadySettled))
	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": gin.H{
			"verified":        true,
			"settled":         true,
			"already_settled": alreadySettled,
			"order_id":        request.OrderID,
		},
	})
}

func RazorpayWebhook(c *gin.Context) {
	razorpayWebhook(c, newRazorpayAPIClient())
}

func razorpayWebhook(c *gin.Context, client *razorpayAPIClient) {
	ctx := c.Request.Context()
	if !isRazorpayWebhookEnabled() {
		logger.LogWarn(ctx, common.LogText("Razorpay webhook rejected reason=webhook_disabled client_ip=%s", c.ClientIP()))
		c.AbortWithStatus(http.StatusForbidden)
		return
	}

	payload, err := io.ReadAll(c.Request.Body)
	if err != nil {
		logger.LogError(ctx, common.LogText("Razorpay webhook request body read failed client_ip=%s error=%q", c.ClientIP(), err.Error()))
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	signature := c.GetHeader("X-Razorpay-Signature")
	if !verifyRazorpayWebhookSignature(payload, signature, setting.RazorpayWebhookSecret) {
		logger.LogWarn(ctx, common.LogText("Razorpay webhook signature verification failed client_ip=%s", c.ClientIP()))
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}

	var event razorpayWebhookEvent
	if err := common.Unmarshal(payload, &event); err != nil {
		logger.LogWarn(ctx, common.LogText("Razorpay webhook payload rejected reason=invalid_json client_ip=%s", c.ClientIP()))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	if event.Event != razorpayPaymentCapturedEvent && event.Event != razorpayOrderPaidEvent {
		logger.LogInfo(ctx, common.LogText("Razorpay webhook ignored event_type=%s client_ip=%s", event.Event, c.ClientIP()))
		c.Status(http.StatusOK)
		return
	}

	payment := event.Payload.Payment.Entity
	if !isRazorpayResourceID(payment.ID, "pay_") ||
		!isRazorpayResourceID(payment.OrderID, "order_") ||
		payment.Status != razorpayCapturedState ||
		!payment.Captured {
		logger.LogWarn(ctx, common.LogText("Razorpay captured webhook rejected reason=invalid_payment_entity event_type=%s client_ip=%s", event.Event, c.ClientIP()))
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}

	alreadySettled, err := verifyAndSettleRazorpayPayment(ctx, client, payment.OrderID, payment.ID, &payment, c.ClientIP())
	if err != nil {
		logger.LogError(ctx, common.LogText("Razorpay webhook settlement failed event_type=%s trade_no=%s error=%q", event.Event, payment.OrderID, err.Error()))
		if errors.Is(err, model.ErrRazorpayPaymentMismatch) ||
			errors.Is(err, model.ErrPaymentMethodMismatch) ||
			errors.Is(err, model.ErrTopUpStatusInvalid) {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}

	logger.LogInfo(ctx, common.LogText("Razorpay webhook settled event_type=%s trade_no=%s already_settled=%t", event.Event, payment.OrderID, alreadySettled))
	c.Status(http.StatusOK)
}

func verifyAndSettleRazorpayPayment(
	ctx context.Context,
	client *razorpayAPIClient,
	orderID string,
	paymentID string,
	webhookPayment *razorpayPaymentResponse,
	callerIP string,
) (bool, error) {
	payment, err := client.fetchPayment(ctx, paymentID)
	if err != nil {
		return false, err
	}
	if payment.OrderID != orderID ||
		payment.Currency != razorpayCheckoutCurrency ||
		payment.Status != razorpayCapturedState ||
		!payment.Captured {
		return false, model.ErrRazorpayPaymentMismatch
	}
	if webhookPayment != nil &&
		(webhookPayment.ID != payment.ID ||
			webhookPayment.OrderID != payment.OrderID ||
			webhookPayment.Amount != payment.Amount ||
			webhookPayment.Currency != payment.Currency ||
			webhookPayment.Status != payment.Status ||
			webhookPayment.Captured != payment.Captured) {
		return false, model.ErrRazorpayPaymentMismatch
	}

	return model.SettleRazorpayTopUp(orderID, model.RazorpayPaymentProof{
		PaymentID:   payment.ID,
		OrderID:     payment.OrderID,
		AmountPaise: payment.Amount,
		Currency:    payment.Currency,
		Status:      payment.Status,
		Captured:    payment.Captured,
	}, callerIP)
}
