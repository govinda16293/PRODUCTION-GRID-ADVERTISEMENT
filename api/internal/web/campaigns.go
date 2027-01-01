package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"adplatform/api/internal/policy"
)

type campaignInput struct {
	Name             string   `json:"name"`
	Title            string   `json:"title"`
	Body             string   `json:"body"`
	ImageURL         string   `json:"image_url"`
	LandingURL       string   `json:"landing_url"`
	BidPaise         int64    `json:"bid_paise"`
	DailyBudgetPaise int64    `json:"daily_budget_paise"`
	Include          []string `json:"include_url_patterns"`
	Exclude          []string `json:"exclude_url_patterns"`
	Device           string   `json:"device"`
	FrequencyCap     *int     `json:"frequency_cap"` // views a day for one shopper, 0 for no cap
	Pacing           string   `json:"pacing"`
	HoldoutPct       int      `json:"holdout_pct"`
	RewardText       string   `json:"reward_text"`
	RewardSharedCode string   `json:"reward_shared_code"`
}

func (c *campaignInput) check() error {
	for _, s := range []*string{&c.Name, &c.Title, &c.Body, &c.ImageURL, &c.LandingURL, &c.RewardText, &c.RewardSharedCode} {
		*s = strings.TrimSpace(*s)
	}
	if c.Device == "" {
		c.Device = "any"
	}
	if c.Pacing == "" {
		c.Pacing = "even"
	}
	if c.FrequencyCap == nil {
		three := 3
		c.FrequencyCap = &three
	}
	c.Include, c.Exclude = emptyNotNull(c.Include), emptyNotNull(c.Exclude)
	size := func(s string) int { return len([]rune(s)) }
	switch {
	case c.Name == "" || size(c.Name) > 80:
		return bad("Enter a campaign name of up to 80 characters")
	case c.Title == "" || size(c.Title) > 60:
		return bad("Enter a headline of up to 60 characters")
	case c.Body == "" || size(c.Body) > 140:
		return bad("Enter ad text of up to 140 characters")
	case !httpsURL(c.LandingURL):
		return bad("The landing page must be a full https:// address")
	case c.BidPaise < 100 || c.BidPaise > 10000_00:
		return bad("Bid between ₹1 and ₹10,000 per click")
	case c.DailyBudgetPaise < c.BidPaise || c.DailyBudgetPaise > 1_00_00_000_00:
		return bad("The daily budget must cover at least one click and be at most ₹1,00,00,000")
	case c.Device != "any" && c.Device != "mobile" && c.Device != "desktop":
		return bad("Device must be any, mobile or desktop")
	case *c.FrequencyCap < 0 || *c.FrequencyCap > 50:
		return bad("One shopper can see the ad 1 to 50 times a day, or 0 for no limit")
	case c.Pacing != "even" && c.Pacing != "asap":
		return bad("Pacing must be even or asap")
	case c.HoldoutPct < 0 || c.HoldoutPct > 50:
		return bad("Hold the ad back from 0 to 50 percent of shoppers")
	case size(c.RewardText) > 60:
		return bad("Describe the reward in up to 60 characters")
	case size(c.RewardSharedCode) > 40:
		return bad("A reward code can have up to 40 characters")
	case c.RewardText == "" && c.RewardSharedCode != "":
		return bad("Say what the reward code is for")
	}
	for _, list := range [][]string{c.Include, c.Exclude} {
		if _, err := policy.Compile(list); err != nil {
			return bad(err.Error())
		}
	}
	return nil
}

func httpsURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && strings.Contains(u.Hostname(), ".") && u.User == nil &&
		strings.HasPrefix(s, "https://") && len(s) <= 2000
}

type campaign struct {
	ID string `json:"id"`
	campaignInput
	Status          string   `json:"status"`
	ReviewStatus    string   `json:"review_status"`
	ReviewNotes     []string `json:"review_notes"`
	SpentTodayPaise int64    `json:"spent_today_paise"`
	CodesLeft       int64    `json:"codes_left"`
	CodesClaimed    int64    `json:"codes_claimed"`
}

