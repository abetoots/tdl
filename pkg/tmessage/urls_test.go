package tmessage

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/core/dcpool"
)

type urlTestPool struct {
	dcpool.Pool
	api *tg.Client
}

func (p urlTestPool) Default(context.Context) *tg.Client { return p.api }

func TestFromURLSeparatesPeerTypes(t *testing.T) {
	const id = 42
	api := tg.NewClient(telegram.InvokeFunc(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
		req, ok := input.(*tg.ContactsResolveUsernameRequest)
		if !ok {
			return fmt.Errorf("unexpected request %T", input)
		}
		switch req.Username {
		case "testuser":
			*output.(*tg.ContactsResolvedPeer) = tg.ContactsResolvedPeer{
				Peer: &tg.PeerUser{UserID: id}, Users: []tg.UserClass{&tg.User{ID: id}},
			}
		case "testchannel":
			*output.(*tg.ContactsResolvedPeer) = tg.ContactsResolvedPeer{
				Peer: &tg.PeerChannel{ChannelID: id}, Chats: []tg.ChatClass{&tg.Channel{ID: id}},
			}
		case "testgroup":
			*output.(*tg.ContactsResolvedPeer) = tg.ContactsResolvedPeer{
				Peer: &tg.PeerChat{ChatID: id}, Chats: []tg.ChatClass{&tg.Chat{ID: id}},
			}
		default:
			return fmt.Errorf("unexpected username %q", req.Username)
		}
		return nil
	}))
	urls := []string{"https://t.me/testuser/10", "https://t.me/testchannel/20", "https://t.me/testgroup/40", "https://t.me/testuser/30"}
	want := []*Dialog{
		{Peer: &tg.InputPeerUser{UserID: id}, Messages: []int{10, 30}},
		{Peer: &tg.InputPeerChannel{ChannelID: id}, Messages: []int{20}},
		{Peer: &tg.InputPeerChat{ChatID: id}, Messages: []int{40}},
	}
	for run := 1; run <= 3; run++ {
		got, err := Parse(FromURL(t.Context(), urlTestPool{api: api}, memKV{}, urls))
		require.NoError(t, err)
		assert.Equal(t, want, got, "parse %d", run)
	}
}

func TestFromURLPreservesFirstSeenOrder(t *testing.T) {
	ids := []int64{8, 2, 9, 1, 7, 3, 10, 5, 4, 6}
	users := make(map[string]int64, len(ids))
	var urls []string
	for _, id := range ids {
		name := fmt.Sprintf("testuser%d", id)
		users[name] = id
		urls = append(urls, "https://t.me/"+name+"/10")
	}
	api := tg.NewClient(telegram.InvokeFunc(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
		req, ok := input.(*tg.ContactsResolveUsernameRequest)
		if !ok {
			return fmt.Errorf("unexpected request %T", input)
		}
		id := users[req.Username]
		*output.(*tg.ContactsResolvedPeer) = tg.ContactsResolvedPeer{
			Peer: &tg.PeerUser{UserID: id}, Users: []tg.UserClass{&tg.User{ID: id}},
		}
		return nil
	}))
	dialogs, err := Parse(FromURL(t.Context(), urlTestPool{api: api}, memKV{}, urls))
	require.NoError(t, err)
	var got []int64
	for _, dialog := range dialogs {
		got = append(got, dialog.Peer.(*tg.InputPeerUser).UserID)
	}
	assert.Equal(t, ids, got)
}
