package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"adplatform/api/internal/gst"
	"adplatform/api/internal/razorpay"
)

const (
	minTopup = 100_00    // ₹100
	maxTopup = 500000_00 // ₹5,00,000
)

func (a *App) createOrder(w http.ResponseWriter, r *http.Request, advertiser string) error {
	var in struct {
		AmountPaise int64 `json:"amount_paise"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if in.AmountPaise < minTopup || in.AmountPaise > maxTopup {
		return bad("Add between ₹100 and ₹5,00,000 at a time")
	}
	// GST is added on top, so the wallet gets the full amount that was asked for.
	var tax gst.Tax
	buyer, err := a.billing(r.Context(), advertiser)
	if err != nil {
		return err
	}
	if a.cfg.Seller == nil {
		buyer = nil
	} else if buyer == nil {
		return bad("Fill in your billing details first. They go on your GST documents.")
	} else {
		tax = gst.On(in.AmountPaise, a.cfg.Seller.StateCode, buyer.StateCode)
	}
	total := in.AmountPaise + tax.Total()
	order, err := a.rzp.CreateOrder(r.Context(), total, uuid.NewString())
	if err != nil {
		slog.Error("create order", "error", err)
		return userError{http.StatusBadGateway, "Razorpay did not accept the request. No money has moved. Try again."}
	}
	// The browser learns the order id only after it is stored, so it can never
	// pay for an order that has no wallet behind it.
	if _, err := a.db.Exec(r.Context(), `insert into topups (order_id, advertiser_id, amount_paise, cgst_paise, sgst_paise, igst_paise, seller, buyer)
		values ($1, $2, $3, $4, $5, $6, $7, $8)`,
		order.ID, advertiser, total, tax.CGST, tax.SGST, tax.IGST, a.cfg.Seller, buyer); err != nil {
		return err
	}
	return reply(w, http.StatusCreated, map[string]any{
		"order_id": order.ID, "amount_paise": total, "wallet_paise": in.AmountPaise, "currency": "INR", "key_id": a.rzp.KeyID,
	})
}

func (a *App) verifyPayment(w http.ResponseWriter, r *http.Request, advertiser string) error {
	var in struct {
		OrderID   string `json:"order_id"`
		PaymentID string `json:"payment_id"`
		Signature string `json:"signature"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	var owned bool
	if err := a.db.QueryRow(r.Context(), `select exists (select 1 from topups where order_id = $1 and advertiser_id = $2)`,
		in.OrderID, advertiser).Scan(&owned); err != nil {
		return err
	}
	if !owned {
		return errNotFound
	}
	if !a.rzp.ValidCheckout(in.OrderID, in.PaymentID, in.Signature) {
		return bad("The payment signature does not match")
	}
	// The signature proves the payment is real, not that it was captured.
	p, err := a.rzp.Payment(r.Context(), in.PaymentID)
	if err != nil {
		slog.Warn("fetch payment", "payment", in.PaymentID, "error", err)
	}
	if err != nil || p.Status != "captured" {
		return reply(w, http.StatusAccepted, map[string]string{"status": "pending"})
	}
	if p.OrderID != in.OrderID {
		return bad("The payment belongs to another order")
	}
	if err := credit(r.Context(), a.db, p); err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]string{"status": "credited"})
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// credit adds a captured payment to its wallet. Repeating it is harmless.
func credit(ctx context.Context, q querier, p razorpay.Payment) error {
	if p.Currency != "INR" {
		return fmt.Errorf("payment %s is in %q, not INR", p.ID, p.Currency)
	}
	var result string
	if err := q.QueryRow(ctx, `select credit_topup($1, $2, $3)`, p.OrderID, p.ID, p.Amount).Scan(&result); err != nil {
		return err
	}
	credits.WithLabelValues(result).Inc()
	switch result {
	case "credited":
		slog.Info("wallet credited", "order", p.OrderID, "payment", p.ID, "paise", p.Amount)
	case "amount_mismatch", "other_payment":
		slog.Error("payment needs a person to look at it", "result", result, "order", p.OrderID, "payment", p.ID, "paise", p.Amount)
	}
	return nil
}

