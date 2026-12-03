package chat

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/query/messages"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/core/storage"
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

func TestExportOutput(t *testing.T) {
	const original = "previous export"
	queryErr := errors.New("history failed")
	for _, tc := range []struct {
		name     string
		existing bool
		cancel   bool
		wantErr  error
	}{
		{name: "interrupted new", wantErr: queryErr},
		{name: "interrupted existing", existing: true, wantErr: queryErr},
		{name: "cancelled new", cancel: true, wantErr: context.Canceled},
		{name: "cancelled existing", existing: true, cancel: true, wantErr: context.Canceled},
		{name: "success replaces existing", existing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			path := filepath.Join(t.TempDir(), "export.json")
			if tc.existing {
				require.NoError(t, os.WriteFile(path, []byte(original), 0o600))
			}
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				req := input.(*tg.MessagesGetHistoryRequest)
				if req.OffsetID == 101 {
					if tc.wantErr == nil {
						data, err := os.ReadFile(path)
						require.NoError(t, err)
						require.Equal(t, original, string(data), "output must stay intact during export")
					}
					return exportTestPage(output, &tg.Message{ID: 7, Date: 100, Message: "hello"})
				}
				require.Equal(t, 7, req.OffsetID)
				if tc.cancel {
					cancel()
				} else if tc.wantErr != nil {
					return tc.wantErr
				}
				return exportTestPage(output)
			})
			opts := ExportOptions{Type: ExportTypeId, Input: []int{0, 100}, Output: path, Filter: "true", All: true, WithContent: true}
			err := Export(ctx, c, exportTestStorage{}, opts)
			require.ErrorIs(t, err, tc.wantErr)
			require.NoFileExists(t, path+".tmp")
			if tc.wantErr != nil && !tc.existing {
				require.NoFileExists(t, path)
				return
			}
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			if tc.wantErr != nil {
				require.Equal(t, original, string(data))
			} else {
				require.Equal(t, exportTestJSON, string(data))
			}
		})
	}
}

func TestExportBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "export.json")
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
}

func TestWriteExportFailure(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("close failure existing=%t", existing), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "export.json")
			const original = "previous export"
			if existing {
				require.NoError(t, os.WriteFile(path, []byte(original), 0o600))
			}
			err := writeExport(t.Context(), path, func(f *os.File) error {
				_, err := f.WriteString(exportTestJSON)
				require.NoError(t, err)
				return f.Close()
			})
			require.ErrorIs(t, err, os.ErrClosed)
			require.NoFileExists(t, path+".tmp")
			if existing {
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, original, string(data))
			} else {
				require.NoFileExists(t, path)
			}
		})
	}
	t.Run("rename failure", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "export.json")
		err := writeExport(t.Context(), path, func(f *os.File) error {
			_, err := f.WriteString(exportTestJSON)
			require.NoError(t, err)
			if runtime.GOOS == windowsGOOS {
				// windows doesn't let the test move an open file.
				t.Skip("requires moving an open file")
			}
			if f.Name() == path {
				require.NoError(t, os.Rename(path, path+".partial"))
			}
			require.NoError(t, os.Mkdir(path, 0o700))
			return os.WriteFile(filepath.Join(path, "sentinel"), []byte("keep me"), 0o600)
		})
		require.Error(t, err)
		require.NoFileExists(t, path+".tmp")
		require.NoFileExists(t, path+".partial")
		data, err := os.ReadFile(filepath.Join(path, "sentinel"))
		require.NoError(t, err)
		require.Equal(t, "keep me", string(data))
	})
}

func TestWriteExportNonRegular(t *testing.T) {
	if runtime.GOOS == windowsGOOS {
		t.Skip("requires /dev/null")
	}
	path := filepath.Join(t.TempDir(), "discard.json")
	require.NoError(t, os.Symlink(os.DevNull, path))
	require.NoError(t, writeExport(t.Context(), path, func(f *os.File) error {
		require.Equal(t, path, f.Name())
		_, err := f.WriteString(exportTestJSON)
		return err
	}))
	target, err := os.Readlink(path)
	require.NoError(t, err)
	require.Equal(t, os.DevNull, target)
	require.NoFileExists(t, path+".tmp")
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
