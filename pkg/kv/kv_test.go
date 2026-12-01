package kv

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/bbolt"

	"github.com/iyear/tdl/core/storage"
)

func TestBoltReadSnapshots(t *testing.T) {
	for _, driver := range []Driver{DriverBolt, DriverLegacy} {
		t.Run(driver.String(), func(t *testing.T) {
			const ns, key = "test", "key"
			db, err := New(driver, map[string]any{"path": filepath.Join(t.TempDir(), "data")})
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, db.Close()) })
			store, err := db.Open(ns)
			require.NoError(t, err)
			ctx := context.Background()
			a := bytes.Repeat([]byte{'a'}, 2048)
			b := bytes.Repeat([]byte{'b'}, 2048)
			require.NoError(t, store.Set(ctx, key, a))
			require.NoError(t, store.Set(ctx, "empty", []byte{}))

			empty, err := store.Get(ctx, "empty")
			require.NoError(t, err)
			require.Equal(t, []byte{}, empty)
			_, err = store.Get(ctx, "missing")
			require.ErrorIs(t, err, storage.ErrNotFound)

			value, err := store.Get(ctx, key)
			require.NoError(t, err)
			meta, err := db.MigrateTo()
			require.NoError(t, err)
			require.Equal(t, []byte{}, meta[ns]["empty"])
			require.Equal(t, a, value)
			require.Equal(t, a, meta[ns][key])
			var copied bool
			require.NoError(t, store.(*legacyKV).db.View(func(tx *bbolt.Tx) error {
				mapped := tx.Bucket([]byte(ns)).Get([]byte(key))
				getCopied := assert.False(t, &mapped[0] == &value[0], "Get aliases bbolt memory")
				migrationCopied := assert.False(t, &mapped[0] == &meta[ns][key][0], "MigrateTo aliases bbolt memory")
				copied = getCopied && migrationCopied
				return nil
			}))
			if !copied {
				return // avoid reading an invalid slice while writes reuse pages
			}

			writes := make(chan error, 1)
			go func() {
				for n := 0; n < 32; n++ {
					if err := store.Set(ctx, key, [][]byte{b, a}[n%2]); err != nil {
						writes <- err
						return
					}
				}
				writes <- nil
			}()
			// copying after the read transaction can still pass this check.
			for {
				v, err := store.Get(ctx, key)
				if assert.NoError(t, err) {
					assert.True(t, bytes.Equal(v, a) || bytes.Equal(v, b), "read a partial value")
				}
				snapshot, err := db.MigrateTo()
				if assert.NoError(t, err) {
					v = snapshot[ns][key]
					assert.True(t, bytes.Equal(v, a) || bytes.Equal(v, b), "migrated a partial value")
				}
				select {
				case err := <-writes:
					require.NoError(t, err)
				default:
					continue
				}
				break
			}
			require.Equal(t, a, value)
			require.Equal(t, a, meta[ns][key])
		})
	}
}

func forEachStorage(t *testing.T, fn func(e Storage, t *testing.T)) {
	storages := map[Driver]map[string]any{
		DriverBolt:   {"path": t.TempDir()},
		DriverLegacy: {"path": filepath.Join(t.TempDir(), "test.db")},
		DriverFile:   {"path": filepath.Join(t.TempDir(), "test.json")},
	}

	for driver, opts := range storages {
		storage, err := New(driver, opts)
		require.NoError(t, err)

		t.Run(driver.String(), func(t *testing.T) {
			fn(storage, t)
		})
		assert.NoError(t, storage.Close())
	}
}

func TestNew(t *testing.T) {
	tests := map[Driver][]struct {
		name    string
		opts    map[string]any
		wantErr bool
	}{
		DriverBolt: {
			{name: "valid", opts: map[string]any{"path": t.TempDir()}, wantErr: false},
			{name: "invalid", opts: map[string]any{"path": ""}, wantErr: true},
		},
		DriverLegacy: {
			{name: "valid", opts: map[string]any{"path": filepath.Join(t.TempDir(), "test.db")}, wantErr: false},
			{name: "invalid", opts: map[string]any{"path": ""}, wantErr: true},
		},
		DriverFile: {
			{name: "valid", opts: map[string]any{"path": filepath.Join(t.TempDir(), "test.json")}, wantErr: false},
		},
		Driver("unknown"): {
			{name: "unknown", opts: map[string]any{"path": ""}, wantErr: true},
		},
	}

	for driver, tests := range tests {
		for _, tt := range tests {
			t.Run(fmt.Sprintf("%v/%s", driver, tt.name), func(t *testing.T) {
				kv, err := New(driver, tt.opts)
				if tt.wantErr {
					assert.Error(t, err)
					assert.Nil(t, kv)
				} else {
					assert.NoError(t, err)
					assert.NotNil(t, kv)
					assert.NoError(t, kv.Close())
				}
			})
		}
	}
}

func TestStorage_Open(t *testing.T) {
	forEachStorage(t, func(e Storage, t *testing.T) {
		for _, ns := range []string{"foo", "bar", "foo"} {
			kv, err := e.Open(ns)
			require.NoError(t, err)
			require.NotNil(t, kv)
		}
	})
}

func TestStorage_Namespaces(t *testing.T) {
	namespaces := []string{"foo", "bar", "baz"}

	forEachStorage(t, func(e Storage, t *testing.T) {
		for _, ns := range namespaces {
			kv, err := e.Open(ns)
			require.NoError(t, err)
			require.NotNil(t, kv)
		}

		ns, err := e.Namespaces()
		require.NoError(t, err)
		require.ElementsMatch(t, namespaces, ns)
	})
}

func TestStorage_MigrateTo(t *testing.T) {
	meta := Meta{
		"foo": {
			"1": []byte("2"),
			"3": []byte("4"),
			"5": []byte("6"),
		},
		"bar": {
			"7":  []byte("8"),
			"9":  []byte("10"),
			"11": []byte("12"),
		},
	}

	forEachStorage(t, func(e Storage, t *testing.T) {
		for ns, pairs := range meta {
			kv, err := e.Open(ns)
			require.NoError(t, err)
			require.NotNil(t, kv)

			for key, value := range pairs {
				require.NoError(t, kv.Set(context.TODO(), key, value))
			}
		}

		m, err := e.MigrateTo()
		assert.NoError(t, err)
		assert.Equal(t, meta, m)
	})
}

func TestStorage_MigrateFrom(t *testing.T) {
	meta := Meta{
		"foo": {
			"1": []byte("2"),
			"3": []byte("4"),
			"5": []byte("6"),
		},
		"bar": {
			"7":  []byte("8"),
			"9":  []byte("10"),
			"11": []byte("12"),
		},
	}

	forEachStorage(t, func(e Storage, t *testing.T) {
		require.NoError(t, e.MigrateFrom(meta))

		for ns, pairs := range meta {
			kv, err := e.Open(ns)
			require.NoError(t, err)
			require.NotNil(t, kv)

			for key, value := range pairs {
				v, err := kv.Get(context.TODO(), key)
				require.NoError(t, err)
				require.Equal(t, value, v)
			}
		}
	})
}
