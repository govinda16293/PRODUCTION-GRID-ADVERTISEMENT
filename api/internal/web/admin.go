package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"adplatform/api/internal/policy"
)

// audit writes down who changed what, in the same transaction as the change.
func (a *App) audit(r *http.Request, tx pgx.Tx, action, target string, detail any) error {
	b, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(r.Context(), `insert into audit_log (who, action, target, detail, ip) values ($1, $2, $3, $4, $5)`, who(r), action, target, b, a.clientIP(r))
	return err
}

func (a *App) pendingReviews(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.Query(r.Context(), `select `+campaignColumns+`where c.review_status = 'pending' order by c.created_at limit 100`)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, scanCampaign)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}

// reviewCampaign takes back the copy that the admin saw. If the advertiser
// edited the ad in the meantime, the decision does not apply to the new copy.
func (a *App) reviewCampaign(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Decision   string `json:"decision"`
		Note       string `json:"note"`
		Title      string `json:"title"`
		Body       string `json:"body"`
		ImageURL   string `json:"image_url"`
		LandingURL string `json:"landing_url"`
		RewardText string `json:"reward_text"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if in.Decision != policy.Approved && in.Decision != policy.Rejected {
		return bad("Decision must be approved or rejected")
	}
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	notes := []string{}
	if in.Note != "" {
		notes = append(notes, in.Note)
	}
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update campaigns set review_status = $1, review_notes = $2
			where id = $3 and (title, body, coalesce(image_url, ''), landing_url, reward_text) = ($4, $5, $6, $7, $8)`,
			in.Decision, notes, id, in.Title, in.Body, in.ImageURL, in.LandingURL, in.RewardText)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return userError{http.StatusConflict, "This ad was edited or removed since you opened it. Refresh and look again."}
		}
		return a.audit(r, tx, "review", id, in)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// adminRules loads the regex rules. A rule that no longer compiles is an error,
// so an ad is never approved by skipping a check.
func (a *App) adminRules(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]policy.Rule, error) {
	rows, err := q.Query(ctx, `select field, pattern, result, note from review_rules order by created_at`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (policy.Rule, error) {
		var field, pattern, result, note string
		if err := row.Scan(&field, &pattern, &result, &note); err != nil {
			return policy.Rule{}, err
		}
		return policy.NewRule(field, pattern, result, note)
	})
}

type reviewRule struct {
	ID      string `json:"id"`
	Field   string `json:"field"`
	Pattern string `json:"pattern"`
	Result  string `json:"result"`
	Note    string `json:"note"`
}

func (a *App) listRules(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.Query(r.Context(), `select id::text, field, pattern, result, note from review_rules order by created_at desc`)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reviewRule])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}

