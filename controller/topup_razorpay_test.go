package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const (
	razorpayTestOrderID   = "order_test123"
	razorpayTestPaymentID = "pay_test123"
	razorpayTestSignature = "e4625af1c201ba68707ee2e6620e35316191473ab6c5486a741ed32cd0604994"
)

func setupRazorpayControllerTest(t *testing.T, userQuota int) *gorm.DB {
	t.Helper()
	confirmPaymentComplianceForTest(t)

	oldDB := model.DB
	oldLogDB := model.LOG_DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.TopUp{}, &model.Log{}))
	model.DB, model.LOG_DB = db, db

	oldKeyID := setting.RazorpayKeyID
	oldKeySecret := setting.RazorpayKeySecret
	oldWebhookSecret := setting.RazorpayWebhookSecret
	oldRate := setting.RazorpayINRPerUSD
	oldMinimum := setting.RazorpayMinTopUpINR
	oldQuotaPerUnit := common.QuotaPerUnit
	oldRedisEnabled := common.RedisEnabled
	setting.RazorpayKeyID = "rzp_test_fixture"
	setting.RazorpayKeySecret = "key-secret"
	setting.RazorpayWebhookSecret = "webhook-secret"
	setting.RazorpayINRPerUSD = 4
	setting.RazorpayMinTopUpINR = 1
	common.QuotaPerUnit = 1
	common.RedisEnabled = false

	t.Cleanup(func() {
		setting.RazorpayKeyID = oldKeyID
		setting.RazorpayKeySecret = oldKeySecret
		setting.RazorpayWebhookSecret = oldWebhookSecret
		setting.RazorpayINRPerUSD = oldRate
		setting.RazorpayMinTopUpINR = oldMinimum
		common.QuotaPerUnit = oldQuotaPerUnit
		common.RedisEnabled = oldRedisEnabled
		model.DB, model.LOG_DB = oldDB, oldLogDB
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			require.NoError(t, sqlDB.Close())
		}
	})
	require.NoError(t, db.Create(&model.User{
		Id:       42,
		Username: "razorpay_test_user",
		Status:   common.UserStatusEnabled,
		Quota:    userQuota,
	}).Error)
	return db
}

func newRazorpayTestAPIClient(server *httptest.Server) *razorpayAPIClient {
	client := newRazorpayAPIClient()
	client.baseURL = server.URL + "/v1"
	client.httpClient = server.Client()
	return client
}

func newRazorpayPaymentAPIServer(t *testing.T, payment razorpayPaymentResponse) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/payments/"+payment.ID {
			t.Errorf("unexpected Razorpay request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		keyID, keySecret, ok := r.BasicAuth()
		if !ok || keyID != "rzp_test_fixture" || keySecret != "key-secret" {
			t.Errorf("Razorpay Basic Auth credentials were not set correctly")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		responseBody, err := common.Marshal(payment)
		if err != nil {
			t.Errorf("failed to encode payment response: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(responseBody)
	}))
	return server, &calls
}

func signRazorpayWebhookPayload(payload []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func razorpayWebhookPayload(t *testing.T, eventType string, payment razorpayPaymentResponse) []byte {
	t.Helper()
	event := razorpayWebhookEvent{Event: eventType}
	event.Payload.Payment.Entity = payment
	payload, err := common.Marshal(event)
	require.NoError(t, err)
	return payload
}

func invokeRazorpayWebhook(body []byte, signature string, client *razorpayAPIClient) *httptest.ResponseRecorder {
	ctx, recorder := newRazorpayControllerContext(http.MethodPost, "/api/razorpay/webhook", string(body), 0)
	ctx.Request.Header.Set("X-Razorpay-Signature", signature)
	razorpayWebhook(ctx, client)
	return recorder
}

func newRazorpayControllerContext(method string, path string, body string, userID int) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("id", userID)
	ctx.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	return ctx, recorder
}

func insertRazorpayTestTopUp(t *testing.T, db *gorm.DB, userID int, tradeNo string, provider string, status string, money float64) {
	t.Helper()
	require.NoError(t, db.Create(&model.TopUp{
		UserId:          userID,
		Amount:          1,
		Money:           money,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodRazorpay,
		PaymentProvider: provider,
		CreateTime:      common.GetTimestamp(),
		Status:          status,
	}).Error)
}

