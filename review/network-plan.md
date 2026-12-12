# Your network: kakel's relay in place of Tailscale

Drafted 2026-12-12. A proposed milestone, "Your network". It merges
three plans written from different angles: A (smallest change), B
(identity and config first) and C (network and exposure first). Each
section says which plan an idea came from, so the reasons can be traced.
Then an independent review checked it against the code. Its fixes are
in this version, listed at the end under "What the review changed".

## The goal

Open kakel anywhere (laptop, Windows desktop, a new machine) and see
all your kakels and machines, with the same config. Open a shell on a
headless kakel at home, and have your SSH keys there, without
Tailscale. Share links to people keep working as today.

The milestone is done when the goal test (issue 1) passes, and the
user has done the same day by hand on their own machines.

## The short version

- Your kakels form a **network**. A signed **roster** says which kakels
  are yours. Only your admin keys can change it. The relay stores it
  but cannot add a device. (B)
- `kakel -relay -network-listen :<port>` runs a **network relay**. It
  answers only your devices. It stores your shared config as ciphertext
  it cannot read. (B, C)
- **No UDP and no WireGuard.** Plain TCP with TLS, which gets through
  almost every network. Silence to strangers comes from client
  certificates, not from a hidden port. (all three; evidence below)
- Machines live in one of three places: **shared** (every kakel sees
  and edits them), **of one kakel** (LAN boxes only it reaches; others
  go through it), or **this kakel only** (as today). (B)
- **Private SSH keys do not sync by default.** Each kakel signs in with
  its own key, kept on your servers by kakel. Your agent follows you
  into shells on your kakels. Keys that must stay in one place are
  lent: the kakel holding them signs on request. (A, B)
- Kakels on the **same LAN connect directly**, so copies at home never
  leave the house, and home keeps working when the internet is down.
  (C)
- **Share links stay on the public relay** (picard), unchanged. The
  network relay never serves a browser. (all three)

## What exists today

Read from the code on main (0fde37fc):

- `relay/`: `kakel -relay` splices two WebSockets. Hosts register by
  code and token (`Server.serveHost`, `place.stay` in
  `relay/dial.go`). The secret in the URL (`/k/<secret>`) is the only
  gate. SSH runs end to end, so the relay sees only ciphertext. It also
  serves the web client for share links (`/s/<id>`).
- `serve/`: kakel-to-kakel SSH. Clients are let in by key
  (`serve.Allowed`). Seats are (key, share). Each kakel has a host key
  (`serve_host_key`) and a client key (`kakel_key`).
