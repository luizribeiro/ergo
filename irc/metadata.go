package irc

import (
	"errors"
	"iter"
	"maps"
	"regexp"
	"unicode/utf8"

	"github.com/ergochat/ergo/irc/caps"
	"github.com/ergochat/ergo/irc/modes"
)

const (
	// metadata key + value need to be relayable on a single IRC RPL_KEYVALUE line
	maxCombinedMetadataLenBytes = 350

	metadataVisibilityPublic = "*"
	// visibility of user metadata keys that match `metadata.private-key-prefixes`
	metadataVisibilityPrivate = "private"
)

var (
	errMetadataTooManySubs = errors.New("too many subscriptions")
	errMetadataNotFound    = errors.New("key not found")
)

type MetadataHaver interface {
	SetMetadata(key string, value string, limit int) (updated bool, err error)
	GetMetadata(key string) (string, bool)
	DeleteMetadata(key string) (updated bool)
	ListMetadata() map[string]string
	ClearMetadata() map[string]string
	CountMetadata() int
}

func notifySubscribers(server *Server, session *Session, targetObj MetadataHaver, targetName, key, value string, set bool) {
	var recipientSessions iter.Seq[*Session]

	switch target := targetObj.(type) {
	case *Client:
		// TODO this case is expensive and might warrant rate-limiting
		friends := target.FriendsMonitors(caps.Metadata)
		// broadcast metadata update to other connected sessions
		for _, s := range target.Sessions() {
			friends.Add(s)
		}
		recipientSessions = maps.Keys(friends)
	case *Channel:
		recipientSessions = target.sessionsWithCaps(caps.Metadata)
	default:
		return // impossible
	}

	broadcastMetadataUpdate(server, recipientSessions, session, targetObj, targetName, key, value, set)
}

func broadcastMetadataUpdate(server *Server, sessions iter.Seq[*Session], originator *Session, targetObj MetadataHaver, target, key, value string, set bool) {
	for s := range sessions {
		// don't notify the session that made the change
		if s == originator || !s.isSubscribedTo(key) {
			continue
		}
		visibility, visible := metadataKeyVisibility(s.client, targetObj, key)
		if !visible {
			continue
		}

		if set {
			s.Send(nil, server.name, RPL_KEYVALUE, "*", target, key, visibility, value)
		} else {
			s.Send(nil, server.name, RPL_KEYNOTSET, "*", target, key, s.client.t("Key deleted"))
		}
	}
}

func syncClientMetadata(server *Server, rb *ResponseBuffer, target *Client) {
	batchId := rb.StartNestedBatch(nil, "metadata", target.Nick())
	defer rb.EndNestedBatch(batchId)

	playMetadataValues(rb, "*", target, target.Nick(), target.ListSubscribedMetadata(rb.session.MetadataSubscriptions()))
}

func syncChannelMetadata(server *Server, rb *ResponseBuffer, channel *Channel) {
	batchId := rb.StartNestedBatch(nil, "metadata", channel.Name())
	defer rb.EndNestedBatch(batchId)

	subs := rb.session.MetadataSubscriptions()

	playMetadataValues(rb, "*", channel, channel.Name(), channel.ListSubscribedMetadata(subs))

	for _, client := range channel.Members() {
		playMetadataValues(rb, "*", client, client.Nick(), client.ListSubscribedMetadata(subs))
	}
}

func syncAllMetadata(server *Server, rb *ResponseBuffer) {
	client := rb.session.client

	batchID := rb.StartNestedBatch(nil, "metadata", "*ALL")
	defer rb.EndNestedBatch(batchID)

	subs := rb.session.MetadataSubscriptions()
	if len(subs) == 0 {
		return
	}

	// deduplicate friends across channels
	friendsWithMetadata := make(map[*Client]map[string]string)
	// include the client even if they have no channels
	friendsWithMetadata[client] = client.ListSubscribedMetadata(subs)

	for _, channel := range client.Channels() {
		playMetadataValues(rb, "*", channel, channel.Name(), channel.ListSubscribedMetadata(subs))

		for _, member := range channel.Members() {
			if _, ok := friendsWithMetadata[member]; !ok {
				friendsWithMetadata[member] = member.ListSubscribedMetadata(subs)
			}
		}
	}

	for _, watchedNick := range server.monitorManager.List(rb.session) {
		if watched := server.clients.Get(watchedNick); watched != nil {
			if _, ok := friendsWithMetadata[watched]; !ok {
				friendsWithMetadata[watched] = watched.ListSubscribedMetadata(subs)
			}
		}
	}

	for friend, friendMetadata := range friendsWithMetadata {
		playMetadataValues(rb, "*", friend, friend.Nick(), friendMetadata)
	}
}

