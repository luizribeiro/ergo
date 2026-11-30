package irc

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/ergochat/irc-go/ircmsg"
	"gopkg.in/yaml.v2"

	"github.com/ergochat/ergo/irc/caps"
	"github.com/ergochat/ergo/irc/languages"
	"github.com/ergochat/ergo/irc/logger"
	"github.com/ergochat/ergo/irc/utils"
)

func TestKeyCheck(t *testing.T) {
	cases := []struct {
		input  string
		isEvil bool
	}{
		{"ImNormalButIHaveCaps", true},
		{"imnormalandidonthavecaps", false},
		{"ergo.chat/vendor-extension", false},
		{"", true},
		{":imevil", true},
		{"im:evil", true},
		{"key£with$not%allowed^chars", true},
		{"key.thats_completely/normal-and.fine", false},
	}

	for _, c := range cases {
		if metadataKeyIsEvil(c.input) != c.isEvil {
			t.Errorf("%s should have returned %v. but it didn't. so that's not great", c.input, c.isEvil)
		}
	}
}

const (
	testPrivateKey = "example.com/private/notify"
	testPublicKey  = "example.com/url"
)

type metadataTestNetwork struct {
	server  *Server
	channel *Channel
}

func newMetadataTestNetwork(t *testing.T) *metadataTestNetwork {
	lm, err := languages.NewManager(false, "", "")
	if err != nil {
		t.Fatal(err)
	}
	config := &Config{languageManager: lm}
	config.Channels.MaxChannelsPerClient = 10
	config.Metadata.Enabled = true
	config.Metadata.PrivateKeyPrefixes = []string{"example.com/private/"}
	config.Metadata.MaxSubs = 10
	config.Metadata.MaxKeys = 10
	logManager, err := logger.NewManager(nil)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{name: "ergo.test", logger: logManager}
	server.config.Store(config)
	server.clients.Initialize()
	server.monitorManager.Initialize()
	channel := &Channel{
		name:           "#test",
		nameCasefolded: "#test",
		server:         server,
		members:        make(MemberSet),
	}
	return &metadataTestNetwork{server: server, channel: channel}
}

// addClient registers a client logged into `account` and joined to #test
func (n *metadataTestNetwork) addClient(t *testing.T, nick, account string) *Client {
	cfnick, err := CasefoldName(nick)
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{
		server:         n.server,
		nick:           nick,
		nickCasefolded: cfnick,
		account:        account,
		accountName:    account,
		registered:     true,
		channels:       make(ChannelSet),
	}
	n.server.clients.byNick[cfnick] = client
	if _, err := client.addChannel(n.channel); err != nil {
		t.Fatal(err)
	}
	n.channel.members.Add(client)
	n.channel.regenerateMembersCache()
	return client
}

// addSession attaches a draft/metadata session that subscribes to the test keys;
// lines sent to it outside of a command response stay queued in its socket, see sentTo
func (n *metadataTestNetwork) addSession(t *testing.T, client *Client) *Session {
	socket := NewSocket(nil, 1<<20)
	socket.writeLock.Lock()
	session := &Session{client: client, socket: socket}
	session.capabilities.Add(caps.Metadata)
	client.sessions = append(client.sessions, session)
	reply := runMetadata(session, "*", "SUB", testPrivateKey, testPublicKey)
	if !slices.ContainsFunc(reply, func(msg ircmsg.Message) bool { return msg.Command == RPL_METADATASUBOK }) {
		t.Fatalf("SUB failed: %v", reply)
	}
	return session
}

func makeMetadataOper(client *Client) {
	capabs := make(utils.HashSet[string])
	capabs.Add("metadata")
	client.oper = &Oper{Name: "admin", Class: &OperClass{Capabilities: capabs}}
}

func runMetadata(session *Session, params ...string) []ircmsg.Message {
	rb := NewResponseBuffer(session)
	msg := ircmsg.MakeMessage(nil, "", "METADATA", params...)
	metadataHandler(session.client.server, session.client, msg, rb)
	return rb.messages
}

func sentTo(t *testing.T, session *Session) (result []ircmsg.Message) {
	socket := session.socket
	socket.Lock()
	defer socket.Unlock()
	for _, line := range socket.buffers {
		msg, err := ircmsg.ParseLine(string(line))
		if err != nil {
			t.Fatal(err)
		}
		result = append(result, msg)
	}
	socket.buffers = nil
	socket.totalLength = 0
	return
}

