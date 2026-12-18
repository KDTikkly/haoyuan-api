package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
	"portfolio/internal/store"
)

type PaymentHandler struct {
	store     *store.SQLiteStore
	svc       *service.PaymentService
	jwtSecret string
}

func NewPaymentHandler(st *store.SQLiteStore, svc *service.PaymentService, jwtSecret string) *PaymentHandler {
	return &PaymentHandler{store: st, svc: svc, jwtSecret: jwtSecret}
}

func (h *PaymentHandler) RegisterRoutes(rg *gin.RouterGroup) {
	p := rg.Group("/payments")
	{
		p.GET("/config", h.GetConfig)
		p.POST("/orders", h.CreateWeb3Order)
		p.GET("/orders/:id", h.GetOrder)
		p.POST("/orders/:id/verify-web3", h.VerifyWeb3Order)
		p.POST("/stripe/checkout", h.CreateStripeCheckout)
		p.POST("/stripe/webhook", h.HandleStripeWebhook)
	}

	admin := rg.Group("/admin")
	admin.Use(middleware.RequireAdminJWT(h.jwtSecret))
	{
		admin.GET("/orders", h.ListOrders)
	}
}

func (h *PaymentHandler) GetConfig(c *gin.Context) {
	middleware.OK(c, gin.H{
		"stripe_enabled": h.svc.StripeEnabled(),
		"products":       h.svc.Products(),
		"chains":         h.svc.Chains(),
	})
}

func (h *PaymentHandler) CreateWeb3Order(c *gin.Context) {
	var body struct {
		ProductID string `json:"product_id"`
		Chain     string `json:"chain"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON payload")
		return
	}

	product, err := h.svc.GetProduct(body.ProductID)
	if err != nil {
		middleware.Error(c, http.StatusBadRequest, "UNSUPPORTED_PRODUCT", err.Error())
		return
	}
	if strings.TrimSpace(body.Chain) == "" {
		body.Chain = "ethereum"
	}
	chain, err := h.svc.GetChain(body.Chain)
	if err != nil {
		middleware.Error(c, http.StatusBadRequest, "UNSUPPORTED_CHAIN", err.Error())
		return
	}

	now := time.Now().UTC()
	order := &store.PaymentOrder{
		ID:               h.svc.NewOrderID(),
		ProductID:        product.ID,
		ProductName:      product.Name,
		Provider:         "web3",
		Chain:            chain.ID,
		Asset:            chain.Asset,
		AmountUSD:        product.AmountUSD,
		RecipientAddress: chain.Recipient,
		Status:           "pending",
		CreatedAt:        now,
		ExpiresAt:        now.Add(60 * time.Minute),
	}

	if err := h.store.CreatePaymentOrder(c.Request.Context(), order); err != nil {
		middleware.Error(c, http.StatusInternalServerError, "ORDER_CREATE_FAILED", "failed to create order")
		return
	}

	c.JSON(http.StatusCreated, gin.H{"data": order})
}

func (h *PaymentHandler) GetOrder(c *gin.Context) {
	order, err := h.store.GetPaymentOrder(c.Request.Context(), c.Param("id"))
	if errors.Is(err, store.ErrOrderNotFound) {
		middleware.Error(c, http.StatusNotFound, "ORDER_NOT_FOUND", "payment order not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "ORDER_READ_FAILED", "failed to load order")
		return
	}
	middleware.OK(c, order)
}

func (h *PaymentHandler) VerifyWeb3Order(c *gin.Context) {
	order, err := h.store.GetPaymentOrder(c.Request.Context(), c.Param("id"))
	if errors.Is(err, store.ErrOrderNotFound) {
		middleware.Error(c, http.StatusNotFound, "ORDER_NOT_FOUND", "payment order not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "ORDER_READ_FAILED", "failed to load order")
		return
	}
	if order.Status == "paid" {
		middleware.OK(c, order)
		return
	}

	var body struct {
		TxHash string `json:"tx_hash"`
		Chain  string `json:"chain"`
	}
	if err := c.ShouldBindJSON(&body); err != nil || strings.TrimSpace(body.TxHash) == "" {
		middleware.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "tx_hash is required")
		return
	}

	chainID := strings.TrimSpace(body.Chain)
	if chainID == "" {
		chainID = order.Chain
	}

	verified, err := h.svc.VerifyWeb3Transaction(c.Request.Context(), chainID, body.TxHash, order.AmountUSD)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrUnsupportedChain):
			middleware.Error(c, http.StatusBadRequest, "UNSUPPORTED_CHAIN", err.Error())
		case errors.Is(err, service.ErrTxNotFound):
			middleware.Error(c, http.StatusAccepted, "TX_PENDING_OR_NOT_FOUND", err.Error())
		case errors.Is(err, service.ErrTxFailed):
			middleware.Error(c, http.StatusUnprocessableEntity, "TX_FAILED", err.Error())
		case errors.Is(err, service.ErrTxRecipientMismatch):
			middleware.Error(c, http.StatusUnprocessableEntity, "RECIPIENT_MISMATCH", err.Error())
		case errors.Is(err, service.ErrTxAmountTooLow):
			middleware.Error(c, http.StatusUnprocessableEntity, "AMOUNT_TOO_LOW", err.Error())
		default:
			middleware.Error(c, http.StatusBadGateway, "RPC_VERIFY_FAILED", err.Error())
		}
		return
	}

	unlockToken := h.svc.IssueUnlockToken(order.ID, order.ProductID)
	updated, err := h.store.MarkPaymentOrderPaid(
		c.Request.Context(),
		order.ID,
		verified.Chain,
		verified.TxHash,
		verified.PayerAddress,
		unlockToken,
	)
	if errors.Is(err, store.ErrTxHashUsed) {
		middleware.Error(c, http.StatusConflict, "TX_HASH_ALREADY_USED", "this transaction hash was already redeemed")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "ORDER_UPDATE_FAILED", "failed to finalize order")
		return
	}

	middleware.OK(c, updated)
}

func (h *PaymentHandler) CreateStripeCheckout(c *gin.Context) {
	if !h.svc.StripeEnabled() {
		middleware.Error(c, http.StatusServiceUnavailable, "STRIPE_NOT_CONFIGURED", "Apple Pay / Google Pay (Stripe) requires STRIPE_SECRET_KEY on server")
		return
	}

	var body struct {
		ProductID string `json:"product_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_REQUEST", "invalid JSON payload")
		return
	}

	product, err := h.svc.GetProduct(body.ProductID)
	if err != nil {
		middleware.Error(c, http.StatusBadRequest, "UNSUPPORTED_PRODUCT", err.Error())
		return
	}

	orderID := h.svc.NewOrderID()
	session, err := h.svc.CreateStripeCheckout(c.Request.Context(), orderID, product)
	if err != nil {
		middleware.Error(c, http.StatusBadGateway, "STRIPE_CHECKOUT_FAILED", err.Error())
		return
	}

	now := time.Now().UTC()
	order := &store.PaymentOrder{
		ID:              orderID,
		ProductID:       product.ID,
		ProductName:     product.Name,
		Provider:        "stripe",
		Chain:           "stripe",
		Asset:           "USD",
		AmountUSD:       product.AmountUSD,
		Status:          "pending",
		StripeSessionID: session.SessionID,
		CreatedAt:       now,
		ExpiresAt:       now.Add(60 * time.Minute),
	}
	if err := h.store.CreatePaymentOrder(c.Request.Context(), order); err != nil {
		middleware.Error(c, http.StatusInternalServerError, "ORDER_CREATE_FAILED", "failed to persist stripe order")
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"data": gin.H{
			"order_id":     order.ID,
			"session_id":   session.SessionID,
			"checkout_url": session.CheckoutURL,
		},
	})
}

