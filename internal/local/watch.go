package local

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"clit/internal/runner"
)

// Watch uses one connection for the entire stream, including idle periods.
// A broken connection ends the stream so a missed update cannot go unnoticed.
func (p Profile) Watch(ctx context.Context, r runner.Request, emit func(runner.Result) error) error {
	if r.Op != "watch" || r.DryRun {
		return errors.New("expected a live watch request")
	}
	if err := r.Normalize(); err != nil {
		return err
	}
	conn, err := p.connect(ctx)
	if err != nil {
		return err
	}
	return watchConn(ctx, conn, r, emit)
}

func watchConn(ctx context.Context, conn net.Conn, r runner.Request, emit func(runner.Result) error) error {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(r.Timeout + 2*time.Second))
	r.Op = wirePrefix + r.Op
	if err := json.NewEncoder(conn).Encode(r); err != nil {
		return err
	}
	dec := json.NewDecoder(conn)
	for {
		var frame runner.Result
		if err := dec.Decode(&frame); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errors.New("watch connection lost, check history before restarting")
		}
		if !frame.OK {
			if frame.Error == "unknown command" {
				return errors.New("incompatible daemon, run clit daemon stop for this profile and retry")
			}
			return errors.New(frame.Error)
		}
		if frame.Event == "ready" {
			conn.SetDeadline(time.Time{})
		}
		if err := emit(frame); err != nil {
			return err
		}
		if frame.Event == "end" {
			return nil
		}
	}
}
