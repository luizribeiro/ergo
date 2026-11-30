package webpush

import (
	"strings"
	"testing"
)

func TestIsHighlight(t *testing.T) {
	for _, tc := range []struct {
		text string
		nick string
		want bool
	}{
		{"shivaram: hi", "shivaram", true},
		{"hi shivaram", "shivaram", true},
		{"hi, shivaram!", "shivaram", true},
		{"(shivaram)", "shivaram", true},
		{"hi shivaramX", "shivaram", false},
		{"hi shivaram_", "shivaram", false},
		{"hi shivaram|away", "shivaram", false},
		{"hi -shivaram", "shivaram", false},
		{"hi xshivaram", "shivaram", false},
		{"see https://shivaram.example.com", "shivaram", false},
		{"see https://shivaram.example.com shivaram", "shivaram", true},
		{"hi shivaramx and shivaram", "shivaram", true},
		{"hi everyone", "shivaram", false},
		{"hi everyone", "", false},
	} {
		if got := IsHighlight(tc.text, tc.nick); got != tc.want {
			t.Errorf("IsHighlight(%q, %q) = %t, want %t", tc.text, tc.nick, got, tc.want)
		}
	}
}

func TestIsHighlightForClient(t *testing.T) {
	for _, tc := range []struct {
		text    string
		nick    string
		account string
		want    bool
	}{
		// mentioned by nickname only:
		{"Slingamn: hi", "slingamn", "shivaram", true},
		// mentioned by account name only:
		{"hi Shivaram", "slingamn", "shivaram", true},
		// mentioned by both:
		{"shivaram aka slingamn", "slingamn", "shivaram", true},
		// nickname equal to account name:
		{"hi SHIVARAM", "shivaram", "shivaram", true},
		{"hi everyone", "shivaram", "shivaram", false},
		// mentioned by neither:
		{"hi everyone", "slingamn", "shivaram", false},
		// word boundaries and URIs apply to the nickname as well:
		{"hi slingamnX", "slingamn", "shivaram", false},
		{"hi slingamn_", "slingamn", "shivaram", false},
		{"see https://slingamn.example.com", "slingamn", "shivaram", false},
		{"see https://shivaram.example.com", "slingamn", "shivaram", false},
	} {
		// dispatchWebPush lowercases the message text before matching:
		text := strings.ToLower(tc.text)
		if got := IsHighlightForClient(text, tc.nick, tc.account); got != tc.want {
			t.Errorf("IsHighlightForClient(%q, %q, %q) = %t, want %t", text, tc.nick, tc.account, got, tc.want)
		}
	}
}