func TestGetTopUpInfoExposesRazorpayCheckoutConfiguration(t *testing.T) {
	setupRazorpayControllerTest(t, 0)
	ctx, recorder := newRazorpayControllerContext(http.MethodGet, "/api/user/topup/info", "", 42)

	GetTopUpInfo(ctx)

	var response struct {
		Data struct {
			Enabled bool    `json:"enable_razorpay_topup"`
			Minimum float64 `json:"razorpay_min_topup_inr"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.True(t, response.Data.Enabled)
	assert.Equal(t, 1.0, response.Data.Minimum)
	assert.NotContains(t, recorder.Body.String(), "key-secret")
	assert.NotContains(t, recorder.Body.String(), "webhook-secret")
}

func TestParseRazorpayAmount(t *testing.T) {
	testCases := []struct {
		name        string
		value       string
		wantPaise   int64
		wantInvalid bool
	}{
		{name: "whole rupees", value: "12", wantPaise: 1200},
		{name: "one decimal place", value: "1.2", wantPaise: 120},
		{name: "two decimal places", value: "1.23", wantPaise: 123},
		{name: "zero", value: "0", wantInvalid: true},
		{name: "negative", value: "-1.00", wantInvalid: true},
		{name: "fractional paise", value: "1.001", wantInvalid: true},
		{name: "excess decimal places", value: "1.000", wantInvalid: true},
		{name: "exponent notation", value: "1e2", wantInvalid: true},
		{name: "out of range", value: "92233720368547759", wantInvalid: true},
		{name: "malformed", value: "not-an-amount", wantInvalid: true},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, paise, err := parseRazorpayAmount(json.Number(tc.value))
			if tc.wantInvalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantPaise, paise)
		})
	}
}

func TestVerifyRazorpayCheckoutSignature(t *testing.T) {
	require.True(t, verifyRazorpayCheckoutSignature(razorpayTestOrderID, razorpayTestPaymentID, razorpayTestSignature, "key-secret"))
	assert.False(t, verifyRazorpayCheckoutSignature(razorpayTestOrderID, "pay_other", razorpayTestSignature, "key-secret"))
	assert.False(t, verifyRazorpayCheckoutSignature(razorpayTestOrderID, razorpayTestPaymentID, "not-a-signature", "key-secret"))
	assert.False(t, verifyRazorpayCheckoutSignature(razorpayTestOrderID, razorpayTestPaymentID, razorpayTestSignature, ""))
}

func TestRequestRazorpayOrderPersistsQuotaSnapshotAfterProviderOrder(t *testing.T) {
	setupRazorpayControllerTest(t, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/orders" {
			t.Errorf("unexpected Razorpay request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		keyID, keySecret, ok := r.BasicAuth()
		if !ok || keyID != "rzp_test_fixture" || keySecret != "key-secret" {
			t.Errorf("Razorpay Basic Auth credentials were not set correctly")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read order request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var request razorpayCreateOrderRequest
		if err := common.Unmarshal(body, &request); err != nil {
			t.Errorf("failed to decode order request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if request.Amount != 200 || request.Currency != "INR" {
			t.Errorf("unexpected Razorpay order request: %+v", request)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}

		responseBody, err := common.Marshal(razorpayOrderResponse{
			ID:       razorpayTestOrderID,
			Amount:   request.Amount,
			Currency: request.Currency,
			Status:   razorpayCheckoutOrderState,
		})
		if err != nil {
			t.Errorf("failed to encode order response: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(responseBody)
	}))
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(http.MethodPost, "/api/user/razorpay/order", `{"amount":2.00}`, 42)
	requestRazorpayOrder(ctx, newRazorpayTestAPIClient(server))

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Message string `json:"message"`
		Data    struct {
			KeyID    string `json:"key_id"`
			OrderID  string `json:"order_id"`
			Amount   int64  `json:"amount"`
			Currency string `json:"currency"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, "success", response.Message)
	assert.Equal(t, "rzp_test_fixture", response.Data.KeyID)
	assert.Equal(t, razorpayTestOrderID, response.Data.OrderID)
	assert.Equal(t, int64(200), response.Data.Amount)
	assert.Equal(t, "INR", response.Data.Currency)
	assert.NotContains(t, recorder.Body.String(), "key-secret")

	topUp := model.GetTopUpByTradeNo(razorpayTestOrderID)
	require.NotNil(t, topUp)
	assert.Equal(t, 42, topUp.UserId)
	assert.Equal(t, int64(1), topUp.Amount)
	assert.Equal(t, 2.0, topUp.Money)
	assert.Equal(t, model.PaymentMethodRazorpay, topUp.PaymentMethod)
	assert.Equal(t, model.PaymentProviderRazorpay, topUp.PaymentProvider)
	assert.Equal(t, common.TopUpStatusPending, topUp.Status)
	assert.NotZero(t, topUp.CreateTime)
}

func TestRequestRazorpayOrderRejectsInvalidAmountsBeforeProviderCall(t *testing.T) {
	db := setupRazorpayControllerTest(t, 0)
	var providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		http.Error(w, "unexpected provider call", http.StatusInternalServerError)
	}))
	defer server.Close()

	for _, body := range []string{
		`{"amount":0}`,
		`{"amount":0.99}`,
		`{"amount":1.001}`,
		`{"amount":1.000}`,
	} {
		ctx, recorder := newRazorpayControllerContext(http.MethodPost, "/api/user/razorpay/order", body, 42)
		requestRazorpayOrder(ctx, newRazorpayTestAPIClient(server))
		assert.Contains(t, recorder.Body.String(), `"message":"error"`)
	}
	assert.Zero(t, providerCalls.Load())

	var count int64
	require.NoError(t, db.Model(&model.TopUp{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestRequestRazorpayOrderRejectsAmountsThatCannotRoundTripThroughTopUpMoney(t *testing.T) {
	setupRazorpayControllerTest(t, 0)
	var providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		http.Error(w, "unexpected provider call", http.StatusInternalServerError)
	}))
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/user/razorpay/order",
		`{"amount":100000000000000.01}`,
		42,
	)
	requestRazorpayOrder(ctx, newRazorpayTestAPIClient(server))

	assert.Contains(t, recorder.Body.String(), `"message":"error"`)
	assert.Zero(t, providerCalls.Load())
}

