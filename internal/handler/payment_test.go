package handler_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/handler"
	"portfolio/internal/service"
	"portfolio/internal/store"
)

func setupPaymentTestEnv(t *testing.T, evmRPC, solRPC, btcAPI, stripeAPI, stripeKey, stripeWhSecret string) (*gin.Engine, *store.SQLiteStore) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	st, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	svc := service.NewPaymentService(service.PaymentServiceConfig{
		EVMAddress:          "0x07aff12e5fe7717e0ce7a9e54fd175726c00c83f",
		SOLAddress:          "2UzTDHdABXTUgbcgbMrMq5N6Ce1CDVBh7ELgVu3Q18jf",
		BTCAddress:          "bc1qh4xv00rgkyr73mgeqfrhv2d2wkwtvdulg9macp",
		StripeSecretKey:     stripeKey,
		StripeWebhookSecret: stripeWhSecret,
		SiteBaseURL:         "https://www.haoyuanlin.uk",
		SigningSecret:       "test-jwt-secret-1234567890",
		EVMRPCURLs:          map[string]string{"ethereum": evmRPC},
		SolanaRPCURL:        solRPC,
		BitcoinAPIBase:      btcAPI,
		StripeAPIBase:       stripeAPI,
	})

	r := gin.New()
	v1 := r.Group("/api/v1")
	handler.NewPaymentHandler(st, svc, "test-jwt-secret-1234567890").RegisterRoutes(v1)
	return r, st
}

func TestPaymentConfigAndEVMVerifyWithReplayProtection(t *testing.T) {
	// Mock Ethereum JSON-RPC returning a confirmed 10 USDT transfer to our recipient
	evmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result": map[string]any{
				"status": "0x1",
				"from":   "0x1111111111111111111111111111111111111111",
				"to":     "0xdac17f958d2ee523a2206206994597c13d831ec7",
				"logs": []map[string]any{
					{
						"address": "0xdac17f958d2ee523a2206206994597c13d831ec7",
						"topics": []string{
							"0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef",
							"0x0000000000000000000000001111111111111111111111111111111111111111",
							"0x00000000000000000000000007aff12e5fe7717e0ce7a9e54fd175726c00c83f",
						},
						// 10_000_000 (10 USDT with 6 decimals) = 0x989680
						"data": "0x0000000000000000000000000000000000000000000000000000000000989680",
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer evmSrv.Close()

	r, _ := setupPaymentTestEnv(t, evmSrv.URL, "", "", "", "", "")

	// 1. GET /api/v1/payments/config
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/payments/config", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("config status = %d, body = %s", w.Code, w.Body.String())
	}

	// 2. Create order 1 (ai_canvas = 10 USDT)
	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/orders", bytes.NewBufferString(`{"product_id":"ai_canvas","chain":"ethereum"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("create order status = %d, body = %s", w.Code, w.Body.String())
	}
	var created struct {
		Data store.PaymentOrder `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	if created.Data.RecipientAddress != "0x07aff12e5fe7717e0ce7a9e54fd175726c00c83f" {
		t.Fatalf("unexpected recipient: %s", created.Data.RecipientAddress)
	}

	// 3. Verify EVM tx on order 1 -> 200 paid + unlock_token
	txHash := "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/orders/"+created.Data.ID+"/verify-web3",
		bytes.NewBufferString(fmt.Sprintf(`{"tx_hash":%q,"chain":"ethereum"}`, txHash)))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("verify status = %d, body = %s", w.Code, w.Body.String())
	}
	var verified struct {
		Data store.PaymentOrder `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &verified)
	if verified.Data.Status != "paid" || verified.Data.UnlockToken == "" {
		t.Fatalf("expected paid order with unlock_token, got %+v", verified.Data)
	}

	// 4. Replay same tx_hash on order 2 -> 409 Conflict
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/orders", bytes.NewBufferString(`{"product_id":"ai_canvas","chain":"ethereum"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	var order2 struct {
		Data store.PaymentOrder `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &order2)

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/orders/"+order2.Data.ID+"/verify-web3",
		bytes.NewBufferString(fmt.Sprintf(`{"tx_hash":%q,"chain":"ethereum"}`, txHash)))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 conflict on replay, got %d: %s", w.Code, w.Body.String())
	}
}

func TestStripeCheckoutAndWebhookVerification(t *testing.T) {
	stripeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/checkout/sessions" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":  "cs_test_12345",
				"url": "https://checkout.stripe.com/c/pay/cs_test_12345",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer stripeSrv.Close()

	whSecret := "whsec_test_secret"
	r, _ := setupPaymentTestEnv(t, "", "", "", stripeSrv.URL, "sk_test_123", whSecret)

	// 1. Create Stripe Checkout session
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/payments/stripe/checkout", bytes.NewBufferString(`{"product_id":"pro_model"}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("stripe checkout status = %d, body = %s", w.Code, w.Body.String())
	}
	var checkoutResp struct {
		Data struct {
			OrderID     string `json:"order_id"`
			SessionID   string `json:"session_id"`
			CheckoutURL string `json:"checkout_url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &checkoutResp)

	// 2. Send signed checkout.session.completed webhook
	payload := fmt.Sprintf(`{"type":"checkout.session.completed","data":{"object":{"id":%q,"customer_details":{"email":"buyer@example.com"},"metadata":{"order_id":%q,"product_id":"pro_model"}}}}`,
		checkoutResp.Data.SessionID, checkoutResp.Data.OrderID)
	ts := fmt.Sprintf("%d", time.Now().UTC().Unix())
	mac := hmac.New(sha256.New, []byte(whSecret))
	mac.Write([]byte(ts + "." + payload))
	sig := fmt.Sprintf("t=%s,v1=%s", ts, hex.EncodeToString(mac.Sum(nil)))

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/payments/stripe/webhook", bytes.NewBufferString(payload))
	req.Header.Set("Stripe-Signature", sig)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("webhook status = %d, body = %s", w.Code, w.Body.String())
	}

	// 3. Poll order -> should now be paid with unlock_token
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/payments/orders/"+checkoutResp.Data.OrderID, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("get order status = %d", w.Code)
	}
	var fetched struct {
		Data store.PaymentOrder `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &fetched)
	if fetched.Data.Status != "paid" || fetched.Data.UnlockToken == "" {
		t.Fatalf("expected paid stripe order, got %+v", fetched.Data)
	}
}
