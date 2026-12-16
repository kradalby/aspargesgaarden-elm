# Deploying asparges

How `asparges` runs in production, and the runbook for its first home: a
beta on `core.oracldn` at `https://beta.aspargesgaarden.no`, laid out exactly
as production will be, so going live later is renaming, not moving.

Each step is marked:

- **[you]**: needs the owner's credentials (tofu apply, secrets, colmena).
- **[PR]**: a change prepared for review in `infrastructure` or `dotfiles`.

The other repositories change; refer to files and patterns there, not to line
numbers.

## Shape

```
visitor ──▶ nginx vhost (TLS, ACME) ──▶ 127.0.0.1:<listenAddr>   public site
admin   ──▶ tailnet ──▶ tsnet node <hostname>:80/443            /admin/, /static/, /img/, kra's /metrics, /debug, …
state: /var/lib/asparges/{asparges.db, originals/, variants/, image.key, tmp/, tsnet/, calendar.json}
```

- One systemd unit, `asparges.service`, from `services.asparges`
  (`nixosModules.default` of this flake). Static user and group `asparges`,
  `StateDirectory` with mode `2770`. The service makes `asparges.db` `0660`
  at every start and SQLite gives `-wal` and `-shm` its mode (`UMask=0007` keeps
  it), so litestream (in the group) can replicate the database; the
  module's `z` tmpfiles rules put `0660 asparges:asparges` back on all
  three at boot and on every deploy. `MemoryMax=2G` covers the server and two
  vips children; a child the kernel kills at the cap fails its photo
  (`OOMPolicy=continue`), not the site.
- The public listener is plain HTTP on loopback; nginx terminates TLS.
  Uploads go over the tailnet, never through nginx, so the vhost needs no
  body-size setting.
- The admin answers only on the tsnet node, and only to callers with the app
  capability `kradalby.no/cap/asparges` = `{"admin": true}`. Reaching the
  node is not enough. Beside the admin, the node serves only `/static/` and
  `/img/` (what the app loads) and kra's own routes (`/metrics`, `/debug`,
  `/who`, `/quitquitquit`); every other path is `404` there. kra's routes
  need the capability `kradalby.no/cap/ops`: `{"metrics": true}` opens
  `/metrics`, `{"admin": true}` all of them.
- The service makes no backups and schedules no snapshots. litestream and
  restic, configured on the host, do.

|                      | Beta                              | Production (cutover)         |
| -------------------- | --------------------------------- | ---------------------------- |
| Host                 | `core.oracldn` (aarch64-linux)    | same, unless moved           |
| `baseURL`            | `https://beta.aspargesgaarden.no` | `https://aspargesgaarden.no` |
| `hostname` (tailnet) | `asparges-beta`                   | `asparges`                   |
| `noindex`            | `true`                            | `false`                      |
| `umamiSiteId`        | the beta's own site's id          | the main domain's site's id  |
| `calendarURL`        | the farm's Google feed            | same                         |
| `dataDir`            | `/var/lib/asparges`               | `/var/lib/asparges`          |

## Module options

Every `asparges serve` flag is an option (a test fails otherwise):

