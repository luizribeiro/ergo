package webpush

import "testing"

func TestIsHighlight(t *testing.T) {
	testCases := []struct {
		text string
		nick string
		want bool
	}{
		{"lu", "lu", true},
		{"lu: hi", "lu", true},
		{"hi lu", "lu", true},
		{"hi lu!", "lu", true},
		{"(lu) hi", "lu", true},
		{"thanks lu, bye", "lu", true},
		{"@lu hi", "lu", true},
		{"hi lú", "lu", false},
		{"é lu é", "lu", true},
		{"élu", "lu", false},
		{"lué", "lu", false},
		{"olá josé!", "josé", true},
		{"josézinho", "josé", false},
		{"", "lu", false},
		{"hi", "", false},

		{"lulu", "lu", false},
		{"lulu: hi", "lu", false},
		{"lulul", "lu", false},
		{"blu", "lu", false},
		{"lu2", "lu", false},
		{"lu-lu", "lu", false},
		{"lu_lu", "lu", false},
		{"lu|lu", "lu", false},
		{"lu|away", "lu", false},

		{"lulu: hi lu", "lu", true},
		{"lu-lu lu", "lu", true},

		{"https://x/lu", "lu", false},
		{"see https://x/lu ok", "lu", false},
		{"https://x/lulu", "lu", false},
		{"https://x/lu/lu", "lu", false},
		{"https://lu.example/lu?q=lu#lu", "lu", false},
		{"https://x/lu lu", "lu", true},
		{"https://x/lulu, lu", "lu", true},

		{"x^^^", "^^", true},
		{"x^^y", "^^", false},
	}

	for _, tc := range testCases {
		if got := IsHighlight(tc.text, tc.nick); got != tc.want {
			t.Errorf("IsHighlight(%q, %q) = %v, want %v", tc.text, tc.nick, got, tc.want)
		}
	}
}
