# Your network: final review (#362)

Reviewed 2026-12-13 against main at 5fd21759 (#345–#360 and the
follow-ups #377–#395 merged). The reviewer wrote none of it.

## Decisions after the review

- **S7, Paste roster:** dropped by the user. Rosters still pass only
  between kakels that reach each other by device key.
- **N5, a forwarded agent that asks each time:** dropped by the user.
  Forward agent stays on or off per kakel.
- **S10, the invite's QR code and joining from the launcher:** built in
  PR #402.

## Verdict

**Almost. The day works in the goal test, but two gaps stop it working
as the user would set it up.**

`TestYourNetwork` passed all 18 steps on Linux, none skipped, in 227 s.
That covers creating the network, enrolling a desktop and a `kakel
-serve`, shared machines, a shell with the laptop's agent, a port, the
relay killed, a share link, picard as a second relay, lent and carried
keys, removing kakels and recovery. The relay commands (`-check`,
`-install`, `-network-claim`) behaved exactly as USAGE.md says. The
screens read clearly and move.

Two things break the goal outside the test:

1. **B1.** A `kakel -serve` never listens on the LAN when the relay is
   reached by a public name. USAGE.md tells the user to set it up that
   way. So "keep working on the LAN with the home relay down" fails for
   the headless kakel. The test passes only because its relay runs on a
   private address.
2. **B2.** USAGE.md says nothing about keys: lending, carrying, Forward
   agent, or the `authorized_keys` block. CHANGELOG.md leaves out
   almost the whole milestone. A user can't learn the "shell on the
   headless kakel with your keys" part of the goal from any doc.

Fix those two and the goal holds. The should-fix items below are real,
but none stops the day.

## How it was checked

- **The goal test:** `KAKEL_E2E_NETWORK=1 go test ./e2e -run
  'TestYourNetwork$'`, real binaries, each kakel on its own private
  Xvfb. Every step passed. The slow steps were 3 (desktop joins and is
  approved, 39 s), 11 (remove the desktop, 32 s) and 12 (recover, 31 s).
- **By hand:** a network relay on loopback in a temp HOME. `curl -k`
  and `openssl s_client` got no byte and no certificate. `-check` gave
  each of its answers: reachable, unclaimed, wrong fingerprint, cannot
  be reached, with exit status 1 for the last two. `-install` wrote the
  unit with a full `-dir`. `-network-claim` gave a new token while the
  relay ran, and the relay reads it from `network_claim` at claim time.
  `-serve -offer-port` refuses a bad address with a clear sentence.
- **Screens:** the network shot tests (`TestShotsNetwork*`,
  `TestShotsKakels`, `TestShotsShownKakel`, the sync strip, the shared
  gear) on a private Xvfb. Stills and frames were looked at: pages
  cross-fade, rows grow in, the dots and the relay line fade.
- **Line by line:** each acceptance line of #345–#360 and each decision
  in `review/network-plan.md`, against the code. Four reviewers read
  slices in parallel, and every finding below was checked again in the
  code before it went in.

## Blocking the goal

### B1. A `kakel -serve` never goes direct at home when the relay has a public name

- **Where:** `app/netlan.go:261` (`lanSeesRelay`), `app/netlan.go:542`
  (`netLANSee`). `app/serveflags.go` has no way to mark home.
- **Plan line:** issue 8, "only when the address is private and the
  network is one this kakel has seen the relay's LAN address on, or the
  user marked as home". Acceptance: "at home, a 2 GB copy runs at LAN
  speed … Pull the router's WAN cable: the copy keeps going."
- **What happens:** a kakel marks its network home by itself only when
  it reaches the relay at a private address. USAGE.md › Setting up your
  network relays (steps 5–7) has the user put a public name in the
  roster, as `home.example.net:7443`. Inside the house that name gives
  the public address. With the router looping it back, the far end is a
  public address, so `lanPrivate` is false. Without the loop back, the
  relay can't be reached at all, which step 6 itself warns about. A
  laptop or desktop can be marked home by hand in Settings › Network ›
  Direct at home. A headless kakel has no Settings, no flag, and no
  other way.
- **Scenario:** the user follows USAGE.md. The laptop copies 2 GB to the
  home server: it goes out to the internet and back through the relay.
  The home internet drops: the laptop can't reach the server at all,
  though both sit on the same LAN.
- **Why the test missed it:** `e2e/network_test.go:227` (`startRelay`)
  runs the relay on the computer's private address, so every kakel sees
  it there. Step 9 also only checks that a shell already open survives.
  It never opens a new connection with the relay gone.
- **Fix:** a `-serve` flag that marks the network it is on as home, or
  have the relay tell kakels its LAN address so they can recognise it.
  Then make the goal test's relay use a name that resolves to a
  non-private address, and open a new shell in step 9.

### B2. The docs leave out keys, and the changelog leaves out the milestone

- **Where:** USAGE.md › Your kakel network (lines 1268–1436),
  FEATURES.md (lines 144–161), WORDING.md › Your network (lines
  151–164), CHANGELOG.md › Unreleased (lines 10–42).
- **Plan line:** issue 16, "FEATURES.md, USAGE.md ("Your kakel
  network"), WORDING.md, CHANGELOG.md". The docs were written in #387.
  #392 (keys on servers, agent) and #395 (lent and carried keys) merged
  after it and added nothing to them.
- **Missing from USAGE.md and FEATURES.md:**
  - Your keys on your servers: Add key, Write again, the "Let … sign in
    with its own key" ticks, and the Windows administrators file.
  - Forward agent in a kakel card's ⋯ menu, and the one stable
    `SSH_AUTH_SOCK` in held shells.
  - Lend your keys: Off / Ask each time / Without asking, the question
    that names the server, and Allow for 10 minutes.
  - Carry keys to your kakels, its risk, and "replace the key" after a
    removal.
  - Settings › Network › Relays: Add a relay…, trying them in order,
    Replace certificate… and Remove. USAGE.md:1266 says to give picard's
    claim token "when adding picard to your network as its second relay"
    but never says where. USAGE.md:1327 describes one relay only.
- **Missing from CHANGELOG.md:** the network itself, `-relay
  -network-listen`, `-network-claim`, `-install`, `-system`, `-name`,
  `-check`, `-network-join`, `-offer-port`, `-show`, `-relay-pipe
  <name>`, ports, direct at home, shared machines, machines of one
  kakel, remove, replace and recover, keys, lending and carrying. None
  of it is in v0.12.2-beta.30's section either. There is no "relay
  update needed" line.
- **Scenario:** the user reaches the step "open a shell on the headless
  kakel with your keys", with every laptop closed. Nothing they can
  read says lending exists, where to turn it on, or what carrying a key
  costs. The next beta's notes would hide the milestone.

## Should fix

### S1. Sharing a machine with a chosen shell makes an older kakel refuse settings.json

- **Where:** `settings/settings.go:1119` (`hasProfile` passes any
  `shared-` ID), `settings/moveid.go:69` (moves `ServerShells` to the
  shared ID), `app/netmachines.go:1101` (`DropProfilesOn` then takes the
  machine's profiles out of settings.json).
- **Plan line:** issue 9 acceptance, "An older kakel opening the
  laptop's `servers.json` and `settings.json` still reads both." The
  plan's trap: settings.json roams between Windows machines.
- **What happens:** settings.json keeps `ServerShells["shared-…"] =
  "<profile>"`, but the profile now lives only in the network store.
  v0.12.2-beta.30 checks every `ServerShells` entry against `Profiles`
  on load (`settings/settings.go:2266` at that tag) and refuses the
  whole file.
- **Scenario:** picard opens "bash login", a profile. The user shares
  picard. A beta.30 kakel reading the same settings.json (a second
  install, a roaming profile, going back a version) fails with `server
  "shared-…" runs "…", which is not one of its profiles`. Picking a
  shell for any shared machine (`app/machinepane.go:208`) does the
  same. Also, `removeSharedProfile` (`app/netmachines.go:1509`) never
  clears a `ServerShells` entry pointing at the profile it removed.
- **Fix:** keep a shared machine's chosen shell out of `ServerShells`,
  for example in the network folder. Add an "older kakel reads it" test
  with a shell chosen.

### S2. Sharing a machine doesn't take its host key along

- **Where:** `app/netmachines.go:946-1135` (`shareMachines`,
  `sharedNow`) write no `KindHostKey` record. One is written only by
  `netLearnKey` (`app/netmachines.go:753`), on a later dial.
- **Plan line:** issue 9 acceptance, "on the desktop it … opens with no
  host key question".
- **Scenario:** the laptop knows picard from known_hosts and shares it.
  The desktop opens picard before the laptop dials it again: the
  desktop asks the host key question. The goal test's step 6 only checks
  that the machine is listed.
- **Fix:** at share time, put the keys known_hosts holds for the
  machine into its host key record.

### S3. Files default and locations of a shared machine are not shared

- **Where:** `app/netmachines.go:60-80` (`sharedBody`).
- **Plan line:** "Shared: name, address, port, user, `Via`, `Term`,
  `Setup`, folder, profiles, files default, locations, host keys."
- **What happens:** the two stay in the laptop's settings.json under the
  shared ID. Other kakels never get them. No PR says this was cut.
  USAGE.md matches the code, not the plan.
- **Scenario:** the user set picard's file manager to open in
  `/srv/www` with two saved locations. On the desktop, Files on picard
  opens in home with no locations.

### S4. `kakel -relay-pipe <name>` uses only the first relay

- **Where:** `app/relaypipe.go:80` calls `m.Client()`, which always
  takes the first relay (`netmember/member.go:409`).
- **Plan line:** issue 15, "joins try them in order".
- **Scenario:** `~/.ssh/config` has `ProxyCommand kakel -relay-pipe
  nas`. The home relay is down and the laptop is away. kakel's own
  window reaches nas through picard, but `ssh nas` fails.
  USAGE.md:639 ("through the network's relay only") also reads as if
  there were one relay.

### S5. The `-relay-pipe <name>` example in USAGE.md fails at sign-in

- **Where:** USAGE.md:640-646. A network kakel lets in roster device
  keys (`netmember/meet.go:42`) plus keys added with `-allow` or People.
  Plain ssh holds neither. The device key is sealed inside kakel.
  `TestARelayPipeTakesAKakelByName` checks only the `SSH-2.0-` banner.
- **Scenario:** the user copies `Host desk … ProxyCommand kakel
  -relay-pipe desk` and runs `ssh -N -L 3773:localhost:3773 desk`. They
  get "Permission denied (publickey)".
- **Fix:** say that the key must be let in on desk first (People, or
  `-allow`), or make it work with the device key.

### S6. A headless kakel can't turn on another kakel's port

- **Where:** `app/serveflags.go` has `-offer-port` (the offering side)
  only. The using side's choice lives in `ports.json` in the network
  folder, written only from Settings › Network (`app/ports.go`).
- **Plan line:** issue 14, "On each other kakel you turn one on by hand,
  and choose whether it opens at start (headless included)".
- **Scenario:** a second `kakel -serve` box wants T3 Code from the home
  server at its own `localhost:3773`. There is no way to set that up.

### S7. Paste roster was not built, and rosters pass only between kakels reached by device

- **Where:** no Paste roster anywhere in `app/` or `view/`.
  `app/windows.go:395` calls `MeetNetwork` only when `isKakel`, and
  `serve/network.go:146` answers only device keys.
- **Plan lines:** "A newer roster is also handed over on any `serve`
  connection (LAN, Tailscale, ssh), and Settings › Network has **Paste
  roster**." Also the "Lost relay, no second relay" case, and "What the
  review changed": "Rosters handed over `serve` and by Paste, for a lost
  relay."
- **What happens:** the comment at `app/windows.go:390` says the
  narrowing is on purpose (a non-roster server may lie). That is a fair
  reason, but no PR, issue or doc says Paste roster was dropped.
- **Scenario:** the only relay's disk dies. The user starts a new relay
  and adds it from the laptop. A kakel on another site, reached over
  Tailscale by its saved address, never learns the new roster, and
  there is no Paste roster to hand it over by hand.
- **Not blocking:** with picard as a second relay, the goal's own path
  doesn't need it.

### S8. A kakel card's status line jumps instead of fading

- **Where:** `view/kakelcards.go:80` sets `c.sub = role + " · " +
  seenWords(...)`. `view/servercards.go:1386-1397` draws it fresh each
  frame.
- **Rule:** animation first. Issue 6's own acceptance watches this line.
- **Scenario:** the laptop closes. On the desktop its dot fades to grey,
  but the words jump from "online" to "last seen just now" in one
  frame.

### S9. "Last seen" is lost on restart while a kakel stays online

- **Where:** `app/netreach.go:427-447` (`netSeen`). It writes `seen.json`
  only when a kakel goes from online to offline. Nothing is written on
  quit. A failed write is dropped (`_ = os.WriteFile`), against the
  "every error is logged" rule.
- **Scenario:** the desktop sees the laptop online all day. The laptop
  closes, and the desktop restarts for an update an hour later. The card
  says "last seen 2 days ago" or "not seen yet", not "1 h ago".
- **Also:** nothing ticks the words, so with nothing else changing a
  card says "last seen 1 min ago" for an hour. The same is true of
  "· 5 min ago" on a shared machine (`view/networkkeys.go:150`).

### S10. Two parts of the invite flow were left out with no issue

- **Where:** `view/networktab.go:719-762` (`invitePage`) has no QR code.
  `app/launcher.go` has no join.
- **Plan line:** issue 5, "a `kakel://network?…` link, a QR code and one
  line of text", and "paste the invite (Settings › Network › Join, the
  launcher, …)".
- PR #368 lists both under "Not done" (gunim has no QR widget). #349 is
  closed and no issue tracks either. File them, or have the user drop
  them.

### S11. "Add a kakel…" sits at the foot of a very long page

- **Screen:** Settings › Network, as a member (shot `lend-ask.png`, 2300
  px tall at 1000 px wide). The page holds Your kakels, both port
  sections, keys on servers, shared machines, lending, carrying, relays,
  direct at home and This kakel. **Add a kakel…**, the next thing a
  user does after Create, is below all of it.
- **Scenario:** a user who just made the network looks for how to add
  the desktop. The button is three screens down, under "This kakel".
- **Fix:** put Add a kakel… beside Your kakels, at the top.

## Nits

- **N1.** A reused invite gets a vague sentence once the first join was
  approved or refused: `ErrInviteGone` (`netmember/member.go:58`), "it
  was used already, closed, or ran out". The exact "used already" words
  show only while the first join still waits (`relay/network.go:1341`).
  Issue 5 asks for "a sentence saying which".
- **N2.** Kakel cards show a letter badge, not a laptop or server icon
  (`view/kakelcards.go:62`). Issue 6 says "name, icon". People already
  has the role icons (`view/kakelpeople.go:28-31`).
- **N3.** Two rosters of the same version are never swapped over
  `serve` (`serve/network.go:131`, `:218`), so a recovery-signed roster
  at the same height as an admin's (`network.Fork`) doesn't spread
  between kakels that meet.
- **N4.** There's no "Edit on nas" button on a machine of one kakel. The
  gear is hidden instead (`view/servercards.go:1053-1057`), and fades
  out properly. PR #379 doesn't mention the change.
- **N5.** The plan's "on server kakels it can ask each time", for a
  forwarded agent, wasn't built. PR #392 says so, but no issue was
  filed.
- **N6.** `kakel -relay -help` opens by describing only the public relay
  (`relay/run.go:70-76`). `-serve`'s help still says "Everything on
  through the relay; prints the link" (`app/serveflags.go:48-50`), and
  USAGE.md never says a `kakel -serve` in a network needs no `-relay`
  (`app/serveheadless.go:48-55`).
- **N7.** USAGE.md:1152 says `-check`'s "claimed" means "belongs to a
  network". `relay/check.go:235-237` also says it for an unclaimed relay
  whose token was used up.
- **N8.** USAGE.md doesn't name `keys.json` in the relay's `-dir`
  (`relay/networkkeys.go:24`), which holds the wrapped data keys. A
  backup of only the files USAGE.md names loses the older epochs' keys.
- **N9.** USAGE.md:1422 names "Replace the relay certificate…". The
  button is "Replace certificate…" on each relay row
  (`view/networktab.go:580`).
- **N10.** `kakel -relay` ignores mode-only flags outside their mode
  (`relay/run.go:98-108`). `kakel -relay -name foo` with no `-install`
  starts a relay in the foreground. `kakel -serve` refuses the same
  kind of slip.
- **N11.** `kakel -serve -network-join '<invite>' -install` keeps the
  spent invite in the unit's `ExecStart` (`app/serviceunit.go`
  `unitArgs`). Each restart prints "-network-join is not needed again".
  `-allow` is stripped for this reason already.
- **N12.** Add key clears the field before checking the key
  (`view/networkkeys.go:45-49`), so a bad paste is lost and the toast
  leaves nothing to fix.
- **N13.** A port's problem text is cleared in the same frame its fold
  starts closing (`view/networkports.go:164`), so the words vanish before
  the row shrinks. The stream line just below keeps its words while it
  folds.
- **N14.** `NetworkState.Problems` (`app/network.go:113-117`) says "the
  same problem twice is shown twice", but no view reads it. A second
  identical failed click looks like nothing happened. `ForkSince`,
  `Made`, `RelayPin` and `Roster` are also set and never read by the
  view.
- **N15.** A broken `ports.json` is dropped without a log line
  (`netmember/ports.go:297-304`). No port opens at start, and the
  Window Log gives no reason.
- **N16.** With Everything off, a desktop with no agent of its own still
  gives new shells kakel's `SSH_AUTH_SOCK` (`app/networkkeys.go:302-317`),
  which listens only while Everything is on. ssh prints "Error
  connecting to agent" before it falls back.
- **N17.** USAGE.md › Direct at home doesn't say it isn't built on macOS
  (`app/lannet_other.go:8`). The Settings page does say so
  (`view/networktab.go:770`).
- **N18.** The Made Portable dialog doesn't say the copy is outside the
  network. Its settings.json still names `shared-…` IDs in tunnels,
  layouts and copies (`app/windowcmds.go:298`).
- **N19.** `hereKakel.From` is written to `here.json`
  (`app/netmovein.go:42-46`) but only read by one "already moved" guard.

## Open follow-ups already filed

None of these blocks the goal. Each needs a rare race or a failure in
the middle of a recovery.

- **#390** Recovery's push can drop an admin's version pushed in the
  same round trip.
- **#391** A recovery that fails after its first push locks everyone out
  of that relay. Rare (it needs a failed rename), but bad when it
  happens. Worth fixing before the user leans on recovery.
- **#393** A stalled takeover of a stale `authorized_keys` lock can land
  over a fresh lock.
- **#396** A queued lend question can outlive the borrower that asked.

## What was checked and met

Short, so the findings above stand out. Each line was read in the code
and, where the goal test covers it, seen passing.

- **#346:** roster rules (one up, previous hash, signed by an admin of
  the version before), `Fork` and `CheckDrop`, records signed then
  sealed with ID, kind, revision and epoch as additional data, heads,
  delete markers, unknown kinds kept, `crypto/hpke` wrapping, a 144-bit
  recovery code, the store and outbox, the seal moved to
  `internal/sealbox`, the device key sealed by DPAPI or the keyring, and
  every named test plus `FuzzVerify`.
