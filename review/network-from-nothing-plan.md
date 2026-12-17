# A network from nothing: one UDP port, no relay server, and shared secrets

Drafted 2026-12-17 against main ecdc970b, for issue #457. A proposed
milestone, "A network from nothing". Claims about today's code were
checked on main and name their file. The transport was tried first: see
"The trial".

## The goal

Somebody who has never heard of relays, rosters or fingerprints installs
kakel on a computer at home, and ends the day with a network: computers
in several places, on Windows and Linux, that open windows on each other
and share machines, SSH keys and secrets. They forward one UDP port in
their router. They rent nothing, start no server by hand, and copy no
fingerprint or token.

**Done when** the goal test (issue 1) passes, and the user has made
their own network this way, with no TCP port open at home.

## The short version

- **A kakel at home is the hub.** The hub is where your kakels and
  phones meet. It is a switch in kakel, not a program to run.
- **One UDP port carries it all.** Phones keep WireGuard. Kakels use
  QUIC, the encrypted protocol over UDP that browsers use for HTTP/3.
  Both share one port. The hub opens no TCP port for this.
- **Strangers get no answer.** A port scan can't tell that the hub is
  there.
- **"Relay" now means one thing**: the HTTPS server that shows shared
  windows to people in a browser. Your own network has hubs.
- **One line of text is all that is copied** to add a computer.
- **Secrets can be synced** between laptops and desktops. They stay
  sealed with a key that only an unlocked secrets store holds. The hub
  can't read them, and neither can a server.
- Today's network relays, TCP and a second one on a rented server keep
  working. They are the choice for those who need a way through networks
  that block UDP.

## Two things that were both called "relay"

| | **Hub** | **Relay** |
|---|---|---|
| For | your own computers and phones | other people, and kakels outside your network |
| Reached with | kakel, or the WireGuard app | a web browser, or kakel |
| Needs | one UDP port forwarded at home | a server with a domain name and HTTPS (TCP 443) |
| Runs | inside a kakel that stays on | `kakel -relay` on a server |
| Without it | your computers reach each other only at home | you can't share a window with a link |

Sharing a window with a link still needs a relay, because a browser must
load a page over HTTPS. The Sharing pane says so in one sentence when
somebody with only a hub tries it. Nothing in a network needs a relay.

Today's `kakel -relay -network-listen` is a hub run on its own. The flag
keeps working, and the docs call it "a hub on a server".

## The day, from nothing

Robin has a Windows desktop at home that stays on, a Windows laptop, a
Linux workstation at the office and a small Linux box in a cabin, behind
a mobile router. Robin knows how to install a program and has the
router's password.

### 1. The first computer

Robin installs kakel on the desktop and opens **Settings › Network**.
With no network, the page says what it is for before it asks anything:

> **Your computers, together.** Open terminals and files on any of your
> computers from any other, wherever they are. They share your saved
> machines, and your secrets if you want.
>
> **Make a network** · **Join one** · **Recover one**

**Make a network** is a page of steps, with gunim's step indicator.

**Step 1, Name.** "Home" is filled in.

**Step 2, Where do your computers meet?** One sentence: *One computer is
the hub: the others find each other through it. Pick one that stays on.*

- **This computer** (picked). Below it, what that means here:
  *kakel must be running, and Robin signed in. While this computer sleeps
  or is off, the others reach each other only when they are in the same
  place.* Two ticks: **Start kakel when I sign in** (on) and **Keep this
  computer awake while kakel runs** (off).
- **Another computer**: "One without a screen, or one I'm not at." It
  shows a line to run there (see "The hub on a server") and a field for
  the line that comes back.

**Step 3, Away from home.** The step that needs the router, so it can be
skipped: **Later, only use it at home** goes on, and the Network page
keeps a line, *Works at home only. Set up away from home…*

It says: *To be reached from elsewhere, your router must pass one port on
to this computer. Open your router's page and add a port forward:*

| | |
|---|---|
| Protocol | UDP |
| Port from outside | 41873 |
| To computer | 192.168.1.20 (this one) |
| To port | 41873 |

with **Copy** on each, and **Open the router's page**
(`http://192.168.1.1`, the gateway kakel already finds for Direct at
home). kakel picks a random free port between 20000 and 32000 once, and
keeps it. A fold, **What is this?**, explains a port forward in four
sentences, and says to give this computer a fixed address in the router.