func TestRequestRazorpayOrderRejectsWalletCapacityBeforeProviderCall(t *testing.T) {
	setupRazorpayControllerTest(t, common.MaxWalletQuota)
	var providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		http.Error(w, "unexpected provider call", http.StatusInternalServerError)
	}))
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(http.MethodPost, "/api/user/razorpay/order", `{"amount":2.00}`, 42)
	requestRazorpayOrder(ctx, newRazorpayTestAPIClient(server))

	assert.Contains(t, recorder.Body.String(), `"message":"error"`)
	assert.Zero(t, providerCalls.Load())
}

func TestRequestRazorpayOrderDoesNotPersistWhenProviderFails(t *testing.T) {
	db := setupRazorpayControllerTest(t, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider error detail", http.StatusBadGateway)
	}))
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(http.MethodPost, "/api/user/razorpay/order", `{"amount":2.00}`, 42)
	requestRazorpayOrder(ctx, newRazorpayTestAPIClient(server))

	assert.Contains(t, recorder.Body.String(), `"message":"error"`)
	assert.NotContains(t, recorder.Body.String(), "provider error detail")
	var count int64
	require.NoError(t, db.Model(&model.TopUp{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestRequestRazorpayOrderDoesNotReturnCheckoutDetailsWhenLocalInsertFails(t *testing.T) {
	db := setupRazorpayControllerTest(t, 0)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		responseBody, err := common.Marshal(razorpayOrderResponse{
			ID:       razorpayTestOrderID,
			Amount:   200,
			Currency: "INR",
			Status:   razorpayCheckoutOrderState,
		})
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(responseBody)
	}))
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(http.MethodPost, "/api/user/razorpay/order", `{"amount":2.00}`, 42)
	requestRazorpayOrder(ctx, newRazorpayTestAPIClient(server))

	assert.Contains(t, recorder.Body.String(), `"message":"error"`)
	assert.NotContains(t, recorder.Body.String(), `"key_id"`)
	assert.NotContains(t, recorder.Body.String(), `"order_id"`)
}