- **#347:** TLS 1.3, a client certificate required, silence on a wrong
  server name (seen by hand), the six doors, size limits, limits by
  device, no `/s/`, page or About.
- **#348:** `-install` (user and `-system`, never over a unit it didn't
  write), `-check`, and USAGE.md on the port forward, dynamic DNS and
  picard beside Caddy.
- **#349:** create, the recovery code shown once, the admin key in the
  vault (made if missing), one-use 15-minute invites carrying address
  and pin, join from Settings, `-network-join`, `-serve -network-join`
  and `kakel://network`, approval always with the plan's words.
- **#350:** the control socket with backoff and reconnect on wake,
  connecting by device ID with the roster's host key, roster keys let in
  on both serving paths, People's "Your kakels", the YOUR KAKELS
  section with fading dot and path chip.
- **#351:** pull and push, later edit wins with the loser logged, a stale
  record refused and named, a wiped relay refilled with no click, the
  sync strip in words, fading.
- **#352:** private addresses only, a network known by prefix and
  gateway, the firewall explained first, the 250 ms race, the
  direct/via chip fading, file copies on their own stream.
- **#353:** nothing new in `servers.json` or inside `settings.json`
  fields (apart from S1), Share / Keep on this kakel only with every
  reference moved, `Via` limited, a changed host key failing
  everywhere.
