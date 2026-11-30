// Copyright (c) 2026 Luiz Ribeiro <luizribeiro@gmail.com>
// released under the MIT license

package notifyrules

import (
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/ergochat/ergo/irc/webpush"
)

type fixture struct {
	Version int           `json:"version"`
	Cases   []fixtureCase `json:"cases"`
}

type fixtureCase struct {
	Kind         string           `json:"kind"`
	Name         string           `json:"name"`
	Value        string           `json:"value"`
	Rules        *fixtureRules    `json:"rules"`
	Default      string           `json:"default"`
	Conversation fixtureConv      `json:"conversation"`
	Line         fixtureLineFacts `json:"line"`
	Text         string           `json:"text"`
	Me           string           `json:"me"`
	Expected     json.RawMessage  `json:"expected"`
}

type fixtureRules struct {
	Level         *string                        `json:"level"`
	Conversations map[string]fixtureConversation `json:"conversations"`
}

type fixtureConversation struct {
	Level *string `json:"level"`
	Muted bool    `json:"muted"`
}

type fixtureConv struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type fixtureLineFacts struct {
	Own          bool `json:"own"`
	MentionsSelf bool `json:"mentions_self"`
}

var outcomeNames = map[string]Outcome{
	"silent":  Silent,
	"chatter": Chatter,
	"mention": Mention,
	"direct":  Direct,
}

func loadFixture(t *testing.T) fixture {
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != 1 {
		t.Fatalf("unsupported fixture version %d", f.Version)
	}
	return f
}

func fixtureLevel(t *testing.T, name *string) Level {
	if name == nil {
		return LevelUnset
	}
	level, err := ParseLevelName(*name)
	if err != nil {
		t.Fatal(err)
	}
	return level
}

func (fr fixtureRules) toRules(t *testing.T) Rules {
	rules := Rules{Level: fixtureLevel(t, fr.Level)}
	for name, conversation := range fr.Conversations {
		if rules.Conversations == nil {
			rules.Conversations = make(map[string]ConversationRule)
		}
		rules.Conversations[name] = ConversationRule{
			Level: fixtureLevel(t, conversation.Level),
			Muted: conversation.Muted,
		}
	}
	return rules
}

func (fc fixtureConv) toConversation(t *testing.T) Conversation {
	switch fc.Type {
	case "channel":
		return Channel(fc.Name)
	case "direct":
		return DirectMessage(fc.Name)
	}
	t.Fatalf("unknown conversation type %#v", fc.Type)
	return Conversation{}
}

// equalRules treats a nil and an empty conversation map alike
func equalRules(a, b Rules) bool {
	return a.Level == b.Level && maps.Equal(a.Conversations, b.Conversations)
}

// rules are the case's rules, given as such or as a key value to decode
func (c fixtureCase) rules(t *testing.T) Rules {
	if c.Rules == nil {
		return Parse(c.Value)
	}
	return c.Rules.toRules(t)
}

func decodeExpected[T any](t *testing.T, raw json.RawMessage) (expected T) {
	if err := json.Unmarshal(raw, &expected); err != nil {
		t.Fatal(err)
	}
	return
}

func TestFixture(t *testing.T) {
	seen := make(map[string]bool)
	kinds := make(map[string]int)
	for _, c := range loadFixture(t).Cases {
		if seen[c.Name] {
			t.Errorf("duplicate case name %#v", c.Name)
		}
		seen[c.Name] = true
		kinds[c.Kind]++

		t.Run(c.Name, func(t *testing.T) {
			switch c.Kind {
			case "decode":
				expected := decodeExpected[fixtureRules](t, c.Expected).toRules(t)
				if got := Parse(c.Value); !equalRules(got, expected) {
					t.Errorf("Parse(%#v) = %#v, expected %#v", c.Value, got, expected)
				}
			case "encode":
				t.Skip("Ergo never writes the key")
			case "decide":
				expected, ok := outcomeNames[decodeExpected[string](t, c.Expected)]
				if !ok {
					t.Fatalf("unknown outcome %s", c.Expected)
				}
				defaultLevel := fixtureLevel(t, &c.Default)
				line := LineFacts{Own: c.Line.Own, MentionsSelf: c.Line.MentionsSelf}
				if got := Decide(c.rules(t), defaultLevel, c.Conversation.toConversation(t), line); got != expected {
					t.Errorf("Decide = %d, expected %d", got, expected)
				}
			case "mentions":
				expected := decodeExpected[bool](t, c.Expected)
				if got := webpush.IsHighlight(strings.ToLower(c.Text), c.Me); got != expected {
					t.Errorf("IsHighlight(%#v, %#v) = %t, expected %t", c.Text, c.Me, got, expected)
				}
			default:
				t.Fatalf("unknown case kind %#v", c.Kind)
			}
		})
	}
	for _, kind := range []string{"decode", "encode", "decide", "mentions"} {
		if kinds[kind] == 0 {
			t.Errorf("the fixture has no %s cases", kind)
		}
	}
}

func TestParseLevelName(t *testing.T) {
	for name, level := range levelNames {
		if got, err := ParseLevelName(name); err != nil || got != level {
			t.Errorf("ParseLevelName(%#v) = %d, %v", name, got, err)
		}
	}
	for _, name := range []string{"", "a", "Every", "all", "none"} {
		if _, err := ParseLevelName(name); err == nil {
			t.Errorf("ParseLevelName(%#v) should fail", name)
		}
	}
}

func TestLetter(t *testing.T) {
	expected := map[Level]string{LevelEvery: "a", LevelMentions: "m", LevelNothing: "n", LevelUnset: ""}
	for level, letter := range expected {
		if got := level.Letter(); got != letter {
			t.Errorf("%d.Letter() = %#v, expected %#v", level, got, letter)
		}
	}
}
