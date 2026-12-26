# A network from nothing: one UDP port, no relay server, and shared secrets

Drafted 2026-12-17 against main ecdc970b, for issue #457. A proposed
milestone, "A network from nothing". Claims about today's code were
checked on main and name their file. The transport was tried first: see
"The trial". Three independent reviews then checked it: a newcomer's
day, the network design, and the secrets. A fourth checked the rewrite.
Their fixes are in this version, listed under "What the reviews
changed".

## The goal

Somebody who has never heard of relays or fingerprints installs kakel on
a computer at home, and ends the day with a network: computers in
several places, on Windows and Linux, that open windows on each other
and share machines, SSH keys and secrets. They forward one UDP port in
their router. They rent nothing, run no separate server program, and
compare no long fingerprints.

**Done when** the goal test (issue 1) passes, and the user has made
their own network this way, with no TCP port open at home.

## The short version

- **A kakel at home is the hub.** The hub is where your kakels and
  phones meet. It is a switch in kakel, not a program to run.
- **One UDP port carries it all.** Phones keep WireGuard. Kakels use
  QUIC, the encrypted protocol over UDP that browsers use for HTTP/3.
  Both share one port. The hub needs no TCP port.
- **Strangers get no answer** from the hub.
- **"Relay" now means one thing**: the HTTPS server that shows shared
  windows to people in a browser. Your own network has hubs.
- **One line of text is all that is copied** to add a computer.
- **A dead hub is replaced from any laptop or desktop.** The others
  find the new one by themselves, if the home has a name on the
  internet.
- **Secrets can be synced** between laptops and desktops. Only an
  unlocked secrets store opens them. The hub and your servers can't.
- Today's network relays, TCP and a second one on a rented server keep
  working, for those who need a way through networks that block UDP.

Words used below. The **roster** is the signed list of your kakels, and
only a laptop or desktop can change it. The hub's **pin** is its
certificate's fingerprint, which the roster names. The **door key** is
a random key that never changes, and that the hub's port asks for before
it answers anybody. The **secrets store**
is today's vault. A **claim token** proves that a new hub is yours.

## Two things that were both called "relay"

| | **Hub** | **Relay** |
|---|---|---|
| For | your own computers and phones | other people, and kakels outside your network |
| Reached with | kakel, or the WireGuard app | a web browser, or kakel |
| Needs | one UDP port forwarded at home | a server with a domain name and HTTPS (TCP 443) |
| Runs | inside a kakel that stays on | `kakel -relay` on a server |
| Without it | your computers reach each other only at home | you can't share a window with a link |

One program can be both. The owner's two machines, in these words:

| | Is | Reached with |
|---|---|---|
| the box at home | a hub | UDP, and TCP until it is closed |
| picard | a hub **and** a relay | UDP and TCP as a hub, HTTPS as a relay |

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

- **This computer.** Picked, unless it has a battery. Then the page
  says: *A laptop makes a poor hub: when you take it with you, the
  others lose each other.*
- **Another computer of mine**, one without a screen or one I'm not at.
  See "The hub on a server".
- **Later.** The computers work together at home only, as long as this
  one is on. The hub can be chosen or moved any time.

For this computer it goes on: *kakel must be running, and you signed in
to Windows. After a restart, sign in once.* Two ticks: **Start kakel
when I sign in** (on) and **Keep this computer awake** (on, while it has
mains power). The second has a line: *Without it, Windows puts the
computer to sleep when nobody uses it, and nobody can reach it.*

**Step 3, Away from home.** This step needs the router's password.
**Skip, only use it at home** goes on, and the Network page keeps a
line, *Works at home only. Set up away from home…*

It says: *To be reached from elsewhere, your router must pass one port on
to this computer. Open your router's page and add a port forward:*

| | |
|---|---|
| Protocol | UDP |
| Port from outside | 24873 |
| To computer | 192.168.1.20 (this one) |
| To port | 24873 |

with **Copy** on each, and **Open the router's page**
(`http://192.168.1.1`, the gateway kakel already finds for Direct at
home). kakel picks a random free port between 20000 and 32000 once, and
keeps it. A fold, **What is this?**, explains a port forward in four
sentences, and says to give this computer a fixed address in the router.

Then two fields:

1. **The address your router shows for the internet**, often called WAN.
   It is asked for first because it tells whether this can work at all:
   - A private address: *Your router sits behind another router. Forward
     the port in that one too.*
   - 100.64.0.0 to 100.127.255.255: *Your internet provider shares one
     address between many customers (called CGNAT), so a port forward
     can't work. Ask them for a public address, or put the hub in
     another of your places, or on a server.*
   - None, or only IPv6: the same two ways out. The hub also answers on
     IPv6, but many networks away from home don't have it.
2. **Your home's name on the internet.** *Addresses change. A name that
   follows yours is often called DDNS, and most routers can give you
   one, free.* A link opens a short guide. kakel looks the name up and
   compares it with the address above. **I have no name, use the
   address** is there, and says what it costs: *When your provider
   changes the address, computers elsewhere can't find home, and you may
   have to visit them.*

**Step 4, What to share.** The same page a joining computer gets, all
changeable later:

- **Let my other computers use this one** (on). It turns Everything on
  for this network's kakels alone. Today only `kakel -serve` does that,
  so a laptop's or desktop's card shows, but nothing opens on it.
- **Share these machines**: the servers saved here, each with a tick (as
  today).
- **Keep my passwords and notes the same on my laptops and desktops**
  (off; see "Syncing secrets"). It says what it means for the paper in
  the next step.

Without a secrets store, a page first asks for **a passphrase for your
secrets**. kakel keeps the key that changes the network there. Today
this comes as a surprise question in the middle.

**Step 5, Your way back in.** The recovery sheet: the code, the home's
name and port, and the door key as 16 letters in groups of four. When one of these
changes, kakel says that the sheet is old and offers a new one. **Copy**, **Save as a
file…**, and a tick: *I have it on paper*. It says: *This opens your
network if every laptop and desktop is lost, as long as one other
computer of the network, or a backup file, is left.* **Save a backup…**
is beside it (see "Everything is lost").

**Step 6, Done.** *Home is ready. Now add your other computers.* with
**Add a computer…** A line says whether the way in from outside is
known to work. It starts as *Nobody has come in from outside yet*, and
changes by itself (see "Does the forward work?").

On Windows the firewall asks when the hub starts. kakel says so just
before, and looks afterwards: a home network that Windows calls
*Public*, or a No given earlier, blocks the hub with no new question.
The Network page then names the cause and the setting to change.

### 2. The laptop, at home

On the desktop, **Add a computer…** shows one line of text and its QR
code, as today. Robin sends the line to the laptop, in any chat or mail.
It works once, for 15 minutes.

On the laptop, Robin installs kakel, opens it, and pastes the line into
**Join one** or the launcher. It asks for a passphrase for the secrets,
if there are none yet, and shows step 4's page. *Passwords and notes* is
there only when the network syncs them.

The desktop then asks: *Let robin-laptop in?* Today both screens show a
long fingerprint to compare. Now the laptop shows **four words**, and
the desktop asks which of three sets the laptop shows: *anchor lemon
quiet stone*, one of two others, or **None of these**, which lets
nobody in and says why that matters. Picking makes somebody look. The
fingerprint is in a fold on the laptop's page. If the laptop asked for the secrets, a tick of
its own says *Also give it my 42 passwords and notes*.

