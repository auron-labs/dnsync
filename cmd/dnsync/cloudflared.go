package main

import (
	"fmt"
	"os"
	"runtime/debug"

	"github.com/cloudflare/cloudflared/cmd/cloudflared/cliutil"
	"github.com/cloudflare/cloudflared/cmd/cloudflared/tunnel"
	"github.com/cloudflare/cloudflared/cmd/cloudflared/updater"
	"github.com/urfave/cli/v2"
)

// runCloudflared runs cloudflared's tunnel command. The tunnel connector starts
// dnsync this way as a child process, which keeps cloudflared's own Sentry
// client, signal handling, and package state out of the daemon.
func runCloudflared(args []string) int {
	version := cloudflaredVersion()
	buildInfo := cliutil.GetBuildInfo("", version)
	tunnel.Init(buildInfo, make(chan struct{}))
	// The update ticker runs even with --no-autoupdate and panics without this.
	updater.Init(buildInfo)
	app := &cli.App{Name: "cloudflared", Version: version, Commands: tunnel.Commands()}
	if err := app.Run(args); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func cloudflaredVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range info.Deps {
			if dep.Path == "github.com/cloudflare/cloudflared" {
				return dep.Version
			}
		}
	}
	return "DEV"
}
