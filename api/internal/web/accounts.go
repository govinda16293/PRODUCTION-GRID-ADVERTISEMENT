package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"adplatform/api/internal/gst"
)

const (
	sessionCookie = "session"
	sessionLife   = 14 * 24 * time.Hour
	verifyLife    = 48 * time.Hour
	resetLife     = time.Hour
)

var emailPattern = regexp.MustCompile(`^[a-z0-9.!#$%&'*+/=?^_{|}~-]+@[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.[a-z]{2,}$`)

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Company  string `json:"company"`
}

func tidyEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func hashPassword(p string) (string, error) {
	if len(p) < 10 || len(p) > 72 {
		return "", bad("Use a password of 10 to 72 characters")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(p), bcrypt.DefaultCost)
	return string(h), err
}

// newToken returns a random secret and the hash under which it is stored.
func newToken() (string, []byte) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw) // never fails; crypto/rand stops the program instead
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, hashToken(token)
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// signup replaces an account that never confirmed its email, because anyone could
// have made it. It has no money and no ads, which need a confirmed email.
func (a *App) signup(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.signup.allow(a.clientIP(r)) {
		return errTooMany
	}
	var in credentials
	if err := read(r, &in); err != nil {
		return err
	}
	in.Email, in.Company = tidyEmail(in.Email), strings.TrimSpace(in.Company)
	if len(in.Email) > 254 || !emailPattern.MatchString(in.Email) {
		return bad("Enter a valid email address")
	}
	if in.Company == "" || len([]rune(in.Company)) > 100 {
		return bad("Enter a business name of up to 100 characters")
	}
	hash, err := hashPassword(in.Password)
	if err != nil {
		return err
	}
	// Each sign-up sends an email, and the address may be someone else's.
	if !a.limits.email.allow(in.Email) {
		return errTooMany
	}
	var id string
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `insert into advertisers (email, password_hash, company_name)
			values ($1, $2, $3) on conflict (email) do update set password_hash = excluded.password_hash, company_name = excluded.company_name,
				billing = null, created_at = now() where advertisers.email_verified_at is null returning id::text`, in.Email, hash, in.Company).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `delete from sessions where advertiser_id = $1`, id); err != nil {
			return err
		}
		return a.mailLink(r.Context(), tx, id, in.Email, "verify")
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return userError{http.StatusConflict, "An account with this email already exists. Sign in instead."}
	}
	if err != nil {
		return err
	}
	return a.startSession(w, r, id)
}

// mailLink replaces any earlier link of the same kind. The secret sits after a
// # so that it never reaches server logs or other sites.
func (a *App) mailLink(ctx context.Context, tx pgx.Tx, id, email, purpose string) error {
	token, hash := newToken()
	life, subject := verifyLife, "Confirm your email"
	body := "Open this link to confirm your email address. It works for 48 hours.\n\n"
	if purpose == "reset" {
		life, subject = resetLife, "Choose a new password"
		body = "Open this link to choose a new password. It works once, for one hour.\n" +
			"If you did not ask for it, ignore this email. Your password has not changed.\n\n"
	}
	if _, err := tx.Exec(ctx, `delete from email_tokens where (advertiser_id = $1 and purpose = $2) or expires_at < now()`, id, purpose); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `insert into email_tokens values ($1, $2, $3, $4)`, hash, id, purpose, time.Now().Add(life)); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `insert into outbox (recipient, subject, body) values ($1, $2, $3)`,
		email, subject, body+a.cfg.PublicURL+"/#"+purpose+"="+token)
	return err
}

var errOldLink = bad("This link has expired or was already used. Ask for a new one.")

// useToken spends an email link and returns whose it was.
func useToken(ctx context.Context, tx pgx.Tx, token, purpose string) (id string, err error) {
	err = tx.QueryRow(ctx, `delete from email_tokens where token_hash = $1 and purpose = $2 and expires_at > now()
		returning advertiser_id::text`, hashToken(token), purpose).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errOldLink
	}
	return id, err
}

