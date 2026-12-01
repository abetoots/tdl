package dl

import (
	"testing"

	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/pkg/tmessage"
)

func TestSortDialogsBreaksPeerTypeTies(t *testing.T) {
	user := &tmessage.Dialog{Peer: &tg.InputPeerUser{UserID: 42}, Messages: []int{10}}
	channel := &tmessage.Dialog{Peer: &tg.InputPeerChannel{ChannelID: 42}, Messages: []int{20}}
	first := []*tmessage.Dialog{user, channel}
	second := []*tmessage.Dialog{channel, user}
	sortDialogs(first, false)
	sortDialogs(second, false)
	assert.Equal(t, first, second)
	assert.Equal(t, fingerprint(first), fingerprint(second))

	other := &tmessage.Dialog{Peer: &tg.InputPeerUser{UserID: 42, AccessHash: 99}, Messages: []int{5}}
	ties := []*tmessage.Dialog{user, other}
	sortDialogs(ties, false)
	assert.Equal(t, []*tmessage.Dialog{user, other}, ties)
}

func TestFingerprintWithDistinctPeerIDs(t *testing.T) {
	// the original fingerprint hashes chat and message ids in this order: 3, 7, 10, 9, 11.
	const original = "b8e2ee733a860768cf526d67677a7f8d9a2bcbab0ac39c70bf9d07e2cd5bfc29"
	it, err := newIter(nil, nil, [][]*tmessage.Dialog{{
		{Peer: &tg.InputPeerChannel{ChannelID: 10}, Messages: []int{11, 9}},
		{Peer: &tg.InputPeerChat{ChatID: 3}, Messages: []int{7}},
	}}, Options{}, 0)
	require.NoError(t, err)
	assert.Equal(t, original, it.Fingerprint())
}
