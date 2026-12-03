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
	assert.Equal(t, "1b90c506b118611fca634241b4b61d680a6635303ab649f902234be1a90fab8e", fingerprint(first))

	other := &tmessage.Dialog{Peer: &tg.InputPeerUser{UserID: 42, AccessHash: 99}, Messages: []int{5}}
	ties := []*tmessage.Dialog{user, other}
	sortDialogs(ties, false)
	assert.Equal(t, []*tmessage.Dialog{user, other}, ties)
	reversed := []*tmessage.Dialog{other, user}
	sortDialogs(reversed, false)
	assert.Equal(t, []*tmessage.Dialog{other, user}, reversed)
}

func TestFingerprintWithRepeatedPeerIDs(t *testing.T) {
	dialogs := make([]*tmessage.Dialog, 40)
	for n := range dialogs {
		dialogs[n] = &tmessage.Dialog{Peer: &tg.InputPeerUser{UserID: int64(n % 3)}, Messages: []int{n}}
	}
	sortDialogs(dialogs, false)
	assert.Equal(t, "dc87bc87ee48a2225c8fbf6392c5dbf3485716f69c18607b0e10bd3ee48653f5", fingerprint(dialogs))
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