// addRule saves a rule and applies it to ads that are approved now. With
// dry_run it only lists the ads that the rule would stop.
func (a *App) addRule(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		reviewRule
		DryRun bool `json:"dry_run"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	in.Note = strings.TrimSpace(in.Note)
	if (in.Field != "copy" && in.Field != "landing") || (in.Result != policy.Pending && in.Result != policy.Rejected) ||
		in.Note == "" || len([]rune(in.Note)) > 200 {
		return bad("Send field (copy or landing), pattern, result (pending or rejected) and a note for the advertiser")
	}
	rule, err := policy.NewRule(in.Field, in.Pattern, in.Result, in.Note)
	if err != nil {
		return bad(err.Error())
	}
	type hit struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	hits := []hit{}
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if !in.DryRun {
			// Saving a campaign takes the same lock shared, so no ad slips in between.
			if _, err := tx.Exec(r.Context(), `select pg_advisory_xact_lock($1)`, rulesLock); err != nil {
				return err
			}
			if _, err := tx.Exec(r.Context(), `insert into review_rules (field, pattern, result, note) values ($1, $2, $3, $4)`,
				in.Field, in.Pattern, in.Result, in.Note); err != nil {
				return err
			}
		}
		rows, err := tx.Query(r.Context(), `select id::text, title, body || E'\n' || reward_text, landing_url from campaigns where review_status = 'approved'`)
		if err != nil {
			return err
		}
		var c struct{ id, title, body, landing string }
		ids := []string{}
		if _, err := pgx.ForEachRow(rows, []any{&c.id, &c.title, &c.body, &c.landing}, func() error {
			_, notes := policy.Review(c.title, c.body, c.landing, []policy.Rule{rule})
			for _, n := range notes {
				if n == in.Note {
					hits, ids = append(hits, hit{c.id, c.title}), append(ids, c.id)
					break
				}
			}
			return nil
		}); err != nil || in.DryRun {
			return err
		}
		if _, err := tx.Exec(r.Context(), `update campaigns set review_status = $1, review_notes = $2 where id = any($3::uuid[])`,
			in.Result, []string{in.Note}, ids); err != nil {
			return err
		}
		return a.audit(r, tx, "add_rule", in.Pattern, map[string]any{"rule": in.reviewRule, "stopped": ids})
	})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return userError{http.StatusConflict, "This pattern is already a rule"}
	}
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]any{"saved": !in.DryRun, "ads": hits})
}

func (a *App) deleteRule(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var pattern string
		err := tx.QueryRow(r.Context(), `delete from review_rules where id = $1 returning pattern`, id).Scan(&pattern)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		return a.audit(r, tx, "delete_rule", pattern, map[string]string{"id": id})
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

var domainPattern = regexp.MustCompile(`^(?:localhost|(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63})$`)

// createPublisher adds a website, or another ad space on one that exists.
func (a *App) createPublisher(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name       string   `json:"name"`
		Domain     string   `json:"domain"`
		Slot       string   `json:"slot"`
		FloorPaise int64    `json:"floor_paise"`
		ShareBPS   *int     `json:"share_bps"`
		Block      []string `json:"block_patterns"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	in.Domain = strings.ToLower(strings.TrimSpace(in.Domain))
	share := 7000
	if in.ShareBPS != nil {
		share = *in.ShareBPS
	}
	if in.Name == "" || in.Slot == "" || !domainPattern.MatchString(in.Domain) || in.FloorPaise < 1 || share < 0 || share > 10000 {
		return bad("Send name, slot, floor_paise, a domain such as news.example.in, and share_bps from 0 to 10000")
	}
	if _, err := policy.Compile(in.Block); err != nil {
		return bad(err.Error())
	}
	var slot string
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `with p as (insert into publishers (name, domain, share_bps, block_patterns) values ($1, $2, $5, $6)
			on conflict (domain) do update set name = excluded.name, share_bps = excluded.share_bps, block_patterns = excluded.block_patterns returning id)
			insert into slots (publisher_id, name, floor_paise) select id, $3, $4 from p returning id::text`,
			in.Name, in.Domain, in.Slot, in.FloorPaise, share, emptyNotNull(in.Block)).Scan(&slot); err != nil {
			return err
		}
		return a.audit(r, tx, "save_publisher", in.Domain, in)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusCreated, map[string]string{
		"slot_id": slot,
		"html":    a.snippet(slot),
	})
}

func (a *App) listPublishers(w http.ResponseWriter, r *http.Request) error {
	type publisher struct {
		ID         string     `json:"id"`
		Name       string     `json:"name"`
		Domain     string     `json:"domain"`
		ShareBPS   int        `json:"share_bps"`
		OwedPaise  int64      `json:"owed_paise"`
		PaidPaise  int64      `json:"paid_paise"`
		LastPayout *time.Time `json:"last_payout_at"`
		Block      []string   `json:"block_patterns"`
		Checked    bool       `json:"checked"`
		Payable    int64      `json:"payable_paise"`
		Held       bool       `json:"held"`
		HeldReason string     `json:"held_reason"`
	}
	rows, err := a.db.Query(r.Context(), `select p.id::text, p.name, p.domain, p.share_bps, p.balance_paise,
		coalesce(-sum(l.amount_paise), 0)::bigint, max(l.created_at), p.block_patterns, p.checked,
		payable_paise(p.id), p.held_at is not null, p.held_reason
		from publishers p left join publisher_ledger l on l.publisher_id = p.id and l.kind = 'payout'
		group by p.id order by p.held_at, p.balance_paise desc limit 500`)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[publisher])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}

