package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
)

// Exercise a whole round, including real SQLite commits, without waiting
// for the pacing timer or depending on any specific Telegram limits.
func TestCollectorRound(t *testing.T) {
	for _, count := range []int{100, 1000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			if count > 100 && testing.Short() {
				t.Skip("large tracking list")
			}
			path := filepath.Join(t.TempDir(), "round.db")
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				db, err := stats.Open(ctx, path, false)
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				for i := range count {
					if _, err := db.Track(ctx, sampleChat-int64(i), "", stats.Stats); err != nil {
						t.Fatal(err)
					}
				}
				seen := map[int64]bool{}
				fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
					id, err := strconv.ParseInt(r.Target, 10, 64)
					if err != nil || id > sampleChat || id <= sampleChat-int64(count) {
						t.Fatal(r.Target)
					}
					res := runner.Result{OK: true, Chat: id}
					switch r.Op {
					case "channel inspect":
						if len(seen) == count {
							cancel()
							return runner.Result{}, ctx.Err()
						}
						if seen[id] {
							t.Fatalf("repeated %d before a full round", id)
						}
						res.Channel = &runner.ChannelDetails{Kind: "channel"}
					case "stats posts":
						seen[id] = true
						res.Page = &runner.ArchivePage{Posts: []runner.ArchivePost{{ID: 1, Date: 100}}, Newest: 1, Oldest: 1}
					default:
						t.Fatal(r.Op)
					}
					return res, nil
				}
				var out bytes.Buffer
				if err := collectStats(ctx, runner.Request{Op: "stats serve"}, statsOptions{interval: time.Hour}, db, path, fetch, json.NewEncoder(&out)); err != nil {
					t.Fatal(err)
				}
				c, err := db.Coverage(t.Context())
				if err != nil || len(c) != count || bytes.Count(out.Bytes(), []byte{10}) != count {
					t.Fatal(len(c), count, err)
				}
			})
		})
	}
}