- **Headless kakel is merged**: `kakel -serve` (PR #320), the shell
  holder (`hold/`, `kakel -hold`), reconnect (#313), remembering your
  own kakel (`app/ownserver.go`), holder updated in place (PR #337).
- `settings.SavedRelay` is a relay list. Everything picks its relay
  (`ShareWhere.Relay`) and share links pick theirs (`ShareLinkRelay`)
  separately. So two relays at once already work.
- Claims: `relay.NewClaim`, `ParseCodeClaim`, `app.claimedBy`.
- Agent forwarding per saved server (`Host.ForwardAgent`,
  `carryTheAgent` in `remote/conn.go`).
- Tunnels: `tunnel/`, `SavedTunnel`, `tcp@gridterm`,
  `kakel -relay-pipe` as an ssh `ProxyCommand`.
- `secrets.Vault` seals with XChaCha20-Poly1305 (`secrets/seal.go`).

Two traps the plans found:

- `remote/book.go` reads `servers.json` with `DisallowUnknownFields`.
  A new field on `remote.Host` makes an older kakel refuse the whole
  server list. **Network machines must not be written into
  `servers.json`.** (A)
- Make Portable copies `serve_host_key` (`app/windowcmds.go:308`
  hands `serve.HostKeyPath()` to `conf.CarryOwn`). So two kakels can
  share a host key today. **The device key and the host key the roster
  pins are both new keys per network**, kept in
  `conf.Private()/network/<id>/` and never carried. (review)
- `settings.json` keeps unknown keys only at the top level. A new field
  *inside* an existing setting makes an older kakel refuse the whole
  file (`settings/settings.go:2209`). And `settings.json` roams between
  Windows machines. **No new fields inside existing settings, and
  network membership lives in `conf.Private()`, not in settings.**
  (review)
- `kakel -join` and `kakel://join` are taken by share links
  (`app/flags.go:134`, `relay/kakellink.go:29`), and `-listen` is taken
  on `kakel -relay` (`relay/run.go:41`). New verbs: `kakel
  -network-join`, `kakel://network?…`, `-network-listen`. (review)

## Measurements (C, 2026-12-12, from the desk at home)

- A real `relay.NewServer` splice on loopback moved 619 MB/s (4.9
  Gbit/s). SSH itself moved 316 MB/s (`BenchmarkReadAShellFlood`). TCP
  did 3470 MB/s and TLS 1506 MB/s. The relay is never the bottleneck;
  links are.
- Picard is 7.2 ms away. The nearest Tailscale relay (Helsinki) is
  19.7 ms.
- `tailscale ping nyli220801`: no direct connection, relayed over
  HTTPS through Helsinki at 32–33 ms. Even Tailscale falls back to TCP
  for one of your own machines today.
- `tailscale netcheck`: the home router does no automatic port mapping
  (UPnP, NAT-PMP, PCP). A relay at home needs a port forward set by
  hand, and dynamic DNS if the home address changes.
- `tailscale status` shows Tailscale also carries phones, an iPad,
  family devices, an exit node and likely RDP. kakel will not replace
  those.

## Why not UDP or WireGuard

1. **Browsers can't speak it.** Share links run kakel's web client,
   which only has WebSockets. A UDP network still needs the TCP path.
2. **The TCP fallback is needed anyway.** Hotel, office and phone
   networks often block UDP. Tailscale itself relays over HTTPS today.
3. **No speed to gain.** See the measurements.
4. **kakel carries streams, not IP packets.** An IP network needs a
   virtual network adapter (admin rights on Windows, routes, DNS).
   kakel's terminals, files and tunnels are SSH channels.
5. **Silence comes cheaper.** WireGuard's real gift is never answering a
   stranger. A TLS listener that demands a client certificate gets the
   same: a scanner sees only a TLS server that fails the handshake. A
   random port or hostname is not a secret: scanners sweep every port,
   and every Let's Encrypt name is published (crt.sh).

If you want WireGuard anyway, the no-code route is Headscale (a
self-hosted Tailscale control server). Not part of this plan.

## Architecture

### Two relays, two jobs

- The **network relay**: `kakel -relay -network`. Your kakels only.
  Holds the roster and the sealed config. Joins your kakels to each
  other. Has no `/s/` door, no web page, no About.
- The **public relay**: today's `kakel -relay`, on picard behind Caddy.
  Share links and browsers, unchanged.

One binary. They can run in one process or apart. Your kakels always
dial **out** to both, so the public relay never reaches into the home
network. Hosts at home register their shares on it, as today.

The network relay runs at home first and on picard second (decided).
The roster lists relays in order (issue 15).

### One way in: a pinned listener

A separate port, `-network-listen`, outside Caddy (picard can open one
too). TLS 1.3 with a self-signed certificate, pinned in the roster and
in the invite. A **client certificate is required**, made from the
device key, and only roster keys or a live invite key pass. A
connection whose server name is not the one made from the pin is closed
without a byte (A). No Let's Encrypt, no Caddy. The port is the user's
pick, fixed, since a port forward needs a fixed port anyway.

After the handshake the doors are: `control`, `join/<device>`,
`accept/<ticket>`, `roster`, `records`, `enrol`.

A second way in, signed requests on the public HTTPS listener for
networks that inspect TLS (C), is left out until the user meets such a
network. It would cost nonces, clock skew handling and 404 timing work.

### Who talks to whom

Every kakel in the network keeps one WebSocket to the network relay:
the **control socket**. It carries presence (who is online), pushes
("roster changed", "record changed") and knocks. It is today's `place`
keyed by device instead of code and token. To reach another kakel, a
kakel asks the relay for it by **device ID**. The relay splices the two
streams as `serveJoin`/`serveAccept` do now, and the two kakels speak
`serve` inside, as today.

On the same LAN, a kakel tries the other's LAN address first (issue 8).
The host key is checked against the roster either way, so a wrong
guess is harmless.

### Keys, and what each proves

| Key | Held by | Proves |
|---|---|---|
| device key (ed25519, new per network, `conf.Private()/network/<id>/device_key`, sealed with DPAPI on Windows and the system keyring on Linux and macOS where there is one) | each kakel | "I am device D" to the relay, to your other kakels, and (admin devices only) to your servers |
| network host key (ed25519, new per network, beside the device key) | each kakel | "this is really kakel D" when reached through the network; pinned in the roster, so no fingerprint question |
| box key (X25519) | each kakel | receives the network's data key |
| admin key (ed25519, in the secrets vault) | laptops and desktops | may change the roster |
| recovery code (at least 128 bits) | paper | one more admin key and one more box key, to take the network back and read its config; replaced after use |
| relay certificate pin | in the roster and invites | "this is my relay" |
| your SSH keys | agent or key files | "this is Marcus" to servers that know only those |

### The roster (B, with A's simpler shape)

One signed document: format version, version, hash of the version before, devices
(ID, role, device key, host key, box key), admin keys, relays with
their pins. Names are not in it; they are in sealed records, so the
relay never learns "marcus-laptop".

A new version must be signed by an admin key of the version before,
and be exactly one up. The relay checks that and stores it (compare and
swap), so two changes can't fork the roster. Every kakel keeps the
highest version it has seen and refuses less. One exception: a version
the recovery key signed replaces an admin's at the same height
(`network.Fork`), but never one that would drop a version the recovery
key signed; the relay calls `network.CheckDrop` before it replaces
anything, so a recovery code that was replaced cannot roll the network
back. The roster's version
travels in every `serve` handshake, so a relay that hides a change
(for example a removal) is caught by the next kakel that meets a peer.
A newer roster is also handed over on any `serve` connection (LAN,
Tailscale, ssh), and Settings › Network has **Paste roster**. So a
replacement relay reaches kakels even when the old relay is gone.
(review)

Roles:

- **admin**: laptops and desktops. Holds an admin key. Gets Everything
  on every kakel.
- **server**: headless kakels. Can't change the roster or shared
  machines. Gets nothing on your other kakels by default.

### Shared config (B)

Small **records**: one per shared machine, folder, device's details,
device's own machines, port. Each is signed by the device that wrote
it, over the plain record with its ID, kind and revision, so an admin
can seal it again under a new key without breaking the signature. Then
it is sealed with the network's **data key** (XChaCha20-Poly1305, as
`secrets/seal.go`), with ID, kind, revision and epoch as additional
data, so the relay can't swap records. Each writer also signs a
**head**: the revisions of all its records. Heads travel with the
roster version in `serve` handshakes, so a relay that serves one old
record (an old host key, say) is caught. The relay stores `{random id,
revision, epoch, blob}` and the heads, nothing else.

The data key is wrapped for each device's box key and for the recovery
box key, with `crypto/hpke`. Removing a device starts a new epoch with
a new data key. Unknown record kinds and fields are kept as they are,
so an older kakel passes a newer one's records through untouched.

Each kakel keeps a full local copy under `conf.Private()/network/<id>/`
and works from it when no relay answers. Offline edits wait in an
outbox.

When two kakels change the same record, the later edit wins and the
other is written to the Window Log. For one person with a handful of
devices that is enough. A delete is kept as a small marker, so an
offline kakel can't bring a machine back with an older edit. (review:
field-by-field merge cut)

Every kakel checks who may write what, rather than trusting the relay:

| Record | Who may write it |
|---|---|
| shared machine, folder, host key | admin devices |
| device's details, its own machines, lent keys, ports | that device only |

What synced config holds: names, addresses, ports, users, folders,
profiles, host keys, public keys. **No passwords and no private keys.**

Some choices are never taken from records, because a stolen server
kakel could write them: **forward agent** and **open at start** for a
port are set on each kakel by hand. A record can offer a port; only you
turn it on. (review)

### Machines: three places (B, with A's file trap)

- **Shared**: carries a network mark. Any admin kakel opens and edits
  it. Stored in the network store, not `servers.json`. `remote.Book`
  shows both sources. Shared: name, address, port, user, `Via`, `Term`,
  `Setup`, folder, profiles, files default, locations, host keys. Per
  kakel: `Identities` (file paths), `ForwardAgent`, card size, shut
  folders. Folder and profile links for network machines are kept in
  the network store, so no field is added inside an existing setting.
- **Of one kakel**: listed under that kakel's card, reached through it
  (`tcp@gridterm`, as "machine reached through another kakel" works
  now). Only that kakel edits it; elsewhere the edit button says "Edit
  on nas". Dimmed, with the reason, while that kakel is away. Its ID is
  the existing `machines.FarID` form (`machines/id.go:39`).
- **This kakel only**: as today, in `servers.json`.

A machine's gear menu: **Share with your kakels**, **Keep on this kakel
only**, and on a server kakel **Show to your kakels**. Sharing gives
the machine a new random ID (today's IDs come from the name and would
collide) and moves every reference in one step: folders, profiles,
tunnels, copies, layouts.

### SSH keys across the network (A, B)

Your private and public keys, available across your network. Four
layers, cheapest first, all in this milestone. Layer 4 makes keys work
while every laptop is closed.

1. **Your kakels let each other in by roster.** No `authorized_keys`
   editing between your own kakels.
2. **Your public keys on your servers.** kakel keeps one marked block
   in `~/.ssh/authorized_keys` on each shared machine: your admin
   devices' keys and any SSH public keys you list in Settings › Network
   › Keys. Server kakels' keys go on a machine only when ticked for that
   machine, so a stolen server doesn't reach everything. Written over
   SFTP by an admin kakel whenever the roster or the list changes, for
   every shared machine it can reach, and listed when it can't. A
   removed kakel's line goes at once. kakel's sign-in tries the device
   key first on shared machines. On Windows OpenSSH, administrators'
   keys live in `C:\ProgramData\ssh\administrators_authorized_keys`;
   kakel writes there for admin accounts, or says it can't. (B, review)
3. **Your agent follows you.** Agent forwarding over `serve`
   (`auth-agent@openssh.com`, as `ssh -A`), behind the existing
   `ForwardAgent` switch, now offered on kakel cards. On the far kakel,
   shells get one stable `SSH_AUTH_SOCK` (`conf.Private()/agent.sock`)
   that reaches the agent of whichever of your laptops connected last
   with forwarding on. Held shells outlive a connection, so a
   per-connection socket would go dead; a stable one doesn't. kakel is
   the forwarder, so it filters: it signs only data shaped like an SSH
   sign-in, which refuses the vault's challenge
   (`secrets/vault.go:264`), and on server kakels it can ask each time.
   The rule for "whose agent": the kakel you opened this shell from, if
   it forwards; otherwise the most recent. On Windows kakels the socket
   is a named pipe. (A, review)
4. **Keys while no laptop is open** — both, as decided: lent by
   default, carried when ticked for a kakel:
   - **Lent keys** (B). The holding kakel (say the Windows desktop,
     usually on) lists keys with **Lend: Off / Ask each time / Without
     asking**. Other kakels' agent socket lists them, and a sign request
     goes over `serve` to the holder. Signs only SSH sign-in data. When
     OpenSSH sends `session-bind@openssh.com`, the question names the
     server: "nas wants to sign in to github.com as git with id_ed25519.
     Allow / Allow for 10 minutes / Refuse." Works only while the holder
     is on.
   - **Carried keys** (C). A chosen private key copied to chosen
     kakels, sealed in each one's secrets vault, never readable on the
     relay. Works with everything else off, but a stolen kakel then
     holds that key.

## Security model

The relay is trusted to stay up, pass bytes, store ciphertext and keep
order. Every kakel checks everything else itself.

- **Stolen relay box.** The thief gets ciphertext, public keys, the
  relay's TLS key and metadata (who is online, when, from where, how
  much). They can't read config, add a device, pose as a kakel or sit
  in a stream (host keys pinned). They can stop service or serve old
  data, which is caught by version numbers and gossiped roster heads.
  Fix: a new relay added to the roster from an admin kakel. With a
  second relay (issue 15), nothing stops meanwhile.
