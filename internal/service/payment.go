package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	ErrUnsupportedProduct = errors.New("unsupported product_id")
	ErrUnsupportedChain   = errors.New("unsupported chain")
	ErrTxNotFound         = errors.New("transaction not found or not yet confirmed on-chain")
	ErrTxFailed           = errors.New("on-chain transaction failed")
	ErrTxRecipientMismatch = errors.New("transaction recipient does not match merchant address")
	ErrTxAmountTooLow     = errors.New("transferred amount is lower than required order amount")
	ErrStripeNotConfigured = errors.New("stripe checkout is not configured on server")
	ErrInvalidWebhookSig  = errors.New("invalid stripe webhook signature")
)

const erc20TransferTopic = "0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"

// PaymentProduct defines a purchasable item in the acquiring catalog.
type PaymentProduct struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	NameZh      string  `json:"name_zh"`
	Description string  `json:"description"`
	AmountUSD   float64 `json:"amount_usd"`
}

// ChainOption describes a supported Web3 payment rail exposed to the frontend.
type ChainOption struct {
	ID           string `json:"id"`
	Family       string `json:"family"` // "evm" | "solana" | "bitcoin"
	Name         string `json:"name"`
	ChainIDHex   string `json:"chain_id_hex,omitempty"`
	Asset        string `json:"asset"`
	ContractAddr string `json:"contract_address,omitempty"`
	Decimals     int    `json:"decimals"`
	Recipient    string `json:"recipient_address"`
	ExplorerTx   string `json:"explorer_tx_prefix"`
}

type PaymentServiceConfig struct {
	EVMAddress          string
	SOLAddress          string
	BTCAddress          string
	StripeSecretKey     string
	StripeWebhookSecret string
	SiteBaseURL         string
	SigningSecret       string
	HTTPClient          *http.Client
	EVMRPCURLs          map[string]string
	SolanaRPCURL        string
	BitcoinAPIBase      string
	StripeAPIBase       string
}

type PaymentService struct {
	cfg        PaymentServiceConfig
	httpClient *http.Client
	products   map[string]PaymentProduct
	chains     map[string]ChainOption
	evmRPCs    map[string]string
	solRPC     string
	btcAPI     string
	stripeAPI  string
}

type VerifiedTransfer struct {
	Chain        string
	TxHash       string
	PayerAddress string
	AmountUSD    float64
	Confirmed    bool
}

type StripeCheckoutResult struct {
	SessionID   string `json:"session_id"`
	CheckoutURL string `json:"checkout_url"`
}

