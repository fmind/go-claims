package claims_test

import (
	"encoding/json/v2"
	"fmt"

	"github.com/fmind/go-claims"
	"github.com/fmind/go-claims/report"
)

func ExampleMask() {
	fmt.Println(claims.Mask("synth-token-1234"))
	// Output: ***
}

func Example_schema() {
	var doc struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(report.Schema(), &doc); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(doc.Title)
	// Output: go-claims v3 report
}
