# Configuration

dnsync reads one TOML file. This page lists every setting, the environment
variables dnsync uses, and the container labels it understands.

## Command line

```bash
dnsync -config /etc/dnsync/config.toml
```

`-config` is the only flag, and it's required. dnsync has no built-in
defaults.

- Without `-config`, dnsync prints `error: -config is required` and exits
  with status 1.
- If the file can't be read or contains a mistake, dnsync prints the cause
  and exits with status 1. See [Troubleshooting](troubleshooting.md).
- Otherwise dnsync runs until it receives `SIGINT` or `SIGTERM`, then stops
  cleanly.

## File layout

A config file has these sections:

| Section | Required | Purpose |
| --- | --- | --- |
| `[[sources]]` | yes, at least one | Where to find containers. |
| `[[outputs]]` | yes, at least one | DNS servers to write records to. |
| `[state]` | yes | Where dnsync records which DNS records it owns. |
| `[logging]` | yes | Log level and format. |
| `[retry]` | yes | How long to keep retrying a failing DNS server. |
| `[runtime]` | no | Timeouts and the removal grace period. |

dnsync rejects keys it doesn't recognise. A misspelled setting stops startup
instead of being silently ignored.

For completion and checks in your editor, use
[`config.schema.json`](../config.schema.json). Editors with TOML schema
support, such as Tombi or Even Better TOML, read it from a first line like the
one in [`config.example.toml`](../config.example.toml).

### Secrets

Keep passwords and tokens out of the file with a reference to an environment
variable:

```toml
password_ref = "ENV:ADGUARD_PASSWORD"
```

dnsync reads the variable once at startup. If it's unset or empty, dnsync
won't start. Each `*_ref` setting below has a plain counterpart, such as
`password`, for testing. Set only one of the two. Pi-hole accepts only
`password_ref`.

## Sources

Each `[[sources]]` block is a Docker host to watch.

| Key | Required | Description |
| --- | --- | --- |
| `type` | yes | Always `docker`. |
| `name` | yes | A name for this source, used in logs and the state file. |
| `endpoint` | yes | How to reach Docker: `unix:///var/run/docker.sock` for the local socket, or `tcp://host:port` for a socket proxy or remote daemon. |
| `host_ip` | no | The IP address records point to, unless a container label overrides it. |
| `base_domain` | no | Domain added to container names. With `home.arpa`, the name `whoami` becomes `whoami.home.arpa`. Names that already contain a dot are used as they are. |
| `exclude_compose_projects` | no | Compose project names to ignore, such as `["test-stack"]`. Matching ignores case. |
| `include_compose_files` | no | Absolute paths. Only containers started from a Compose file under one of these paths are used, at any depth. Containers that don't come from Compose are ignored once this is set. |
| `exclude_compose_files` | no | Absolute paths. Containers started from a Compose file under one of these paths are ignored. This wins over `include_compose_files`. |

Paths match whole directory names: `/opt/git` covers `/opt/git/app/compose.yaml`
but not `/opt/github/compose.yaml`. A project built from several Compose files
matches if any of them does.

### Which address records point to

dnsync picks the answer for each record in this order:

