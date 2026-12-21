package claims_test

import (
	"encoding/json/v2"
	"fmt"

	"github.com/fmind/go-claims"
)

func ExampleMask() {
	fmt.Println(claims.Mask("synth-token-1234"))
	// Output: ***
}

func ExampleSchema() {
	var doc struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(claims.Schema(), &doc); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(doc.Title)
	// Output: go-claims v1 report
}
