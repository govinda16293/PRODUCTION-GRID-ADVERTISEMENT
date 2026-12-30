package policy

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestReview(t *testing.T) {
	const ok = "https://shop.example.in/sale"
	for _, c := range []struct{ title, body, landing, want string }{
		{"Fresh chai at your door", "Order before 6 pm. Free delivery in Patiala.", ok, Approved},
		{"UPI and NEFT accepted", "Pay on SBI, HDFC or ICICI.", ok, Approved},
		{"Order 1234567890123 shipped", "Track it online.", ok, Approved},
		{"Guaranteed monthly returns", "Invest now.", ok, Rejected},
		{"Paisa double in 21 days", "Join today.", ok, Rejected},
		{"Call 98765 43210", "Home tutors.", ok, Pending},
		{"Call +91-9876543210", "Home tutors.", ok, Pending},
		{"Sale!!!", "Shoes from 499.", ok, Pending},
		{"HUGE SALE TODAY ONLY", "Shoes from 499.", ok, Pending},
		{"Shoe sale", "From 499.", "https://bit.ly/abc", Pending},
		{"Shoe sale", "From 499.", "https://203.0.113.9/x", Pending},
		{"Gu@r4nteed returns", "Invest now.", ok, Rejected},
		{"𝐆𝐮𝐚𝐫𝐚𝐧𝐭𝐞𝐞𝐝 returns", "Invest now.", ok, Rejected},
		{"Guaran\u200bteed returns", "Invest now.", ok, Rejected},
		{"पैसा डबल 21 दिन में", "आज ही जुड़ें।", ok, Rejected},
		{"असली विलो बैट, ₹1,499 से", "पूरे पंजाब में डिलीवरी।", ok, Approved},
		{"Samsung S24 and iPhone 13", "From ₹40,000 at shop4u@home.", ok, Approved},
		{"Casino night!!", "Play.", ok, Rejected},
	} {
		if got, notes := Review(c.title, c.body, c.landing, nil); got != c.want {
			t.Errorf("%q: got %s %v, want %s", c.title, got, notes, c.want)
		}
	}
}

func TestAdminRules(t *testing.T) {
	r, err := NewRule("copy", `crypto|bitcoin`, Pending, "Mentions crypto")
	if err != nil {
		t.Fatal(err)
	}
	l, err := NewRule("landing", `\.xyz(/|$)`, Rejected, "Blocked domain ending")
	if err != nil {
		t.Fatal(err)
	}
	for landing, want := range map[string]string{"https://a.in": Pending, "https://a.xyz/": Rejected} {
		if got, notes := Review("Buy BITCOIN", "x", landing, []Rule{r, l}); got != want {
			t.Errorf("%s: %s %v", landing, got, notes)
		}
	}
}

func TestCompileRefuses(t *testing.T) {
	for _, p := range []string{"", "(", `(?=x)`, `\Qa.b\E`, `[a-z&&b]`, strings.Repeat("a", MaxPatternLength+1)} {
		if _, err := Compile([]string{p}); err == nil {
			t.Errorf("accepted %q", p)
		}
	}
	if _, err := Compile(make([]string, MaxPatterns+1)); err == nil {
		t.Error("accepted too many patterns")
	}
}

// The Rust ad server runs the same file, so both services agree on targeting.
func TestTargetingContract(t *testing.T) {
	raw, err := os.ReadFile("../../../contracts/targeting.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Page             string
		Include, Exclude []string
		Match            bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		page, err := PageKey(c.Page)
		if err != nil {
			t.Fatal(err)
		}
		in, err := Compile(c.Include)
		if err != nil {
			t.Fatal(err)
		}
		ex, err := Compile(c.Exclude)
		if err != nil {
			t.Fatal(err)
		}
		if got := Matches(page, in, ex); got != c.Match {
			t.Errorf("%s in=%v ex=%v: got %v", c.Page, c.Include, c.Exclude, got)
		}
	}
}
