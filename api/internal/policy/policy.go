// Package policy holds the regex rules for ad copy and page targeting.
//
// Go's regexp and Rust's regex crate both match in linear time, so a pattern
// typed by an advertiser cannot hang either service.
package policy

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const (
	Approved = "approved"
	Pending  = "pending"
	Rejected = "rejected"

	MaxPatterns      = 20
	MaxPatternLength = 200
)

type rule struct {
	re     *regexp.Regexp
	result string
	note   string
}

var copyRules = []rule{
	{regexp.MustCompile(`(?i)\b(?:guaranteed|assured|risk[\s-]*free)\s+(?:\w+\s+)?(?:returns?|profits?|income)\b`), Rejected, "Promises guaranteed returns"},
	{regexp.MustCompile(`(?i)\b(?:double\s+your\s+money|pais[ae]\s+double)\b`), Rejected, "Promises to double money"},
	{regexp.MustCompile(`(?i)\b(?:satta|matka|casino|betting)\b`), Rejected, "Advertises gambling"},
	{regexp.MustCompile(`(?i)\b(?:miracle|100\s*%)\s+cure\b`), Rejected, "Makes a medical cure claim"},
	// Go's \b only knows Latin letters, so the Hindi patterns do without it.
	{regexp.MustCompile(`पैस[ाे]\s*(?:डबल|दोगुन[ाे])`), Rejected, "Promises to double money"},
	{regexp.MustCompile(`(?:गारंटीड|गारंटी|पक्का)\s*(?:रिटर्न|मुनाफ़?ा|कमाई)`), Rejected, "Promises guaranteed returns"},
	{regexp.MustCompile(`सट्टा|मटका|जुआ`), Rejected, "Advertises gambling"},
	{regexp.MustCompile(`(?i)\bk[\s.]*y[\s.]*c\b[^.!?\n]{0,40}\b(?:expir\w*|suspend\w*|block\w*|deactivat\w*|khatam|band)\b`), Rejected, "Warns about KYC like a fake bank message"},
	{regexp.MustCompile(`(?i)\b(?:account|khata|card|sim|number|upi)\s+(?:\w+\s+){0,3}(?:block\w*|suspend\w*|deactivat\w*|band\s+ho)\b`), Rejected, "Threatens to block an account like a fake bank message"},
	{regexp.MustCompile(`(?i)\b(?:share|send|tell|enter|batao|bhej\w*|daal\w*)\s+(?:\w+\s+){0,3}(?:otp|cvv|pin|password)\b`), Rejected, "Asks for an OTP, PIN or password"},
	{regexp.MustCompile(`(?i)\b(?:loan|credit)s?\b[^.!?\n]{0,40}\b(?:(?:no|without|bina)\s+(?:cibil|documents?|papers?|credit\s+check|kagaz)|bad\s+credit)\b|\b(?:no|without|bina)\s+(?:cibil|documents?|credit\s+check)\b[^.!?\n]{0,30}\bloans?\b`), Rejected, "Offers a loan without checks"},
	{regexp.MustCompile(`(?i)\b(?:you(?:\s+have|\'ve)?\s+won|lottery|lucky\s+draw|claim\s+your\s+prize|aap\s+jeet)\b`), Rejected, "Says that people won something"},
	{regexp.MustCompile(`(?i)\b(?:rummy|poker|teen\s*patti|fantasy\s+(?:cricket|league|team)s?|real\s+money\s+games?)\b`), Rejected, "Advertises games for real money"},
	{regexp.MustCompile(`(?i)\b(?:whisk(?:e)?y|vodka|beer|liquor|daaru|gutkha|pan\s*masala|cigarettes?|tobacco|hookah|vapes?|e-?cigarettes?)\b`), Rejected, "Advertises alcohol or tobacco"},
	{regexp.MustCompile(`(?i)\b(?:cures?|ilaaj|treats?)\s+(?:\w+\s+){0,2}(?:cancer|diabetes|sugar|asthma|baldness|impotence|arthritis|covid)\b`), Rejected, "Makes a medical cure claim"},
	{regexp.MustCompile(`(?i)केवाईसी|(?:खाता|कार्ड|सिम)\s*(?:\S+\s+){0,2}(?:बंद|ब्लॉक)`), Rejected, "Warns about KYC or a blocked account like a fake bank message"},
	{regexp.MustCompile(`(?i)लॉटरी|इनाम\s*जीत|रम्मी|तीन\s*पत्ती`), Rejected, "Advertises gambling"},
	{regexp.MustCompile(`(?i)शराब|गुटखा|सिगरेट|तंबाकू|तम्बाकू`), Rejected, "Advertises alcohol or tobacco"},
	{regexp.MustCompile(`(?i)\b(?:e?-?k[\s.]*y[\s.]*c|aadhaa?r|pan\s+card)\b`), Pending, "Mentions KYC or an identity document"},
	{regexp.MustCompile(`(?i)\bloans?\b|\bcredit\s+cards?\b|\budhaar?\b|लोन|कर्ज़?`), Pending, "Offers credit, so a person checks the lender"},
	{regexp.MustCompile(`(?i)\b(?:crypto\w*|bitcoin|forex|binary\s+options?|stock\s+tips?|multibagger|trading\s+(?:app|course|tips?|signals?)|sip|mutual\s+funds?|invest\w*)\b|निवेश`), Pending, "Offers an investment"},
	{regexp.MustCompile(`(?i)\b(?:earn|kamao|kamaye\w*)\s+(?:\w+\s+){0,2}(?:₹|rs\.?|inr)?\s*\d|\bwork\s+from\s+home\b|घर\s*बैठे\s*कमा`), Pending, "Promises income"},
	{regexp.MustCompile(`(?i)\b(?:weight\s+loss|lose\s+\d+\s*kgs?|sex\w*|viagra|abortion|fairness)\b`), Pending, "Makes a health or body claim"},
	{regexp.MustCompile(`(?i)\b(?:rbi|reserve\s+bank|uidai|income\s+tax\s+department|police|govt|government)\b|सरकारी`), Pending, "Speaks for the government"},
	{regexp.MustCompile(`(?:^|\D)(?:\+?91[\s-]?|0)?[6-9]\d{4}[\s-]?\d{5}(?:\D|$)`), Pending, "Contains a phone number"},
	{regexp.MustCompile(`[!?]{2,}`), Pending, "Repeats punctuation"},
	{regexp.MustCompile(`\b[A-Z]{4,}(?:\s+[A-Z]{3,}){2,}\b`), Pending, "Mostly written in capitals"},
}