func NewPaymentService(cfg PaymentServiceConfig) *PaymentService {
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	evmAddr := strings.TrimSpace(cfg.EVMAddress)
	solAddr := strings.TrimSpace(cfg.SOLAddress)
	btcAddr := strings.TrimSpace(cfg.BTCAddress)

	evmRPCs := map[string]string{
		"ethereum": "https://ethereum-rpc.publicnode.com",
		"polygon":  "https://polygon-bor-rpc.publicnode.com",
		"arbitrum": "https://arbitrum-one-rpc.publicnode.com",
		"base":     "https://base-rpc.publicnode.com",
		"bsc":      "https://bsc-rpc.publicnode.com",
	}
	for k, v := range cfg.EVMRPCURLs {
		evmRPCs[k] = v
	}

	solRPC := cfg.SolanaRPCURL
	if solRPC == "" {
		solRPC = "https://api.mainnet-beta.solana.com"
	}
	btcAPI := cfg.BitcoinAPIBase
	if btcAPI == "" {
		btcAPI = "https://mempool.space/api"
	}
	stripeAPI := cfg.StripeAPIBase
	if stripeAPI == "" {
		stripeAPI = "https://api.stripe.com"
	}

	products := map[string]PaymentProduct{
		"pro_model": {
			ID:          "pro_model",
			Name:        "Lyria AI Pro Access",
			NameZh:      "Lyria AI Pro 满血模型解锁",
			Description: "Unlock full Pro AI model access & priority responses",
			AmountUSD:   2.99,
		},
		"ai_canvas": {
			ID:          "ai_canvas",
			Name:        "AI Canvas Unlimited Pass",
			NameZh:      "AI 涂鸦画板无限次识别",
			Description: "Unlock unlimited AI Vision drawing recognition",
			AmountUSD:   1.99,
		},
		"sponsor_coffee": {
			ID:          "sponsor_coffee",
			Name:        "Support Corealis Lab",
			NameZh:      "赞助 Corealis 独立开发",
			Description: "Support ongoing open-source & Web3 experiments",
			AmountUSD:   0.99,
		},
	}

	chains := map[string]ChainOption{
		"ethereum": {
			ID:           "ethereum",
			Family:       "evm",
			Name:         "Ethereum (ERC-20)",
			ChainIDHex:   "0x1",
			Asset:        "USDT",
			ContractAddr: "0xdac17f958d2ee523a2206206994597c13d831ec7",
			Decimals:     6,
			Recipient:    evmAddr,
			ExplorerTx:   "https://etherscan.io/tx/",
		},
		"arbitrum": {
			ID:           "arbitrum",
			Family:       "evm",
			Name:         "Arbitrum One",
			ChainIDHex:   "0xa4b1",
			Asset:        "USDT",
			ContractAddr: "0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9",
			Decimals:     6,
			Recipient:    evmAddr,
			ExplorerTx:   "https://arbiscan.io/tx/",
		},
		"polygon": {
			ID:           "polygon",
			Family:       "evm",
			Name:         "Polygon PoS",
			ChainIDHex:   "0x89",
			Asset:        "USDT",
			ContractAddr: "0xc2132d05d31c914a87c6611c10748aeb04b58e8f",
			Decimals:     6,
			Recipient:    evmAddr,
			ExplorerTx:   "https://polygonscan.com/tx/",
		},
		"base": {
			ID:           "base",
			Family:       "evm",
			Name:         "Base (USDC)",
			ChainIDHex:   "0x2105",
			Asset:        "USDC",
			ContractAddr: "0x833589fcd6edb6e08f4c7c32d4f71b54bda02913",
			Decimals:     6,
			Recipient:    evmAddr,
			ExplorerTx:   "https://basescan.org/tx/",
		},
		"bsc": {
			ID:           "bsc",
			Family:       "evm",
			Name:         "BNB Smart Chain",
			ChainIDHex:   "0x38",
			Asset:        "USDT",
			ContractAddr: "0x55d398326f99059ff775485246999027b3197955",
			Decimals:     18,
			Recipient:    evmAddr,
			ExplorerTx:   "https://bscscan.com/tx/",
		},
		"solana": {
			ID:           "solana",
			Family:       "solana",
			Name:         "Solana (USDT / USDC / SOL)",
			Asset:        "USDT",
			ContractAddr: "Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB",
			Decimals:     6,
			Recipient:    solAddr,
			ExplorerTx:   "https://solscan.io/tx/",
		},
		"bitcoin": {
			ID:         "bitcoin",
			Family:     "bitcoin",
			Name:       "Bitcoin (SegWit)",
			Asset:      "BTC",
			Decimals:   8,
			Recipient:  btcAddr,
			ExplorerTx: "https://mempool.space/tx/",
		},
	}

	return &PaymentService{
		cfg:        cfg,
		httpClient: client,
		products:   products,
		chains:     chains,
		evmRPCs:    evmRPCs,
		solRPC:     strings.TrimRight(solRPC, "/"),
		btcAPI:     strings.TrimRight(btcAPI, "/"),
		stripeAPI:  strings.TrimRight(stripeAPI, "/"),
	}
}

func (s *PaymentService) StripeEnabled() bool {
	return s.cfg.StripeSecretKey != ""
}

func (s *PaymentService) Products() []PaymentProduct {
	order := []string{"pro_model", "ai_canvas", "sponsor_coffee"}
	out := make([]PaymentProduct, 0, len(order))
	for _, id := range order {
		if p, ok := s.products[id]; ok {
			out = append(out, p)
		}
	}
	return out
}

func (s *PaymentService) Chains() []ChainOption {
	order := []string{"ethereum", "arbitrum", "polygon", "base", "bsc", "solana", "bitcoin"}
	out := make([]ChainOption, 0, len(order))
	for _, id := range order {
		if c, ok := s.chains[id]; ok && c.Recipient != "" {
			out = append(out, c)
		}
	}
	return out
}

func (s *PaymentService) GetProduct(id string) (PaymentProduct, error) {
	p, ok := s.products[strings.TrimSpace(id)]
	if !ok {
		return PaymentProduct{}, ErrUnsupportedProduct
	}
	return p, nil
}