*As built (#467):*

- The button is **Join a network**, beside **Create a network**. The invite, the
  passphrase and what to share are on one page, with one **Join**. The parts are
  those of Create's steps.
- What is shared has to be said before it happens. So a link, the launcher and
  `kakel -network-join` fill the page in, and the user clicks **Join**.
- The question on the desktop has no fold with the fingerprint: two things to
  compare are one too many.
- *This computer will be the hub* in Join (see "Other ways to start") isn't
  built. A server, or a computer moved to with **Move the hub here…**, can be it.
- A kakel closed while its join waits goes on with the same join, and the same
  words, when it opens again. It ends with the invite. Only where no hub can be
  asked whether there was a yes does it wait longer, a day at most.
- The computer that made the invite keeps it on disk until it is answered, closed or
  run out, in a file that only the user can read, as it always did. So the question
  comes again after a restart, also where the hub itself started anew.
- The hub tells each kakel who came in from outside last and when (`relay/hubaway.go`,
  the event `away`), so everybody's page says *Reached from outside*. No address is
  sent, and which phone it was is told to laptops and desktops alone. A kakel of
  beta.32 passes the event by. A relay of its own (`kakel -relay`) doesn't send it: it
  can't tell home's own address, which some routers put on visits from home.
- Nothing stops an invite that was swapped whole for one to a stranger's network. The
  new computer says to leave if nobody let it in. A laptop or desktop has shared its
  ticked machines, and the use of itself, by then: that happens the moment it is let
  in. Whether it should wait for a yes on the new computer is still to be decided.
- A server leaves with `kakel -network-leave`. An invite to another network than the
  one it is in is an error that says so.
- Cancel doesn't wait for the hub: kakel goes on telling it for 20 seconds beside all
  else.
- A laptop or desktop joins with a vault key made on the page (#472), in the
  enrolment that the four words cover. The computer that lets it in keeps it, so it
  asks no more words when the new one asks for the synced secrets. A join that
  fails, is cancelled or is given up takes its admin key and vault key out of the
  secrets again, also after a restart (`network-join.json`).

The laptop's card is under Your kakels on both. **Open Window** works in
both directions.

### 3. The office workstation, from the office

Robin makes the invite on the laptop, at the office. Any laptop or
desktop in the network can. The invite holds the hub's public name and
its addresses at home. The workstation tries them together and comes in
over UDP. This is the first time anybody came in from outside, so the
hub's line turns to *Reached from outside*, and everybody sees it.

If the office blocks UDP, the join says: *Home didn't answer. Either its
hub is off, its port isn't forwarded, or this network blocks UDP. Try
once with this computer on your phone's hotspot: if that works, this
network blocks UDP.* The join can be finished on the hotspot. Back on
the office's network the workstation then stays cut off, and kakel says
so, with the ways out under "When a network blocks UDP".

### 4. The box in the cabin

It has no screen. Over SSH, or with a keyboard once:

    curl -fsSL <install.sh> | sh
    kakel -serve -install -network-join '<the line>'

It prints the four words, and Robin lets it in on the laptop. Two things
change for this. `-install` starts the service itself, where today it
prints commands to type (`app/serviceunit.go`), and prints one `sudo`
line when the service would stop as Robin logs out. And kakel gets a
Linux arm64 release, as such boxes are often a Raspberry Pi, which
`install.sh` refuses today.

Nothing is forwarded at the cabin: it calls out to the hub and stays
connected, so a mobile router with a shared address is fine. From the
laptop, **Open Window** on the cabin's card opens a shell there. *Show
to your kakels* on the cabin opens its LAN's machines too, as today.

### 5. The phone

**Add a phone…** first asks what the phone is for, when nothing is set
up for it: *A phone opens web pages and SSH on your computers. Pick
what*: the ports offered now, and a field for one more. Then it shows a
code for the WireGuard app. The hub's WireGuard is in the network from
the start, so "Add to the network" is gone.

Some home routers don't send a connection to the home's own name back
in. kakel tries this from the computer at hand. If it fails, the page
gives a second code, *at home*, with the hub's address on the LAN. If
step 3 was skipped, only that one is shown.

### 6. The bad days

| What happens | What Robin sees, and does |
|---|---|
| The desktop is off, or restarted and nobody signed in | Cards say *Can't reach the hub, last seen 18:40*. At home the others still reach each other. Away they can't, until somebody signs in there. Who can't live with that puts the hub on a small box that stays on. |
| The home's address changed, with a name | Nothing. The name follows. |
| The same, with no name | At home, type the new address. A computer elsewhere needs it typed there too, and each phone a new code. |
| The desktop dies | On any laptop or desktop: **Make this computer the hub**, with the recovery sheet, and point the port forward at it. With a name, the others find it. Phones scan a new code, and Robin prints a new sheet. |
| The laptop is stolen | On any other, at once: **Remove from network…**. It lists the synced passwords to change. Until then the thief can use the other computers as Robin. |
| A fire at home takes all laptops and desktops | A new kakel, **Recover one**, the recovery sheet, and one of: the cabin's box, or the backup file. |

### Other ways to start

- **kakel is there already, with saved things.** Nothing is moved or
  lost. Step 4 offers to share the machines.
- **The first computer is at the office.** Make the network there with
  **Later**. The computer at home can't reach it, so **Join one** has
  *This computer will be the hub*: it goes through step 3 and shows a
  `kakelhub1.` line, as a server does. Pasted at the office, it makes
  that computer the hub and a member, after the four words.
- **Nobody can get into the router.** It works at home. For more, put
  the hub in another place, or on a server.
- **Windows with WSL.** Install the Windows one. It opens WSL's shells.
- **Two people on one computer.** Each has a kakel, a network and a port
  of their own.

## The hub on a server

For a home server, a NAS or a rented box. Picking **Another computer of
mine** in step 2 asks two things first: is it at home or elsewhere, and
its name on the internet. It then shows the command with both filled in,
and, for one at home, the forward table for that computer:

    kakel -serve -hub 24873 -hub-name home.example.net -install

It prints one line that starts `kakelhub1.`. The line holds the hub's
addresses, its pin, a door key and its claim token. Today three things
are copied by hand. Pasted into the page, it claims the hub. The same line stays
good until it is used, also when the service restarts. Today each start
makes a new token. `kakel -hub-claim` prints it again.

`-hub` needs a kakel that also joins: claiming makes it one of your
kakels, as a server.

On Windows the hub runs in the desktop kakel, with its window closed and
its icon in the tray. A kakel with the tray turned off ends with its
last window, and the hub with it, so the hub switch turns the tray on,
and says so.

## How it works

### QUIC and WireGuard on one port

The hub is today's `relay.NetworkServer`. What runs inside a connection
stays: TLS with both certificates, the doors, the WebSockets, the
limits. New is how a connection is made: each is a stream of one QUIC
connection.

- **The socket.** WireGuard's own bind (its wrapper of the UDP socket)
  keeps it. Our wrapper around its receive functions takes out the
  datagrams for QUIC, and QUIC sends through the same bind. The bind
  answers from the address the caller sent to, which a computer on two
  networks needs.
- **Telling them apart, and staying silent.** Each QUIC datagram starts
  with an 8-byte tag: an HMAC-SHA256 of the **whole** datagram, with a
  door key. A right tag goes to QUIC. All else goes
  to WireGuard, which answers nobody it doesn't know. The hub remembers
  the tags of recent first datagrams, so one caught and sent again gets
  nothing. Any other datagram, caught and sent again, gets at most one
  short answer, once its connection has ended. A hub that started again
  has forgotten the tags, so each caught one gets one more answer then.
- **What the tag is not.** It is a door, not a lock. Your kakels, those
  invited and those removed know the door key. Two certificates behind it
  keep people out. QUIC's hello sends no server name, as a watcher could
  read it. Somebody who can watch the traffic sees that something
  answers there. And a computer with nothing on a port may say so, so a
  scan over days could notice the hub going on and off.
- **The door key** is 10 random bytes, made with the network: 80 bits,
  which nobody can try out, and 16 letters on the sheet. It stands
  in the roster, in invites and on the recovery sheet, and never
  changes, so a kakel that was away can always knock, at a new hub and
  an old one alike. A hub on a server has one of its own until it is
  claimed. Then it takes the network's.
- **QUIC's own handshake** checks the hub's pin, and the kakel's key as
  `lets` does. Version answers and early data (0-RTT) are off. The TLS
  inside is kept: the certificate change and the cut-off rest on it.
- **One QUIC connection** per kakel and hub, kept in a pool by pin and
  key, where each call makes a client of its own today. A keep-alive
  every 15 seconds holds the router's mapping open.
- **The library** is `github.com/quic-go/quic-go`. It is not linked into
  the web client (`//go:build !js`).

What issue 2 must get right, from the reviews:

| | |
|---|---|
| Streams | 900 at once per connection. quic-go's 100 is fewer than kakel allows (64 + 256 + 512). |
| A stalled copy must not stop typing | QUIC also limits unread data per connection. Control and typing get one connection, and file copies and phones another. |
| Closing a stream | ends one direction only in QUIC. Ours cancels both, and a removed kakel loses the whole connection. |
| `Serve` | works for one listener today: the second overwrites the first (`relay/network.go:484`). It must take several. |
| Addresses | Direct at home reads TCP addresses (`relay/networklan.go`, `app/netlan.go`). It must get the real ones from QUIC. |
| A proxy | is skipped for UDP. |
| A refused key | must give the same errors as over TCP, or a kakel never learns it was removed. |
| A hub that crashed | is noticed at once, by QUIC's stateless reset with a key made from the hub's certificate key. Without it, 30 s. |
| Sockets | reopened after an error, and after the computer moves to another network. Closing must not hang. The table of addresses must shrink. |
| Size | QUIC at 1200 bytes, so a datagram with its tag and headers stays under 1280. |
| Limits | 256 connections, 8 per key. Past 32 unfinished handshakes, or 4 from one address, QUIC checks the caller's address first. One address (a /64 of IPv6) holds 16 unfinished ones at most, and they take no connection's place. Extra ones are dropped in silence; a few at the same moment are told to try again. |
| A key let in no more | has at most two connections with 8 streams each, for 30 s, to ask why. |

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
  at once, without kakel's own TLS and WebSocket inside.
- It builds for Windows. It was not run there, nor over a real network.
  Issue 2 measures both, with all layers, before more is built on it.
- The trial's tag covered 32 bytes only. The review caught one datagram
  and used its tag to get the pin. Hence the whole datagram.

### What the roster says

`network.Relay` gets one field, `hub`:

    type Hub struct {
        Device string   // the kakel that runs it; empty for one on its own
        Port   int      // the one UDP port, WireGuard's too
        Hosts  []string // public names or addresses, best first
        TCP    bool     // it also listens on TCP, at the same hosts
        Moves  int      // rises each time the hub moves to another kakel
    }

- **The door key** is one more field, of the roster itself. An older
  network gets it with its first `hub`.
- **`Address` becomes a fixed made-up name** for a hub, as
  `hub-3fa29c01.invalid:1`. It is the key for the outbox, the control
  sockets, old keys and phones' *Carried by*, so it must not change when
  the home's name does. Nothing dials it. Issue 3 lists every use.
- The port and hosts stand here alone. `WGEndpoint` reads them for
  phones' codes when `hub` is there.
- **The hub's addresses at home are not in the roster.** Only an admin
  key signs one, and that needs an unlocked store. They are in the hub
  kakel's own device record, which it writes itself (`Member.SetLAN`),
  and in invites.
- **An older kakel** keeps the field and signs it on
  (`TestUnknownRosterFieldsAreCarried`), but can't reach a hub without
  TCP. Invites of such a network start `kakelnet2.`, so an older one
  says *needs a newer kakel* (`ParseInvite`).

### Which way first

A kakel tries the ways beside each other: the LAN and UDP at once, TCP
500 ms later when the hub has it. The first whose **certificate is
right** wins. A mere connect doesn't count: a stranger's computer at the
same private address in a café would win. What won last on this network
goes first next time. Each step forward is told to `netmember`'s turns,
so a slow way isn't cut off as a silent one.

UDP to the hub's home address may be tried anywhere: a stranger there
gets a datagram it can't answer. TCP to it is tried only on a known home
network, as `netRelayLAN` does.

**When the hub got another address at home**, a kakel there sends one
tagged datagram to the whole LAN, and only its hub answers. Nothing
finds a hub on the LAN today.

### The hub inside kakel

`app` starts the hub on the folder `conf.Private()/hub/`, with the files
a relay keeps today. The folder is locked, as `kakel -serve` and
`KAKEL_ALONE=1` can run beside the desktop's kakel. The kakel beside the
hub reaches it over loopback, as the others do over the net.

- **It claims itself.** The app makes the claim token and uses it at
  once, in memory.
- **A restart** for an update takes the hub away for some seconds. It
  says goodbye first, so the others try again at once.
- **A port in use**, by another user too, or a firewall, is said on the
  Network page in a sentence, and logged. With ufw (Linux's common
  firewall) on, the page shows the `ufw allow` line. kakel never
  changes a firewall itself.
- **Quit kakel** on a hub asks: *This computer is Home's hub. While
  kakel is closed, your computers can't reach each other from
  different places.*
- **Also listen on TCP** is a switch in a fold, off, and `-hub-tcp` on a
  server. kakel never suggests it for a home by itself.

### Does the forward work?

With no other server, nobody outside can try the port. Three signs, best
first:

1. **Somebody came in.** A kakel that got in by the home's public name,
   from a network that is not home, reports it. The page says when, and
   whether over IPv4 or IPv6, as one says nothing about the other. The
   hub doesn't judge by the caller's address: a router may hide it, and
   Tailscale or IPv6 at home looks like outside.
2. **Another hub or relay of the network** tries it, as `wgprobe` does
   today for phones.
3. **The phone.** The page offers: *Try it now: put a laptop on your
   phone's hotspot and open kakel*.

kakel asks no outside service for the home's address.

### The hub's address changed

With a name there is nothing to do: kakel looks it up again at each try.
With a bare address, kakels at home find the hub on the LAN, and an
admin kakel writes the new address. Those elsewhere can't be told.
**Give the hub's new address** is one field on the card that says the
hub can't be reached, and `kakel -serve -hub-at <address>` on a server.
A wrong one does no harm, as the hub's certificate decides.

### A new hub, without the old one's keys

The first draft kept the hub's keys sealed on every laptop. That lets
any laptop removed later pose as the hub. This version needs no such
copy, because **the roster vouches for the hub**:

1. A kakel calls the home's name with the door key.
2. The new hub shows its own, new certificate. The kakel doesn't know
   it, and asks for one thing only: the roster versions after the one it
   holds.
3. When these are signed as a roster must be, name this certificate for
   this hub, and pass "Who may name a new hub", the kakel takes them and
   goes on. Otherwise it hangs up. It sends nothing of its own before
   that.

**Who may name a new hub.** An admin's signature alone is not enough. A
kakel that was away may not know that a laptop was removed. Its owner,
with the secrets store open, could sign a version with itself as the
hub. The kakel would take it, and then refuse the real one for good
(tested by the fourth review). So a version that changes the hub, from
wherever it comes, is taken by itself only when one of these also signed
it:

- **the old hub's certificate key**, in a planned move. The hub is given
  the whole signed version, checks and keeps it, and only then signs its
  hash. So no yes exists for a version it didn't take: a yes that a
  laptop got before it was removed would else have made it the hub later.
  Asked again for the same version, it gives the same yes, as its answer
  may have been lost. The yes travels beside the version.
- **the recovery code**, when the old hub is gone.

Only the hub that goes may say yes for itself: another hub or relay of
the network can't. A hub gives its yes to a version that takes its
certificate off, to its own kakel, as when that replaces its keys, and to any
laptop or desktop for a version that says of it what is true: it knows its
own port, names and key for phones. So a new public name or TCP switched on
from another computer works as before, and a stolen laptop can't say that
the hub is somewhere else, or turn its phones away.

**One place says how big a change is** (`network.HubEdits`). It compares
the old and the new entry of each hub in full. Each hub speaks for itself: any
change of its entry is a big one, and needs its own yes or the recovery code.
So is a plain relay that becomes the hub of a computer. Small is only a
change of a plain relay that stays one at its address, as when it gets UDP,
and a hub or relay added. What the hub accepts, what the kakels ask and what
the notices say all go by that.

**No hub or relay keeps what a kakel would ask about** (`network.Keeps`). A
version that changes a hub without its yes or the code is refused by every
hub and relay of this release. Otherwise a stolen laptop could leave one
there, and after the user's No that relay would refuse everything signed
later: also the removal of the laptop. The exception is a laptop's or
desktop's own hub, which goes when that kakel is removed. They also refuse a
version in which one admin key changes another kakel's line or key, skips a
data key, lists two relays at one address, or adds an admin key that belongs
to no computer. A dead hub goes only with the
code then, unless it was the only one.

**A relay that went another way is passed over.** An older relay may still
hold such a version. A removal then goes through the next hub or relay that
doesn't, and says which one was left behind and what to do.

**A version handed over at home goes to the hub first**, when one answers. The
kakel takes it only if the hub does. So a stolen laptop can't give the laptop
one version and the hub another, which would cut the laptop off from a hub
that runs. With no hub that answers, kakels at home hand versions on as before.

**The hub's own kakel puts it right.** It always tries its hub on loopback at
the port it really runs on. When the roster has another port or key for
phones, it signs the right one by itself, with a notice and a line in the log.

What all this promises, and what a stolen laptop can still do, is under
*Security, said plainly*.

Without either it waits. A laptop or desktop asks: *robin-laptop says it
is Home's new hub. Did you do this?* A server goes on waiting, and
`kakel -network-accept-hub` there shows the same question. A No leaves
the roster as it was. The same goes for a version that takes a hub off,
with another in its place or not: a living one has to say yes itself,
and a dead one goes with the code. Taking a plain relay off works as before.
It goes too for a version that adds a second hub, unless it came from a hub
the kakel already knows.

Versions by one computer about one hub are one question, and its minute runs
from the first. So a stolen computer can't hide a question, or put it off, by
signing more.

**Nothing of this is silent.** A stolen laptop that isn't removed yet,
with its secrets open, acts as the owner: it can move a living hub, or add
its own. That is accepted. But each kakel says in a notice, and in its
log, when a hub is added, taken off, moved or replaced, and which kakel
signed it, also when the steps come one at a time. A new address or port
is said too.

A kakel waits a minute before it asks about a hub nobody vouched for. An
older relay drops the old hub's yes, and it may come another way meanwhile.
Until then, as until a Yes, the kakel keeps to the old hub.

**Finding it at home.** The search on the LAN asks for any hub with the
network's door key, as the old one's certificate is gone. The addresses
in the laptops' and desktops' own device records are tried too, at the
hub's port. What answers is checked as above.

WireGuard has no such step. So phones need a new code after a dead hub,
but not after a planned move, where the old hub hands its WireGuard key
over.

**Move the hub here…**, with both alive: the old one stops taking
changes, the new one copies the roster, the records and the WireGuard
key over the encrypted connection between the two kakels, the roster
names the new one with `Moves` one higher, and the old hub signs that
version's hash once it holds it. Then it stops and deletes its hub folder, and the port
forward is pointed at the new one. It waits for the new one to read what it
holds, 24 hours at most in all, also over a restart. A hub that was replaced
with the sheet said yes to nothing, so it waits for nobody.

**Make this computer the hub**, with the old one dead, stolen or gone.
Today nothing in the roster can change when no relay answers
(`changeRoster`, `Remove`, `RemoveRelay`), so this is a new step:

1. **Gather.** The new hub starts on the roster as held, and signs
   nothing yet. It shows the certificate of this kakel's own device key.
   A kakel that calls sees a laptop or desktop of its own roster, and
   swaps roster versions with it, nothing more. Those on the LAN are met
   directly, as today.
2. **Say who is missing.** *Not heard from: robin-office. If it removed
   a computer since 18:40, that computer could get back in.* Robin waits
   or goes on.
3. **Sign** the version that names this hub, with the recovery code from
   the sheet. Using a code replaces it, as today, so a new sheet is
   shown. **I don't have the sheet** goes on with the admin key alone,
   and says what it costs: a Yes on each laptop and desktop, and a
   command on each server. Then fill the hub with this kakel's records,
   and the others', as a wiped relay is filled today.
4. **Remove the old hub's kakel**, if it was stolen, with new keys for
   the records as today, and new codes for phones.

**A dead hub must not hold this up.** A version signed with the recovery
code beats an admin's at the same height, which also settles two laptops
that signed different ones (`network.Fork`). Before a kakel takes such a
fork today, it reads every relay in its own roster, to see that the code
was not replaced. One that can't be read makes it wait an hour, and then
for a click, which a server can't give (`takeRoster`, `ForkWaitLong`,
`TakeFork` in `netmember/sync.go`). New: hubs that the new version drops
may stay silent. After an hour of trying them, the kakel takes it by
itself, on servers too. Hubs that the new version keeps must still
answer. What is left of the risk: somebody with an **old, replaced**
sheet who also answers at the home's name can fool a kakel that has been
away since before the sheet was replaced. So the page says: *Destroy the
old sheet.*

The hour goes on after a restart. Only the time kakel runs counts, as it
can't try while it is off. Each version that waits has an hour of its own:
one sheet used on two computers gives two, and they may be heard in turn.
The first whose hour is over counts, and rules the other out.

**A kakel that took a false version** comes back the same way. Each side
holds a version the other doesn't follow, and says so in a notice and on
the page. A version signed with the recovery code goes at the height
where the two parted, not on top of one side, so both take it by the
rules above. What it signs is a list the user is shown first, as for every
use of the sheet (*Security, said plainly*, C). It starts as the side it is
signed on, and what the other side removed or let in is marked: kakel doesn't
mix the two by itself, as one may be a thief's. The longest list of the other
side's versions is kept, as a kakel that is behind hands over a shorter one.
What either side does while the list is read isn't in what is signed, and is
told after. There is one limit. A version the recovery code signed is
never dropped, so once either side holds one from after they parted, the
code can't settle it, and those on the side to give up leave and join
again.

**The old hub wakes up.** Before it serves, a hub asks the home's name,
the kakels on the LAN and its own kakel for a newer roster. If one names
another hub, it stands down and says so. The home's name may well lead
back to itself, and then it learns nothing. So the telling also goes the
other way: the new hub, and each kakel with the newer roster, keeps
calling the **old hub's addresses** now and then, with the door key,
until it has said that it stood down or its kakel was removed. They hand
it the newer versions, and take nothing from it. Until somebody gets
through, it serves those that are as old as itself. What these write
meanwhile stays in their outboxes too, and goes to the new hub when they
learn of it.

### Everything is lost

The recovery code holds keys, not data. `Recover` reads the roster and
the records from a relay (`netmember/steps.go`), so with the hub gone it
has nothing to open today. Two sources are added:

- **Any kakel that is left**, also a server. Each keeps, with its copy
  of the records, the little more a recovery needs: the signed start
  (the "vouch") and the keys, which it wraps for the code when it hands
  its copy over. On a new computer at
  home, **Recover one** takes the recovery sheet, starts a hub on the
  same port with the same door key, and gathers as above, showing the
  certificate of the recovery key. The version it then signs is taken
  as under "A dead hub must not hold this up". The cabin's box calls
  the home's name as ever, knows that key from its roster, and hands
  over its copy.
- **A backup file**, from **Save a backup…**. It holds the same, sealed
  as on the hub. Only the code opens it, so it may lie on a USB stick or
  in a cloud folder. The page says how old the last one is, and that
  what came later isn't in it.

A hub or relay that still runs gives the network too. Four rules keep a
stolen computer from using that:

- **All are asked at once**, and have 15 seconds together, at most 16 hubs and
  64 relays. A newer list is followed on twice. Those that were in the network
  first go first, as a thief's come last. Who doesn't answer is named over the list.
- **What a hub's row says is what is signed.** Which hubs run is settled as the
  list is made. If the one that gave the network is silent by then, kakel shows
  no list: its user tries again, or says that it is gone for good. If it falls
  silent later, nothing is signed.
- **The version number turns nobody away**, as whoever signs picks it. A
  computer is turned away only when its newest version is one of those held and
  the newest of these doesn't name it. Otherwise it is the other side of a
  split. In a recovery the list then has nothing ticked that either side
  removed, nor what came through that since they parted. A thief can have good
  computers stand unticked so, but not in silence: the row says who did it.
- **A hub of an older kakel** gives its records only once the new computer is
  in. Leaving it out would lose them, so it isn't offered, and needs a second yes.

What was signed counts as signed from the moment it is written until the folder
is in its place, and one function says which it is (`HowRescue`).

### A second hub

Today's **Add a relay…** becomes **Add a hub…**, on a server, with the
`kakelhub1.` line. A second one on another of your desktops uses the
same switch there, **Also be a hub**, and needs no line. With two, the
death of one is no trouble at all.

### When a network blocks UDP

Said once in the docs, and linked from the errors. Three ways out: the
phone's hotspot, a hub on a server that also listens on TCP, or
**Also listen on TCP** on the hub at home, with a second forward.

## Syncing secrets

### What the user sees

In **Secrets**, and in Settings › Network, one switch: **Keep passwords
and notes the same on my laptops and desktops**. With it on:

- A change is on the others within seconds when their stores are open,
  and otherwise at their next unlock.
- Each item's menu has **Keep on this computer only**, and its row then
  shows that it is. For one that is synced, it asks whether the others
  keep their copy.
- Unlocking stays each computer's own matter: its own SSH key or
  passphrase, and its own time before it locks.
- Servers can't read them. They hold the sealed records, as the hub
  does. Keys for servers are lent or carried, as today.

Letting a computer have them is always a yes on one that has them and is
unlocked: *Give robin-laptop your 42 passwords and notes?*

**The first time both have some**, two become one only when they are
equal in every field: name, user, value, address and notes. Places to
sign in are put together. Any other two are both kept, the second named
after its computer, *GitHub (robin-laptop)*. Nothing is overwritten. A
line says *31 added here, 2 kept twice*.

**Two changes to the same one**, made apart, are both kept the same way.
Today's records drop the loser and tell the Window Log, which is wrong
for a password. No secret, nor its name, is ever written to a log.

**Deleted on one** is deleted on all, and only a click on Remove deletes.
An item missing from a file is put back, never taken for deleted. It
stays 30 days under **Recently deleted**. After that its value goes and
a small sealed marker stays for good, so a laptop away for a year
doesn't bring it back.

### What is synced

| Kind (`secrets/vault.go`) | Synced |
|---|---|
| `password`, `note`, with user, address, notes and logins | yes |
| any item that opens a key file here (`File` is set) | no: changing it elsewhere would lock this computer's key file |
| `passphrase` | no, for the same reason |
| `network-admin-key`, `carried-ssh-key` | never: each belongs to one kakel |
| `phone-key` | no. With it synced, removing any laptop would mean new codes for every phone |

A login such as `root@192.168.1.10` can be another machine on another
network. So the first time a synced password is used on a computer,
kakel asks, and names where it goes.

### Who can open them

The network's data key is not enough: every kakel holds it, servers too,
and it works while the store is locked. A device key is not enough
either, for a stolen laptop has one. So secrets have a seal of their own
inside the network's, and **the admin key decides who opens it**. That
key is in the secrets store, so it can't sign while the store is locked.

- **A vault key** (X25519, for receiving other keys) per laptop or
  desktop. Its private half is in that computer's store, as a new kind
  that is never shown, typed or exported.
- **One secrets key** (32 random bytes), with an epoch number.
- **In the roster**, signed by an admin key (`Roster.Secrets`,
  `network/secrets.go`): the epoch, a check value of the secrets key, the
  vault key of each kakel let in, and **the key itself, wrapped** for each of
  these, for the recovery code, and for no others. A kakel takes a key only
  when it fits the check, as with the data key today (`network/datakey.go`).
  A thief with a locked laptop can change none of this. Two kakels that
  turn syncing on at once meet the roster's own rule: one version wins, and
  the other is told to ask.

  The first plan had the wrapped keys travel with the network's data keys, in
  `keys.json` on the hub. That can't keep its own promise. A hub takes wrapped
  keys only for the epoch of the roster it holds, so after the roster and
  never before it, and a crash between the two left a new recovery code that
  opened nothing. An older hub also drops what it doesn't know there. In the
  roster, a code or a key and what it opens come in one signed step, and go
  along with every copy, backup and recovery by themselves. Older hubs and
  kakels carry what they don't know of a roster on. Each wrapped key is some
  90 bytes.
- **The earlier keys go along**, sealed with the newest one (`Secrets.Past`).
  So whoever is let in later, and a new recovery code, opens all there is,
  though each is wrapped the newest key alone.
- **A vault key is signed by its computer's device key, together with that
  computer's admin key.** An admin key decides who is let in. Without the first,
  a stolen laptop's could put a key of the thief's own in the name of a computer
  that stays, and they would read on after it was removed. Without the second,
  the thief could take off a computer that is let in, and put it back with an
  admin key of theirs in its line, as its device key is public. That admin key
  would then count as let in, and could let their own laptop in.
- **A holder of the recovery code** may read the roster, and so the key wrapped
  for it, before it has joined.
- **A record per secret**, kind `secret`, with a random ID. Its body is
  sealed with the secrets key, and bound to the network, the kind, the
  ID, the epoch and the purpose.

The vault key comes in the sealed enrolment, so the four words cover it.
A kakel that joined before there were vault keys makes one when syncing
is turned on there, and asks. Both screens then show four words, as for
a join, and one that has the secrets and is unlocked says yes.
Should a known kakel show another one later, both screens show new
words, and the question says: *If you did not just do this, remove it.*
None is ever taken from a server. One that joins now, and is let in to the
network but not to the secrets, needs no words when it asks later: its key
was compared then.

**Who may change it.** Any admin key signs a roster. So each kakel and hub
also checks what the one that signed did (`CheckSecrets`):

- Who turns syncing on lets in itself and nobody else. That takes that nobody
  is let in.
- The line of a computer that left never counts again. One that comes back is let
  in anew, by one that is let in.
- Only a computer that is let in lets others in, or makes a new key, and it is let
  in with that key itself. So a stolen laptop that isn't can't let itself in.
- Nobody takes another one out, but by removing it from the network.
- Whoever takes one out makes a new key in the same step, or says that it is
  **due**. While it is due nothing is sealed, and the next one let in that is
  unlocked makes it. It is due too when a computer let in isn't in the network
  any more, or the recovery code is another than the key was wrapped for: an
  older kakel that removes a computer, or uses the sheet, leaves it so.
- Only the last one let in turns it off for the network.
- A new epoch is any higher number. The next key goes above each number the
  network ever had, also when all was turned off in between. So none is used again
  for another key, and a thief who starts with a low number locks nobody out. From
  2^52 on, where only a thief comes, it is at most 1048576 above the one before, so
  that they can't use all the numbers up.

**Which key a computer seals with** (`netmember/secretstrust.go`). The rules
leave one hole, and can't close it: where nobody is let in, anybody with an
admin key may turn syncing on, and then let the others in with a key of their
own, as their vault keys are in the versions from before. A thief can have nobody
let in, by taking those off. A roster can't say whether the user of a computer
agreed. So each computer keeps that itself:

- Its user agrees by turning syncing on there, asking to be let in, joining with
  a vault key, or using the recovery sheet there. A yes is to one version of the
  roster, by its hash: to who signed it, and to all who may open the secrets in it.
  It is kept once the version is signed, and before anybody is given it. So the page
  that asks names who may open the secrets then, and hands in what it showed. Where
  that isn't so any more, nothing is done, and it says to look again.
- From there on the computer follows each version. A new key counts when one
  that was let in made it, or the recovery code did as it was used. So a removal,
  replaced keys, a new sheet and a recovery ask nobody anything.
- Where the last one let in turned all of it off, a key counts when that one turns
  it on again. It has to have been in the network all the time between. Where a
  sheet ended it, on a server or on an older kakel, its user was told that syncing
  is off, and any key after that is asked about: on each computer, also one that
  wasn't let in just then.
- Turning syncing off on a computer takes its yes back, before the hub is asked. So
  does a sheet whose list says that it loses the secrets.
- With any other key the computer seals nothing, lets nobody in and makes no new
  key. It says that syncing was stopped and started again, in words that are true
  whoever did it, and asks its user to look at who may open the secrets. Each
  computer asks for itself, as it can't tell another one's yes from a thief's.
  It asks nothing where whoever did it is removed and it is the only one let in:
  then it goes on with a new key, for itself.

That the newest key has the one before sealed in it proves nothing. Whoever turned
syncing off on their computer, or was removed, had that one too, and their
computer may be stolen since. Just before a key is wrapped, one check in one place
says that each who gets it was let in by the last version that counts, or was named
in the question that was just answered. The tables at the top of `secretstrust.go`
have each question, what it named and what may have changed since, and each way that
a key comes to be.

What a user agreed to is in a file of its own in the network's folder
(`secretsyes.json`), and the vault key in the secrets
store. So a network that is set aside and put back opens its secrets as before.

The recovery sheet may change all of it, as it may all else. Where somebody
started anew, and kakel can't tell that the user did, it keeps only those let in
before that, as it opens all there ever was. The row of each other one says that it
loses them by the sheet, and why. It can ask again afterwards. The list says on
each computer's row whether it may open the secrets, and each of the user's
computers tells when one is let in or out (promises C and D).

**An older kakel** carries the part on, and breaks nothing: what its removal,
its new keys or its sheet leave undone is due. Between the use of the sheet on
one of v0.12.2-beta.31 and the next unlock of one let in, the new sheet opens
no secrets yet. The sheet on one of v0.12.2-beta.32 leaves out what that one
doesn't know, so syncing is off after it, and its user turns it on again. The
computers that were let in keep what they have, and their keys to it. When one of
them turns it on, each other one asks its user once.
`TestAnOlderKakelBesideSyncedSecrets` plays both with the released programs.

**When nobody is left** who could open them, as the only laptop let in was
stolen, the sheet still can. Used on a laptop or desktop, or in a recovery, it
lets that computer in, and the list says so on its row. That goes for each use of the
sheet: a removal, a split that is settled and a hub that is taken over. Kakel asks to
unlock the secrets for that. When they stay locked, or lack what it takes, it says
which and asks: *Go on without your synced passwords and notes?* With a yes it goes on, and the old records wait
for the sheet. Without the sheet, syncing starts anew with a new key, and they
wait too.

**When a key doesn't open**, as a thief who was let in wrapped junk for the
others, each of those makes the next key without it, with all the earlier ones
it has. What was sealed with the junk one is the thief's. Where the computer's
own vault key is another, as after a restored backup, the only one let in turns
syncing on again, and any other asks one that is let in.

### Which version is right

The whole table, each case with what a kakel holds, what arrives and what it
does, is in `secrets-versions.md` beside this plan (#473).

Inside the seal, each version has a random ID of 16 bytes, and the IDs
of those it was made from: its **line**, the last 64. The hub keeps only
the newest version, so a computer that was away misses those between,
and the line is what tells an older one from one made apart. From that
alone every open kakel decides the same. An older version that has
fallen off the line counts as made apart: that gives a copy too many,
and never a loss.

| What comes | What is done |
|---|---|
| its line has the one held | taken |
| the one held has it in its line | not taken, and written over with the one held, so an old one put back by a thief doesn't wait there for the next computer to join |
| the same content, whatever the lines | one version, with both lines joined |
| made apart from the one held | both kept: the later stays, and the other becomes an item of its own. The new IDs are made from the two old ones, and the lines joined, so two kakels that settle it do the same and don't go on for ever |
| a deletion whose line has the one held | deleted |
| a deletion made apart from the one held | the item stays, or comes back if the deletion came first |
| sealed with a secrets key newer than those held | waits for the key. Nothing is written |
| sealed with an earlier secrets key, by a kakel still in the network | opened with the old key, which is kept for this, and sealed again |
| doesn't open with a key that is held, or is gone with no sealed deletion | not taken, logged by its ID, and written over with the copy held |

A kakel restored from an old backup falls under "made apart", so its
edits are kept beside the newer ones.

A **locked** kakel can't tell. It keeps what comes beside the last good
copy, and settles nothing: for this kind, `settle`, `clash`, `take` and
`split` in `netmember/sync.go` wait for an unlock. Today they decide by
the clock and drop the loser, which would let a thief's junk with a late
time win.

### The store and the file

- The vault file is the truth on each computer. An edit goes to the file
  first and then to the outbox. At each unlock the two are compared, so
  a crash in between loses nothing. An edit counts as synced only once
  an opened record shows it.
- What was synced is kept sealed in the vault, by network and by device,
  as two computers may share one file.
- While syncing is on, the vault's file version is one higher. An older
  kakel then refuses the file, as it does today for a newer one. It
  would otherwise drop the marks and save.

### The rest of its life

| When | What happens |
|---|---|
| Syncing turned off here | Items stay, as this computer's own. The others get a new secrets key. The computer that turns it off would know that key, so it says only that it is due, and the next of the others makes it. |
| A kakel removed | New secrets key, every secret sealed again. The dialog ends with a list: *It could read these 42. Change the important ones.* The computer it is done on may not hold the secrets. Then the roster says that the change is **due**, and the next unlocked one that does hold them makes it. The hub lets the removed one read nothing from the first moment. |
| Leaving the network, or being removed | Items stay here. One that leaves by itself, with its store open and the hub there, turns syncing off first. Otherwise its line goes as another computer removes it. |
| Joining another network | Nothing goes there by itself: a mark names its network. |
| A kakel's keys replaced | Its vault key too, in the same step, with a new secrets key that the old one doesn't open. A kakel too old to know that loses its place, and asks again. When another computer changes the network just then, it signs again, and the new keys stay in the store. |
| A new recovery code | The secrets key is wrapped for it in the same version of the roster that names it, and the half-done change is kept, so a crash leaves no code that opens nothing. Using the code makes a new secrets key. A laptop that doesn't sync opens the old one with the code for this alone, and forgets it. |
| The code used on a server, to remove a kakel | The server may not open the secrets key, so it can't go along. When the list that was shown has synced secrets, kakel asks: *Turn off syncing for passwords and notes?* With a yes syncing is off, each computer keeps the copies it has, and the sheet wins at the first try as ever (promise B). Used on a laptop or desktop, syncing stays on. Where nobody is let in any more, no syncing ends, so it asks: *Lose the old synced passwords and notes?* When the list has none, the sheet signs none, also when somebody turned it on since. |

### Limits

A hub takes 256 KiB a record, 1,000 records and 8 MiB a push, and 20,000
records in all (`relay/network.go`, `relay/networkstore.go`). Today a
kakel sends its whole outbox as one push, and one record that is refused
holds up everything after it, machines too (`pushOutbox`). That is fixed
first, with an index for the store, which gets slow with its size. Then:
a synced note may be 60 KiB, a larger one stays here and says so, and
there may be 5,000 secrets, deleted ones counted.

What the hub learns is how many there are, their rough sizes and when
each changes. Contents are padded to 256 bytes, 1, 4, 16 or 64 KiB.

## Security, said plainly

The user's admin key and a thief's are equal: no rule lets the one always
beat the other. So these are the promises, which
`TestWhateverAStolenLaptopPushes` plays with versions made at random:

- **A. A hub says yes itself.** An admin key alone can't make anyone take
  another computer for the hub, nor change a hub's entry, without that hub's
  real yes.
- **B. One use of the recovery sheet wins, at the first try.** It can always
  remove stolen computers, several at once, and take a hub off, while one live
  hub is reached. It doesn't matter how many thieves there are, how many
  admin keys they have, or what they pushed, filled, added or keep pushing.
  The one exception: the sheet was used on another computer since the list
  was shown. Its code is spent then, and the question says so and shows the
  list again. The admin key alone works in the ordinary case. When it
  doesn't, the same question offers the field for the sheet within half a
  minute. It says that somebody may be working against it only when others
  did change the network first.
- **C. The sheet signs exactly the list that was shown**, with the user's own
  ticks. The question lists the whole network as it will be: every computer,
  hub and phone, each with a tick to keep it. All are ticked but the computer
  that is removed and, in a recovery, what another side of the network removed. Every address the phones open has a row too, and so has
  going by name. A row says who let that one in when it was the computer
  that is removed, somebody who came in through it, or a key nobody knows,
  and when, if that is truly known. Those who were removed lately are listed
  too, unticked, with who removed them, and a tick puts them back. One that
  was told of its removal has dropped its keys. Its hub says so, and the row
  says that it needs a new invite. Only a hub that stays in the list is
  believed about that. An address that somebody changed has a
  second row, which puts it back as it was. What anybody signed
  after the list was made, good or bad, isn't in what the sheet signs. What
  is gone by that is named afterwards, with what to do again: *robin-office
  was let in while you were looking. Invite it again.* A hub that couldn't be
  asked is named over the list. After the sheet the only admin keys left are
  those of the computers kept. Where a thief wrote their admin key into the line of
  one that is kept, that line gets the computer's own key back, if the sheet is
  used there with the secrets unlocked, and else it has none. An admin key that
  belongs to no computer has a
  row of its own, and goes unless the user keeps it.
  Settings that this version of kakel doesn't know can't be shown, so the
  sheet leaves them out, and the list says so. A change with an admin key
  carries them on.
- **D. No silent change.** The user's other laptops and desktops tell, with
  who signed it, when a computer is let in or removed or has other keys, when
  the phones are added, taken off or get new codes, when an address they open
  is added, removed or changed, when a hub or relay is added or changed, and
  when an admin key is added that belongs to no computer. Each is one line.
  Many at once become one notice, and all are in the log. Setting up phones
  accuses nobody: only sixty separate changes by one computer in ten minutes
  do. `TestEveryFieldOfTheRosterIsShownAndTold` goes through every field of
  the roster, and fails when one is neither in the list, told, nor named as
  harmless with the reason.
- **E. Everybody follows the sheet.** The *content* it signs is the list that
  was shown. It is signed *on top of the newest version* the hubs hold, as the
  next ordinary one, so every computer takes it by its next ordinary sync,
  one with v0.12.2-beta.31 too. One that is behind passes over the versions
  in between that it would refuse, and acts on none of them: what the code
  signs settles all before it. If the network really went two ways, the side
  with the code's version wins, whatever the numbers are. A hub says the hash
  of its newest version at each sync, so a computer on the other side finds
  out without connecting again. `TestTheSheetHoldsForEverybody` plays whole
  networks with thieves at random, and asks every computer at the end.
- **F. Nobody is left outside without knowing.** A computer that was removed
  or dropped is told, with the version that proves it, and can join again with
  a new invite. A hub keeps who was only in versions that are gone. And every
  computer can leave its network by itself, with nobody there to answer.

**Why no thief is faster than the sheet.** Who proves to have the recovery
code, by signing in with its key, may ask a hub to hold other pushes back for
five seconds, twenty at the most, while it reads the newest version and signs
on top. Nobody else can ask for that. A relay of v0.12.2-beta.31 or older
doesn't know it. There kakel reads once more just before it pushes, and signs
again up to five times when a newer version came. Then it pushes all the same:
the relay takes the code's version over one that an admin key signed beside
it, and the members that followed the other find out as they sync.

**No admin key without a computer.** Every network made by a release ties each
admin key to the computer that has it (`Device.Admin`, since 13 December
2026, before v0.12.2-beta.31). So hubs, relays and kakels of this release
refuse a version that adds one tied to none, or unties one, unless the
recovery code signed it. Only a network made by an unreleased build before
that can have one for a good reason: it works on as before, and the row for
the key names the computers it may belong to. An older relay or kakel still
takes such a version. That is why it is told, and why the sheet drops it.

**Removing with the admin key alone** removes the one computer, and nobody
else by itself. Those it let in are a part of the question of their own, at
the top, where it is in view. They are **not** ticked, for an old laptop has
often let in all the others. *When* is said only if it is truly known: a
computer gets every earlier version as it joins, and the date of those on
its disk is the day it joined. Ticking a hub, or a computer that runs one,
asks for the sheet, and unticking it takes that back. The notice afterwards
names every computer that was removed.

**What is left of the secrets:** a stolen laptop that is let in, with its store
open, has them all until it is removed, and so has any computer the thief lets
in from it. Each is told and listed. It can also make a new secrets key that is
wrapped with junk for the recovery code, or for the others. No other computer can
tell the first. The others go on opening all, and the next new key puts it right. Until then the sheet
opens only the records from before. A sheet that can't open the newest key says
so in the log, and the computers let in seal what they hold again.
A stolen laptop that isn't let in gets none, at any version, and has nobody seal
with a key of its own. It can turn syncing off or stop it for all, as it can take
computers off: nothing is lost by that, and a yes on each computer or the sheet
gets it going. That holds also for one that was let in once and had syncing turned
off before it was stolen, though it has the old key.
`playSecretsThief`, a part of `TestWhateverAStolenLaptopPushes`, plays that, and
so does `TestWhateverAThiefWhoHadTheSecretsDoes`.

One case can't be told apart. A question to be let in stands until it is answered.
Where the only computer let in had syncing turned off, was stolen with its secrets
open, and turns it on again, its yes answers a question that was asked before that,
and the computer that asked seals for both. Removing the stolen one ends it.

An older kakel that shares the secrets store takes this computer's vault key for
a phone's, so it doesn't offer it to sign in with, copy it or type it. Its export
to a file still has it, which only an update changes.

**What is left:** until it is removed, a thief with an admin key can disturb
the network: cut off a laptop, take the phones off, fill a hub. Each is
told, and one use of the sheet puts the network as the user ticks it. A
computer that the thief removed, and that stays away, may have to be invited
again.

- **A stolen laptop, until it is removed, can use your other computers
  as you**, also while its secrets are locked. Its device key opens
  windows on them. That is so today with Everything on, and this plan
  turns it on by default. There the thief can reach what you could: keys
  in an SSH agent, and a secrets store that is open. So the first advice
  is always *remove it now*, from any other, and disk encryption.
- **The open port.** Today a forwarded TCP port shows as open in a scan.
  The UDP port gives strangers no answer.
- **Two programs' code now reads strangers' packets**: the tag check,
  which is one HMAC, and WireGuard's, as before. QUIC's code sees only
  datagrams with a right tag.
- **The hub is a desktop** somebody also browses with. Its thief or a
  virus gets what a stolen kakel gets today. It can't add a kakel or
  pose as another one. It can read what phones send, as today.
- **The recovery code opens secrets** when syncing is on. Who has the
  sheet and also a copy of the records has everything. The page says so
  when syncing is turned on.
- **A removed laptop with an open store** can sign versions that a kakel
  which was away can't tell from real ones. It can't make itself the hub
  that way, but two kakels that meet directly on a LAN can be fooled
  today, and still can. The recovery code sets it right.
- **An invite** still needs a yes. The words matter when somebody else
  read the invite and also sits in between. They are made from the
  joining keys and the invite with Argon2id, which is slow on purpose,
  so nobody can try enough keys in the 15 minutes to get the same 44
  bits.

  *What they are made of* (`network/joinwords.go`): all that
  the invite holds, as each computer read it, and not how it was pasted; and the enrolment exactly as the new
  computer signed it. The invite holds the network, the hub's addresses and
  certificates, the roster to trust first, the role, the door key and the
  secret. The enrolment holds the new computer's device, host and box keys, its
  own admin key and its name. So each thing that somebody in between could swap
  changes the words on one screen and not on the other.

  *Why a guess doesn't work.* Nobody can start before the invite is made, for its
  secret is new, nor before the new computer joins, for its keys are new. Then
  each try costs a fifth of a second and 64 MiB. With a hundred thousand tries a
  second for all 15 minutes, one attack in some 195 000 succeeds. A user
  who looks at the other screen then finds none of the three sets there. One who
  clicks without looking still picks wrong two times in three, and a wrong pick
  closes the invite.

  *What the words don't cover:*
  - The name of the network in the link, which is only for show.
  - An older kakel, beta.32 or before. Both screens then show the fingerprint of the
    new computer's key. That covers nothing of the invite. Somebody in between who
    swaps the invite for one with their own hub and roster, and passes the rest on,
    has both screens show the same fingerprint, and the new computer trusts their
    roster. The older kakel can't show or send more, so nothing here can tell. It
    ends when both are updated, and USAGE says to do that first.
  - An invite swapped whole for one to a stranger's network, who lets the new computer
    in there. It can't tell. So it says, as it is let in, to leave the network if
    nobody let it in just now.

  *Two that both know the words can't be forced back to the fingerprint.* The new
  computer says in what it signs that it knows them, whatever the invite says. With
  the invite's word of them taken out, it shows a fingerprint and the other one asks
  about words. With the enrolment swapped too, both show a fingerprint, but not the
  same one.
- **A new or recovered kakel** has no older copy to compare with. A
  thief's device key, or the hub, could show it old passwords until it
  has met another kakel.

## Moving from today

- Today's networks keep working with no change. A relay updated to this
  release that runs `-wireguard-listen` gets `hub` in the roster, with
  `TCP` set, after a yes on an admin kakel. Its `Address` stays. Kakels
  then use UDP through the port phones use, and TCP when that fails.
- **The owner can close the TCP port after issue 3**, with the home
  relay that runs now: make the network at home over the LAN, and
  forward UDP alone.
- The words on screen change everywhere at once: Network, cards,
  launcher, Sharing and the phone pages. Old flags stay.

## The issues

Each is one pull request: the work, a review by an agent that didn't
write it, fixes, CI and `windows.yml` green, merge. UI is gunim's
widgets, and animates.

**Part 1: one UDP port**

1. **The goal as a test.** `e2e`, on private displays, clicking through
   the real pages. A desktop makes a network as its hub. A laptop and a
   `kakel -serve` join over UDP alone, and windows open each way, also
   on the first computer. Then: a synced machine and secret, a phone, a
   hub restart, a removal, a dead hub replaced, and all lost and
   recovered from the server's copy. It fails if the hub has a TCP port
   open beyond Direct at home's. Stages are switched on as issues land,
   and those that wait say so.
2. **QUIC beside WireGuard.** All of "QUIC and WireGuard on one port",
   with the table as its list of tests. Measured on Windows, and through
   a real router from outside.
3. **The way to a hub.** The roster's `hub` and door key, the fixed name, invites,
   trying ways beside each other, the search on the LAN, waking and
   roaming, the new address by hand, the errors in words. Depends on 2.
   **Then a beta: today's relays work with UDP alone.**

**Part 2: the hub in kakel**

4. **The hub in the desktop kakel.** Start, stop, claim itself, the
   tray, staying awake, quitting, the firewall's answers, Also listen on
   TCP. Depends on 3.
5. **The hub on a server.** `-serve -hub`, the `kakelhub1.` line, adding
   a second hub, `-install` that starts the service. Depends on 4.
6. **A new hub.** Vouched for by the roster, who may name one, a dead
   hub that holds nothing up, telling the old one, gathering, Move the hub
   here, Make this computer the hub, standing down, removing a kakel
   that is the hub. Depends on 4.
7. **Everything is lost.** The recovery sheet, recovering from any
   kakel, the backup file. Depends on 6.

**Part 3: the day**

8. **Make a network, step by step.** Mockups first, shown to the user:
   the steps, the router, the address checks, the passphrase, What to
   share, *Nobody has come in yet*. Depends on 4 to 7.
9. **Join in one page.** The same What to share, the four words,
   `-network-join` on a server. Depends on 8.
10. **The phone's first time.** What is it for, the second code for
    home, one code for each hub. Depends on 4.
11. **Hub and relay.** The words everywhere, WORDING.md, the Sharing
    pane's sentence. Depends on 8.
12. **Linux arm64.** The release, `install.sh`, updates. Depends on
    nothing.
    **Then a beta: the user makes their own network here.**

**Part 4: secrets**

13. **Pushes that can't jam.** Split, set a refused record aside, index
    the store. A fix today's sync needs anyway. Depends on nothing.
14. **Who may open secrets.** Vault keys, the secrets key and its check
    in the roster, wrapping, removal, replacing keys, recovery. Tests
    stop it at every step, then open everything with the new code.
    Depends on 7.
15. **Secrets records.** The table of versions first, then code. A
    random test with three kakels that edit, delete, lock, go away,
    change keys, restore a backup and stop in mid-save: no value ever
    typed may be missing from the items, the kept copies and Recently
    deleted together. A fuzz test on what a hostile kakel can write.
    Depends on 13, 14.
16. **Secrets in the app.** Mockups first. The switch, the questions,
    the first merge, Keep on this computer only, Recently deleted, the
    list after a removal, vault keys for kakels that joined before.
    Depends on 9, 15.

**Part 5**

17. **The docs, and a stranger's try.** USAGE.md gets "Your first
    network", written for Robin, with Windows' warning about an unknown
    publisher in it. An agent that has read nothing else follows it on
    fresh machines, Windows and Linux, and what stops it is fixed. Then
    the user does it. Depends on all.

## Left out

- **Asking the router to forward the port by itself** (UPnP, PCP). Many
  routers have it off, and it lets any program on the network open
  ports. Can be added to step 3 as a button.
- **Reaching a home behind a shared address (CGNAT)** with no server.
  It needs somebody outside to introduce the two.
- **A hub that runs on Windows before anybody signs in.** It needs a
  Windows service, and so an administrator.
- **A hub on macOS**, as kakel has no macOS release (#62).
- **Syncing themes, shortcuts and layouts.**
- **Secrets on servers**, passphrases of key files, phones' keys, and
  secrets for several people.
- **Installing kakel on a saved server from the app.** It would save the
  SSH step for the cabin. Worth its own plan.

## Decisions

The owner said yes to all four on 2026-12-17.

1. **The word "hub"** for the place your computers meet, with "relay"
   kept for the web server that shares windows. Recommended.
2. **The recovery code opens synced secrets too.** Recommended: without
   it, losing every laptop and desktop loses every password. It works
   only with a kakel or a backup file left over. And who finds both the
   sheet and a copy of the records can read them all.
3. **Sync all, or pick?** Recommended: the switch syncs all passwords
   and notes, and single ones can be kept out.
4. **Opening windows on each other is on from the start.** Recommended:
   without it a new network looks broken. The price is that a stolen
   laptop reaches the others until it is removed.

## What the reviews changed

**The day.** The first computer is asked the same questions as the
others, so it can be opened too. The passphrase has its place. The hub
stays awake. The shared-address check asks the router's own address. A
name is the normal way, and a bare address the exception. The server's
command comes after its name. The line for a hub lasts. The phone is
asked what it is for, and gets a code for home. arm64, and a service
that starts. TCP at home is a real switch. The issues were cut smaller.

**The network.** The tag covers the whole datagram, as one caught
datagram gave away the pin. Two connections, as a stalled copy stopped
typing. The table for issue 2. A fixed name in the roster, and LAN
addresses out of it. Ways race on the certificate. A dead hub can be
replaced, which today's code can't do: it was tested, and a careless
version let a removed kakel back in. The old hub stands down.

**The secrets.** What decides who may read is signed by the admin key.
In the draft, a thief with a locked laptop could have put in a key of
their own. Versions name the one they were made on, as counting lost
edits. Deleting is always a click. Recovery keeps working through a
crash. Phones' keys and secrets that open key files stay out. Pushes
can't jam.

**Recovery.** The draft said that the paper code saves everything after
a fire. With the only hub burnt it would have saved nothing. Any kakel
left, or a backup file, now does.

**The fourth review**, of the rewrite. Only the old hub or the recovery
code can name a new hub, as a removed laptop could capture a kakel that
was away. A door key that never changes, as a tag made from the pin shut
out kakels and made the sheet go stale. A dead hub no longer holds up
its own replacement. The old hub is told by the others. A secret's
version carries its whole line, as one step back made false copies and
brought deleted items back. A key that hasn't come yet is waited for. A
removal by a computer without the secrets is finished by one that has
them.

**Not taken.** The hub's keys sealed for a stand-in: the roster vouches
for a new hub instead, so there is no copy to guard. The price is new
codes for phones when a hub dies.