var landingRules = []rule{
	{regexp.MustCompile(`(?i)^https://(?:www\.)?(?:bit\.ly|tinyurl\.com|t\.co|goo\.gl|cutt\.ly|is\.gd)(?:/|$)`), Pending, "Landing page is a shortened link"},
	{regexp.MustCompile(`^https://(?:\d{1,3}\.){3}\d{1,3}(?:[:/]|$)`), Pending, "Landing page is a bare IP address"},
}

// Rule is a regex rule that an admin added.
type Rule struct {
	Landing bool // look at the landing page address instead of the copy
	Re      *regexp.Regexp
	Result  string
	Note    string
}

// NewRule compiles an admin's pattern. Capitals do not matter.
func NewRule(field, pattern, result, note string) (Rule, error) {
	res, err := Compile([]string{pattern})
	if err != nil {
		return Rule{}, err
	}
	return Rule{Landing: field == "landing", Re: res[0], Result: result, Note: note}, nil
}

// Review decides whether an ad can run, needs a person, or is refused.
func Review(title, body, landingURL string, extra []Rule) (status string, notes []string) {
	status, notes = Approved, []string{}
	apply := func(re *regexp.Regexp, result, note string, texts ...string) {
		for _, text := range texts {
			if !re.MatchString(text) {
				continue
			}
			notes = append(notes, note)
			if result == Rejected || status == Approved {
				status = result
			}
			return
		}
	}
	plain := Plain(title + "\n" + body)
	copies := []string{plain, unmask(plain)}
	for _, r := range copyRules {
		apply(r.re, r.result, r.note, copies...)
	}
	for _, r := range landingRules {
		apply(r.re, r.result, r.note, landingURL)
	}
	for _, r := range extra {
		if r.Landing {
			apply(r.Re, r.Result, r.Note, landingURL)
		} else {
			apply(r.Re, r.Result, r.Note, copies...)
		}
	}
	return status, notes
}

// Plain undoes styled letters such as 𝐠𝐮𝐚𝐫𝐚𝐧𝐭𝐞𝐞𝐝 and drops invisible characters,
// so they cannot be used to slip a word past a pattern.
func Plain(s string) string {
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, norm.NFKC.String(s)))
}

var (
	masked  = regexp.MustCompile(`[A-Za-z@$][A-Za-z0-9@$]*[@$0134][A-Za-z0-9@$]*[A-Za-z]`)
	letters = strings.NewReplacer("@", "a", "$", "s", "0", "o", "1", "i", "3", "e", "4", "a")
)

// unmask turns "gu@r4nteed" back into "guaranteed".
func unmask(s string) string { return masked.ReplaceAllStringFunc(s, letters.Replace) }

// These mean different things in Go and Rust, so neither service accepts them.
var notPortable = regexp.MustCompile(`\\[QEC]|&&|~~|--`)

// Compile checks advertiser patterns the way the ad server will read them.
func Compile(patterns []string) ([]*regexp.Regexp, error) {
	if len(patterns) > MaxPatterns {
		return nil, fmt.Errorf("use at most %d patterns", MaxPatterns)
	}
	out := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			return nil, fmt.Errorf("a pattern is empty")
		}
		if len(p) > MaxPatternLength {
			return nil, fmt.Errorf("a pattern is longer than %d characters", MaxPatternLength)
		}
		if notPortable.MatchString(p) {
			return nil, fmt.Errorf(`pattern %q uses \Q, \E, \C, &&, ~~ or --, which are not supported`, p)
		}
		re, err := regexp.Compile("(?i)" + p)
		if err != nil {
			return nil, fmt.Errorf("pattern %q is not valid: %w", p, err)
		}
		out = append(out, re)
	}
	return out, nil
}

// PageKey is the text that patterns are matched against: the page address with
// a lower-case host and without its #fragment.
func PageKey(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("enter a full page address, such as https://example.com/news")
	}
	u.Host, u.Fragment, u.RawFragment, u.User = strings.ToLower(u.Host), "", "", nil
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String(), nil
}

// Matches applies the targeting rule: any exclude wins; no includes means all pages.
func Matches(page string, include, exclude []*regexp.Regexp) bool {
	for _, re := range exclude {
		if re.MatchString(page) {
			return false
		}
	}
	for _, re := range include {
		if re.MatchString(page) {
			return true
		}
	}
	return len(include) == 0
}