// playMetadataValues sends the subset of `values` (the metadata of `targetObj`)
// that the recipient is allowed to see
func playMetadataValues(rb *ResponseBuffer, nick string, targetObj MetadataHaver, target string, values map[string]string) {
	for key, val := range values {
		if visibility, visible := metadataKeyVisibility(rb.session.client, targetObj, key); visible {
			rb.Add(nil, rb.session.client.server.name, RPL_KEYVALUE, nick, target, key, visibility, val)
		}
	}
}

func playMetadataList(rb *ResponseBuffer, nick string, targetObj MetadataHaver, target string, values map[string]string) {
	batchId := rb.StartNestedBatch(nil, "metadata", target)
	defer rb.EndNestedBatch(batchId)

	playMetadataValues(rb, nick, targetObj, target, values)
}

func playMetadataClear(rb *ResponseBuffer, nick, target string, values map[string]string) {
	batchId := rb.StartNestedBatch(nil, "metadata", target)
	defer rb.EndNestedBatch(batchId)

	for key := range values {
		rb.Add(nil, rb.session.client.server.name, RPL_KEYNOTSET, nick, target, key, rb.session.client.t("Metadata value cleared"))
	}
}

var validMetadataKeyRegexp = regexp.MustCompile("^[a-z0-9_./-]+$")

func metadataKeyIsEvil(key string) bool {
	return !validMetadataKeyRegexp.MatchString(key)
}

func metadataValueIsEvil(config *Config, key, value string) (failMsg string) {
	if !globalUtf8EnforcementSetting && !utf8.ValidString(value) {
		return `METADATA values must be UTF-8`
	}

	if value == "" {
		// we should never hit this case,
		// since the command handlers should interpret empty value as "delete"
		return `METADATA value MUST NOT be empty`
	}

	if len(key)+len(value) > maxCombinedMetadataLenBytes ||
		(config.Metadata.MaxValueBytes > 0 && len(value) > config.Metadata.MaxValueBytes) {

		return `Value is too long`
	}

	return "" // success
}

func metadataCanIEditThisKey(client *Client, targetObj MetadataHaver, key string) bool {
	if _, visible := metadataKeyVisibility(client, targetObj, key); !visible {
		return false
	}
	return metadataCanIEditThisTarget(client, targetObj)
}

// clearMetadata clears the metadata of `targetObj` that `client` may edit,
// returning the cleared values
func clearMetadata(client *Client, targetObj MetadataHaver) map[string]string {
	target, ok := targetObj.(*Client)
	if !ok || client == target {
		return targetObj.ClearMetadata()
	}
	cleared := make(map[string]string)
	for key, value := range target.ListMetadata() {
		if metadataCanIEditThisKey(client, target, key) && target.DeleteMetadata(key) {
			cleared[key] = value
		}
	}
	return cleared
}

func metadataCanIEditThisTarget(client *Client, targetObj MetadataHaver) bool {
	switch target := targetObj.(type) {
	case *Client:
		return client == target || client.HasRoleCapabs("metadata")
	case *Channel:
		return target.ClientIsAtLeast(client, modes.Operator) || client.HasRoleCapabs("metadata")
	default:
		return false // impossible
	}
}

// metadataKeyVisibility returns the visibility token for `key` on `targetObj`
// and whether `client` is allowed to see that key at all
func metadataKeyVisibility(client *Client, targetObj MetadataHaver, key string) (visibility string, visible bool) {
	if target, ok := targetObj.(*Client); ok && client.server.Config().Metadata.IsPrivateKey(key) {
		return metadataVisibilityPrivate, client == target
	}
	return metadataVisibilityPublic, true
}

func metadataCanISeeThisTarget(client *Client, targetObj MetadataHaver) bool {
	switch target := targetObj.(type) {
	case *Client:
		return true
	case *Channel:
		return target.hasClient(client) || client.HasRoleCapabs("metadata")
	default:
		return false // impossible
	}
}
