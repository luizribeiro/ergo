// Copyright (c) 2019 Shivaram Lingamneni
// released under the MIT license

package irc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ergochat/ergo/irc/languages"
	"github.com/ergochat/ergo/irc/logger"
	"github.com/ergochat/ergo/irc/utils"
)

func TestGenerateBatchID(t *testing.T) {
	var session Session
	s := make(utils.HashSet[string])

	count := 100000
	for i := 0; i < count; i++ {
		s.Add(session.generateBatchID())
	}

	if len(s) != count {
		t.Error("duplicate batch ID detected")
	}
}

func BenchmarkGenerateBatchID(b *testing.B) {
	var session Session
	for i := 0; i < b.N; i++ {
		session.generateBatchID()
	}
}

func BenchmarkNames(b *testing.B) {
	channelSize := 1024
	server := &Server{
		name: "ergo.test",
	}
	lm, err := languages.NewManager(false, "", "")
	if err != nil {
		b.Fatal(err)
	}
	server.config.Store(&Config{
		languageManager: lm,
	})
	for i := 0; i < b.N; i++ {
		channel := &Channel{
			name:           "#test",
			nameCasefolded: "#test",
			server:         server,
			members:        make(MemberSet),
		}
		for j := 0; j < channelSize; j++ {
			nick := fmt.Sprintf("client_%d", j)
			client := &Client{
				server:         server,
				nick:           nick,
				nickCasefolded: nick,
			}
			channel.members.Add(client)
			channel.regenerateMembersCache()
			session := &Session{
				client: client,
			}
			rb := NewResponseBuffer(session)
			channel.Names(client, rb)
			if len(rb.messages) < 2 {
				b.Fatalf("not enough messages: %d", len(rb.messages))
			}
			// to inspect the messages: line, _ := rb.messages[0].Line()
		}
	}
}

func TestUserMasks(t *testing.T) {
	var um UserMaskSet

	if um.Match("horse_!user@tor-network.onion") {
		t.Error("bad match")
	}

	um.Add("_!*@*", "x", "x")
	if !um.Match("_!user@tor-network.onion") {
		t.Error("failure to match")
	}
	if um.Match("horse_!user@tor-network.onion") {
		t.Error("bad match")
	}

	um.Add("beer*!*@*", "x", "x")
	if !um.Match("beergarden!user@tor-network.onion") {
		t.Error("failure to match")
	}
	if um.Match("horse_!user@tor-network.onion") {
		t.Error("bad match")
	}

	um.Add("horse*!user@*", "x", "x")
	if !um.Match("horse_!user@tor-network.onion") {
		t.Error("failure to match")
	}
}

func TestWhoFields(t *testing.T) {
	var w whoxFields

	if w.Has('a') {
		t.Error("zero value of whoxFields must be empty")
	}
	w = w.Add('a')
	if !w.Has('a') {
		t.Error("failed to set and get")
	}
	if w.Has('A') {
		t.Error("false positive")
	}
	if w.Has('o') {
		t.Error("false positive")
	}
	w = w.Add('🐬')
	if w.Has('🐬') {
		t.Error("should not be able to set invalid who field")
	}
	w = w.Add('o')
	if !w.Has('o') {
		t.Error("failed to set and get")
	}
	w = w.Add('z')
	if !w.Has('z') {
		t.Error("failed to set and get")
	}
}

func newPushTestClient(t *testing.T) (client *Client, logFile string) {
	logFile = filepath.Join(t.TempDir(), "ircd.log")
	logManager, err := logger.NewManager([]logger.LoggingConfig{{
		MethodFile: true,
		Filename:   logFile,
		Types:      []string{"*"},
		Level:      logger.LogWarning,
	}})
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{logger: logManager}
	client = &Client{server: server, accountName: "Alice"}
	// hold the worker lock, as a worker stuck on a slow push service would
	client.ensurePushInitialized()
	client.pushQueue.workerLock.Lock()
	return client, logFile
}

func burstPushes(client *Client, count int) {
	for i := 0; i < count; i++ {
		client.dispatchPushMessage(pushMessage{msg: []byte("PRIVMSG #chat :hi")})
	}
}

func readLogLines(t *testing.T, logFile string) []string {
	contents, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	return strings.FieldsFunc(string(contents), func(r rune) bool { return r == '\n' })
}

func TestPushQueueDropsAreLogged(t *testing.T) {
	client, logFile := newPushTestClient(t)

	burstPushes(client, pushQueueLengthPerClient+4)

	if dropped := client.pushQueue.dropped.Load(); dropped != 4 {
		t.Errorf("dropped %d pushes, expected 4", dropped)
	}
	lines := readLogLines(t, logFile)
	if len(lines) != 1 {
		t.Fatalf("expected one log line for the burst, got %q", lines)
	}
	if !strings.Contains(lines[0], "Alice") || !strings.Contains(lines[0], "1 dropped in total") {
		t.Errorf("log line should name the account and the running total: %q", lines[0])
	}
}

func TestPushQueueFloodIsRateLimited(t *testing.T) {
	client, logFile := newPushTestClient(t)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			burstPushes(client, 100)
		}()
	}
	wg.Wait()

	if dropped := client.pushQueue.dropped.Load(); dropped != 800-pushQueueLengthPerClient {
		t.Errorf("dropped %d pushes, expected %d", dropped, 800-pushQueueLengthPerClient)
	}
	if lines := readLogLines(t, logFile); len(lines) != 1 {
		t.Errorf("a flood should log once per interval, got %d lines", len(lines))
	}
}

func TestPushQueueLogsAgainAfterInterval(t *testing.T) {
	client, logFile := newPushTestClient(t)

	burstPushes(client, pushQueueLengthPerClient+4)
	client.pushQueue.dropLogThrottle.Start = time.Now().Add(-pushDropLogInterval - time.Second)
	burstPushes(client, 10)

	lines := readLogLines(t, logFile)
	if len(lines) != 2 {
		t.Fatalf("expected a log line per interval, got %q", lines)
	}
	if !strings.Contains(lines[1], "5 dropped in total") {
		t.Errorf("second log line should carry the running total: %q", lines[1])
	}
}