var eventID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

func (a *App) webhook(w http.ResponseWriter, r *http.Request) error {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return bad("Could not read the body")
	}
	if !razorpay.ValidWebhook(a.cfg.WebhookSecret, body, r.Header.Get("X-Razorpay-Signature")) {
		return userError{http.StatusUnauthorized, "Bad signature"}
	}
	var e struct {
		Event   string `json:"event"`
		Payload struct {
			Payment struct {
				Entity razorpay.Payment `json:"entity"`
			} `json:"payment"`
			Refund struct {
				Entity struct {
					ID        string `json:"id"`
					PaymentID string `json:"payment_id"`
					Amount    int64  `json:"amount"`
				} `json:"entity"`
			} `json:"refund"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return bad("Not a Razorpay event")
	}
	id := r.Header.Get("X-Razorpay-Event-Id")
	if !eventID.MatchString(id) {
		return bad("Missing event id")
	}

	pay, refund := e.Payload.Payment.Entity, e.Payload.Refund.Entity
	// A refund can overtake its own payment, so look up which order it was for.
	var refunded razorpay.Payment
	if e.Event == "refund.processed" {
		if !razorpay.RefundID.MatchString(refund.ID) || refund.Amount <= 0 {
			return bad("Not a Razorpay refund")
		}
		var known bool
		if err := a.db.QueryRow(r.Context(), `select exists (select 1 from topups where payment_id = $1)`, refund.PaymentID).Scan(&known); err != nil {
			return err
		}
		if !known {
			if refunded, err = a.rzp.Payment(r.Context(), refund.PaymentID); err != nil {
				return err // Razorpay sends the event again
			}
		}
	}

	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `insert into webhook_events (event_id, event) values ($1, $2) on conflict do nothing`, id, e.Event)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		switch e.Event {
		case "payment.captured", "order.paid":
			if pay.Status != "captured" || pay.OrderID == "" {
				return nil
			}
			return credit(r.Context(), tx, pay)
		case "refund.processed":
			if refunded.OrderID != "" {
				if err := credit(r.Context(), tx, refunded); err != nil {
					return err
				}
			}
			var result string
			if err := tx.QueryRow(r.Context(), `select debit_refund($1, $2, $3)`, refund.ID, refund.PaymentID, refund.Amount).Scan(&result); err != nil {
				return err
			}
			refunds.WithLabelValues(result).Inc()
			slog.Info("refund", "result", result, "refund", refund.ID, "payment", refund.PaymentID, "paise", refund.Amount)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) ledger(w http.ResponseWriter, r *http.Request, advertiser string) error {
	type entry struct {
		Kind        string    `json:"kind"`
		AmountPaise int64     `json:"amount_paise"`
		Ref         string    `json:"ref"`
		CreatedAt   time.Time `json:"created_at"`
	}
	rows, err := a.db.Query(r.Context(), `select kind, amount_paise, ref, created_at from ledger
		where advertiser_id = $1 order by id desc limit 50`, advertiser)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[entry])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}

// reconcile asks Razorpay about top-ups that neither the browser nor a webhook
// has confirmed, waiting longer each time, for about a day and a half.
func (a *App) reconcile(ctx context.Context) error {
	rows, err := a.db.Query(ctx, `update topups set checks = checks + 1,
		next_check_at = now() + interval '2 minutes' * power(2, checks)
		where order_id in (select order_id from topups where status = 'created' and checks < 11
			and next_check_at <= now() order by next_check_at limit 20 for update skip locked)
		returning order_id`)
	if err != nil {
		return err
	}
	orders, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var failed []string
	for _, order := range orders {
		payments, err := a.rzp.OrderPayments(ctx, order)
		if err != nil {
			slog.Warn("reconcile order", "order", order, "error", err)
			failed = append(failed, order)
			continue
		}
		for _, p := range payments {
			if p.Status == "captured" && p.OrderID == order {
				if err := credit(ctx, a.db, p); err != nil {
					return err
				}
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not check %d orders: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

func emptyNotNull[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
