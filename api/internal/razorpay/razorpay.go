// Package razorpay is a small client for the parts of Razorpay's API that
// wallet top-ups need: orders, payments and signature checks.
package razorpay

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.razorpay.com"

// IDs are put into request paths, so their shape is checked first.
var (
	OrderID   = regexp.MustCompile(`^order_[A-Za-z0-9]{1,40}$`)
	PaymentID = regexp.MustCompile(`^pay_[A-Za-z0-9]{1,40}$`)
	RefundID  = regexp.MustCompile(`^rfnd_[A-Za-z0-9]{1,40}$`)
)

type Client struct {
	BaseURL   string
	KeyID     string
	KeySecret string
	http      *http.Client
}

func New(baseURL, keyID, keySecret string) *Client {
	return &Client{strings.TrimRight(baseURL, "/"), keyID, keySecret, &http.Client{Timeout: 15 * time.Second}}
}

type Order struct {
	ID       string `json:"id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type Payment struct {
	ID       string `json:"id"`
	OrderID  string `json:"order_id"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Status   string `json:"status"`
	Captured bool   `json:"captured"`
}

func (c *Client) CreateOrder(ctx context.Context, amountPaise int64, receipt string) (Order, error) {
	var o Order
	err := c.do(ctx, http.MethodPost, "/v1/orders", map[string]any{
		"amount": amountPaise, "currency": "INR", "receipt": receipt,
	}, &o)
	if err == nil && !OrderID.MatchString(o.ID) {
		err = fmt.Errorf("razorpay: unexpected order id %q", o.ID)
	}
	return o, err
}

func (c *Client) Payment(ctx context.Context, id string) (Payment, error) {
	var p Payment
	if !PaymentID.MatchString(id) {
		return p, fmt.Errorf("razorpay: bad payment id")
	}
	return p, c.do(ctx, http.MethodGet, "/v1/payments/"+id, nil, &p)
}

func (c *Client) OrderPayments(ctx context.Context, orderID string) ([]Payment, error) {
	if !OrderID.MatchString(orderID) {
		return nil, fmt.Errorf("razorpay: bad order id")
	}
	var out struct {
		Items []Payment `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/orders/"+orderID+"/payments", nil, &out)
	return out.Items, err
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.KeyID, c.KeySecret)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		var e struct {
			Error struct {
				Code        string `json:"code"`
				Description string `json:"description"`
			} `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		return fmt.Errorf("razorpay: %s %s: HTTP %d %s: %s", method, path, res.StatusCode, e.Error.Code, e.Error.Description)
	}
	return json.Unmarshal(b, out)
}

// Sign returns the hex HMAC-SHA256 that Razorpay uses for both signatures.
func Sign(secret string, message []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(message)
	return hex.EncodeToString(m.Sum(nil))
}

// ValidCheckout checks what Checkout handed to the browser after a payment.
func (c *Client) ValidCheckout(orderID, paymentID, signature string) bool {
	return hmac.Equal([]byte(Sign(c.KeySecret, []byte(orderID+"|"+paymentID))), []byte(signature))
}

// ValidWebhook checks a webhook. body must be the raw, unparsed request body.
func ValidWebhook(secret string, body []byte, signature string) bool {
	return hmac.Equal([]byte(Sign(secret, body)), []byte(signature))
}