func (h *PaymentHandler) HandleStripeWebhook(c *gin.Context) {
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_BODY", "failed to read webhook payload")
		return
	}
	if err := h.svc.VerifyStripeSignature(raw, c.GetHeader("Stripe-Signature"), time.Now()); err != nil {
		status := http.StatusUnauthorized
		if errors.Is(err, service.ErrStripeNotConfigured) {
			status = http.StatusServiceUnavailable
		}
		middleware.Error(c, status, "INVALID_SIGNATURE", err.Error())
		return
	}

	var event struct {
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID              string `json:"id"`
				CustomerDetails struct {
					Email string `json:"email"`
				} `json:"customer_details"`
				Metadata map[string]string `json:"metadata"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &event); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_EVENT", "invalid stripe event JSON")
		return
	}

	if event.Type == "checkout.session.completed" && event.Data.Object.ID != "" {
		orderID := event.Data.Object.Metadata["order_id"]
		productID := event.Data.Object.Metadata["product_id"]
		unlockToken := h.svc.IssueUnlockToken(orderID, productID)
		_, _ = h.store.MarkPaymentOrderPaidByStripeSession(
			c.Request.Context(),
			event.Data.Object.ID,
			event.Data.Object.CustomerDetails.Email,
			unlockToken,
		)
	}

	middleware.OK(c, gin.H{"received": true})
}

func (h *PaymentHandler) ListOrders(c *gin.Context) {
	orders, err := h.store.ListPaymentOrders(c.Request.Context(), 50)
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "ORDER_LIST_FAILED", "failed to list orders")
		return
	}
	middleware.OK(c, orders)
}