1. A `proxy.<name>.host`, `proxy.#<n>.host`, or `proxy.*.host` label on the
   container. See [Container labels](#container-labels).
2. The source's `host_ip`.
3. For a `tcp://` endpoint, the endpoint's host.

With the local socket and no `host_ip`, there's no address to use. dnsync
skips those records and logs why.

An answer that's an IP address becomes an A or AAAA record. Anything else,
such as another hostname, becomes a CNAME.

## Outputs

Each `[[outputs]]` block is a DNS server to write to. These keys apply to all
of them:

| Key | Required | Description |
| --- | --- | --- |
| `type` | yes | `adguard`, `pihole`, `technitium`, `telltaledns`, or `cloudflare`. |
| `name` | yes | A name for this output, used in logs and the state file. Don't rename an output after it has created records; dnsync tracks ownership by name. |
| `enabled` | no | Set to `false` to stop writing to this output. Defaults to `true`. |

The remaining keys depend on the type. [DNS servers](integrations.md) explains
how to create the credentials each one needs.

### AdGuard Home

| Key | Required | Description |
| --- | --- | --- |
| `url` | yes | AdGuard Home's web address, such as `http://192.168.1.2:3000`. |
| `username` | yes | An AdGuard Home admin user. |
| `password_ref` or `password` | one of them | That user's password. |

### Pi-hole

| Key | Required | Description |
| --- | --- | --- |
| `url` | yes | Pi-hole's web address, such as `http://pihole`. |
| `password_ref` | yes | The web interface password, or an app password. Inline `password` isn't accepted. |

Requires Pi-hole 6 or later.

### Technitium DNS Server

| Key | Required | Description |
| --- | --- | --- |
| `url` | yes | Technitium's web address, such as `http://technitium:5380`. |
| `zone` | yes | An existing zone to manage, such as `home.arpa`. |
| `api_token_ref` or `api_token` | one of them | An API token that can view, modify, and delete records in the zone. |

Requires Technitium DNS Server 15.0 or later. dnsync doesn't create the zone.
Every record must fall inside it, so set the source's `base_domain` to the zone
or a name under it. To manage several zones, add one output per zone and use
the `dnsync.only` and `dnsync.except` labels to choose between them.

### TelltaleDNS

| Key | Required | Description |
| --- | --- | --- |
| `url` | yes | The TelltaleDNS API address, such as `http://telltale:8053`. |
| `api_key_ref` or `api_key` | one of them | An API token with the `write` scope. |

### Cloudflare

| Key | Required | Description |
| --- | --- | --- |
| `zone_id` | yes | The ID of the Cloudflare zone to manage. |
| `api_key_ref` or `api_key` | one of them | An API token with Zone DNS edit permission. |

#### Cloudflare Tunnel

Add an `[outputs.tunnel]` block to one Cloudflare output to publish containers
through a Cloudflare Tunnel. dnsync creates the tunnel, runs the `cloudflared`
connector itself, and routes each opted-in container through it.

```toml
[[outputs]]
type = "cloudflare"
name = "cloudflare"
zone_id = "your-zone-id"
api_key_ref = "ENV:CLOUDFLARE_API_KEY"

[outputs.tunnel]
account_id = "your-account-id"
name = "dnsync"
source = "local-docker"
```

| Key | Required | Description |
| --- | --- | --- |
| `account_id` | yes | The Cloudflare account that owns the tunnel. |
| `name` | yes | The tunnel's name in Cloudflare. |
| `source` | yes | The `name` of the Docker source whose containers use the tunnel. |

Only one enabled output can have a tunnel. The API token also needs Account
Cloudflare Tunnel edit permission.

The connector sends tunnel traffic straight to each container's address on its
Docker network, so dnsync must be able to reach that network:

- **dnsync installed on a Linux Docker host:** it reaches every Docker
  network.
- **dnsync in a container:** attach dnsync to at least one network of each
  tunnelled container. If a container is on several networks, dnsync uses one
  it's also on.
- **Docker on another machine, or Docker Desktop on macOS:** container
  addresses aren't reachable from dnsync, so the tunnel can't reach them.

For example, if your tunnelled containers share an external network called
`proxy`, add this to dnsync's Compose service:

```yaml
services:
  dnsync:
    networks:
      - proxy

networks:
  proxy:
    external: true
```

dnsync only manages a tunnel it created. If a tunnel with the same name
already exists, dnsync reports a conflict instead of taking it over.

Earlier versions ran the connector as a separate `cloudflared` container. After
upgrading, dnsync logs that container's ID once. Remove it with
`docker rm -f <id>`; until then it keeps serving the tunnel alongside dnsync.

To route a container through the tunnel, add `dnsync.cloudflare.tunnel=true`
to it. See [Container labels](#container-labels).

## State

| Key | Required | Description |
| --- | --- | --- |
| `path` | yes | A writable file path, such as `/var/lib/dnsync/state.json`. dnsync creates the file if it's missing. |

The state file is how dnsync knows which records are its own. Keep it on
persistent storage and include it in backups. See [State file](data-model.md).

## Logging

| Key | Required | Description |
| --- | --- | --- |
| `level` | yes | `trace`, `debug`, `info`, `warn`, or `error`. |
| `format` | yes | `json` or `text`. |
| `max_size_mb` | no | Size at which the log file set by `LOG_FILE` rotates. Defaults to 10. |
| `max_backups` | no | Rotated log files to keep. Defaults to 5. |

Logs always go to standard output. Startup errors go to standard error.

## Runtime

| Key | Default | Description |
| --- | --- | --- |
| `removal_grace_period` | `10m` | How long dnsync waits after a container disappears before removing its records. A container that comes back in time keeps its records. `0s` removes them immediately. On AdGuard Home, Pi-hole, and TelltaleDNS, dnsync always waits at least an hour. Changes to existing records aren't delayed. |
| `operation_timeout` | `10s` | Time limit for each individual request to Docker or a DNS server. |

Durations use Go syntax, such as `30s`, `10m`, or `1h30m`.

## Retry

When Docker or a DNS server fails, dnsync retries with increasing delays until
the change succeeds. See [When something fails](architecture.md#when-something-fails).

| Key | Required | Description |
| --- | --- | --- |
| `initial_interval` | yes | The first delay, such as `1s`. |
| `max_interval` | yes | The longest delay between attempts, such as `30s`. |
| `max_elapsed_time` | yes | How long dnsync retries a temporary problem, such as a timeout, before it logs an error, such as `5m`. It keeps trying after that, `max_interval` apart. |

## Environment variables

| Variable | Description |
| --- | --- |
| Any `ENV:` reference | Supplies a secret, as described in [Secrets](#secrets). |
| `LOG_LEVEL` | Overrides `logging.level`. |
| `LOG_FILE` | Also writes logs to this file, with `0600` permissions. dnsync creates missing directories and rotates the file using `max_size_mb` and `max_backups`. If the file can't be opened, dnsync doesn't start. |
| `SENTRY_DSN` | Sends errors to Sentry. Secrets are removed first. Leave unset to disable. |
| `SENTRY_ENVIRONMENT` | The environment name shown in Sentry. |

## Container labels

dnsync reads GoDoxy's `proxy.*` labels on your containers, plus a few
`dnsync.*` labels of its own. A container needs at least one name:

```yaml
labels:
  proxy.aliases: whoami
```

| Label | Description |
| --- | --- |
| `proxy.aliases` | Comma-separated names for the container, such as `app,app-admin`. |
| `proxy.<name>.<field>` | Any GoDoxy setting for a name, such as `proxy.app.port`. A name with only these labels, and no `proxy.aliases` entry, still counts. |
| `proxy.*.<field>`, `proxy.#<n>.<field>` | With no other names, the container's name becomes its only name. `#<n>` is the nth name in `proxy.aliases`, counting from 1. |
| `proxy.<name>.port`, `proxy.#<n>.port`, `proxy.*.port` | The port for a name. Only tunnel routes need one. Checked in this order. |
| `proxy.<name>.host`, `proxy.#<n>.host`, `proxy.hosts`, `proxy.*.host` | The address a record points to instead of `host_ip`. `proxy.hosts` is a comma-separated list matched to `proxy.aliases` by position. Checked in this order. |
| `dnsync.only` | Comma-separated output types, such as `adguard,cloudflare`. The container's records go only to outputs of those types. |
| `dnsync.except` | Comma-separated output types that don't receive the container's records. |
| `proxy.exclude` | `true`, `proxy`, or `all` makes dnsync ignore the container completely, including for the tunnel. `healthcheck` and `false` don't. |
| `dnsync.cloudflare.tunnel` | `true` routes each of the container's names through the Cloudflare Tunnel. |

Names are lowercased. A name without a dot gets the source's `base_domain`.

For tunnel routes, ports must be numbers from 1 to 65535. dnsync connects to
the container over HTTP on its first network address, preferring IPv4. A
tunnelled name gets a proxied CNAME to the tunnel on the tunnel's Cloudflare
output, instead of an ordinary record there. Other outputs still get their
usual records unless `dnsync.only` or `dnsync.except` say otherwise.

## Example files

The repository includes complete examples:

- [`config.example.toml`](../config.example.toml): runs in a container next
  to AdGuard Home, with every other DNS server shown commented out. The
  repository's [`docker-compose.yaml`](../docker-compose.yaml) uses it.
- [`testdata/config/example.toml`](../testdata/config/example.toml): dnsync
  installed directly on the Docker host.
- [`testdata/config/docker-container.toml`](../testdata/config/docker-container.toml):
  dnsync in a container.
- [`testdata/config/socket-proxy.toml`](../testdata/config/socket-proxy.toml):
  Docker reached through a socket proxy or another host.
