// Copyright (c) 2026 Luiz Ribeiro <luizribeiro@gmail.com>
// released under the MIT license

package irc

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ergochat/ergo/irc/history"
	"github.com/ergochat/ergo/irc/notifyrules"
	"github.com/ergochat/ergo/irc/utils"
	"github.com/ergochat/ergo/irc/webpush"
)

const notifyISupportToken = "weblounge.org/NOTIFY"

type notifyRulesTestConfig struct {
	webpush     bool
	metadata    bool
	prefixes    []string
	notifyRules map[string]any
}

func loadNotifyRulesTestConfig(t *testing.T, c notifyRulesTestConfig) (*Config, error) {
	return loadTestConfig(t, func(raw map[string]any) {
		metadata := raw["metadata"].(map[any]any)
		metadata["enabled"] = c.metadata
		metadata["private-key-prefixes"] = c.prefixes
		webpush := raw["webpush"].(map[any]any)
		webpush["enabled"] = c.webpush
		webpush["notify-rules"] = c.notifyRules
	})
}

func notifyRulesOn(defaultLevel string) notifyRulesTestConfig {
	return notifyRulesTestConfig{
		webpush:     true,
		metadata:    true,
		prefixes:    []string{"weblounge.org/"},
		notifyRules: map[string]any{"enabled": true, "default-level": defaultLevel},
	}
}

func TestNotifyRulesISupport(t *testing.T) {
	for defaultLevel, expected := range map[string]string{
		"every":    "1,a",
		"mentions": "1,m",
		"nothing":  "1,n",
		"":         "1,m",
	} {
		config, err := loadNotifyRulesTestConfig(t, notifyRulesOn(defaultLevel))
		if err != nil {
			t.Fatalf("default-level %#v: %v", defaultLevel, err)
		}
		if token, ok := config.Server.isupport.Tokens[notifyISupportToken]; !ok || token != expected {
			t.Errorf("default-level %#v: ISUPPORT %s=%#v, expected %#v", defaultLevel, notifyISupportToken, token, expected)
		}
	}
}

func TestNotifyRulesISupportAbsentWhenOff(t *testing.T) {
	disabled := notifyRulesOn("every")
	disabled.notifyRules = map[string]any{"enabled": false, "default-level": "every"}
	withoutPush := notifyRulesOn("every")
	withoutPush.webpush = false

	for name, c := range map[string]notifyRulesTestConfig{"disabled": disabled, "webpush off": withoutPush} {
		config, err := loadNotifyRulesTestConfig(t, c)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if token, ok := config.Server.isupport.Tokens[notifyISupportToken]; ok {
			t.Errorf("%s: advertised %s=%s", name, notifyISupportToken, token)
		}
	}
}

func TestNotifyRulesConfigRequiresPrivateKey(t *testing.T) {
	exactPrefix := notifyRulesOn("every")
	exactPrefix.prefixes = []string{"weblounge.org/notify"}
	if _, err := loadNotifyRulesTestConfig(t, exactPrefix); err != nil {
		t.Errorf("a prefix equal to the key should cover it: %v", err)
	}

	metadataOff := notifyRulesOn("every")
	metadataOff.metadata = false
	otherPrefix := notifyRulesOn("every")
	otherPrefix.prefixes = []string{"example.com/"}
	noPrefix := notifyRulesOn("every")
	noPrefix.prefixes = nil
	badLevel := notifyRulesOn("all")

	for name, c := range map[string]notifyRulesTestConfig{
		"metadata off":    metadataOff,
		"other prefix":    otherPrefix,
		"no prefix":       noPrefix,
		"unknown default": badLevel,
	} {
		if _, err := loadNotifyRulesTestConfig(t, c); err == nil || !strings.Contains(err.Error(), "webpush.notify-rules") {
			t.Errorf("%s: expected a notify-rules error, got %v", name, err)
		}
	}
}

func TestNotifyRulesRehashISupport(t *testing.T) {
	load := func(c notifyRulesTestConfig) *Config {
		config, err := loadNotifyRulesTestConfig(t, c)
		if err != nil {
			t.Fatal(err)
		}
		return config
	}
	off := notifyRulesOn("every")
	off.notifyRules = map[string]any{"enabled": false}
	every, nothing, disabled := load(notifyRulesOn("every")), load(notifyRulesOn("nothing")), load(off)

	for _, c := range []struct {
		name     string
		from, to *Config
		expected string
	}{
		{"enabling", disabled, every, notifyISupportToken + "=1,a"},
		{"changing default-level", every, nothing, notifyISupportToken + "=1,n"},
		{"disabling", every, disabled, "-" + notifyISupportToken},
	} {
		diff := c.from.Server.isupport.GetDifference(&c.to.Server.isupport)
		if len(diff) != 1 || !reflect.DeepEqual(diff[0], []string{c.expected}) {
			t.Errorf("%s: ISUPPORT changes %v, expected [[%s]]", c.name, diff, c.expected)
		}
	}
}