func TestVerifyRazorpayPaymentSettlesVerifiedPayment(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	server, _ := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/user/razorpay/verify",
		`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"`+razorpayTestSignature+`"}`,
		42,
	)
	verifyRazorpayPayment(ctx, newRazorpayTestAPIClient(server))

	assert.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Message string `json:"message"`
		Data    struct {
			Verified       bool   `json:"verified"`
			Settled        bool   `json:"settled"`
			AlreadySettled bool   `json:"already_settled"`
			OrderID        string `json:"order_id"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	assert.Equal(t, "success", response.Message)
	assert.True(t, response.Data.Verified)
	assert.True(t, response.Data.Settled)
	assert.False(t, response.Data.AlreadySettled)
	assert.Equal(t, razorpayTestOrderID, response.Data.OrderID)

	topUp := model.GetTopUpByTradeNo(razorpayTestOrderID)
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 8, user.Quota)
}

func TestVerifyRazorpayPaymentRejectsInvalidSignatureWithoutFetchingPayment(t *testing.T) {
	db := setupRazorpayControllerTest(t, 0)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	var providerCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerCalls.Add(1)
		http.Error(w, "unexpected provider call", http.StatusInternalServerError)
	}))
	defer server.Close()

	ctx, recorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/user/razorpay/verify",
		`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"0000000000000000000000000000000000000000000000000000000000000000"}`,
		42,
	)
	verifyRazorpayPayment(ctx, newRazorpayTestAPIClient(server))

	assert.Contains(t, recorder.Body.String(), `"message":"error"`)
	assert.Zero(t, providerCalls.Load())
}

func TestVerifyRazorpayPaymentRejectsMismatchedProviderDetails(t *testing.T) {
	testCases := []struct {
		name    string
		payment razorpayPaymentResponse
	}{
		{
			name: "wrong order",
			payment: razorpayPaymentResponse{
				ID:       razorpayTestPaymentID,
				OrderID:  "order_another",
				Amount:   200,
				Currency: "INR",
				Status:   razorpayCapturedState,
				Captured: true,
			},
		},
		{
			name: "wrong amount",
			payment: razorpayPaymentResponse{
				ID:       razorpayTestPaymentID,
				OrderID:  razorpayTestOrderID,
				Amount:   201,
				Currency: "INR",
				Status:   razorpayCapturedState,
				Captured: true,
			},
		},
		{
			name: "wrong currency",
			payment: razorpayPaymentResponse{
				ID:       razorpayTestPaymentID,
				OrderID:  razorpayTestOrderID,
				Amount:   200,
				Currency: "USD",
				Status:   razorpayCapturedState,
				Captured: true,
			},
		},
		{
			name: "not captured",
			payment: razorpayPaymentResponse{
				ID:       razorpayTestPaymentID,
				OrderID:  razorpayTestOrderID,
				Amount:   200,
				Currency: "INR",
				Status:   "authorized",
				Captured: false,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupRazorpayControllerTest(t, 0)
			insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				responseBody, err := common.Marshal(tc.payment)
				if err != nil {
					http.Error(w, "internal error", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(responseBody)
			}))
			defer server.Close()

			ctx, recorder := newRazorpayControllerContext(
				http.MethodPost,
				"/api/user/razorpay/verify",
				`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"`+razorpayTestSignature+`"}`,
				42,
			)
			verifyRazorpayPayment(ctx, newRazorpayTestAPIClient(server))
			assert.Contains(t, recorder.Body.String(), `"message":"error"`)
			assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
		})
	}
}

func TestVerifyRazorpayPaymentRejectsForeignAndOtherProviderOrders(t *testing.T) {
	testCases := []struct {
		name     string
		userID   int
		provider string
	}{
		{name: "other user", userID: 43, provider: model.PaymentProviderRazorpay},
		{name: "other provider", userID: 42, provider: model.PaymentProviderStripe},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupRazorpayControllerTest(t, 0)
			insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, tc.provider, common.TopUpStatusPending, 2)
			var providerCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				providerCalls.Add(1)
				http.Error(w, "unexpected provider call", http.StatusInternalServerError)
			}))
			defer server.Close()

			ctx, recorder := newRazorpayControllerContext(
				http.MethodPost,
				"/api/user/razorpay/verify",
				`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"`+razorpayTestSignature+`"}`,
				tc.userID,
			)
			verifyRazorpayPayment(ctx, newRazorpayTestAPIClient(server))
			assert.Contains(t, recorder.Body.String(), `"message":"error"`)
			assert.Zero(t, providerCalls.Load())
		})
	}
}

func TestVerifyRazorpayWebhookSignatureUsesExactRawBody(t *testing.T) {
	rawBody := []byte("{\n  \"event\": \"payment.captured\"\n}")
	signature := signRazorpayWebhookPayload(rawBody, "webhook-secret")

	require.True(t, verifyRazorpayWebhookSignature(rawBody, signature, "webhook-secret"))
	assert.False(t, verifyRazorpayWebhookSignature([]byte(`{"event":"payment.captured"}`), signature, "webhook-secret"))
	assert.False(t, verifyRazorpayWebhookSignature(rawBody, signature, "different-secret"))
	assert.False(t, verifyRazorpayWebhookSignature(rawBody, "", "webhook-secret"))
}

func TestRazorpayWebhookVerifiesSignatureBeforeParsing(t *testing.T) {
	setupRazorpayControllerTest(t, 7)
	server, calls := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	defer server.Close()
	client := newRazorpayTestAPIClient(server)
	rawBody := []byte("not json")

	invalidSignatureResponse := invokeRazorpayWebhook(rawBody, "invalid", client)
	assert.Equal(t, http.StatusUnauthorized, invalidSignatureResponse.Code)
	assert.Zero(t, calls.Load())

	validSignatureResponse := invokeRazorpayWebhook(
		rawBody,
		signRazorpayWebhookPayload(rawBody, setting.RazorpayWebhookSecret),
		client,
	)
	assert.Equal(t, http.StatusBadRequest, validSignatureResponse.Code)
	assert.Zero(t, calls.Load())
}

func TestRazorpayWebhookIgnoresUncapturedEvents(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	server, calls := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   "authorized",
		Captured: false,
	})
	defer server.Close()
	eventBody := razorpayWebhookPayload(t, "payment.authorized", razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   "authorized",
		Captured: false,
	})

	recorder := invokeRazorpayWebhook(
		eventBody,
		signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret),
		newRazorpayTestAPIClient(server),
	)

	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Zero(t, calls.Load())
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 7, user.Quota)
}

func TestRazorpayWebhookRejectsInvalidPaymentDetails(t *testing.T) {
	basePayment := razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	}
	wrongOrder := basePayment
	wrongOrder.OrderID = "order_other"
	wrongAmount := basePayment
	wrongAmount.Amount++
	wrongCurrency := basePayment
	wrongCurrency.Currency = "USD"
	notCaptured := basePayment
	notCaptured.Status = "authorized"
	notCaptured.Captured = false
	testCases := []struct {
		name          string
		payment       razorpayPaymentResponse
		localProvider string
	}{
		{name: "wrong order", payment: wrongOrder},
		{name: "wrong amount", payment: wrongAmount},
		{name: "wrong currency", payment: wrongCurrency},
		{name: "not captured", payment: notCaptured},
		{name: "wrong local provider", payment: basePayment, localProvider: model.PaymentProviderStripe},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			db := setupRazorpayControllerTest(t, 7)
			localProvider := tc.localProvider
			if localProvider == "" {
				localProvider = model.PaymentProviderRazorpay
			}
			insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, localProvider, common.TopUpStatusPending, 2)
			server, _ := newRazorpayPaymentAPIServer(t, tc.payment)
			defer server.Close()
			eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, basePayment)

			recorder := invokeRazorpayWebhook(
				eventBody,
				signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret),
				newRazorpayTestAPIClient(server),
			)

			assert.Equal(t, http.StatusBadRequest, recorder.Code)
			assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
			var user model.User
			require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
			assert.Equal(t, 7, user.Quota)
		})
	}
}

func TestRazorpayWebhookAndCheckoutSettleOrderExactlyOnce(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	server, calls := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	defer server.Close()
	client := newRazorpayTestAPIClient(server)
	eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	eventSignature := signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret)

	firstWebhook := invokeRazorpayWebhook(eventBody, eventSignature, client)
	secondWebhook := invokeRazorpayWebhook(eventBody, eventSignature, client)
	assert.Equal(t, http.StatusOK, firstWebhook.Code)
	assert.Equal(t, http.StatusOK, secondWebhook.Code)

	checkoutContext, checkoutRecorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/user/razorpay/verify",
		`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"`+razorpayTestSignature+`"}`,
		42,
	)
	verifyRazorpayPayment(checkoutContext, client)
	assert.Equal(t, http.StatusOK, checkoutRecorder.Code)
	var checkoutResponse struct {
		Data struct {
			AlreadySettled bool `json:"already_settled"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(checkoutRecorder.Body.Bytes(), &checkoutResponse))
	assert.True(t, checkoutResponse.Data.AlreadySettled)

	topUp := model.GetTopUpByTradeNo(razorpayTestOrderID)
	require.NotNil(t, topUp)
	assert.Equal(t, common.TopUpStatusSuccess, topUp.Status)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 8, user.Quota)
	assert.EqualValues(t, 3, calls.Load())
}