// keyValues maps "<target> <key>" to the visibility of every
// RPL_KEYVALUE, RPL_WHOISKEYVALUE and RPL_KEYNOTSET in msgs
func keyValues(msgs []ircmsg.Message) map[string]string {
	result := make(map[string]string)
	for _, msg := range msgs {
		switch msg.Command {
		case RPL_KEYVALUE, RPL_WHOISKEYVALUE:
			result[msg.Params[1]+" "+msg.Params[2]] = msg.Params[3]
		case RPL_KEYNOTSET:
			result[msg.Params[1]+" "+msg.Params[2]] = "unset"
		}
	}
	return result
}

func assertKeyValues(t *testing.T, msgs []ircmsg.Message, expected map[string]string) {
	t.Helper()
	if actual := keyValues(msgs); !reflect.DeepEqual(actual, expected) {
		t.Errorf("expected metadata %v, got %v", expected, actual)
	}
}

func hasNoPermissionFail(msgs []ircmsg.Message, target, key string) bool {
	return slices.ContainsFunc(msgs, func(msg ircmsg.Message) bool {
		return msg.Command == "FAIL" && slices.Equal(msg.Params[:4], []string{"METADATA", "KEY_NO_PERMISSION", target, key})
	})
}

type metadataTestUsers struct {
	network                                         *metadataTestNetwork
	alice, aliceElsewhere, bob, oper                *Client
	phone, laptop, desktop, bobSession, operSession *Session
}

// alice has two sessions on one client (multiclient) and a separate client
// on her account (as without multiclient), bob is an unprivileged user,
// oper has the `metadata` capab; all of them share a channel
func newMetadataTestUsers(t *testing.T) *metadataTestUsers {
	n := newMetadataTestNetwork(t)
	u := &metadataTestUsers{network: n}
	u.alice = n.addClient(t, "alice", "alice")
	u.phone = n.addSession(t, u.alice)
	u.laptop = n.addSession(t, u.alice)
	u.aliceElsewhere = n.addClient(t, "alice_", "alice")
	u.desktop = n.addSession(t, u.aliceElsewhere)
	u.bob = n.addClient(t, "bob", "bob")
	u.bobSession = n.addSession(t, u.bob)
	u.oper = n.addClient(t, "oper", "oper")
	makeMetadataOper(u.oper)
	u.operSession = n.addSession(t, u.oper)
	return u
}

// others are the sessions that must never see alice's private keys
func (u *metadataTestUsers) others() []*Session {
	return []*Session{u.desktop, u.bobSession, u.operSession}
}

func (u *metadataTestUsers) setAliceKeys(t *testing.T) {
	runMetadata(u.phone, "*", "SET", testPrivateKey, "highlights")
	runMetadata(u.phone, "*", "SET", testPublicKey, "https://example.com")
	for _, s := range []*Session{u.phone, u.laptop, u.desktop, u.bobSession, u.operSession} {
		sentTo(t, s)
	}
}

var (
	alicesPrivateKey = map[string]string{"alice " + testPrivateKey: metadataVisibilityPrivate}
	alicesPublicKey  = map[string]string{"alice " + testPublicKey: "*"}
	alicesKeys       = map[string]string{
		"alice " + testPrivateKey: metadataVisibilityPrivate,
		"alice " + testPublicKey:  "*",
	}
	nothing = map[string]string{}
)

// loadTestConfig loads default.yaml, with a plaintext listener standing in
// for its TLS ones, after applying edit to the parsed YAML
func loadTestConfig(t *testing.T, edit func(raw map[string]any)) (*Config, error) {
	defaultYAML, err := os.ReadFile("../default.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(defaultYAML, &raw); err != nil {
		t.Fatal(err)
	}
	server := raw["server"].(map[any]any)
	server["listeners"] = map[string]any{"127.0.0.1:6667": map[string]any{}}
	raw["languages"].(map[any]any)["enabled"] = false
	edit(raw)
	modified, err := yaml.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "ircd.yaml")
	if err := os.WriteFile(filename, modified, 0600); err != nil {
		t.Fatal(err)
	}
	return LoadConfig(filename)
}