var payoutRef = regexp.MustCompile(`^[A-Za-z0-9_/-]{6,60}$`)

func (a *App) recordPayout(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AmountPaise int64  `json:"amount_paise"`
		Reference   string `json:"reference"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	if in.AmountPaise <= 0 || !payoutRef.MatchString(in.Reference) {
		return bad("Send the amount and the bank's reference number (UTR) of the transfer")
	}
	var result string
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `select record_payout($1, $2, $3)`, id, in.AmountPaise, in.Reference).Scan(&result); err != nil {
			return err
		}
		if result != "recorded" {
			return nil
		}
		return a.audit(r, tx, "payout", id, in)
	})
	if err != nil {
		return err
	}
	switch result {
	case "unknown_publisher":
		return errNotFound
	case "more_than_payable":
		return bad("That is more than can be paid now. Earnings wait seven days, and nothing is paid while a website is on hold")
	case "already_recorded":
		return userError{http.StatusConflict, "A payout with this reference is already recorded"}
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// checkPublisher notes that an admin looked at a shop and trusts it. It then uses,
// and adds to, shoppers' history from other checked shops. A shop's signature proves who sent a shopper's id, not that the
// shopper agreed, so a person has to look at the shop first.
func (a *App) checkPublisher(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Checked bool `json:"checked"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update publishers set checked = $2 where id = $1`, id, in.Checked)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errNotFound
		}
		return a.audit(r, tx, "check_site", id, in)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// holdPublisher stops ads and payouts for a website, or starts them again.
func (a *App) holdPublisher(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Held   bool   `json:"held"`
		Reason string `json:"reason"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len([]rune(in.Reason)) > 300 || (in.Held && in.Reason == "") {
		return bad("Say why, in up to 300 characters")
	}
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update publishers set held_at = case when $2 then now() end, held_reason = case when $2 then $3 else '' end,
			released_at = case when $2 then released_at else now() end where id = $1 and (held_at is not null) <> $2`, id, in.Held, in.Reason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return userError{http.StatusConflict, "That changed in the meantime. Refresh and look again."}
		}
		return a.audit(r, tx, "hold_site", id, in)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// reverseClicks gives brands their money back for a held website's clicks of the
// last seven days.
func (a *App) reverseClicks(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	var clicks, paise int64
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var held bool
		err := tx.QueryRow(r.Context(), `select held_at is not null from publishers where id = $1`, id).Scan(&held)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		if !held {
			return userError{http.StatusConflict, "Put the website on hold first"}
		}
		if err := tx.QueryRow(r.Context(), `select clicks, paise from reverse_clicks($1)`, id).Scan(&clicks, &paise); err != nil {
			return err
		}
		return a.audit(r, tx, "reverse_clicks", id, map[string]int64{"clicks": clicks, "paise": paise})
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]int64{"clicks": clicks, "paise": paise})
}

// forgetShopper is for a shopper who asks for their data to be deleted, or who
// no longer agrees to recommendations. The audit log does not say who it was.
func (a *App) forgetShopper(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Shopper string `json:"shopper"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if !shopperPattern.MatchString(in.Shopper) {
		return bad("Send shopper: the SHA-256 of the phone number, such as +919876543210, in small hex letters")
	}
	var views int64
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `select forget_shopper($1)`, hashShopper(a.cfg.ShopperSecret, in.Shopper)).Scan(&views); err != nil {
			return err
		}
		return a.audit(r, tx, "forget_shopper", "", map[string]int64{"views": views})
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]int64{"views": views})
}