func TestRazorpayCheckoutSettlesBeforeWebhookCreditsOnce(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	payment := razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	}
	server, _ := newRazorpayPaymentAPIServer(t, payment)
	defer server.Close()
	client := newRazorpayTestAPIClient(server)

	checkoutContext, checkoutRecorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/user/razorpay/verify",
		`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"`+razorpayTestSignature+`"}`,
		42,
	)
	verifyRazorpayPayment(checkoutContext, client)
	require.Equal(t, http.StatusOK, checkoutRecorder.Code)

	eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, payment)
	webhookRecorder := invokeRazorpayWebhook(
		eventBody,
		signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret),
		client,
	)
	require.Equal(t, http.StatusOK, webhookRecorder.Code)

	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 8, user.Quota)
}

func TestRazorpayWebhookConcurrentCallbacksCreditOnce(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	server, _ := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	defer server.Close()
	client := newRazorpayTestAPIClient(server)
	eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	signature := signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret)

	contexts := make([]*gin.Context, 2)
	recorders := make([]*httptest.ResponseRecorder, 2)
	for i := range contexts {
		contexts[i], recorders[i] = newRazorpayControllerContext(http.MethodPost, "/api/razorpay/webhook", string(eventBody), 0)
		contexts[i].Request.Header.Set("X-Razorpay-Signature", signature)
	}

	startCallbacks := make(chan struct{})
	var waitGroup sync.WaitGroup
	for i := range contexts {
		waitGroup.Go(func() {
			<-startCallbacks
			razorpayWebhook(contexts[i], client)
		})
	}
	close(startCallbacks)
	waitGroup.Wait()

	for _, recorder := range recorders {
		assert.Equal(t, http.StatusOK, recorder.Code)
	}
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 8, user.Quota)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
}

