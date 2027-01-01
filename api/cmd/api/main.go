// Command api serves the advertiser dashboard, its JSON API and the Razorpay webhook.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"adplatform/api/internal/gst"
	"adplatform/api/internal/mail"
	"adplatform/api/internal/razorpay"
	"adplatform/api/internal/store"
	"adplatform/api/internal/web"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	if err := run(); err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func or(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

type settings struct {
	dbURL, rzpURL, keyID, keySecret string
	web                             web.Config
	mail                            *mail.Sender
}

// resolver asks the given DNS server, or the system's when address is empty.
func resolver(address string) *net.Resolver {
	if address == "" {
		return net.DefaultResolver
	}
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, address)
	}}
}

func load() (settings, error) {
	var problems []string
	must := func(k string) string {
		v := os.Getenv(k)
		if v == "" {
			problems = append(problems, "set "+k)
		}
		return v
	}
	s := settings{
		dbURL: must("DATABASE_URL"), keyID: must("RAZORPAY_KEY_ID"), keySecret: must("RAZORPAY_KEY_SECRET"),
		rzpURL: or("RAZORPAY_BASE_URL", razorpay.DefaultBaseURL),
		web: web.Config{
			WebhookSecret: must("RAZORPAY_WEBHOOK_SECRET"), AdminToken: must("ADMIN_TOKEN"),
			CheckoutJS:    or("RAZORPAY_CHECKOUT_JS", "https://checkout.razorpay.com/v1/checkout.js"),
			PublicURL:     strings.TrimRight(must("PUBLIC_URL"), "/"),
			AdServerURL:   strings.TrimRight(must("ADSERVER_PUBLIC_URL"), "/"),
			TrustProxy:    os.Getenv("TRUST_PROXY") == "true",
			ShopperSecret: must("SHOPPER_SECRET"), DNS: resolver(os.Getenv("DNS_SERVER")),
		},
		mail: &mail.Sender{
			Host: must("SMTP_HOST"), Port: or("SMTP_PORT", "587"), User: os.Getenv("SMTP_USER"),
			Password: os.Getenv("SMTP_PASSWORD"), From: must("MAIL_FROM"), Insecure: os.Getenv("SMTP_INSECURE") == "true",
		},
	}
	s.web.CookieSecure = strings.HasPrefix(s.web.PublicURL, "https://")
	if err := s.mail.Check(); s.mail.From != "" && err != nil {
		problems = append(problems, err.Error())
	}
	if n := len(s.web.ShopperSecret); n > 0 && n < 32 {
		problems = append(problems, "SHOPPER_SECRET must be at least 32 random characters")
	}
	// The example values are public, so nobody may run with them, not even for a demo.
	for _, k := range []string{"ADMIN_TOKEN", "SHOPPER_SECRET", "RAZORPAY_WEBHOOK_SECRET"} {
		if strings.HasPrefix(os.Getenv(k), "change-me") {
			problems = append(problems, k+" is still the example value")
		}
	}
	if u, err := url.Parse(s.dbURL); err == nil && u.User != nil {
		if p, _ := u.User.Password(); strings.HasPrefix(p, "change-me") {
			problems = append(problems, "the database password is still the example value")
		}
	}
	if number := strings.ToUpper(os.Getenv("SELLER_GSTIN")); number != "" {
		p := gst.Party{Name: os.Getenv("SELLER_NAME"), Address: os.Getenv("SELLER_ADDRESS"), GSTIN: number}
		if len(number) > 2 {
			p.StateCode = number[:2]
		}
		if err := p.Check(); err != nil {
			problems = append(problems, "SELLER_ settings: "+err.Error())
		}
		s.web.Seller = &p
	}

	// With live keys real money moves, so demo settings stop the start.
	if strings.HasPrefix(s.keyID, "rzp_live_") {
		if !strings.HasPrefix(s.web.PublicURL, "https://") || !strings.HasPrefix(s.web.AdServerURL, "https://") {
			problems = append(problems, "PUBLIC_URL and ADSERVER_PUBLIC_URL must be https:// with live keys")
		}
		if s.rzpURL != razorpay.DefaultBaseURL || !strings.HasPrefix(s.web.CheckoutJS, "https://checkout.razorpay.com/") {
			problems = append(problems, "remove RAZORPAY_BASE_URL and RAZORPAY_CHECKOUT_JS with live keys")
		}
		if s.mail.Insecure {
			problems = append(problems, "remove SMTP_INSECURE with live keys")
		}
		for k, v := range map[string]string{"ADMIN_TOKEN": s.web.AdminToken, "RAZORPAY_WEBHOOK_SECRET": s.web.WebhookSecret, "SHOPPER_SECRET": s.web.ShopperSecret} {
			if len(v) < 24 {
				problems = append(problems, k+" must be a random value of at least 24 characters with live keys")
			}
		}
	}
	if len(problems) > 0 {
		return s, fmt.Errorf("settings: %s", strings.Join(problems, "; "))
	}
	return s, nil
}

func run() error {
	s, err := load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pool, err := store.Open(ctx, s.dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	app := web.New(s.web, pool, razorpay.New(s.rzpURL, s.keyID, s.keySecret), s.mail)
	go app.Run(ctx)

	// Metrics get their own port, which must not be open to the internet.
	metrics := &http.Server{Addr: or("METRICS_ADDR", "127.0.0.1:9100"), Handler: promhttp.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := metrics.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("metrics stopped", "error", err)
		}
	}()

	srv := &http.Server{
		Addr: or("LISTEN_ADDR", ":8080"), Handler: app.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 40 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(c)
		_ = metrics.Shutdown(c)
	}()
	slog.Info("api listening", "addr", srv.Addr, "gst", s.web.Seller != nil)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done
	return nil
}