// loadMetadataTestConfig loads default.yaml with the given metadata settings
func loadMetadataTestConfig(t *testing.T, enabled bool, prefixes ...string) (*Config, error) {
	return loadTestConfig(t, func(raw map[string]any) {
		metadata := raw["metadata"].(map[any]any)
		metadata["enabled"] = enabled
		metadata["private-key-prefixes"] = prefixes
	})
}

func TestMetadataPrivateKeyConfig(t *testing.T) {
	config, err := loadMetadataTestConfig(t, true, "example.com/private/", "secret")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(config.Metadata.PrivateKeyPrefixes, []string{"example.com/private/", "secret"})
	assertEqual(config.Metadata.IsPrivateKey("example.com/private/notify"), true)
	assertEqual(config.Metadata.IsPrivateKey("secrets"), true)
	assertEqual(config.Metadata.IsPrivateKey("example.com/url"), false)
	assertEqual(config.Metadata.IsPrivateKey("example.com/private"), false)

	config, err = loadMetadataTestConfig(t, true)
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(config.Metadata.IsPrivateKey(testPrivateKey), false)

	for _, enabled := range []bool{true, false} {
		for _, bad := range []string{"", "Example.com/", "bad prefix"} {
			if _, err := loadMetadataTestConfig(t, enabled, "ok/", bad); err == nil {
				t.Errorf("accepted invalid private-key-prefixes entry %#v (enabled: %v)", bad, enabled)
			}
		}
	}
}

func TestMetadataPrivateKeyBeforeRegistration(t *testing.T) {
	n := newMetadataTestNetwork(t)
	client := &Client{server: n.server, nick: "*"}
	session := &Session{client: client}
	client.sessions = []*Session{session}

	private := map[string]string{"* " + testPrivateKey: metadataVisibilityPrivate}
	assertKeyValues(t, runMetadata(session, "*", "SET", testPrivateKey, "highlights"), private)
	assertKeyValues(t, runMetadata(session, "*", "LIST"), private)
}

func TestMetadataPrivateKeyGet(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	assertKeyValues(t, runMetadata(u.laptop, "*", "GET", testPrivateKey, testPublicKey), alicesKeys)

	for _, s := range u.others() {
		reply := runMetadata(s, "alice", "GET", testPrivateKey, testPublicKey)
		assertKeyValues(t, reply, alicesPublicKey)
		if !hasNoPermissionFail(reply, "alice", testPrivateKey) {
			t.Errorf("expected KEY_NO_PERMISSION, got %v", reply)
		}
	}

	// whether a private key is set must not leak either
	runMetadata(u.phone, "*", "SET", testPrivateKey)
	reply := runMetadata(u.bobSession, "alice", "GET", testPrivateKey)
	assertKeyValues(t, reply, nothing)
	if !hasNoPermissionFail(reply, "alice", testPrivateKey) {
		t.Errorf("expected KEY_NO_PERMISSION for unset key, got %v", reply)
	}
}

func TestMetadataPrivateKeyList(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	assertKeyValues(t, runMetadata(u.laptop, "*", "LIST"), alicesKeys)
	for _, s := range u.others() {
		assertKeyValues(t, runMetadata(s, "alice", "LIST"), alicesPublicKey)
	}
}

func TestMetadataPrivateKeyClearByOper(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	assertKeyValues(t, runMetadata(u.operSession, "alice", "CLEAR"), map[string]string{
		"alice " + testPublicKey: "unset",
	})
	assertEqual(u.alice.ListMetadata(), map[string]string{testPrivateKey: "highlights"})
}

func TestMetadataPrivateKeySetByOper(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	for _, params := range [][]string{
		{"alice", "SET", testPrivateKey, "everything"},
		{"alice", "SET", testPrivateKey},
	} {
		reply := runMetadata(u.operSession, params...)
		assertKeyValues(t, reply, nothing)
		if !hasNoPermissionFail(reply, "alice", testPrivateKey) {
			t.Errorf("expected KEY_NO_PERMISSION for %v, got %v", params, reply)
		}
	}
	assertKeyValues(t, sentTo(t, u.laptop), nothing)
	value, _ := u.alice.GetMetadata(testPrivateKey)
	assertEqual(value, "highlights")

	assertKeyValues(t, runMetadata(u.operSession, "alice", "SET", testPublicKey, "https://example.org"), alicesPublicKey)
}

