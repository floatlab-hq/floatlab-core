package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/floatlab/floatlab-core/pkg/zfsbackup"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	cmd := rootCommand(zfsbackup.Manager{})
	cmd.SetOut(os.Stdout)
	err := cmd.ExecuteContext(ctx)
	stop()
	if err != nil {
		os.Exit(1)
	}
}
