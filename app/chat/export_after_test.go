package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/stretchr/testify/require"

	"github.com/iyear/tdl/pkg/key"
)

const (
	exportList    = `{"id":42,"messages":[{"id":11,"type":"message"}]}`
	emptyList     = `{"id":42,"messages":[]}`
	noNewMessages = "No new messages"
)

func writeExportList(t *testing.T, path, body string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func readExportList(t *testing.T, path string) (int64, []int) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var list struct {
		ID       int64
		Messages []Message
	}
	require.NoError(t, json.Unmarshal(data, &list))
	ids := make([]int, 0, len(list.Messages))
	for _, msg := range list.Messages {
		ids = append(ids, msg.ID)
	}
	return list.ID, ids
}

func TestExportAfterHighestID(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lists []string
		want  []int
	}{
		{
			name:  "unordered non-media message",
			lists: []string{`{"id":42,"messages":[{"id":8,"type":"message"},{"id":11,"type":"message","text":"text only"},{"id":9,"type":"message","file":"photo.jpg"}]}`},
			want:  []int{13, 12},
		},
		{
			name:  "highest ID across lists",
			lists: []string{exportList, `{"id":42,"messages":[{"id":12,"type":"message"}]}`, exportList, emptyList},
			want:  []int{13},
		},
		{
			name: "Telegram Desktop",
			lists: []string{`{"name":"Example","type":"private_supergroup","messages":[
				{"id":99,"type":"service","action":"join_group_by_link"},
				{"id":98.5,"type":"service"},
				{"id":10,"type":"message","date_unixtime":"1700000000","text":["example",{"type":"bold","text":" text"}],"photo":"photos/image.jpg"},
				{"id":0,"type":"message"},{"id":-2,"type":"message"}],"id":42}`},
			want: []int{13, 12, 11},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			opts := ExportOptions{Type: ExportTypeId, Input: []int{0, math.MaxInt}, Output: filepath.Join(dir, "export.json"), Filter: "true", All: true}
			for i, list := range tc.lists {
				opts.After = append(opts.After, writeExportList(t, filepath.Join(dir, fmt.Sprintf("list-%d.json", i)), list))
			}
			resume := key.Resume("old download")
			kvd := exportTestStorage{resume: []byte("resume data")}
			download := writeExportList(t, filepath.Join(dir, "download.zip"), "download data")
			calls := 0
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				calls++
				if input.(*tg.MessagesGetHistoryRequest).OffsetID != 0 {
					return exportTestPage(output)
				}
				return exportTestPage(output, &tg.Message{ID: 13}, &tg.Message{ID: 11}, &tg.Message{ID: 12}, &tg.Message{ID: 9})
			})
			require.NoError(t, Export(t.Context(), c, kvd, opts))
			id, ids := readExportList(t, opts.Output)
			require.EqualValues(t, 42, id)
			require.Equal(t, tc.want, ids)
			require.Equal(t, 1, calls)
			for i, path := range opts.After {
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, tc.lists[i], string(data))
			}
			require.Equal(t, "resume data", string(kvd[resume]))
			data, err := os.ReadFile(download)
			require.NoError(t, err)
			require.Equal(t, "download data", string(data))
		})
	}
}

func TestExportAfterFilters(t *testing.T) {
	for _, tc := range []struct {
		name       string
		typ        ExportType
		input      []int
		offsetID   int
		offsetDate int
		want       []int
	}{
		{"time", ExportTypeTime, []int{100, 250}, 0, 251, []int{13}},
		{"id", ExportTypeId, []int{13, 13}, 14, 0, []int{13}},
		{"last", ExportTypeLast, []int{4}, 0, 0, []int{13, 12}},
		{"last limits newer messages", ExportTypeLast, []int{1}, 0, 0, []int{13}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			opts := ExportOptions{
				Type: tc.typ, Input: tc.input, Output: filepath.Join(dir, "export.json"), Filter: "true", All: true,
				After: []string{writeExportList(t, filepath.Join(dir, "old.json"), exportList)},
			}
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				req := input.(*tg.MessagesGetHistoryRequest)
				if req.OffsetID == 10 {
					return exportTestPage(output)
				}
				require.Equal(t, tc.offsetID, req.OffsetID)
				require.Equal(t, tc.offsetDate, req.OffsetDate)
				return exportTestPage(output, &tg.Message{ID: 13, Date: 250}, &tg.Message{ID: 12, Date: 90},
					&tg.Message{ID: 11, Date: 80}, &tg.Message{ID: 10, Date: 70})
			})
			require.NoError(t, Export(t.Context(), c, exportTestStorage{}, opts))
			_, ids := readExportList(t, opts.Output)
			require.Equal(t, tc.want, ids)
		})
	}
}

