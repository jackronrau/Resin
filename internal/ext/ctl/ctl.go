package ctl

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	defaultServer  = "http://127.0.0.1:2260"
	defaultTimeout = 30 * time.Second
)

// Env supplies streams and environment lookups to Run. HTTPClient optionally
// supplies a client and transport for tests.
type Env struct {
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
	Getenv     func(string) string
	HTTPClient *http.Client
}

// commandContext is passed to each group handler. args begins with the
// subcommand, followed by its flags and positional arguments. client carries
// the context and global connection settings.
type commandContext struct {
	client *Client
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	args   []string
}

// Run runs a resin ctl command and returns its exit status.
func Run(ctx context.Context, args []string, env Env) int {
	if env.Stdout == nil {
		env.Stdout = io.Discard
	}
	if env.Stderr == nil {
		env.Stderr = io.Discard
	}

	var tokenFromEnv string
	if env.Getenv != nil {
		tokenFromEnv = env.Getenv("RESIN_ADMIN_TOKEN")
	}
	flags := flag.NewFlagSet("ctl", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	server := flags.String("server", defaultServer, "Resin server URL")
	token := flags.String("token", tokenFromEnv, "Resin admin token")
	timeout := flags.Duration("timeout", defaultTimeout, "HTTP request timeout")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(env.Stdout, usage)
			return 0
		}
		return usageError(env.Stderr, usage, err)
	}
	if flags.NArg() == 0 {
		return usageError(env.Stderr, usage, nil)
	}

	cmd := commandContext{
		client: newClient(ctx, *server, *token, *timeout, env.HTTPClient),
		stdin:  env.Stdin,
		stdout: env.Stdout,
		stderr: env.Stderr,
		args:   flags.Args()[1:],
	}
	switch group := flags.Arg(0); group {
	case "ip":
		return runIP(cmd)
	case "port":
		if len(cmd.args) == 1 {
			switch cmd.args[0] {
			case "help", "-h", "--help":
				fmt.Fprintln(env.Stdout, portGroupUsage())
				return 0
			}
		}
		return runPort(cmd)
	case "config":
		return runConfig(cmd)
	case "help", "-h", "--help":
		if len(cmd.args) == 0 {
			fmt.Fprintln(env.Stdout, usage)
			return 0
		}
		return usageError(env.Stderr, usage, fmt.Errorf("help takes no arguments"))
	default:
		return usageError(env.Stderr, usage, fmt.Errorf("unknown command %q", group))
	}
}
