package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"gosopds/internal/bot"
	"gosopds/internal/covers"
	"gosopds/internal/logging"
	"gosopds/internal/scan"
	"gosopds/internal/search"
	"gosopds/internal/serve"
	"gosopds/internal/util"
	"gosopds/internal/version"
)

func main() {
	logging.Install()

	cmd := "serve"
	args := []string(nil)
	if len(os.Args) >= 2 {
		cmd = os.Args[1]
		args = os.Args[2:]
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch cmd {
	case "serve":
		err = serve.Run(ctx, args)
	case "scan":
		err = scan.Run(ctx, args)
	case "covers":
		err = covers.Run(ctx, args)
	case "search":
		err = search.Run(ctx, args)
	case "util":
		err = util.Run(ctx, args)
	case "bot":
		err = bot.Run(ctx, args)
	case "version":
		fmt.Println("gosopds", version.Value)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n", cmd)
		fmt.Fprintln(os.Stderr, "usage: gosopds [command] [args]")
		fmt.Fprintln(os.Stderr, "commands: serve | scan | covers | search | util | bot | version")
		fmt.Fprintln(os.Stderr, "without command runs: serve")
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