const campaignColumns = `c.id::text, c.name, c.title, c.body, coalesce(c.image_url, ''), c.landing_url, c.bid_paise,
	c.daily_budget_paise, c.include_url_patterns, c.exclude_url_patterns, c.device, c.status, c.review_status,
	c.review_notes, coalesce(d.spent_paise, 0),
	c.frequency_cap, c.pacing, c.holdout_pct, c.reward_text, c.reward_shared_code,
	(select count(*) from reward_codes w where w.campaign_id = c.id and w.person is null),
	(select count(*) from reward_codes w where w.campaign_id = c.id and w.person is not null)
	from campaigns c left join daily_spend d on d.campaign_id = c.id and d.day = (now() at time zone 'Asia/Kolkata')::date `

func scanCampaign(row pgx.CollectableRow) (c campaign, err error) {
	err = row.Scan(&c.ID, &c.Name, &c.Title, &c.Body, &c.ImageURL, &c.LandingURL, &c.BidPaise, &c.DailyBudgetPaise,
		&c.Include, &c.Exclude, &c.Device, &c.Status, &c.ReviewStatus, &c.ReviewNotes, &c.SpentTodayPaise,
		&c.FrequencyCap, &c.Pacing, &c.HoldoutPct, &c.RewardText, &c.RewardSharedCode, &c.CodesLeft, &c.CodesClaimed)
	return
}

func (a *App) listCampaigns(w http.ResponseWriter, r *http.Request, advertiser string) error {
	rows, err := a.db.Query(r.Context(), `select `+campaignColumns+`where c.advertiser_id = $1 order by c.created_at desc`, advertiser)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, scanCampaign)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}

// Held while review rules change, so that no ad is checked against an old list.
const rulesLock = 727274003

// saveCampaign creates or edits. An edit is reviewed again, so approved copy
// cannot be swapped for something else, unless the copy did not change.
func (a *App) saveCampaign(w http.ResponseWriter, r *http.Request, advertiser string) error {
	var in campaignInput
	if err := read(r, &in); err != nil {
		return err
	}
	if err := in.check(); err != nil {
		return err
	}
	id, status := r.PathValue("id"), http.StatusOK
	if id == "" {
		status = http.StatusCreated
	} else if uuid.Validate(id) != nil {
		return errNotFound
	}
	var c campaign
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `select pg_advisory_xact_lock_shared($1)`, rulesLock); err != nil {
			return err
		}
		rules, err := a.adminRules(r.Context(), tx)
		if err != nil {
			return err
		}
		if in.ImageURL != "" {
			// The new time keeps the clean-up from removing it before the ad is saved.
			err := tx.QueryRow(r.Context(), `update images set used_at = now() where $1 || id = $2 returning id`, a.imageURL(""), in.ImageURL).Scan(new(string))
			if errors.Is(err, pgx.ErrNoRows) {
				return bad("Upload the image first")
			}
			if err != nil {
				return err
			}
		}
		review, notes := policy.Review(in.Title, in.Body+"\n"+in.RewardText, in.LandingURL, rules)
		if in.ImageURL != "" && review != policy.Rejected {
			// No pattern can read a picture.
			review, notes = policy.Pending, append(notes, "Has an image, so a person looks at it")
		}
		args := []any{advertiser, in.Name, in.Title, in.Body, in.ImageURL, in.LandingURL, in.BidPaise,
			in.DailyBudgetPaise, in.Include, in.Exclude, in.Device, review, notes,
			*in.FrequencyCap, in.Pacing, in.HoldoutPct, in.RewardText, in.RewardSharedCode}
		if id == "" {
			err = tx.QueryRow(r.Context(), `insert into campaigns (advertiser_id, name, title, body, image_url, landing_url,
				bid_paise, daily_budget_paise, include_url_patterns, exclude_url_patterns, device, review_status, review_notes,
				frequency_cap, pacing, holdout_pct, reward_text, reward_shared_code)
				values ($1, $2, $3, $4, nullif($5, ''), $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18) returning id::text`, args...).Scan(&id)
		} else {
			// Another split puts shoppers into other groups, so the test starts again.
			if _, err := tx.Exec(r.Context(), `delete from lift_people l using campaigns c where l.campaign_id = c.id
				and c.id = $1 and c.advertiser_id = $2 and c.holdout_pct <> $3`, id, advertiser, in.HoldoutPct); err != nil {
				return err
			}
			err = tx.QueryRow(r.Context(), `update campaigns set name = $2, title = $3, body = $4, image_url = nullif($5, ''),
				landing_url = $6, bid_paise = $7, daily_budget_paise = $8, include_url_patterns = $9, exclude_url_patterns = $10, device = $11,
				review_status = case when (title, body, coalesce(image_url, ''), landing_url, reward_text) = ($3, $4, $5, $6, $17) then review_status else $12 end,
				review_notes  = case when (title, body, coalesce(image_url, ''), landing_url, reward_text) = ($3, $4, $5, $6, $17) then review_notes else $13 end,
				frequency_cap = $14, pacing = $15, holdout_pct = $16, reward_text = $17, reward_shared_code = $18
				where id = $19 and advertiser_id = $1 returning id::text`, append(args, id)...).Scan(&id)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(r.Context(), `select `+campaignColumns+`where c.id = $1`, id)
		if err != nil {
			return err
		}
		c, err = pgx.CollectExactlyOneRow(rows, scanCampaign)
		return err
	})
	if err != nil {
		return err
	}
	return reply(w, status, c)
}