- **Stolen laptop.** Said plainly: until you remove it, its device key
  gives Everything on all your kakels and a shell on every shared
  machine, and it holds a copy of the config. The vault lock does not
  stop that. What protects the device key is the disk's encryption and
  DPAPI or the keyring. The admin key is in the vault, so a locked vault
  means the thief can't change the roster. Fix: remove it from any
  other admin kakel or with the recovery code (issue 11). The relay
  refuses it at once, kakels drop its seats, the data key changes, its
  line leaves your servers, and lent keys stop answering it. Risk left:
  a thief with the vault open who acts before you. The recovery code
  takes the network back.
- **Stolen headless server.** A server device: can't change the roster
  or shared machines, has no Everything on your laptops, and reaches
  only the machines its key was ticked for. Its own machine and port
  records can't turn on agent forwarding or open ports on your laptops.
  It can read shared config, and use a forwarded agent while one of
  your kakels is connected to it (filtered as above). Remove it the
  same way.
- **Leaked share link.** Unchanged: one use, 15 minutes, Allow needed,
  scoped, public relay only. Nothing on the network relay.
- **Intercepted invite.** One use, 15 minutes. A device is added only
  after you approve it, always, comparing the fingerprint the joining
  kakel shows (or `kakel -serve -network-join` prints) with the one on
  the approve dialog. Never approved by itself. (review)
