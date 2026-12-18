package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrOrderNotFound = errors.New("payment order not found")
	ErrTxHashUsed    = errors.New("transaction hash already used for another order")
)

// PaymentOrder represents a persisted Web3 or Stripe payment acquiring order.
type PaymentOrder struct {
	ID               string     `json:"id"`
	ProductID        string     `json:"product_id"`
	ProductName      string     `json:"product_name"`
	Provider         string     `json:"provider"`
	Chain            string     `json:"chain"`
	Asset            string     `json:"asset"`
	AmountUSD        float64    `json:"amount_usd"`
	RecipientAddress string     `json:"recipient_address"`
	Status           string     `json:"status"`
	TxHash           string     `json:"tx_hash,omitempty"`
	StripeSessionID  string     `json:"stripe_session_id,omitempty"`
	PayerAddress     string     `json:"payer_address,omitempty"`
	UnlockToken      string     `json:"unlock_token,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	PaidAt           *time.Time `json:"paid_at,omitempty"`
	ExpiresAt        time.Time  `json:"expires_at"`
}

func (s *SQLiteStore) CreatePaymentOrder(ctx context.Context, o *PaymentOrder) error {
	var txHash any
	if strings.TrimSpace(o.TxHash) != "" {
		txHash = strings.TrimSpace(o.TxHash)
	}
	var stripeSess any
	if strings.TrimSpace(o.StripeSessionID) != "" {
		stripeSess = strings.TrimSpace(o.StripeSessionID)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO payment_orders (
			id, product_id, product_name, provider, chain, asset,
			amount_usd, recipient_address, status, tx_hash, stripe_session_id,
			payer_address, unlock_token, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.ID, o.ProductID, o.ProductName, o.Provider, o.Chain, o.Asset,
		o.AmountUSD, o.RecipientAddress, o.Status, txHash, stripeSess,
		o.PayerAddress, o.UnlockToken, o.ExpiresAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		return fmt.Errorf("insert payment order: %w", err)
	}
	return nil
}

func (s *SQLiteStore) GetPaymentOrder(ctx context.Context, id string) (*PaymentOrder, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, product_id, product_name, provider, chain, asset,
		       amount_usd, recipient_address, status,
		       COALESCE(tx_hash, ''), COALESCE(stripe_session_id, ''),
		       payer_address, unlock_token, created_at, paid_at, expires_at
		FROM payment_orders
		WHERE id = ?`, id)
	return scanPaymentOrder(row)
}

func (s *SQLiteStore) MarkPaymentOrderPaid(ctx context.Context, id, chain, txHash, payerAddress, unlockToken string) (*PaymentOrder, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE payment_orders
		SET status = 'paid',
		    chain = CASE WHEN ? != '' THEN ? ELSE chain END,
		    tx_hash = ?,
		    payer_address = ?,
		    unlock_token = ?,
		    paid_at = ?
		WHERE id = ?`,
		chain, chain, strings.TrimSpace(txHash), strings.TrimSpace(payerAddress), unlockToken, now, id,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrTxHashUsed
		}
		return nil, fmt.Errorf("mark payment order paid: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, ErrOrderNotFound
	}
	return s.GetPaymentOrder(ctx, id)
}

func (s *SQLiteStore) MarkPaymentOrderPaidByStripeSession(ctx context.Context, sessionID, payerEmail, unlockToken string) (*PaymentOrder, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.ExecContext(ctx, `
		UPDATE payment_orders
		SET status = 'paid',
		    payer_address = ?,
		    unlock_token = CASE WHEN unlock_token = '' THEN ? ELSE unlock_token END,
		    paid_at = COALESCE(paid_at, ?)
		WHERE stripe_session_id = ?`,
		strings.TrimSpace(payerEmail), unlockToken, now, strings.TrimSpace(sessionID),
	)
	if err != nil {
		return nil, fmt.Errorf("mark stripe order paid: %w", err)
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, ErrOrderNotFound
	}
	row := s.db.QueryRowContext(ctx, `
		SELECT id, product_id, product_name, provider, chain, asset,
		       amount_usd, recipient_address, status,
		       COALESCE(tx_hash, ''), COALESCE(stripe_session_id, ''),
		       payer_address, unlock_token, created_at, paid_at, expires_at
		FROM payment_orders
		WHERE stripe_session_id = ?`, strings.TrimSpace(sessionID))
	return scanPaymentOrder(row)
}

func (s *SQLiteStore) ListPaymentOrders(ctx context.Context, limit int) ([]PaymentOrder, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, product_id, product_name, provider, chain, asset,
		       amount_usd, recipient_address, status,
		       COALESCE(tx_hash, ''), COALESCE(stripe_session_id, ''),
		       payer_address, unlock_token, created_at, paid_at, expires_at
		FROM payment_orders
		ORDER BY created_at DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list payment orders: %w", err)
	}
	defer rows.Close()

	out := make([]PaymentOrder, 0)
	for rows.Next() {
		o, err := scanPaymentOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

func scanPaymentOrder(r rowScanner) (*PaymentOrder, error) {
	var o PaymentOrder
	var createdStr, expiresStr string
	var paidStr sql.NullString
	err := r.Scan(
		&o.ID, &o.ProductID, &o.ProductName, &o.Provider, &o.Chain, &o.Asset,
		&o.AmountUSD, &o.RecipientAddress, &o.Status,
		&o.TxHash, &o.StripeSessionID,
		&o.PayerAddress, &o.UnlockToken, &createdStr, &paidStr, &expiresStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan payment order: %w", err)
	}
	o.CreatedAt = parseSQLiteTime(createdStr)
	o.ExpiresAt = parseSQLiteTime(expiresStr)
	if paidStr.Valid && paidStr.String != "" {
		t := parseSQLiteTime(paidStr.String)
		o.PaidAt = &t
	}
	return &o, nil
}

func parseSQLiteTime(raw string) time.Time {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", time.RFC3339Nano} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Now().UTC()
}
