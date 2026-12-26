# Phones on your network: WireGuard in kakel's relays

Drafted 2026-12-13 against kakel main 8e5e048f. A proposed milestone,
"Phones on your network". It merges three plans written from different
angles: A (a phone as a full member), B (smallest design, then attacked
for security) and C (the user's day, and kakel for Android later). Each
section says which plan an idea came from, so the reasons can be traced.
Claims about today's code were checked on main and name their file.

The mockups drawn before the plans are in `review/phones-mockups/`.
"Mockup changes" below says what changes in each.

## The goal

Open T3 Code on the Android phone, at home or on mobile data, with
Tailscale off. The phone runs the stock WireGuard app and nothing else
from kakel. kakel's two network relays, Home and picard, end the tunnel
and carry each connection to the kakel offering the service. Adding,
re-showing and removing a phone happens in kakel's Settings › Network.

**Done when** `TestPhones` (issue 2) passes through both relays, and the
user has run this day by hand on their own phone and machines:

1. **Once, on the relays.** Home's relay and picard's relay run with
   `-wireguard-listen :51820`. The home router forwards UDP 51820 to the
   home relay's box. picard lets UDP 51820 in: the agent opens it in
   picard's own firewall (ufw), and the user opens it in the VPS
   provider's firewall panel, if the provider has one.
2. **On the laptop**, Settings › Network › Relays shows "runs
   WireGuard · not in the network yet" on Home and picard: **Add to the
   network** (asks to unlock) writes both relays' WireGuard keys, ports
   and hosts into the roster in their own version, before any address
   or phone. Then Phone addresses: **Add an address** → T3 Code on
   desktop. kakel picks `10.98.99.2:80`, carried by Home only (the line
   "New addresses are carried by Home" names it). Tick **picard** too on that row: the row shows picard's
   warning (decision 10) and saves. Again for T3 Code on nas:
   `10.98.99.3:80`, left at Home only. On nas, which runs
   `kakel -serve -offer-port 'SSH=127.0.0.1:22'`, add its SSH:
   `10.98.99.4:22`, and tick picard (SSH signs in end to end). Each
   change asks to unlock the vault once.
3. **Add a phone…**, name "pixel". The page says "Home answers on UDP
   51820 from outside (picard tried it)" and "picard answers on UDP
   51820". A second line for Home says whether it also answers from this
   Wi-Fi (the router looping back, "hairpin"). If the roster names Home
   by an address that isn't public (`192.168.x.x`, a Tailscale `100.x`,
   `nas.local`), **Add to the network** in step 2 already asked for
   Home's public name or address, because such an address is dead on
   mobile data. Code 1 shows. In WireGuard: + › Scan from QR code, name it
   **home**, turn it on. kakel ticks "pixel reached Home" and slides to
   code 2 by itself. Scan it, name it **picard**. Code 3 is a link,
   `http://10.98.99.1`, for the phone's camera.
4. **On mobile data, Tailscale off**, "home" on: the start page at
   `http://10.98.99.1` lists T3 Code on desktop, T3 Code on nas and SSH
   on nas, each with a green dot. Tap T3 Code on desktop: it loads, a
   prompt sent from the phone runs, and its answer streams in. Add it to
   the home screen. In Termux, `ssh <user>@10.98.99.4` reaches nas's
   sshd.
5. **On home Wi-Fi**, "home" on: T3 Code on desktop loads. If the
   hairpin line in step 3 said Home doesn't answer from this Wi-Fi, turn
   on **picard** instead: it loads, and the add page told you so.
6. **Home gone.** Stop the home relay (`systemctl --user stop
   kakel-relay` on its box). In WireGuard, turn on **picard**. The same
   home-screen icon opens the same T3 Code at the same address.
   `http://10.98.99.3` (T3 Code on nas, Home only) shows a short page:
   picard doesn't carry this address; turn on home.
7. **A kakel away.** Turn home back on. Stop nas's kakel.
   `http://10.98.99.3` shows a short page: the service can't be reached
   because its kakel isn't on this relay now, last seen at a time. Not a
   spinning tab. `ssh` to `10.98.99.4` fails at once.
8. **Status.** On the laptop, pixel's row says "through Home ·
   handshake 10 s ago".
9. **Remove.** ⋯ › **Remove from network…** on pixel. Within 5 seconds
   the open T3 Code tab stops, and neither tunnel answers again.
10. Tailscale stays off on every machine throughout.

## The short version

- **A phone is its own roster entry, not a device.** The signed roster
  gets a `phones` list and a `phoneAddrs` map. The relay reads them to
  route but can't change them, because only an admin key signs a roster.
  Phone names stay in a sealed record the relay can't read. (B, C)
- **One WireGuard key per phone, used on both tunnels.** Every relay
  with a WireGuard key in the roster takes every phone. The kakel that
  adds the phone keeps the private key sealed in its own vault, so
  ⋯ › **Show the codes again** works after an unlock. Never on the
  clipboard, never in a file. (C)
