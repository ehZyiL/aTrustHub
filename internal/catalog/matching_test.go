package catalog

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSharedAndroidMatchingContract(t *testing.T) {
	data, err := os.ReadFile("testdata/matching-contract.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Query   string
		Fields  []string
		Matches bool
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if Matches(c.Query, c.Fields...) != c.Matches {
			t.Fatal(c)
		}
	}
}