// verifyEmail needs the link from the email and the password chosen at sign-up.
// The link alone is not enough: someone could sign up with another person's
// address, and that person's click would hand them a confirmed account. Being
// signed in to the account in this browser counts as knowing the password.
func (a *App) verifyEmail(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	var id, hash string
	err := a.db.QueryRow(r.Context(), `select a.id::text, a.password_hash from email_tokens t join advertisers a on a.id = t.advertiser_id
		where t.token_hash = $1 and t.purpose = 'verify' and t.expires_at > now()`, hashToken(in.Token)).Scan(&id, &hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return errOldLink
	}
	if err != nil {
		return err
	}
	signedIn := false
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := a.db.QueryRow(r.Context(), `select exists (select 1 from sessions where token_hash = $1 and advertiser_id = $2 and expires_at > now())`,
			hashToken(c.Value), id).Scan(&signedIn); err != nil {
			return err
		}
	}
	if !signedIn {
		if in.Password == "" {
			return userError{http.StatusForbidden, "Enter the password you chose when you created the account"}
		}
		if !a.limits.login.allow("verify " + id) {
			return errTooMany
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
			return userError{http.StatusForbidden, "That is not the password of this account. If someone else created it with your email, create your own: it replaces theirs."}
		}
	}
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		// Fails when the account was replaced a moment ago.
		if _, err := useToken(r.Context(), tx, in.Token, "verify"); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `update advertisers set email_verified_at = coalesce(email_verified_at, now()) where id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

func (a *App) resendVerification(w http.ResponseWriter, r *http.Request, id string) error {
	if !a.limits.email.allow(id) {
		return errTooMany
	}
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var email string
		var done bool
		if err := tx.QueryRow(r.Context(), `select email, email_verified_at is not null from advertisers where id = $1`, id).Scan(&email, &done); err != nil || done {
			return err
		}
		return a.mailLink(r.Context(), tx, id, email, "verify")
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// forgotPassword answers the same whether or not the account exists.
func (a *App) forgotPassword(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email string `json:"email"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	email := tidyEmail(in.Email)
	if !a.limits.ip.allow(a.clientIP(r)) || !a.limits.email.allow(email) {
		return errTooMany
	}
	err := pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(r.Context(), `select id::text from advertisers where email = $1`, email).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return a.mailLink(r.Context(), tx, id, email, "reset")
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// resetPassword also signs out every device, in case someone else was signed in.
func (a *App) resetPassword(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.ip.allow(a.clientIP(r)) {
		return errTooMany
	}
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := read(r, &in); err != nil {
		return err
	}
	hash, err := hashPassword(in.Password)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(r.Context(), a.db, func(tx pgx.Tx) error {
		id, err := useToken(r.Context(), tx, in.Token, "reset")
		if err != nil {
			return err
		}
		// Opening the link proves the address too.
		if _, err := tx.Exec(r.Context(), `update advertisers set password_hash = $2,
			email_verified_at = coalesce(email_verified_at, now()) where id = $1`, id, hash); err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `delete from sessions where advertiser_id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// Compared against when the email is unknown, so both cases take as long.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("no such account"), bcrypt.DefaultCost)

func (a *App) login(w http.ResponseWriter, r *http.Request) error {
	var in credentials
	if err := read(r, &in); err != nil {
		return err
	}
	in.Email = tidyEmail(in.Email)
	// Counting per address and email keeps a stranger from locking the owner out.
	ip := a.clientIP(r)
	key := ip + " " + in.Email
	if !a.limits.ip.allow(ip) || !a.limits.login.allow(key) || !a.limits.account.allow(in.Email) {
		return errTooMany
	}
	id, hash := "", string(dummyHash)
	err := a.db.QueryRow(r.Context(), `select id::text, password_hash from advertisers where email = $1`, in.Email).Scan(&id, &hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil || id == "" {
		return userError{http.StatusUnauthorized, "Email or password is wrong"}
	}
	a.limits.login.forget(key)
	return a.startSession(w, r, id)
}

func (a *App) startSession(w http.ResponseWriter, r *http.Request, id string) error {
	token, hash := newToken()
	expires := time.Now().Add(sessionLife)
	if _, err := a.db.Exec(r.Context(), `insert into sessions values ($1, $2, $3)`, hash, id, expires); err != nil {
		return err
	}
	a.setCookie(w, token, expires)
	return reply(w, http.StatusOK, map[string]string{"id": id})
}

func (a *App) setCookie(w http.ResponseWriter, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is off only for the demo on http://localhost
		Name: sessionCookie, Value: value, Path: "/", Expires: expires,
		HttpOnly: true, Secure: a.cfg.CookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if _, err := a.db.Exec(r.Context(), `delete from sessions where token_hash = $1`, hashToken(c.Value)); err != nil {
			return err
		}
	}
	a.setCookie(w, "", time.Unix(1, 0))
	return reply(w, http.StatusOK, map[string]bool{"ok": true})
}

// userHandler gets the id of the signed-in advertiser. Every query it makes must filter on it.
type userHandler func(w http.ResponseWriter, r *http.Request, advertiser string) error

func (a *App) signedIn(h userHandler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			return userError{http.StatusUnauthorized, "Sign in first"}
		}
		var id string
		err = a.db.QueryRow(r.Context(), `select advertiser_id::text from sessions
			where token_hash = $1 and expires_at > now()`, hashToken(c.Value)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return userError{http.StatusUnauthorized, "Your session ended. Sign in again."}
		}
		if err != nil {
			return err
		}
		if r.Method != http.MethodGet && !a.limits.writes.allow(id) {
			return userError{http.StatusTooManyRequests, "Too many changes at once. Wait a minute and try again."}
		}
		return h(w, r, id)
	}
}

// verified is for anything that spends money or puts an ad in front of people.
func (a *App) verified(h userHandler) userHandler {
	return func(w http.ResponseWriter, r *http.Request, id string) error {
		var ok bool
		if err := a.db.QueryRow(r.Context(), `select email_verified_at is not null from advertisers where id = $1`, id).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return userError{http.StatusForbidden, "Confirm your email first. Open the link we sent you."}
		}
		return h(w, r, id)
	}
}

func (a *App) billing(ctx context.Context, id string) (*gst.Party, error) {
	var raw []byte
	if err := a.db.QueryRow(ctx, `select billing from advertisers where id = $1`, id).Scan(&raw); err != nil || raw == nil {
		return nil, err
	}
	p := &gst.Party{}
	return p, json.Unmarshal(raw, p)
}

func (a *App) saveBilling(w http.ResponseWriter, r *http.Request, id string) error {
	var p gst.Party
	if err := read(r, &p); err != nil {
		return err
	}
	if err := p.Check(); err != nil {
		return bad(err.Error())
	}
	if _, err := a.db.Exec(r.Context(), `update advertisers set billing = $2 where id = $1`, id, p); err != nil {
		return err
	}
	return reply(w, http.StatusOK, p)
}

func (a *App) me(w http.ResponseWriter, r *http.Request, id string) error {
	var out struct {
		Email        string     `json:"email"`
		Verified     bool       `json:"email_verified"`
		Company      string     `json:"company"`
		BalancePaise int64      `json:"balance_paise"`
		TestMode     bool       `json:"test_mode"`
		CheckoutJS   string     `json:"checkout_js"`
		TaxState     string     `json:"tax_state"` // seller's state, or empty when no GST is charged
		Billing      *gst.Party `json:"billing"`
	}
	out.TestMode = !strings.HasPrefix(a.rzp.KeyID, "rzp_live_")
	out.CheckoutJS = a.cfg.CheckoutJS
	if a.cfg.Seller != nil {
		out.TaxState = a.cfg.Seller.StateCode
	}
	if err := a.db.QueryRow(r.Context(), `select email, email_verified_at is not null, company_name, balance_paise from advertisers where id = $1`, id).
		Scan(&out.Email, &out.Verified, &out.Company, &out.BalancePaise); err != nil {
		return err
	}
	var err error
	if out.Billing, err = a.billing(r.Context(), id); err != nil {
		return err
	}
	return reply(w, http.StatusOK, out)
}
