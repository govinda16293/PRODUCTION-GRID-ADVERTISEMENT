//go:build e2e

// End-to-end test: starts the API, the ad server and the pretend Razorpay, and
// drives them over HTTP. It needs an empty throwaway database:
//
//	DATABASE_URL=... ADSERVER_BIN=../adserver/target/release/adserver go test -tags e2e ./tests
package tests

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/net/dns/dnsmessage"

	"adplatform/api/internal/gst"
	"adplatform/api/internal/razorpay"
)

const (
	apiURL        = "http://127.0.0.1:18080"
	noTax         = "http://127.0.0.1:18082" // a second copy of the API, for a business without GST
	adsURL        = "http://127.0.0.1:18081"
	fakeURL       = "http://127.0.0.1:18090"
	hookKey       = "hook-secret"
	shopperSecret = "abcdef0123456789abcdef0123456789"
	phone         = "Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 Chrome/131 Mobile Safari/537.36"
)

type obj = map[string]any

type client struct {
	t *testing.T
	*http.Client
}

func newClient(t *testing.T) *client {
	jar, _ := cookiejar.New(nil)
	return &client{t, &http.Client{Jar: jar, Timeout: 20 * time.Second}}
}

func (c *client) call(want int, method, address string, body any, headers ...string) obj {
	c.t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		raw, _ = json.Marshal(body)
	}
	req, _ := http.NewRequest(method, address, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s: got %d %s, want %d", method, address, res.StatusCode, b, want)
	}
	var out obj
	_ = json.Unmarshal(b, &out)
	return out
}

// inbox is a mail server that keeps what it is sent.
type inbox struct {
	mu   sync.Mutex
	mail map[string]string // newest message for each address
}

func openInbox(t *testing.T) (*inbox, string) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	in := &inbox{mail: map[string]string{}}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go in.serve(conn)
		}
	}()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return in, port
}

func (in *inbox) serve(conn net.Conn) {
	defer conn.Close()
	fmt.Fprint(conn, "220 test\r\n")
	r, to := bufio.NewReader(conn), ""
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
		case strings.HasPrefix(cmd, "RCPT"):
			to = strings.Trim(line[strings.Index(line, "<"):], "<>\r\n ")
			fmt.Fprint(conn, "250 ok\r\n")
		case cmd == "DATA":
			fmt.Fprint(conn, "354 go\r\n")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				b.WriteString(l)
			}
			in.mu.Lock()
			in.mail[to] = b.String()
			in.mu.Unlock()
			fmt.Fprint(conn, "250 ok\r\n")
		case cmd == "QUIT":
			fmt.Fprint(conn, "221 bye\r\n")
			return
		default:
			fmt.Fprint(conn, "250 ok\r\n")
		}
	}
}

// link waits for an emailed link and returns its secret.
func (in *inbox) link(t *testing.T, address, purpose string) (token string) {
	t.Helper()
	re := regexp.MustCompile(`#` + purpose + `=([\w-]+)`)
	eventually(t, 15*time.Second, purpose+" email", func() bool {
		in.mu.Lock()
		defer in.mu.Unlock()
		m := re.FindStringSubmatch(in.mail[address])
		if m == nil {
			return false
		}
		token = m[1]
		delete(in.mail, address)
		return true
	})
	return token
}

const password = "long enough pw"

// signup makes an account that is ready to spend, billed in the given state.
func (c *client) signup(in *inbox, name, state string) *client {
	c.t.Helper()
	c.call(200, "POST", apiURL+"/api/signup", obj{"email": name + "@example.in", "password": password, "company": name})
	c.call(200, "POST", apiURL+"/api/verify-email", obj{"token": in.link(c.t, name+"@example.in", "verify")})
	c.call(200, "PUT", apiURL+"/api/billing", obj{"name": name, "address": "1 Mall Road", "state_code": state, "gstin": ""})
	return c
}

func (c *client) documents() (out []obj) {
	c.t.Helper()
	res, err := c.Get(apiURL + "/api/documents")
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	_ = json.NewDecoder(res.Body).Decode(&out)
	return out
}

func (c *client) balance() int64 {
	c.t.Helper()
	return int64(c.call(200, "GET", apiURL+"/api/me", nil)["balance_paise"].(float64))
}

// pay adds paise to the wallet, plus 18% GST, and pays in the pretend checkout.
func (c *client) pay(paise int64, silent bool) (order, payment, signature string) {
	c.t.Helper()
	o := c.call(201, "POST", apiURL+"/api/wallet/orders", obj{"amount_paise": paise})
	p := c.call(200, "POST", fakeURL+"/fake/pay", obj{"order_id": o["order_id"], "silent": silent})
	return p["razorpay_order_id"].(string), p["razorpay_payment_id"].(string), p["razorpay_signature"].(string)
}

func hook(c *client, want int, id string, event obj) {
	c.t.Helper()
	b, _ := json.Marshal(event)
	c.call(want, "POST", apiURL+"/api/razorpay/webhook", b,
		"X-Razorpay-Event-Id", id, "X-Razorpay-Signature", razorpay.Sign(hookKey, b))
}

func captured(order, payment string, paise int64) obj {
	return obj{"event": "payment.captured", "payload": obj{"payment": obj{"entity": obj{
		"id": payment, "order_id": order, "amount": paise, "currency": "INR", "status": "captured"}}}}
}

func refund(id, payment string, paise int64) obj {
	return obj{"event": "refund.processed", "payload": obj{"refund": obj{"entity": obj{
		"id": id, "payment_id": payment, "amount": paise}}}}
}

func eventually(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

func withGST(paise int64) int64 { return paise * 118 / 100 }

func start(t *testing.T, bin string, env ...string) {
	t.Helper()
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), env...)
	log, _ := os.Create(filepath.Join(t.TempDir(), "log"))
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("%s:\n%s", filepath.Base(bin), b)
		}
	})
}

type adResult struct {
	Title         string `json:"title"`
	Reward        string `json:"reward"`
	Personal      bool   `json:"personal"`
	ClickURL      string `json:"click_url"`
	ImpressionURL string `json:"impression_url"`
}

// get acts as one visitor's browser. It does not follow redirects.
func get(t *testing.T, address, ip, agent string, headers ...string) (int, string, []byte) {
	return send(t, "GET", address, "", ip, agent, headers...)
}

func send(t *testing.T, method, address, form, ip, agent string, headers ...string) (int, string, []byte) {
	req, _ := http.NewRequest(method, address, strings.NewReader(form))
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("X-Forwarded-For", ip)
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	hc := http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := hc.Do(req)
	if err != nil {
		t.Error(err)
		return 0, "", nil
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header.Get("Location"), b
}

func ad(t *testing.T, slot, page, agent string, headers ...string) *adResult {
	return adFor(t, slot, page, "", agent, headers...)
}

// adFor asks like tag.js does. more holds extra form fields, such as "&amount=600".
func adFor(t *testing.T, slot, page, more, agent string, headers ...string) *adResult {
	status, b := ask(t, slot, page, more, "198.51.100.1", agent, headers...)
	if status != 200 {
		return nil
	}
	var a adResult
	if err := json.Unmarshal(b, &a); err != nil {
		t.Error(err)
	}
	return &a
}

func ask(t *testing.T, slot, page, more, ip, agent string, headers ...string) (int, []byte) {
	status, _, b := send(t, "POST", adsURL+"/v1/ad", "slot="+slot+"&url="+url.QueryEscape(page)+more, ip, agent, headers...)
	return status, b
}

// shopToken signs who the shopper is, as a shop's own server would.
func shopToken(key string, claims obj) string {
	b64 := base64.RawURLEncoding.EncodeToString
	if claims["exp"] == nil {
		claims["exp"] = time.Now().Add(5 * time.Minute).Unix()
	}
	body, _ := json.Marshal(claims)
	signed := b64([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + b64(body)
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(signed))
	return "&token=" + signed + "." + b64(m.Sum(nil))
}

// openDNS is a DNS server that answers TXT questions from records.
func openDNS(t *testing.T, records *sync.Map) string {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			var m dnsmessage.Message
			if m.Unpack(buf[:n]) != nil || len(m.Questions) != 1 {
				continue
			}
			q := m.Questions[0]
			m.Response, m.RecursionAvailable, m.Additionals = true, true, nil
			if v, ok := records.Load(q.Name.String()); ok && q.Type == dnsmessage.TypeTXT {
				m.Answers = []dnsmessage.Resource{{Header: dnsmessage.ResourceHeader{Name: q.Name, Type: q.Type, Class: q.Class},
					Body: &dnsmessage.TXTResource{TXT: []string{v.(string)}}}}
			} else {
				m.RCode = dnsmessage.RCodeNameError
			}
			if out, err := m.Pack(); err == nil {
				_, _ = conn.WriteTo(out, from)
			}
		}
	}()
	return conn.LocalAddr().String()
}

func shopperID(n int) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("+91980000%04d", n))))
}

func TestPlatform(t *testing.T) {
	ctx := context.Background()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	var tables int
	if err := db.QueryRow(ctx, `select count(*) from pg_tables where schemaname = 'public'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 0 {
		t.Fatal("DATABASE_URL is not an empty database; refusing to run")
	}

	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", bin, "../cmd/...").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	shared := []string{"RAZORPAY_KEY_ID=rzp_test_fake", "RAZORPAY_KEY_SECRET=key-secret", "RAZORPAY_WEBHOOK_SECRET=" + hookKey}
	start(t, filepath.Join(bin, "fakerazorpay"), append(shared, "LISTEN_ADDR=127.0.0.1:18090", "WEBHOOK_URL="+apiURL+"/api/razorpay/webhook")...)
	in, smtpPort := openInbox(t)
	records := &sync.Map{}
	dns := openDNS(t, records)
	apiEnv := append(shared, "RAZORPAY_BASE_URL="+fakeURL, "RAZORPAY_CHECKOUT_JS="+fakeURL+"/checkout.js", "ADMIN_TOKEN=admin",
		"PUBLIC_URL="+apiURL, "ADSERVER_PUBLIC_URL="+adsURL, "SMTP_HOST=127.0.0.1", "SMTP_PORT="+smtpPort, "SMTP_INSECURE=true",
		"SHOPPER_SECRET="+shopperSecret, "DNS_SERVER="+dns, "MAIL_FROM=Ads <ads@example.in>")
	apiEnv = apiEnv[:len(apiEnv):len(apiEnv)]
	start(t, filepath.Join(bin, "api"), append(apiEnv, "LISTEN_ADDR=127.0.0.1:18080", "METRICS_ADDR=127.0.0.1:19100",
		"SELLER_GSTIN=27AAPFU0939F1ZV", "SELLER_NAME=Ads Ltd", "SELLER_ADDRESS=1 Test Street, Mumbai")...)
	start(t, filepath.Join(bin, "api"), append(apiEnv, "LISTEN_ADDR=127.0.0.1:18082", "METRICS_ADDR=127.0.0.1:19102")...)
	start(t, os.Getenv("ADSERVER_BIN"), "LISTEN_ADDR=127.0.0.1:18081", "METRICS_ADDR=127.0.0.1:19101", "PUBLIC_URL="+adsURL, "TRUST_PROXY=true",
		"TOKEN_SECRET=0123456789abcdef0123456789abcdef", "SHOPPER_SECRET="+shopperSecret, "EXPLORE_PERCENT=0",
		"MODEL_PATH="+filepath.Join(bin, "model.json"))
	for _, u := range []string{apiURL + "/healthz", noTax + "/healthz", adsURL + "/healthz"} {
		eventually(t, 15*time.Second, u, func() bool {
			res, err := http.Get(u)
			if err != nil {
				return false
			}
			res.Body.Close()
			return res.StatusCode == 200
		})
	}

	// The seller is in Maharashtra (27). Asha is too; Ravi is in Punjab (03).
	asha, ravi, nobody := newClient(t).signup(in, "asha", "27"), newClient(t).signup(in, "ravi", "03"), newClient(t)
	const page = "https://news.example.in/cricket/final"

	// Paid, but the browser closed and the webhook was lost. The API must find it by itself.
	lost := newClient(t).signup(in, "lost", "03")
	lostOrder, _, _ := lost.pay(700_00, true)
	if _, err := db.Exec(ctx, `update topups set next_check_at = now() where order_id = $1`, lostOrder); err != nil {
		t.Fatal(err)
	}

	t.Run("accounts", func(t *testing.T) {
		nobody.t = t
		nobody.call(401, "GET", apiURL+"/api/me", nil)
		nobody.call(409, "POST", apiURL+"/api/signup", obj{"email": "Asha@example.in", "password": password, "company": "x"})
		nobody.call(400, "POST", apiURL+"/api/signup", obj{"email": "a@b", "password": password, "company": "x"})
		nobody.call(401, "POST", apiURL+"/api/login", obj{"email": "asha@example.in", "password": "wrong password"})
		nobody.call(415, "POST", apiURL+"/api/login", obj{}, "Content-Type", "text/plain")
		nobody.call(401, "GET", apiURL+"/api/admin/reviews", nil, "Authorization", "Bearer nope")
	})

	t.Run("email must be confirmed", func(t *testing.T) {
		c := newClient(t)
		c.call(200, "POST", apiURL+"/api/signup", obj{"email": "new@example.in", "password": password, "company": "New"})
		c.call(403, "POST", apiURL+"/api/wallet/orders", obj{"amount_paise": 1000_00})
		c.call(403, "POST", apiURL+"/api/campaigns", obj{})
		old := in.link(t, "new@example.in", "verify")
		c.call(200, "POST", apiURL+"/api/resend-verification", nil)
		c.call(400, "POST", apiURL+"/api/verify-email", obj{"token": old})
		c.call(200, "POST", apiURL+"/api/verify-email", obj{"token": in.link(t, "new@example.in", "verify")})
		// Billing details come next, because GST documents need them.
		if e := c.call(400, "POST", apiURL+"/api/wallet/orders", obj{"amount_paise": 1000_00})["error"].(string); !strings.Contains(e, "billing") {
			t.Fatal(e)
		}
		c.call(400, "PUT", apiURL+"/api/billing", obj{"name": "New", "address": "x", "state_code": "27", "gstin": "27AAPFU0939F1ZW"})
	})

	t.Run("someone else's email", func(t *testing.T) {
		const address = "victim@example.in"
		thief, owner := newClient(t), newClient(t)
		up := func(c *client, pw string) {
			c.call(200, "POST", apiURL+"/api/signup", obj{"email": address, "password": pw, "company": "x"})
		}
		up(thief, password)
		link := in.link(t, address, "verify")
		// Opening the link, which the owner might do, does not confirm the thief's account.
		owner.call(403, "POST", apiURL+"/api/verify-email", obj{"token": link})
		owner.call(403, "POST", apiURL+"/api/verify-email", obj{"token": link, "password": "the owner's guess"})
		thief.call(403, "POST", apiURL+"/api/campaigns", obj{})
		up(owner, "the owner's own one")
		thief.call(401, "GET", apiURL+"/api/me", nil)
		thief.call(401, "POST", apiURL+"/api/login", obj{"email": address, "password": password})
		thief.call(400, "POST", apiURL+"/api/verify-email", obj{"token": link, "password": password})
		link = in.link(t, address, "verify")
		nobody.call(200, "POST", apiURL+"/api/verify-email", obj{"token": link, "password": "the owner's own one"}) // on another device
		thief.call(409, "POST", apiURL+"/api/signup", obj{"email": address, "password": password, "company": "x"})
	})

	t.Run("password reset", func(t *testing.T) {
		const address = "new@example.in"
		thief, owner := newClient(t), newClient(t)
		thief.call(200, "POST", apiURL+"/api/login", obj{"email": address, "password": password})
		owner.call(200, "POST", apiURL+"/api/forgot-password", obj{"email": "stranger@example.in"})
		owner.call(200, "POST", apiURL+"/api/forgot-password", obj{"email": address})
		token := in.link(t, address, "reset")
		owner.call(400, "POST", apiURL+"/api/verify-email", obj{"token": token})
		owner.call(400, "POST", apiURL+"/api/reset-password", obj{"token": token, "password": "short"})
		owner.call(200, "POST", apiURL+"/api/reset-password", obj{"token": token, "password": "a brand new one"})
		owner.call(400, "POST", apiURL+"/api/reset-password", obj{"token": token, "password": "a brand new two"})
		thief.call(401, "GET", apiURL+"/api/me", nil)
		owner.call(401, "POST", apiURL+"/api/login", obj{"email": address, "password": password})
		owner.call(200, "POST", apiURL+"/api/login", obj{"email": address, "password": "a brand new one"})
	})

	t.Run("guessing is slowed down", func(t *testing.T) {
		for range 9 { // one wrong try was made above
			nobody.call(401, "POST", apiURL+"/api/login", obj{"email": "asha@example.in", "password": "wrong password"})
		}
		nobody.call(429, "POST", apiURL+"/api/login", obj{"email": "asha@example.in", "password": password})
	})

	t.Run("money is added once", func(t *testing.T) {
		order, payment, sig := asha.pay(1000_00, false) // the webhook races the calls below
		verify := obj{"order_id": order, "payment_id": payment, "signature": sig}
		asha.call(400, "POST", apiURL+"/api/wallet/verify", obj{"order_id": order, "payment_id": payment, "signature": strings.Repeat("0", 64)})
		ravi.call(404, "POST", apiURL+"/api/wallet/verify", verify)
		var wg sync.WaitGroup
		for i := range 10 {
			wg.Add(2)
			go func() { defer wg.Done(); asha.call(200, "POST", apiURL+"/api/wallet/verify", verify) }()
			go func() {
				defer wg.Done()
				hook(asha, 200, fmt.Sprintf("evt_%d", i%5), captured(order, payment, withGST(1000_00)))
			}()
		}
		wg.Wait()
		if b := asha.balance(); b != 1000_00 {
			t.Fatalf("balance %d", b)
		}
		asha.call(400, "POST", apiURL+"/api/wallet/orders", obj{"amount_paise": 99_00})
	})

	t.Run("a business without GST", func(t *testing.T) {
		c := newClient(t)
		c.call(200, "POST", noTax+"/api/login", obj{"email": "ravi@example.in", "password": password})
		o := c.call(201, "POST", noTax+"/api/wallet/orders", obj{"amount_paise": 200_00})
		if o["amount_paise"] != o["wallet_paise"] {
			t.Fatal(o)
		}
		p := c.call(200, "POST", fakeURL+"/fake/pay", obj{"order_id": o["order_id"], "silent": true})
		c.call(200, "POST", noTax+"/api/wallet/verify", obj{"order_id": o["order_id"], "payment_id": p["razorpay_payment_id"], "signature": p["razorpay_signature"]})
		hook(c, 200, "n1", refund("rfnd_N", p["razorpay_payment_id"].(string), 200_00))
		if b := c.balance(); b != 0 {
			t.Fatalf("balance %d", b)
		}
		if d := ravi.documents(); len(d) != 0 {
			t.Fatal(d)
		}
	})

	t.Run("webhooks that must not add money", func(t *testing.T) {
		order, payment, _ := ravi.pay(500_00, true)
		event, _ := json.Marshal(captured(order, payment, withGST(500_00)))
		nobody.call(401, "POST", apiURL+"/api/razorpay/webhook", event, "X-Razorpay-Event-Id", "f1", "X-Razorpay-Signature", razorpay.Sign("guess", event))
		hook(nobody, 200, "f2", captured(order, payment, 5000_00))
		hook(nobody, 200, "f3", captured("order_notOurs", "pay_notOurs", 500_00))
		if b := ravi.balance(); b != 0 {
			t.Fatalf("balance %d", b)
		}
		hook(nobody, 200, "f4", captured(order, payment, withGST(500_00)))
		if b := ravi.balance(); b != 500_00 {
			t.Fatalf("balance %d", b)
		}
	})

	t.Run("refund, even before its payment is known", func(t *testing.T) {
		order, payment, _ := ravi.pay(300_00, true)
		hook(nobody, 200, "r1", refund("rfnd_A", payment, withGST(100_00)))
		hook(nobody, 200, "r2", refund("rfnd_A", payment, withGST(100_00)))
		hook(nobody, 200, "r3", captured(order, payment, withGST(300_00)))
		if b := ravi.balance(); b != 700_00 {
			t.Fatalf("balance %d, want 70000", b)
		}
		// Refund the rest in uneven parts. All of the tax must come back too.
		hook(nobody, 200, "r4", refund("rfnd_B", payment, 333))
		hook(nobody, 200, "r5", refund("rfnd_C", payment, withGST(200_00)-333))
		hook(nobody, 200, "r6", refund("rfnd_D", payment, 1))
		if b := ravi.balance(); b != 500_00 {
			t.Fatalf("balance %d, want 50000", b)
		}
	})

	t.Run("GST documents", func(t *testing.T) {
		d := asha.documents()
		if len(d) != 1 || d[0]["kind"] != "receipt_voucher" || d[0]["taxable_paise"] != 1000_00.0 ||
			d[0]["cgst_paise"] != 90_00.0 || d[0]["sgst_paise"] != 90_00.0 || d[0]["igst_paise"] != 0.0 {
			t.Fatal(d)
		}
		page := apiURL + "/documents/" + d[0]["id"].(string)
		ravi.call(404, "GET", page, nil)
		res, err := asha.Get(page)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		for _, want := range []string{d[0]["number"].(string), "₹1,180.00", "27AAPFU0939F1ZV", gst.SAC, "Maharashtra (27)"} {
			if !strings.Contains(string(b), want) {
				t.Errorf("page has no %q", want)
			}
		}
		var igst, others int64
		if err := db.QueryRow(ctx, `select sum(case kind when 'receipt_voucher' then d.igst_paise else -d.igst_paise end), sum(d.cgst_paise + d.sgst_paise)
			from documents d join advertisers a on a.id = advertiser_id where email = 'ravi@example.in'`).Scan(&igst, &others); err != nil {
			t.Fatal(err)
		}
		if igst != 90_00 || others != 0 { // only the tax on the ₹500 that he kept
			t.Fatalf("igst %d, others %d", igst, others)
		}
	})

	slot := nobody.call(201, "POST", apiURL+"/api/admin/publishers",
		obj{"name": "News", "domain": "example.in", "slot": "top", "floor_paise": 100}, "Authorization", "Bearer admin")["slot_id"].(string)
	campaign := func(title string, bid, budget int64, include ...string) obj {
		return obj{"name": title, "title": title, "body": "Free delivery in Patiala.", "landing_url": "https://shop.example.com/" + url.PathEscape(title),
			"bid_paise": bid, "daily_budget_paise": budget, "include_url_patterns": include,
			"pacing": "asap", "frequency_cap": 0}
	}

	bats := asha.call(201, "POST", apiURL+"/api/campaigns", campaign("Cricket bats", 500, 50_00, "/cricket/"))["id"].(string)
	eventually(t, 10*time.Second, "first ad", func() bool { return ad(t, slot, page, phone) != nil })

	t.Run("where ads show", func(t *testing.T) {
		if ad(t, slot, "https://news.example.in/politics", phone) != nil {
			t.Error("shown on a page that does not match")
		}
		if ad(t, slot, "https://evil.com/cricket/", phone) != nil {
			t.Error("shown on another site")
		}
		if ad(t, slot, page, phone, "Origin", "https://evil.com") != nil {
			t.Error("shown to another origin")
		}
		if ad(t, slot, page, "Googlebot/2.1") != nil {
			t.Error("shown to a bot")
		}
		for _, p := range []string{"(", `\Qx\E`} {
			asha.call(400, "POST", apiURL+"/api/campaigns", campaign("Bad", 500, 50_00, p))
		}
	})

	t.Run("a click is charged once", func(t *testing.T) {
		before := asha.balance()
		a := ad(t, slot, page, phone)
		click := func(address, ip, agent string) {
			status, to, _ := get(t, address, ip, agent)
			if status != 303 || to != "https://shop.example.com/Cricket%20bats" {
				t.Fatalf("click: %d %q", status, to)
			}
		}
		click(a.ClickURL, "203.0.113.1", phone) // never seen, so free
		if asha.balance() != before {
			t.Fatal("charged for an ad nobody saw")
		}
		get(t, a.ImpressionURL, "203.0.113.1", phone)
		for range 3 {
			click(a.ClickURL, "203.0.113.1", phone)
		}
		b := ad(t, slot, page, phone)
		get(t, b.ImpressionURL, "203.0.113.1", phone)
		click(b.ClickURL, "203.0.113.1", phone) // same visitor again
		c := ad(t, slot, page, phone)
		get(t, c.ImpressionURL, "203.0.113.2", phone)
		click(c.ClickURL, "203.0.113.2", "curl/8")
		if got := before - asha.balance(); got != 100 {
			t.Fatalf("charged %d, want the 100 paise floor once", got)
		}
		if status, _, _ := get(t, a.ClickURL+"x", "203.0.113.1", phone); status != 410 {
			t.Fatalf("changed link: %d", status)
		}
	})

	t.Run("a price above the bid is not charged", func(t *testing.T) {
		before := asha.balance()
		show := func(ip string, price int64) *adResult {
			t.Helper()
			a := ad(t, slot, page, phone)
			get(t, a.ImpressionURL, ip, phone)
			// Stands in for a forged ticket: the ad server never signs this price.
			if _, err := db.Exec(ctx, `update impressions set price_paise = $1 where id = (select id from impressions order by created_at desc limit 1)`, price); err != nil {
				t.Fatal(err)
			}
			return a
		}
		verdict := func() (v string) {
			_ = db.QueryRow(ctx, `select reason from clicks order by created_at desc limit 1`).Scan(&v)
			return
		}
		get(t, show("203.0.113.11", 1000_00).ClickURL, "203.0.113.11", phone)
		if v := verdict(); v != "bad_price" || asha.balance() != before {
			t.Fatal("charged far more than the bid:", v)
		}
		// Lowering the bid does not make clicks free on ads that are already open.
		a := show("203.0.113.12", 500)
		for _, bid := range []int{200, 500} {
			if _, err := db.Exec(ctx, `update campaigns set bid_paise = $2 where id = $1`, bats, bid); err != nil {
				t.Fatal(err)
			}
			if bid == 200 {
				get(t, a.ClickURL, "203.0.113.12", phone)
			}
		}
		if v := verdict(); v != "billed" || before-asha.balance() != 500 {
			t.Fatal("an honest click after the bid was lowered:", v)
		}
		if _, err := db.Exec(ctx, `update old_bids set replaced_at = now() - interval '2 hours'`); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("second price", func(t *testing.T) {
		ravi.call(201, "POST", apiURL+"/api/campaigns", campaign("Helmets", 300, 50_00))
		eventually(t, 10*time.Second, "price of 300", func() bool {
			a := ad(t, slot, page, phone)
			get(t, a.ImpressionURL, "203.0.113.50", phone)
			var price int64
			_ = db.QueryRow(ctx, `select price_paise from impressions order by created_at desc limit 1`).Scan(&price)
			return a.Title == "Cricket bats" && price == 300
		})
	})

	t.Run("clicks together cannot overspend the budget", func(t *testing.T) {
		var wg sync.WaitGroup
		for i := range 60 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if a := ad(t, slot, page, phone); a != nil && a.Title == "Cricket bats" {
					ip := fmt.Sprintf("192.0.2.%d", i)
					get(t, a.ImpressionURL, ip, phone)
					get(t, a.ClickURL, ip, phone)
				}
			}()
		}
		wg.Wait()
		var spent, over int64
		if err := db.QueryRow(ctx, `select (select spent_paise from daily_spend where campaign_id = $1),
			(select count(*) from clicks where campaign_id = $1 and reason = 'over_budget')`, bats).Scan(&spent, &over); err != nil {
			t.Fatal(err)
		}
		// ₹6 from before, then as many ₹3 clicks as fit in ₹50.
		if spent != 48_00 || over == 0 {
			t.Fatalf("spent %d with %d refused, want 4800 and some refused", spent, over)
		}
	})

	t.Run("website owner's share and payout", func(t *testing.T) {
		admin := func(want int, method, path string, body any) obj {
			t.Helper()
			return nobody.call(want, method, apiURL+"/api/admin"+path, body, "Authorization", "Bearer admin")
		}
		var id string
		var owed, spent int64
		if err := db.QueryRow(ctx, `select id::text, balance_paise, (select sum(price_paise * 7000 / 10000) from clicks where billed) from publishers`).Scan(&id, &owed, &spent); err != nil {
			t.Fatal(err)
		}
		if owed == 0 || owed != spent {
			t.Fatalf("owed %d, want %d", owed, spent)
		}
		admin(400, "POST", "/publishers/"+id+"/payouts", obj{"amount_paise": 1, "reference": "UTR000000"}) // still waits
		if _, err := db.Exec(ctx, `update publisher_ledger set created_at = created_at - interval '8 days'`); err != nil {
			t.Fatal(err)
		}
		admin(200, "POST", "/publishers/"+id+"/hold", obj{"held": true, "reason": "test"})
		admin(409, "POST", "/publishers/"+id+"/hold", obj{"held": true, "reason": "test"})
		admin(400, "POST", "/publishers/"+id+"/payouts", obj{"amount_paise": 1, "reference": "UTR000000"})
		admin(200, "POST", "/publishers/"+id+"/hold", obj{"held": false})
		admin(400, "POST", "/publishers/"+id+"/payouts", obj{"amount_paise": owed + 1, "reference": "UTR000001"})
		admin(200, "POST", "/publishers/"+id+"/payouts", obj{"amount_paise": owed, "reference": "UTR000001"})
		admin(409, "POST", "/publishers/"+id+"/payouts", obj{"amount_paise": 1, "reference": "UTR000001"})
	})

	t.Run("monthly invoice", func(t *testing.T) {
		if _, err := db.Exec(ctx, `update ledger set created_at = (date_trunc('month', now() at time zone 'Asia/Kolkata') - interval '10 days') at time zone 'Asia/Kolkata' where kind = 'click'
			and advertiser_id = (select id from advertisers where email = 'asha@example.in')`); err != nil {
			t.Fatal(err)
		}
		seller := gst.Party{Name: "Ads Ltd", Address: "x", StateCode: "27", GSTIN: "27AAPFU0939F1ZV"}
		for _, want := range []int{1, 0} {
			var n int
			if err := db.QueryRow(ctx, `select issue_invoices($1)`, seller).Scan(&n); err != nil || n != want {
				t.Fatalf("issued %d, want %d (%v)", n, want, err)
			}
		}
		d := asha.documents()[0]
		if d["kind"] != "tax_invoice" || d["taxable_paise"] != 48_00.0 || d["cgst_paise"] != 432.0 || d["sgst_paise"] != 432.0 {
			t.Fatal(d)
		}
	})

	t.Run("review", func(t *testing.T) {
		held := ravi.call(201, "POST", apiURL+"/api/campaigns", campaign("Call 98765 43210", 400, 50_00))
		if held["review_status"] != "pending" {
			t.Fatal(held)
		}
		id := held["id"].(string)
		asha.call(404, "PUT", apiURL+"/api/campaigns/"+id, campaign("Mine now", 400, 50_00))
		asha.call(404, "POST", apiURL+"/api/campaigns/"+id+"/status", obj{"status": "paused"})
		decide := func(want int, title string) {
			t.Helper()
			nobody.call(want, "POST", apiURL+"/api/admin/campaigns/"+id+"/review", obj{"decision": "approved", "title": title,
				"body": held["body"], "image_url": "", "landing_url": held["landing_url"], "reward_text": ""}, "Authorization", "Bearer admin")
		}
		decide(409, "What the admin saw before an edit")
		decide(200, "Call 98765 43210")
		eventually(t, 10*time.Second, "approved ad", func() bool { a := ad(t, slot, page, phone); return a != nil && a.Title == "Call 98765 43210" })
		// A picture is looked at too, and lives here, so it cannot change afterwards.
		pic := func(want int, kind string, file []byte) obj {
			t.Helper()
			return ravi.call(want, "POST", apiURL+"/api/images", file, "Content-Type", kind)
		}
		var png8 bytes.Buffer
		if err := png.Encode(&png8, image.NewGray(image.Rect(0, 0, 8, 8))); err != nil {
			t.Fatal(err)
		}
		pic(415, "image/svg+xml", []byte("<svg/>"))
		pic(400, "image/jpeg", png8.Bytes())
		pic(400, "image/png", png8.Bytes()[:40])
		pic(413, "image/png", append(png8.Bytes(), make([]byte, 300_000)...))
		withPic := campaign("Call 98765 43210", 400, 50_00)
		withPic["image_url"] = "https://elsewhere.example.com/a.png"
		ravi.call(400, "PUT", apiURL+"/api/campaigns/"+id, withPic)
		withPic["title"], withPic["image_url"] = "Tutors at home", pic(201, "image/png", png8.Bytes())["image_url"]
		if c := ravi.call(200, "PUT", apiURL+"/api/campaigns/"+id, withPic); c["review_status"] != "pending" {
			t.Fatal(c)
		}
		if _, _, b := get(t, withPic["image_url"].(string), "", phone); !bytes.Equal(b, png8.Bytes()) {
			t.Fatal("another picture came back")
		}
		swapped := ravi.call(200, "PUT", apiURL+"/api/campaigns/"+id, campaign("Guaranteed returns", 400, 50_00))
		if swapped["review_status"] != "rejected" {
			t.Fatal(swapped)
		}
		eventually(t, 10*time.Second, "refused ad gone", func() bool { a := ad(t, slot, page, phone); return a == nil || a.Title == "Helmets" })
	})

	t.Run("each admin has a token", func(t *testing.T) {
		as := func(token string, want int, method, path string, body any) obj {
			t.Helper()
			return nobody.call(want, method, apiURL+"/api/admin"+path, body, "Authorization", "Bearer "+token)
		}
		as("admin", 400, "POST", "/people", obj{"name": "owner"})
		first := as("admin", 200, "POST", "/people", obj{"name": "asha"})["token"].(string)
		asha := as("admin", 200, "POST", "/people", obj{"name": "asha"})["token"].(string)
		as(first, 401, "GET", "/people", nil) // the new token replaced it
		as(asha, 403, "POST", "/people", obj{"name": "ravi"})
		as(asha, 403, "DELETE", "/people/asha", nil)
		as(asha, 201, "POST", "/publishers", obj{"name": "News", "domain": "asha.example.in", "slot": "top", "floor_paise": 100})
		seen := as(asha, 200, "GET", "/people", nil)
		if last := seen["changes"].([]any)[0].(obj); seen["me"] != "asha" || last["who"] != "asha" || last["target"] != "asha.example.in" {
			t.Fatal(seen)
		}
		as("admin", 200, "DELETE", "/people/asha", nil)
		as(asha, 401, "GET", "/people", nil)
		as("", 401, "GET", "/people", nil)
	})

	t.Run("regex rules from the admin", func(t *testing.T) {
		rule := func(want int, dry bool) obj {
			t.Helper()
			return nobody.call(want, "POST", apiURL+"/api/admin/rules", obj{"field": "copy", "pattern": `helmets?\b`, "result": "rejected",
				"note": "No helmets", "dry_run": dry}, "Authorization", "Bearer admin")
		}
		if ads := rule(200, true)["ads"].([]any); len(ads) != 1 {
			t.Fatal(ads)
		}
		if ad(t, slot, page, phone) == nil {
			t.Fatal("a dry run stopped an ad")
		}
		rule(200, false)
		rule(409, false)
		eventually(t, 10*time.Second, "helmet ad gone", func() bool { return ad(t, slot, page, phone) == nil })
		if c := ravi.call(201, "POST", apiURL+"/api/campaigns", campaign("H3lmets on sale", 300, 50_00)); c["review_status"] != "rejected" {
			t.Fatal(c)
		}
	})

	t.Run("a website blocks ads by regex", func(t *testing.T) {
		ravi.call(201, "POST", apiURL+"/api/campaigns", campaign("Running shoes", 300, 50_00))
		eventually(t, 10*time.Second, "shoe ad", func() bool { return ad(t, slot, page, phone) != nil })
		nobody.call(201, "POST", apiURL+"/api/admin/publishers", obj{"name": "News", "domain": "example.in", "slot": "side", "floor_paise": 100,
			"block_patterns": []string{"shoes?"}}, "Authorization", "Bearer admin")
		eventually(t, 10*time.Second, "shoe ad blocked", func() bool { return ad(t, slot, page, phone) == nil })
	})

	// From here on, a shop owner runs their own site and takes only Mira's ads.
	mira, owner := newClient(t).signup(in, "mira", "27"), newClient(t).signup(in, "owner", "27")
	{
		order, payment, sig := mira.pay(2000_00, true)
		mira.call(200, "POST", apiURL+"/api/wallet/verify", obj{"order_id": order, "payment_id": payment, "signature": sig})
	}
	const done = "https://dukaan.example.com/order/success"
	var shopSite, shopSlot, shopKey, tea string
	who := func(n int, personal bool) string {
		return shopToken(shopKey, obj{"sub": shopperID(n), "personal": personal})
	}
	settings := func(status, mode string, minOrder int64, block ...string) obj {
		return obj{"status": status, "brand_mode": mode, "min_order_paise": minOrder, "block_patterns": block}
	}
	teaAd := func(cap, holdout int, reward string) obj {
		c := campaign("Assam tea", 500, 1500_00)
		c["frequency_cap"], c["holdout_pct"], c["reward_text"] = cap, holdout, reward
		return c
	}

	t.Run("an owner proves a domain and runs the site", func(t *testing.T) {
		tea = mira.call(201, "POST", apiURL+"/api/campaigns", teaAd(0, 0, ""))["id"].(string)
		owner.call(400, "POST", apiURL+"/api/sites", obj{"name": "Dukaan", "domain": "localhost"})
		c := owner.call(201, "POST", apiURL+"/api/sites", obj{"name": "Dukaan", "domain": "Dukaan.example.com"})
		check := apiURL + "/api/site-claims/" + c["id"].(string) + "/check"
		owner.call(409, "POST", check, obj{})
		records.Store("_hoarding.dukaan.example.com.", "someone else's token")
		owner.call(409, "POST", check, obj{})
		records.Store("_hoarding.dukaan.example.com.", c["token"].(string))
		mira.call(404, "POST", check, obj{})
		owner.call(200, "POST", check, obj{})

		// A domain that already has an owner stays with them.
		again := mira.call(201, "POST", apiURL+"/api/sites", obj{"name": "Mine", "domain": "dukaan.example.com"})
		records.Store("_hoarding.dukaan.example.com.", again["token"].(string))
		mira.call(409, "POST", apiURL+"/api/site-claims/"+again["id"].(string)+"/check", obj{})

		s := owner.call(200, "GET", apiURL+"/api/sites", nil)["sites"].([]any)[0].(obj)
		shopSite, shopSlot = s["id"].(string), s["slot_id"].(string)
		keys := apiURL + "/api/sites/" + shopSite + "/shopper-key"
		mira.call(404, "POST", keys, obj{})
		first := owner.call(200, "POST", keys, obj{})["key"]
		shopKey = owner.call(200, "POST", keys, obj{"renew": true})["key"].(string)
		if first == shopKey || owner.call(200, "POST", keys, obj{})["key"] != shopKey {
			t.Fatal("the key was not replaced")
		}
		mira.call(404, "PUT", apiURL+"/api/sites/"+shopSite, settings("paused", "open", 0))
		mira.call(404, "GET", apiURL+"/api/sites/"+shopSite+"/brands", nil)
		owner.call(400, "PUT", apiURL+"/api/sites/"+shopSite, settings("active", "open", 0, "("))
		owner.call(200, "PUT", apiURL+"/api/sites/"+shopSite, settings("active", "chosen", 500_00))
		time.Sleep(5 * time.Second)
		if ad := adFor(t, shopSlot, done, "&amount=600", phone); ad != nil {
			t.Fatal("shown before the owner chose a brand", ad.Title)
		}
		var miraID string
		if err := db.QueryRow(ctx, `select id::text from advertisers where email = 'mira@example.in'`).Scan(&miraID); err != nil {
			t.Fatal(err)
		}
		choice := apiURL + "/api/sites/" + shopSite + "/brands/" + miraID
		mira.call(404, "PUT", choice, obj{"choice": "allow"})
		owner.call(200, "PUT", choice, obj{"choice": "allow"})
		eventually(t, 10*time.Second, "chosen brand", func() bool {
			a := adFor(t, shopSlot, done, "&amount=600", phone)
			return a != nil && a.Title == "Assam tea"
		})
		for _, q := range []string{"&amount=499.99", ""} {
			if adFor(t, shopSlot, done, q, phone) != nil {
				t.Errorf("shown for a small or unknown order: %q", q)
			}
		}
		owner.call(200, "PUT", apiURL+"/api/sites/"+shopSite, settings("active", "chosen", 0))
	})

	t.Run("reward codes", func(t *testing.T) {
		codes := apiURL + "/api/campaigns/" + tea + "/reward-codes"
		if c := mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(0, 0, "guaranteed profit")); c["review_status"] != "rejected" {
			t.Fatal("reward text is not reviewed")
		}
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(0, 0, "₹100 <off>"))
		ravi.call(404, "POST", codes, obj{"codes": []string{"X"}})
		mira.call(200, "POST", codes, obj{"codes": []string{"TEA-1", "TEA-1", "TEA-2"}})
		reward := func(n int, order string) (body string) {
			t.Helper()
			var a *adResult
			eventually(t, 10*time.Second, "ad with a reward", func() bool {
				a = adFor(t, shopSlot, done, shopToken(shopKey, obj{"sub": shopperID(n), "order": order}), phone)
				return a != nil && a.Reward == "₹100 <off>"
			})
			ip := fmt.Sprintf("203.0.113.%d", 100+n)
			if status, to, _ := get(t, a.ClickURL, ip, phone); status != 303 || to == "" {
				t.Fatalf("a code for an ad that was not seen: %d", status)
			}
			get(t, a.ImpressionURL, ip, phone)
			_, _, b := get(t, a.ClickURL, ip, phone)
			return string(b)
		}
		first := reward(1, "A-1")
		if !strings.Contains(first, "TEA-") || !strings.Contains(first, "₹100 &lt;off&gt;") || strings.Contains(first, "<off>") {
			t.Fatal(first)
		}
		if again := reward(1, "A-2"); again != first {
			t.Fatal("the same shopper got a second code")
		}
		if other := reward(2, "A-3"); other == first {
			t.Fatal("two shoppers got one code")
		}
		eventually(t, 10*time.Second, "ad without a reward once codes run out", func() bool {
			a := adFor(t, shopSlot, done, "", phone)
			return a != nil && a.Reward == ""
		})
		o := owner.call(200, "GET", apiURL+"/api/sites", nil)["sites"].([]any)[0].(obj)
		if o["earned_paise"].(float64) <= 0 || o["views"].(float64) < 3 {
			t.Fatal(o)
		}
		res, err := owner.Get(apiURL + "/api/sites/" + shopSite + "/orders?order=A-1")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var orders []obj
		_ = json.NewDecoder(res.Body).Decode(&orders)
		if len(orders) != 1 || orders[0]["title"] != "Assam tea" || orders[0]["clicked"] != true || orders[0]["earned_paise"] != 70.0 {
			t.Fatal(orders)
		}
	})

	t.Run("frequency cap", func(t *testing.T) {
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(2, 0, ""))
		capped := who(50, false)
		time.Sleep(5 * time.Second)
		for i := range 2 {
			a := adFor(t, shopSlot, done, capped, phone)
			if a == nil {
				t.Fatalf("no ad for view %d", i+1)
			}
			get(t, a.ImpressionURL, "203.0.113.150", phone)
			get(t, a.ImpressionURL, "203.0.113.150", phone) // the same view again does not count
		}
		if adFor(t, shopSlot, done, capped, phone) != nil {
			t.Fatal("shown a third time")
		}
		time.Sleep(3 * time.Second) // views read back from the database are the same views
		if adFor(t, shopSlot, done, who(51, false), phone) == nil {
			t.Fatal("the cap reached another shopper")
		}
		// A hash typed into the page, or signed with a wrong, old or expired token, is nobody.
		for _, forged := range []string{"&shopper=" + shopperID(50), shopToken("guess", obj{"sub": shopperID(50)}),
			shopToken(shopKey, obj{"sub": shopperID(50), "exp": time.Now().Unix() - 1}), shopToken(shopKey, obj{"sub": shopperID(50), "exp": time.Now().Unix() + 3600})} {
			if adFor(t, shopSlot, done, forged, phone) == nil {
				t.Error("believed", forged)
			}
		}
		// Views that another copy of the ad server saved count too.
		m := hmac.New(sha256.New, []byte(shopperSecret))
		m.Write([]byte("shopper\n" + shopperID(52)))
		if _, err := db.Exec(ctx, `insert into impressions (id, campaign_id, slot_id, price_paise, visitor_hash, device, hour_ist, shopper_hash)
			select gen_random_uuid(), $1, $2, 100, 'x', 'mobile', 0, $3 from generate_series(1, 2)`,
			tea, shopSlot, "s"+base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])); err != nil {
			t.Fatal(err)
		}
		eventually(t, 10*time.Second, "cap from other copies", func() bool {
			return adFor(t, shopSlot, done, who(52, false), phone) == nil
		})
	})

	t.Run("recommendations", func(t *testing.T) {
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(0, 0, ""))
		lamp := campaign("Brass lamp", 300, 1500_00)
		lamp["frequency_cap"] = 0
		lampID := mira.call(201, "POST", apiURL+"/api/campaigns", lamp)["id"].(string)
		// Tea bids more. People who clicked tea before are far likelier to click the lamp.
		model := func(weights string) {
			t.Helper()
			tmp := filepath.Join(bin, "model.tmp")
			if err := os.WriteFile(tmp, []byte(`{"version": 2, "intercept": -4, "weights": {`+weights+`}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tmp, filepath.Join(bin, "model.json")); err != nil {
				t.Fatal(err)
			}
		}
		model(fmt.Sprintf(`"clicked=%s>%s": 3`, tea, lampID))
		time.Sleep(5 * time.Second)
		title := func(n int, agreed bool) string {
			a := adFor(t, shopSlot, done, who(n, agreed), phone)
			if a == nil {
				return ""
			}
			if a.Personal != (a.Title == "Brass lamp") {
				t.Errorf("%s says personal is %v", a.Title, a.Personal)
			}
			return a.Title
		}
		click := func(n int, agreed bool) {
			t.Helper()
			a := adFor(t, shopSlot, done, who(n, agreed), phone)
			if a == nil || a.Title != "Assam tea" {
				t.Fatal("wanted the tea ad first", a)
			}
			ip := fmt.Sprintf("203.0.113.%d", n)
			get(t, a.ImpressionURL, ip, phone)
			time.Sleep(4 * time.Second) // so that the click is read after the view
			get(t, a.ClickURL, ip, phone)
		}
		click(60, true)
		click(61, false) // never agreed
		eventually(t, 10*time.Second, "an ad picked from an earlier click", func() bool { return title(60, true) == "Brass lamp" })
		for _, c := range []struct {
			n      int
			agreed bool
		}{{60, false}, {61, true}, {62, true}} {
			if got := title(c.n, c.agreed); got != "Assam tea" {
				t.Errorf("shopper %d, agreed %v, got %q", c.n, c.agreed, got)
			}
		}
		// Anyone can type these two into a page or a request.
		if a := adFor(t, shopSlot, done, "&personal=1&shopper="+shopperID(60), phone); a == nil || a.Title != "Assam tea" || a.Personal {
			t.Error("a stranger learned from someone's history", a)
		}

		// A shopper's history reaches another shop only when an admin checked both.
		var other, otherSlot string
		if err := db.QueryRow(ctx, `with p as (insert into publishers (name, domain, owner_id) select 'Other', 'other.example.com', owner_id from publishers where id = $1 returning id)
			insert into slots (publisher_id, name) select id, 'done' from p returning publisher_id::text, id::text`, shopSite).Scan(&other, &otherSlot); err != nil {
			t.Fatal(err)
		}
		otherKey := owner.call(200, "POST", apiURL+"/api/sites/"+other+"/shopper-key", obj{})["key"].(string)
		elsewhere := func() string {
			a := adFor(t, otherSlot, "https://other.example.com/", shopToken(otherKey, obj{"sub": shopperID(60), "personal": true}), phone)
			if a == nil {
				return ""
			}
			return a.Title
		}
		check := func(site string, checked bool) {
			t.Helper()
			nobody.call(200, "POST", apiURL+"/api/admin/publishers/"+site+"/checked", obj{"checked": checked}, "Authorization", "Bearer admin")
		}
		eventually(t, 10*time.Second, "the other shop", func() bool { return elsewhere() == "Assam tea" })
		check(other, true)
		time.Sleep(3 * time.Second)
		if got := elsewhere(); got != "Assam tea" {
			t.Error("history crossed from a shop that was not checked:", got)
		}
		check(shopSite, true)
		eventually(t, 10*time.Second, "history from another checked shop", func() bool { return elsewhere() == "Brass lamp" })

		open := adFor(t, shopSlot, done, who(60, true), phone)
		forget := func(want int, shopper string, key string) obj {
			t.Helper()
			return nobody.call(want, "POST", apiURL+"/api/admin/shoppers/forget", obj{"shopper": shopper}, "Authorization", "Bearer "+key)
		}
		forget(401, shopperID(60), "nope")
		forget(400, "+919800000060", "admin")
		time.Sleep(1100 * time.Millisecond) // tickets carry whole seconds
		if n := forget(200, shopperID(60), "admin")["views"]; n != 1.0 {
			t.Fatal("views forgotten:", n)
		}
		eventually(t, 10*time.Second, "a forgotten shopper", func() bool { return title(60, true) == "Assam tea" })
		get(t, open.ImpressionURL, "203.0.113.60", phone) // the ad that was already open
		var known, unnamed int
		if err := db.QueryRow(ctx, `select count(*) filter (where personal), count(*) filter (where shopper_hash is null)
			from impressions where slot_id = $1 and campaign_id = $2`, shopSlot, lampID).Scan(&known, &unnamed); err != nil || known != 0 || unnamed != 1 {
			t.Fatal("an open ad brought a forgotten shopper back", known, unnamed, err)
		}

		// With this secret, 65 is in the half whose history is used, and 66 is not.
		var ads []*adResult
		for _, n := range []int{65, 66} {
			a := adFor(t, shopSlot, done, who(n, true), phone)
			if a == nil || a.Title != "Assam tea" {
				t.Fatal("wanted the tea ad first", a)
			}
			get(t, a.ImpressionURL, fmt.Sprintf("203.0.113.%d", n), phone)
			ads = append(ads, a)
		}
		time.Sleep(4 * time.Second)
		for i, a := range ads {
			get(t, a.ClickURL, fmt.Sprintf("203.0.113.%d", 65+i), phone)
		}
		eventually(t, 10*time.Second, "history for one half", func() bool { return title(65, true) == "Brass lamp" })
		if got := title(66, true); got != "Assam tea" {
			t.Error("history was used for the other half:", got)
		}
		for _, n := range []int{65, 66} {
			get(t, adFor(t, shopSlot, done, who(n, true), phone).ImpressionURL, fmt.Sprintf("203.0.113.%d", n), phone)
		}
		test := nobody.call(200, "GET", apiURL+"/api/admin/history-test", nil, "Authorization", "Bearer admin")
		if on, off := test["on"].(obj), test["off"].(obj); on["views"] != 1.0 || off["views"] != 1.0 || test["numbers"].([]any)[0].(obj)["verdict"] != "too_early" {
			t.Error("the history test counts:", test)
		}
		model("")
		mira.call(200, "POST", apiURL+"/api/campaigns/"+lampID+"/status", obj{"status": "paused"})
	})

	t.Run("lift test", func(t *testing.T) {
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(0, 50, ""))
		time.Sleep(5 * time.Second)
		shown := map[int]bool{}
		for n := 200; n < 260; n++ {
			for range 2 {
				shown[n] = adFor(t, shopSlot, done, who(n, false), phone) != nil
			}
		}
		lift := func() obj { return mira.call(200, "GET", apiURL+"/api/campaigns/"+tea+"/lift", nil) }
		eventually(t, 10*time.Second, "both groups", func() bool { l := lift(); return l["shown"].(float64)+l["held"].(float64) == 60 })
		want := 0
		for _, s := range shown {
			if s {
				want++
			}
		}
		if l := lift(); l["shown"] != float64(want) || want < 15 || want > 45 {
			t.Fatalf("%v, but %d of 60 saw the ad", l, want)
		}
		ravi.call(404, "GET", apiURL+"/api/campaigns/"+tea+"/lift", nil)

		key := "Bearer " + mira.call(200, "POST", apiURL+"/api/conversion-key", obj{})["key"].(string)
		sale := func(want, n int, key, order string) obj {
			t.Helper()
			return nobody.call(want, "POST", apiURL+"/api/conversions", obj{"order_id": order, "shopper": shopperID(n), "amount_paise": 400_00}, "Authorization", key)
		}
		sale(401, 200, "Bearer nope", "S-1")
		nobody.call(400, "POST", apiURL+"/api/conversions", obj{"order_id": "S-0", "shopper": "+919876543210", "amount_paise": 1}, "Authorization", key)
		if sale(200, 200, key, "S-1")["new"] != true || sale(200, 200, key, "S-1")["new"] != false {
			t.Fatal("a repeated sale")
		}
		sale(200, 999, key, "S-2") // never in the test
		l := lift()
		if l["shown_bought"].(float64)+l["held_bought"].(float64) != 1 || (l["shown_bought"] == 1.0) != shown[200] || l["verdict"] != "too_early" {
			t.Fatal(l)
		}
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(0, 10, ""))
		if l := lift(); l["shown"] != 0.0 || l["held"] != 0.0 {
			t.Fatal("a new split keeps the old groups", l)
		}
	})

	t.Run("even pacing and pausing", func(t *testing.T) {
		owner.call(200, "PUT", apiURL+"/api/sites/"+shopSite, settings("paused", "chosen", 0))
		eventually(t, 10*time.Second, "paused site", func() bool { return adFor(t, shopSlot, done, "", phone) == nil })
		owner.call(200, "PUT", apiURL+"/api/sites/"+shopSite, settings("active", "chosen", 0))
		eventually(t, 10*time.Second, "resumed site", func() bool { return adFor(t, shopSlot, done, "", phone) != nil })
		// All but one bid is spent. Until late evening that is ahead of the day.
		if _, err := db.Exec(ctx, `update daily_spend set spent_paise = 1500_00 - 500 where campaign_id = $1`, tea); err != nil {
			t.Fatal(err)
		}
		even := teaAd(0, 0, "")
		even["pacing"] = "even"
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, even)
		if now := time.Now().In(time.FixedZone("IST", 19800)); now.Hour()*60+now.Minute() < 21*60+30 {
			eventually(t, 10*time.Second, "ad ahead of its pace", func() bool { return adFor(t, shopSlot, done, "", phone) == nil })
		}
		mira.call(200, "PUT", apiURL+"/api/campaigns/"+tea, teaAd(0, 0, ""))
		eventually(t, 10*time.Second, "ad that spends as fast as it can", func() bool { return adFor(t, shopSlot, done, "", phone) != nil })
	})

	t.Run("a shop that fakes clicks", func(t *testing.T) {
		admin := func(want int, path string, body any) obj {
			t.Helper()
			return nobody.call(want, "POST", apiURL+"/api/admin/publishers/"+path, body, "Authorization", "Bearer admin")
		}
		reasons := func() map[string]int {
			t.Helper()
			rows, err := db.Query(ctx, `select k.reason, count(*) from clicks k join impressions i on i.id = k.impression_id where i.slot_id = $1 group by 1`, shopSlot)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]int{}
			var reason string
			var n int
			if _, err := pgx.ForEachRow(rows, []any{&reason, &n}, func() error { out[reason] = n; return nil }); err != nil {
				t.Fatal(err)
			}
			return out
		}
		click := func(n int) {
			t.Helper()
			a := adFor(t, shopSlot, done, "", phone)
			if a == nil {
				t.Fatal("no ad")
			}
			ip := fmt.Sprintf("198.18.0.%d", n)
			get(t, a.ImpressionURL, ip, phone)
			get(t, a.ClickURL, ip, phone)
		}
		// An unchecked shop in its first month brings in little each day.
		admin(200, shopSite+"/checked", obj{"checked": false})
		if _, err := db.Exec(ctx, `update site_days set billed_paise = 1000_00 where publisher_id = $1`, shopSite); err != nil {
			t.Fatal(err)
		}
		click(1)
		if r := reasons(); r["site_limit"] != 1 {
			t.Fatal(r)
		}
		admin(200, shopSite+"/checked", obj{"checked": true})

		for n := range 25 {
			click(10 + n)
		}
		rate := func() (held bool) {
			t.Helper()
			if _, err := db.Exec(ctx, `select * from hold_strange_sites()`); err != nil {
				t.Fatal(err)
			}
			_ = db.QueryRow(ctx, `select held_at is not null from publishers where id = $1`, shopSite).Scan(&held)
			return
		}
		// Many views without clicks make the same clicks ordinary.
		quiet := `insert into impressions (id, campaign_id, slot_id, price_paise, visitor_hash, device, hour_ist)
			select gen_random_uuid(), $1, $2, 1, 'quiet', 'mobile', 0 from generate_series(1, 2000)`
		if _, err := db.Exec(ctx, quiet, tea, shopSlot); err != nil {
			t.Fatal(err)
		}
		if rate() {
			t.Fatal("held a shop with an ordinary click rate")
		}
		if _, err := db.Exec(ctx, `delete from impressions where visitor_hash = 'quiet'`); err != nil {
			t.Fatal(err)
		}
		open := adFor(t, shopSlot, done, "", phone)
		get(t, open.ImpressionURL, "198.18.0.99", phone)
		if !rate() {
			t.Fatal("not held")
		}
		get(t, open.ClickURL, "198.18.0.99", phone) // an ad that was already open
		if r := reasons(); r["site_held"] != 1 {
			t.Fatal(r)
		}
		owner.call(200, "PUT", apiURL+"/api/sites/"+shopSite, settings("active", "chosen", 0)) // does not end the hold
		eventually(t, 10*time.Second, "no ads in a held shop", func() bool { return adFor(t, shopSlot, done, "", phone) == nil })

		// Some of its clicks are on last month's invoice already.
		if _, err := db.Exec(ctx, `update clicks set created_at = created_at - interval '3 days' where billed`); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(ctx, `insert into documents (number, kind, advertiser_id, ref, about, seller, buyer, taxable_paise, cgst_paise, sgst_paise, igst_paise)
			select 'INV/TEST', 'tax_invoice', c.advertiser_id, c.advertiser_id || ':' || to_char(k.created_at at time zone 'Asia/Kolkata', 'YYYY-MM'), 'x', '{}', '{}', sum(k.price_paise), 1, 1, 0
			from clicks k join campaigns c on c.id = k.campaign_id where c.id = $1 and k.billed group by c.advertiser_id, 4`, tea); err != nil {
			t.Fatal(err)
		}
		before, billed := mira.balance(), int64(0)
		if err := db.QueryRow(ctx, `select sum(k.price_paise) from clicks k join impressions i on i.id = k.impression_id where i.slot_id = $1 and k.billed`, shopSlot).Scan(&billed); err != nil {
			t.Fatal(err)
		}
		if got := admin(200, shopSite+"/reverse", nil); got["paise"] != float64(billed) || mira.balance() != before+billed {
			t.Fatal(got, billed, before, mira.balance())
		}
		if got := admin(200, shopSite+"/reverse", nil); got["clicks"] != 0.0 {
			t.Fatal("reversed twice", got)
		}
		if d := mira.documents()[0]; d["kind"] != "credit_note" || d["taxable_paise"] != float64(billed) || d["igst_paise"] != 0.0 {
			t.Fatal(d)
		}
		var owed int64
		if err := db.QueryRow(ctx, `select balance_paise from publishers where id = $1`, shopSite).Scan(&owed); err != nil || owed != 0 {
			t.Fatal("the shop keeps", owed, err)
		}
		admin(200, shopSite+"/hold", obj{"held": false})
		admin(409, shopSite+"/reverse", nil)
		if rate() {
			t.Fatal("held again for the clicks that an admin has looked at")
		}
	})

	t.Run("floods are refused", func(t *testing.T) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		seen := map[int]int{}
		for range 400 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				status, _ := ask(t, slot, page, "", "198.51.100.99", phone)
				mu.Lock()
				seen[status]++
				mu.Unlock()
			}()
		}
		wg.Wait()
		if seen[429] == 0 || seen[200]+seen[204] < 200 {
			t.Fatal(seen)
		}
	})

	t.Run("live keys refuse demo settings", func(t *testing.T) {
		cmd := exec.Command(filepath.Join(bin, "api"))
		cmd.Env = append(append(os.Environ(), apiEnv...), "RAZORPAY_KEY_ID=rzp_live_x", "LISTEN_ADDR=127.0.0.1:0")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "https://") || !strings.Contains(string(out), "RAZORPAY_BASE_URL") {
			t.Fatalf("%v %s", err, out)
		}
	})

	t.Run("example secrets are refused", func(t *testing.T) {
		for _, c := range []struct{ bin, setting string }{
			{filepath.Join(bin, "api"), "ADMIN_TOKEN=change-me"},
			{filepath.Join(bin, "api"), "SHOPPER_SECRET=change-me-too-at-least-32-random-characters"},
			{filepath.Join(bin, "api"), "DATABASE_URL=postgres://ads:change-me@127.0.0.1:1/ads"},
			{os.Getenv("ADSERVER_BIN"), "TOKEN_SECRET=change-me-to-at-least-32-random-characters"},
		} {
			cmd := exec.Command(c.bin)
			cmd.Env = append(append(os.Environ(), apiEnv...), "TOKEN_SECRET=0123456789abcdef0123456789abcdef", "LISTEN_ADDR=127.0.0.1:0", "METRICS_ADDR=127.0.0.1:0", c.setting)
			if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "still the example value") {
				t.Errorf("%s: %v %s", c.setting, err, out)
			}
		}
	})

	t.Run("lost payment is found", func(t *testing.T) {
		eventually(t, 45*time.Second, "reconciliation", func() bool { return lost.balance() == 700_00 })
	})

	t.Run("metrics", func(t *testing.T) {
		for address, want := range map[string]string{
			"http://127.0.0.1:19100/metrics": "api_wallets_not_matching_ledger 0",
			"http://127.0.0.1:19101/metrics": `adserver_clicks_total{verdict="billed"}`,
		} {
			if _, _, b := get(t, address, "", phone); !strings.Contains(string(b), want) {
				t.Errorf("%s has no %s", address, want)
			}
		}
		if status, _, _ := get(t, apiURL+"/metrics", "", phone); status != 404 {
			t.Errorf("metrics are public: %d", status)
		}
	})

	t.Run("ledger adds up", func(t *testing.T) {
		var wrong int
		if err := db.QueryRow(ctx, `select count(*) from advertisers a where balance_paise <>
			(select coalesce(sum(amount_paise), 0) from ledger where advertiser_id = a.id)`).Scan(&wrong); err != nil || wrong != 0 {
			t.Fatalf("%d wallets differ from the ledger (%v)", wrong, err)
		}
	})
}