- **Scans.** Of the pinned listener: an open TCP port that closes
  without a byte unless the right server name is sent, and without a
  device certificate fails the handshake. No service name, no
  certificate.
- **Lost relay, no second relay.** Start a new one; add it from an admin
  kakel; the new roster reaches the others over any `serve` connection
  or by Paste roster. Any kakel pushes its local copy to the empty relay
  by itself.

## When home or the relay is down

- Every kakel works from its local copy: machines open, shared ones
  too, with their host keys. Edits queue; the strip says so.
- Kakels on the same LAN reach each other directly (issue 8), even
  with the home internet down.
- With a second relay in the roster, kakels away reach each other
  through it. Without one, a kakel at home can't be reached from
  outside.
- Roster changes (add, remove) wait for a relay. That is one more
  reason for a second relay: removing a stolen laptop while away.
- Share links keep working: they go through picard.
- Direct SSH and Tailscale keep working throughout. Nothing here turns
  them off.

## Migration

- `servers.json` is not changed. Saved machines stay "this kakel only"
  until shared. Creating or joining a network offers a list with ticks:
  "Share these with your kakels?". Joining offers to merge a machine
  that matches a shared one by user, address and port.
- A saved kakel (`Host.Window` with a relay code) whose host key
  matches a roster device is replaced by its device card after one yes,
  keeping its ID references, folder and kept tunnels.
