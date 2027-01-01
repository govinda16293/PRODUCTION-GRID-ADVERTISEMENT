package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"adplatform/api/internal/policy"
)

// The owner proves control of a domain with a TXT record at this name under it.
const claimHost = "_hoarding."

type site struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Domain        string     `json:"domain"`
	Status        string     `json:"status"`
	ShareBPS      int        `json:"share_bps"`
	OwedPaise     int64      `json:"owed_paise"`
	Block         []string   `json:"block_patterns"`
	BrandMode     string     `json:"brand_mode"`
	MinOrderPaise int64      `json:"min_order_paise"`
	SlotID        string     `json:"slot_id"`
	Views         int64      `json:"views"`
	Clicks        int64      `json:"clicks"`
	EarnedPaise   int64      `json:"earned_paise"`
	PayablePaise  int64      `json:"payable_paise"`
	Held          bool       `json:"held"`
	NewUntil      *time.Time `json:"new_until"` // until then the daily limit for new shops applies
	HTML          string     `json:"html"`
}

type claim struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
	Record string `json:"record"`
	Token  string `json:"token"`
}

func (a *App) snippet(slot string) string {
	return `<div data-ad-slot="` + slot + `"></div>` + "\n" + `<script async src="` + a.cfg.AdServerURL + `/v1/tag.js"></script>`
}

func (a *App) listSites(w http.ResponseWriter, r *http.Request, account string) error {
	rows, err := a.db.Query(r.Context(), `select p.id::text, p.name, p.domain, p.status, p.share_bps, p.balance_paise, p.block_patterns,
		p.brand_mode, p.min_order_paise, coalesce((select id::text from slots where publisher_id = p.id order by id limit 1), ''),
		(select count(*) from impressions i join slots s on s.id = i.slot_id where s.publisher_id = p.id and i.created_at > now() - interval '7 days'),
		(select count(*) from publisher_ledger l where l.publisher_id = p.id and l.kind = 'earning' and l.created_at > now() - interval '7 days'),
		(select coalesce(sum(amount_paise), 0)::bigint from publisher_ledger l where l.publisher_id = p.id and l.kind = 'earning' and l.created_at > now() - interval '7 days'),
		payable_paise(p.id), p.held_at is not null,
		case when not p.checked and p.created_at > now() - interval '30 days' then p.created_at + interval '30 days' end, ''
		from publishers p where p.owner_id = $1 order by p.name`, account)
	if err != nil {
		return err
	}
	sites, err := pgx.CollectRows(rows, pgx.RowToStructByPos[site])
	if err != nil {
		return err
	}
	for i := range sites {
		sites[i].HTML = a.snippet(sites[i].SlotID)
	}
	rows, err = a.db.Query(r.Context(), `select id::text, name, domain, $2 || domain, token from site_claims where account_id = $1 order by created_at`, account, claimHost)
	if err != nil {
		return err
	}
	claims, err := pgx.CollectRows(rows, pgx.RowToStructByPos[claim])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]any{"sites": emptyNotNull(sites), "claims": emptyNotNull(claims)})
}