func TestExportAfterStopsBeforeFilters(t *testing.T) {
	media := &tg.MessageMediaDocument{Document: &tg.Document{ID: 80, MimeType: "application/zip"}}
	attachment := func(id int) *tg.Message {
		m := &tg.Message{ID: id}
		m.SetMedia(media)
		return m
	}
	for _, tc := range []struct {
		name   string
		cutoff tg.MessageClass
		filter string
	}{
		{"text only", &tg.Message{ID: 11, Message: "text only"}, "true"},
		{"expression rejects", attachment(11), "ID != 11"},
		{"service message", &tg.MessageService{ID: 11}, "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			opts := ExportOptions{
				Type: ExportTypeId, Input: []int{0, math.MaxInt}, Filter: tc.filter, Output: filepath.Join(dir, "export.json"),
				After: []string{writeExportList(t, filepath.Join(dir, "old.json"), exportList)},
			}
			calls := 0
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				calls++
				if input.(*tg.MessagesGetHistoryRequest).OffsetID != 0 {
					return exportTestPage(output)
				}
				// end the page at the cutoff so skipping it would fetch again.
				return exportTestPage(output, attachment(13), tc.cutoff)
			})
			require.NoError(t, Export(t.Context(), c, exportTestStorage{}, opts))
			_, ids := readExportList(t, opts.Output)
			require.Equal(t, []int{13}, ids)
			require.Equal(t, 1, calls)
		})
	}
}

func TestExportAfterThread(t *testing.T) {
	for _, tc := range []struct {
		name      string
		broadcast bool
		listID    int64
		wantErr   string
	}{
		{name: "topic with media filter", listID: 42},
		{name: "reply uses linked group", broadcast: true, listID: 99},
		{name: "reply rejects channel ID", broadcast: true, listID: 42, wantErr: "chat ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeExportList(t, filepath.Join(dir, "export.json"), "keep me")
			list := writeExportList(t, filepath.Join(dir, "old.json"), fmt.Sprintf(`{"id":%d,"messages":[{"id":11,"type":"message"}]}`, tc.listID))
			channel := &tg.Channel{ID: 42, Broadcast: tc.broadcast, Forum: !tc.broadcast, Megagroup: !tc.broadcast}
			calls := 0
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				switch req := input.(type) {
				case *tg.ContactsResolveUsernameRequest:
					*output.(*tg.ContactsResolvedPeer) = tg.ContactsResolvedPeer{
						Peer: &tg.PeerChannel{ChannelID: 42}, Chats: []tg.ChatClass{channel},
					}
				case *tg.ChannelsGetFullChannelRequest:
					full := &tg.ChannelFull{ID: 42}
					full.SetLinkedChatID(99)
					output.(*tg.MessagesChatFull).FullChat = full
				case *tg.MessagesGetRepliesRequest:
					require.Equal(t, 5, req.MsgID)
					calls++
					if req.OffsetID != 0 {
						return exportTestPage(output)
					}
					media := &tg.MessageMediaDocument{Document: &tg.Document{ID: 80, MimeType: "application/zip"}}
					attachment := func(id, views int) *tg.Message {
						m := &tg.Message{ID: id, Views: views}
						m.SetMedia(media)
						return m
					}
					return exportTestPage(output, attachment(15, 0), &tg.Message{ID: 14, Views: 2}, attachment(13, 2), attachment(11, 2))
				default:
					return fmt.Errorf("unexpected request %T", req)
				}
				return nil
			})
			err := Export(t.Context(), c, exportTestStorage{}, ExportOptions{
				Type: ExportTypeId, Input: []int{0, math.MaxInt}, Chat: "test_channel", Thread: 5, Filter: "Views > 0",
				Output: path, After: []string{list},
			})
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				data, readErr := os.ReadFile(path)
				require.NoError(t, readErr)
				require.Equal(t, "keep me", string(data))
				require.Zero(t, calls)
				return
			}
			require.NoError(t, err)
			id, ids := readExportList(t, path)
			require.Equal(t, tc.listID, id)
			require.Equal(t, []int{13}, ids)
			require.Equal(t, 1, calls)
		})
	}
}

