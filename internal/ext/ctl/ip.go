package ctl

import "fmt"

func runIP(cmd commandContext) int {
	fmt.Fprintln(cmd.stderr, "not implemented")
	return 2
}
