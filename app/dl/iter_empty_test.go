package dl

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/pkg/key"
	"github.com/iyear/tdl/pkg/tmessage"
)

func TestIterEmptyExports(t *testing.T) {
	for _, tt := range []struct {
		name    string
		exports [][]int
		want    []int
	}{
		{name: "first", exports: [][]int{nil, {10}}, want: []int{10}},
		{name: "middle", exports: [][]int{{10}, nil, {20}}, want: []int{10, 20}},
		{name: "consecutive", exports: [][]int{{10}, nil, nil, {20}}, want: []int{10, 20}},
		{name: "last", exports: [][]int{{10}, nil, nil}, want: []int{10}},
		{name: "all empty", exports: [][]int{nil, nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var dialogs [][]*tmessage.Dialog
			var users []tg.UserClass
			for n, messages := range tt.exports {
				id := int64(n + 1)
				dialogs = append(dialogs, []*tmessage.Dialog{{Peer: &tg.InputPeerUser{UserID: id}, Messages: messages}})
				users = append(users, &tg.User{ID: id})
			}
			var requests int
			api := tg.NewClient(telegram.InvokeFunc(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				req, ok := input.(*tg.MessagesGetHistoryRequest)
				if !ok {
					return fmt.Errorf("unexpected request %T", input)
				}
				requests++
				message := topicTitleTestMessage(req.OffsetID-1, 0)
				message.PeerID = &tg.PeerUser{UserID: req.Peer.(*tg.InputPeerUser).UserID}
				output.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{message}}
				return nil
			}))
			ctx := t.Context()
			manager := (peers.Options{Cache: &peers.InmemoryCache{}}).Build(api)
			require.NoError(t, manager.Apply(ctx, users, nil))
			it, err := newIter(topicTitleTestPool{api: api}, manager, dialogs, Options{
				Dir: t.TempDir(), Template: "{{.MessageID}}.bin",
			}, 0)
			require.NoError(t, err)

			var got []int
			for it.Next(ctx) {
				e := it.Value().(*iterElem)
				assert.Equal(t, len(got), e.logicalPos)
				got = append(got, e.fromMsg.ID)
				require.NoError(t, e.to.Close())
			}
			require.NoError(t, it.Err())
			assert.Equal(t, tt.want, got)
			assert.Equal(t, len(tt.want), it.logicalPos)
			assert.Equal(t, len(tt.want), it.Total())
			assert.Equal(t, len(tt.want), requests)
		})
	}
}

func TestResumeFingerprintIncludesEmptyExport(t *testing.T) {
	// the original fingerprint hashes chat and message ids in this order: 1, 10, 2, 3, 20.
	const original = "1201f7be709e72587cb8c574a50858a7fb4ead199de764a262dae83b1ec5d1ff"
	ctx := t.Context()
	last := &tg.InputPeerUser{UserID: 3}
	api := tg.NewClient(telegram.InvokeFunc(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
		req, ok := input.(*tg.MessagesGetHistoryRequest)
		if !ok {
			return fmt.Errorf("unexpected request %T", input)
		}
		peer, ok := req.Peer.(*tg.InputPeerUser)
		if !ok || peer.UserID != last.UserID || req.OffsetID != 21 {
			return fmt.Errorf("unexpected history request %v", req)
		}
		message := topicTitleTestMessage(20, 0)
		message.PeerID = &tg.PeerUser{UserID: last.UserID}
		output.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{message}}
		return nil
	}))
	manager := (peers.Options{Cache: &peers.InmemoryCache{}}).Build(api)
	require.NoError(t, manager.Apply(ctx, []tg.UserClass{&tg.User{ID: 3}}, nil))
	it, err := newIter(topicTitleTestPool{api: api}, manager, [][]*tmessage.Dialog{
		{{Peer: &tg.InputPeerUser{UserID: 1}, Messages: []int{10}}},
		{{Peer: &tg.InputPeerUser{UserID: 2}}},
		{{Peer: last, Messages: []int{20}}},
	}, Options{Dir: t.TempDir(), Template: "{{.MessageID}}.bin"}, 0)
	require.NoError(t, err)
	assert.Equal(t, original, it.Fingerprint())
	assert.Equal(t, 2, it.Total())
	store := resumeTestStorage{key.Resume(original): []byte(`{"0":{}}`)}
	require.NoError(t, resume(ctx, store, it, false))
	require.Equal(t, map[int]struct{}{0: {}}, it.Finished())
	require.True(t, it.Next(ctx), "resume should yield the message after the empty export")
	elem := it.Value().(*iterElem)
	require.NoError(t, elem.to.Close())
	assert.Equal(t, 20, elem.fromMsg.ID)
	assert.Equal(t, 1, elem.logicalPos)
	assert.False(t, it.Next(ctx))
	assert.NoError(t, it.Err())
}
