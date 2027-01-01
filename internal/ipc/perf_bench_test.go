package ipc

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func BenchmarkIPCOpenRoundtrip(b *testing.B) {
	for _, mode := range []string{"Serial", "Parallel"} {
		b.Run(mode, func(b *testing.B) {
			var dir string
			if runtime.GOOS == "windows" {
				dir = b.TempDir()
			} else {
				// Keep the Unix socket path within macOS's 103-byte limit.
				var err error
				dir, err = os.MkdirTemp("/tmp", "bee-ipc-")
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { os.RemoveAll(dir) })
			}
			endpoint := filepath.Join(dir, "ipc")
			const sessionID = "player-1"
			srv, err := Listen(endpoint, func(_ context.Context, req OpenRequest, _ io.Reader) (Session, error) {
				if len(req.Files) != 1 || req.Files[0] != "example.mkv" || req.MPVOptions["volume"] != "50" {
					return Session{}, fmt.Errorf("unexpected open request: %+v", req)
				}
				return Session{ID: sessionID}, nil
			})
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() {
				if err := srv.Close(); err != nil {
					b.Error(err)
				}
			})

			ctx := b.Context()
			client := Client{Endpoint: endpoint}
			request := OpenRequest{Files: []string{"example.mkv"}, MPVOptions: map[string]string{"volume": "50"}}
			open := func() error {
				response, err := client.Open(ctx, request, nil)
				if err != nil {
					return err
				}
				if !response.OK || response.SessionID != sessionID {
					return fmt.Errorf("unexpected open response: %+v", response)
				}
				return nil
			}
			b.ReportAllocs()
			if mode == "Serial" {
				for b.Loop() {
					if err := open(); err != nil {
						b.Fatal(err)
					}
				}
				return
			}
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if err := open(); err != nil {
						b.Error(err)
						return
					}
				}
			})
			b.StopTimer()
			if seconds := b.Elapsed().Seconds(); seconds > 0 {
				b.ReportMetric(float64(b.N)/seconds, "opens/s")
			}
		})
	}
}