func TestNotifyRulesCache(t *testing.T) {
	client := newMetadataTestNetwork(t).addClient(t, "alice", "alice")
	assertLevel := func(when string, expected notifyrules.Level) {
		t.Helper()
		if got := client.NotifyRules().Level; got != expected {
			t.Errorf("%s: cached level %d, expected %d", when, got, expected)
		}
	}
	set := func(key, value string) {
		if _, err := client.SetMetadata(key, value, 10); err != nil {
			t.Fatal(err)
		}
	}

	assertLevel("no key", notifyrules.LevelUnset)
	set(notifyrules.MetadataKey, "1 l=n q=#ops")
	assertLevel("set", notifyrules.LevelNothing)
	if !client.NotifyRules().Conversations["#ops"].Muted {
		t.Errorf("set: #ops not muted")
	}
	set("weblounge.org/other", "1 l=a")
	assertLevel("another key set", notifyrules.LevelNothing)
	set(notifyrules.MetadataKey, "1 l=m")
	assertLevel("changed", notifyrules.LevelMentions)
	client.DeleteMetadata(notifyrules.MetadataKey)
	assertLevel("deleted", notifyrules.LevelUnset)
	set(notifyrules.MetadataKey, "1 l=n")
	client.ClearMetadata()
	assertLevel("cleared", notifyrules.LevelUnset)
	client.UpdateMetadataFromPrereg(map[string]string{notifyrules.MetadataKey: "1 l=a"}, 10)
	assertLevel("set before registration", notifyrules.LevelEvery)
}

func TestNotifyRulesAlwaysOnRestore(t *testing.T) {
	n := newMetadataTestNetwork(t)
	n.server.accounts.server = n.server
	n.server.accounts.accountToClients = make(map[string][]*Client)
	n.server.Config().Limits.NickLen = 32
	account := ClientAccount{Name: "dora", NameCasefolded: "dora", Verified: true}
	stored := map[string]string{notifyrules.MetadataKey: "1 l=n q=#den"}
	lastSeen := map[string]time.Time{"": time.Now()}
	n.server.AddAlwaysOnClient(account, nil, lastSeen, nil, nil, "", nil, stored)

	dora := n.server.clients.Get("dora")
	if dora == nil {
		t.Fatal("always-on client not created")
	}
	rules := dora.NotifyRules()
	if rules.Level != notifyrules.LevelNothing || !rules.Conversations["#den"].Muted {
		t.Errorf("restored rules %#v, expected those of %#v", rules, stored[notifyrules.MetadataKey])
	}
}

type notifyRulesTestNetwork struct {
	*metadataTestNetwork
	sender, alice *Client
}

// newNotifyRulesTestNetwork has Bender and alice in #test, with alice's
// pushes queued for pushesToAlice to collect instead of being sent
func newNotifyRulesTestNetwork(t *testing.T, enabled bool, defaultLevel notifyrules.Level) *notifyRulesTestNetwork {
	n := newMetadataTestNetwork(t)
	config := n.server.Config()
	config.WebPush.Enabled = true
	config.WebPush.NotifyRules.Enabled = enabled
	config.WebPush.NotifyRules.defaultLevel = defaultLevel
	sender := n.addClient(t, "Bender", "bender")
	alice := n.addClient(t, "alice", "alice")
	alice.pushSubscriptionsExist.Store(1)
	alice.pushQueue.workerLock.Lock()
	return &notifyRulesTestNetwork{metadataTestNetwork: n, sender: sender, alice: alice}
}

func (n *notifyRulesTestNetwork) setAliceRules(t *testing.T, value string) {
	if _, err := n.alice.SetMetadata(notifyrules.MetadataKey, value, 10); err != nil {
		t.Fatal(err)
	}
}

func (n *notifyRulesTestNetwork) pushesToAlice(t *testing.T, text string) int {
	n.channel.dispatchWebPush(n.sender, "PRIVMSG", "Bender!u@example.com", "bender", "#test", utils.MakeMessage(text))
	return n.drainAlicePushes(t, "#test")
}

func (n *notifyRulesTestNetwork) drainAlicePushes(t *testing.T, cftarget string) (pushes int) {
	for {
		select {
		case msg := <-n.alice.pushQueue.queue:
			if msg.urgency != webpush.UrgencyHigh || msg.cftarget != cftarget {
				t.Errorf("unexpected push %#v", msg)
			}
			pushes++
		default:
			return
		}
	}
}