| Option             | Default                      |                                                                                                                        |
| ------------------ | ---------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| `enable`           | `false`                      |                                                                                                                        |
| `package`          | built on the host's nixpkgs  | Must find `vips`; the flake's binary carries it. Needs Elm 0.19.2 in that nixpkgs, else the flake's `packages`.        |
| `user`, `group`    | `asparges`                   | Created by the module. Do not define them again.                                                                       |
| `dataDir`          | `/var/lib/asparges`          | Must be under `/var/lib`.                                                                                              |
| `listenAddr`       | `127.0.0.1:8090`             | Public site; the vhost proxies here.                                                                                   |
| `baseURL`          | `https://aspargesgaarden.no` | Canonical links, sitemap, share images. No trailing slash.                                                             |
| `hostname`         | `asparges`                   | tsnet node name.                                                                                                       |
| `tailscaleKeyPath` | `null`                       | Auth key file, read through `LoadCredential` (no owner needed). Joins while `tsnet/` is empty; must exist while set.   |
| `environmentFile`  | `null`                       | Alternative: `TS_AUTHKEY=…` in an env file.                                                                            |
| `noindex`          | `false`                      | `X-Robots-Tag: noindex`, `robots.txt` disallows all, IndexNow off.                                                     |
| `umamiSiteId`      | `null`                       | Unset: no tracker and no Umami origin in the CSP.                                                                      |
| `calendarURL`      | `null`                       | Public iCal feed of the booking calendar (Google's "public address in iCal format"). Unset: no calendar on `/kontakt`. |
| `logLevel`         | `info`                       |                                                                                                                        |

### The booking calendar

No calendar, and an alert, is better than a wrong one. The service reads
the feed every 5 minutes and keeps the last whole read, with its time, in
`calendar.json`. While that read is under 30 minutes old (six failed reads
in a row), `/kontakt` shows the calendar and `/llms.txt` the free weekends;
older, or never read, `/kontakt` says "Kalenderen er ikke tilgjengelig
akkurat nå. Ring … for å spørre om en dato." and `/llms.txt` leaves them
out. Both change the moment the limit is crossed, either way, even while
a read hangs; a restart judges the copy by the read time inside it, and
takes it only if it is of the configured feed, not read in the future and
under 30 minutes old.

`/kontakt` and `/llms.txt` are made again after every read while the
calendar is shown, failed reads too, and the page tells the calendar app
the read's deadline and the time left to it. A tab, open or restored,
shows the same sentence once the deadline passes by the browser's clock,
or once the time left has run out since loading (on its steady clock,
which setting the clock back does not change), whichever comes first:
with a browser clock behind the server's, that is at most one read
interval (5 minutes, plus a hanging read's 30 seconds) late. A browser
clock ahead of the server's by more than the time left hides the
calendar at load. On a later day than the page's, the tab moves today on
in the months and drops the weekend list, which is of the page's day.
Other pages are not made again by the calendar.

A read either takes the whole feed or fails. What is uncertain fails it;
what has one reading that can only add taken days is read that way:

- Refused (`result="refused"`), with the event named in the journal: no
  `END:VCALENDAR` or a cut-off body; anything before `BEGIN:VCALENDAR`
  or after its end, or a calendar or event inside another; anything in
  the calendar but events and time zones (a `VFREEBUSY` would hold busy
  time unread; Google writes even a busy-only calendar as events); a
  line that is not `NAME;PARAM=…:VALUE`; a parameter without `=`, or
  twice, on a property the reader uses; an event with two of `UID`,
  `DTSTART`, `DTEND`, `DURATION`, `RECURRENCE-ID` or `STATUS`, both
  `DTEND` and `DURATION`, or a `RECURRENCE-ID` that is not one time; an
  event whose start or end cannot be read, ends before it starts, or mixes
  a day with a time; a `TZID` the binary does not know, `Local` or empty, or one
  on a UTC time; a time without a zone in a calendar without
  `X-WR-TIMEZONE`; two repeating events of one `UID`; a repeat it does not
  expand; a calendar with no bookings at all.
- Read the safe way, as other clients write them: a whole-day event that
  ends the day it starts, or lasts `PT0S` or hours, takes every day it
  reaches into, at least one; a `RECURRENCE-ID` with no repeating event in
  the feed (Google writes every time of a busy-only calendar so) is a
  booking of its own, repeated by its `RRULE` if it has one; a
  `RECURRENCE-ID` or `EXDATE` of the other kind (a day for a time,
  Outlook) takes nothing away, nor does an `EXDATE` on an event that does
  not repeat or on a moved time; an `RRULE` on a moved time whose series is
  in the feed (iCloud) is ignored; two `RRULE`s are both expanded; a broken
  parameter on a line of the calendar the reader does not use is ignored.
- Counted as bookings: every event not `STATUS:CANCELLED`, also one marked
  "free" (`TRANSP:TRANSPARENT`): wrongly taken is the safe side.
- Repeats, expanded exactly by the service's own code: every day, week,
  month or year, every n-th, on weekdays (the second Saturday, the last
  Friday), on days of the month or in given months, a number of times or
  until a day; deleted times (`EXDATE`), extra dates (`RDATE`), and single
  times moved or cancelled (`RECURRENCE-ID`). `DTSTART` is always the
  first time, also when it is not one of its rule's days (it then does not
  count toward `COUNT`) or `UNTIL` is before it, and an `EXDATE` can take
  it away. `UNTIL` includes its
  time; a day for a timed repeat (Google writes it) is to that day's end,
  a time for a whole-day repeat is to its day in Oslo. A time repeats on
  its own zone's clock (`TZID`, or UTC for a UTC start). At DST changes:
  a time the clock skips is on the offset before the change (RFC 5545
  3.3.5); a repeat's time the clock skips, which RFC 5545 drops and
  Google moves, is taken, moved so, and does not count toward `COUNT`; a
  time the clock shows twice is the first; a day of a `DURATION` is a
  calendar day (23 or 25 hours), and every time of a repeat with a
  `DTEND` lasts exactly as long as the first.
- Repeats that fail the read: `BYSETPOS`, `BYWEEKNO`, `BYYEARDAY`, hourly
  or finer, weekdays of a whole year without `BYMONTH`, `EXRULE`, `RDATE`
  periods, "this and following" changes (`RANGE`), both `COUNT` and
  `UNTIL`, and a feed whose repeats would take more than 500 000 steps to
  walk. Google's calendar writes none of these.
  The journal names it (`calendar: read failed … event UID …: RRULE:…:
part BYSETPOS=-1`); changing that event in the calendar fixes it at the
  next read.

A feed with far fewer bookings than before is accepted: cancellations are
real, and a rule that waited for a person would itself fall out of step.
The counts are exported so an alert can ask.

Worked example, the beta (a new file `machines/core.oracldn/asparges.nix` in
`dotfiles`):

```nix
{ config, inputs, pkgs, ... }:
let
  cfg = config.services.asparges;
in
{
  age.secrets.asparges-tskey.file = ../../secrets/asparges-tskey.age;

  services.asparges = {
    enable = true;
    # The host's nixpkgs has Elm 0.19.1; the apps need 0.19.2.
    package = inputs.asparges.packages.${pkgs.stdenv.hostPlatform.system}.default;
    hostname = "asparges-beta";
    baseURL = "https://beta.aspargesgaarden.no";
    listenAddr = "127.0.0.1:63464";
    noindex = true;
    umamiSiteId = (import ../../metadata/umami.nix).asparges-beta.id;
    tailscaleKeyPath = config.age.secrets.asparges-tskey.path;
    calendarURL = "https://calendar.google.com/calendar/ical/klatrerosen.no_hgf7kiksq8hrmilogq5nd6f4rs%40group.calendar.google.com/public/basic.ics";
  };

  services.vhost."beta.aspargesgaarden.no".proxyPass = "http://${cfg.listenAddr}";

  # The hourly snapshot opens the database as root. Run before the service,
  # it leaves root-owned -wal/-shm files the service and litestream cannot
  # write.
  systemd.services."sqlite-backup-asparges.db".after = [ "asparges.service" ];
}
```

## Runbook: the beta

Steps 1 to 5 set up a host once; the beta on `core.oracldn` has been
through them. Every later release is [Releases](#releases), then step 7.

The order:

1. `infrastructure`: merge, apply the Tailscale policy and auth key, then
   DNS.
2. `dotfiles`: merge, add the encrypted auth key, push once. The
   configuration of `core.oracldn` does not evaluate without
   `secrets/asparges-tskey.age`, so CI for that host is red on any push
   that lacks it.
3. The seed data goes to the host while CI builds, before the first start.
4. Deploy, verify.

### 1. Tailscale — [PR] in `infrastructure`, [you] apply

In `tailscale/policy.hujson`, beside the `ghdl` and `garnixlogs` entries:

- `tagOwners`: `"tag:asparges": ["kradalby@kradalby.no"]`.
- `groups`: `"group:asparges-admin"`: both of the owner's identities,
  Kristine, Anders and Imma. Not `group:family`: it has a member who does
  not edit the site, and not the owner.
- The admin grant:

  ```hujson
  {
    "src": ["group:asparges-admin"],
    "dst": ["tag:asparges"],
    "ip":  ["tcp:80", "tcp:443"],
    "app": { "kradalby.no/cap/asparges": [{ "admin": true }] },
  },
  ```

- Monitoring: a grant of its own from `tag:monitoring` to `tag:asparges` on
  `tcp:80` only, as for `ghdl` and `garnixlogs`, and `tag:asparges` in the
  `dst` of the fleet's ops grants: `tag:monitoring` gets
  `"kradalby.no/cap/ops": [{"metrics": true}]`, the operators
  `[{"admin": true}]`. Prometheus reaches `/metrics` and gets `403` on
  `/admin/`; without the ops grant its scrape gets `403` too.
- ACL tests: each admin reaches `tag:asparges` on 80 and 443; another user
  and `tag:server` do not; monitoring reaches 80 and not 443 or 22.
- ACL tests cannot see app capabilities. `tests/asparges_admin.py` (the
  flake check `asparges-admin`) checks that exactly one grant carries
  `kradalby.no/cap/asparges`, from `group:asparges-admin` to
  `tag:asparges`. This repository's `vm-tsnet` test checks that the grant
  opens `/admin/` and that reach alone gets `403`.

The auth key is `tailscale/authkey_asparges.tf`: a `tailscale_tailnet_key`
with `tags = ["tag:asparges"]`, single-use, preauthorized, after the ACL, and
the sensitive output `asparges_authkey`. It is valid 90 days.

```bash
cd ~/git/infrastructure
tofu -chdir=tailscale plan     # exactly: tailscale_acl.acl updated, tailscale_tailnet_key.asparges created
tofu -chdir=tailscale apply
git commit -am "tailscale: state after adding asparges"
```

Tailscale runs the ACL tests on upload; a failed test fails the apply and
changes nothing. Check that Kristine, Anders and Imma have each logged in to
the tailnet once; the grant does nothing for an identity that does not exist
yet.

### 2. DNS — [PR] in `infrastructure`, [you] apply

`beta.aspargesgaarden.no` already exists in `dns/aspargesgaarden_no.tf` as a
proxied CNAME to GitHub Pages. Change it, do not add a second one:

```hcl
"beta" = { value = "oracldn.fap.no", type = "CNAME", proxied = false }
```

Leave alone: the apex and `www` (still the live site on GitHub Pages),
`old`, the iCloud MX/SPF/verification records (not managed by tofu; do not
import or replace them), and the second zone `aspargesgården.no`.

```bash
tofu -chdir=dns plan     # exactly one change: cloudflare_dns_record.aspargesgaarden_no["beta"]
tofu -chdir=dns apply
git commit -am "dns: state after beta.aspargesgaarden.no to core.oracldn"
dig +short beta.aspargesgaarden.no   # oracldn.fap.no., then its address
```

Then check that the ACME token in `dotfiles` (`secrets/cloudflare-token.age`,
used by `common/acme.nix` for DNS-01) may edit the `aspargesgaarden.no` zone.
If not, the vhost serves a self-signed placeholder and the HTTPS probe fails
until the zone is added to the token.

### 3. Host configuration — [PR] in `dotfiles`

Follow `hvor` and `ghdl`, which run the same way on the same host:

- `.tack/pins.toml`: the pin, then `tack update asparges`. tack's
  `all_follow` gives it the fleet's `nixpkgs` (unstable) and `go`.

  ```toml
  [inputs.services.asparges]
  url = "kra:aspargesgaarden-elm/asparges"
  ```

- `flake.nix`: `asparges.nixosModules.default` in `core.oracldn`'s module
  list. The module's default `package` is built on the host's nixpkgs
  (stable), whose Elm is older than the apps need, so the worked example
  sets `package` to this flake's build, which uses the pinned unstable.

- `machines/core.oracldn/asparges.nix`: the worked example above, imported
  from `machines/core.oracldn/default.nix`.
- `secrets/secrets.nix`: `"asparges-tskey.age".publicKeys = u ++ [ hosts.core-oracldn ];`
  (the `secrets-sync` check fails until the `.age` file exists, step 4).
- `machines/core.oracldn/litestream.nix`:
  - `{ name = "asparges.db"; path = "${config.services.asparges.dataDir}/asparges.db"; }`
    in `my.litestream.databases`. This also opts the database into the
    hourly `sqlite-backup` snapshot (`VACUUM INTO`, integrity check, xz into
    `/var/backup/sqlite`) and the weekly litestream restore test.
  - `"asparges"` in the litestream user's `extraGroups`.
  - `asparges.service` in litestream's `after`/`wants`, as for ghdl (the
    wal/shm permission race at boot). The module brings the `z` tmpfiles
    rules itself.
- `machines/core.oracldn/restic.nix`: `config.services.asparges.dataDir` in
  `paths`, and `tmp` and `.asparges.db-litestream` (litestream's shadow WAL)
  of it in `extraConfig.exclude`. The live `asparges.db`, `-wal` and `-shm`
  are excluded automatically (every litestream database is); restic takes
  the snapshot from `/var/backup/sqlite` instead, and `originals/`,
  `variants/`, `image.key` and `tsnet/` from the data directory. Built sizes
  are backed up on purpose, so a restore needs no rebuild; `image.key` is
  the secret in their names, and part of the backup. The restic source guard
  fails every job on the host while `/var/lib/asparges` is missing.
- `machines/core.oracldn/monitoring.nix`:
  - `(scrapeJob "asparges-beta" [ "asparges-beta:80" ])` beside the ghdl job.
  - `"asparges-beta" = "core-oracldn";` in the VIP backing map.
  - `"https://beta.aspargesgaarden.no"` in the HTTPS probes.
  - Alerts, each with a promtool test in `checks/prometheus-rules/tests.yaml`:
    build errors,
    `increase(asparges_images_build_errors_total[1h]) > 0 or (asparges_images_build_errors_total > 0 unless asparges_images_build_errors_total offset 1h)`
    (every kind starts at 0, but a build that fails at start, before the
    first scrape, makes the first sample 1, which `increase` cannot see;
    test a series that starts at 1); the queue stuck,
    `asparges_images_queue_length > 0 unless on() increase(asparges_images_variants_built_total[1h]) > 0`
    for 15 minutes (a full rebuild keeps the queue up for longer than an
    hour while it builds); and the `absent(asparges_images_queue_length)`
    canary while the target is up.
- `machines/core.oracldn/grafana.nix`: copy
  `inputs.asparges.packages.${system}.grafanaDashboards`'s `asparges.json`
  into `dashboardDir`, as the tsnixcache one is.

### 4. Auth key — [you], before pushing `dotfiles`

On `main` of `dotfiles` with the step-3 PR merged, and the step-1 apply
done:

```bash
(cd ~/git/infrastructure && direnv exec . tofu -chdir=tailscale output -raw asparges_authkey) \
  | ragenix --editor=fake-editor --rules=secrets/secrets.nix --edit=secrets/asparges-tskey.age
git add secrets/asparges-tskey.age
git commit -m "secrets: add asparges-tskey"
git push
```

The key is single-use and joins the node only while
`/var/lib/asparges/tsnet/` is empty; once the node has joined, a spent or
expired key does no harm. The file itself must stay while `tailscaleKeyPath`
is set: systemd refuses to start the unit when a credential's file is
missing, and `serve` reads it at every start. To retire it, unset
`tailscaleKeyPath` and drop the secret in the same deploy. A failed first
start that left `tsnet/` empty needs no new key. A lost `tsnet/` does:
`tofu -chdir=tailscale apply -replace=tailscale_tailnet_key.asparges`, then
this step again.

### 5. Seed data — [you], before the first deploy

The seed directory (the database with the old site's events and gallery,
edited, plus `originals/`, `variants/` and `image.key`) goes to the host
before the service ever starts:

- The `sqlite-backup` unit for `asparges.db` fails if the file is missing,
  and every restic job on `core.oracldn` requires every snapshot unit: no
  database, no backups for the whole host.
- Copied after a first start, it would meet the service's own empty
  database and `tsnet/`, and the single-use key would be spent.

The seed directory is the one last refreshed with the binary being
deployed: that run builds its sizes under its own `image.key`, and the two
go to the host together, so the first start builds nothing. The service
refuses to start beside sizes without the key that named them. Stop
whatever has it open (`serve`, a `sqlite3` shell): an edit
after the snapshot below is not in it. Take the database as one file with
the whole WAL folded in, whatever a reader holds (a checkpoint can stop
short of the end, and the copy would lose those rows while the source's
`integrity_check` still says `ok`), check that file alone and that it is
the site's (a check of a missing file makes an empty one and says `ok`;
the service starts beside photos only on a database with its schema
history), and check that every photo it names has its original, byte for
byte:

```bash
S=<the seed directory>
T=$(mktemp -d)
nix shell nixpkgs#sqlite -c sqlite3 $S/asparges.db "VACUUM INTO '$T/asparges.db'"
nix shell nixpkgs#sqlite -c sqlite3 -readonly -noheader -list $T/asparges.db \
  'PRAGMA integrity_check' 'SELECT count(*) > 0 FROM _schema_history'   # ok, then 1
(cd $S && nix shell nixpkgs#sqlite -c sqlite3 -readonly -noheader -list $T/asparges.db \
  "SELECT sha256 || '  originals/' || substr(sha256, 1, 2) || '/' || sha256 || '.' || replace(substr(mime, 7), 'jpeg', 'jpg') FROM photos" \
  | sha256sum -c --quiet)   # prints nothing
ssh root@core-oracldn 'id asparges; ls -d /var/lib/asparges'   # both missing; otherwise stop
```

```bash
rsync -a --chown=root:root --chmod=D2770,F0660 \
  --exclude '/asparges.db*' --exclude '/image.key' --exclude 'tmp/' --exclude 'tsnet/' --exclude README.md \
  $S/ root@core-oracldn:/var/lib/asparges/
rsync -a --chown=root:root --chmod=F0600 $S/image.key root@core-oracldn:/var/lib/asparges/
rsync -a --chown=root:root --chmod=F0660 $T/asparges.db root@core-oracldn:/var/lib/asparges/
ssh root@core-oracldn 'find /var/lib/asparges -type f | wc -l'
find $S -type f ! -name '*-wal' ! -name '*-shm' ! -name README.md ! -path "$S/tmp/*" ! -path "$S/tsnet/*" | wc -l
```

The two counts match. The `asparges` user does not exist yet: the copy is
root's, and on the first start systemd's `StateDirectory` gives the whole
tree to `asparges`. Never `rsync --delete` into a data directory that has a
`tsnet/` folder.

### 6. Deploy — [you]

Both CI systems must be green for `HEAD` of `dotfiles`: garnix for x86, the
`cache-hosts` workflow for `core.oracldn` (aarch64; garnix does not build
it). Then, as the `dotfiles` deploy skill says:

```bash
ssh root@core-oracldn nixos-version --json | jq -r .configurationRevision
git log --oneline <that rev>..HEAD     # what lands besides asparges
colmena apply dry-activate --on core.oracldn --nix-option narinfo-cache-negative-ttl 0
```

A `building '…'` line in the dry run is a cache miss; stop and let CI build
it rather than build under emulation. The dry run starts `asparges.service`,
restarts `litestream` and reloads `nginx`. If `tailscaled` is not in its
restart list:

```bash
colmena apply --on core.oracldn --nix-option narinfo-cache-negative-ttl 0
```

If it is, a live switch would cut colmena's own connection: use
`colmena apply boot`, read the closure diff, reboot, as the deploy skill
describes.

### 7. Verify — after a deploy

The binary is built and tested on aarch64 in CI (`build`, `gotest` with the
real vips, and the unit's sandbox on a real kernel); the host is where its
state, backups and tailnet meet. Check, in order:

```bash
ssh root@core-oracldn
systemctl status asparges litestream
journalctl -u asparges -b --no-pager | tail -50   # no "images: photo not prepared"
stat -c '%a %U:%G %n' /var/lib/asparges /var/lib/asparges/asparges.db*
journalctl -u litestream -b --no-pager | grep -i asparges   # no permission errors
curl -s http://asparges-beta/metrics | grep '^asparges_images_queue_length'   # 0 once the start check is done
```

The directory is `2770 asparges:asparges`; the database, `-wal` and `-shm`
are `660 asparges:asparges`. At start the worker checks every photo; with
`variants/` and `image.key` in place it only confirms them, and
the journal has no `images: made a new image key`. `serve` makes
`image.key` `0600` at every start.

- [ ] `tailscale status` lists `asparges-beta` with `tag:asparges`.
- [ ] `systemctl status acme-beta.aspargesgaarden.no` succeeded (otherwise
      see the ACME token in step 2).
- [ ] TLS: `curl -sI https://beta.aspargesgaarden.no/` returns `200` with a
      valid certificate and `X-Robots-Tag: noindex`;
      `curl -s https://beta.aspargesgaarden.no/robots.txt` disallows all.
- [ ] Old addresses: `curl -sI https://beta.aspargesgaarden.no/events` is a
      `301` to `/arrangementer`.
- [ ] Admin: `https://asparges-beta.dalby.ts.net/admin/` opens for each of
      the admins ("Logget inn som …"); another tailnet user gets `403`.
- [ ] Monitoring: from the host, `http://asparges-beta/metrics` is `200`
      and `http://asparges-beta/admin/` is `403`; in Prometheus
      `up{job="asparges-beta"}` is 1 and the HTTPS probe is green.
- [ ] HTTPS on the tailnet node: `https://asparges-beta.dalby.ts.net/`
      gets a certificate (never tested outside the VM test, which uses
      plain HTTP).
- [ ] vips under the unit's hardening on ARM (`MemoryDenyWriteExecute`,
      `SystemCallFilter`): upload a large phone photo in the admin, crop it,
      and see "Klargjør bildet …" finish;
      `asparges_images_build_errors_total` stays `0`. Note the build time on
      2 OCPU and the unit's memory peak
      (`systemctl show asparges -p MemoryPeak`) against `MemoryMax=2G`.
- [ ] Backups: `systemctl start sqlite-backup-asparges.db` succeeds;
      `systemctl start litestream-restore-test` passes with `asparges.db` in
      it; the next `restic-backups-tjoda` run succeeds and includes
      `/var/lib/asparges`.
- [ ] Kristine makes a test event, previews it, publishes it and deletes
      it. What confuses her becomes a fix.

## Releases

A new release reaches the host through `dotfiles`: `tack update
asparges`, commit, push, wait for CI, deploy as in step 6.

- A release that bumps the image pipeline version (`images.PipelineVersion`)
  rebuilds every size of every photo at start: tens of minutes on
  `core.oracldn`, and until a photo's sizes exist its pictures are missing
  on the pages. Deploy it when nobody needs the site.
- A missing or damaged `image.key` beside built sizes stops the start
  (`image key … is missing` or `… is damaged`): restore it from the
  backup. Removing it and `variants/` instead gives every photo new
  addresses, so links to the old ones (shared pictures) stop working, and
  rebuilds every size as above; the start logs
  `images: made a new image key`.
- A release that changes `db/schema.sql` migrates the database at start, and
  the previous binary then refuses to open it ("no update found for
  digest"). Take a snapshot before deploying it:
  `systemctl start sqlite-backup-asparges.db`. Rolling back across it means
  going back to that snapshot, losing what was saved since: deploy the
  previous release, then restore the snapshot as in
  [Backups and restore](#backups-and-restore), from its `sqlite-backup`
  archive.

## Backups and restore

| What                | How                                                                    | Restores             |
| ------------------- | ---------------------------------------------------------------------- | -------------------- |
| `asparges.db`       | litestream, continuous, to the garage bucket for `core.oracldn`        | `litestream restore` |
| `asparges.db`       | `sqlite-backup`, hourly safe copy to `/var/backup/sqlite`, then restic | `xz -dc` the archive |
| `/var/lib/asparges` | restic, hourly, to tjoda, ldn and Jotta (live db files excluded)       | `restic restore`     |

`/var/backup/sqlite` keeps one day of hourly archives; older ones are in
restic. The backup holds the built sizes and `image.key`, the secret in
their names, so a restore that brings back `variants/` and `image.key`
needs no rebuild. Without `variants/`, the service rebuilds every size
at start: tens of minutes on `core.oracldn`, with pictures missing on the
pages until their photo is done. `asparges_images_queue_length` counts the
photos waiting, not the one being built: the rebuild is done when it is 0
and the journal has stopped logging `images: photo prepared`. A database,
`originals/` and `image.key` alone bring every photo back at its old
addresses; `vm-basic` tests that. Without the old `image.key`, the service
refuses to start beside `variants/`; with both gone every photo gets new
addresses, and links to the old ones stop working.

Root's shell on the host is fish, and every block below is bash: open a
root bash first, `sudo -i bash`, and paste each block whole into it. Each
runs in a subshell that stops at its first failed command and names it
(`stopped at: …`); nothing after that line runs. Each block also checks
that the one before it ran to its end: that block's last act is a file in
this attempt's folder, `$a` (`fetched`, `checked`, `installed`; the last
block's is `done`), so after a block that stopped, the blocks below it
refuse. Steps 1 to 3 write only into `$a`; step 4 alone changes
`/var/lib/asparges`, and only with a database step 3 checked; nothing
starts before step 4 ran to its end. The service itself starts beside
`originals/` only on a database it made (one with its schema history), so
a start with the database lost, or an empty file in its place, makes no
empty site for litestream to replicate. The blocks follow the weekly
`litestream-restore-test` unit and the tools' own help, but have not been
run against this service's real backups; the lines marked _untested_ least
of all.

Each attempt starts at step 1 with a new folder of its own, so a second
try never picks up a file or a mark the first one left. The first
attempt's `old/` holds what the host had before; keep every attempt's
folder until the site is right.

Rolling back a release across a schema change: deploy the previous
release (step 6 of the runbook) before step 1. It refuses the newer
database and fails to start until step 1 stops it. No deploy, and no
reboot, from step 1 until the start in step 4: either starts the service,
litestream and the backups.

1. Stop the service, litestream and the backups that would read the
   database while it is replaced: the timers of the hourly `sqlite-backup`
   and of the restic jobs, which run it first, and any of those jobs
   running now, which a stopped timer leaves running. Then make this
   attempt's folder, on the data's own disk, so moves are renames.

   ```bash
   a=$( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
     systemctl stop asparges litestream sqlite-backup-asparges.db.timer \
       restic-backups-tjoda.timer restic-backups-ldn.timer restic-backups-jotta.timer
     systemctl stop sqlite-backup-asparges.db.service \
       restic-backups-tjoda.service restic-backups-ldn.service restic-backups-jotta.service
     mktemp -d /var/lib/asparges-restore-$(date +%Y%m%d-%H%M%S)-XXXX
   ); echo "this attempt: $a"
   ```

   It prints `this attempt: /var/lib/asparges-restore-…`. Nothing after
   `this attempt:` means it stopped, and the blocks below refuse to run.
   In a new shell, set `a` again to the exact path it printed: another
   attempt's folder may hold marks for a database this one never checked.
   If it printed none, paste step 1 again.

   ```bash
   a=/var/lib/asparges-restore-YYYYMMDD-HHMMSS-XXXX
   if [ -e "$a/done" ]; then echo "$a is done: take a new attempt from step 1"; a=; fi
   echo "this attempt: $a"
   ```

   Until step 4 starts them again, no database on the host replicates and
   no restic backup runs; keep it short.

2. A database into `$a/new/var/lib/asparges`, from where the photos it
   names are. Only `originals/` brings a photo back (its sizes are rebuilt
   from it), so the database must not be newer than the originals beside
   it. Each block here starts `$a/new` afresh, so pasting one again, or
   another, after it stopped never mixes two sources (a restic restore
   downloads again); once step 4 has begun, take a new attempt.
   - Only the database is lost, `originals/` is on the host: the newest
     database from litestream. The credentials are only in the unit's
     environment file:

     ```bash
     ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
       test -d "$a"
       test ! -e $a/old   # step 4 has begun: take a new attempt
       rm -rf $a/fetched $a/checked $a/lost $a/new
       c=$a/new/var/lib/asparges
       mkdir -p $c
       set -a; . /run/agenix/litestream; set +a
       litestream restore -config /etc/litestream.yml -integrity-check full \
         -o $c/asparges.db /var/lib/asparges/asparges.db
       touch $a/fetched
     )
     ```

     Or a `sqlite-backup` archive, a known-good hour. The list is oldest
     first; set `archive` to the one you choose:

     ```bash
     ls /var/backup/sqlite/asparges.db_backup_*.db.xz
     ```

     ```bash
     archive=/var/backup/sqlite/asparges.db_backup_YYYYMMDD_HHMMSS.db.xz
     ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
       test -d "$a"
       test ! -e $a/old   # step 4 has begun: take a new attempt
       rm -rf $a/fetched $a/checked $a/lost $a/new
       c=$a/new/var/lib/asparges
       mkdir -p $c
       xz -dc $archive > $c/asparges.db
       touch $a/fetched
     )
     ```

   - The files are lost too: everything from one restic snapshot
     (`restic-tjoda`, `restic-ldn` or `restic-jotta`), the database from the
     newest `sqlite-backup` archive in it. The litestream copy is newer than
     the snapshot and names photos whose originals are in no backup. Set
     `id` to the snapshot you choose:

     ```bash
     restic-tjoda snapshots --path /var/lib/asparges
     ```

     ```bash
     id=SNAPSHOT_ID
     ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
       test -d "$a"
       test ! -e $a/old   # step 4 has begun: take a new attempt
       rm -rf $a/fetched $a/checked $a/lost $a/new
       c=$a/new/var/lib/asparges
       restic-tjoda restore $id --target $a/new \
         --include /var/lib/asparges/originals --include /var/lib/asparges/variants \
         --include /var/lib/asparges/image.key --include /var/lib/asparges/tsnet \
         --include '/var/backup/sqlite/asparges.db_backup_*'
       archives=($a/new/var/backup/sqlite/asparges.db_backup_*.db.xz)
       test -f "${archives[-1]}"   # the snapshot holds no archive: take another
       xz -dc "${archives[-1]}" > $c/asparges.db
       touch $a/fetched
     )
     ```

     Its `tsnet/` replaces only a node identity the host has lost (step 4).
     With neither, the node needs a new auth key (step 4 of the runbook).

3. Check the database, and that every photo in it has its original, byte
   for byte: the originals the start will see, the snapshot's after a
   restic restore, else the host's.

   ```bash
   ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
     test -f "$a/fetched"   # step 2 ran to its end
     test ! -e $a/old       # step 4 has begun: take a new attempt
     rm -f $a/checked $a/lost
     c=$a/new/var/lib/asparges
     # immutable: the checks leave no -wal or -shm beside it
     sql() { nix shell nixpkgs#sqlite -c sqlite3 -bail -readonly -noheader -list "file:$c/asparges.db?immutable=1" "$1"; }
     r=$(sql 'PRAGMA integrity_check'); echo "integrity: $r"; test "$r" = ok
     sql "SELECT sha256 || '  originals/' || substr(sha256, 1, 2) || '/' || sha256 || '.' || replace(substr(mime, 7), 'jpeg', 'jpg') FROM photos" > $a/originals
     echo "photos: $(wc -l < $a/originals)"; test -s $a/originals
     declare -A known
     while read -r s _; do known[$s]=1; done < $a/originals
     shopt -s nullglob
     : > $a/stray.list
     # each folder from where step 4 takes it; originals last, for the hashes
     for g in 'variants/*/*/*' 'originals/*/*'; do
       if [ -e $c/${g%%/*} ] || [ ! -e /var/lib/asparges ]; then cd $c; else cd /var/lib/asparges; fi
       for f in $g; do
         s=${f##*/}
         if [ -z "${known[${s%.*}]-}" ]; then echo "$f"; fi
       done >> $a/stray.list
     done
     echo "files of photos not in it, for step 4 to move aside: $(wc -l < $a/stray.list)"
     if ! sha256sum -c --quiet $a/originals > $a/hashes; then
       cat $a/hashes; mv $a/hashes $a/lost
       echo "stopped: $(wc -l < $a/lost) photos without their original" >&2; exit 1
     fi
     touch $a/checked
   )
   ```

   It prints `integrity: ok` and the two counts. It stops at a damaged
   database or one with no photos: take another, as a new attempt from
   step 1.

   It stops too at a photo whose original is missing or not what was
   uploaded, one line each, and the count; nothing at start notices one
   whose sizes are there. Take an older database or the files of a later
   snapshot, as a new attempt from step 1. A copy of the exact file kept
   anywhere else (another snapshot, the camera) goes to the path the line
   names, below the folder checked; paste this step again, and the photo
   keeps its crops, texts and places. A photo with no copy is lost. To go
   on without them, set `lost` to the count it printed, by hand; the block
   refuses any other number:

   ```bash
   lost=COUNT
   ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
     test -s "$a/lost"   # step 3 named the photos lost
     test ! -e $a/old
     test "$lost" = "$(wc -l < $a/lost)"
     echo "going on without $lost photos: $a/lost"
     touch $a/checked
   )
   ```

   After the start, give each event that shows one of them another photo
   in the admin, which refuses to delete a photo an event shows, then
   delete it.

   Files of photos the database does not name (uploaded after it, or kept
   from a later snapshot) are never removed by the service, and their sizes
   are still served at their addresses: step 4 moves them to `$a/stray`.
   Sizes that may be damaged (an unsure disk or backup) are built again at
   start once `variants/` is removed; `image.key` stays, and so do the
   addresses.

4. Put in what step 3 checked. Each move prints itself; what it replaces
   goes to `$a/old`, with the database's `-wal`, `-shm` and litestream's
   state for it (a `-wal` left beside a restored database is replayed into
   it). A node identity in `tsnet/` stays; the snapshot's replaces only one
   that is gone. Litestream, in the group, needs `0660` on the database to
   replicate; the service sets it at start too, and the `chmod` keeps that
   from being the only guard. If the block stops, paste it again once the
   cause is fixed: it moves only what is still to move.

   ```bash
   ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
     test -f "$a/checked"     # step 3 ran to its end on this database
     test ! -e "$a/installed" # this attempt is done: take a new one
     c=$a/new/var/lib/asparges
     if systemctl is-active -q asparges litestream sqlite-backup-asparges.db.timer \
       restic-backups-tjoda.timer restic-backups-ldn.timer restic-backups-jotta.timer; then
       echo "running: stop them (step 1)"; exit 1
     fi
     mkdir -p $a/old $a/stray /var/lib/asparges
     cd /var/lib/asparges
     for f in asparges.db-wal asparges.db-shm asparges.db-journal .asparges.db-litestream; do
       if [ -e $f ]; then mv -vT $f $a/old/$f; fi   # untested: litestream starts afresh
     done
     for f in asparges.db originals variants image.key; do
       if [ -e $c/$f ]; then
         if [ -e $f ]; then mv -vT $f $a/old/$f; fi
         mv -vT $c/$f $f
       fi
     done
     if [ -e $c/tsnet ] && [ ! -e tsnet/tailscaled.state ]; then
       if [ -e tsnet ]; then mv -vT tsnet $a/old/tsnet; fi
       mv -vT $c/tsnet tsnet
     fi
     while read -r f; do
       if [ -e $f ]; then mkdir -p $a/stray/${f%/*}; mv -vT $f $a/stray/$f; fi
     done < $a/stray.list
     rm -rf $a/originals-kept
     mkdir -p originals   # none with every original lost
     cp -al originals $a/originals-kept
     chown -R asparges:asparges /var/lib/asparges
     chmod 0660 asparges.db
     touch $a/installed
   )
   ```

   A database more than a week old: the start deletes the photos it holds
   unused for a week, with their files, though the days lost may have used
   them. Step 4 kept every original the start sees in `$a/originals-kept`,
   as hard links (no room taken until the start deletes one): upload one
   from there to bring it back.

   Start the service, and the rest only once it answers on its loopback
   listener: an older release refuses a newer database and restarts every
   30 seconds, and nothing should replicate or back up meanwhile. Its answer
   means it has the database open, so the first snapshot, run as root, finds
   the `-wal` and `-shm` the service made; a root-owned pair would keep the
   service from writing.

   ```bash
   ( set -euo pipefail; trap 'echo "stopped at: $BASH_COMMAND" >&2' ERR
     test -f "$a/installed"   # step 4 ran to its end
     addr=$(systemctl show -p ExecStart --value asparges | grep -o -- '--listen-addr=[^ ;]*' | cut -d= -f2)
     systemctl start asparges
     end=$((SECONDS + 60))
     until curl -fs --max-time 5 -o /dev/null "http://$addr/"; do
       if [ $SECONDS -ge $end ]; then
         echo "stopped: no answer on $addr in a minute: journalctl -u asparges -n 50 says why" >&2; exit 1
       fi
       sleep 1
     done
     test -e /var/lib/asparges/asparges.db-wal
     test -e /var/lib/asparges/asparges.db-shm
     systemctl start litestream sqlite-backup-asparges.db.timer \
       restic-backups-tjoda.timer restic-backups-ldn.timer restic-backups-jotta.timer
     touch $a/done
   )
   ```

   `journalctl -u litestream -n 50 --no-pager | grep -i asparges` shows no
   errors (_untested_: replicating again).

   Then reload every admin tab still open, on any device, before anyone
   saves: a tab from before the restore can hold an event's number and
   version that the restored database gives out again, to another event.

## Monitoring

Metrics are on the tsnet node at `http://<hostname>/metrics`, beside the
Go runtime's:

| Metric                                              |                                                                 |
| --------------------------------------------------- | --------------------------------------------------------------- |
| `asparges_images_build_errors_total{kind}`          | Builds of a photo's sizes of one kind that left a file unbuilt. |
| `asparges_images_queue_length`                      | Photos waiting for their sizes; returns to 0.                   |
| `asparges_images_variants_built_total{kind,format}` | Size files written.                                             |
| `asparges_images_build_seconds{kind}`               | Time to build one photo's sizes of one kind.                    |
| `asparges_bot_requests_total{agent,purpose}`        | Search and AI crawlers.                                         |
| `asparges_referrals_total{source}`                  | Visits from search engines and AI answers.                      |
| `asparges_indexnow_submissions_total{result}`       | IndexNow pings (off with `noindex`).                            |
| `asparges_http_requests_total{code}`                | Public requests answered, by status code.                       |
| `asparges_http_request_duration_seconds`            | Time to answer a public request.                                |
| `asparges_calendar_reads_total{result}`             | Reads of the booking calendar: `ok`, `fetch_failed`, `refused`. |
| `asparges_calendar_last_read_timestamp_seconds`     | Last whole read of the calendar in use; 0 is never.             |
| `asparges_calendar_shown`                           | 1 while `/kontakt` shows the calendar, 0 while it is hidden.    |
| `asparges_calendar_events`                          | Bookings (events not cancelled) in the calendar in use.         |
| `asparges_calendar_taken_dates_ahead`               | Taken days from today on in the calendar in use.                |

The `asparges_calendar_*` gauges exist only where `calendarURL` is set.
Alerts for the calendar, with the `for:` each needs; `$job` is the
host's scrape job, which `dotfiles` names after the module's `hostname`
(the tsnet node, `asparges-beta` on the beta):

```promql
# critical, for 5m (rides out a restart's first read): the calendar is
# hidden, or never read since start
asparges_calendar_shown == 0
# warning, for 2m: no good read for 15 minutes (three in a row failed);
# 0 is never read, the case above
time() - asparges_calendar_last_read_timestamp_seconds > 900
  and asparges_calendar_last_read_timestamp_seconds > 0
# warning: refused content, not just Google down (the journal says which
# event); every result starts at 0, but a refused first read after a start
# can be the first sample, at 1, and a series new at 0 is no refusal
increase(asparges_calendar_reads_total{result="refused"}[15m]) > 0
  or (asparges_calendar_reads_total{result="refused"} > 0
      unless asparges_calendar_reads_total{result="refused"} offset 15m)
# warning, for 15m: half the taken days ahead gone within a day, while
# shown (hidden already pages): cancellations, or a fault; the clock takes
# two days at most in a day (Oslo's midnights are 23 hours apart in
# spring), so more than two gone is not the clock
asparges_calendar_taken_dates_ahead < 0.5 * max_over_time(asparges_calendar_taken_dates_ahead[1d])
  and max_over_time(asparges_calendar_taken_dates_ahead[1d]) - asparges_calendar_taken_dates_ahead > 2
  and asparges_calendar_shown == 1
# critical, for 15m: the host is up and its calendar metrics are gone, so
# the alerts above are blind; scoped to the job, or another host's gauge
# would hide it
absent(asparges_calendar_shown{job="$job"}) and on() up{job="$job"} == 1
```

A photo that fails before any build (its original missing or unreadable)
counts in no metric; it shows as `images: photo not prepared` in the journal
and as failed in the admin.

The host already alerts on a down target, the HTTPS probe, nginx, cert
expiry, litestream and `sqlite-backup`.

The Grafana dashboard is generated by `cmd/dashboard` (`nix run .#dashboard`
prints it). Provision the flake package `grafanaDashboards`, a directory
holding `asparges.json`, into Grafana's dashboard directory. Its `Node`
variable picks the scrape job, `Site` the HTTPS probe.

## Cutover of the main domain (later)

On the owner's word, once the beta has been used for real:

1. **[you]** This repository: bring `main`'s own commits into `asparges`
   first (`main` removed the Hestia cache GC workflow, which `asparges`
   still has; keep it removed), then fast-forward `main` and push. That
   also replaces the workflow that deploys the old site to GitHub Pages;
   the old site keeps being served from `gh-pages` until DNS moves.

   ```bash
   git fetch origin
   git switch asparges && git merge origin/main
   git ls-files .github/workflows   # no gc.yml
   git merge-base --is-ancestor origin/main asparges   # exits 0
   git switch main && git merge --ff-only asparges
   git push origin main asparges
   ```

2. **[PR]** `dotfiles`: point the `asparges` pin in `.tack/pins.toml` at
   `main` (`kra:aspargesgaarden-elm`) and `tack update asparges`,
   so the `asparges` branch can go. Set
   `baseURL = "https://aspargesgaarden.no"`, `hostname = "asparges"`,
   `noindex = false`, and `umamiSiteId` to the site's id on
   umami.kradalby.no (look it up there, or add the site). Move the vhost to
   `aspargesgaarden.no`, same `listenAddr`. The binary answers every host
   name alike and redirects no hosts, so `www` and `beta` need nginx vhosts
   of their own that redirect to the main domain (`globalRedirect`; the
   `services.vhost` module has no option for it). Neither the binary nor
   the vhost sends `Strict-Transport-Security`; add it to the main
   domain's vhost here if wanted. Rename the scrape job, VIP
   backing, probe and the alerts' `job`. The data directory stays where it
   is. Deploy; the certificates come by DNS-01, before DNS moves.
3. **[you]** Tailscale: the node keeps its identity in `tsnet/`, so a new
   `hostname` needs no new key. Check the name in `tailscale status` and
   rename the machine in the admin console if it kept the old one.
4. **[PR] / [you]** `infrastructure`, DNS: point the apex and `www` of
   `aspargesgaarden.no` at `oracldn.fap.no`, not proxied. The plan
   (`tofu -chdir=dns plan`) shows exactly those two records changing; apply.
5. **[you]** Check on the live domain: every old address `301`s to its
   Norwegian one; no `X-Robots-Tag`; `robots.txt` allows and names the
   sitemap; canonical links and the sitemap use the main domain.
6. **[PR] / [you]** `infrastructure`, GitHub: remove only the
   `aspargesgaarden` entry from `local.pages` in `github/pages.tf`.
   `tofu -chdir=github plan` must show exactly one destroy,
   `github_repository_pages.this["aspargesgaarden"]`. Keep
   `github/aspargesgaarden.tf`: it holds the `github_repository` resource,
   and removing it destroys the repository. `aspargesgaarden-swift` and
   `old.aspargesgaarden.no` stay as they are.
7. **[you]** Submit `https://aspargesgaarden.no/sitemap.xml` in Google
   Search Console and Bing Webmaster Tools; run one event page through the
   Facebook Sharing Debugger.

The redirects from the old addresses are in the binary; nothing in nginx is
needed for them. They cover pages only: the old site's image files
(`/galleri/`, `/arrangementer/*.jpeg`, `/bilder/`, `/muligheter/`,
`/ressurser/`) answer 404 once DNS moves, so old share previews and image
search results lose their picture.

Open: the second zone, `aspargesgården.no` (`xn--aspargesgrden-xfb.no`),
apex and `www`, is a proxied CNAME to GitHub Pages, which serves only
`aspargesgaarden.no` for this repository. Either point it at
`oracldn.fap.no` with an nginx vhost that redirects to the main domain (the
ACME token must then cover that zone too), or delete its records.

## Operations

```bash
journalctl -u asparges -f
```

The seed is made on a laptop; the host never needs `asparges import`. If it
is ever run there, run it with the service stopped and as the service user:
`sudo -u asparges asparges import --data-dir /var/lib/asparges <checkout>`.
It leaves events already there and a non-empty gallery alone.

Never start `serve --e2e-fixtures` against real data: its `/__reset` hook
deletes everything (the binary refuses it without `--dev`).