func TestMetadataPrivateKeySetNotifications(t *testing.T) {
	u := newMetadataTestUsers(t)

	assertKeyValues(t, runMetadata(u.phone, "*", "SET", testPrivateKey, "highlights"), alicesPrivateKey)
	assertKeyValues(t, sentTo(t, u.laptop), alicesPrivateKey)
	assertKeyValues(t, sentTo(t, u.phone), nothing)
	for _, s := range u.others() {
		assertKeyValues(t, sentTo(t, s), nothing)
	}

	runMetadata(u.phone, "*", "SET", testPrivateKey)
	assertKeyValues(t, sentTo(t, u.laptop), map[string]string{"alice " + testPrivateKey: "unset"})
	for _, s := range u.others() {
		assertKeyValues(t, sentTo(t, s), nothing)
	}

	runMetadata(u.phone, "*", "SET", testPublicKey, "https://example.com")
	for _, s := range u.others() {
		assertKeyValues(t, sentTo(t, s), alicesPublicKey)
	}
}

func TestMetadataPrivateKeyOwnerNewConnection(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	// the SUB reply asks the client to sync *ALL
	tablet := u.network.addSession(t, u.alice)
	assertKeyValues(t, runMetadata(tablet, caps.MetadataSyncAllTarget, "SYNC"), alicesKeys)

	runMetadata(u.phone, "*", "SET", testPrivateKey, "everything")
	assertKeyValues(t, sentTo(t, tablet), alicesPrivateKey)
}

func TestMetadataPrivateKeyPreregNotifications(t *testing.T) {
	u := newMetadataTestUsers(t)

	// a new connection attaching to alice's client with values set before registration
	attaching := u.network.addSession(t, u.alice)
	attaching.metadataPreregVals = map[string]string{testPrivateKey: "highlights"}
	u.alice.applyPreregMetadata(attaching)

	assertKeyValues(t, sentTo(t, u.laptop), alicesPrivateKey)
	for _, s := range u.others() {
		assertKeyValues(t, sentTo(t, s), nothing)
	}
}

func TestMetadataPrivateKeySync(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	for session, expected := range map[*Session]map[string]string{
		u.laptop:      alicesKeys,
		u.desktop:     alicesPublicKey,
		u.bobSession:  alicesPublicKey,
		u.operSession: alicesPublicKey,
	} {
		assertKeyValues(t, runMetadata(session, caps.MetadataSyncAllTarget, "SYNC"), expected)
		assertKeyValues(t, runMetadata(session, "alice", "SYNC"), expected)

		// as on JOIN
		rb := NewResponseBuffer(session)
		syncChannelMetadata(u.network.server, rb, u.network.channel)
		assertKeyValues(t, rb.messages, expected)
	}
}

func TestMetadataPrivateKeyMonitor(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)
	monitors := &u.network.server.monitorManager
	for _, s := range u.others() {
		if err := monitors.Add(s, "alice", 10); err != nil {
			t.Fatal(err)
		}
	}

	monitors.AlertAbout("alice", "alice", true, u.alice)

	for _, s := range u.others() {
		assertKeyValues(t, sentTo(t, s), alicesPublicKey)
	}
}

func TestMetadataPrivateKeyWhois(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.setAliceKeys(t)

	for session, expected := range map[*Session]map[string]string{
		u.laptop:      alicesKeys,
		u.desktop:     alicesPublicKey,
		u.bobSession:  alicesPublicKey,
		u.operSession: alicesPublicKey,
	} {
		rb := NewResponseBuffer(session)
		session.client.getWhoisOf(u.alice, false, rb)
		assertKeyValues(t, rb.messages, expected)
	}
}

func TestMetadataPrivateKeyChannelTarget(t *testing.T) {
	u := newMetadataTestUsers(t)
	u.network.channel.SetMetadata(testPrivateKey, "channel values stay public", 10)

	rb := NewResponseBuffer(u.bobSession)
	syncChannelMetadata(u.network.server, rb, u.network.channel)
	assertKeyValues(t, rb.messages, map[string]string{"#test " + testPrivateKey: "*"})
}