func TestExportAfterNothingNew(t *testing.T) {
	for _, tc := range []struct {
		name       string
		after      bool
		filter     string
		wantIDs    []int
		wantNotice bool
	}{
		{name: "nothing new with after", after: true, filter: "ID == 11", wantIDs: []int{}, wantNotice: true},
		{name: "messages exported with after", after: true, filter: "true", wantIDs: []int{13}},
		{name: "no match without after", filter: "false", wantIDs: []int{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			opts := ExportOptions{
				Type: ExportTypeId, Input: []int{0, math.MaxInt}, Filter: tc.filter, All: true, Output: filepath.Join(dir, "export.json"),
			}
			if tc.after {
				opts.After = []string{writeExportList(t, filepath.Join(dir, "old.json"), exportList)}
			}
			c := exportTestClient(func(_ context.Context, input bin.Encoder, output bin.Decoder) error {
				if input.(*tg.MessagesGetHistoryRequest).OffsetID == 0 {
					return exportTestPage(output, &tg.Message{ID: 13}, &tg.Message{ID: 11})
				}
				return exportTestPage(output)
			})
			log, err := captureExportStdout(t, func() error { return Export(t.Context(), c, exportTestStorage{}, opts) })
			require.NoError(t, err)
			id, ids := readExportList(t, opts.Output)
			require.EqualValues(t, 42, id)
			require.Equal(t, tc.wantIDs, ids)
			if tc.wantNotice {
				data, err := os.ReadFile(opts.Output)
				require.NoError(t, err)
				require.Equal(t, emptyList, string(data))
				require.Contains(t, log, noNewMessages)
			} else {
				require.NotContains(t, log, noNewMessages)
			}
		})
	}
}

func TestExportAfterValidation(t *testing.T) {
	const defaultOutput = "tdl-export.json"
	const invalidMessageID = "invalid message ID"

	for _, tc := range []struct {
		name    string
		list    string
		wantErr string
	}{
		{"missing file", "", "old.json"},
		{"invalid JSON", `{"id":42,"messages":[{"id":11,"type":"message"},]}`, "old.json"},
		{"invalid nested JSON", `{"id":42,"messages":[{"id":11,"type":"message","text":["\q"]}]}`, "old.json"},
		{"truncated JSON", `{"id":42,"messages":[{"id":11,"type":"message"}]`, "old.json"},
		{"trailing JSON", exportList + `{}`, "old.json"},
		{"truncated trailing JSON", exportList + `{"id":`, "old.json"},
		{"decimal ID", `{"id":42,"messages":[{"id":11,"type":"message"},{"id":12.0,"type":"message"}]}`, invalidMessageID},
		{"exponent ID", `{"id":42,"messages":[{"id":11,"type":"message"},{"type":"message","id":1e3}]}`, invalidMessageID},
		{"fractional ID", `{"id":42,"messages":[{"id":11,"type":"message"},{"id":1.5,"type":"message"}]}`, invalidMessageID},
		{"overflowing ID", `{"id":42,"messages":[{"id":11,"type":"message"},{"id":9223372036854775808,"type":"message"}]}`, invalidMessageID},
		{"string ID", `{"id":42,"messages":[{"id":11,"type":"message"},{"id":"12","type":"message"}]}`, invalidMessageID},
		{"missing ID", `{"id":42,"messages":[{"id":11,"type":"message"},{"type":"message"}]}`, invalidMessageID},
		{"ID above 32 bits", `{"id":42,"messages":[{"id":11,"type":"message"},{"id":3000000000,"type":"message"}]}`, invalidMessageID},
		{"missing chat ID", `{"messages":[{"id":11,"type":"message"}]}`, "no chat ID"},
		{"another chat", `{"id":43,"messages":[{"id":11,"type":"message"}]}`, "chat ID"},
		{"empty list without chat ID", `{"messages":[]}`, "no chat ID"},
		{"empty list from another chat", `{"id":43,"messages":[]}`, "has chat ID 43, expected 42"},
		{"all lists empty", emptyList, "no messages"},
		{"no eligible messages", `{"id":42,"messages":[{"id":0,"type":"message"},{"id":-1,"type":"message"},{"id":11,"type":"service"}]}`, "no messages"},
		{"same output", "@output", "same path"},
		{"default output", defaultOutput, "same path"},
		{"relative versus absolute", "./export.json", "same path"},
		{"letter case", "EXPORT.JSON", "same path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			path := filepath.Join(dir, "export.json")
			list := filepath.Join(dir, "old.json")
			if tc.list == defaultOutput {
				path, list = defaultOutput, defaultOutput
			} else if tc.list == "@output" {
				list = path
			} else if tc.list == "./export.json" || tc.list == "EXPORT.JSON" {
				list = tc.list
			} else if tc.list != "" {
				writeExportList(t, list, tc.list)
			}
			writeExportList(t, path, exportList)
			calls := 0
			c := exportTestClient(func(_ context.Context, _ bin.Encoder, output bin.Decoder) error {
				calls++
				return exportTestPage(output)
			})
			err := Export(t.Context(), c, exportTestStorage{}, ExportOptions{
				Type: ExportTypeId, Input: []int{0, math.MaxInt}, Filter: "true", Output: path,
				After: []string{writeExportList(t, filepath.Join(dir, "empty.json"), emptyList), list},
			})
			require.ErrorContains(t, err, tc.wantErr)
			if tc.wantErr == invalidMessageID {
				require.ErrorContains(t, err, filepath.Base(list))
			}
			require.Zero(t, calls)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, exportList, string(data))
		})
	}
}