- **Each address says which relays may carry it.** New addresses are
  carried by Home only; ticking picard is a choice with a warning. Both
  the relay and the offering kakel check it. (the user's decision)
- **Each network relay runs WireGuard in its own process**, in user
  space: wireguard-go plus gVisor's network stack in memory. No root, no
  network adapter, one UDP port. (all three; B measured it)
- **Each phone TCP connection becomes one knock** on the offering
  kakel's control socket, as kakel-to-kakel joins do today. The kakel
  checks the signed map itself before it dials anything. (all three)
- **Services live at `10.98.99.x`, one address each, plain http on port
  80.** Port 443 stays free for HTTPS later. Phones get their own
  addresses in `10.98.98.0/24`. Only `10.98.99.0/24` goes through the
  tunnel. (A)
- **SSH is an ordinary offered port** to `127.0.0.1:22`. A kakel's SSH
  is reachable only if that kakel offers it itself. (B)
- **The relay serves a start page** at `http://10.98.99.1`, and a short
  page when a service's kakel is away. (C)
- **Names like `t3.desktop.kakel` are optional and off.** With names on,
  the relay sees every name the phone looks up. (all three)
- **Said plainly, in the plan and in the add page:** a relay can read
  what goes through its tunnel, and a compromised picard can make up
  phone connections to the addresses it carries, and so drive T3 Code
  on your kakels if you let picard carry T3 Code. (B)

## What exists today

Read from main at 8e5e048f:

- **The roster** (`network/roster.go`). `Roster` holds `Devices`,
  `Admins`, `RecoveryKey`, `RecoveryBoxKey`, `Epoch`, `KeyCheck`,
  `Relays`. `Roster`, `Device` and `Relay` each embed `Unknown
  jsontext.Value` (`json:",embed"`). `Next()` clones `Unknown`, so a
  field a newer kakel wrote is kept and signed on by an older one
  (comment on `Format`, line 16). `TestUnknownRosterFieldsAreCarried`
  (`network/roster_test.go:263`) proves it for a top-level field, a
  device field and a relay field. A signed roster is at most 1 MiB
  (`maxSigned`, `network/ids.go:18`).
- **A device needs real keys.** `Device.check` (`network/roster.go:595`)
  refuses a device without a 32-byte `DeviceKey`, `HostKey` and
  `BoxKey`, and its ID must be `DeviceID(DeviceKey)`. Every older kakel
  runs it on every device, so a phone in `Devices` would need made-up
  keys. Roles are `admin` and `server`; `check()` takes any role of 1–64
  bytes (`network/roster.go:602`), so a role it doesn't know verifies.
- **Every roster device opens the relay's TLS doors.**
  `NetworkServer.whoLocked` (`relay/network.go:497`, the lookup at
  line 507) looks the caller up with `DeviceByKey`, whatever its role.
- **The data key is wrapped for every device's box key**
  (`WrapForAll`, `network/datakey.go:157`), whatever its role. A phone in
  `Devices` with a box key would be handed the shared config.
- **A relay may be named by a private address.** `relay/networklan.go`
  treats a relay reached at a private address as on the LAN, and
  nothing stops the roster's `Relay.Address` being `192.168.1.5:7443`.
- **Records.** Sealed with the data key; the relay can't read them. An
  unknown kind sealed by an admin passes `CheckSealed`
  (`network/record.go`, the `default` case).
- **Knocks.** `serveJoin` (`relay/network.go:840`) finds the target's
  control socket and calls `splice.ask` (`relay/server.go:478`), which
  writes a line `knock{Ticket, From}`. At most `mostWaiting = 8`
  (`relay/server.go:42`) may wait per kakel; `answerWithin` is 20 s
  (`relay/server.go:58`). The kakel brings a stream to
  `accept/<ticket>` (`NetworkClient.Accept`, `relay/netclient.go:308`)
  or turns it away (`Refuse`, line 321).
- **An older kakel hands every knock to serve.** `NetStay`
  (`relay/netstay.go:121`) calls its one `Knock` callback for any line
  with a `knock` field, and `app/netreach.go:390` passes it to
  `a.net.door.Knocked`, which feeds serve's SSH listener.
- **Ports** (#358, `netmember/ports.go`). A kakel offers named ports,
  `Port{Name, Addr, SOCKS}`, at most `MostPorts = 32`, names unique.
  `app.portTo` (`app/ports.go:610`) lets in only roster kakels
  (`portLetsIn`, `Member.LetsIn`), only to a port it offers, at the
  address it offers. `NetDoor.Open` (`relay/netstay.go:167`) is false
  while Everything is off, and then knocks are refused.
- **The relay's network files build only for real systems**: each of
  `relay/network.go`, `relay/netclient.go`, `relay/netstay.go`,
  `relay/server.go`, `relay/run.go` carries `//go:build !js`. The web
  client is built from `./webclient` with `GOOS=js GOARCH=wasm`
  (`internal/clientbuild/clientbuild.go:126`).
- **Relays have no names of their own.** The first is shown under the
  network's name ("Home"), the others by address (`app/e2e.go:556`).
- **The admin key lives in the vault** as an item (`netAdminKey`,
  `app/netremove.go:183`); every roster change asks to unlock it.
- **No WireGuard or gVisor in `go.mod`.** `golang.org/x/net` is there
  (indirect), which holds `dns/dnsmessage`.
- **The goal-test harness**: `e2e/network_test.go`, `TestYourNetwork`,
  steps with `d.step`, relays from `d.startRelay` and `d.addPicard`.
- **QR codes**: gunim's `widget.QRCode`, used by the invite page in
  `view/networktab.go`. gunim has `icon.MonitorSmartphone`; a plain
  phone icon may need adding.

## Decisions

### Fixed by the user

1. **WireGuard on both relays**, Home and picard. Two tunnels on the
   phone. The phone turns picard on when home can't be reached; Android
   runs one VPN at a time, and the stock app can't switch by itself.
2. **What a phone reaches is a choice.** SSH is optional.
3. **Plain http first.** HTTPS later, and nothing here blocks it.
4. **A clean path for a future "kakel for Android" app.**
5. **picard keeps ending the tunnel, and each address says which relays
   may carry it** (review round, 2026-12-14). The add-phone page warns
   plainly about picard. Each phone address has a list of relays allowed
   to carry it, such as SSH through picard yes, T3 Code Home only.
   **New addresses are carried by Home only**: the safer default, since
   ticking picard is then a choice made beside its warning. The default
   is saved by relay key and named in the UI, not taken from the
   roster's relay order (recheck, below). The relay refuses an address it may not carry, and the
   offering kakel checks it again (check 2), so a compromised picard
   can't reach a Home-only address. Design under "Roster" and "The
   kakel's checks".

### Where the plans differed, and what this plan takes

1. **Phones live in their own roster list, `Roster.Phones`** (B, C), not
   in `Devices` (A). A phone with the stock app holds no device, host or
   box key. A's made-up keys would be keys nobody holds, would open the
   relay's TLS doors (`whoLocked`) and would get the data key wrapped
   for them. A separate list needs none of that, and no loop over
   `Devices` has to learn to skip phones.

   **How older kakels behave**, checked against `network/roster.go`:
   - An older kakel or relay reads a roster with `phones`, `phoneAddrs`,
     `phoneNames` and a relay's `wireguard`. JSON it doesn't know lands
     in `Roster.Unknown` and `Relay.Unknown`. Its `check()` never looks
     inside, so it verifies the roster as today.
   - When an older admin kakel signs the next version, `Next()` clones
     `Unknown`, so it signs the phone fields on untouched.
   - It can't add, change or remove a phone, and shows no phones.
   - When it removes a kakel, `Drop` leaves map entries naming that
     kakel. New kakels must accept those dangling entries (decision 3).
   - When it removes a kakel, it doesn't offer new keys for the phones
     that kakel kept (`keptBy`). Those phones keep working; their codes
     can't be shown again until an admin kakel of this milestone gives
     each a new key ("Keys" below).
   - It never opens its control socket with `phones=1`, so the relay
     never knocks it for a phone (decision 4). A service on it gets the
     "too old" page.
   - An older relay keeps and serves the fields, and runs no WireGuard:
     the add page says that relay needs updating.
   - One trap: `decodeStrict` (`network/strict.go`) refuses a JSON
     member that matches a known field in another case. The new names
     must not be case variants of existing ones. `phones`, `phoneAddrs`,
     `phoneNames`, `wireguard` are not.

2. **One WireGuard key per phone, used on both tunnels** (A, C), not one
   per tunnel (B). One phone is one key and one status line. **Every
   relay with a WireGuard key in the roster takes every phone** (review
   round): a phone holds no list of relays, so adding a relay or
   skipping a tunnel at setup needs no roster change for the phone.
   Which relay carries what is said per address (fixed decision 5). **The kakel
   that adds the phone keeps that private key sealed in its own vault**
   (C), so ⋯ › **Show the codes again** works after an unlock: for a
   tunnel skipped at setup, a reinstalled WireGuard app, or turning
   names on. A stolen, unlocked laptop already reaches everything the
   phone reaches, so this adds little. **No clipboard copy, no "Copy as
   a file"** (B, C): both leave the key on disk or in Windows clipboard
   history. **No device key for the phone now** (B): the phone gets a
   random, stable ID. A later kakel for Android enrols as a real device
   with role `phone`, and an admin links it to the phone entry, which
   keeps its name and addresses. **No device key derived from the
   WireGuard key** (C's idea is dropped): it would tie two keys with
   different jobs and lifetimes together, and the app can make its own.

3. **The address map is in the signed roster** (all three). The relay
   reads it to route and can't forge it; each kakel checks it again
   before it carries anything. Phone display names go in a sealed
   record of a new kind, `phone` (B). **Map edits need the admin key**,
   so each asks to unlock the vault, and the UI says so on the button
   ("Add an address… · asks to unlock"). **A map entry naming a removed
   device is allowed and ignored** (B): an older admin kakel's `Drop`
   leaves such entries, and refusing them would lock new kakels out of
   the network. The UI shows them grey with Delete. **The same holds for
   anything a later kakel may write differently** (review round): an
   address out of today's range, a count over today's limit, port 443, a
   phone without a WireGuard key (a future Android app's entry). Readers
   skip an entry they don't understand. `check()` refuses only what must
   be unique for safety. Limits are kept where entries are made: the UI
   and the `netmember` calls.

4. **Relay → kakel: reuse the knock** (all three). Each phone TCP
   connection is one knock carrying the phone's ID and the address it
   asked for; the kakel then dials the port as `portTo` does. **Only
   kakels whose control socket said `phones=1` get phone knocks** (C),
   because an older kakel would hand the bytes to serve. **The kakel
   runs its own five checks** (B, below). **Phone knocks get their own
   waiting allowance of 64 per kakel** beside `mostWaiting = 8` (B): a
   browser opens up to 6 connections per host at once, and two tabs
   would fill today's 8.

5. **Addresses** (A). Services in `10.98.99.0/24`, `.1` the relay's own
   (start page, DNS), services from `.2`. **One address per service**,
   plain http on **port 80**; port 443 on each address is left free for
   HTTPS later. **Phones' own addresses come from `10.98.98.0/24`**, so
   the two never collide as both grow. The phone's `AllowedIPs` is
   `10.98.99.0/24` only: the rest of its traffic goes out as before.
   Both ranges are constants in this milestone; moving them later is a
   roster field and a re-scan.

6. **SSH is an ordinary offered port** to `127.0.0.1:22` (B), which the
   kakel must offer itself: Settings › Network › Ports this kakel offers
   › **Offer this computer's SSH**, or `-offer-port
   'SSH=127.0.0.1:22'` on a headless kakel. That kakel-side offer is the
   choice the user asked for: a stolen admin laptop can map an offered
   port, but can't make nas offer SSH. sshd does its own sign-in end to
   end, so SSH is safe even through picard. **Map entries apply to every
   phone**; no per-phone choices this milestone (B, C). Which relays
   carry an entry is set per entry (fixed decision 5).

7. **Names optional and off by default** (all three). With names on,
   the phone's config says `DNS = 10.98.99.1`, and Android then sends
   **every** lookup through the relay while the tunnel is on. So the
   relay sees every name the phone looks up, and if the relay dies the
   phone can look up nothing until the tunnel is turned off. The switch
   says both. Addresses always work.

8. **The relay serves a start page and an offline page** (C). The start
   page at `http://10.98.99.1` lists the mapped services, each with a
   dot that is green while its kakel is on this relay. On port 80 of a
   mapped address whose kakel is away or refuses, the relay answers a
   short page saying which. Any other port gets an instant refusal (a
   TCP reset), so a client fails in a second, not a minute.

9. **Setup shows one code at a time** (C), moving on by itself when the
   relay sees the phone's first handshake, with a **Next** button for
   someone ahead of kakel. Before any code, kakel tests each relay's UDP
   port twice (C's `wgtest` door, plus the review round's outside
   probe): **from outside**, by asking another relay (picard) to
   handshake with it, so "answers" means the phone on mobile data will
   get in; and **from where the kakel is**, which at home tells whether
   the router loops back (hairpin). With one relay only, the outside
   line says to try on mobile data. Two codes side by side
   (mockup b2) let a camera take the wrong one and give no feedback.
   Mockup changes are listed below.

10. **Security, said plainly.** A compromised picard can read the
    phone's traffic **and** make up phone connections to any address it
    carries, so with T3 Code ticked for picard it can drive T3 Code on a
    kakel (B). Today's kakel ports don't have this risk, because SSH
    runs end to end. The picard tunnel stays (the user's choice), its
    code comes with that warning, and ticking picard on an address shows
    it again.

11. **Issue 1 is a spike and checks** before anything is built: gVisor
    in the real kakel binary, the web client not pulling it in, and
    checks only the user can run on their phone and router.

12. **`TestPhones`** (issue 2): a Go WireGuard client reads the exact
    text in each QR code and stands in for the phone, through each
    relay, plus the failure cases.

### Smaller choices made here

- **`MTU = 1280`** in the phone's config (review round). Mobile
  networks and some home links carry less than WireGuard's usual 1420;
  1280 is the smallest IPv6 allows and works everywhere. Issue 1's check
  B downloads 5 MB over mobile data to test it.
- **`PersistentKeepalive = 25`** in the phone's config (A). T3 Code
  streams output to a phone that may send nothing for minutes, and
  mobile networks forget a UDP mapping in well under that. B and C left
  it out to save battery; issue 1's checklist measures whether idle
  output still arrives.
- **No WireGuard preshared key** (B). It would have to be secret from
  the relay, but the relay ends the tunnel anyway. It adds nothing here.
- **No expiry on a code** (A, C). The code is the phone's key, not an
  invite; there is nothing to run out. A phone never seen says "never
  connected" until removed.
- **Phone streams follow today's ports rule**: a kakel carries them only
  while Everything is on (B, C).
- **SOCKS ports can't be mapped** (A, B, C). A SOCKS port reaches
  anything the kakel reaches, so mapped for phones it would hand a
  relay the home LAN.
- **The relay reaches nothing else.** No routing: nothing between
  phones, to the relay's host, its LAN or the internet, apart from DNS
  lookups the relay makes itself with names on. No IPv6 in the tunnel.

## Design

### Roster (`network/phones.go`, `network/roster.go`)

All new fields are optional, so a roster without phones encodes byte
for byte as today.

```go
type Relay struct {
    Address string
    Pin     []byte
    // WireGuard is set in its own roster version as soon as an admin
    // kakel sees the relay's wireguard door answer, before any probe,
    // address or phone needs it. A tunnel names the relay by this key,
    // not by Pin: replacing the relay's certificate must not orphan
    // every phone (B).
    WireGuard *RelayWG `json:"wireguard,omitempty"`
    Unknown   jsontext.Value `json:",embed"`
}

type RelayWG struct {
    Key  []byte `json:"key"`  // the relay's WireGuard public key, 32 bytes
    Port int    `json:"port"` // its UDP port, as 51820
    // Host is the endpoint host the phone dials, when Address's host
    // is private (192.168.x.x) and so dead on mobile data. Empty means
    // Address's host.
    Host    string         `json:"host,omitempty"`
    Unknown jsontext.Value `json:",embed"`
}

type Roster struct {
    // ... as today ...
    Phones     []Phone     `json:"phones,omitempty"`
    PhoneAddrs []PhoneAddr `json:"phoneAddrs,omitempty"`
    // PhoneNames turns on DNS at 10.98.99.1 in the tunnel.
    PhoneNames bool `json:"phoneNames,omitempty"`
}

// Phone is a phone with the stock WireGuard app. Not a device: it
// holds no device, host or box key, and opens no TLS door.
type Phone struct {
    ID        string     `json:"id"`        // NewID(), stable for the phone's life
    WireGuard []byte     `json:"wireguard"` // X25519 public key, 32 bytes
    Addr      netip.Addr `json:"addr"`      // its own address, in 10.98.98.0/24
    Unknown   jsontext.Value `json:",embed"`
}

// PhoneAddr is one address the phones open, and where it goes.
type PhoneAddr struct {
    Addr   netip.AddrPort `json:"addr"`           // 10.98.99.2:80
    Device string         `json:"device"`         // the offering kakel's device ID
    Port   string         `json:"port"`           // the offered port's name, as "T3 Code"
    Name   string         `json:"name,omitempty"` // t3.desktop.kakel
    // Via are the WireGuard keys of the relays allowed to carry this
    // address. Empty carries it nowhere. A new entry gets the saved
    // default carriers (Home's key), named in the UI.
    Via     [][]byte       `json:"via"`
    Unknown jsontext.Value `json:",embed"`
}
```

A phone holds no list of relays: every relay with a `WireGuard` key in
the roster takes every phone (decision 2). An address names its relays
by WireGuard key, as a tunnel does, so replacing a relay's certificate
changes nothing here.

**`check()` refuses only what must be unique for safety**, because every
rule in `check()` binds every later kakel, and a rule that a later kakel
breaks on purpose would lock this milestone's kakels out of the network:

- Phone IDs are unique, and no phone ID or its `IDPrefix` equals a
  device's: one ID is one member.
- WireGuard keys are unique among phones and relays: a key is one peer.
- Phone `Addr`s are unique: WireGuard's allowed IPs prove which phone is
  calling only if no two share one.
- Map `Addr`s are unique: one service per address.
- Both are compared in one form: `Unmap()`ed and with the zone dropped
  (`WithZone("")`), so `10.98.99.2` and `::ffff:10.98.99.2` or
  `10.98.99.2%eth0` count as the same address. JSON can carry all three.

**Everything else is "readers skip an entry they don't understand"**,
as with dangling entries. A reader (the relay, the kakel, the UI)
ignores a phone whose key isn't 32 bytes or is missing (a later Android
app's entry may hold none), whose `Addr` isn't plain IPv4 (`Is4()`: not
an IPv4-mapped IPv6 form, no zone) or is outside `10.98.98.1`–`.254`;
a map entry whose `Addr.Addr()` isn't plain IPv4 in the same sense, is
outside `10.98.99.2`–`.254`, on port 0, 53 or 443, with a `Port` name of
0 or over 64 bytes, a `Name` that isn't lower-case DNS labels ending in
`.kakel` (at most 253 bytes), or a name used twice (both entries lose
their name, not their address); a relay `WireGuard.Port` outside
1–65535. **A `Via` key is read on its own**: a key that isn't 32 bytes
or that no relay in the roster has is ignored, and the entry stays live
with its other keys. An entry left with no key a relay has is carried
nowhere, which is what an empty `Via` means anyway. Over 64 phones or 128 map
entries, readers take the first 64 and 128. The UI greys a skipped
entry and offers Delete.

**Limits are kept where entries are made**: `netmember`'s `AddPhone` and
`SetPhoneAddrs` and the UI refuse an address out of range, port 443 or
53, a bad name, and a 65th phone or a 129th address, with a sentence
saying why. `SetPhoneAddrs` takes `Via` as the caller gives it; it holds
no "first relay" rule of its own. It also refuses an entry whose `Via`
names no relay with a `WireGuard` key in the roster: "Home doesn't run
WireGuard yet, so no phone could reach this address. Start Home's relay
with -wireguard-listen, then add the address." (When Home runs
WireGuard but its key isn't in the roster yet, the UI first signs the
version that adds it, in the same unlock, and then the address.)

**The default carriers** for new rows are saved by relay key in a
sealed shared record of a new kind, `phoneSettings` (`{"via":
[<keys>]}`, admin-written; older kakels pass it through like `phone`).
It is set to Home's key the first time an address is added, and changed
under Phone addresses ("New addresses are carried by Home · Change…").
Reordering, removing or re-adding relays never changes it silently. If
a saved relay leaves the roster, the line says so, and a new row starts
with nothing ticked and can't be saved until a relay is ticked.

- **Dangling is allowed**: a map entry naming a device not in the
  roster (the entry is dead), or a `Via` key no relay has (that key is
  ignored, the entry is not). Both are well formed.
- `Next()` deep-copies the new slices. No format bump, no new signing
  domain: older kakels must keep taking these rosters.
- Removing a phone or changing the map starts **no new epoch**: a phone
  never holds the data key.

Phone names go in a sealed shared record of a new kind, `phone`
(`network/record.go`, `KindPhone`), written by an admin: `{"phone":
"<id>", "name": "pixel", "keptBy": "<device ID>"}`. `keptBy` names the
kakel whose vault holds the key, so another admin kakel can say "pixel's
codes are on laptop". Older kakels pass the unknown kind through
(`CheckSealed`, admin sealer).

**Who may edit:** admin devices only, since only admin keys sign the
roster. Server kakels show phones read-only. The relay changes nothing.

**What the relay reads, and what stays sealed:**

| The relay reads (signed roster) | Sealed (records) |
|---|---|
| relays' WireGuard keys and ports | phone names ("pixel") |
| phone IDs, phone addresses, WireGuard public keys | kakel names ("desktop") |
| the map: address, device ID, port name, DNS name, relays allowed | port addresses (`127.0.0.1:3773`) |
| whether names are on | which kakel holds a phone's key |

Port names ("T3 Code") and DNS names (`t3.desktop.kakel`) tell the relay
what runs where. It carries that traffic anyway. A DNS name is optional
per entry, and the UI fills it only when names are on.

### Keys

- **The phone's key** is made on the admin kakel in Add a phone
  (`crypto/ecdh.X25519().GenerateKey`, standard library). The private
  half goes into the vault as an item named after the phone ID, and
  into the QR codes. It is never written outside the vault: not to a
  file, the log, a record or the clipboard. A vault export (`secrets`
  `Everything`) carries it, as it carries the admin key; USAGE.md says
  so.
- **The relay's key** is made the first time the relay runs with
  `-wireguard-listen`, kept in `wireguard_key` (0600) in its `-dir`,
  beside its TLS key. It survives **Replace the relay certificate**
  (`netmember/replace.go`). Losing the file means every phone re-scans,
  so USAGE.md says to back it up. A new door `wireguard` (GET, admin
  devices only) on the pinned TLS listener answers `{key, port}`. An
  admin kakel writes them into the roster's `Relay.WireGuard` (with
  `Host`, when the relay's address isn't public) **in a roster version of
  their own, before anything needs them**: from the Relays section
  ("runs WireGuard · not in the network yet" → **Add to the network**,
  asks to unlock), and as step 0 of Add a phone and of Add an address,
  in the unlock those already ask for. Only then can `wgprobe` target
  the relay and a `PhoneAddr.Via` name it.
- **This relay's WireGuard key changed** (Relays section ⋯, admin, asks
  to unlock): for a relay whose `wireguard_key` was lost or replaced.
  kakel reads the new key from the relay's `wireguard` door and, in one
  roster version, swaps `Relay.WireGuard.Key` and the same key in every
  map entry's `Via`. Then it says which codes to scan again: "Each phone
  needs its picard code again: pixel (codes on laptop), tablet (codes
  on desktop)." Home's tunnel is untouched.
- **Show the codes again** (⋯ on the phone's row, only on the kakel in
  `keptBy`): unlock, then the same add page with the same key, without
  signing a new roster. Since every relay with a WireGuard key takes
  every phone, a tunnel skipped at setup just shows its code. A relay
  that had no WireGuard key when the phone was added gets one first: one
  roster version adding that relay's `WireGuard`, then the code.
- **Give it a new key…** (any admin kakel): a new key pair, a roster
  version with the new public half, the vault item made on this kakel,
  `keptBy` moved here, the codes shown. The old key stops on both relays
  as they take the version. This is also how a phone whose keeping
  kakel is lost gets its codes back.
- **Remove from network…**: a roster version without the phone. Each
  relay drops the peer and cuts its open connections as it takes the
  version; each kakel refuses its streams from that version on. The
  kakel in `keptBy` deletes the vault item when it next sees a roster
  without the phone. No new epoch.
- **Removing a kakel that kept phones' keys** (today's Remove dialog on
  a device): the dialog lists the phones it kept ("laptop kept the codes
  for pixel") and, in the same step, offers **Give them new keys here**.
  Chosen, the remove and the new keys are one roster version, and the
  new codes show after. Not chosen, the phones keep working, and their
  rows say "codes lost: give it a new key". An older admin kakel's
  remove doesn't do this (decision 1).

**The QR** is a wg-quick config:

```
[Interface]
PrivateKey = <the phone's key>
Address = 10.98.98.2/32
DNS = 10.98.99.1          # only with names on
MTU = 1280

[Peer]
PublicKey = <the relay's WireGuard key>
Endpoint = home.example.net:51820
AllowedIPs = 10.98.99.0/24
PersistentKeepalive = 25
```

The endpoint host is `Relay.WireGuard.Host` when set, else the host of
the roster's `Relay.Address`; the port is `Relay.WireGuard.Port`. When
that host is **not public**, the add page doesn't show the code: it
asks for the relay's public name or address, saves it as `Host` in the
relay's own roster version (above), and goes on. Today's `lanPrivate`
(`relay/networklan.go:23`) is too narrow for this: it takes only
`netip.Addr.IsPrivate()` (10/8, 172.16/12, 192.168/16, fc00::/7) and
leaves out loopback and link-local on purpose. A new
`network.NotPublic(host)` is used instead, true for:

- private ranges (as `IsPrivate()`), CGNAT `100.64.0.0/10` (Tailscale's
  100.x addresses), link-local (`169.254.0.0/16`, `fe80::/10`),
  loopback, unspecified;
- names ending in `.local`, `.lan`, `.home.arpa` or `.internal`, and
  single-label names (`nas`, `localhost`);
- any other name that resolves, on the kakel asking, to an address in
  those ranges.
Android's WireGuard app looks the endpoint name up once, when the tunnel
is turned on; after the home's public IP changes, turn the tunnel off
and on (USAGE.md says so). The two codes differ only in `[Peer]`, so
the phone has the same address and the same services on either relay.
The WireGuard app always asks for a tunnel name after a scan (a QR
can't carry one), so the page tells the user what to type: the first
label of the relay's host ("picard" for `picard.example.net`), or the
whole address with hyphens when the host is an IP
(`network.TunnelName`). It is the same name the relay's own pages use,
so "turn on picard" names a tunnel the phone has. It is not the
network's name, not even for the first relay: that is sealed, and no
relay may learn it (`network-plan.md`).

### The relay (`relay/wg.go`, `relay/wgstack.go`, `relay/wgpage.go`, `relay/wgdns.go`)

All four files are `//go:build !js`.

- **Flag.** `kakel -relay -network-listen :7443 -wireguard-listen
  :51820` (`relay/run.go`). Only with `-network-listen`. `-install`
  carries it into the unit (`relay/install.go`). `kakel -relay -help`
  names it. At start the log says: WireGuard on, the port, its key's
  fingerprint, the number of phones.
- **Engine.** `golang.zx2c4.com/wireguard/device` with
  `conn.NewDefaultBind()` (a plain UDP socket; Linux, Windows and macOS;
  no root). wireguard-go's own `tun/netstack` listens only on addresses
  fixed at start, so `wgstack.go` builds a small gVisor stack after it
  (A, C): promiscuous on `10.98.99.0/24`, `tcp.NewForwarder` to decide
  per connection, a UDP handler for `.1:53`, MTU 1420 on the relay's
  side (the phone's 1280 is smaller, so its packets fit). **Memory**:
  each TCP connection's buffers are capped at 256 KiB each way, and all
  phone connections together at 64 MiB of buffer on the relay. Over the
  cap, new connections are reset and the log says so. picard is a small
  VPS: at the 1024-connection limit, 256 KiB × 2 × 1024 would be 512
  MiB without the shared cap. Tested.
- **Which relay am I.** The relay finds itself in the newest roster by
  its certificate pin. If that entry's `WireGuard.Key` isn't its own
  key, it serves no phones and logs why.
- **Peers follow the roster.** At start, and after each roster version
  it takes (`pushRostersLocked`, `relay/network.go:964`, where
  `dropUnallowedLocked` runs), the relay works out the phone peers it
  should have: one per phone the roster holds with a valid key,
  `allowed_ip=<phone addr>/32`, as long as this relay's own entry has
  its `WireGuard` key. It **diffs** that against the peers it has and
  sends `device.IpcSet` only for what changed: `remove=true` for a phone
  gone or re-keyed, a new peer for a phone added. No `replace_peers=true`:
  that would drop every phone's session on every roster version, for
  any change at all. `wgtest` peers are kept apart from phone peers and
  never touched by the diff. The diff is worked out under `s.mu`; the
  `IpcSet` call runs after `s.mu` is released, so a slow WireGuard call
  never holds up the relay's doors. WireGuard drops any packet whose
  source isn't in its peer's allowed IPs, so the TCP source address
  proves which phone is calling. A phone that left loses its peer, and
  every connection it holds is closed at once.
- **Each new TCP connection** (the forwarder sees the first packet):
  1. `.1:80`: the start page.
  2. Not in `PhoneAddrs`, or its kakel not in the roster, or the entry
     is one readers skip: reset.
  3. The entry's `Via` lacks this relay's WireGuard key: on port 80,
     finish the handshake and answer the "not carried here" page ("This
     relay doesn't carry T3 Code at 10.98.99.3. Turn on home."); on any
     other port, reset.
  4. The kakel is not on this relay, or its control socket lacks
     `phones=1`: on port 80, finish the handshake and answer the
     offline or "too old" page; on any other port, reset.
  5. Otherwise knock the kakel (below), holding the first packet. When
     a stream comes, finish the handshake and splice (`join`, `carried`,
     `relay/alive.go`). When it is refused or times out: page on 80,
     reset elsewhere.
- **Limits** (constants, tested): 64 live connections per phone, 512 to
  one kakel, 1024 per relay; 20 new connections a second per phone,
  burst 40; 64 phone knocks waiting per kakel, of which a phone may have
  as many as there are places left besides (32 alone, and always some
  for the next phone); the large buffers for 16 connections per phone.
  What a kakel brings or answers for phones counts neither against the 64
  requests a kakel may hold at the relay nor against its pace, so no
  phone keeps a kakel from its roster, its control socket or anything
  else of its own (#417). What it brings for other kakels' joins is
  counted apart too, at most 256 (`mostBrought`), so a kakel that joins it
  again and again doesn't either. A kakel in turn works on 64 knocks at once and
  512 streams **for each relay**, gives a knock 8 s from start to end,
  and drops knocks past that, so a bad relay keeps nobody out through the
  other; DNS 50 queries a second per phone; the
  buffer caps above.
  Roster changes told of while a sync waits share that one sync.
- **A relay that stalls holds up nothing that goes through another**
  (#417). Syncs and steps still work on the network's files one at a time
  (`netmember.Turns`), so the roster never goes back a version, one kakel
  never signs two versions at one height while it works, and no record is
  lost. But:
  - Work about one relay that may fail at any time, such as a sync, is a
    *part* (`netmember/turns.go`). When its relay holds others up too long,
    it is cut off, as if the connection were lost, and tried again after
    them. If its time is up before it is done, it fails, and the relay is
    synced in full later.
  - Steps of the user's go before syncs. A relay that says nothing holds
    them up for 1 s at most. One that answers, but slowly, does so for 1 s,
    or up to 4 s after they have cut it off already.
  - While only syncs and the like wait, a relay may say nothing for 1 s, and
    then 2, 4 and 8 s, doubled each time that cuts it off. After each cut it
    rests for three times its next turn. So a slow relay gets through, and
    one that stalls for good has about a quarter of the time. One that does
    answer has 8 s in all at first, doubled up to a minute, and rests for as
    long as each turn was.
  - A step that needs an answer from any relay asks the next one too after
    2 s, and takes the first answer. A new roster version goes to the
    others after 5 s: the same signed version, never a second one.
  - **What can still part the roster.** That no two versions are signed at
    one height holds for one kakel only. Two admin kakels can each sign a
    version 4 if they go through different relays, and later syncs don't
    mend that. It takes a first relay that answers one of them too late:
    over 2 s when it is asked for the newest roster, or over 5 s when it is
    given the new version and would have refused it. Or one that only one of
    them can reach.
  - A knock waits 1 s for a sync its relay told of before it, then is
    checked against the newest roster held here. If that roster forbids
    the phone, it waits up to 3 s more, as the sync may bring the phone,
    and then is refused. A stream let in meanwhile ends when a newer
    roster no longer allows it.
  - A phone's open streams end as soon as a roster without the phone is
    kept here, not once the sync that brought it is over.
  - **What is left:** these have steps that are not cut off: removing a
    kakel, replacing the network's keys, letting a kakel in, adding a relay,
    a relay's new certificate, and a kakel that joins fetching its data key.
    If the relay they use answers and then stalls, they can still keep syncs
    and steps waiting, up to a minute for each request. Knocks pass them.
- **A test door** `wgtest` (POST, admin devices only): a peer for 60
  seconds that reaches only `10.98.99.1`, with a key the kakel sends.
  Its allowed IP is in `10.98.97.0/24`, outside the phones' range, so a
  test peer can never pass for a phone, and the forwarder sends it
  nothing but `.1`. The add page and the Relays section use it to try
  each relay's UDP port from where the kakel is (C). **The kakel dials
  the phone's endpoint**, `Host:Port` as the QR will hold it, never the
  relay's LAN address the kakel already knows (`relay/networklan.go`):
  only the endpoint tells whether the router loops back.
- **An outside probe** `wgprobe` (POST, admin devices only): the kakel
  asks one relay (picard) to handshake with another relay's endpoint
  (Home's public host and UDP port) using a `wgtest` key the kakel set
  up there, and fetch `http://10.98.99.1/` through it. picard answers
  `{ok, ms, error}`. So "Home answers" on the add page means it answers
  from the internet, not only on the LAN. The probe dials only an
  endpoint some roster relay has in its `WireGuard` entry, so it can't
  be pointed elsewhere. **Limits**: one probe at a time per caller, at
  most 6 a minute per caller, 5 s timeout. The probing relay resolves
  the endpoint itself and refuses one that is `NotPublic` (above) or is
  its own loopback or LAN address, so a roster entry can't aim it at
  picard's own host or network. Each probe uses a fresh key pair, made
  for that probe and set up on the target as a 60-second `wgtest` peer
  that reaches only `.1`; the key is thrown away after.
- **Status.** Every 15 s, and at once on a phone's first handshake, the
  relay reads `IpcGet` and sends admin control sockets that said
  `phones=1` a new event, `EventPhones`: per phone, the last handshake
  time, its endpoint address, bytes in and out. Older kakels ignore an
  event they don't know (`app/netreach.go:377` switches on known ones).
- **Logging** (the relay's log; IDs, never payload, never DNS names):
  a phone's handshake after 2 minutes quiet and every change of its
  endpoint ("phone 3fa2… now from 85.x.x.x:4021, after 2 moves since this
  was last said; before that from 91.x.x.x"), one line a minute for each
  phone about its address, and one about its port alone. The last always
  says where it is now, and a line names up to 5 addresses the phone was
  at since the one before, and counts the rest; each refusal and why
  (not mapped, not carried here, kakel away, kakel too old, kakel
  refused, over a limit); connections opened, at most one line per
  phone and address a minute. No more than 30 lines a minute about what
  one phone opened, and 30 about what it was refused, counted apart.
- **Strangers.** WireGuard answers nothing to a packet without a valid
  `mac1`, which needs the relay's public key; it looks closed to a scan.
  Under a handshake flood wireguard-go answers with cookies and limits
  per source. The TCP relay is a separate socket.
- **Home and picard.** Home: forward UDP 51820 on the router to the
  relay box, beside the TCP port forwarded today. Picard: the agent
  allows UDP 51820 in ufw; the user opens it in the VPS provider's
  firewall panel, if there is one. Caddy isn't in the path (it is TCP;
  this is UDP).

### Relay → kakel (`relay/server.go`, `relay/netstay.go`, `app/netphones.go`)

- **The knock line** grows two fields: `{"knock": "<ticket>", "phone":
  "<phone ID>", "addr": "10.98.99.2:80"}` (`knock` in
  `relay/server.go`, `NetEvent` in `relay/network.go`). `from` stays
  empty. `splice.ask` gets a phone variant that counts against the
  phone allowance.
- **The kakel says it takes phone streams** by opening its control
  socket as `control?phones=1` (`relay/netclient.go:261`). The relay
  keeps that on the `control` and knocks phone streams only there. An
  older relay ignores the query.
- **`NetStay` gains `Phone func(c *NetworkClient, ticket, phone, addr
  string)`**, so a phone knock never reaches serve's listener.
  `app/netreach.go` wires it to `a.phoneTo`.
- **`Refuse` gains a reason** (in the `DELETE` body), so the relay's
  page can say why: Everything off, port no longer offered, phone not
  in the roster.
- **The kakel's five checks** (B), against the roster it holds now, not
  the relay's word:
  1. The phone is in `Phones`, with an entry readers don't skip.
  2. The relay that knocked (`c.Pin` → roster relay) has a WireGuard key
     in the roster, **and that key is in the map entry's `Via`**. So a
     compromised picard knocking for a Home-only address is refused
     here, whatever picard's own code does. After **Replace the relay
     certificate**, a control socket still open on the old pin finds no
     roster relay and is refused, until the kakel takes the new version
     and reconnects on the new pin (`netmember/replace.go:464`: "every
     kakel follows as it takes it"). That gap is seconds; issue 7's test
     shows it heals.
  3. A `PhoneAddr` has `addr` and names this kakel's device ID.
  4. This kakel offers the named port now, and it isn't SOCKS.
  5. Everything is on here (`a.net.door.Open()`).
  Any failure: `Refuse` with the reason and a log line. The Window Log
  gets **at most one line per phone, address and reason a minute**, so a
  browser retrying six connections doesn't fill it. Then `c.Accept`,
  dial, copy both ways.
- **`app/ports.go` splits `portTo`** into the "who may" check (roster
  kakels for serve, the five checks for a phone) and `dialOffered` (find
  the port by name, refuse SOCKS for phones, dial its address, log
  failures).
- **A kakel behind the relay's roster** refuses until it catches up,
  which takes seconds: the control socket pushes `EventRoster`.
- **Cost.** One knock and one new WebSocket from the kakel per phone
  TCP connection: about 1 ms from the desktop to Home on the LAN, about
  three round trips of 7.2 ms to picard. Browsers keep connections and
  T3 Code holds one WebSocket, so this is paid rarely. Issue 7 measures
  it.

### What the phone sees (`relay/wgpage.go`, `relay/wgdns.go`)

- **Start page** at `http://10.98.99.1` (and `http://start.kakel` with
  names on): plain HTML, and one script, the fix-a-link box's, allowed
  by its hash. "You're in through picard": the first label of the
  relay's own host in the roster, or the whole address when that is an
  IP. Nothing sealed goes to relays, so not the network's name. The page
  answers only `10.98.99.1` and `start.kakel`; any other host gets
  status 421 (DNS rebinding). One row per
  live map entry: the port name, the link (`http://10.98.99.2` or its
  DNS name), and a dot, green while its kakel is on this relay with
  `phones=1`. An entry this relay doesn't carry shows grey, "only
  through home". Port-22 rows show `ssh <user>@10.98.99.4`. The relay
  knows no kakel names, so rows say "T3 Code · 10.98.99.2", plus the DNS
  name if set. A port its kakel offers at 443 speaks HTTPS and has an
  `https://` link, whatever its port in the tunnel. The roster doesn't
  say which do, so the page asks the kakels as it opens (#431): `{"knock":
  "<ticket>", "phone": "<phone ID>", "ask": ["10.98.99.2:8443"]}`,
  answered in the `DELETE` body with the port each is offered at,
  `{"ports": {"10.98.99.2:8443": 443}}`. Only a control socket opened
  with `asks=1` is asked, once for all a phone's loads within 2 s. A
  kakel that is too old, or says nothing within 2 s, has `http://` links.
  The fix-a-link box opens a pasted link at once only where that is known
  to be the service it's for: the rule is at `fixScript`.
- **Offline page** on port 80 of a mapped address: "T3 Code at
  10.98.99.3 can't be reached: its kakel isn't on this relay now. Last
  seen 14:02." Variants for "its kakel is too old for phones: update
  it", "its kakel has Everything off", "its kakel no longer offers T3
  Code", "this relay doesn't carry it: turn on home". Status 503, no
  script.
- **Names** (only with `PhoneNames`): UDP 53 on `.1`. Names
  from the map get an A record; other `.kakel` names get NXDOMAIN;
  AAAA gets an empty answer. Names only a local network answers get
  NXDOMAIN and are never looked up, as the relay's computer may know some
  (#417): a name of one label, `.local`, `.localdomain`, `.internal`, `.home.arpa`,
  `.localhost`, `.lan`, `.home`, `.corp`, `.private`, `.intranet`, and
  the reverse names of private addresses. Every other name is forwarded to the relay
  host's own resolver (`net.Resolver`), whole, with its final dot, and
  answers inside 10.98.96.0/22 are dropped, as are loopback, link-local
  and unspecified ones. An ordinary name that leads to another private
  address keeps it: it is in the public DNS, or somebody chose it for
  their own network, and it works on the phone at home. Written on
  `golang.org/x/net/dns/dnsmessage`, no new DNS library. Counts only in
  the log.

### SSH for phones

- Settings › Network › Ports this kakel offers gains **Offer this
  computer's SSH**: one click adds `SSH = 127.0.0.1:22`. Headless:
  `kakel -serve -offer-port 'SSH=127.0.0.1:22'`, nothing new.
- On Windows with nothing on port 22, kakel says OpenSSH Server isn't
  running and how to turn it on.
- Side effect, said in USAGE.md: your other kakels see this port in
  Ports of your kakels too, as for any offered port. They never turn it
  on by themselves.
- Not this: SSH into kakel's own serve (tabs, held shells). That needs
  a device key on the phone: the Android app's job.

### HTTPS later, not blocked

Nothing here ends HTTP on the relay except its own pages. Port 443 is
free on every service address, and DNS names exist for certificates.
Two ways remain open: TLS ended on the **kakel offering the port**, with
a network CA the phone installs once, so the relay passes bytes it
can't read (this also fixes "picard can read T3 Code"); or names under
a domain the user owns, with Let's Encrypt. Either adds a field to
`PhoneAddr`. HTTPS fixes reading, not a relay making up connections:
that needs T3 Code's own sign-in, or TLS the phone's client proves
itself in.

### The path to kakel for Android

- **The member already exists.** A phone entry has a stable ID; its
  name record, addresses and status hang off that ID.
- **The app enrols as a real device** through today's invite flow
  (`network/invite.go`), with a new role `phone`, its own device, host
  and box keys. The admin approving it picks "this is pixel", and the
  same roster version adds a field `device` to pixel's `Phone` entry
  naming the new device. That field isn't added now; `Phone.Unknown`
  carries it through this milestone's kakels.
- **The app can keep WireGuard** with the same phone key (read once
  from **Show the codes again**) or a new one (**Give it a new key…**),
  and later answer `.kakel` names itself, pick Home or picard by itself,
  and use HTTPS with a pinned key.
- **What stays closed now:** a phone is not a device, so no TLS door of
  the relay lets a phone key in. Whether role `phone` gets the data key
  is decided in the app's milestone. Issue 3 pins today's closure with
  a test.
- **Keeping that choice really open** (review round). Today `check()`
  takes any role, `WrapForAll` (`network/datakey.go:157`) wraps the data
  key for every device whatever its role, and the relay's `whoLocked`
  (`relay/network.go:507`) lets in every device whatever its role. So if
  the app's milestone added a `phone` device, every kakel of this
  milestone would hand it the data key and the TLS doors before anyone
  decided. Issue 3 changes both, now, to skip roles they don't know.
  One helper, `network.ReadsData(d Device) bool` (true for `admin` and
  `server`), is used at **every** place the data key is wrapped for a
  device: `WrapForAll` (`network/datakey.go:157`), invite approval
  (`Member.Approve`, the `WrapDataKey` at `netmember/steps.go:297`),
  and the fill-in of missing wraps (`mendKeysOn`, the loop at
  `netmember/steps.go:441`–449). Fixing `WrapForAll` alone would leave
  the other two handing a `phone` device the key. `whoLocked` lets in
  only those two roles. A later kakel that decides `phone` gets the
  data key adds it to its own list; older kakels then still leave it
  out, which errs on the closed side.

## Mockup changes

The seven mockups in `review/phones-mockups/` were drawn before the
plans. Changes, where the three plans agree (C's list, A's and B's
port and address fixes):

- **a, Phones section empty**: keep. The hint "as 10.98.99.2:443"
  becomes `http://10.98.99.2`.
- **b1, Add a phone (Home)**: drop the Home / Picard / Both picker and
  "until 14:20". One code at a time: step 0 (name, the per-relay UDP
  test lines: "from outside" and "from this Wi-Fi" for Home; a public
  name field when Home's address is private), code 1 "home", code 2 "picard", code 3 the start-page
  link, each with numbered steps and a tick that grows in on the
  handshake. Step 4's `https://t3.desktop.kakel` becomes
  `http://10.98.99.1`, and the page says Chrome will show "Not secure".
  Drop **Copy as a file**. The notice names each relay and what it is:
  "This code is pixel's key: show it to nobody else. The tunnel ends at
  the relay, which can read what the phone sends. Home is your own box.
  picard is a server you rent." Under picard's code, the warning in
  decision 10: "Someone with control of picard could also open the
  addresses picard carries as if they were pixel. Today picard carries:
  SSH on nas. SSH stays safe: it signs in end to end." The list is the
  live set of addresses whose `Via` holds picard.
- **b2, both codes side by side**: dropped; replaced by the steps
  above.
- **c, Phone addresses**: `:443` becomes `:80` and `:22`. Each row gets
  a "Carried by" line of relay chips, **Home** ticked and **picard**
  not, for a new row, and a line under the list names the default: "New
  addresses are carried by Home · Change…". Ticking picard grows its warning in under the row
  ("picard can read this, and if someone controls picard they can open
  it as your phone. Fine for SSH; think twice for T3 Code.") with
  **Allow** and **Cancel**; the change asks to unlock. Each row's red
  delete becomes a ⋯ menu: **Copy link**, **Name…**, **Delete**. The
  port picker lists offered ports only, SOCKS left out; SSH appears
  once the kakel offers it. The **Add** button says it asks to unlock.
  A names switch under the list, off, with its cost in one line. A row
  whose kakel is gone shows grey with Delete; one whose kakel is
  offline or has Everything off says so in its service line.
- **d1, phone list**: no red Remove per row: a ⋯ menu with
  **Rename…**, **Show the codes again…**, **Give it a new key…**,
  **Remove from network…**. Drop "invite runs out" and the phone's own
  address (`10.98.99.10` sat in the services' range). Status reads
  "through Home · handshake 2 min ago" or "never connected".
- **d2, remove dialog**: keep, and add what to do on the phone: "Its
  tunnels stay in the WireGuard app but reach nothing. Delete them
  there."
- **e, on the phone**: tunnel names "home" and "picard"; no lock in the
  address bar (Chrome shows "Not secure"); `10.98.99.2:443` becomes
  `10.98.99.2`. **Add** three screens: the start page (with a grey
  "only through home" row), the offline page, and the "not carried
  here" page.

## Security, said plainly

- **A relay reads what it carries.** Home and picard each end their
  tunnel and see T3 Code's pages, tokens and code in plain http. Fine at
  home. picard is a rented server.
- **A compromised relay can make up phone connections.** It can open
  any address it carries as if it were any phone. T3 Code runs coding
  agents, so **if T3 Code is ticked for picard, whoever controls picard
  can run code on your desktop** through it. What limits it: the
  kakel's five checks (only mapped addresses, only those whose `Via`
  names the knocking relay, only offered non-SOCKS ports, only while
  Everything is on); new addresses are Home only; it can't add phones,
  map entries or change `Via` (the roster is signed); SSH through it
  stays safe (sshd signs in end to end). The add page says this under
  picard's code, and ticking picard on an address says it again.
- **Lost or stolen phone.** Until removed, it reaches every mapped
  address. Remove it on any admin kakel: both relays drop it within one
  roster push, each kakel refuses its streams. It never held the data
  key, so no new epoch. What it already opened, it may have kept.
- **A photo of the code** is the phone. Shown only on the add page,
  never in a file or the clipboard. The relay logs each endpoint change
  and the row shows where the phone was last seen, so two users of one
  key show up as flapping addresses. Fix: **Give it a new key…**.
- **The phone key in the vault.** On the kakel that added it, sealed,
  behind the vault's unlock. A thief with that laptop unlocked already
  holds the admin key, which is worse. Losing that kakel loses only the
  codes, not the phone: any admin kakel gives it a new key.
- **A phone reaching more than mapped.** The forwarder answers only
  mapped addresses and `.1`; nothing is routed. Allowed IPs stop a
  phone posing as another. The kakel checks the map again, so a relay
  bug alone can't widen it. Tests try: an unmapped address, an unmapped
  port, 443, another phone's address, the relay's `127.0.0.1` and LAN,
  UDP other than 53, an address the relay doesn't carry.
- **A stolen server kakel** can't change the roster. It can offer a new
  port, but only an admin maps it.
- **A stolen admin laptop** can map any offered port and add its own
  phone, as it can add a kakel today. It can't make another kakel offer
  SSH. Remove it as in the network plan; its phone goes with a roster
  version that drops it.
- **A compromised picard can withhold a newer roster.** A kakel that
  reaches only picard (Home down, or out of its reach) takes rosters
  only from picard, so picard can keep from it a version that un-ticks
  picard in an address's `Via`, and the kakel's check 2 then still
  passes picard's knocks for that address. It lasts until the kakel
  hears from Home. Device removal has the same window today; this adds
  no new kind of gap.
- **Older kakels** sign phone fields on untouched and are never knocked
  for phones (decision 1).
- **A later kakel's entries** can't lock this milestone's kakels out:
  `check()` refuses only duplicates, and readers skip the rest.

## The issues

Each is one pull request: the work, a review by an agent that didn't
write it (Opus at medium effort), fixes, CI green on Linux and Windows
(`windows.yml` by hand), merge. gunim changes land in gunim first and
are pinned by merge hash. All UI is gunim widgets and moves: pages
slide, rows grow in and shrink out, codes fade in, ticks grow, dots and
lines fade between states. Every build and test runs in `systemd-run
--user --scope -q -p MemoryMax=6G -p MemorySwapMax=0 env GOWORK=off …`.

### 1. Spike, and checks on the real phone and router

**In code** (written up in the PR):

- Add `golang.zx2c4.com/wireguard` and its gVisor to a branch, at the
  versions B's spike used on 2026-12-13
  (`golang.zx2c4.com/wireguard v0.0.0-20261024220952-b3bc704ef0ee`,
  `gvisor.dev/gvisor v0.0.0-20250503011706-39ed1f5ac29c`), or newer if
  they build. B's spike with Go 1.27.1: two netstack devices on
  loopback, the phone fetched a page, an unmapped port was refused in
  3.4 ms, and a minimal program grew about 4.6 MB (5.36 → 9.95 MB on
  Linux, 5.39 → 10.05 MB on Windows, 5.44 → 9.91 MB on macOS).
- Measure the **real kakel binary** before and after, on Linux and
  Windows, and the build time.
- Check the web client: `GOOS=js GOARCH=wasm go list -deps ./webclient
  | grep -c -e gvisor -e zx2c4` prints `0`.
- Build `kakel-wgspike`, a throwaway program (not merged) from B's
  spike: WireGuard on a UDP port, `10.98.99.1` answering a page that
  shows the client's address, a live clock and a count of DNS queries
  seen, a 5 MB file at `/5mb`, and DNS at `.1` answering `spike.kakel`
  and forwarding the rest. On the home box it also forwards
  `10.98.99.2:80` to T3 Code's machine on the LAN (`-forward
  10.98.99.2:80=<desktop LAN IP>:3774`, the plain-http proxy from check
  A). Run it on picard on UDP 51821 (the agent deploys it and opens UDP
  51821 in ufw, sudo through `request_secret`; the user opens UDP 51821
  in the VPS provider's firewall panel, if there is one) and on the home
  relay's box on UDP 51820. Print a QR for each. Each spike config holds
  `DNS = 10.98.99.1` and `MTU = 1280`, as the real config with names on
  will, so the DNS checks test something.

**Checks only the user can do.** Each takes a few minutes. Write down
what happened; the PR records the answers, and the plan changes where
an answer says so.

- [ ] **A. T3 Code over plain http, from another address.** This checks
  the Host header and a page with no secure context (Chrome turns off
  some features on `http://` away from localhost). Run it, and check B,
  with Chrome's settings as they come: in Chrome › Settings › Privacy
  and security › Security, note whether **Always use secure
  connections** is on, and leave it as it is.
  1. Note how you open T3 Code on the phone today. If the address starts
     with `https://` or ends in `.ts.net`, this check matters most.
  2. On the machine running T3 Code, make it answer plain http on its
     Tailscale address. T3 Code's port is `3773` in kakel's examples;
     use yours.
     - Linux: `socat TCP-LISTEN:3774,fork,reuseaddr,bind=$(tailscale ip
       -4) TCP:127.0.0.1:3773`
     - Windows, PowerShell as admin: `netsh interface portproxy add
       v4tov4 listenaddress=<tailscale IP> listenport=3774
       connectaddress=127.0.0.1 connectport=3773`, and allow TCP 3774 in
       Windows Firewall when it asks. Afterwards: `netsh interface
       portproxy delete v4tov4 listenaddress=<tailscale IP>
       listenport=3774`.
  3. On the phone, Tailscale on, open `http://<tailscale IP>:3774/` in
     Chrome.
  4. Check: the page loads (note any "Not secure" warning page Chrome
     shows first, and what you tapped); sign-in works if asked; send a
     prompt and its answer streams in; reload keeps the session; the
     copy button works; lock the phone for 5 minutes, unlock, and the
     output is still live.
  5. **Again at the address phones will use.** Tailscale off, on mobile
     data, turn on the `spike-home` tunnel (check D sets it up) and open
     `http://10.98.99.2/`. Repeat step 4. The 100.x Tailscale address
     and a 10.98.99.x one can differ in Chrome's eyes, so this is the
     answer that counts.
- [ ] **B. Through a real WireGuard tunnel, and DNS.**
  1. Tailscale off. In WireGuard: + › Scan from QR code, scan the
     **picard spike** code, name it `spike`, turn it on.
  2. Open `http://10.98.99.1/`: the spike page loads.
  3. Open `https://example.com`: it loads (the rest of the phone's
     traffic still works).
  4. Reload `http://10.98.99.1/`: note the DNS count. If it went up
     while you opened example.com, Android sends all lookups through
     the tunnel.
  5. Open `http://spike.kakel/` (type the `http://`): does it load? Then
     type just `spike.kakel` in the address bar: does Chrome search for
     it, try `https://` first, or show a warning page? Write down which.
  6. Leave the spike page open, lock the phone 5 minutes, unlock:
     does the page's live clock still tick? (This checks
     `PersistentKeepalive`.)
  7. On mobile data, open `http://10.98.99.1/5mb`: the whole 5 MB
     arrives, and note how long it took. (This checks `MTU = 1280`: a
     wrong MTU shows as a download that stalls.)
- [ ] **C. Private DNS.**
  1. Android Settings › Network & internet › Private DNS: note the
     setting.
  2. Set it to **Automatic**. With `spike` on, open
     `http://spike.kakel/`.
  3. Set it to **Private DNS provider hostname** `dns.google`. Open
     `http://spike.kakel/` again (expected to fail) and
     `http://10.98.99.1/` (expected to work).
  4. Put the setting back as it was.
- [ ] **D. The home router looping UDP back in (hairpin).**
  1. In the home router, forward **UDP 51820** to the home relay's box
     (keep it: the real relay uses it).
  2. Scan the **home spike** code, name it `spike-home`.
  3. On mobile data, turn it on and open `http://10.98.99.1/`: it
     should load (the forward works).
  4. On home Wi-Fi, same again. Loads: the router loops back. Doesn't:
     write down the router's make and model; at home the phone will use
     picard, or the router needs a local DNS entry for the relay's name.
- [ ] **E. Clean up.** Delete the `spike` and `spike-home` tunnels in
  the WireGuard app. The agent stops `kakel-wgspike` on both boxes.

Accept: size, build and web-client results in the PR; the go.mod
versions to pin written down; checks A–D answered; the plan changed
where an answer says so (for example, HTTPS moves up if T3 Code fails
check A at `10.98.99.2`). Touches no product code. Depends on nothing.

### 2. The goal as a test

New `e2e/phones_test.go`, `TestPhones`, run with `KAKEL_E2E_NETWORK=1`
on the `TestYourNetwork` harness, each step skipped until its issue
lands. Real binaries, each kakel on its own private Xvfb. Two network
relays (Home, picard), each with `-wireguard-listen 127.0.0.1:<port>`
on a free UDP port the test picks once, when it creates the relay, so a
relay started again keeps the port the phone's config names; a laptop
(admin); a desktop; a `kakel -serve` nas. A small HTTP and WebSocket
server stands in for T3 Code on desktop and on nas, offered with
`-offer-port`; a test sshd (`golang.org/x/crypto/ssh`) stands in for
nas's sshd, offered as `SSH`.

**The phone**: `e2e/wgphone`, a WireGuard client from wireguard-go and
`tun/netstack.CreateNetTUN`, fed **the exact text the QR code holds**,
read through an `app/e2e.go` hook that returns the string the page
encodes. Its `http.Client` and SSH client dial through the tunnel.

Steps: the "Done when" day (map with T3 Code on desktop and SSH on nas
ticked for picard and T3 Code on nas left Home only, add with both
codes, start page, T3 Code page and a WebSocket kept open, SSH, home
Wi-Fi, Home stopped then picard, status, remove). Then the failure
cases:

- **Home on Wi-Fi, as far as a test can.** The test can't be a phone on
  a real router, so it covers the parts kakel decides. (a) Home's roster
  `Address` set to a private `192.168.x.x` host, and again to a Tailscale
  `100.x.y.z` host: each time the add page shows no code until a public
  host is given, and the QR's `Endpoint` then holds that host. (b)
  picard's outside probe of Home succeeds, while the kakel's own probe
  is made to fail (a test hook drops the kakel's UDP to Home, as a
  router without hairpin would): the page says Home answers from outside
  but not from this Wi-Fi, and to use picard here. The hook also
  records where the kakel's probe went, and the test asserts it was
  Home's endpoint (`Host:Port`), not Home's LAN address.
  The `wgphone` client then reaches T3 Code on desktop through picard.
  (c) The outside probe made to fail: the page says the phone won't get
  in from mobile data either. The rest, a real phone on the real home
  Wi-Fi, is step 5 of the user's run in issue 13.
- **Not carried here**: through picard, T3 Code on nas (Home only)
  answers the "not carried here" page on 80 and a reset on other ports;
  a knock for it forged from picard (a test hook) is refused by nas's
  check 2.
- **Kakel offline**: the offline page on port 80, a reset on 22, within
  a second.
- **Unmapped**: an unmapped address, an unmapped port on a mapped
  address, and 443: each a reset.
- **Removed phone**: its open WebSocket ends within 5 s; a new
  handshake fails on both relays.
- **Relay restart**: Home killed and started again with the same
  `-dir`: the phone's same config handshakes again and reaches T3 Code;
  peers come from the stored roster.
- **Other phones untouched**: adding a second phone and changing the
  map while the first holds a WebSocket open: that WebSocket stays up
  (no `replace_peers`).
- **Everything off on nas**: the "Everything off" page, and a log line
  on nas.
- **An older kakel** (control socket without `phones=1`): never
  knocked; the "too old" page.
- **New key**: the old config is dead on both relays, the new one
  works, addresses kept.
- **Names on**: `t3.desktop.kakel` resolves through either relay,
  `example.com` resolves, `nope.kakel` is NXDOMAIN.

Touches `e2e/phones_test.go`, `e2e/wgphone/`, `app/e2e.go` (phones and
the map in `/state`, the QR hook, the probe hooks), and `go.mod`: it
adds `golang.zx2c4.com/wireguard` and `gvisor.dev/gvisor` at the
versions issue 1 wrote down, since `wgphone` needs them. Accept: runs,
and fails or skips at the first missing step; the web-client check from
issue 1 still prints `0`. Depends on 1.

### 3. Phones in the roster

`network/phones.go`: `Phone`, `PhoneAddr` (with `Via`), `RelayWG` (with
`Host`), the `Roster` and `Relay` fields, the uniqueness rules in
`check()`, the "skip what you don't understand" readers
(`Roster.LivePhones`, `Roster.LivePhoneAddrs`), `Next()` copies, the two
range constants, `NotPublic`. `network/record.go`: `KindPhone`,
`KindPhoneSettings`. `network/roster.go`: `ReadsData`, used by
`WrapForAll` (`network/datakey.go`) and by `Approve` and `mendKeysOn`
(`netmember/steps.go`).
`relay/network.go`: `whoLocked` lets in only devices of roles `admin`
and `server` (the Android closure kept open, "The path to kakel for
Android"). `netmember/phones.go`: `AddPhone`, `RemovePhone`,
`NewPhoneKey` (moves `keptBy`), `SetPhoneAddrs` (`Via` as given;
refuses an entry whose `Via` names no relay with a `WireGuard` key),
`SetPhoneNames`, `SetRelayWireGuard` (one version of its own),
`ChangeRelayWireGuard` (swaps `Relay.WireGuard.Key` and every `Via` in
one version), each one roster version with the same compare-and-swap
and retry as `Invite` and `Remove`, and each refusing out-of-range
addresses, port 443 or 53, bad names and counts over the limits.
`Remove` gains the option to give new keys to the phones the removed
device kept, in the same version.

Accept: a unit test per `check()` rule (two phones with one ID, a phone
ID clashing with a device's, one WireGuard key twice among phones and
relays, two phones at one address, two entries on one address, and two
entries at `10.98.99.2` and `::ffff:10.98.99.2`); **a
roster with an out-of-range entry still verifies** (a map entry at
`10.98.99.1` and on port 443, a phone at `10.98.97.5`, a phone without
a WireGuard key, 200 map entries, an entry at `::ffff:10.98.99.5`), and
the readers skip exactly those; an entry with one unknown `Via` key and
Home's key stays live and carried by Home;
the `netmember` calls refuse each of them with a sentence; dangling map
entries and `Via` keys accepted; a roster with phones read and
re-signed by a copy of today's `Roster` struct (no phone fields) keeps
them in `Unknown` and still verifies on the new code; a roster without
phones encodes exactly as before; `Next()` deep-copies; `FuzzVerify`
(`network/fuzz_test.go`) covers the new fields; removing a phone keeps
the epoch; `ReplaceRelayCert` keeps `Relay.WireGuard`;
`ChangeRelayWireGuard` keeps every address's other relays; a device of
an unknown role (`phone`) gets no wrapped data key from `WrapForAll`,
from `Approve` or from `mendKeysOn`, and no TLS door from `whoLocked`;
a phone key gets nothing at any TLS door of a relay; `NotPublic` is true
for `192.168.1.5`, `100.101.102.103`, `169.254.1.1`, `127.0.0.1`,
`nas`, `nas.local`, `box.home.arpa` and a name resolving to `10.0.0.5`,
and false for a public address. Depends on nothing.

### 4. A WireGuard stack in memory

`relay/wgstack.go`, `//go:build !js`: the gVisor stack with the TCP
forwarder asking a callback per connection (finish, or reset), a UDP
hook for `.1:53`, MTU 1420, 256 KiB buffers per connection each way and
a shared byte cap across all connections. Uses the go.mod lines issue 2
added.

Accept: an in-process test with two wireguard-go devices: TCP to a
chosen address is answered, any other address and port reset at once;
the callback can hold a connection while it decides; DNS on 53 reaches
the hook; a phone side at MTU 1280 moves a 5 MB body whole; with the
shared cap set low, the connection over it is reset and the others keep
going; throughput on loopback written in the PR (at least 200 Mbit/s).
The web-client check from issue 1 still prints `0`. Builds for Linux,
Windows and macOS. Depends on 2.

### 5. WireGuard in the network relay: engine, peers, flag

`relay/wg.go`; `relay/run.go` (`-wireguard-listen`, `wireguard_key`);
`relay/install.go`; `relay/network.go` (door `wireguard`, the hook
after `pushRostersLocked`). "Which relay am I", peers from the roster
by diff with `IpcSet` outside `s.mu`, cuts on removal, logging.

Accept, in `relay/` tests with the `wgphone` client: no handshake before
the roster holds the phone, one within a second after; an unknown key
gets no answer at all; a packet from a wrong source address is dropped;
a roster without the phone closes its open connections within one
second; a roster version that adds another phone leaves the first
phone's open connection up; a relay whose own roster entry has no
`WireGuard` key, or another key, serves no phones and logs why; the log
holds no payload and no DNS name; the relay runs as a normal user;
`-install` keeps the flag. Depends on 3, 4.

### 6. WireGuard in the network relay: test doors, status, limits

`relay/wg.go`, `relay/network.go`: doors `wgtest` (peers in
`10.98.97.0/24`, kept apart from the phone peers' diff) and `wgprobe`,
`EventPhones`, the `phones=1` flag on `control`, the limits and buffer
caps as constants.

Accept: `wgtest` gives a 60-second peer that reaches only `.1`, and a
roster version during those 60 s doesn't drop it; a `wgtest` peer can't
reach a mapped address; `wgprobe` from one relay reaches another's `.1`
and reports the time, and refuses an endpoint no roster relay has in
its `WireGuard` entry, one resolving to a `NotPublic` address, and the
probing relay's own loopback or LAN address; a second probe from the
same caller while one runs, and a seventh in a minute, are refused; a
probe stops at 5 s; the probe's key is gone from the target after 60 s;
`EventPhones` reaches admin control sockets with `phones=1` only; the
limits hold (65th connection reset, rate limit, the shared buffer cap).
Depends on 5.

### 7. Carrying a phone's connection to the kakel

`relay/server.go` (`knock` fields, the phone variant of `ask` and its
allowance of 32), `relay/network.go` (`NetEvent.Phone`, `.Addr`),
`relay/netstay.go` (`NetStay.Phone`), `relay/netclient.go`
(`control?phones=1`, `Refuse` with a reason), `relay/wg.go` (the knock
from the forwarder, the relay's own `Via` check), `app/netreach.go`, new
`app/netphones.go` (`phoneTo` and its five checks, the Window Log rate
limit), `app/ports.go` (`portTo` split into the check and
`dialOffered`).

Accept: through the `wgphone` client, `http://10.98.99.2` reaches the
stand-in T3 Code through each relay that carries it, and a WebSocket
stays up 10 minutes idle; each of the five checks refuses with its log
line and Window Log line, including a knock from a relay not in the
entry's `Via` (a fake relay in a unit test), a knock from a relay with
no WireGuard key in the roster, a SOCKS port, and a port no longer
offered; after **Replace the relay certificate** for Home, a knock on
the old control socket is refused by check 2 and a knock after the
kakel reconnects on the new pin goes through; 30 refused knocks for one
phone and address in a minute make
one Window Log line; a kakel without `phones=1` is never knocked; 12
connections opened at once all succeed (the allowance); time to first
byte through Home on loopback and through a 7 ms delayed link written
in the PR. `TestPhones` passes up to the UI steps, with the map and
phone set through hooks. Depends on 6.

### 8. What the phone sees: start page, offline pages, names

`relay/wgpage.go` (start page, offline, "not carried here" and refusal
pages), `relay/wgdns.go` (DNS on `.1`, only with `PhoneNames`).

Accept: the start page lists exactly the live map entries, with dots
matching who is on the relay, entries this relay doesn't carry grey,
the relay's name, and no script but the fix-a-link box's; it reads
well with TalkBack on the phone; each offline reason has its page on 80 and a reset elsewhere;
with names on, `t3.desktop.kakel` resolves through either relay,
`example.com` resolves by forwarding, `nope.kakel` is NXDOMAIN, AAAA is
empty, the rate limit holds; with names off, nothing listens on
`.1:53`. Depends on 7.

### 9. Add a phone

`app/netphones.go` (intents `NetworkPhoneAdd`, `NetworkPhoneNext`,
`NetworkPhoneDone`; `NetworkState.Phones`), `view/networkphones.go`,
`view/networktab.go` (the Phones section under Your kakels in
`memberPage`). Built with `widget.Pages`, `widget.QRCode`,
`widget.TextField`. If gunim has no step indicator ("1 · 2 · 3" that
glides), add `widget.Steps` to gunim first by its `WIDGETS.md`
checklist, with `go test ./widget/...`. A phone icon is added to gunim's
icons if missing.

- **Add a phone…** asks to unlock, then step 0. First, any relay whose
  `wireguard` door answers but which has no `WireGuard` in the roster
  gets it (with `Host` if needed) in a roster version of its own, pushed
  to every relay, before any probe. Then the name field ("phone"
  filled in and selected) and, per relay, two lines that fade from
  "trying…" to their answer. **From outside**, by `wgprobe` from another
  relay: "Home answers on UDP 51820 from outside (picard tried it)", or
  "From the internet, Home's tunnel can't be reached: check the router
  forwards UDP 51820 to the relay's box." **From this Wi-Fi**, by
  `wgtest`, dialling Home's endpoint `Host:Port` (not its LAN address):
  "Home also answers from this Wi-Fi", or "From this Wi-Fi,
  Home's tunnel can't be reached: the router doesn't send it back in.
  On this Wi-Fi the phone will need picard." With one relay only, the
  outside line says "Try it on mobile data after." A relay without
  WireGuard says how to start it with `-wireguard-listen`. When a
  relay's endpoint host would be private, a field asks for its public
  name or address, and the outside probe runs against that. **Show the
  code** goes on.
- The Relays section shows "runs WireGuard · not in the network yet"
  with **Add to the network** (asks to unlock) for such a relay, using
  the same call.
- kakel makes the key, seals it in the vault, signs one roster version
  (the phone; the relays' `WireGuard` entries are already in), and
  pushes it to every relay before any code shows. A failure says which
  relay and why, deletes the vault item, and leaves no half-made phone.
- Codes 1 and 2 with numbered steps and the tunnel name to type; the
  tick from `EventPhones` grows in and the page slides on within 2 s;
  **Next** does the same by hand. Code 3: `http://10.98.99.1`. The
  notices and picard's warning from "Mockup changes", listing what
  picard carries now. **Done** slides back and the row grows in.

Accept: the relays' `WireGuard` entries land in a roster version before
the first probe and before the phone's version; `TestPhones`'s add step
and its home-Wi-Fi cases (a), (b), (c) pass from the UI; the user scans both codes on the Pixel and each
tunnel imports (by hand); one code shows at a time; after Done the key
is in the vault and in no other file under the kakel's config folders
(a test greps for it); a server kakel shows phones read-only; shots and
frames for each step on a private Xvfb, the tick, the probe lines and
the slide looked at moving. Depends on 6, 7.

### 10. Phone addresses, and SSH

`view/networkphones.go` (the Phone addresses section under Ports of
your kakels), `app/netphones.go`, `netmember/ports.go` (a filter: SOCKS
ports aren't mappable), `view/networktab.go` (**Offer this computer's
SSH** in Ports this kakel offers), `app/ports.go`.

- **Add an address… · asks to unlock**: kakel picker, then its offered
  ports (SOCKS left out), the next free address at `:80` (`:22` for a
  port whose address ends in `:22`), the DNS name filled as
  `t3.desktop.kakel` only when names are on, carried by the saved
  default ("New addresses are carried by Home · Change…", the
  `phoneSettings` record). Each add, delete or change of relays is one
  roster version. A relay that runs WireGuard but isn't in the roster
  yet is added first, in its own version and the same unlock. With no
  relay in the default carrying WireGuard, the add is refused with
  `SetPhoneAddrs`'s sentence.
- Rows with the "Carried by" relay chips (ticking picard shows its
  warning first, "Mockup changes" c), ⋯ (**Copy link**, **Name…**,
  **Delete**); grey rows with Delete for dangling entries and entries
  readers skip; a row whose kakel is offline or has Everything off says
  so.
- The **names** switch under the list, off, with its cost: "With names
  on, the relay sees every name the phone looks up while the tunnel is
  on, and if the relay is down the phone can't look up anything until
  you turn the tunnel off." Turning it on says each phone needs its
  codes scanned again and offers **Show the codes again**.
- **Offer this computer's SSH**; on Windows with no OpenSSH Server,
  says so and how to turn it on.

Accept: add T3 Code on desktop and on nas and SSH on nas from the UI,
and tick picard for T3 Code on desktop and SSH; the `wgphone` client
reaches exactly those, each only through the relays ticked, and SSH
gets a shell from the test sshd through both relays; a taken address
can't be saved and says why; with Home's relay started without
`-wireguard-listen`, Add an address is refused with its sentence; the
default line names Home, and after picard is moved first in the
roster's relay list the default is still Home; **an older admin kakel** removing nas
leaves its rows grey, and Delete clears them. The older admin kakel is
main at 8e5e048f, built by the test into its temp folder with `git
worktree add --detach <tmp> 8e5e048f` and `go build -o <tmp>/kakel-old
.` (inside the same `systemd-run` scope), and run as the laptop's twin
admin; the test skips with that reason when git can't reach the
commit. Shots and frames, rows growing in and shrinking out, the
warning growing in under a row. `TestPhones` passes in full except
status and remove. Depends on 7, 9.

### 11. The phone list: status, codes again, new key, remove

`view/networkphones.go`, `app/netphones.go`, the Relays section's
**This relay's WireGuard key changed**, and the device Remove dialog's
phones list.

Each row: phone icon, name, "through Home · handshake 2 min ago",
"picard · 3 days ago", "never connected" or "codes lost: give it a new
key", the endpoint in a tooltip, a dot fading green while a handshake
is under 3 minutes old. ⋯ with **Rename…** (the `phone` record), **Show
the codes again…** (only on the kakel in `keptBy`; elsewhere "pixel's
codes are on laptop"), **Give it a new key…** (any admin kakel),
**Remove from network…** (mockup d2 with the added sentence). An
endpoint change goes to the Window Log, at most one line per phone a
minute.

Accept: the row updates within 15 s of a handshake and fades between
states; Show the codes again asks to unlock and shows codes the
`wgphone` client accepts, with no new roster version, including the
code of a tunnel skipped at setup; Give it a new key on a kakel that
isn't `keptBy` works, moves `keptBy` there, and the old key stops on
both relays; removing laptop (which kept pixel) lists pixel and, with
**Give them new keys here**, shows working new codes from one roster
version; **This relay's WireGuard key changed** for picard keeps
Home's tunnel up, names the phones to re-scan, and their new picard
code works; remove does step 9 of "Done when" (both tunnels dead within
5 s) and the vault item is gone; `TestPhones` passes in full. Depends
on 9.

### 12. Running it, and the words

- **picard**: allow UDP 51820 in ufw, and ask the user to open it in
  the VPS provider's firewall panel if there is one; restart its
  `kakel-relay` with `-wireguard-listen :51820` (sudo through
  `request_secret`). Update the home relay the same way.
- **USAGE.md**, a "Phones on your network" section after "Ports of your
  kakels": adding a phone and the taps, the start page, the two tunnels
  and when to use picard, which addresses picard carries and why T3
  Code stays Home only unless you choose, the router's UDP forward and
  the hairpin check (from issue 1, check D), a relay named by a private
  address, Android's WireGuard app looking up the endpoint only when
  the tunnel is turned on (after the home's public IP changes, turn the
  tunnel off and on), Private DNS and Chrome's habit of searching for
  `t3.desktop.kakel` typed without `http://` (with what check B found
  under "Always use secure connections"), Android's one VPN at a time
  beside Tailscale, names and their cost, SSH, what a relay can read
  and open, backing up `wireguard_key` and what to do when it is lost,
  the phone key in the vault and in vault exports, and getting codes
  back when the kakel that kept them is lost. "Setting up your network
  relays" gains the UDP lines for Linux, Windows and macOS.
- **FEATURES.md**, **WORDING.md** (phone, tunnel, phone address, start
  page, carried by, "can read what the phone sends"), **CHANGELOG.md**
  with a "relay update needed" line.

Accept: picard's and Home's relays run WireGuard, and the add page says
"answers from outside" for both from the laptop at home; a reader who
knows only USAGE.md sets up a relay's UDP port and a phone; every
sentence the UI shows is in WORDING.md. Depends on 5–11.

### 13. Final review

A reviewer who wrote none of it runs `TestPhones` (every step, none
skipped), checks each acceptance line and each decision against the
code, goes through "Security, said plainly" one point at a time with an
attacker's view of a relay, and looks at every new screen moving on a
private Xvfb. Then the user runs "Done when" on the Pixel: on mobile
data with Tailscale off, **and on home Wi-Fi** (step 5), noting whether
Home answered there or the page sent them to picard, and that the page
was right. Findings go in `review/phones-review.md`, as
`review/network-review.md` was written, each checked again in the code
before it goes in.

Accept: the goal holds on the user's phone with Tailscale off, on
mobile data and on home Wi-Fi, through Home and through picard. Depends
on 1–12.

## Order

1 first, with 3 beside it (3 holds `SetRelayWireGuard`, so a relay's
key can be in the roster before 6's `wgprobe` targets it and before
10's addresses name it in `Via`). Then 2 (after 1: it adds the go.mod
lines).
Then 4 (after 2) → 5 (after 3) → 6 → 7. Then 8 and 9 side by side; 10
after 9; 11 after 9. Then 12, and 13 last. The user can use T3 Code on
the phone through Home after 10, and drop Tailscale on the phone for it
after 11.

## Not in this milestone

- HTTPS, a network CA, certificates of any kind for phones. (Not
  blocked: 443 is free on every address.)
- Sign-in for what phones open (T3 Code's own auth): the real fix for a
  relay making up connections.
- The kakel for Android app, role `phone` on devices, and any TLS door
  for a phone key.
- Per-phone services or per-phone SSH. (Which relays carry an address
  is in: fixed decision 5.)
- Choosing the address ranges.
- iOS. The iOS WireGuard app reads the same code and should work; nobody
  tests it here.
- Full tunnel, exit node, reaching the internet or the LAN through a
  relay, phone to phone, SOCKS ports for phones.
- UDP services, IPv6 in the tunnel.
- Switching between Home and picard by itself (the stock app can't).
- One shared stream from kakel to relay for many phone connections.
- Adding phones from a `kakel -serve` or the command line: only a kakel
  holding the admin key adds them.
- Copy to clipboard, Copy as a file, and code expiry.
- Replacing Tailscale for RDP, the iPad or family devices.

## Review round

Changed on 2026-12-14 after a review of this plan, each point checked
against main 8e5e048f first:

- **Home Wi-Fi in "Done when"** (new step 5) and in the user's final
  run. The add page probes each relay from outside (`wgprobe`, another
  relay handshakes with it) and from this Wi-Fi (`wgtest`), and asks
  for a public host when a relay's roster address is private
  (`relay/networklan.go` allows one). `RelayWG.Host` holds it.
  `TestPhones` covers the private address and both probe outcomes.
- **Which relays carry each address** (fixed decision 5, the user's
  call): `PhoneAddr.Via`, new entries Home only, checked by the relay
  and again by the kakel (check 2); shown as chips in Phone addresses
  with picard's warning; the add page lists what picard carries.
- **`check()` refuses only duplicates** (IDs, WireGuard keys, phone
  addresses, service addresses). Everything else is skipped by readers
  and limited where entries are made. A test proves a roster with
  out-of-range entries still verifies.
- **`Phone.Relays` dropped**: every relay with a WireGuard key takes
  every phone. New admin action **This relay's WireGuard key changed**.
  Show the codes again works for a skipped tunnel.
- **Lost keeping kakel**: Give it a new key works on any admin kakel and
  moves `keptBy`; removing a device offers new keys for the phones it
  kept, in the same version; an older admin kakel's remove doesn't.
- **Peers by diff**, not `replace_peers=true`; `wgtest` peers kept
  apart in `10.98.97.0/24`; `IpcSet` outside `s.mu`.
- **`WrapForAll` and `whoLocked` skip roles they don't know**, in issue
  3, so role `phone` stays an open choice for the Android app.
- **Issue 2 adds the go.mod lines itself** and depends on 1; issue 4
  now follows 2.
- **Memory on picard**: 256 KiB buffers per connection each way and a
  64 MiB shared cap, tested.
- **`MTU = 1280`** in the QR; a 5 MB download over mobile data in check
  B; `DNS =` and `MTU =` lines in the spike configs; the user opens UDP
  51821 (spike) and 51820 in picard's provider panel, the agent does
  ufw.
- **Chrome as it comes** ("Always use secure connections" left as is)
  for checks A and B; check A also at `http://10.98.99.2` through the
  home spike; check B notes what a bare `.kakel` name does.
- **Window Log**: at most one line per phone, address and reason a
  minute.
- **Nits**: issue 5 split into engine/peers/flag (5) and test
  doors/status/limits (6), 13 issues in all; the older-admin test in
  issue 10 builds main 8e5e048f with `git worktree add`; USAGE.md says
  to toggle the tunnel after the home IP changes.

### Re-check, 2026-12-14

A second look at the changed plan, each point checked against main
8e5e048f:

- **Relays get their WireGuard key into the roster first** (was
  blocking). Before, `Relay.WireGuard` was written in the same version
  as the first phone, so `wgprobe` had no key to target and an address
  added before any phone had no relay key for `Via`. Now an admin kakel
  writes a relay's key, port and `Host` in a roster version of its own
  as soon as it sees the relay's `wireguard` door answer: from the
  Relays section (**Add to the network**), or as step 0 of Add a phone
  and Add an address, in the unlock those already ask. "Done when" step
  2 does it before the first address. An address whose `Via` names no
  relay running WireGuard is refused with a sentence, not saved empty.
  Issues 3, 6, 9, 10 and "Order" say so.
- **"Not public" is wider than `lanPrivate`.** `relay/networklan.go:23`
  uses `IsPrivate()` and leaves out loopback and link-local. New
  `network.NotPublic` also covers CGNAT `100.64.0.0/10` (Tailscale),
  link-local, loopback, `.local`/`.lan`/`.home.arpa`/`.internal`,
  single-label names, and names resolving into any of those. `wgprobe`
  refuses an endpoint that resolves into them on the probing relay.
  `TestPhones` (a) adds a `100.x` case.
- **One helper decides who reads the data key**: `network.ReadsData`
  (admin or server), used in `WrapForAll` (`network/datakey.go:157`),
  `Approve` (`netmember/steps.go:297`) and `mendKeysOn`
  (`netmember/steps.go:441`–449). Fixing only `WrapForAll` would have
  left the other two wrapping for a `phone` device. Issue 3's test
  covers all three.
- **Address forms**: `check()` compares `Unmap()`ed, zone-less
  addresses; readers skip any phone or map address that isn't plain
  IPv4 (`Is4()`).
- **`Via` keys are read one by one**: an unknown key is ignored, not the
  entry. The readers' list and "Dangling is allowed" now agree.
- **The "from this Wi-Fi" test dials the phone's endpoint**
  (`Host:Port`), not the relay's LAN address; `TestPhones` (b) asserts
  where the probe went.
- **Nits**: `wgprobe` is capped (one at a time per caller, 6 a minute,
  5 s, refuses the probing relay's own loopback and LAN, a fresh key per
  probe living 60 s as a `wgtest` peer reaching only `.1`); "Security,
  said plainly" says a compromised picard can withhold a newer roster
  from a kakel that reaches only picard, as with device removal today;
  check 2 refuses on a control socket still on the old pin after
  **Replace the relay certificate** until the kakel reconnects, and
  issue 7 tests that it heals; the default carriers for new rows are
  saved by relay key in a `phoneSettings` record and named in the UI,
  not taken from the roster's relay order.