- **#354:** Show to your kakels and `-serve -show`, the owner-only
  record, faint while away, SSH end to end.
- **#355:** remove asks and says what the kakel may have reached, a new
  epoch, the relay turns it out, peers hang up, its machines grey with
  Take Over / Delete, Replace keys and Replace certificate.
- **#356:** the agent filter refuses the vault challenge at every end,
  the managed block with per-machine server ticks, the stable
  `SSH_AUTH_SOCK` (named pipe on Windows), Forward agent kept per kakel,
  never from a record.
- **#357:** Lend Off / Ask each time / Without asking, the question
  naming the server from `session-bind@openssh.com`, ringing like a
  secret ask; carried keys sealed into `carried.vault`, listed per
  kakel, and removing the kakel says to replace the key.
- **#358:** ports over a `port@kakel` channel on 127.0.0.1 at the same
  port, open at start kept in `ports.json`, never from a record,
  `-offer-port` coming back with the unit, a port in use said and
  logged.
- **#359:** a control socket on each relay, the outbox kept until every
  relay has an edit, joins in order (apart from S4), relay state on the
  page.
- **#360:** the network relays in the Sharing pane as "Home (your kakels
  only)" and never offered for links, saved kakels moved to cards after
  one yes by proven host key, a portable copy joining as its own device.
- **Rules:** no TODO, FIXME or stub in the network code. Every shown
  network error traced reaches the Window Log (apart from S9 and N15).
  The new lists and folds use gunim's `List`, `Fold`, `Segmented`,
  `StatusDot` and fading labels (apart from S8 and N13).