func TestRazorpayCheckoutAndWebhookConcurrentSettlementCreditsOnce(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	payment := razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	}
	server, _ := newRazorpayPaymentAPIServer(t, payment)
	defer server.Close()
	client := newRazorpayTestAPIClient(server)

	checkoutContext, checkoutRecorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/user/razorpay/verify",
		`{"razorpay_order_id":"order_test123","razorpay_payment_id":"pay_test123","razorpay_signature":"`+razorpayTestSignature+`"}`,
		42,
	)
	eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, payment)
	webhookContext, webhookRecorder := newRazorpayControllerContext(
		http.MethodPost,
		"/api/razorpay/webhook",
		string(eventBody),
		0,
	)
	webhookContext.Request.Header.Set(
		"X-Razorpay-Signature",
		signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret),
	)

	startCallbacks := make(chan struct{})
	var waitGroup sync.WaitGroup
	waitGroup.Go(func() {
		<-startCallbacks
		verifyRazorpayPayment(checkoutContext, client)
	})
	waitGroup.Go(func() {
		<-startCallbacks
		razorpayWebhook(webhookContext, client)
	})
	close(startCallbacks)
	waitGroup.Wait()

	assert.Equal(t, http.StatusOK, checkoutRecorder.Code)
	assert.Equal(t, http.StatusOK, webhookRecorder.Code)
	assert.Equal(t, common.TopUpStatusSuccess, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 8, user.Quota)
}

func TestRazorpayWebhookSettlementRollsBackWhenWalletCreditFails(t *testing.T) {
	db := setupRazorpayControllerTest(t, common.MaxWalletQuota)
	insertRazorpayTestTopUp(t, db, 42, razorpayTestOrderID, model.PaymentProviderRazorpay, common.TopUpStatusPending, 2)
	server, _ := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	defer server.Close()
	eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})

	recorder := invokeRazorpayWebhook(
		eventBody,
		signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret),
		newRazorpayTestAPIClient(server),
	)

	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Equal(t, common.TopUpStatusPending, model.GetTopUpByTradeNo(razorpayTestOrderID).Status)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, common.MaxWalletQuota, user.Quota)
}

func TestRazorpayWebhookRetriesWhenLocalOrderIsNotPersistedYet(t *testing.T) {
	db := setupRazorpayControllerTest(t, 7)
	server, _ := newRazorpayPaymentAPIServer(t, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})
	defer server.Close()
	eventBody := razorpayWebhookPayload(t, razorpayPaymentCapturedEvent, razorpayPaymentResponse{
		ID:       razorpayTestPaymentID,
		OrderID:  razorpayTestOrderID,
		Amount:   200,
		Currency: "INR",
		Status:   razorpayCapturedState,
		Captured: true,
	})

	recorder := invokeRazorpayWebhook(
		eventBody,
		signRazorpayWebhookPayload(eventBody, setting.RazorpayWebhookSecret),
		newRazorpayTestAPIClient(server),
	)

	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	var user model.User
	require.NoError(t, db.Select("quota").Where("id = ?", 42).First(&user).Error)
	assert.Equal(t, 7, user.Quota)
}
