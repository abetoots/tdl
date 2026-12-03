package chat

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bcicen/jstream"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/core/dcpool"
	"github.com/iyear/tdl/core/storage"
	"github.com/iyear/tdl/pkg/tmessage"
)

type exportTestStorage map[string][]byte

func (s exportTestStorage) Get(_ context.Context, key string) ([]byte, error) {
	if value, ok := s[key]; ok {
		return value, nil
	}
	return nil, storage.ErrNotFound
}

func (s exportTestStorage) Set(_ context.Context, key string, value []byte) error {
	s[key] = value
	return nil
}

func (s exportTestStorage) Delete(_ context.Context, key string) error {
	delete(s, key)
	return nil
}

const (
	exportTestJSON = `{"id":42,"messages":[{"id":7,"type":"message","file":"","date":100,"text":"hello"}]}`
	windowsGOOS    = "windows"
)

func exportTestClient(query telegram.InvokeFunc) *telegram.Client {
	return telegram.NewClient(1, "test", telegram.Options{
		Middlewares: []telegram.Middleware{telegram.MiddlewareFunc(func(tg.Invoker) telegram.InvokeFunc {
			return func(ctx context.Context, input bin.Encoder, output bin.Decoder) error {
				if _, ok := input.(*tg.UsersGetUsersRequest); ok {
					output.(*tg.UserClassVector).Elems = []tg.UserClass{&tg.User{ID: 42, Self: true}}
					return nil
				}
				return query(ctx, input, output)
			}
		})},
	})
}

func exportTestPage(output bin.Decoder, items ...tg.MessageClass) error {
	output.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessagesSlice{Messages: items}
	return nil
}

func captureExportStdout(t *testing.T, run func() error) (string, error) {
	t.Helper()
	stdout, err := os.Create(filepath.Join(t.TempDir(), "stdout.txt"))
	require.NoError(t, err)
	saved := os.Stdout
	os.Stdout = stdout
	defer func() {
		os.Stdout = saved
		_ = stdout.Close()
	}()
	runErr := run()
	log, err := os.ReadFile(stdout.Name())
	require.NoError(t, err)
	return string(log), runErr
}

type exportTestPool struct {
	dcpool.Pool
	client *tg.Client
}

func (p exportTestPool) Default(context.Context) *tg.Client { return p.client }

func TestExportInterrupted(t *testing.T) {
	queryErr := errors.New("history failed")
	for _, tc := range []struct {
		name    string
		after   bool
		wantErr error
	}{
		{name: "history error", wantErr: queryErr},
		{name: "history error with after", after: true, wantErr: queryErr},
		{name: "cancelled", wantErr: context.Canceled},
		{name: "cancelled with after", after: true, wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			dir := t.TempDir()
			path := writeExportList(t, filepath.Join(dir, "export.json"), exportList)
			opts := ExportOptions{Type: ExportTypeId, Input: []int{0, 100}, Output: path, Filter: "true", All: true, WithContent: true}
			const source = `{"id":42,"messages":[{"id":6,"type":"message"}]}`
			if tc.after {
				opts.After = []string{writeExportList(t, filepath.Join(dir, "old.json"), source)}
			}
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				req, ok := input.(*tg.MessagesGetHistoryRequest)
				if !ok {
					return errors.New("unexpected request")
				}
				if req.OffsetID == 101 {
					return exportTestPage(output, &tg.Message{ID: 7, Date: 100, Message: "hello"})
				}
				require.Equal(t, 7, req.OffsetID)
				if tc.wantErr == context.Canceled {
					cancel()
					return exportTestPage(output)
				}
				return tc.wantErr
			})
			kvd := exportTestStorage{}
			log, err := captureExportStdout(t, func() error { return Export(ctx, c, kvd, opts) })
			require.ErrorIs(t, err, tc.wantErr)
			if tc.after {
				assert.NotContains(t, log, noNewMessages)
			}
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, strings.TrimSuffix(exportTestJSON, "]}"), string(data))
			_, _, err = readExportIDs(t.Context(), path)
			assert.Error(t, err, "--after reader accepted the interrupted export")
			_, err = tmessage.Parse(tmessage.FromFile(t.Context(), exportTestPool{client: c.API()}, kvd, []string{path}, true))
			assert.ErrorAs(t, err, new(jstream.DecoderError), "download reader must reject the incomplete JSON")
			if tc.after {
				data, err := os.ReadFile(opts.After[0])
				require.NoError(t, err)
				require.Equal(t, source, string(data))
			}
		})
	}
}

func TestExportBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "export.json")
	c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
		if input.(*tg.MessagesGetHistoryRequest).OffsetID == 101 {
			return exportTestPage(output, &tg.Message{ID: 7, Date: 100, Message: "hello"})
		}
		return exportTestPage(output)
	})
	require.NoError(t, Export(t.Context(), c, exportTestStorage{}, ExportOptions{
		Type: ExportTypeId, Input: []int{0, 100}, Output: path, Filter: "true", All: true, WithContent: true,
	}))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, exportTestJSON, string(data))
	reference, err := os.Create(filepath.Join(dir, "reference.json"))
	require.NoError(t, err)
	require.NoError(t, reference.Close())
	want, err := os.Stat(reference.Name())
	require.NoError(t, err)
	got, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, want.Mode().Perm(), got.Mode().Perm())
}

func TestExportSymlinkOutput(t *testing.T) {
	dir := t.TempDir()
	target := writeExportList(t, filepath.Join(dir, "target.json"), exportList)
	path := filepath.Join(dir, "export.json")
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	c := exportTestClient(func(_ context.Context, _ bin.Encoder, output bin.Decoder) error {
		return exportTestPage(output)
	})
	require.NoError(t, Export(t.Context(), c, exportTestStorage{}, ExportOptions{
		Type: ExportTypeId, Input: []int{0, math.MaxInt}, Output: path, Filter: "true",
	}))
	data, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, emptyList, string(data))
	link, err := os.Readlink(path)
	assert.NoError(t, err)
	assert.Equal(t, target, link)
}

func TestExportHistoryContinuesAfterShortPage(t *testing.T) {
	ctx := t.Context()
	opts := ExportOptions{Type: ExportTypeTime, Input: []int{100, 200}}
	requests := []messages.Request{
		{OffsetDate: 201, Limit: 100},
		{OffsetID: 9, Limit: 100},
		{OffsetID: 7, Limit: 100},
		{OffsetID: 5, Limit: 100},
	}
	pages := []tg.MessagesMessagesClass{
		&tg.MessagesMessagesSlice{Messages: []tg.MessageClass{
			&tg.Message{ID: 9, Date: 200},
			&tg.Message{ID: 10, Date: 200},
		}},
		&tg.MessagesMessagesSlice{Messages: []tg.MessageClass{
			&tg.MessageEmpty{ID: 7},
			&tg.Message{ID: 8, Date: 200}, // Same timestamp as the first page's cursor.
		}},
		&tg.MessagesMessagesSlice{Messages: []tg.MessageClass{
			&tg.Message{ID: 5, Date: 199},
		}},
		&tg.MessagesMessagesSlice{},
	}

	var calls int
	q := messages.QueryFunc(func(_ context.Context, req messages.Request) (tg.MessagesMessagesClass, error) {
		require.Less(t, calls, len(requests))
		require.Equal(t, requests[calls], req)
		page := pages[calls]
		calls++
		return page, nil
	})

	var ids []int
	for msg, err := range exportHistory(ctx, q, opts) {
		require.NoError(t, err)
		ids = append(ids, msg.GetID())
	}
	require.Equal(t, []int{10, 9, 8, 5}, ids)
	require.Equal(t, len(requests), calls)
}

func TestExportHistoryInitialOffset(t *testing.T) {
	for _, tt := range []struct {
		name string
		typ  ExportType
		end  int
		want messages.Request
	}{
		{"unbounded time", ExportTypeTime, math.MaxInt, messages.Request{Limit: 100}},
		{"unbounded ID", ExportTypeId, math.MaxInt, messages.Request{Limit: 100}},
		{"inclusive ID", ExportTypeId, 42, messages.Request{OffsetID: 43, Limit: 100}},
		{"maximum wire ID", ExportTypeId, math.MaxInt32, messages.Request{Limit: 100}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			q := messages.QueryFunc(func(_ context.Context, req messages.Request) (tg.MessagesMessagesClass, error) {
				calls++
				require.Equal(t, tt.want, req)
				return &tg.MessagesMessages{}, nil
			})

			opts := ExportOptions{Type: tt.typ, Input: []int{0, tt.end}}
			for _, err := range exportHistory(t.Context(), q, opts) {
				t.Fatalf("empty response yielded a result: %v", err)
			}
			require.Equal(t, 1, calls)
		})
	}
}
