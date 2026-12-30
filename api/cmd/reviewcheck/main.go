// Command reviewcheck reviews ads from standard input, a JSON list of
// [headline, text, landing page], so other languages can compare their rules.
package main

import (
	"encoding/json"
	"log"
	"os"

	"adplatform/api/internal/policy"
)

func main() {
	var ads [][3]string
	if err := json.NewDecoder(os.Stdin).Decode(&ads); err != nil {
		log.Fatal(err)
	}
	type verdict struct {
		Status string   `json:"status"`
		Notes  []string `json:"notes"`
	}
	out := []verdict{}
	for _, a := range ads {
		status, notes := policy.Review(a[0], a[1], a[2], nil)
		out = append(out, verdict{status, notes})
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		log.Fatal(err)
	}
}
