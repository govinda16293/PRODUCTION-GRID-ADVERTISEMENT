// Package web is the HTTP layer: accounts, wallet, campaigns, reports and admin.
package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"adplatform/api/internal/gst"
	"adplatform/api/internal/mail"
	"adplatform/api/internal/razorpay"
)

//go:embed all:static
var static embed.FS

type Config struct {
	WebhookSecret string
	AdminToken    string
	CheckoutJS    string
	AdServerURL   string
	PublicURL     string
	CookieSecure  bool
	TrustProxy    bool
	ShopperSecret string        // shared with the ad server
	DNS           *net.Resolver // looks up proof that someone runs a domain
	Seller        *gst.Party    // nil when the business is not registered for GST
}

type App struct {
	cfg    Config
	db     *pgxpool.Pool
	rzp    *razorpay.Client
	mail   *mail.Sender
	limits limits
}

type limits struct {
	ip, signup, login, account, email, admin, writes *limiter
}

func New(cfg Config, db *pgxpool.Pool, rzp *razorpay.Client, m *mail.Sender) *App {
	const window = 15 * time.Minute
	return &App{cfg: cfg, db: db, rzp: rzp, mail: m, limits: limits{
		ip: newLimiter(100, window), signup: newLimiter(20, window), login: newLimiter(10, window),
		account: newLimiter(100, window), email: newLimiter(5, window), admin: newLimiter(20, window),
		writes: newLimiter(120, time.Minute),
	}}
}

// userError is safe to show to the person who made the request.
type userError struct {
	status int
	msg    string
}

func (e userError) Error() string { return e.msg }

func bad(msg string) error { return userError{http.StatusBadRequest, msg} }

var errNotFound = userError{http.StatusNotFound, "Not found"}

type handler func(w http.ResponseWriter, r *http.Request) error

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	open := func(p string, h handler) { mux.Handle(p, wrap(jsonOnly(h))) }
	user := func(p string, h userHandler) { mux.Handle(p, wrap(jsonOnly(a.signedIn(h)))) }
	admin := func(p string, h handler) { mux.Handle(p, wrap(jsonOnly(a.adminOnly(h)))) }

	open("POST /api/signup", a.signup)
	open("POST /api/login", a.login)
	open("POST /api/logout", a.logout)
	open("POST /api/verify-email", a.verifyEmail)
	open("POST /api/forgot-password", a.forgotPassword)
	open("POST /api/reset-password", a.resetPassword)
	user("POST /api/resend-verification", a.resendVerification)
	user("PUT /api/billing", a.saveBilling)
	user("GET /api/documents", a.listDocuments)
	user("GET /documents/{id}", a.showDocument)
	user("GET /api/me", a.me)

	user("POST /api/wallet/orders", a.verified(a.createOrder))
	user("POST /api/wallet/verify", a.verifyPayment)
	user("GET /api/wallet/ledger", a.ledger)
	mux.Handle("POST /api/razorpay/webhook", wrap(a.webhook))

	mux.Handle("POST /api/images", wrap(a.signedIn(a.verified(a.uploadImage))))
	mux.Handle("GET /images/{id}", wrap(a.showImage))
	user("GET /api/campaigns", a.listCampaigns)
	user("POST /api/campaigns", a.verified(a.saveCampaign))
	user("PUT /api/campaigns/{id}", a.verified(a.saveCampaign))
	user("POST /api/campaigns/{id}/status", a.setStatus)
	user("POST /api/campaigns/{id}/reward-codes", a.addRewardCodes)
	user("GET /api/campaigns/{id}/lift", a.showLift)
	user("POST /api/conversion-key", a.verified(a.newConversionKey))
	open("POST /api/conversions", a.addConversion)

	user("GET /api/sites", a.listSites)
	user("POST /api/sites", a.verified(a.claimSite))
	user("PUT /api/sites/{id}", a.saveSite)
	user("POST /api/sites/{id}/shopper-key", a.shopperKey)
	user("GET /api/sites/{id}/brands", a.listBrands)
	user("PUT /api/sites/{id}/brands/{brand}", a.chooseBrand)
	user("GET /api/sites/{id}/orders", a.siteOrders)
	user("POST /api/site-claims/{id}/check", a.checkClaim)
	user("DELETE /api/site-claims/{id}", a.dropClaim)
	user("POST /api/targeting/test", a.testTargeting)
	user("GET /api/reports", a.report)

	admin("POST /api/admin/publishers", a.createPublisher)
	admin("GET /api/admin/publishers", a.listPublishers)
	admin("POST /api/admin/publishers/{id}/payouts", a.recordPayout)
	admin("POST /api/admin/publishers/{id}/checked", a.checkPublisher)
	admin("POST /api/admin/publishers/{id}/hold", a.holdPublisher)
	admin("POST /api/admin/publishers/{id}/reverse", a.reverseClicks)
	admin("GET /api/admin/rules", a.listRules)
	admin("POST /api/admin/rules", a.addRule)
	admin("DELETE /api/admin/rules/{id}", a.deleteRule)
	admin("POST /api/admin/shoppers/forget", a.forgetShopper)
	admin("GET /api/admin/reviews", a.pendingReviews)
	admin("POST /api/admin/campaigns/{id}/review", a.reviewCampaign)

	mux.Handle("GET /healthz", wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := a.db.Ping(r.Context()); err != nil {
			return err
		}
		return reply(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /", http.FileServerFS(files))
	return a.secure(measured(mux))
}

func (a *App) secure(next http.Handler) http.Handler {
	script := ""
	if u, err := url.Parse(a.cfg.CheckoutJS); err == nil {
		script = u.Scheme + "://" + u.Host
	}
	csp := "default-src 'self'; script-src 'self' " + script +
		"; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:" +
		"; connect-src 'self' https://*.razorpay.com " + script + "; frame-src https://*.razorpay.com " + script +
		"; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://*.razorpay.com"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if a.cfg.CookieSecure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/documents/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func wrap(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		err := h(w, r)
		if err == nil {
			return
		}
		var ue userError
		if !errors.As(err, &ue) {
			slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			ue = userError{http.StatusInternalServerError, "Something failed on our side. Try again in a minute."}
		}
		_ = reply(w, ue.status, map[string]string{"error": ue.msg})
	})
}

// jsonOnly makes browsers preflight cross-site writes, which adds to SameSite cookies.
func jsonOnly(h handler) handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		if r.Method != http.MethodGet && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			return userError{http.StatusUnsupportedMediaType, "Send JSON with Content-Type: application/json"}
		}
		return h(w, r)
	}
}

func (a *App) adminOnly(h handler) handler {
	want := sha256.Sum256([]byte("Bearer " + a.cfg.AdminToken))
	return func(w http.ResponseWriter, r *http.Request) error {
		ip := a.clientIP(r)
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			// Only wrong tokens count, so a busy admin is never slowed down.
			if !a.limits.admin.allow(ip) {
				return errTooMany
			}
			return userError{http.StatusUnauthorized, "That admin token is not right"}
		}
		return h(w, r)
	}
}

func read(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return bad("The request is not valid JSON for this call")
	}
	return nil
}

func reply(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}
