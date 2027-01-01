# How dnsync works

This page explains how dnsync decides which records to create, change, and
remove. It's useful when dnsync does something you didn't expect.

## Three sources of truth

Each time dnsync syncs, it compares three things:

- **Your containers.** The names and addresses your container labels ask for.
- **The DNS server.** The records that exist there right now.
- **The state file.** The records dnsync created earlier.

From these, it works out the changes needed. This pass is called a reconcile.

## When dnsync syncs

- At startup, in full.
- When Docker reports a container or network change. Changes that arrive
  together are handled in one pass.
- When a record's removal grace period ends.
- After reconnecting to Docker, if the connection dropped.
- Every 5 minutes, while a container wants a name that another record holds.
- After a failed pass, on the retry schedule described in
  [When something fails](#when-something-fails).

## Creating and updating records

dnsync creates a record when a container asks for a name that has no record
on the DNS server.

If the name already has an address or CNAME record that dnsync didn't create,
dnsync leaves the name alone. Your own records always win. dnsync logs
`skipping name held by a record dnsync cannot prove it owns`, then checks every
5 minutes and takes the name if it becomes free.

When a container's address changes, dnsync updates its record straight away.

## Removing records

When a container stops asking for a name, because it was removed, stopped, or
relabelled, dnsync waits for the removal grace period. The default is 10
minutes. If the container comes back in that time, nothing changes.

What happens next depends on how dnsync recognises its own records:

- On **Technitium DNS Server** and **Cloudflare**, dnsync tags each record with
  a comment. After the grace period, a record that still carries its comment,
  and matches the state file, is deleted.
- On **AdGuard Home**, **Pi-hole**, and **TelltaleDNS**, records have no IDs or
  comments, so dnsync waits longer: at least an hour, or the grace period if
  that's longer. Then it deletes the record if the name and address still match
  the state file. If the name has a different address by then, dnsync leaves the
  record and stops tracking it.

If other containers still use the same name and address, the record stays.

When dnsync can't tell which record is its own, it keeps it and logs
`blocked managed record cleanup without provenance`. Delete the record
yourself, and dnsync notices it's gone and stops tracking it.

## Records dnsync won't touch

- Records you created. dnsync never changes them, even if a container asks
  for the same name.
- Records with another dnsync installation's comment, on Technitium and
  Cloudflare.
- Duplicates. If the DNS server has two identical records, dnsync can't tell
  which one is its own, so it changes neither.

## When something fails

A problem with one record or one DNS server doesn't hold up the rest. dnsync
makes every change it can, logs the ones that failed, and tries again later.
It keeps retrying until the change succeeds, waiting up to
[`retry.max_interval`](configuration.md#retry) between attempts. When you fix
the problem on the DNS server, such as creating a missing zone, dnsync picks it
up on its next attempt.

The first failure is logged as an error. While the problem lasts, repeats are
logged as warnings.

Two cases are different:

- **dnsync can't read Docker.** It makes no changes at all, because it can't
  tell which containers still exist. It retries the same way.
- **dnsync can't read or write its state file.** It stops, because changing
  records it can't record would lose track of what it owns.

dnsync reads passwords and tokens once, at startup. After changing one, restart
dnsync.

dnsync saves the state file after every change it makes. If it stops partway
through, it still knows which records it created.

## Related

- [DNS servers](integrations.md): how each server behaves.
- [State file](data-model.md): what dnsync stores.
- [Configuration](configuration.md#runtime): the grace period and timeouts.
