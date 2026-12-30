package gst

import "testing"

func TestGSTIN(t *testing.T) {
	const good = "27AAPFU0939F1ZV" // widely published sample number
	if !ValidGSTIN(good) {
		t.Error("refused a valid GSTIN")
	}
	for _, s := range []string{"", "27AAPFU0939F1ZW", "27AAPFU0993F1ZV", "99AAPFU0939F1ZV", "27aapfu0939f1zv", good + "0"} {
		if ValidGSTIN(s) {
			t.Errorf("accepted %q", s)
		}
	}
	p := Party{Name: "x", Address: "y", StateCode: "03", GSTIN: good}
	if p.Check() == nil {
		t.Error("accepted a GSTIN from another state")
	}
}

func TestTax(t *testing.T) {
	if got := On(1000_00, "03", "03"); got != (Tax{CGST: 90_00, SGST: 90_00}) {
		t.Error(got)
	}
	if got := On(1000_00, "03", "27"); got != (Tax{IGST: 180_00}) {
		t.Error(got)
	}
	if got := On(105, "03", "27").Total(); got != 19 {
		t.Error(got)
	}
}
