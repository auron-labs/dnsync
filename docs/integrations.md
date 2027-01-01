# DNS servers

dnsync writes records to one or more DNS servers, called outputs. This page
covers what each one needs and how dnsync behaves with it. For the exact
settings, see [Outputs](configuration.md#outputs).

## Comparison

| DNS server | What dnsync manages | How dnsync recognises its records | Removes records for removed containers |
| --- | --- | --- | --- |
| [AdGuard Home](#adguard-home) | DNS rewrites | State file only | After an hour |
| [Pi-hole](#pi-hole) | Local DNS records and CNAMEs | State file only | After an hour |
| [Technitium DNS Server](#technitium-dns-server) | A, AAAA, and CNAME records in one zone | State file and a record comment | After the grace period |
| [TelltaleDNS](#telltaledns) | Local names | State file only | After an hour |
| [Cloudflare](#cloudflare) | A, AAAA, and CNAME records in one zone | State file and a record comment | After the grace period |

Where dnsync can only use its state file, it recognises a record by its name
and address. It waits until the container has been gone for an hour, or for the
[removal grace period](configuration.md#runtime) if that's longer, then deletes
the record if both still match. If you replaced one of dnsync's records with an
identical one of your own, dnsync deletes that too.

Where dnsync can tag records with a comment, it deletes them after the removal
grace period. The comment is
`dnsync:managed-by=` followed by the installation ID from your
[state file](data-model.md).

## Using several DNS servers

Every container's records go to every enabled output. To send a container's
records to only some kinds of server, label it with `dnsync.only` or
`dnsync.except` and the output types, such as `dnsync.only=cloudflare`. See [Container labels](configuration.md#container-labels).

## Using several Docker hosts

Run one dnsync on each host, each with its own state file, pointing at the same
DNS server. Use each name on only one host at a time.

When you move a container to another host, the old host's dnsync deletes its
record once the wait above is over. The new host's dnsync checks every 5
minutes, and creates its own record when the name is free.

To move the name sooner, delete the old record on the DNS server, then restart
dnsync on the new host. Delete it yourself, too, if dnsync no longer runs on the
old host.

## AdGuard Home

dnsync manages AdGuard Home's DNS rewrites, listed under
**Filters → DNS rewrites**.

**What you need:** an AdGuard Home admin username and password.

```toml
[[outputs]]
type = "adguard"
name = "adguard"
url = "http://192.168.1.2:3000"
username = "admin"
password_ref = "ENV:ADGUARD_PASSWORD"
```

**Good to know:**

- Rewrites for removed containers are deleted after an hour.
- If you switch off a rewrite that dnsync manages, dnsync leaves it switched
  off.
- If two identical rewrites exist, dnsync won't change either. Delete one to
  let dnsync manage the other.

## Pi-hole

dnsync manages Pi-hole's local DNS records and local CNAME records. It needs
Pi-hole 6 or later.

**What you need:** the password you use for Pi-hole's web interface. If you
use two-factor authentication, create an app password instead, and set
Pi-hole's `webserver.api.app_sudo` setting to `true` so the app password can
change DNS records.

```toml
[[outputs]]
type = "pihole"
name = "pihole"
url = "http://pihole"
password_ref = "ENV:PIHOLE_PASSWORD"
```

**Good to know:**

- Records for removed containers are deleted after an hour.
- Pi-hole restarts its DNS service whenever a CNAME changes, so DNS is briefly
  unavailable. Address records change without a restart.
- Pi-hole won't accept changes to local DNS records while they're set through
  `FTLCONF_` environment variables, such as `FTLCONF_dns_hosts` in a Docker
  setup, or while Pi-hole is in read-only mode. Remove those variables to let
  dnsync manage the records.
- A Pi-hole entry can list several names, such as `192.168.1.50 app admin`.
  dnsync never rewrites those entries. If dnsync needs to change one, it
  reports an error, and you'll need to split the entry in Pi-hole.
- dnsync keeps one login session open while it runs and signs out when it
  stops. Pi-hole allows 16 sessions by default.

## Technitium DNS Server

dnsync manages A, AAAA, and CNAME records in one zone. It needs Technitium DNS
Server 15.0 or later.

**What you need:**

- A zone for your container names, such as `home.arpa`. dnsync doesn't create
  zones. Set your source's `base_domain` to this zone or a name under it.
- An API token whose user can view, modify, and delete records in that zone.
  You can create tokens in Technitium's administration settings.

```toml
[[outputs]]
type = "technitium"
name = "technitium"
url = "http://technitium:5380"
zone = "home.arpa"
api_token_ref = "ENV:TECHNITIUM_API_TOKEN"
```

To manage more than one zone, add an output for each zone and route containers
with `dnsync.only` and `dnsync.except`.

**Good to know:**

- dnsync adds the comment `dnsync:managed-by=<installation ID>` to every
  record it creates. It never changes or deletes a record without that
  comment. Keep the comment if you edit one of these records; you can add your
  own notes around it.
- Records for removed containers are deleted after the removal grace period.
- When dnsync updates a record, it keeps the record's TTL, disabled state, and
  comments.
- Deleting an A or AAAA record also deletes the matching PTR record in a
  reverse zone on the same server. Technitium does this itself.
- If the zone doesn't exist, dnsync logs an error rather than writing to a
  parent zone. It starts using the zone once you create it.

## TelltaleDNS

dnsync manages TelltaleDNS local names.

**What you need:** a TelltaleDNS API token with the `write` scope.

```toml
[[outputs]]
type = "telltaledns"
name = "telltaledns"
url = "http://telltale:8053"
api_key_ref = "ENV:TELLTALEDNS_API_KEY"
```

**Good to know:**

- Names for removed containers are deleted after an hour.
- Other record types on the same name, such as TXT or MX, are kept when dnsync
  changes the name's address.
- Names defined in TelltaleDNS's config files are read-only. dnsync can see
  them but can't change them.

## Cloudflare

dnsync manages DNS records in one Cloudflare zone and can also publish
containers through a [Cloudflare Tunnel](configuration.md#cloudflare-tunnel).

**What you need:**

- The zone ID, shown on the zone's overview page in the Cloudflare dashboard.
- An API token with **Zone → DNS → Edit** permission for that zone. For a
  tunnel, the token also needs **Account → Cloudflare Tunnel → Edit**.
  [This link](https://dash.cloudflare.com/profile/api-tokens?permissionGroupKeys=%5B%7B%22key%22%3A%22dns%22%2C%22type%22%3A%22edit%22%7D%5D&accountId=*&zoneId=all&name=dnsync)
  opens the token form with the DNS permission filled in. Change **Zone
  Resources** from all zones to your zone, and add the tunnel permission if
  you need it.

```toml
[[outputs]]
type = "cloudflare"
name = "cloudflare"
zone_id = "your-zone-id"
api_key_ref = "ENV:CLOUDFLARE_API_KEY"
```

**Good to know:**

- dnsync adds the comment `dnsync:managed-by=<installation ID>` to every
  record it creates or updates. Records you created yourself are never
  changed.
- Records for removed containers are deleted after the removal grace period.
- dnsync's ordinary records are DNS only. If you switch on proxying for one,
  dnsync switches it back off. Tunnel records are always proxied.

## If you lose the state file

The state file is how dnsync knows which records it created. If you lose it,
dnsync treats all of its old records as ones you made. It won't change or
delete them, and it won't create records on names they occupy. This applies to
Technitium and Cloudflare too: the file holds the installation ID in their
record comments, and a new file gets a new ID.

To recover, restore the state file from a backup. If you have no backup,
delete dnsync's old records on each DNS server, then restart dnsync to
recreate them.
