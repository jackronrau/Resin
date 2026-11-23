package main

import (
	"context"
	"os"

	"github.com/Resinat/Resin/internal/ext/ctl"
)

func runCtl(args []string) int {
	return ctl.Run(context.Background(), args, ctl.Env{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Getenv: os.Getenv,
	})
}