- The public relay list, shares, links, People and `authorized_keys`
  are untouched. Your kakels show in People as "Your kakels", read only.
- `kakel -serve` gains `-enrol <invite>`. `-relay` and `-allow` keep
  working for a kakel not in a network. A kakel's code and token place
  stays until turned off, so older kakels still connect.
- Network membership, keys and the store live in
  `conf.Private()/network/<id>/`. Nothing new goes inside an existing
  setting in `settings.json`.
- A kakel set up for a network refuses to Make Portable its network
  keys; a portable copy joins the network as its own device.
- Tailscale stays installed while trying this.

## The issues

Each is one pull request: the work, a review by an agent that didn't
write it, fixes, CI green on Linux and Windows (`windows.yml` by hand),
merge. gunim changes land in gunim first and are pinned by merge hash.
All UI is gunim widgets and animates: cards grow in and shrink out,
dots and chips fade between states, cards glide between sections.

### 1. The goal as a test (#345)

`e2e/network_test.go`, run with `KAKEL_E2E_NETWORK=1`, each kakel on
its own private Xvfb. A network relay, a laptop, a desktop, a
`kakel -serve`. Create the network on the laptop; enrol the desktop and
the server. Share a machine from the laptop; the desktop sees it. From
the laptop open a shell on the server with forwarding on, run
`ssh-add -l`, see the laptop's key. A port on the server answers on the
desktop's localhost. Kill the relay: the desktop, on the server's LAN,
keeps its shell directly. Share a window with a link through a second,
public relay. Remove the desktop: refused within 5 seconds. Lose the
relay and every admin: recover with the code on a fresh kakel and read
the config back.

Touches `e2e/`, `app/e2e.go` (`network` in `/state`). Accept: runs and
fails at the first missing step. Depends on nothing.

### 2. The network package (#346)

New package `network/`, no networking, no UI: `Roster` (format version,
sign, verify, next version), `Device`, `Invite` (one-time secret,
enrolment key, binding), `Record` (sign the plain record, seal, open,
heads, delete markers, unknown kinds kept), `WrapDataKey`/
`UnwrapDataKey` (`crypto/hpke`, device and recovery box keys),
recovery code (128 bits or more), `Store` (local copy and outbox in
`conf.Private()/network/<id>/`, written with `internal/newfile`). Move
`seal`/`unseal` from `secrets/seal.go` to `internal/` if both use them.

Why first: these rules are the security of the whole thing. Accept:
unit tests for forged versions, versions signed by a removed admin, a
roster going back, records moved between IDs, an old record served
after a newer head, records from a removed device, a record re-sealed
under a new epoch still verifying; a fuzz test on `Verify`. Depends on
nothing.

### 3. The network relay (#347)

`kakel -relay -network-listen :<port>` beside today's `-listen`, in the
same process or alone: TLS 1.3, self-signed key kept in `-dir`, client
certificate required (roster or live invite keys), silent close on a
wrong server name. Doors `control`, `join/<device>`, `accept/<ticket>`,
`roster` (compare and swap), `records` (pull since N, push on base
revision, heads), `enrol` (invite mailbox). Storage `roster.json` and
`records.log` in `-dir`, with size limits. Limits from
`relay/server.go` keyed by device. Prints port and fingerprint. No
`/s/` door, no page, no About on this listener.

Touches `relay/run.go`, new `relay/network.go`,
`relay/networkstore.go`; reuses the splice, knock and ticket code.
Accept: `curl -k` and `openssl s_client` without the right server name
get no byte; with it but no device certificate the handshake fails; a
test client with a roster key reaches `control`; one with a removed key
doesn't. Depends on 2.

### 4. Running the relay (#348)

