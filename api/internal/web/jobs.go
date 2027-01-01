package web

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// Run does background work until ctx ends. Several copies of the API can run
// at once: each job claims its rows or can safely be repeated.
func (a *App) Run(ctx context.Context) {
	go every(ctx, "mail", 5*time.Second, a.sendMail)
	go every(ctx, "invoices", time.Hour, a.issueInvoices)
	go every(ctx, "cleanup", time.Hour, a.cleanUp)
	go every(ctx, "checks", time.Minute, a.checkBooks)
	go every(ctx, "fraud", 5*time.Minute, a.holdStrangeSites)
	every(ctx, "reconcile", 30*time.Second, a.reconcile)
}

func every(ctx context.Context, name string, gap time.Duration, job func(context.Context) error) {
	t := time.NewTicker(gap)
	defer t.Stop()
	for {
		if err := job(ctx); err != nil && !errors.Is(err, context.Canceled) {
			jobFailures.WithLabelValues(name).Inc()
			slog.Error("job failed", "job", name, "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// holdStrangeSites stops ads and payouts for shops with far too many clicks, and
// tells their owners. The rule is in 007_fraud_guard.sql.
func (a *App) holdStrangeSites(ctx context.Context) error {
	return pgx.BeginFunc(ctx, a.db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `with h as (select * from hold_strange_sites()),
			mail as (insert into outbox (recipient, subject, body) select a.email, 'Ads on ' || h.domain || ' are on hold',
				'The ads on ' || h.domain || ' got far more clicks than usual, so they are on hold until we have looked at it. '
				|| 'Until then no ads show there and nothing is paid out. If you know why, answer this email.'
				from h join advertisers a on a.id = h.owner_id)
			select domain, reason from h`)
		if err != nil {
			return err
		}
		var domain, reason string
		_, err = pgx.ForEachRow(rows, []any{&domain, &reason}, func() error {
			slog.Warn("website held", "domain", domain, "reason", reason)
			return nil
		})
		return err
	})
}

// sendMail claims a message by moving its next try forward, so a crash while
// sending delays it instead of losing it. It gives up after about two days.
func (a *App) sendMail(ctx context.Context) error {
	for {
		var m struct {
			id             int64
			to, subj, text string
		}
		err := a.db.QueryRow(ctx, `update outbox set tries = tries + 1, next_try_at = now() + interval '1 minute' * power(2, tries)
			where id = (select id from outbox where next_try_at <= now() and tries < 12 order by next_try_at limit 1 for update skip locked)
			returning id, recipient, subject, body`).Scan(&m.id, &m.to, &m.subj, &m.text)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := a.mail.Send(m.to, m.subj, m.text); err != nil {
			return err
		}
		if _, err := a.db.Exec(ctx, `delete from outbox where id = $1`, m.id); err != nil {
			return err
		}
	}
}

func (a *App) issueInvoices(ctx context.Context) error {
	if a.cfg.Seller == nil {
		return nil
	}
	var n int
	if err := a.db.QueryRow(ctx, `select issue_invoices($1)`, *a.cfg.Seller).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		slog.Info("invoices issued", "count", n)
	}
	return nil
}

// cleanUp removes what is no longer needed. The ledger and tax documents stay.
func (a *App) cleanUp(ctx context.Context) error {
	for _, sql := range []string{
		`delete from sessions where expires_at < now()`,
		`delete from email_tokens where expires_at < now()`,
		`delete from outbox where tries >= 12 and next_try_at < now()`,
		`delete from site_claims where created_at < now() - interval '30 days'`,
		`delete from lift_people where first_at < now() - interval '180 days'`,
		`delete from conversions where created_at < now() - interval '180 days'`,
		`delete from forgotten_shoppers where forgotten_at < now() - interval '1 day'`,
		`delete from images i where used_at < now() - interval '1 day' and not exists (select 1 from campaigns c where right(c.image_url, 64) = i.id)`,
		`delete from webhook_events where received_at < now() - interval '90 days'`,
	} {
		if _, err := a.db.Exec(ctx, sql); err != nil {
			return err
		}
	}
	// Reports reach back 90 days. Small batches keep locks short.
	for {
		var n int
		err := a.db.QueryRow(ctx, `with old as (select id from impressions where created_at < now() - interval '100 days' limit 5000),
			k as (delete from clicks where impression_id in (select id from old))
			select count(*) from old`).Scan(&n)
		if err != nil || n == 0 {
			return err
		}
		if _, err := a.db.Exec(ctx, `delete from impressions where id in (select id from impressions i
			where created_at < now() - interval '100 days' and not exists (select 1 from clicks where impression_id = i.id) limit 5000)`); err != nil {
			return err
		}
	}
}

func (a *App) checkBooks(ctx context.Context) error {
	var wrong, waiting, held float64
	if err := a.db.QueryRow(ctx, `select
		(select count(*) from advertisers a where balance_paise <> (select coalesce(sum(amount_paise), 0) from ledger where advertiser_id = a.id)) +
		(select count(*) from publishers p where balance_paise <> (select coalesce(sum(amount_paise), 0) from publisher_ledger where publisher_id = p.id)),
		(select count(*) from outbox), (select count(*) from publishers where held_at is not null)`).Scan(&wrong, &waiting, &held); err != nil {
		return err
	}
	walletMismatch.Set(wrong)
	mailWaiting.Set(waiting)
	sitesHeld.Set(held)
	if wrong > 0 {
		slog.Error("wallets do not match the ledger", "count", wrong)
	}
	return nil
}
