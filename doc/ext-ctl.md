# `resin ctl` usage

`resin ctl` uses the Resin admin API to manage IP quality, pinned SOCKS5 ports,
and extension settings. Run `resin ctl help` or `resin ctl -h` for the command
list. Run `resin ctl <group> --help` for that group's arguments and flags.

Put connection flags before the group. `--server` defaults to
`http://127.0.0.1:2260`, and `--timeout` defaults to `30s`. Set
`RESIN_ADMIN_TOKEN` in your shell to authenticate. An explicit `--token` takes
precedence over the environment variable.

```sh
export RESIN_ADMIN_TOKEN='<your Resin admin token>'
resin ctl --server https://resin.example.com ip stats
```

Commands with `--json` print JSON in place of the usual human-readable output.
`port export` selects its output with `--format`.

## `ip`

| Subcommand | What it does |
| --- | --- |
| `list` | Lists IP quality records. Filter by score (`--min-score`, `--max-score`), `--usage` (comma-separated), `--native` or `--non-native`, `--country`, `--asn`, or `--status`. Use `--sort`, `--order`, `--limit`, and `--offset` to order and page results. |
| `show <ip>` | Shows the quality record and source details for an IP. |
| `recheck <ip>` | Queues an asynchronous quality recheck for an IP. |
| `stats` | Shows queue activity, record counts, and source status. |

```sh
resin ctl ip list --min-score 80 --usage residential,mobile --native \
  --country us --sort score --order desc --limit 20
resin ctl ip show 192.0.2.12 --json
resin ctl ip recheck 192.0.2.12
resin ctl ip stats
```

## `port`

Commands with `<id|port>` accept a binding ID or the numeric listening port.

| Subcommand | What it does |
| --- | --- |
| `list` | Lists pinned ports. Use `--status`, `--country`, or `--label` to filter and `--limit` or `--offset` to page results. |
| `create --ip IP` | Pins an exit IP. Add `--port` to request a particular port number, `--label` to name the binding, or `--force-shared` to allow an IP already pinned elsewhere. |
| `batch --count N` | Creates multiple bindings. Select candidates with `--country`, `--usage`, `--min-score`, or `--native`, and name bindings with `--label-prefix`. |
| `show <id\|port>` | Shows a binding and its switch history. |
| `delete <id\|port>` | Deletes a binding after confirmation. Pass `--yes` to skip the prompt. |
| `enable <id\|port>` | Enables a binding. |
| `disable <id\|port>` | Disables a binding. |
| `label <id\|port> <text>` | Changes a binding's label. |
| `recommend <id\|port>` | Lists replacement IPs. Use `--limit` to cap results and `--force-shared` to include IPs already pinned elsewhere. |
| `switch <id\|port> --to IP` | Changes the binding's exit IP while keeping its port number. |
| `export` | Exports connection details. Use `--ids` to select a comma-separated list of binding IDs, `--output` to write a file, and `--show-countries` to print export countries on stderr. |

Create a binding by exit IP, then use its port number to find and select a
replacement. Use a free port in your server's configured range.

```sh
resin ctl port create --ip 192.0.2.12 --port 20012 --label Work
resin ctl port recommend 20012 --limit 5
resin ctl port switch 20012 --to 192.0.2.13
```

Set `public_host` to the hostname or IP that proxy clients use before exporting.
The default format is `bitbrowser`. To choose another format, use `--format`
with `uri`, `hpup`, `upahp`, `csv`, or `json`. Without `--output`, the export
goes to stdout.

```sh
resin ctl config set public_host=proxy.example.com
resin ctl port export --output pinned-ports.txt
```

Pinned SOCKS5 ports support TCP. In BitBrowser, set WebRTC to **Replace** or
**Disable**.

## `config`

| Subcommand | What it does |
| --- | --- |
| `get [key]` | Reads all extension settings or the value of one key. |
| `set key=value [key=value ...]` | Updates one or more settings. Use dots to address nested keys. Values that parse as JSON keep their JSON types. Other values are sent as strings. |

```sh
resin ctl config get --json
resin ctl config get ipquality_sources.scamalytics.enabled
resin ctl config set ipquality_sources.scamalytics.enabled=false
```