func (a *App) claimSite(w http.ResponseWriter, r *http.Request, account string) error {
	var in struct {
		Name   string `json:"name"`
		Domain string `json:"domain"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	in.Name, in.Domain = strings.TrimSpace(in.Name), strings.ToLower(strings.TrimSpace(in.Domain))
	if in.Name == "" || len([]rune(in.Name)) > 100 || in.Domain == "localhost" || len(in.Domain) > 240 || !domainPattern.MatchString(in.Domain) {
		return bad("Enter the shop's name and a domain such as shop.example.in")
	}
	token, _ := newToken()
	var c claim
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		// One claim at a time for each account, so the count below is right.
		if _, err := tx.Exec(r.Context(), `select 1 from advertisers where id = $1 for update`, account); err != nil {
			return err
		}
		var open int
		if err := tx.QueryRow(r.Context(), `select count(*) from site_claims where account_id = $1 and domain <> $2`, account, in.Domain).Scan(&open); err != nil {
			return err
		}
		if open >= 20 {
			return bad("Finish or remove some of the websites you already added")
		}
		return tx.QueryRow(r.Context(), `insert into site_claims (account_id, name, domain, token) values ($1, $2, $3, $4)
			on conflict (account_id, domain) do update set name = excluded.name
			returning id::text, name, domain, $5 || domain, token`, account, in.Name, in.Domain, token, claimHost).
			Scan(&c.ID, &c.Name, &c.Domain, &c.Record, &c.Token)
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusCreated, c)
}

func (a *App) dropClaim(w http.ResponseWriter, r *http.Request, account string) error {
	return a.updateOne(w, r, `delete from site_claims where id = $1 and account_id = $2`, r.PathValue("id"), account)
}

// checkClaim looks for the token in DNS and then hands over the website.
func (a *App) checkClaim(w http.ResponseWriter, r *http.Request, account string) error {
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	var name, domain, token string
	err := a.db.QueryRow(r.Context(), `select name, domain, token from site_claims where id = $1 and account_id = $2`, id, account).Scan(&name, &domain, &token)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	// The last dot stops the resolver from trying our own search domains.
	records, err := a.cfg.DNS.LookupTXT(ctx, claimHost+domain+".")
	var none *net.DNSError
	if err != nil && (!errors.As(err, &none) || !none.IsNotFound) {
		return userError{http.StatusBadGateway, "The DNS server did not answer. Try again in a minute."}
	}
	if !slices.Contains(records, token) {
		return userError{http.StatusConflict, "The TXT record is not there yet. DNS changes can take up to an hour to spread."}
	}
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var site string
		err := tx.QueryRow(r.Context(), `insert into publishers (name, domain, owner_id) values ($1, $2, $3)
			on conflict (domain) do update set owner_id = excluded.owner_id where publishers.owner_id is null returning id::text`, name, domain, account).Scan(&site)
		if errors.Is(err, pgx.ErrNoRows) {
			return userError{http.StatusConflict, "Another account already runs this website. Write to us to move it."}
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `insert into slots (publisher_id, name) select $1, 'Payment success page'
			where not exists (select 1 from slots where publisher_id = $1)`, site); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `delete from site_claims where id = $1`, id); err != nil {
			return err
		}
		return a.audit(r, tx, "claim_site", domain, map[string]string{"account": account})
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) saveSite(w http.ResponseWriter, r *http.Request, account string) error {
	var in struct {
		Status        string   `json:"status"`
		Block         []string `json:"block_patterns"`
		BrandMode     string   `json:"brand_mode"`
		MinOrderPaise int64    `json:"min_order_paise"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if (in.Status != "active" && in.Status != "paused") || (in.BrandMode != "open" && in.BrandMode != "chosen") ||
		in.MinOrderPaise < 0 || in.MinOrderPaise > 1_00_00_000_00 {
		return bad("Send status (active or paused), brand_mode (open or chosen) and min_order_paise")
	}
	if _, err := policy.Compile(in.Block); err != nil {
		return bad(err.Error())
	}
	return a.updateOne(w, r, `update publishers set status = $3, block_patterns = $4, brand_mode = $5, min_order_paise = $6
		where id = $1 and owner_id = $2`, r.PathValue("id"), account, in.Status, emptyNotNull(in.Block), in.BrandMode, in.MinOrderPaise)
}

// shopperKey shows the key that the shop's server signs shopper tokens with, or
// replaces it, which ends the old key within seconds.
func (a *App) shopperKey(w http.ResponseWriter, r *http.Request, account string) error {
	var in struct {
		Renew bool `json:"renew"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	var version int
	err := a.db.QueryRow(r.Context(), `update publishers set shopper_key_version = shopper_key_version + $3::int
		where id = $1 and owner_id = $2 returning shopper_key_version`, id, account, btoi(in.Renew)).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	// The database writes ids in small letters, whatever the address said.
	return reply(w, http.StatusOK, map[string]string{"key": shopKey(a.cfg.ShopperSecret, strings.ToLower(id), version)})
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *App) ownSite(ctx context.Context, id, account string) (block []string, mode string, err error) {
	if uuid.Validate(id) != nil {
		return nil, "", errNotFound
	}
	err = a.db.QueryRow(ctx, `select block_patterns, brand_mode from publishers where id = $1 and owner_id = $2`, id, account).Scan(&block, &mode)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNotFound
	}
	return
}

type brand struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Choice string   `json:"choice"` // allow, block or empty
	Ads    []siteAd `json:"ads"`
}

type siteAd struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Reward string `json:"reward"`
	Shows  bool   `json:"shows"`
}

// listBrands shows every brand with a running ad, and whether each ad gets past
// this website's rules.
func (a *App) listBrands(w http.ResponseWriter, r *http.Request, account string) error {
	block, mode, err := a.ownSite(r.Context(), r.PathValue("id"), account)
	if err != nil {
		return err
	}
	blocked, err := policy.Compile(block)
	if err != nil {
		return err
	}
	rows, err := a.db.Query(r.Context(), `select a.id::text, a.company_name, coalesce(b.choice, ''), c.title, c.body, c.landing_url, c.reward_text
		from campaigns c join advertisers a on a.id = c.advertiser_id
		left join publisher_brands b on b.advertiser_id = a.id and b.publisher_id = $1
		where c.status = 'active' and c.review_status = 'approved' order by lower(a.company_name), a.id, c.created_at limit 2000`, r.PathValue("id"))
	if err != nil {
		return err
	}
	out := []brand{}
	var b brand
	var ad siteAd
	var landing string
	_, err = pgx.ForEachRow(rows, []any{&b.ID, &b.Name, &b.Choice, &ad.Title, &ad.Body, &landing, &ad.Reward}, func() error {
		if len(out) == 0 || out[len(out)-1].ID != b.ID {
			out = append(out, brand{ID: b.ID, Name: b.Name, Choice: b.Choice})
		}
		// The same text that the ad server checks.
		copyText := ad.Title + "\n" + ad.Body + "\n" + landing + "\n" + ad.Reward
		ad.Shows = b.Choice != "block" && (mode == "open" || b.Choice == "allow") && policy.Matches(copyText, nil, blocked)
		last := &out[len(out)-1]
		last.Ads = append(last.Ads, ad)
		return nil
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, out)
}

func (a *App) chooseBrand(w http.ResponseWriter, r *http.Request, account string) error {
	var in struct {
		Choice string `json:"choice"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if _, _, err := a.ownSite(r.Context(), r.PathValue("id"), account); err != nil {
		return err
	}
	if uuid.Validate(r.PathValue("brand")) != nil {
		return errNotFound
	}
	sql, args := `insert into publisher_brands select $1, id, $3 from advertisers where id = $2
		on conflict (publisher_id, advertiser_id) do update set choice = excluded.choice`, []any{r.PathValue("id"), r.PathValue("brand"), in.Choice}
	switch in.Choice {
	case "allow", "block":
	case "":
		sql, args = `delete from publisher_brands where publisher_id = $1 and advertiser_id = $2`, args[:2]
	default:
		return bad("Choice must be allow, block or empty")
	}
	if _, err := a.db.Exec(r.Context(), sql, args...); err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// siteOrders lists which ad each order showed.
func (a *App) siteOrders(w http.ResponseWriter, r *http.Request, account string) error {
	if _, _, err := a.ownSite(r.Context(), r.PathValue("id"), account); err != nil {
		return err
	}
	type line struct {
		Order       string    `json:"order"`
		Brand       string    `json:"brand"`
		Title       string    `json:"title"`
		Clicked     bool      `json:"clicked"`
		EarnedPaise int64     `json:"earned_paise"`
		At          time.Time `json:"at"`
	}
	rows, err := a.db.Query(r.Context(), `select i.order_ref, a.company_name, c.title, k.impression_id is not null and k.reason <> 'bot',
		coalesce(l.amount_paise, 0), i.created_at
		from slots s join impressions i on i.slot_id = s.id join campaigns c on c.id = i.campaign_id join advertisers a on a.id = c.advertiser_id
		left join clicks k on k.impression_id = i.id
		left join publisher_ledger l on l.kind = 'earning' and l.ref = i.id::text
		where s.publisher_id = $1 and i.order_ref is not null and ($2 = '' or i.order_ref = $2)
		order by i.created_at desc limit 50`, r.PathValue("id"), r.URL.Query().Get("order"))
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}