Then one field: **Your home's name or address on the internet**. The
help under it says where to find it: *Most routers can give your home a
name that follows it when the address changes, often called DDNS. With
no name, use the address the router's page calls WAN or internet.*
kakel checks what is typed as it is typed, without asking anybody:

- A private address: *That is an address inside your home. Use the one
  the router shows for the internet.*
- 100.64.0.0/10: *Your internet provider shares this address between
  many customers (CGNAT), so a port forward can't work. Ask them for a
  public address, or put the hub on a server.*
- A number and not a name: *This works until your provider changes the
  address. Computers away from home then can't find the hub. A name
  avoids that.*

**Step 4, Your way back in.** The recovery code, shown once, with
**Copy** and **Print…**, and a tick: *I have written it down*. If there
is no secrets store yet, kakel makes one here, as today.

**Step 5, Done.** *Home is ready. Now add your other computers.* with
**Add a computer…** A line says whether the way in from outside is
known to work. It starts as *Nobody has come in from outside yet*, and
turns into *Reached from outside, today 14:02* by itself (see "Does the
forward work?").

On Windows the firewall asks once, when the hub starts. kakel says so
just before, as it does for Direct at home.

### 2. The laptop, at home

On the desktop, **Add a computer…** shows one line of text and its QR
code, as today. Robin sends the line to the laptop, in any chat or mail.
It works once, for 15 minutes.

On the laptop, Robin installs kakel, opens it, and pastes the line into
**Join one** or the launcher. One page then asks three things, all
changeable later:

- **Let my other computers use this one** (on). This turns Everything
  on, for this network's kakels only. Today a laptop or desktop joins
  with Everything off, so its card shows but nothing opens on it.
- **Share these machines with my computers**: the servers saved here,
  ticked one by one (as today).
- **Sync secrets with my computers** (on if the network syncs them; not
  shown for a server).

The desktop then asks: *Let robin-laptop in?* with a short check. Today
both screens show a long SHA256 fingerprint to compare. Both now show
the same **four words**, made from the joining kakel's key and the
invite, with the fingerprint in a fold. *The same four words are on
robin-laptop's screen: anchor lemon quiet stone.* **Let it in** or
**Refuse**.

The laptop's card is under Your kakels on both. **Open Window** works.

### 3. The office workstation, from the office

Robin makes the invite on the laptop, at the office. Any laptop or
desktop in the network can. The invite holds the hub's public name and
its addresses at home. The workstation tries them together and comes in
over UDP. This is the first time anybody came in from outside, so the
hub's line turns to *Reached from outside*, and everybody sees it.

If the office blocks UDP, the join says: *Home didn't answer. Either its
hub is off, its port isn't forwarded, or this network blocks UDP. Try
once with this computer on your phone's hotspot: if that works, this
network blocks UDP.* The page links to "When a network blocks UDP".

### 4. The box in the cabin

It has no screen. Over SSH, or with a keyboard once:

    curl -fsSL <install.sh> | sh
    kakel -serve -install -network-join '<the line>'

It prints the four words, and Robin lets it in on the laptop. Nothing is
forwarded at the cabin: it calls out to the hub and stays connected, so
a mobile router with a shared address is fine. From the laptop, **Open
Window** on the cabin's card opens a shell there. *Show to your kakels*
on the cabin opens its LAN's machines too, as today.

### 5. The phone

**Add a phone…** shows one code for the hub. The relay's WireGuard is
already in the network, as the hub's port is the same one. There is no
"Add to the network" step and no question about a public name: step 3
answered it.

### 6. The bad days

| What happens | What Robin sees, and does |
|---|---|
| The desktop is off | Cards say *Can't reach the hub, last seen 18:40*. At home the others still reach each other. Away they can't. Turn it on. |
| The home's address changed and there is no name | The same. At home, type the new address on the Network page. Away, see "The hub's address changed". |
| The desktop dies | On the laptop: **Make this computer the hub**, and point the port forward at it. The others and the phone notice nothing (see "The hub moves"). |
| The laptop is stolen | On any other: **Remove from network…**, as today. It now also lists the synced secrets the laptop could read. |
| All are lost | A new kakel, **Recover one**, with the paper code. It brings back machines, and secrets too. |

## The hub on a server

For a home server, a NAS or a rented box:

    kakel -serve -hub 41873 -hub-name home.example.net -install

`-hub` takes the UDP port, and 0 picks one and keeps it. It prints what
to forward, and one line that starts `kakelhub1.`. That line holds the
hub's addresses, its fingerprint and its claim token, which are the
three things copied by hand today. Pasted in step 2 of **Make a
network**, it claims the hub. A hub in no network prints a new line at
each start, and `kakel -hub-claim` prints one on request.

`kakel -serve` runs on Linux. On Windows the hub runs in the desktop
kakel, with its window closed and the tray icon there. A kakel with the
tray turned off ends with its last window, and the hub with it, so the
hub switch turns the tray on, and says so.

## How it works

### QUIC and WireGuard on one port

`NetworkServer.Serve` takes any `net.Listener` (`relay/network.go`), and
`NetworkClient.Dial` any dialer (`relay/netclient.go`). So the hub gets
a listener that hands out QUIC streams, and the client a dialer that
opens one. All that runs inside stays as it is: the TLS with both
certificates, the doors, the WebSockets, the limits, and how a removed
kakel is cut off.

- **The socket.** WireGuard's own bind keeps the socket. A wrapper
  around its receive functions takes out the datagrams that are for
  QUIC, and QUIC sends through the same bind. The bind answers from the
  address the caller sent to, which a computer with two networks needs.
- **Telling them apart, and staying silent.** Each QUIC datagram starts
  with an 8-byte tag: an HMAC-SHA256 of its first 32 bytes, with a key
  made from the hub's certificate pin. A datagram whose tag is right
  goes to QUIC. All else goes to WireGuard, which answers nobody it
  doesn't know. The pin is in the roster and in invites, so only your
  kakels, those invited and those removed since can make a tag. Today's
  TLS server name is made from the pin too, but travels in the clear.
  The tag is a door, not a lock: what keeps people out is the two
  certificates behind it.
- **QUIC's own handshake** checks the hub's pin, and asks for the
  kakel's key, as the TLS inside does again. Version answers are off.
  There is no early data (0-RTT), as it can be replayed.
- **One QUIC connection** per kakel and hub, a stream for each thing
  carried. A stalled copy doesn't hold up typing. A keep-alive every 15
  seconds holds the router's mapping open.
- **Limits.** The hub holds 256 QUIC connections, 8 per key and 4 per
  address that has not finished its handshake. It sends at most three
  times what an unproven address sent, as QUIC demands, so it is no use
  for flooding others.
- **Size.** Datagrams of at most 1280 bytes with the tag, which pass
  nearly everywhere.
- **The library** is `github.com/quic-go/quic-go`. It is not linked into
  the web client (`//go:build !js`).

Why not WireGuard for kakels too: the hub would have to know each
kakel's WireGuard key beforehand, also that of one that is only joining.
Two kakel programs on one computer, as `kakel -relay-pipe` beside the
window, would fight over one key. And each byte would pass a second TCP
in memory. QUIC needs no new key at all.

### The trial

A small program, run 2026-12-17 on the development machine (Linux,
loopback, load average 7, quic-go 0.66.0, the wireguard-go kakel uses):

- WireGuard and QUIC both worked on one socket of wireguard-go's default
  bind, and WireGuard still did after the QUIC copy.
- The QUIC handshake with both certificates took 1.7 ms.
- A caller with the wrong tag got no answer, nor did junk of 1, 148 and
  1200 bytes.
- An echo of 512 MiB ran at 84 MB/s (about 670 Mbit/s) in each direction
  at once. That is more than most homes send. At home, kakels go direct
  and don't pass the hub.
- It builds for Windows. It was not run there, nor over a real network.
  Issue 2 does both before anything is built on it.

### What the roster says

`network.Relay` gets one field, `udp`:

    type RelayUDP struct {
        Port  int      // the one port, WireGuard's too
        Hosts []string // public names or addresses, best first
        LAN   []string // the hub's addresses at home
    }

- `Address` stays the entry's name in the roster, the outbox and the
  settings. For a hub with no TCP it is `<public name or LAN
  address>:<port>`, and `noTCP` is set, so nobody dials it over TCP.
- An older kakel keeps the new field and signs it on
  (`TestUnknownRosterFieldsAreCarried`), but it dials the address over
  TCP and can't reach the hub. Every kakel in a network with a hub needs
  this release. The invite's prefix becomes `kakelnet2.` when the
  network has a hub without TCP, so an older kakel says *needs a newer
  kakel* (`ParseInvite`) and not *can't be reached*.
- `hub` is the device ID of the kakel that runs it, empty for a hub on
  its own. The card of that kakel shows a hub mark, and **Remove from
  network…** on it first asks where the hub goes.

### Which way first

A kakel starts all ways at once, with the LAN addresses and UDP first
and TCP 500 ms later, when the entry has TCP. The first whose
certificate matches wins, and the others close. What won last time on
this network is tried first next time. A network that blocks UDP then
costs half a second, not ten.

When the computer wakes or its address changes, the old QUIC connection
is given 2 seconds to answer, then a new one is made. `NetStay.Nudge`
does this for the control socket today.

### The hub inside kakel

`app` starts a `relay.NetworkServer` on the folder
`conf.Private()/hub/`, with the files a relay keeps today. One kakel
runs at a time per user (FEATURES.md, "In the tray"), so there is one
owner of the port. The kakel beside it reaches its own hub over
loopback, as the others do, so there is no second path to test.

- **It claims itself.** The app makes the claim token and uses it at
  once, in memory.
- **A restart** for an update takes the hub away for some seconds. The
  others come back by themselves, as after a relay's restart. The
  running shells are in the holder or the app, as today.
- **A port in use**, or a firewall, is said on the Network page in a
  sentence, and logged. With ufw on, the page shows the `ufw allow`
  line. It never changes a firewall itself.
- **Quit kakel** on a hub asks: *This computer is Home's hub. While
  kakel is closed, your computers can't reach each other from
  different places.*

### Does the forward work?

With no other server, nobody outside can try the port. Three signs, best
first:

1. **Somebody came in.** The hub notes when a tagged, finished handshake
   came from an address that is not private and not the home's own. That
   is proof. The page says when.
2. **Another hub or relay of the network** tries it, as `wgprobe` does
   today for phones, when there is one.
3. **The phone.** The page offers: *Try it now: put a laptop on your
   phone's hotspot and open kakel*, or add a phone and turn Wi-Fi off.

kakel asks no outside service for the home's address. It says so in the
docs, as the user may wonder.

### The hub's address changed

Kakels at home find the hub on the LAN and take the new address from
the roster, where an admin kakel writes it. Those away hold the old one.

- With a DDNS name there is nothing to do: kakel looks the name up again
  at each try.
- With a bare address, kakels away can't be told. The page warned of
  this in step 3. The way back is **Give the hub's new address** on the
  kakel away: one field, on the card that says the hub can't be reached.
  It is safe to type a wrong one, as the pin decides. On a server it is
  `kakel -serve -hub-at <address>`.

### The hub moves

A hub has two keys: its certificate's and WireGuard's. If both move with
it, a kakel or phone away sees the same name, port and keys, and notices
nothing. So:

- **Move the hub here…** on another laptop or desktop copies both keys
  over the encrypted connection between the two kakels, starts here,
  stops there, and writes the roster. The page then says to point the
  port forward at this computer.
- **The old hub is dead.** Its keys are also kept in the network, as a
  record `hub-keys` sealed for the admin kakels' vault keys and the
  recovery code (see "Who can open them"). **Make this computer the
  hub** takes them from there, after an unlock. With the record, config
  comes back from this kakel's own copy, as a refilled relay's does
  today.
- **A stolen hub.** Its thief holds those keys. Removing that kakel
  makes new ones. Kakels away can then only learn them through another
  hub, or a new invite, and phones need new codes. The dialog says so
  with the number of kakels and phones.

### A second hub

Two homes can each have one. Today's **Add a relay…** becomes **Add a
hub…**, with *On one of your kakels* and *On a server*. For one of your
kakels, kakel does it over the network: a switch, a port, a public name.
The home relay and picard are two hubs in these words.

### When a network blocks UDP

Said once in the docs, and linked from the errors. Three ways out: the
phone's hotspot; a hub on a server that also listens on TCP
(`-network-listen`, as picard's); or TCP at home too, for those who want
it. kakel never suggests opening TCP at home by itself.

## Syncing secrets

### What the user sees

In **Secrets**, and in Settings › Network, one switch: **Sync with my
computers**. With it on:

- Passwords and notes are the same on each laptop and desktop that has
  it on. A change is there within seconds when both are open, and
  otherwise when the other next unlocks.
- Each item's menu has **Keep on this computer only**, and its row then
  shows that it is.
- Unlocking stays each computer's own matter: its own SSH key or
  passphrase, and its own time before it locks.
- A server never gets them. Keys for servers are lent or carried, as
  today.

Turning it on for a computer, beside the first, asks on one that has it
and is unlocked: *Give robin-laptop your secrets? It can then read all
42.* When an invite has the tick, letting the kakel in asks both at
once.

**The first time both have some**, equal ones become one. Two with the
same name and user but another value are both kept, the second named
after its computer, *GitHub (robin-laptop)*. Nothing is overwritten. A
line says *31 added here, 2 kept twice*.

**Two changes to the same one**, made apart: the later wins, and the
other is kept beside it as an item of its own, as above. Today's records
drop the loser into the Window Log, which is wrong for a password, and
a secret must never be written there.

**Deleted on one** is deleted on all. It stays 30 days under **Recently
deleted**, and can be put back.

### What is synced

| Kind (`secrets/vault.go`) | Synced |
|---|---|
| `password`, `note` | yes |
| the key file a password or passphrase opens (`File`) | no: a path is this computer's own |
| `passphrase` | no, in this milestone. It opens a key file that is only here |
| `network-admin-key`, `carried-ssh-key` | never: each belongs to one kakel |
| `phone-key` | yes: any laptop can then show a phone's codes again |

### Who can open them

The network's data key is not enough. Every kakel holds it, servers too,
and it works while the vault is locked. So secrets have a seal of their
own inside the network's:

- **A vault key** (X25519) per laptop or desktop. Its private half is an
  item in that computer's vault. Its public half is in the kakel's own
  device record, signed by its device key.
- **One secrets key** (32 random bytes) for the network. A shared record
  `secrets-key` holds it, wrapped with HPKE for each vault key let in,
  and for the recovery code's box key. Each vault that opens it keeps
  it.
- **A record per secret**, kind `secret`, with a random ID. Its body is
  the item, sealed with the secrets key, with the network, the ID and a
  count that only rises as additional data.

The rules that follow:

- **A locked laptop that is stolen** gives its thief the device key, not
  the secrets. The thief could write a record with a vault key of its
  own and hope to be let in. So a vault key is never wrapped for by
  itself: somebody must say yes on an unlocked kakel, for each new
  vault key, also when a known kakel shows another one. The question
  says *its secrets key changed*.
- **A device key alone can't change or delete a secret.** It can write
  records of any shared kind. So a deletion is sealed with the secrets
  key as well. A record that doesn't open, or whose count is not above
  the one held, is not taken. It is logged by its ID, and written over
  with the copy held.
- **Removing a kakel** makes a new secrets key, seals every secret again
  and wraps the key for those left. The removed one has seen the old
  ones, so the dialog ends with the list: *It could read these 42.
  Change the important ones.* The list stays, with ticks, until it is
  dismissed. Removing needs the vault open already, for the admin key.
- **What the hub learns**: how many secrets there are, their rough
  sizes and when each changes. Bodies are padded to 256 bytes, 1 KiB, 4
  KiB or the next power of two.

### While locked

A locked kakel still takes the records and keeps them sealed in the
network's folder. At the next unlock they go into the vault. An edit
needs an unlocked vault anyway, and waits in the outbox sealed. When two
edits clash while every vault is closed, the loser's box is kept in the
winner's record until a kakel that is open makes an item of it.

Secrets stay entries in the vault's file, with the ID of their record,
so sign-in, Type, export and the lock work as they do. What was synced
last (the count of each, not its text) is kept in the sealed part of the
vault, so that an edit made here can be told from one that came.

A vault file written by an older kakel loses the fields it doesn't know,
as `contentsOf` reads it without keeping them. Losing **Keep on this
computer only** would then send a secret that was to stay. So the mark
is stored the other way round: an item is synced only when it carries a
mark that says so, and items that lost theirs are asked about once.

### Limits

A note may be 128 KiB. A hub takes 20,000 records and 64 MiB in all
today (`relay/networkstore.go`), machines included. kakel syncs at most
5,000 secrets, and says so past that.

## Security, said plainly

- **The open port.** Today a forwarded TCP port shows as open in a scan,
  and answers nobody without the pin. The UDP port doesn't show at all.
- **Two programs' code now reads strangers' packets**: the tag check,
  which is 40 bytes of HMAC, and WireGuard's, as before. QUIC's code
  sees only packets with a right tag.
- **The hub is a desktop** somebody also browses with. Its thief or a
  virus gets what a stolen kakel gets today, and the hub's keys. It
  can't read the config of others past what that kakel reads already,
  add a kakel, or pose as one.
- **The recovery code opens secrets.** It must, or a fire that takes all
  computers takes all passwords. Who has the paper and can reach the hub
  has everything. The page that shows the code says this when syncing
  is on, and turning syncing on for the first time says it too.
- **An invite** still needs a yes. Four words from a list of 2048 are 44
  bits. They are made from both the joining key and the invite's secret,
  which the hub never sees, so nobody in between can try keys until the
  words match.

## Moving from today

- Today's networks keep working with no change. A hub on a server with
  TCP gets `udp` in the roster when it runs `-wireguard-listen` of this
  release: kakels then use UDP through the port phones use, and TCP
  when that fails.
- The user's home relay: update the program, and close TCP 25589 in the
  router when every kakel is updated. The Network page says when none
  has used TCP for a week.
- Words in the app change from relay to hub on the Network page only.
  Old flags stay.

## The issues

Each is one pull request: the work, a review by an agent that didn't
write it, fixes, CI and `windows.yml` green, merge. UI is gunim's
widgets, and animates.

1. **The goal as a test.** `e2e`, on private displays: a desktop makes a
   network as its hub, a laptop and a `kakel -serve` join, one over a
   path with UDP only. Open a window each way, sync a machine and a
   secret, remove one, kill the hub and make another the hub with the
   same keys. The test fails if the hub has a TCP port open beyond
   Direct at home's. Depends on nothing.
2. **QUIC beside WireGuard.** The shared bind, the tag, the listener,
   the dialer, the limits. Tests: a stranger gets no byte; a removed
   kakel is cut off; phones work during a copy; a lost path heals.
   Measured on Windows, and from outside through a real router.
   Depends on nothing.
3. **The way to a hub.** `udp` in the roster and invites, all ways at
   once, waking and roaming, `kakelnet2.`, the errors in words. Depends
   on 2.
4. **The hub in kakel.** Start, stop, claim itself, the tray, sleep,
   quitting, firewalls, `kakel -serve -hub`, the `kakelhub1.` line.
   Depends on 3.
5. **Make a network, step by step.** The page of steps, the router step,
   the checks on the address, *Reached from outside*. Mockups first,
   shown to the user. Depends on 4.
6. **Join in one page.** The three questions, Everything for the
   network's kakels only, the four words, `-network-join` on a server.
   Depends on 3.
7. **Hub and relay.** The words everywhere, WORDING.md, the Sharing
   pane's sentence. Depends on 4.
8. **The vault key, and the hub's keys kept.** The vault key, asking
   before it is used, `hub-keys`, Move the hub here, Make this computer
   the hub, the new address by hand. Depends on 4.
9. **Secrets records.** The secrets key, sealing, clashes, deletions,
   removal, recovery. No UI. With a fuzz test on what a hostile kakel
   can write. Depends on 8.
10. **Secrets in the app.** The switch, the question, the first merge,
    Keep on this computer only, Recently deleted, the list after a
    removal. Depends on 9, 6.
11. **The docs, and a stranger's try.** USAGE.md gets "Your first
    network", written for Robin. An agent that has read nothing else
    follows it on fresh machines, Windows and Linux, and what stops it
    is fixed. Then the user does it. Depends on all.

Order: 1 and 2 first, side by side. Then 3, then 4 and 6. Then 5, 7 and
8. Then 9, 10 and 11. After 5 the user can make their network with one
UDP port. Secrets come after.

## Left out

- **Asking the router to forward the port by itself** (UPnP, PCP). Many
  routers have it off, and it lets any program on the network open
  ports. Can be added to step 3 as a button.
- **Reaching a home behind a shared address (CGNAT)** with no server.
  It needs somebody outside to introduce the two.
- **A hub on macOS**, as kakel has no macOS release (#62).
- **Syncing themes, shortcuts and layouts.**
- **Secrets on servers**, and for several people.
- **Installing kakel on a saved server from the app.** It would save the
  SSH step for the cabin. Worth its own plan.

## Decisions for the user

1. **The word "hub"** for the place your computers meet, with "relay"
   kept for the web server that shares windows. Recommended.
2. **The recovery code opens synced secrets.** Recommended: without it,
   losing every computer loses every password. The other choice is to
   say clearly that they can't be recovered.
3. **Sync everything, or pick?** Recommended: the switch syncs all
   passwords and notes, and single ones can be kept out.
