# Phones on your network: final review (#417)

Reviewed 2026-12-16 against main at 4c656a65 (#405–#416 and the
follow-ups, merged in #419–#438). The reviewer wrote none of it.

## Verdict

**The goal works in the test, and nothing found stops the run on the
real phone. Fix S1 and S2 before you rely on kakel against a lost or
copied phone code.**

`TestPhones` passed all 25 steps on Linux, none skipped, in 726 s. That
covers adding a phone, both tunnels, the start page, T3 Code, SSH, the
home relay gone, a kakel gone, the status, a new key, removing a phone
and an older admin kakel. The relay commands and the screens do what
USAGE.md says. The screens move, and nothing pops.

Nobody could reach past the map, pose as another phone, or get into a
roster. Two of the plan's security promises are weaker than written:

1. **S1.** Somebody with a phone's code can fill a kakel's 64 places at
   the relay. If that kakel is the admin, it can't remove the phone
   through that relay.
2. **S2.** A copied code used through your other relay, or after your
   kakel restarted, gives no line in the Window Log. USAGE.md says it
   does.

#417 stays open until the user's own run, at the foot of this file.

## How it was checked

- **The goal test:** `KAKEL_E2E_NETWORK=1 go test -timeout 40m -count=1
  -run TestPhones ./e2e/ -v`. 25 steps ran, none skipped. The slow ones
  were 2 (the network and its kakels, 108 s), 13 (a wrong public name,
  84 s) and 3 (the relays' keys, 63 s).
- **As an attacker:** throwaway tests in `relay/`, `app/` and `network/`,
  on real relays and kakels on loopback. They are not in this PR. Each
  finding says what its test did.
- **By hand, as a newcomer:** two network relays on 127.0.0.1 in temp
  folders, set up from USAGE.md alone, and a real kakel window on a
  private Xvfb. Created the network, claimed both relays, put WireGuard
  in the roster, offered a port, gave it an address, added a phone,
  and removed it.
- **Screens:** the shot tests for Phones, Add a phone, Phone addresses,
  their menus and dialogs, and the Relays rows, in the dark and the
  light look. Each transition was compared frame by frame in the dark
  look, and looked at in both.
- **The phone's pages:** the start page, the offline pages and the
  fix-a-link box in headless Chrome at 412 px wide, light and dark.
- **Line by line:** the acceptance lines of #405–#416 and the decisions
  in `review/phones-plan.md` against the code.

## Blocking the goal

Nothing found.

## Should fix

### S1. Somebody with a phone's code can stop a kakel from removing that phone

`relay/network.go:181-182` and `relay/network.go:643-645`

A relay lets one key hold 64 requests and streams at once (`mostLive`).
Each phone connection a kakel carries is one of them, next to the
kakel's control socket. Past 64 the relay answers 503 to everything from
that kakel, also to a new roster.

**Situation.** The laptop is the admin and offers a port at a phone
address. Somebody holds the phone's code, and opens 63 connections to
that port. A phone may hold 64 (`relay/wgstack.go:73`).

**Proved.** A throwaway test did that with one phone:

- The laptop's push of the roster without the phone was refused: "one
  kakel may hold 64 requests to the relay at once".
- The laptop couldn't read the roster from that relay.
- The desktop couldn't join the laptop through it.
- The phone's connections went on working.

**How far it goes.** Removal still works when another relay answers: it
tries the next one (`netmember/member.go:480`). Then the laptop ends the
streams itself. It also works from an admin kakel that phones open
nothing on. It fails when every relay the admin can reach is filled. The
code's holder has both tunnels, so they can fill both. By the
code, the way out is to turn Everything off on that kakel, and then
remove the phone. That was not tried, and nothing tells the user.

It also limits honest use: all phones together get about 63 connections
to one kakel through one relay. The plan has 64 for each phone.

**Fix.** Count the streams brought for phones apart from the kakel's own
requests, with their own limit. Or keep some of the 64 for rosters,
events and joins. Test it: with the phone's connections at their limit,
the kakel removes the phone.

### S2. A copied code can be used without a line in the Window Log

`app/netphonelist.go:216-235`, USAGE.md:1979-1981

USAGE.md says: "A phone that comes in from a new address gets a line in
the Window Log, so a code somebody else scanned shows as one phone in
two places."

`phoneFrom` compares addresses for each relay apart, and only in memory.
The first address it sees at a relay is kept with no line. So there is
no line in these two cases:

- **The other relay.** The real phone is on home, and the copy comes in
  through picard.
- **After a restart.** kakel starts again, and the phone then comes from
  an address never seen before.

**Proved.** A throwaway test fed kakel both cases, the first over five
minutes of status. It counted 0 lines each time. The row's tooltip shows
only the last address. The relay's own log does have each address.

**Fix.** Compare with the last address at any relay, and start from the
one saved in `phones-seen.json`. Log the first address at a relay when
the phone is active at another. A phone that moves from Wi-Fi to mobile
data gives a line too, as it does today.

### S3. One bad relay stops the phones of the other

`app/netphones.go:310`, `app/netphones.go:394`, `app/netphones.go:717`

A kakel works on 64 phone knocks at once, shared by all its relays. A
knock's place is kept while the kakel brings the stream to the relay.
That wait has no limit of its own, only the 30 s of the dial
(`relay/join.go:33`).

**Situation.** Somebody controls picard. They send 64 knocks that pass
the checks, for an address picard carries, and never finish the accept.

**Proved.** A throwaway test held all 64 places this way. A knock
through Home was refused after 1, 10, 19 and 28 s. Repeated every 30 s,
it keeps phones out through Home for good. The plan says a bad picard
can open what it carries. It doesn't say it can stop Home.

Also, each knock starts a goroutine before the limit is checked
(`app/netreach.go:412`), and a refusal talks to the relay. So a relay
that sends knocks without end makes goroutines without end.

**Fix.** Give each relay its own places. Limit the accept to the time
the relay itself waits (`WGAnswerLimit`, 8 s). Check the limit before
starting the goroutine, and drop knocks past it.

### S4. Every knock reads and checks the whole roster history

`network/store.go:257`, `network/store.go:289`,
`app/netphones.go:654`, `app/netphones.go:688`

`Store.Roster()` reads every roster version on disk and verifies each
signature, under one lock. A knock does that more than once, as does the
Phones list. Each phone, address, name or relay change adds a version,
and none is dropped, except in a fork.

**Proved.** Measured on a desktop computer:

| Versions | One `Roster()` | 24 connections at once: last one answered |
| --- | --- | --- |
| 7 | 1.6 ms | 112 ms |
| 50 | 12 ms | 713 ms |
| 100 | 50 ms | 2.4 s |

The computer was busy with other work. A test of the store alone gave 18 ms
at 100 versions and 41 ms at 200. The time grows with the history. While a
kakel was also catching up on 43 quick changes, 0 of 24 connections were
answered at 50 versions: each waited past the relay's 8 s.

A network with a few phones stays fast. One that is changed for a year
gets slower at every page the phone opens.

**Fix.** Keep the newest verified roster in memory in `Store`, and read
the chain only when the folder changed.

### S5. Warnings are hard to read in the light look

`view/networktab.go:711`, `view/networktab.go:750`,
`view/networkphones.go:157`, `view/networkaddrs.go:300`

Warning words use `widget.ToastWarningInk`, `#e8b34a`. On the light
look's background that is a contrast of about 1.84 to 1. Text needs 4.5
to 1. In the dark look it is 8 to 9 to 1.

These are the words that matter most: that a relay's key isn't the one
in the network, that a phone's codes are lost, and what keeps phones from
an address.

**Proved.** Computed from the colours in the light-look pictures.

**Fix.** Use a darker amber for words in a light look. It belongs in
gunim, as a token of its own for warning text.

## Nits

- **N1. The tick isn't spoken.** When a code is scanned, "pixel reached
  home" fades in and the page slides on. A screen reader isn't told:
  nothing in `app/` or `view/` calls gunim's `Announce`.
- **N2. Two rows on the start page can read the same.** With names off,
  T3 Code on the desktop and on nas are both "T3 Code"
  (`relay/wgpage.go:639`). Only the address tells them apart. "Done when"
  step 4 says the page lists "T3 Code on desktop" and "T3 Code on nas".
  The plan knows this: a relay isn't given the kakels' names. USAGE.md
  could say it, and tell the reader to turn names on.
- **N3. A forwarded name is looked up as the relay's computer sees it**
  (`relay/wgdns.go:62`). With names on, a phone can learn names in that
  computer's hosts file and its local network. It can't reach them. Say
  it in USAGE.md, or leave private addresses out of the answer.
- **N4. One phone can make the others wait.** 32 knocks may wait for one
  kakel, for all phones together (`relay/wgstack.go:83`). A phone that
  opens a port that hangs can fill them, and the others get "busy". The
  large buffers also go to the first 68 connections, whoever's they are.
- **N5. A changing address fills the relay's log**
  (`relay/wg.go:600-601`). A code's holder who changes port each second
  gives a line each second. kakel's own log has at most one a minute.
- **N6. A knock names the phone but not its key.** A relay that missed
  **Give it a new key…** still lets the old key in, and kakel can't see
  it. It ends when a kakel next reaches that relay: 3.3 s in a test.
  kakel does warn about it ("The old phone keys still work on a relay").
  A key in the knock would close it.
- **N7. A relay's name gets a capital in mid-sentence**: "From the
  internet, Home's tunnel can't be reached", for a relay shown as "home"
  (`app/netphoneadd.go:1197`).
- **N8. USAGE.md's steps for a phone address leave out Everything on**
  (USAGE.md:1799-1808). The kakel with the port must have it on. The
  window says so beside the port and the address.

## Changed from the plan, and accepted

Later issues, PRs or USAGE.md say so for each:

- A service keeps its own port, and several ports share one address. So
  it is `10.98.99.2:3773`, not `:80`, and SSH on nas shares nas's
  address, with no `10.98.99.4` (#405).
- The start page has one script, for the fix-a-link box (#412).
- A relay is called by the first part of its host name, and an offline
  page says "last seen" as a time gone by (#427).
- `.kakel` names are left out of the roster while names are off (#430).
- **Show the codes again…** doesn't move on by itself. A kakel that isn't
  an admin shows the phones without their status (#434).
- A port its kakel offers at 443 gets an `https` link (#437).
- A kakel tries a sync again when a relay refused it (#438).
- Connections past the first 68 get smaller buffers.
- **Export** in Secrets writes phone keys as plain text. USAGE.md says
  so, and importing leaves them out.

## Security, one point at a time

- **A relay reads what it carries.** True as written. SSH stays safe.
- **A compromised relay makes up connections.** It gets only what the
  plan lists. The five checks refused a relay not in `Via`, one with no
  WireGuard key, a SOCKS port, a port no longer offered and Everything
  off. It can also stop the other relay's phones: S3.
- **Lost or stolen phone.** Removing works within 5 s on both relays, and
  ends what is open. S1 is the hole.
- **A photo of the code.** The page warns, and nothing is written to a
  file. The plan's "flapping addresses" don't always show: S2.
- **The phone key in the vault.** Holds. Removing the phone removes it.
- **A phone reaching more than mapped.** Holds. Other addresses, other
  ports and 443 were reset, as were packets from another phone's address.
- **A stolen server kakel** can't change the roster. Holds.
- **A stolen admin laptop** is as the plan says. Removing it lists its
  phones, and offers new keys.
- **A relay that withholds a newer roster.** The plan's window is there,
  and no wider.
- **Older kakels** sign the phone fields on untouched. Holds.
- **A later kakel's entries** are skipped, and don't lock anybody out.

## The parts together

- **The kakel that kept a phone's key is removed, then a relay comes back
  with the old roster.** The remover is told the old keys still work
  there. 3.3 s after the relay listened again, they were dead on both.
- **Two admins change phones at the same moment.** 16 phones added in
  pairs: all 16 were there, no two shared an address, none failed.
- **A relay killed and started again.** The same code works (step 18).
- **An older admin kakel.** It keeps phones when it signs, and the rows it
  leaves behind can be deleted (step 25).
- **Many phones and addresses.** The limits of 64 and 128 hold. S4 is what
  many changes cost.
- **One hostile phone against a relay.** The limits on connections, rate,
  names and memory hold. S1 and N4 are what they miss.

## What was checked and met

| Issue | State |
| --- | --- |
| #405 | Met. The PR and the changed plan hold the answers. |
| #406 | Met. `TestPhones` runs every step. |
| #407 | Met. Each rule has a test. |
| #408 | Met. The throughput in its PR was not measured again. |
| #409 | Met. |
| #410 | Met. |
| #411 | Met. The 10-minute idle WebSocket was not run again. |
| #412 | Met, but for TalkBack, which needs the phone. N2 is close to it. |
| #413 | Met, but for the scan on the real phone. |
| #414 | Met. |
| #415 | Met. S1 is the case its tests miss. |
| #416 | Open: the real relays. The words and USAGE.md are met, but for N8. |

Also sound:

- **Keyboard.** The whole of Add a phone works without a mouse. Focus
  goes back to **Add a phone…** after. In the Remove dialog, Cancel has
  the focus.
- **Names for a screen reader.** Icons, dots, menus and the code have
  them. `TestPhones` finds its controls by role and name.
- **USAGE.md.** `-install`, `-check` and `-network-claim` printed what it
  says. Adding a relay refused a private name in words. The Add a phone
  page said plainly that the relays couldn't be reached from outside.

## Not checked

- A real phone, an iPhone, TalkBack or any real screen reader.
- The real relays, a real router or mobile data.
- Relays on Windows and macOS. `-system`, and systemd starting the unit.
- A WebSocket idle for 10 minutes, and throughput. Both are in earlier
  PRs.
- A phone connecting in the newcomer run. Everything stayed off there, as
  it opens a port on the local network. `TestPhones` covers it.

## The user's run on the phone

Not done yet. The steps are those of "Done when" in
`review/phones-plan.md`, with the ports as they are now.

Phone and Android version:
Date:

| Step | Mobile data | Home Wi-Fi |
| --- | --- | --- |
| 1. Both relays run with `-wireguard-listen :51820`, and UDP 51820 is open to both. | [ ] | same |
| 2. On the laptop: **Add to the network** on both relays. Phone addresses for T3 Code on desktop (home and picard), T3 Code on nas (home only) and SSH on nas (home and picard). | [ ] | same |
| 3. **Add a phone…** says both relays answer from outside, and whether home answers from this Wi-Fi. Both codes scan, and kakel ticks each. | [ ] | [ ] |
| 4. Tailscale off, "home" on. The start page lists the three, each with a green dot. T3 Code on desktop loads, and a prompt runs and streams. It goes on the home screen. `ssh` reaches nas. | [ ] | – |
| 5. "home" on: T3 Code on desktop loads. If step 3 said home doesn't answer here, "picard" does. | – | [ ] |
| 6. Home's relay stopped, "picard" on. The same icon opens the same T3 Code. T3 Code on nas shows the page that says to turn on home. | [ ] | [ ] |
| 7. Home back, nas's kakel stopped. T3 Code on nas shows its offline page at once, and `ssh` fails at once. | [ ] | [ ] |
| 8. The laptop's row says "through home · handshake … ago". | [ ] | [ ] |
| 9. **Remove from network…**. The open T3 Code stops within 5 s, and neither tunnel answers again. | [ ] | [ ] |
| 10. Tailscale stayed off on every machine. | [ ] | [ ] |

Was the page right about home Wi-Fi?

What went wrong:
