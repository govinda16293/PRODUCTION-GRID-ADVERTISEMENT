// Command fakerazorpay stands in for Razorpay on a developer's machine, so the
// whole top-up flow works without an account. It moves no money. Never deploy it.
package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"adplatform/api/internal/razorpay"
)

type server struct {
	mu            sync.Mutex
	orders        map[string]razorpay.Order
	payments      map[string]razorpay.Payment
	keyID, secret string
	webhookURL    string
	webhookSecret string
}

func main() {
	s := &server{
		orders: map[string]razorpay.Order{}, payments: map[string]razorpay.Payment{},
		keyID: os.Getenv("RAZORPAY_KEY_ID"), secret: os.Getenv("RAZORPAY_KEY_SECRET"),
		webhookURL: os.Getenv("WEBHOOK_URL"), webhookSecret: os.Getenv("RAZORPAY_WEBHOOK_SECRET"),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/orders", s.auth(s.createOrder))
	mux.HandleFunc("GET /v1/payments/{id}", s.auth(s.payment))
	mux.HandleFunc("GET /v1/orders/{id}/payments", s.auth(s.orderPayments))
	mux.HandleFunc("GET /checkout.js", checkoutJS)
	mux.HandleFunc("OPTIONS /fake/pay", s.pay)
	mux.HandleFunc("POST /fake/pay", s.pay)
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8090"
	}
	log.Printf("FAKE Razorpay on %s. For development only.", addr)
	log.Fatal((&http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}

func newID(prefix string) string {
	b := make([]byte, 7)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u, p, _ := r.BasicAuth(); u != s.keyID || p != s.secret {
			send(w, 401, map[string]any{"error": map[string]string{"code": "BAD_REQUEST_ERROR", "description": "Authentication failed"}})
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		h(w, r)
	}
}

func (s *server) createOrder(w http.ResponseWriter, r *http.Request) {
	var o razorpay.Order
	if err := json.NewDecoder(r.Body).Decode(&o); err != nil || o.Amount < 100 || o.Currency != "INR" {
		send(w, 400, map[string]any{"error": map[string]string{"code": "BAD_REQUEST_ERROR", "description": "Bad order"}})
		return
	}
	o.ID = newID("order_")
	s.orders[o.ID] = o
	send(w, 200, o)
}

func (s *server) payment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.payments[r.PathValue("id")]
	if !ok {
		send(w, 400, map[string]any{"error": map[string]string{"code": "BAD_REQUEST_ERROR", "description": "The id provided does not exist"}})
		return
	}
	send(w, 200, p)
}

func (s *server) orderPayments(w http.ResponseWriter, r *http.Request) {
	items := []razorpay.Payment{}
	for _, p := range s.payments {
		if p.OrderID == r.PathValue("id") {
			items = append(items, p)
		}
	}
	send(w, 200, map[string]any{"entity": "collection", "count": len(items), "items": items})
}

// pay is what a customer paying in Checkout does. Set "silent" to skip the
// webhook, as if it had been lost.
func (s *server) pay(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	if r.Method == http.MethodOptions {
		return
	}
	var in struct {
		OrderID string `json:"order_id"`
		Silent  bool   `json:"silent"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	s.mu.Lock()
	o, ok := s.orders[in.OrderID]
	if !ok {
		s.mu.Unlock()
		http.Error(w, "no such order", 404)
		return
	}
	p := razorpay.Payment{ID: newID("pay_"), OrderID: o.ID, Amount: o.Amount, Currency: "INR", Status: "captured", Captured: true}
	s.payments[p.ID] = p
	s.mu.Unlock()
	if !in.Silent && s.webhookURL != "" {
		go s.sendWebhook(p)
	}
	send(w, 200, map[string]string{
		"razorpay_order_id": o.ID, "razorpay_payment_id": p.ID,
		"razorpay_signature": razorpay.Sign(s.secret, []byte(o.ID+"|"+p.ID)),
	})
}

func (s *server) sendWebhook(p razorpay.Payment) {
	body, _ := json.Marshal(map[string]any{
		"event": "payment.captured", "payload": map[string]any{"payment": map[string]any{"entity": p}},
	})
	req, err := http.NewRequest(http.MethodPost, s.webhookURL, bytes.NewReader(body))
	if err != nil {
		log.Print(err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Razorpay-Signature", razorpay.Sign(s.webhookSecret, body))
	req.Header.Set("X-Razorpay-Event-Id", newID("evt"))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Print(err)
		return
	}
	res.Body.Close()
}

func checkoutJS(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript")
	_, _ = w.Write([]byte(`(() => {
  const base = new URL(document.currentScript.src).origin;
  window.Razorpay = class {
    constructor(options) { this.options = options; }
    on() {}
    open() {
      const box = document.createElement("dialog");
      box.style.cssText = "padding:24px;border:0;max-width:340px;font:16px/1.4 sans-serif";
      const text = document.createElement("p");
      text.textContent = "Pretend checkout for \u20b9" + (this.options.amount / 100).toLocaleString("en-IN") + ". No money moves.";
      const pay = document.createElement("button");
      pay.textContent = "Pretend to pay";
      const close = document.createElement("button");
      close.textContent = "Cancel";
      pay.onclick = async () => {
        const res = await fetch(base + "/fake/pay", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ order_id: this.options.order_id }),
        });
        box.remove();
        this.options.handler(await res.json());
      };
      close.onclick = () => { box.remove(); this.options.modal?.ondismiss?.(); };
      box.append(text, pay, " ", close);
      document.body.append(box);
      box.showModal();
    }
  };
})();
`))
}
