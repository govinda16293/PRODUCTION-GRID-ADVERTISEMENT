// Package gst works out tax on wallet top-ups and checks GST numbers.
package gst

import (
	"fmt"
	"regexp"
	"strings"
)

// SAC is the service code for selling internet advertising space, taxed at 18%.
const SAC = "998365"

var States = map[string]string{
	"01": "Jammu and Kashmir", "02": "Himachal Pradesh", "03": "Punjab", "04": "Chandigarh", "05": "Uttarakhand",
	"06": "Haryana", "07": "Delhi", "08": "Rajasthan", "09": "Uttar Pradesh", "10": "Bihar", "11": "Sikkim",
	"12": "Arunachal Pradesh", "13": "Nagaland", "14": "Manipur", "15": "Mizoram", "16": "Tripura", "17": "Meghalaya",
	"18": "Assam", "19": "West Bengal", "20": "Jharkhand", "21": "Odisha", "22": "Chhattisgarh", "23": "Madhya Pradesh",
	"24": "Gujarat", "26": "Dadra and Nagar Haveli and Daman and Diu", "27": "Maharashtra", "29": "Karnataka", "30": "Goa",
	"31": "Lakshadweep", "32": "Kerala", "33": "Tamil Nadu", "34": "Puducherry", "35": "Andaman and Nicobar Islands",
	"36": "Telangana", "37": "Andhra Pradesh", "38": "Ladakh",
}

// Party is a buyer or seller as printed on a tax document.
type Party struct {
	Name      string `json:"name"`
	Address   string `json:"address"`
	StateCode string `json:"state_code"`
	GSTIN     string `json:"gstin"`
}

func (p Party) State() string { return States[p.StateCode] }

// Check tidies the party and explains the first problem it finds.
func (p *Party) Check() error {
	p.Name, p.Address = strings.TrimSpace(p.Name), strings.TrimSpace(p.Address)
	p.GSTIN = strings.ToUpper(strings.TrimSpace(p.GSTIN))
	switch {
	case p.Name == "" || len([]rune(p.Name)) > 120:
		return fmt.Errorf("Enter the legal name, up to 120 characters")
	case p.Address == "" || len([]rune(p.Address)) > 300:
		return fmt.Errorf("Enter the billing address, up to 300 characters")
	case p.State() == "":
		return fmt.Errorf("Choose a state")
	case p.GSTIN != "" && !ValidGSTIN(p.GSTIN):
		return fmt.Errorf("That GSTIN is not valid. Check it for typing mistakes.")
	case p.GSTIN != "" && p.GSTIN[:2] != p.StateCode:
		return fmt.Errorf("That GSTIN belongs to %s. Choose the same state.", States[p.GSTIN[:2]])
	}
	return nil
}

var gstinPattern = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)

const digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// ValidGSTIN checks the shape, the state and the check character at the end.
func ValidGSTIN(s string) bool {
	if !gstinPattern.MatchString(s) || States[s[:2]] == "" {
		return false
	}
	sum := 0
	for i := range 14 {
		v := strings.IndexByte(digits, s[i]) * (1 + i%2)
		sum += v/36 + v%36
	}
	return digits[(36-sum%36)%36] == s[14]
}

type Tax struct {
	CGST int64 `json:"cgst_paise"`
	SGST int64 `json:"sgst_paise"`
	IGST int64 `json:"igst_paise"`
}

func (t Tax) Total() int64 { return t.CGST + t.SGST + t.IGST }

// On returns 18% of an amount: half central and half state tax within one state,
// otherwise integrated tax.
func On(paise int64, sellerState, buyerState string) Tax {
	if sellerState == buyerState {
		half := (paise*9 + 50) / 100
		return Tax{CGST: half, SGST: half}
	}
	return Tax{IGST: (paise*18 + 50) / 100}
}
