package connector

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// TestMain stands in for cloudflared when the connector starts the test binary
// with Subcommand, the same way it starts dnsync.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == Subcommand {
		fakeCloudflared()
	}
	os.Exit(m.Run())
}

func fakeCloudflared() {
	token := os.Getenv("TUNNEL_TOKEN")
	terminated := make(chan os.Signal, 1)
	signal.Notify(terminated, syscall.SIGTERM)
	fmt.Printf(`{"level":"error","message":"started","time":"2026-12-05T00:00:00Z","token":%q,"leaked":%t}`+"\n", token, os.Getenv("HOME") != "")
	fmt.Fprintln(os.Stderr, "plain output")
	if token == "crash" {
		os.Exit(1)
	}
	<-terminated
	fmt.Printf(`{"level":"info","message":"stopped","token":%q}`+"\n", token)
	os.Exit(0)
}

func TestConnectorReplacesProcessOnTokenChangeAndStops(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	records := make(chan slog.Record, 32)
	connector := New(t.Context(), slog.New(recordHandler(records)))

	connector.Run("first")
	expectRecord(t, records, slog.LevelError, "started", "first")
	expectRecord(t, records, slog.LevelWarn, "plain output", "")
	connector.Run("first")
	connector.Run("second")
	expectRecord(t, records, slog.LevelInfo, "stopped", "first")
	started := expectRecord(t, records, slog.LevelError, "started", "second")
	if leaked := attr(started, "leaked"); leaked != "false" {
		t.Fatalf("cloudflared inherited the daemon environment: leaked=%s", leaked)
	}
	expectRecord(t, records, slog.LevelWarn, "plain output", "")

	connector.Stop()
	expectRecord(t, records, slog.LevelInfo, "stopped", "second")
	select {
	case record := <-records:
		t.Fatalf("unexpected output after Stop: %s", record.Message)
	default:
	}
}

func TestConnectorRestartsAfterExit(t *testing.T) {
	t.Parallel()
	records := make(chan slog.Record, 32)
	connector := New(t.Context(), slog.New(recordHandler(records)))
	defer connector.Stop()

	connector.Run("crash")
	expectRecord(t, records, slog.LevelError, "started", "crash")
	expectRecord(t, records, slog.LevelWarn, "plain output", "")
	expectRecord(t, records, slog.LevelError, "cloudflared exited; restarting", "")
	expectRecord(t, records, slog.LevelError, "started", "crash")
	expectRecord(t, records, slog.LevelWarn, "plain output", "")
	expectRecord(t, records, slog.LevelWarn, "cloudflared exited; restarting", "")
}

func expectRecord(t *testing.T, records <-chan slog.Record, level slog.Level, message, token string) slog.Record {
	t.Helper()
	select {
	case record := <-records:
		if record.Level != level || record.Message != message || attr(record, "token") != token {
			t.Fatalf("got %s %q token=%q, want %s %q token=%q", record.Level, record.Message, attr(record, "token"), level, message, token)
		}
		return record
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %q", message)
		return slog.Record{}
	}
}

func attr(record slog.Record, key string) string {
	value := ""
	record.Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			value = a.Value.String()
			return false
		}
		return true
	})
	return value
}

type recordHandler chan<- slog.Record

func (recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h recordHandler) Handle(_ context.Context, record slog.Record) error {
	h <- record
	return nil
}
func (h recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h recordHandler) WithGroup(string) slog.Handler      { return h }