What the user does on day one, written down and made easy:
`kakel -relay -network-listen :<port> -install` writes the systemd
unit (as `kakel -serve -install` does). USAGE.md covers the router's
port forward, dynamic DNS (or a fixed name), and running it on picard
beside Caddy on its own port. A small `kakel -relay -check <address>`
says from outside whether the port is reachable and pinned right.

Touches `relay/run.go`, `app/serviceunit.go` (or a relay twin),
USAGE.md. Accept: on a fresh Linux box, the commands in USAGE.md bring
up a relay that a kakel on mobile data reaches. Depends on 3.

### 5. Create a network, and add kakels (#349)

- **Create** (Settings › Network, a new tab built like the Sharing
  pane): the relay's address, check its printed fingerprint. Makes the
  first roster, this kakel's keys, the data key and a recovery code
  (shown once, with Copy and "I've saved it"). The admin key goes in
  the vault, made if missing.
- **Add a kakel…**: a one-use invite valid 15 minutes, as a
  `kakel://network?…` link, a QR code and one line of text. It carries
  the relay address and pin (A). An older kakel handed it says it needs
  a newer kakel.
- **Join**: paste the invite (Settings › Network › Join, the launcher,
  `kakel -network-join '<invite>'`), or `kakel -serve -network-join
  '<invite>'` on a server, which prints its fingerprint. The joining
  kakel makes its keys and sends them through the relay's mailbox bound
  to the invite.
- **Approve**, always: the inviting kakel shows "Add desktop-win
  (desktop), SHA256:ab12…? It joined with the invite you made at 14:02.
  Check this matches what desktop-win shows." Approve signs the new
  roster and wraps the data key for it.
- **Recover**: join with the recovery code makes a fresh kakel admin
  and opens the config; a new code is made at once.

