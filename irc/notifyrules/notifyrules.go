// Copyright (c) 2026 Luiz Ribeiro <luizribeiro@gmail.com>
// released under the MIT license

// Package notifyrules reads a user's notification rules, as stored by
// clients in the `weblounge.org/notify` metadata key, and decides whether
// a line should notify that user.
//
// The value is `1` followed by space-separated `name=item,item` fields:
// `l` is the network level (`a`, `m` or `n`), `a`, `m` and `n` list the
// conversations on Every message, Mentions only and Nothing, and `q` lists
// muted conversations. Conversation names are casefolded. Decoding is
// tolerant: unknown fields and level letters are ignored, a name in
// several level fields takes the last one, and a value whose version
// isn't `1` reads as no rules at all.
package notifyrules

import (
	"fmt"
	"strings"
)

const (
	// MetadataKey is the user metadata key clients store the rules under.
	MetadataKey = "weblounge.org/notify"
	// Version is the format version of the key this package reads.
	Version = "1"
)

type Level uint8

const (
	// LevelUnset defers to the next less specific level.
	LevelUnset Level = iota
	LevelEvery
	LevelMentions
	LevelNothing
)

var levelLetters = map[string]Level{
	"a": LevelEvery,
	"m": LevelMentions,
	"n": LevelNothing,
}

var levelNames = map[string]Level{
	"every":    LevelEvery,
	"mentions": LevelMentions,
	"nothing":  LevelNothing,
}

// ParseLevelName parses a level as written in the config file.
func ParseLevelName(name string) (Level, error) {
	if level, ok := levelNames[name]; ok {
		return level, nil
	}
	return LevelUnset, fmt.Errorf("invalid notification level %#v (expected every, mentions or nothing)", name)
}

// Letter is the level's letter in the key and in ISUPPORT.
func (level Level) Letter() string {
	switch level {
	case LevelEvery:
		return "a"
	case LevelMentions:
		return "m"
	case LevelNothing:
		return "n"
	}
	return ""
}

func (level Level) or(fallback Level) Level {
	if level == LevelUnset {
		return fallback
	}
	return level
}

type ConversationRule struct {
	Level Level
	Muted bool
}

type Rules struct {
	Level         Level
	Conversations map[string]ConversationRule
}

// Parse decodes a key value; an empty or unreadable value yields no rules,
// so every decision falls back to the server's default level.
func Parse(value string) Rules {
	fields := strings.Split(value, " ")
	if fields[0] != Version {
		return Rules{}
	}
	var rules Rules
	for _, field := range fields[1:] {
		name, items, _ := strings.Cut(field, "=")
		switch name {
		case "l":
			if level, ok := levelLetters[items]; ok {
				rules.Level = level
			}
		case "a", "m", "n":
			level := levelLetters[name]
			rules.updateEach(items, func(rule *ConversationRule) { rule.Level = level })
		case "q":
			rules.updateEach(items, func(rule *ConversationRule) { rule.Muted = true })
		}
	}
	return rules
}

func (rules *Rules) updateEach(items string, update func(*ConversationRule)) {
	for _, name := range strings.Split(items, ",") {
		if name == "" {
			continue
		}
		if rules.Conversations == nil {
			rules.Conversations = make(map[string]ConversationRule)
		}
		rule := rules.Conversations[name]
		update(&rule)
		rules.Conversations[name] = rule
	}
}

type Conversation struct {
	// Name is the casefolded channel name, or the casefolded nickname of
	// the other side of a direct message.
	Name     string
	IsDirect bool
}

func Channel(casefoldedName string) Conversation {
	return Conversation{Name: casefoldedName}
}

func DirectMessage(casefoldedNick string) Conversation {
	return Conversation{Name: casefoldedNick, IsDirect: true}
}

// LineFacts describes a PRIVMSG, NOTICE or ACTION from the recipient's
// point of view.
type LineFacts struct {
	Own          bool
	MentionsSelf bool
}

type Outcome uint8

const (
	Silent Outcome = iota
	Chatter
	Mention
	Direct
)

// Decide decides whether, and as what, a line notifies the user whose
// rules these are. Anything but Silent notifies.
func Decide(rules Rules, defaultLevel Level, conversation Conversation, line LineFacts) Outcome {
	if line.Own {
		return Silent
	}
	rule := rules.Conversations[conversation.Name]
	networkLevel := rules.Level.or(defaultLevel)
	if conversation.IsDirect {
		// a direct message has no level of its own, only mute
		if rule.Muted || networkLevel == LevelNothing {
			return Silent
		}
		return Direct
	}
	level := rule.Level.or(networkLevel)
	if line.MentionsSelf {
		// mute silences chatter, never a mention
		if level == LevelNothing {
			return Silent
		}
		return Mention
	}
	if !rule.Muted && level == LevelEvery {
		return Chatter
	}
	return Silent
}
