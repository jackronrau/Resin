package ctl

import "strings"

const usage = `Usage: resin ctl [--server URL] [--token TOKEN] [--timeout DURATION] <group> <command> [args]
       resin ctl help | -h | --help

Global flags (before the group)
  --server URL        Resin server URL (default ` + defaultServer + `)
  --token TOKEN       Admin token (defaults to RESIN_ADMIN_TOKEN)
  --timeout DURATION  HTTP request timeout (default 30s)

Commands
  ip list          List IP quality records
  ip show          Show details for an IP
  ip recheck       Queue an IP quality recheck
  ip stats         Show queue statistics and check-service status
  port list        List pinned ports
  port create      Pin an exit IP to a port
  port batch       Create multiple pinned ports
  port show        Show a pinned port
  port delete      Delete a pinned port
  port enable      Enable a pinned port
  port disable     Disable a pinned port
  port label       Update a pinned port's label
  port recommend   Find replacement exit IPs
  port switch      Switch a pinned port to another exit IP
  port export      Export proxy connection details
  config get       Read extension configuration
  config set       Update extension configuration

Run resin ctl <group> --help for arguments and flags.`

func portGroupUsage() string {
	const indent = "       "
	return strings.NewReplacer(
		"resin ctl port <show|enable|disable> <id|port> [--json]",
		"resin ctl port show <id|port> [--json]\n"+
			indent+"resin ctl port enable <id|port> [--json]\n"+
			indent+"resin ctl port disable <id|port> [--json]",
		"resin ctl port <recommend|switch|export>",
		strings.TrimPrefix(portRecommendUsage, "Usage: ")+"\n"+
			indent+strings.TrimPrefix(portSwitchUsage, "Usage: ")+"\n"+
			indent+strings.TrimPrefix(portExportUsage, "Usage: "),
	).Replace(portUsage)
}
