// Package connector runs the Cloudflare Tunnel connector, cloudflared, as a
// child process of dnsync.
package connector

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/cenkalti/backoff/v5"
)

// Subcommand is the hidden first argument that makes the dnsync binary run
// cloudflared instead of the daemon.
const Subcommand = "cloudflared"

const (
	// gracePeriod bounds how long cloudflared drains requests after SIGTERM.
	gracePeriod = 10 * time.Second
	// A process that ran this long counts as healthy, so the next restart
	// starts from the shortest delay again.
	healthyRunTime = time.Minute
	maxLogLine     = 1 << 20
)

// Connector keeps one cloudflared process running for a tunnel token and
// restarts it when it exits.
type Connector struct {
	ctx    context.Context //nolint:containedctx // Processes outlive the reconcile that starts them.
	logger *slog.Logger

	mu     sync.Mutex
	token  string
	cancel context.CancelFunc
	done   chan struct{}
}

// New returns a Connector whose processes stop when ctx ends.
func New(ctx context.Context, logger *slog.Logger) *Connector {
	return &Connector{ctx: ctx, logger: logger.With("component", "cloudflared")}
}

// Run starts cloudflared with token, replacing a process that uses another
// token.
func (c *Connector) Run(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done != nil && c.token == token {
		return
	}
	c.stopLocked()
	ctx, cancel := context.WithCancel(c.ctx)
	c.token, c.cancel, c.done = token, cancel, make(chan struct{})
	go c.supervise(ctx, token, c.done)
}

// Stop stops cloudflared and waits for it to exit.
func (c *Connector) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopLocked()
}

func (c *Connector) stopLocked() {
	if c.done == nil {
		return
	}
	c.cancel()
	<-c.done
	c.token, c.cancel, c.done = "", nil, nil
}

func (c *Connector) supervise(ctx context.Context, token string, done chan<- struct{}) {
	defer close(done)
	delays := backoff.NewExponentialBackOff()
	failing := false
	for {
		started := time.Now()
		err := c.runOnce(ctx, token)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= healthyRunTime {
			delays.Reset()
			failing = false
		}
		delay := delays.NextBackOff()
		// Only the first exit of a crash loop is an error, so it is reported to
		// Sentry once.
		level := slog.LevelError
		if failing {
			level = slog.LevelWarn
		}
		failing = true
		c.logger.Log(ctx, level, "cloudflared exited; restarting", "error", err, "delay", delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (c *Connector) runOnce(ctx context.Context, token string) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find dnsync executable: %w", err)
	}
	//nolint:gosec // Runs this same binary with fixed arguments.
	cmd := exec.CommandContext(ctx, executable, Subcommand, "tunnel",
		"--no-autoupdate",
		// An empty path stops cloudflared loading a config file from its
		// default locations, such as one left by a separate install.
		"--config=",
		"--output=json",
		"--grace-period="+gracePeriod.String(),
		"run",
	)
	// Only the token: the daemon's environment holds other secrets, and
	// cloudflared reads TUNNEL_* variables as flags.
	cmd.Env = []string{"TUNNEL_TOKEN=" + token}
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = gracePeriod + 5*time.Second
	output, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("open cloudflared output: %w", err)
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start cloudflared: %w", err)
	}

	scanner := bufio.NewScanner(output)
	scanner.Buffer(nil, maxLogLine)
	for scanner.Scan() {
		c.log(ctx, scanner.Bytes())
	}
	// Keep reading after an overlong line so cloudflared never blocks on a
	// full pipe.
	_, _ = io.Copy(io.Discard, output)
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("cloudflared: %w", err)
	}
	return nil
}

// log re-emits one line of cloudflared's JSON output through dnsync's logger.
func (c *Connector) log(ctx context.Context, line []byte) {
	if len(line) == 0 {
		return
	}
	var entry map[string]any
	if err := json.Unmarshal(line, &entry); err != nil {
		// Output that bypasses cloudflared's logger, such as a usage error or
		// a panic.
		c.logger.WarnContext(ctx, string(line))
		return
	}
	level := slog.LevelInfo
	switch entry["level"] {
	case "trace", "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error", "fatal", "panic":
		level = slog.LevelError
	}
	message, _ := entry["message"].(string)
	attrs := make([]any, 0, 2*len(entry))
	for _, key := range slices.Sorted(maps.Keys(entry)) {
		if key != "level" && key != "message" && key != "time" {
			attrs = append(attrs, key, entry[key])
		}
	}
	c.logger.Log(ctx, level, message, attrs...)
}
