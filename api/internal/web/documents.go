package web

import (
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"adplatform/api/internal/gst"
)

//go:embed document.html
var documentHTML string

var ist = time.FixedZone("IST", 5*3600+1800)

var documentPage = template.Must(template.New("document").Funcs(template.FuncMap{
	"rupees": rupees,
	"date":   func(t time.Time) string { return t.In(ist).Format("2 January 2006") },
	"states": func(code string) string { return gst.States[code] },
}).Parse(documentHTML))

// rupees writes paise the Indian way, such as 1,23,456.78.
func rupees(paise int64) string {
	whole, sign := fmt.Sprint(max(paise, -paise)/100), ""
	if paise < 0 {
		sign = "-"
	}
	if n := len(whole); n > 3 {
		head, out := whole[:n-3], ""
		for len(head) > 2 {
			out, head = ","+head[len(head)-2:]+out, head[:len(head)-2]
		}
		whole = head + out + "," + whole[n-3:]
	}
	return fmt.Sprintf("%s₹%s.%02d", sign, whole, max(paise, -paise)%100)
}

var documentTitles = map[string]string{
	"receipt_voucher": "Receipt voucher", "refund_voucher": "Refund voucher", "tax_invoice": "Tax invoice", "credit_note": "Credit note",
}

type document struct {
	ID       string    `json:"id"`
	Number   string    `json:"number"`
	Kind     string    `json:"kind"`
	About    string    `json:"about"`
	Taxable  int64     `json:"taxable_paise"`
	CGST     int64     `json:"cgst_paise"`
	SGST     int64     `json:"sgst_paise"`
	IGST     int64     `json:"igst_paise"`
	IssuedAt time.Time `json:"issued_at"`
}

func (a *App) listDocuments(w http.ResponseWriter, r *http.Request, id string) error {
	rows, err := a.db.Query(r.Context(), `select id::text, number, kind, about, taxable_paise, cgst_paise, sgst_paise, igst_paise, issued_at
		from documents where advertiser_id = $1 order by issued_at desc limit 100`, id)
	if err != nil {
		return err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[document])
	if err != nil {
		return err
	}
	return reply(w, http.StatusOK, emptyNotNull(out))
}

// showDocument is a page made for printing or saving as PDF. It uses the names
// and addresses as they were on the day of issue.
func (a *App) showDocument(w http.ResponseWriter, r *http.Request, id string) error {
	doc := r.PathValue("id")
	if uuid.Validate(doc) != nil {
		return errNotFound
	}
	var d struct {
		document
		Title, SAC    string
		Seller, Buyer gst.Party
		Total         int64
	}
	err := a.db.QueryRow(r.Context(), `select id::text, number, kind, about, taxable_paise, cgst_paise, sgst_paise, igst_paise, issued_at, seller, buyer
		from documents where id = $1 and advertiser_id = $2`, doc, id).
		Scan(&d.ID, &d.Number, &d.Kind, &d.About, &d.Taxable, &d.CGST, &d.SGST, &d.IGST, &d.IssuedAt, &d.Seller, &d.Buyer)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	d.Title, d.SAC, d.Total = documentTitles[d.Kind], gst.SAC, d.Taxable+d.CGST+d.SGST+d.IGST
	var page strings.Builder
	if err := documentPage.Execute(&page, d); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, err = w.Write([]byte(page.String()))
	return err
}