func TestNotifyRulesChannelPush(t *testing.T) {
	const chatter, mention = "anyone around?", "alice: are you around?"
	for _, c := range []struct {
		name                         string
		enabled                      bool
		defaultLevel                 notifyrules.Level
		rules                        string
		chatterPushes, mentionPushes int
	}{
		{"stock", false, notifyrules.LevelUnset, "", 0, 1},
		{"stock ignores the rules", false, notifyrules.LevelUnset, "1 l=n q=#test", 0, 1},
		{"no key, default every", true, notifyrules.LevelEvery, "", 1, 1},
		{"no key, default mentions", true, notifyrules.LevelMentions, "", 0, 1},
		{"muted", true, notifyrules.LevelEvery, "1 q=#test", 0, 1},
		{"nothing", true, notifyrules.LevelEvery, "1 l=n", 0, 0},
		{"nothing but #test on every", true, notifyrules.LevelEvery, "1 l=n a=#test", 1, 1},
		{"unreadable version", true, notifyrules.LevelEvery, "2 l=n", 1, 1},
	} {
		n := newNotifyRulesTestNetwork(t, c.enabled, c.defaultLevel)
		if c.rules != "" {
			n.setAliceRules(t, c.rules)
		}
		if got := n.pushesToAlice(t, chatter); got != c.chatterPushes {
			t.Errorf("%s: chatter pushed %d times, expected %d", c.name, got, c.chatterPushes)
		}
		if got := n.pushesToAlice(t, mention); got != c.mentionPushes {
			t.Errorf("%s: mention pushed %d times, expected %d", c.name, got, c.mentionPushes)
		}
	}
}

func TestNotifyRulesDirectMessagePush(t *testing.T) {
	for _, c := range []struct {
		name         string
		enabled      bool
		defaultLevel notifyrules.Level
		rules        string
		expected     int
	}{
		{"stock", false, notifyrules.LevelUnset, "", 1},
		{"stock ignores the rules", false, notifyrules.LevelUnset, "1 l=n q=bender", 1},
		{"no key, default every", true, notifyrules.LevelEvery, "", 1},
		{"no key, default mentions", true, notifyrules.LevelMentions, "", 1},
		{"no key, default nothing", true, notifyrules.LevelNothing, "", 0},
		{"muted", true, notifyrules.LevelEvery, "1 q=bender", 0},
		{"someone else muted", true, notifyrules.LevelEvery, "1 q=nell", 1},
		{"nothing", true, notifyrules.LevelEvery, "1 l=n", 0},
		{"a DM level is ignored", true, notifyrules.LevelEvery, "1 l=n a=bender", 0},
	} {
		n := newNotifyRulesTestNetwork(t, c.enabled, c.defaultLevel)
		n.server.Config().History.Enabled = true
		if c.rules != "" {
			n.setAliceRules(t, c.rules)
		}
		rb := NewResponseBuffer(n.addSession(t, n.sender))
		dispatchMessageToTarget(n.sender, nil, history.Privmsg, "PRIVMSG", "alice", utils.MakeMessage("hi alice"), rb)
		if got := n.drainAlicePushes(t, "bender"); got != c.expected {
			t.Errorf("%s: pushed %d times, expected %d", c.name, got, c.expected)
		}
	}
}

// rehash stands in for a rehash, which replaces the server's config
func (n *notifyRulesTestNetwork) rehash(enabled bool, defaultLevel notifyrules.Level) {
	config := *n.server.Config()
	config.WebPush.NotifyRules.Enabled = enabled
	config.WebPush.NotifyRules.defaultLevel = defaultLevel
	n.server.config.Store(&config)
}

func TestNotifyRulesRehashPush(t *testing.T) {
	const chatter = "anyone around?"
	n := newNotifyRulesTestNetwork(t, false, notifyrules.LevelUnset)
	n.setAliceRules(t, "1 a=#test")
	if got := n.pushesToAlice(t, chatter); got != 0 {
		t.Errorf("disabled: chatter pushed %d times", got)
	}
	n.rehash(true, notifyrules.LevelMentions)
	if got := n.pushesToAlice(t, chatter); got != 1 {
		t.Errorf("enabled by rehash: chatter pushed %d times, expected once by rules set before", got)
	}
	n.alice.DeleteMetadata(notifyrules.MetadataKey)
	n.rehash(true, notifyrules.LevelEvery)
	if got := n.pushesToAlice(t, chatter); got != 1 {
		t.Errorf("default-level every: chatter pushed %d times, expected once", got)
	}
	n.rehash(true, notifyrules.LevelNothing)
	if got := n.pushesToAlice(t, chatter); got != 0 {
		t.Errorf("default-level nothing: chatter pushed %d times", got)
	}
}