Touches `network/`, new `app/network.go`, `app/serveflags.go`,
`app/flags.go`, `relay/kakellink.go`, `secrets/` (a kind "Network admin
key"), `view/settingspane.go`. Accept: create on the laptop, add the
desktop by pasting, add the server over SSH with `-network-join`; all
three show in Your kakels on all three. A reused or late invite is
refused with a sentence saying which. Depends on 3.

### 6. Your kakels reach each other (#350)

- The control socket, kept open, reconnecting with backoff and at once
  on wake (reusing #313's reconnect).
- Connecting to a kakel of yours goes by device ID. The host key must
  match the roster's network host key. The client signs in with its
  device key.
- `serve` lets roster keys in by role, in both places that load keys:
  `servingAllowed` (`app/serving.go:280`) and the headless path
  (`app/serveheadless.go`). People shows them as "Your kakels", read
  only. A server kakel serves Everything on the network without the
  "add a key first" step.
- Roster version and record heads travel in every `serve` handshake;
  a newer roster is handed over.
- Machines pane gets **Your kakels** above the folders: name, icon,
  online dot that fades to away, "last seen 3 h ago", path chip.

Touches `relay/dial.go` (device mode beside `place`), `relay/join.go`,
`serve/server.go`, `serve/authorized.go`, `app/serving.go`,
`app/serveheadless.go`, `app/ownserver.go`, `app/machinepane.go`.
Accept: from the desktop, click the server's card, Open Window: no
code, no fingerprint. Close the laptop for 10 minutes: its dot fades to
away on the desktop, and back on wake. Depends on 5.

### 7. Config sync (#351)

The engine that keeps the local store in step with the relay: pull on
connect and on push, push the outbox, later edit wins, the other to the
Window Log. Refuse and name a relay offering a record older than a head
says. Any kakel pushes its copy to a relay that has lost it. A strip at
the foot of the Machines pane says the state in words ("Synced", "2
changes waiting: the relay can't be reached") and fades between states.

Touches `network/` (`Sync`), `app/network.go`, Machines pane foot.
Accept: unplug the desktop, rename a shared machine on it and change
another on the laptop; plug back in: both stay. Wipe the relay's `-dir`
and restart it: the config is back within a minute with no click.
Depends on 6.

### 8. Direct on the same LAN (#352)

Every network kakel listens for `serve` on its private LAN addresses
only (never on a café's network: only when the address is private and
the network is one this kakel has seen the relay's LAN address on, or
the user marked as home). On Windows the first listen brings the
firewall prompt, so kakel explains it first. The device record carries
those addresses. `Reach.reach` (`remote/window.go:171`) races them,
with a 250 ms head start, against the relay; each runs the SSH
handshake with the roster's host key; the first wins and the others
close. The card's chip says "direct, 1 ms" or "via picard, 15 ms" and
fades when it changes. On a relay path, file copies get their own
stream so they don't queue behind typing.

Touches `remote/window.go`, `app/dialas.go`, `serve/` listener,
`remote/files.go` caller, machine card. Accept: at home, a 2 GB copy
runs at LAN speed and the chip says direct. Pull the router's WAN
cable: the copy keeps going. At a café the chip says via the relay and
no port is open there. Depends on 7.

### 9. Shared machines (#353)

Network machines in `remote.Book` beside `servers.json`'s, stored only
in the network store, with their folder and profile links. The gear
menu's Share / Keep on this kakel only, with the new random ID and
every reference moved in one step. Host key records, so a key learned
on one kakel is known on all and a changed key fails everywhere. `Via`
on a shared machine may name a shared machine or one of your kakels,
never a this-kakel-only one. The migration list at create and join.

Touches `remote/book.go`, `remote/hostkey.go`, `app/machines.go`,
`app/machinefolder.go`, `machines/registry.go`, `network/`. Accept:
share picard from the laptop; on the desktop it appears in the same
folder, opens with no host key question, and a profile made on the
laptop is in its menu. An older kakel opening the laptop's
`servers.json` and `settings.json` still reads both. Depends on 7.

### 10. Machines of one kakel (#354)

A kakel's **Show to your kakels** writes a device-machine record only
it may write. Elsewhere the machine is listed under its card, faint
while away, and opened through it with SSH end to end from the kakel
using it. IDs use `machines.FarID`.

Touches `network/`, `app/servers.go`, `app/joinedmachines.go`,
`app/dialas.go`. Accept: on the server, save `nas.lan` and tick Show;
on the laptop at a café, open a terminal on it under the server's card.
Depends on 7.

### 11. Remove a kakel, and replace keys (#355)

- **Remove from network…** on a card, vault unlocked: a new roster
  without it; the relay drops its sockets and refuses it from then on;
  every kakel ends its seats; a new data key, records sealed again and
  wrapped for the kakels left; its own machines go grey with Delete or
  Take over; its lent keys stop. The dialog says plainly what it may
  already have read and reached. Removing the last admin needs the
  recovery code.
- **Replace this kakel's keys** and **Replace the relay certificate**:
  new keys signed into the roster, old ones refused after.

Touches `network/`, `relay/network.go`, `serve/server.go`,
`app/network.go`. Accept: remove the desktop from the laptop; within
5 seconds the desktop says "This kakel was removed from Home", its
pane on the server ends, its next request is refused, and a change made
after can't be opened from its copy. Replace the relay certificate:
every kakel follows without a question. Depends on 6, 7.

### 12. Keys: public keys on your servers, and your agent following you (#356)

- The managed `authorized_keys` block (layer 2): admin device keys and
  listed public keys, server keys per machine by tick, written when the
  roster or list changes, the Windows administrators file. Device key
  first in `remote/auth.go` on shared machines.
- Agent forwarding over `serve` with the stable socket and the filter
  (layer 3). `ForwardAgent` on kakel cards, set per kakel. With no
  laptop connected the socket answers "no keys". Named pipe on Windows
  kakels.

Touches `remote/auth.go`, `remote/files.go`, `remote/conn.go`,
`serve/client.go`, `serve/server.go`, `hold/` (environment for new
shells), new `app/networkkeys.go`. Accept: enrol a new kakel; within a
minute it signs in to picard with no key copied by hand; remove it and
its line is gone. With forwarding on, `ssh -T git@github.com` in a held
shell on the server signs with the laptop's key; close the laptop and
it says no key; open it and the same shell works again. A process on
the server asking the forwarded agent to sign a vault challenge is
refused. Depends on 9, 11.

### 13. Keys while no laptop is open (#357)

Both, as decided: lent by default, carried when ticked. Lent:
the holder's Lend switch, a `lent-key` record, an `agent@kakel` channel
over `serve`, the question naming the server, ringing like
`app/askring.go`. Carried: a chosen key sealed into chosen kakels'
vaults over an end-to-end `serve` session, listed per kakel, removed
when the kakel is removed.

Touches `network/`, `serve/wire.go`, `serve/host.go`, `remote/auth.go`,
`secrets/`, `hold/`. Accept: with every laptop closed, `ssh -T
git@github.com` in a shell on the server works both ways: lent, the
desktop asks, naming github.com; with the key carried to the server, it
just works. Removing the server removes its carried key from the list
and says the key should be replaced. Depends on
12.

### 14. Ports of your kakels (T3 Code) (#358)

A kakel offers named ports in a `ports` record ("T3 Code →
127.0.0.1:3773"). On each other kakel you turn one on by hand, and
choose whether it opens at start (headless included): it listens on
`127.0.0.1:<port>` and carries each connection over `serve`
(`tcp@gridterm`). The choice is kept in the network store per kakel,
not as a new field in `SavedTunnel`. A SOCKS port through a kakel
reaches anything on its LAN. `kakel -relay-pipe <name>` takes a saved
kakel's name, so `~/.ssh/config` needs no secret (A).

Touches `network/`, `tunnel/`, `remote/tunnel.go`, `serve/scope.go`,
`app/tunnels.go`, `relay/pipe.go`, `main.go`. Accept: T3 Code on the
server, port offered; turned on once on the Windows desktop; T3 Code
there links to `localhost:3773` with Tailscale stopped; restart both,
and the port comes back without a click. Depends on 7.

### 15. A second relay (#359)

The roster lists relays in order; every kakel keeps a control socket on
each and pushes config to each; joins try them in order. Settings ›
Network shows each relay's state.

Touches `network/`, `relay/dial.go`, `app/network.go`. Accept: stop
the home relay; within a minute the laptop away reaches the server
through picard, and removing a kakel still works. Depends on 7.

### 16. Share links beside the network, moving in, and words (#360)

A kakel's link shares register on the public relay as now. The Sharing
pane's relay list shows the network relay as "Home (your kakels
only)", not offered for links. The migration offers (saved kakels to
device cards after one yes, matched by the roster). FEATURES.md,
USAGE.md ("Your kakel network"), WORDING.md, CHANGELOG.md.

Touches `app/shares.go`, `settings/sharing.go`, `app/ownserver.go`,
docs. Accept: share a server kakel's window with a link; a phone on
mobile data opens it and types while the laptop's network machines keep
working. The user's real laptop, with today's settings, joins: its
saved headless kakels move to device cards after one yes, keeping
names, folders and kept tunnels. A portable copy and an installed
kakel on one machine join as two devices. Depends on 6, 9.

## Order

1 and 2 side by side, then 3 → 4 and 3 → 5 → 6 → 7. After 7: 8, 9,
10, 11, 14 and 15 in parallel. Then 12 → 13, and 16 last. You can stop
using Tailscale for kakel after 8 and 9, and for T3 Code after 14.

## Left out

- UDP, WireGuard, QUIC, virtual network adapters, IP addresses for
  machines, MagicDNS.
- Hole punching between sites. Direct is LAN only.
- Replacing Tailscale for phones, RDP, the exit node or family devices.
- Several people in one network. One person, many devices. Others use
  share links.
- Phones and browsers as devices. They stay guests on share links.
- Syncing themes, shortcuts and layouts. The store can take more record
  kinds later.
- Windows as a holder for headless shells (`hold/` is Linux and macOS).
- A web admin page on the relay.
- Signed requests on the public HTTPS listener, for networks that
  inspect TLS. Added only if the user meets one.

## Decisions (user, 2026-12-12)

1. **Keys while every laptop is closed: both.** Lent keys by default
   (one kakel holds them and signs on request, asking and naming the
   server). A key is carried into a kakel's vault only when ticked for
   that kakel. Issue 13 builds both.
2. **Relay: home first, picard second.** Issue 4 covers both set-ups,
   and issue 15 (a second relay) is part of the plan, not optional.
3. **Admin key in the vault.** Creating a network makes a vault if there
   is none; adding or removing a kakel asks to unlock it.

## What the review changed

An independent review checked the merged plan against the code. Taken:

- Portable copies carry `serve_host_key`, so the roster pins a new
  network host key instead.
- Network membership in `conf.Private()`, nothing new inside existing
  settings (`settings.json` refuses unknown fields there, and roams).
- New verbs `-network-join`, `kakel://network`, `-network-listen`.
- The racing dialer goes in `Reach.reach`, not `Through`.
- A stolen laptop's reach said plainly; device key sealed by DPAPI or
  the keyring.
- Server kakels' keys go on a machine only when ticked.
- The forwarded agent is filtered (it could sign the vault's
  challenge).
- Invites always need approval; no self-approval.
- Recovery opens the config too; the code is 128 bits and replaced.
- Writers sign record heads, so the relay can't serve one old record.
- Forward agent and open-at-start are never taken from records.
- Rosters handed over `serve` and by Paste, for a lost relay.
- Key and certificate replacement added.
- LAN listener on private networks only, with the Windows firewall
  prompt explained.
- Running the relay is its own issue.
- Cut: the signed door, field-by-field merge, the random kept port, the
  Restore button.
- Issue order fixed: ports and LAN need config sync first.
