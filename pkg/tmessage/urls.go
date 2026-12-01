package tmessage

import (
	"context"

	"github.com/gotd/td/constant"
	"go.uber.org/zap"

	"github.com/iyear/tdl/core/dcpool"
	"github.com/iyear/tdl/core/logctx"
	"github.com/iyear/tdl/core/storage"
	"github.com/iyear/tdl/core/util/tutil"
)

func FromURL(ctx context.Context, pool dcpool.Pool, kvd storage.Storage, urls []string) ParseSource {
	return func() ([]*Dialog, error) {
		manager := storage.PeerOptions(kvd).Build(pool.Default(ctx))
		msgMap := make(map[constant.TDLibPeerID]*Dialog)
		msgs := make([]*Dialog, 0)

		for _, u := range urls {
			ch, msgid, err := tutil.ParseMessageLink(ctx, manager, u)
			if err != nil {
				return nil, err
			}
			logctx.From(ctx).Debug("Parse URL",
				zap.String("url", u),
				zap.Int64("peer_id", ch.ID()),
				zap.String("peer_name", ch.VisibleName()),
				zap.Int("msg", msgid))

			key := ch.TDLibPeerID()
			msg, ok := msgMap[key]
			if !ok {
				msg = &Dialog{Peer: ch.InputPeer()}
				msgMap[key] = msg
				msgs = append(msgs, msg)
			}

			msg.Messages = append(msg.Messages, msgid)
		}

		return msgs, nil
	}
}
