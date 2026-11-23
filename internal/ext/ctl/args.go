package ctl

import (
	"flag"
	"strings"
)

// parseInterspersed keeps flags and their values together and moves positional
// arguments after a terminator so that FlagSet can parse the flags normally.
func parseInterspersed(fs *flag.FlagSet, args []string) error {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			positional = append(positional, arg)
			continue
		}

		flags = append(flags, arg)
		name, _, hasValue := strings.Cut(strings.TrimPrefix(arg, "-"), "=")
		f := fs.Lookup(strings.TrimPrefix(name, "-"))
		if f == nil || hasValue {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 == len(args) {
			return fs.Parse(flags)
		}
		i++
		flags = append(flags, args[i])
	}
	if len(positional) > 0 {
		flags = append(flags, "--")
		flags = append(flags, positional...)
	}
	return fs.Parse(flags)
}