func TestExportAfterSymlinkPaths(t *testing.T) {
	if runtime.GOOS == windowsGOOS {
		t.Skip("requires unix symlink traversal")
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "archive")
	subdir := filepath.Join(archive, "subdir")
	require.NoError(t, os.MkdirAll(subdir, 0o700))
	link := filepath.Join(dir, "link")
	require.NoError(t, os.Symlink(subdir, link))
	old := writeExportList(t, filepath.Join(archive, "old.json"), exportList)
	writeExportList(t, filepath.Join(dir, "old.json"), `{"id":42,"messages":[{"id":12,"type":"message"}]}`)
	opts := ExportOptions{
		Type: ExportTypeId, Input: []int{0, math.MaxInt}, Filter: "true", All: true,
		After: []string{link + "/../old.json"},
	}
	t.Run("reads the path as given", func(t *testing.T) {
		opts.Output = filepath.Join(dir, "output.json")
		c := exportTestClient(func(_ context.Context, _ bin.Encoder, output bin.Decoder) error {
			return exportTestPage(output, &tg.Message{ID: 12}, &tg.Message{ID: 11})
		})
		require.NoError(t, Export(t.Context(), c, exportTestStorage{}, opts))
		_, ids := readExportList(t, opts.Output)
		require.Equal(t, []int{12}, ids)
	})
	t.Run("rejects an alias of the output", func(t *testing.T) {
		opts.Output = old
		c := exportTestClient(func(_ context.Context, _ bin.Encoder, output bin.Decoder) error {
			return exportTestPage(output)
		})
		err := Export(t.Context(), c, exportTestStorage{}, opts)
		require.ErrorContains(t, err, "same file")
		data, err := os.ReadFile(old)
		require.NoError(t, err)
		require.Equal(t, exportList, string(data))
	})
}

func TestExportAfterHardLink(t *testing.T) {
	dir := t.TempDir()
	old := writeExportList(t, filepath.Join(dir, "old.json"), exportList)
	alias := filepath.Join(dir, "alias.json")
	require.NoError(t, os.Link(old, alias))
	c := exportTestClient(func(_ context.Context, _ bin.Encoder, output bin.Decoder) error {
		return exportTestPage(output)
	})
	err := Export(t.Context(), c, exportTestStorage{}, ExportOptions{
		Type: ExportTypeId, Input: []int{0, math.MaxInt}, Filter: "true", Output: old, After: []string{alias},
	})
	require.ErrorContains(t, err, "same file")
	data, err := os.ReadFile(old)
	require.NoError(t, err)
	require.Equal(t, exportList, string(data))
}

func TestExportAfterRequiresMessagesArray(t *testing.T) {
	for name, list := range map[string]string{
		"users list":      `{"id":42,"users":[]}`,
		"null messages":   `{"id":42,"messages":null}`,
		"object messages": `{"id":42,"messages":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			old := writeExportList(t, filepath.Join(dir, "old.json"), exportList)
			other := writeExportList(t, filepath.Join(dir, "other.json"), list)
			// beside a valid list, a file without messages must still be refused
			_, err := exportCutoff(t.Context(), filepath.Join(dir, "new.json"), []string{old, other}, 42)
			require.ErrorContains(t, err, "other.json")
			require.ErrorContains(t, err, "messages")
		})
	}
}
