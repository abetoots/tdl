package chat

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-faster/jx"
)

const exportIDField = "id"

func exportCutoff(ctx context.Context, output string, lists []string, chatID int64) (int, error) {
	outputPath, err := filepath.Abs(output)
	if err != nil {
		return 0, err
	}
	outputInfo, _ := os.Stat(output)

	highest := 0
	for _, list := range lists {
		path, err := filepath.Abs(list)
		if err != nil {
			return 0, err
		}
		if strings.EqualFold(outputPath, path) {
			return 0, fmt.Errorf("output and --after file %q use the same path", list)
		}
		if outputInfo != nil {
			if info, err := os.Stat(list); err == nil && os.SameFile(outputInfo, info) {
				return 0, fmt.Errorf("output and --after file %q refer to the same file", list)
			}
		}

		id, lastID, err := readExportIDs(ctx, list)
		if err != nil {
			return 0, fmt.Errorf("read --after file %q: %w", list, err)
		}
		if id == 0 {
			return 0, fmt.Errorf("--after file %q has no chat ID", list)
		}
		if id != chatID {
			return 0, fmt.Errorf("--after file %q has chat ID %d, expected %d", list, id, chatID)
		}
		highest = max(highest, lastID)
	}
	if highest == 0 {
		return 0, errors.New("--after files contain no messages")
	}
	return highest, nil
}

func readExportIDs(ctx context.Context, path string) (int64, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = f.Close() }()

	d := jx.Decode(f, 4096)
	var chatID int64
	highest := 0
	sawMessages := false
	if err := d.Obj(func(d *jx.Decoder, key string) error {
		switch {
		case key == exportIDField && d.Next() == jx.Number:
			var err error
			chatID, err = d.Int64()
			return err
		case key == "messages" && d.Next() == jx.Array:
			sawMessages = true
			return d.Arr(func(d *jx.Decoder) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				id, err := readExportMessageID(d)
				highest = max(highest, id)
				return err
			})
		default:
			return d.Skip()
		}
	}); err != nil {
		return 0, 0, err
	}
	switch err := d.Skip(); err {
	case io.EOF:
		if !sawMessages {
			return 0, 0, errors.New("no messages array")
		}
		return chatID, highest, nil
	case nil:
		return 0, 0, errors.New("unexpected JSON after export list")
	default:
		return 0, 0, err
	}
}

func readExportMessageID(d *jx.Decoder) (int, error) {
	if d.Next() != jx.Object {
		return 0, d.Skip()
	}
	var id int
	idErr := errors.New("missing")
	var typ string
	err := d.Obj(func(d *jx.Decoder, key string) error {
		switch {
		case key == exportIDField:
			if d.Next() != jx.Number {
				idErr = errors.New("expected a JSON integer")
				return d.Skip()
			}
			number, err := d.Num()
			if err != nil {
				return err
			}
			// telegram message ids are 32-bit
			value, err := strconv.ParseInt(number.String(), 10, 32)
			id, idErr = int(value), err
			return nil
		case key == "type" && d.Next() == jx.String:
			var err error
			typ, err = d.Str()
			return err
		default:
			return d.Skip()
		}
	})
	if err != nil || typ != "message" {
		return 0, err
	}
	if idErr != nil {
		return 0, fmt.Errorf("invalid message ID: %w", idErr)
	}
	return id, nil
}