func (s *PaymentService) GetChain(id string) (ChainOption, error) {
	c, ok := s.chains[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return ChainOption{}, ErrUnsupportedChain
	}
	return c, nil
}

func (s *PaymentService) NewOrderID() string {
	buf := make([]byte, 8)
	_, _ = rand.Read(buf)
	return "ord_" + hex.EncodeToString(buf)
}

func (s *PaymentService) IssueUnlockToken(orderID, productID string) string {
	secret := s.cfg.SigningSecret
	if secret == "" {
		secret = "corealis-ephemeral-unlock"
	}
	payload := fmt.Sprintf("%s.%s.%d", orderID, productID, time.Now().UTC().Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig
}

// VerifyWeb3Transaction performs real on-chain verification for EVM, Solana, or Bitcoin.
func (s *PaymentService) VerifyWeb3Transaction(ctx context.Context, chainID, txHash string, expectedAmountUSD float64) (*VerifiedTransfer, error) {
	chain, err := s.GetChain(chainID)
	if err != nil {
		return nil, err
	}
	txHash = strings.TrimSpace(txHash)
	if txHash == "" {
		return nil, ErrTxNotFound
	}

	switch chain.Family {
	case "evm":
		return s.verifyEVMTransaction(ctx, chain, txHash, expectedAmountUSD)
	case "solana":
		return s.verifySolanaTransaction(ctx, chain, txHash, expectedAmountUSD)
	case "bitcoin":
		return s.verifyBitcoinTransaction(ctx, chain, txHash, expectedAmountUSD)
	default:
		return nil, ErrUnsupportedChain
	}
}

func (s *PaymentService) verifyEVMTransaction(ctx context.Context, chain ChainOption, txHash string, expectedAmountUSD float64) (*VerifiedTransfer, error) {
	rpcURL, ok := s.evmRPCs[chain.ID]
	if !ok || rpcURL == "" {
		return nil, ErrUnsupportedChain
	}

	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "eth_getTransactionReceipt",
		"params":  []any{txHash},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rpcURL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("evm rpc request failed: %w", err)
	}
	defer resp.Body.Close()

	var rpcResp struct {
		Result *struct {
			Status string `json:"status"`
			From   string `json:"from"`
			To     string `json:"to"`
			Logs   []struct {
				Address string   `json:"address"`
				Topics  []string `json:"topics"`
				Data    string   `json:"data"`
			} `json:"logs"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return nil, fmt.Errorf("decode evm rpc response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("evm rpc error: %s", rpcResp.Error.Message)
	}
	if rpcResp.Result == nil {
		return nil, ErrTxNotFound
	}
	if strings.ToLower(rpcResp.Result.Status) != "0x1" {
		return nil, ErrTxFailed
	}

	recipientClean := strings.TrimPrefix(strings.ToLower(chain.Recipient), "0x")
	expectedContract := strings.ToLower(chain.ContractAddr)

	// Allow both USDT and USDC on major EVM chains.
	acceptedContracts := map[string]int{
		expectedContract: chain.Decimals,
	}
	switch chain.ID {
	case "ethereum":
		acceptedContracts["0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48"] = 6 // USDC
	case "arbitrum":
		acceptedContracts["0xaf88d065e77c8cc2239327c5edb3a432268e5831"] = 6 // USDC
	case "polygon":
		acceptedContracts["0x3c499c542cef5e3811e1192ce70d8cc03d5c3359"] = 6 // USDC
	case "bsc":
		acceptedContracts["0x8ac76a51cc950d9822d68b83fe1ad97b32cd580d"] = 18 // USDC
	}

	var matchedAmount float64
	foundRecipient := false
	for _, lg := range rpcResp.Result.Logs {
		decimals, ok := acceptedContracts[strings.ToLower(lg.Address)]
		if !ok || len(lg.Topics) < 3 {
			continue
		}
		if strings.ToLower(lg.Topics[0]) != erc20TransferTopic {
			continue
		}
		toTopic := strings.TrimPrefix(strings.ToLower(lg.Topics[2]), "0x")
		if len(toTopic) < 40 {
			continue
		}
		if toTopic[len(toTopic)-40:] != recipientClean {
			continue
		}
		foundRecipient = true

		valHex := strings.TrimPrefix(strings.ToLower(lg.Data), "0x")
		if valHex == "" {
			continue
		}
		rawVal, ok := new(big.Int).SetString(valHex, 16)
		if !ok {
			continue
		}
		denom := math.Pow10(decimals)
		fVal, _ := new(big.Float).Quo(new(big.Float).SetInt(rawVal), big.NewFloat(denom)).Float64()
		matchedAmount += fVal
	}

	if !foundRecipient {
		return nil, ErrTxRecipientMismatch
	}
	// Allow tiny 0.5% rounding tolerance.
	if matchedAmount+0.0001 < expectedAmountUSD*0.995 {
		return nil, fmt.Errorf("%w: got %.4f, expected %.2f", ErrTxAmountTooLow, matchedAmount, expectedAmountUSD)
	}

	return &VerifiedTransfer{
		Chain:        chain.ID,
		TxHash:       txHash,
		PayerAddress: rpcResp.Result.From,
		AmountUSD:    matchedAmount,
		Confirmed:    true,
	}, nil
}

func (s *PaymentService) verifySolanaTransaction(ctx context.Context, chain ChainOption, signature string, expectedAmountUSD float64) (*VerifiedTransfer, error) {
	reqBody, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "getTransaction",
		"params": []any{
			signature,
			map[string]any{
				"encoding":                       "jsonParsed",
				"maxSupportedTransactionVersion": 0,
				"commitment":                     "confirmed",
			},
		},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.solRPC, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("solana rpc request failed: %w", err)
	}
	defer resp.Body.Close()

	var rpcResp struct {
		Result *struct {
			Meta struct {
				Err               any `json:"err"`
				PreTokenBalances  []struct {
					Owner         string `json:"owner"`
					Mint          string `json:"mint"`
					UITokenAmount struct {
						UIAmount float64 `json:"uiAmount"`
					} `json:"uiTokenAmount"`
				} `json:"preTokenBalances"`
				PostTokenBalances []struct {
					Owner         string `json:"owner"`
					Mint          string `json:"mint"`
					UITokenAmount struct {
						UIAmount float64 `json:"uiAmount"`
					} `json:"uiTokenAmount"`
				} `json:"postTokenBalances"`
			} `json:"meta"`
			Transaction struct {
				Message struct {
					AccountKeys []struct {
						Pubkey string `json:"pubkey"`
					} `json:"accountKeys"`
				} `json:"message"`
			} `json:"transaction"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rpcResp); err != nil {
		return nil, fmt.Errorf("decode solana rpc response: %w", err)
	}
	if rpcResp.Result == nil {
		return nil, ErrTxNotFound
	}
	if rpcResp.Result.Meta.Err != nil {
		return nil, ErrTxFailed
	}

	// Accepted Solana stablecoin mints: USDT + USDC
	validMints := map[string]bool{
		"Es9vMFrzaCERmJfrF4H2FYD4KCoNkY11McCe8BenwNYB": true, // USDT
		"EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v": true, // USDC
	}

	preMap := make(map[string]float64)
	for _, b := range rpcResp.Result.Meta.PreTokenBalances {
		if b.Owner == chain.Recipient && validMints[b.Mint] {
			preMap[b.Mint] = b.UITokenAmount.UIAmount
		}
	}

	var delta float64
	found := false
	for _, b := range rpcResp.Result.Meta.PostTokenBalances {
		if b.Owner == chain.Recipient && validMints[b.Mint] {
			found = true
			delta += b.UITokenAmount.UIAmount - preMap[b.Mint]
		}
	}

	if !found || delta <= 0 {
		return nil, ErrTxRecipientMismatch
	}
	if delta+0.0001 < expectedAmountUSD*0.995 {
		return nil, fmt.Errorf("%w: got %.4f, expected %.2f", ErrTxAmountTooLow, delta, expectedAmountUSD)
	}

	payer := ""
	if len(rpcResp.Result.Transaction.Message.AccountKeys) > 0 {
		payer = rpcResp.Result.Transaction.Message.AccountKeys[0].Pubkey
	}

	return &VerifiedTransfer{
		Chain:        chain.ID,
		TxHash:       signature,
		PayerAddress: payer,
		AmountUSD:    delta,
		Confirmed:    true,
	}, nil
}

func (s *PaymentService) verifyBitcoinTransaction(ctx context.Context, chain ChainOption, txid string, _ float64) (*VerifiedTransfer, error) {
	endpoint := fmt.Sprintf("%s/tx/%s", s.btcAPI, url.PathEscape(txid))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bitcoin explorer request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadRequest {
		return nil, ErrTxNotFound
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("bitcoin explorer returned HTTP %d", resp.StatusCode)
	}

	var tx struct {
		Status struct {
			Confirmed bool `json:"confirmed"`
		} `json:"status"`
		Vout []struct {
			ScriptPubKeyAddress string `json:"scriptpubkey_address"`
			Value               int64  `json:"value"` // satoshis
		} `json:"vout"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&tx); err != nil {
		return nil, fmt.Errorf("decode bitcoin tx: %w", err)
	}

	var sats int64
	for _, out := range tx.Vout {
		if strings.EqualFold(out.ScriptPubKeyAddress, chain.Recipient) {
			sats += out.Value
		}
	}
	if sats <= 0 {
		return nil, ErrTxRecipientMismatch
	}
	if !tx.Status.Confirmed {
		return nil, ErrTxNotFound
	}

	return &VerifiedTransfer{
		Chain:        chain.ID,
		TxHash:       txid,
		PayerAddress: "btc-utxo",
		AmountUSD:    float64(sats) / 1e8,
		Confirmed:    true,
	}, nil
}

// CreateStripeCheckout creates a real Stripe Checkout Session supporting Apple Pay, Google Pay, and Cards.
func (s *PaymentService) CreateStripeCheckout(ctx context.Context, orderID string, product PaymentProduct) (*StripeCheckoutResult, error) {
	if !s.StripeEnabled() {
		return nil, ErrStripeNotConfigured
	}

	unitAmountCents := int64(math.Round(product.AmountUSD * 100))
	form := url.Values{}
	form.Set("mode", "payment")
	form.Set("payment_method_types[0]", "card")
	form.Set("line_items[0][price_data][currency]", "usd")
	form.Set("line_items[0][price_data][product_data][name]", product.Name)
	form.Set("line_items[0][price_data][product_data][description]", product.Description)
	form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(unitAmountCents, 10))
	form.Set("line_items[0][quantity]", "1")
	form.Set("metadata[order_id]", orderID)
	form.Set("metadata[product_id]", product.ID)
	form.Set("success_url", fmt.Sprintf("%s/?payment=success&order=%s&session_id={CHECKOUT_SESSION_ID}", s.cfg.SiteBaseURL, orderID))
	form.Set("cancel_url", fmt.Sprintf("%s/?payment=cancelled&order=%s", s.cfg.SiteBaseURL, orderID))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.stripeAPI+"/v1/checkout/sessions", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.cfg.StripeSecretKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe checkout request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("stripe error (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("decode stripe session: %w", err)
	}
	if parsed.ID == "" || parsed.URL == "" {
		return nil, errors.New("stripe returned empty session id or url")
	}

	return &StripeCheckoutResult{
		SessionID:   parsed.ID,
		CheckoutURL: parsed.URL,
	}, nil
}

// VerifyStripeSignature validates the Stripe-Signature header using HMAC-SHA256.
func (s *PaymentService) VerifyStripeSignature(payload []byte, sigHeader string, now time.Time) error {
	if s.cfg.StripeWebhookSecret == "" {
		return ErrStripeNotConfigured
	}

	var ts string
	var sigs []string
	for _, part := range strings.Split(sigHeader, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			ts = kv[1]
		case "v1":
			sigs = append(sigs, kv[1])
		}
	}
	if ts == "" || len(sigs) == 0 {
		return ErrInvalidWebhookSig
	}

	tsInt, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrInvalidWebhookSig
	}
	if math.Abs(now.Sub(time.Unix(tsInt, 0)).Seconds()) > 300 {
		return ErrInvalidWebhookSig
	}

	mac := hmac.New(sha256.New, []byte(s.cfg.StripeWebhookSecret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(payload)
	expected := hex.EncodeToString(mac.Sum(nil))

	for _, candidate := range sigs {
		if hmac.Equal([]byte(expected), []byte(strings.ToLower(candidate))) {
			return nil
		}
	}
	return ErrInvalidWebhookSig
}