// addRewardCodes adds codes that each go to one shopper. A code that is already
// there is left as it is.
func (a *App) addRewardCodes(w http.ResponseWriter, r *http.Request, advertiser string) error {
	var in struct {
		Codes []string `json:"codes"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	id := r.PathValue("id")
	if uuid.Validate(id) != nil {
		return errNotFound
	}
	if len(in.Codes) == 0 || len(in.Codes) > 10_000 {
		return bad("Send 1 to 10,000 codes at a time")
	}
	for i := range in.Codes {
		in.Codes[i] = strings.TrimSpace(in.Codes[i])
		if n := len([]rune(in.Codes[i])); n == 0 || n > 40 {
			return bad("Each code needs 1 to 40 characters")
		}
	}
	var mine bool
	if err := a.db.QueryRow(r.Context(), `select exists (select 1 from campaigns where id = $1 and advertiser_id = $2)`, id, advertiser).Scan(&mine); err != nil {
		return err
	}
	if !mine {
		return errNotFound
	}
	tag, err := a.db.Exec(r.Context(), `insert into reward_codes (campaign_id, code) select $1, unnest($2::text[]) on conflict do nothing`, id, in.Codes)
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]int64{"added": tag.RowsAffected()})
}

func (a *App) setStatus(w http.ResponseWriter, r *http.Request, advertiser string) error {
	var in struct {
		Status string `json:"status"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	if in.Status != "active" && in.Status != "paused" {
		return bad("Status must be active or paused")
	}
	return a.updateOne(w, r, `update campaigns set status = $1 where id = $2 and advertiser_id = $3`,
		in.Status, r.PathValue("id"), advertiser)
}

func (a *App) updateOne(w http.ResponseWriter, r *http.Request, sql string, args ...any) error {
	if uuid.Validate(r.PathValue("id")) != nil {
		return errNotFound
	}
	tag, err := a.db.Exec(r.Context(), sql, args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) testTargeting(w http.ResponseWriter, r *http.Request, _ string) error {
	var in struct {
		URL     string   `json:"url"`
		Include []string `json:"include_url_patterns"`
		Exclude []string `json:"exclude_url_patterns"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	page, err := policy.PageKey(in.URL)
	if err != nil {
		return bad(err.Error())
	}
	include, err := policy.Compile(in.Include)
	if err != nil {
		return bad(err.Error())
	}
	exclude, err := policy.Compile(in.Exclude)
	if err != nil {
		return bad(err.Error())
	}
	return reply(w, http.StatusOK, map[string]bool{"match": policy.Matches(page, include, exclude)})
}

func (a *App) report(w http.ResponseWriter, r *http.Request, advertiser string) error {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 || days > 90 {
		days = 7
	}
	type line struct {
		CampaignID  string `json:"campaign_id"`
		Impressions int64  `json:"impressions"`
		Clicks      int64  `json:"clicks"`
		Unbilled    int64  `json:"unbilled_clicks"`
		SpentPaise  int64  `json:"spent_paise"`
	}
	since := time.Now().AddDate(0, 0, -days)
	rows, err := a.db.Query(r.Context(), `select c.id::text,
		(select count(*) from impressions i where i.campaign_id = c.id and i.created_at >= $2),
		count(k.*) filter (where k.billed), count(k.*) filter (where not k.billed),
		coalesce(sum(k.price_paise) filter (where k.billed), 0)::bigint
		from campaigns c left join clicks k on k.campaign_id = c.id and k.created_at >= $2
		where c.advertiser_id = $1 group by c.id`, advertiser, since)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[line])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}
