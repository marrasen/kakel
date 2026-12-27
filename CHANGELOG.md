# Changelog

What changed in each release, for somebody deciding whether to take it.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and the numbering follows [semantic versioning](https://semver.org/spec/v2.0.0.html).

While the major version is 0 the shape is still moving: a minor bump may
change how something behaves.

## Unreleased

## v0.12.2-beta.36

**Your terminals on your phone.** A phone on your network can open kakel in its
browser, with nothing to install but WireGuard. It lists the computers you let it
use. Take over a terminal that is open on one, with what is on its screen, or
start a new one. After the phone has slept, or kakel has restarted, it comes
back to the same terminal.

Update every kakel, also the one that is your hub: the phone's page comes from
the hub, and an older computer can't be opened from it. For a phone you
have already, choose **What it can use…** from its ⋯ menu in
Settings › Network, pick its computers, and scan the codes it shows.

### Added

- **Add a phone** asks which computers the phone may use: all, some or none. You
  can change it, or remove the phone, at any time.
- **A PIN for kakel on the phone**, six digits, asked each time kakel opens there
  and after 15 minutes away. From the fifth wrong PIN there are 3 seconds
  between tries. The tenth at one computer locks the phone, until you choose
  **Unlock** on a laptop or desktop.
- **Copy and paste** in terminals on the phone.
- **Phones reach kakel through**, in Settings › Network, picks which hubs show the
  phone's page. Your hub at home is ticked with the first such phone. A rented
  server isn't: whoever runs it could use your computers through your phones.

Not there yet: files on the phone, and machines beyond your own computers.

### Fixed

- **On Windows**, kakel could fail to read a file of its own network at the
  moment it was being replaced.
- kakel could crash, rarely, as it checked whether a phone could reach a hub.
- A crash or power cut at the wrong moment could make kakel forget which networks
  are your home, or the codes of your shares.
- **Update**, **What's New**, **About** and the restart window show kakel's icon,
  and take their colours from it. They showed a "k" on a blue tile.

## v0.12.2-beta.35

### Changed

- **Files on a server no longer connect again by themselves.** When the
  connection drops, press `F5` to connect. kakel signs in to a server only when
  you do, or where you ticked that it should, as with a tunnel's **Connect
  automatically**. Files on your own kakels still come back by themselves.

### Fixed

- **Take kakel's keys off your machines** said nothing about keys of another
  kakel network on a machine, as one you had before. It now names that network
  and its computers, and asks before it takes them off.

## v0.12.2-beta.34

**kakel no longer puts keys on your machines.** Earlier betas connected to each
shared machine by themselves, and wrote your computers' public keys into
`~/.ssh/authorized_keys` there. beta.31 to beta.33 did, and are withdrawn. That is gone, with *Your keys on your servers*
in Settings › Network. kakel changes nothing on a shared machine, and connects
to one only when you do. To sign in from another computer, keep the key or the
password in Secrets.

Update every laptop and desktop: an older one can write them again. Then take
off what was written, with **Take kakel's keys off your machines** in
Settings › Network. kakel goes to a machine only when you press its button, and
deletes only its own lines.

### Changed

- **Sharing another kakel** says how that one joins your network, with a button
  for *Add a computer…*.
- **Settings › Network** is in plainer words, and *Add a phone* says what each
  step is for.

## v0.12.2-beta.33

**Your own network, step by step.** Create a network now takes you through it,
one page at a time, with what to type in your router and what each thing means.

**Your secrets on all your computers.** Passwords, notes and SSH keys can be
the same on each laptop and desktop, with their earlier values. It is off until
you turn it on.

**Your way back in.** If every laptop and desktop is lost, the recovery
sheet brings your network back from any computer that is left, also a
server, or from a backup file. Update all your kakels, also the servers:
only an updated one can help in a recovery. They then keep what it needs by
themselves. Then make a new recovery sheet, as kakel asks you to: one from an
older kakel lacks the hub's door key.

### Added

- **Every item in Secrets keeps its earlier values.** **History** in a row's
  ⋯ menu lists them, the newest first, with when and on which computer each
  was replaced and what changed, and Show, Copy and Put Back for each. Put Back keeps what it
  replaces. **Forget History…** clears them here and on all your laptops and
  desktops, also those off at the time. They sync with the item, and stay on
  this computer for an item kept here. A vault file with a history is refused
  by an older kakel rather than losing it. See USAGE.md › "Earlier values:
  History".
- **Passwords, notes and SSH keys on all your laptops and desktops.** A switch in
  Secrets, and in Settings › Network, keeps them the same on each. An SSH key
  goes with its passphrase as one item, and kakel signs in with it from memory
  while your secrets are open, with no file written: after the key named for
  the server, the one that let you in last time and your own keys, so a server
  that takes few tries still lets you in, and one that hangs up is connected
  to again with the rest. It is off
  until you turn it on; another computer gets them only after a yes on one that
  has them, and Refuse is the default. Your servers carry them sealed, and your
  recovery sheet opens them. Remove keeps an item 30 days under **Recently
  deleted**, with **Put Back**. **Keep on this computer only…** takes one out of
  the sync. A password from another computer asks before it is first used here,
  naming where it goes, unless this computer's own disk notes it was used,
  saved or typed here. After a computer that could read them is removed,
  Secrets lists what to change, the SSH keys first. See USAGE.md › "Passwords,
  notes and SSH keys on all your laptops and desktops".
- **Create a network, step by step.** Seven steps: the name, the hub, your
  router, your home's name on the internet, a passphrase for your secrets, what
  to share, and the recovery sheet. **Back** keeps what you typed, and if you
  close kakel on the way, it goes on where you were. Each value for the port
  forward has **Copy**. kakel says whether the address your router shows can
  work, and whether your home's name leads there. Nothing is made before you
  click **Create**. A hub on a server, and an older `kakel -relay`, are under
  **Another computer of mine**. See USAGE.md › "Create a network".
- **Join a network in one page.** The invite, a passphrase for your secrets, and
  what this computer shares, with one click on **Join**. A join that gets no
  answer says why, and what you typed stays for a new try.
- **Four words in place of a long fingerprint.** The computer that joins shows
  four words, and the one that lets it in asks which of three sets it shows. A
  wrong pick lets nobody in. With a kakel of beta.32 or older, both still show
  the fingerprint, which says nothing of whether the invite was changed on the way:
  update both first. See USAGE.md › "Add a computer".
- **Works at home only, or reached from outside?** Settings › Network says it
  under the network's name, with who came in last, and what to check when nobody
  can. Your other computers say it too. **Set up away from home…** does the router's
  steps later.
- **The recovery sheet** now has all that a new computer needs: the
  network's name, the hub's address and port, the hub's door key and the
  recovery code. Copy it or save it as a file, and tick **I have it on
  paper** to go on. When something on it changes, kakel says that the sheet
  is old, and shows a new one with the same code.
- **Recover a network** takes the sheet, typed or from a file, and makes the
  new computer the hub in the lost one's place. The computers that are left
  come by themselves and hand over what they know. You see who is in the
  network, and say who stays, before anything changes. Once you have
  said so, it goes on also after kakel was closed. On a computer with no
  secrets yet, their passphrase is asked on the same page, as when you create
  or join a network. Your synced passwords, notes and SSH keys come back with the copy a
  server kept.
- **Save a backup…** saves a file that brings the network back when no
  computer is left. Only the recovery code opens it. Settings › Network says
  how old the last one is.
- **Set aside…** is the way on when kakel can't open your network and never
  will, as after its keys were lost. It moves the network's folder away,
  deletes nothing, and lets you create, join or recover a network. See
  USAGE.md › "Create a network".
- **What a removed computer could read** is one list on all the laptops and
  desktops that sync, with its ticks. Tick an item off on one, and it is ticked
  off on the others. **Edit** ticks off by itself what you change. The list
  holds no names and no passwords. With syncing off, it stays on that computer.
- **Take over anyway** is for a hub that answers but won't give its place up,
  as on a server somebody broke into. It asks for your recovery sheet, and the
  old hub's computer is removed unless you tick it. See USAGE.md › "The old hub
  answers, but won't give its place up".

### Changed

- **A window opened on a computer from afar stays off its screen** while no
  window of kakel is open there, as when kakel is only in the tray. A notice
  there says only which computer opened it, and the tray's menu shows the
  window. What its programs copy, their titles, bells and an agent's question
  stay off that computer; the question is answered from the computer that
  opened it, as before. With no tray there for 20 seconds it shows. With a window of kakel open there, it opens there,
  as before.
- **The Secrets pane fits the room it has.** As it narrows, a step at a time
  and only where the room runs out: first the buttons fold to their icons, each
  saying its name in a tooltip; then User or key and Kind fade out whole,
  leaving Name and Where; last Show, Edit and Remove go into the ⋯ menu. An
  ordinary window keeps every column, none cut short, and Show, Edit and Remove
  in the bar. Type and Copy keep their words, and wide, the auto-lock button
  shows its time. The row selected stays in sight while secrets arrive.
- **Tunnels come back by themselves.** A tunnel or SOCKS proxy with
  **Connect automatically** ticked comes back when the connection to its
  server drops, as when a VPN goes down or the computer sleeps. kakel
  connects to the server again and opens the tunnel in the same row. Before,
  only connections to another kakel came back. See USAGE.md › "Tunnels come
  back too".
- **Saved servers with such a tunnel connect as kakel starts.** If the server
  isn't there yet, as when the VPN isn't up, kakel keeps trying until it is.
  Before, the tunnel opened only once you connected to the server yourself.
- **Hub and relay.** The place where your kakels and phones meet is called the
  hub everywhere now. Settings › Network lists **Every hub, in order**, also
  those run with `kakel -relay -network-listen`, whose lines now start `kakel
  hub:`. A new recovery sheet says *Hub over TCP* and *Hub fingerprint*, and
  an older one still reads. An older kakel skips those two lines, so recover a
  network whose hub takes TCP alone with this kakel or a newer one. "Relay"
  means only the web server that shares windows with a browser. The Sharing
  pane's Relays page says what a relay is, and, in a network, that your kakels
  meet at its hub instead.
- **Add a kakel…** is **Add a computer…** now.
- **Close kakel while an invite is open**, and it shows the invite, or asks its
  question, again when you open it.
- **`kakel -serve -install -network-join` waits until it is let in**, says how it
  went, and only then installs. Refused, it installs nothing. `kakel -serve
  -network-join` says it too.
- **`kakel -network-leave` takes a server out of its network**, and says first what
  it deletes. `-network-join` with an invite to another network than the server's
  stops with an error, where it said that all was well.
- A link, the launcher and `kakel -network-join` open **Join a network** filled
  in. They join when you click **Join**, so you see first what is shared.
- **Cancel** while a join waits takes it back on the other computer too, and an
  invite that ran out or was refused leaves nothing behind. Before, such a join
  could wait for ever.
- When only your own network may use this computer, it is shared again when
  kakel starts, without asking.
- You can let your other computers use this one before there are any.
- **Recover with a code** is **Recover a network** now. It works with no
  hub left. One that still runs is found with the sheet.
- A recovery always lists the whole network first, and gives it a new key,
  so computers you leave out can't read what comes after.
- A hub now lets whoever has the recovery code read its sealed
  records, so the list can show names. The code could open them before too.
- **`kakel -serve -install` keeps a `kakel.service` you wrote or changed
  yourself**, as `kakel.service.bak`, says so, and goes on. Before, it was
  written over.
- **A computer or hub that stops answering shows as offline sooner**: at once
  when kakel quits there, and within 25 seconds when it is cut off or asleep.

### Fixed

- **Remember them for this share** keeps the key the guest signed in with. It
  could, rarely, keep one that is gone once their kakel closes, and then the
  guest was asked about again.
- A wrong passphrase for an SSH key in the older PEM format is always called
  that, and asked for again. About once in 256, kakel said that the file isn't
  a key, and gave up signing in with it.
- **A terminal opened on another kakel starts with its prompt once**, at the
  top, not after a screenful of blank lines, where its pane there was laid
  out smaller before the screen reached it.
- **Two kakels at home meet directly.** Soon after a laptop joins at home, it
  and the hub's computer reach each other straight over the LAN, every time,
  not through the hub in some runs. kakel now tries the hub at its address at
  home on its own, rather than judging by whichever way to the hub was
  fastest. (#507)
- **The first Open Window after a laptop moves to another network opens the
  window.** It could say *Couldn't connect … the connection to the hub was
  lost*, and the second click worked: it had gone on the connection to where
  the hub was. It is now asked for again over the new one. (#509)
- A kakel kept from the last run that took a while to connect no longer takes
  the keyboard from a shell you went on to meanwhile. (#509)
- All Commands runs the saved command, tunnel or folder its line shows, also
  when one was saved or removed while it was open. (#509)
- **Secrets kept on this computer only** are told apart by the system's machine
  ID, not the computer's name: two computers sharing one secrets file, or a
  renamed one, no longer say that kept secrets are missing.
- A Replace import of your own export no longer loses a kept value whose synced
  item was removed since.
- A row marked with Space keeps its mark as it moves to this computer only, so
  Remove removes all that were marked.
- The Secrets pane no longer waits on a secrets file that another kakel holds:
  it shows what it read last, and typing and terminals go on. A busy file says
  *Your secrets are busy in another kakel. Try again in a moment.*, and the
  passphrase you typed stays.
- **New keys stay new with two kakels on one computer.** After Replace keys in
  one kakel, a second on the same computer, as `kakel -serve` beside the
  desktop's, could take it back to its old device ID while the new keys were
  in place, or take itself for removed and leave the network. It now serves
  and connects with the new keys, without a restart. The two also no longer
  lose a vault key each let in at once, or what a key replacement left to
  tidy up. After the update, start every kakel on the computer again before
  you use Replace keys: an older one still running takes itself for removed.
- **Reached from outside** shows on a computer whose clock is more than five
  minutes behind the hub's, at the time it was first heard of.
- **Your other computers come back at once after a recovery.** With
  **Recover a network** and **Make this computer the hub**, they could take
  another half a minute to find the new hub once you had signed. They now
  follow it from when they find it.
- **Open Window, clicked just as a kakel connects, no longer disconnects it.**
  On a narrow Machines pane, the buttons that come with the connection moved the
  status switch to where **Open Window** stood, and a click meant for **Open
  Window** asked to disconnect. The buttons now grow into the room between their
  neighbours as they fade in, so none lies on another, and a button's words come
  only once they fit. The switch's words fade as it runs short of room. The
  switch takes no click for a moment after it moves, or after its state changes
  without you; a click it takes no notice of makes no sound. A click, or Space,
  means what the switch said as you pressed it. You can still undo your own
  **Connect** at once. As the window narrows, cards keep their layout and words
  while the Machines rail slides away, and fold their words over frames. Saying yes
  to **Disconnect** after the connection has dropped no longer shows an error.
  (#560)
- **A guest sees your shared folder again.** Where you stopped sharing its files
  and shared them again at once, a guest whose page was busy could be left with
  an empty Files pane.
- **A file browser connects again by itself.** When the connection to its server
  or kakel dropped, it said "Open its files again to connect again", and stayed
  that way, also after `F5`. Now kakel connects again and the folder comes back.
  After **Disconnect**, or when signing in needs you, `F5` connects. See
  USAGE.md › "Files come back too".
- A window of another kakel that drops every connection before it says what
  windows it has no longer says "Connecting to…" for ever. kakel tries a few
  times, waiting longer each time, then says the connection was lost and offers
  **Retry**. A kakel that drops once, or restarts, still comes back by itself.
  (#551)
- A connection made just as **Replace keys** moved this computer to its new keys
  could, rarely, read its key half replaced. It now reads the old key or the
  new one. (#552)
- A computer removed after it was let in, and before it had the network's key,
  waited at "waiting to be let in" for ever. It now says that it was removed,
  and by whom: another of your computers, or the recovery sheet. It is also told
  after many changes to the network while it waited, and only when a hub proves
  that it was let in. (#550)
- **A computer let in and removed at once is told it was removed.** When a
  computer was let in, and taken out again before it heard, as with the
  recovery sheet used while it joined, it said that nobody let it in. It now
  says that it was removed from the network, and that it can come back with a
  new invite.
- **Open Window on one of your kakels always answers.** Clicked while kakel
  was quietly connecting to it again, as after a laptop moved to another
  network, the click could be lost: nothing opened, and nothing said why. That
  try is now yours. It opens the window in front, or says why it couldn't. A
  kakel kept from the last run that needs your key's passphrase asks for it
  once the network comes, also when the computer started before its Wi-Fi.
- A tunnel to a machine reached through another kakel, with **Connect
  automatically** ticked, opens over that machine when the kakel connects. It
  opened over the kakel's own machine instead.
- **Replace keys** no longer deletes this computer's new admin key when
  another computer changes the network at the same moment. If it happened to
  you, that computer can't change the network any more: remove it on another
  laptop or desktop, and invite it again.
- The recovery sheet now also removes a stolen computer whose admin key was
  written into the line of one of your own.
- After you used the recovery sheet, kakel could later show your first recovery
  code again in place of the new one. That happened when you hadn't yet ticked
  **I have it on paper**, and the old code no longer works. It now shows only
  the code that works.
- On Windows, a laptop that moved to another network could still be looked for
  at your home address, so your other computers couldn't reach it.
- **Your computers connect again after a restart.** A kakel that was
  connected comes back by itself, also when it starts later than this one.
  Before, kakel tried once as it started, said "Couldn't connect", and
  stayed off. Now it tries again by itself, and at once when your network's
  hub says that the other is there. One you disconnected stays off. (#482)
- A kakel whose name came or changed just as it connected was refused, and you
  had to click Open Window again. It is let in now.
- Open Window on a kakel that is off says once why it can't, and no longer
  again and again while kakel waits for it.
- **Notices call a kakel by its name**, as on its card, and not by an ID such
  as `net:8c29…`. So do titles, rows and the list of who is in. When a new
  kakel's name isn't known yet, the notice waits for it a moment. (#483)
- What changed in your network is no longer lost when kakel ends before it
  said so: it says it at the next start. Two computers with the same name are
  told apart by the start of their key.
- **A card says when the hub can't be reached**, as *Can't reach the hub, last
  seen 18:40*, and no longer only when the kakel was last seen, as if it were
  off: nobody can know that then. One you are connected to counts as online.
- All Commands no longer shows, and runs, another command than the one found
  when a machine came or went while it was open.
- A kakel that connects just as the hub stops hears that it stopped. It could
  wait 30 seconds before it tried again.
- Somebody you refused the moment they connected sometimes saw only a lost
  connection. Now they are told that they were refused.
- With the kakel window and `kakel -serve` open on one computer, your other
  computers could see that computer's old addresses for good, as each wrote a
  record of its own for it. kakel now keeps one, the later, and puts two that
  are out there now back to one. And one of them no longer takes back the
  question to be let in to the synced secrets that you asked in the other, so
  you no longer wait for a yes nobody can give. (#536)
- In Settings › Network, a hub with no fingerprint no longer keeps an empty
  line under its name: its icon and dot sit beside the name. When its
  fingerprint becomes known, the line opens under the name. (#535)
- **A window of one of your kakels opens, and is not called someone else's.**
  Opened from the launcher just as the connection to that kakel was made, it
  could say "is not a kakel of your own" instead. That happened when the kakel
  said who it is a moment later, or when the connection dropped before it said
  anything. Now it waits to hear, and one that dropped is connected to again,
  and the window opens then. (#547)

## v0.12.2-beta.32

**Your own network, with one UDP port and no relay server.** This is a
beta of it. It works, but the steps that take you through it, and the
printed recovery sheet, come later: until then, write down the recovery
code that kakel shows. Update all your kakels before you move a network
you have to a hub.

### Added

- **This computer can be your network's hub.** A hub is where your
  kakels and phones meet. In Create a network, pick **This computer**:
  kakel picks a UDP port and says which port to forward on your router,
  and to which address. You need no relay server and no TCP port. While
  the hub runs, kakel stays in the tray when its last window closes, and
  keeps the computer awake while it has mains power. A network that
  blocks UDP can't reach it, unless you also switch on TCP.
- **A server can be the hub.** `kakel -serve -hub` runs one, and prints a
  `kakelhub1.` line to paste into Create a network. **Add a hub…** in
  Settings › Network takes the same line for a second hub. On Linux,
  `-install` makes it start with the computer. See USAGE.md › "The hub on
  a server".
- **Adding your first phone is easier.** While nothing is set up for
  phones, Add a phone first asks what the phone is for. Where your router
  doesn't let a phone at home use your home's public address, it gives a
  second code for use at home.
- **A network relay on UDP alone.** A network relay started with
  `-wireguard-listen` now lets your kakels in on that UDP port too, over
  QUIC, so it needs no TCP port forward. It is on by default;
  `-network-quic=false` turns it off. `-network-host` names its public
  name. A new relay prints a `kakel-claim` line: paste it whole into
  Create a network, at home. Your kakels try UDP at home and outside at
  once, and TCP half a second later while the relay still has it. At
  home they find the relay with one datagram, also after its address
  changed. After sleep or on another network they try again at once.
  The relay's row in Settings › Network › Relays has **Let kakels in
  over UDP**, **Stop using TCP…** and, when it can't be reached, a field
  for its new address; `kakel -serve -hub-at` does the same on a server.
  To move a network you have, update the relay first, then an admin
  kakel, then the others: see USAGE.md › "Over UDP alone". A kakel of
  an older release keeps working over TCP until you stop it, and keeps
  the new roster fields as they are. Invites to a network on UDP alone
  start `kakelnet2.`; an older kakel says to update.
- **Another computer as the hub.** Settings › Network says which
  computer is your network's hub. **Move the hub here…** moves a hub
  that runs: nobody is asked anything, and phones keep their codes.
  **Make this computer the hub** replaces one that is dead or stolen,
  with your recovery sheet. Without the sheet, your other computers ask
  whether it was you; on a server, `kakel -network-accept-hub` asks. An
  admin key alone can't move your network to another hub, take a hub
  off, or change how one is reached: the hub has to say yes. So a stolen
  laptop can't take your network over. Until you remove it, it can
  disturb the network; you are told of each change. One use of your
  recovery sheet always ends that, also against several stolen computers
  at once. It shows everything in your network, each with a tick, and
  your network is exactly what you ticked after it. Your other
  computers follow at once, whatever somebody changes at that moment, and
  no thief is faster: a hub has other changes wait for a few seconds. If
  somebody changed the network while you were looking, kakel says what to
  do again. A computer that came in meanwhile is told that it is out, and
  can be invited again. The addresses your phones open are in the list
  too, and each change of them is a notice with who signed it. An
  admin key that belongs to none of your computers is refused, told, and
  goes with the sheet. Removing a computer lists those it let in; they
  stay unless you tick them. At home, your
  computers find the new hub by themselves. An old hub that wakes up
  later learns of it and stops. Removing the hub's computer offers to
  give the network another hub first. Each change of a hub, its address
  and port too, is a notice on your other computers, with who signed it.
  So is each computer let in or removed, and phones taken off. If two
  computers change the network without knowing of each other, kakel says
  so, and your recovery sheet settles it. See USAGE.md ›
  "Another computer as the hub".
- **Leave a network.** Settings › Network › This kakel has **Leave…**. It
  removes this kakel's own copy of the network and its keys, also when no
  hub or relay answers. Then it can join again, or another network.
- **kakel for Linux on arm64.** A Raspberry Pi, or any 64-bit ARM
  computer with Linux, gets a release of its own. `install.sh` picks it,
  and it updates as on amd64. With no screen, run `kakel -serve` there:
  it needs no display libraries. On a Raspberry Pi, kakel needs the
  64-bit Raspberry Pi OS.
- **`kakel -version`** prints which kakel this is.
- **Windows have names.** Rename Window… in the Pane menu, or a right
  click or F2 on a window's row in Machines, gives a window a name. It
  works for a window of another of your kakels too: the name is changed
  there, and every kakel of yours sees it. `kakel -serve` keeps it when
  it starts again, and a window you have open from there finds its window
  by name. Both kakels need this release. See USAGE.md › "The server's
  windows".
- **Arrange the folders in Machines from the rail.** Right-click a folder
  in the list down the left to make a folder inside it, rename, move or
  remove it, and the room under the list to make one. Double-click a
  folder to rename it there. Drag one onto another, or between two, to
  put it in that place. Removing a folder still moves what was in it up a
  level, with Undo.
- **Windows of your other kakels, connected or not.** The palette and the
  launcher list them by name, remembered from the last connection. Pick
  one, and kakel connects, finds the window and shows it. If it has gone
  there, kakel offers the others. The ⋯ menu of a kakel that is not
  connected has them too. See USAGE.md › "The server's windows".
- **An agent on another of your kakels.** An agent share's page lists
  the other kakels of your network. Tick one, and an agent that runs
  there can use the share's panes with the share's code, as an agent on
  this computer does. Copy Prompt and Set Up… under the kakel are
  written for it. Both kakels need this release, and Everything has to
  be on where the agent runs, as it is with `kakel -serve`. See
  USAGE.md › "An agent on another kakel".

### Fixed

- **A crash when a connection is given up.** Giving up a connection to
  another kakel in the moment after it got through could close the whole
  kakel.
- **`kakel -relay -check` on Windows.** It could say that the check did not
  finish, for a relay that belongs to a network. It says that the relay is
  claimed now.
- **Open Window goes to a tab that runs.** With a tab left from a
  connection that ended, **Open Window** on one of your computers went to
  that dead tab, even with a live one open beside it.
- **Open Window works at the first click.** Clicked while the old
  connection was still closing, or while kakel was connecting again by
  itself, it did nothing and said nothing. Clicked twice, it opens what
  is there once.
- **Connecting no longer brings every kakel window to the front.** On
  Windows, opening a shell on a machine that wasn't connected could pull
  all of kakel's windows over your other programs: each drew the rings
  shown while connecting. Now only the window in front does.
- **A hub or relay whose UDP port is taken always says so.** Now and then
  it started on another port instead, and said it ran on the one asked
  for: nobody could reach it.
- **Checking that a relay answers phones can't stop kakel on Windows.**
  The check used a kind of network socket whose Windows code could
  damage the program's memory as it closed, and Windows then ended
  kakel at once. A relay on Windows that phones use had the same. Both
  use ordinary sockets now.
- **A connection lost right after it was made comes back by itself.** If
  the connection to one of your own kakels dropped before it had said
  anything, kakel took it for somebody's share: it asked whether to
  reconnect, and a window waiting to open there said the connection
  "was ended".
- **One change a relay won't take no longer holds up the others.** A
  kakel sent all its changes to your network in one go, and a relay took
  all of them or none. Now they go in parts. A change the relay won't
  take is set aside, and the rest go. The Window Log names it once, and
  the foot of Machines and Settings › Network say how many there are. It
  is tried again when it changes, when kakel starts, and every hour. This
  works with the relays you have.
- **A network with thousands of records is far quicker.** For one change,
  a kakel and its relay went through all they held, some parts of it many
  times. Now they keep an index. And a relay near its limit of 20,000
  records could lose some when it restarted: no longer.
- **Two kakels on one computer no longer undo each other's changes.** The
  window and `kakel -serve` both keep the network's copy. One could miss
  what the other just wrote, or write an older copy over it. Now they
  take turns, with a lock file the system lets go of if a kakel stops.
- **A relay that refuses a change is no longer said to hide it.** With
  two relays, your other kakels read in the first one's word that a
  change was made, and blamed the second, which never took it. Now a
  relay is told only of what it holds. A change made in the same moment
  as a lost answer, or after a restart, is no longer taken for an old
  copy either.
- **Kakels of a large network can meet.** With about 5,400 records or
  more, two kakels meeting through serve dropped their whole connection.
  Now what each says goes in parts. A kakel from before this release in
  such a network is handed the newest roster, and asked nothing back:
  update it too.
- **Connecting to a kakel again no longer takes its window apart.** With
  a window open here that shows one of another kakel, ending the
  connection and connecting again could move that window's tabs out into
  windows of their own there. The window now shows here again as it is.
- **A window of another kakel stays when the connection comes back.** Now
  and then kakel looked for it before the other kakel had said which
  windows it has, took it for closed, and stopped showing it here.
  A kakel that connects is also no longer told first which windows there
  were when the last one left.
- **Windows: closing a local pane no longer freezes kakel now and then.**
  Windows could hold up the closing of one pane for as long as another
  pane was quiet. kakel now waits for a pane's output in a way that
  can't hold up another, and closes a pane's pipes in the background.

## v0.12.2-beta.31

**A network needs a network relay from this release.** No earlier
release has one: see USAGE.md › Setting up your network relays. The
public relay for share links needs no update. If you run a network
relay built from main before this release, update it and restart it
(`systemctl --user restart kakel-relay`): it now tells your kakels its
LAN addresses, so they go direct at home, and says why a spent invite
can't be used.

**Relay update needed for phones.** Phones reach your network only
through a relay of this release or later that runs with
`-wireguard-listen :51820`. Update kakel on each network relay, add the
flag, let UDP 51820 through its router or firewall, and restart it. Update
your kakels too: one that is too old answers no phone. Without phones
nothing needs to change.

### Added

- **Your kakel network.** Your laptop, desktop and `kakel -serve`
  kakels form a network of their own through a network relay you run,
  in place of Tailscale. A signed roster says which kakels are yours,
  and only a laptop or desktop holding the admin key changes it. The
  relay keeps your shared config sealed, and can't read it. Create one
  in Settings › Network › Create a network: you get a recovery code to
  write down. Every kakel shows the others as cards under Your kakels,
  with a dot, a role icon and "last seen", and Open Window opens one
  with no code and no fingerprint. See USAGE.md › "Your kakel network".
- **Network relays.** `kakel -relay -network-listen :7443` runs one,
  alone or beside the public relay. It speaks TLS 1.3 with its own key
  and answers only your kakels. `-network-claim` prints a new claim
  token. `-install` writes a systemd unit, `-system` writes it for the
  whole machine, and `-name` gives a second unit a name of its own.
  `-check host:port -fingerprint SHA256:…` tests a relay from outside.
  See USAGE.md › Setting up your network relays.
  Settings › Network › Relays adds a second relay (Add a relay…),
  replaces a relay's certificate (Replace certificate…) and removes one.
  Your kakels try the relays in order.
- **Invites.** Settings › Network › Add a computer… makes a one-use
  invite that lasts 15 minutes: a `kakel://network` link, a QR code and
  one line of text. Join with Settings › Network › Join a network, by
  pasting the invite into the launcher (*Join Home*), with `kakel
  -network-join '<the invite>'`, or on a server with `kakel -serve
  -network-join '<the invite>'`. With `-install`, the server's join
  starts as the unit is written, and the unit leaves the spent invite
  out. The kakel that made the invite approves the new one, by its
  device key.
- **Direct at home.** On a home network your kakels reach each other
  without the relay. kakel finds home by itself through the relay's LAN
  addresses, with Settings › Network's switch *This network is home*,
  or with `kakel -serve -home`. A start without `-home` takes away the
  marks `-home` made; marks made in Settings stay. Not built on macOS
  yet.
- **Shared machines.** *Share with your kakels* in a machine's gear
  shares it with every kakel: its address, user, folder, profiles,
  where its files open, its locations, and the host keys
  `~/.ssh/known_hosts` holds for it. Key files, passwords and the shell
  a new terminal runs stay on each kakel. *Keep on this kakel only*
  takes it back.
- **Machines of one kakel.** *Show to your kakels* lets your other
  kakels reach a machine through the one kakel that reaches it, as a
  NAS at home, with SSH from end to end. On a server: `kakel -serve
  -show nas,backup.lan`.
- **Ports of your kakels.** A kakel offers a port, as T3 Code at
  `127.0.0.1:3773`, and another turns it on to reach it at the same
  port on its own `127.0.0.1`. Settings › Network has both sides. On a
  server: `kakel -serve -offer-port 'T3 Code=127.0.0.1:3773'` and
  `kakel -serve -use-port 'nas/T3 Code'`. `-use-port` turns off only
  the ports it turned on itself.
- **Your keys on your servers.** kakel keeps one marked block in
  `~/.ssh/authorized_keys` on each shared machine, and in
  `C:\ProgramData\ssh\administrators_authorized_keys` on Windows. It
  holds your laptops' and desktops' device keys, the keys you list with
  Add key, and each server kakel you tick with *Let \<server\> sign in
  with its own key*. Write again writes it now. Lines outside the block
  are never touched.
- **Forward agent.** A kakel card's ⋯ menu has *Forward agent*: a window
  on that kakel carries your SSH agent there. The shells `kakel -serve`
  holds keep one stable `SSH_AUTH_SOCK`, which reaches the agent of the
  kakel forwarding now. It signs only SSH sign-ins.
- **Lend your keys.** A kakel left on lends its SSH keys to your other
  kakels: Off, Ask each time or Without asking. The question names the
  server signed in to, with Allow, Allow anywhere for 10 minutes and
  Refuse. The key never leaves the lending kakel. When one lender can't
  be reached the next is asked; a Refuse stops it.
- **Carry keys to your kakels.** A key file can be carried, sealed,
  into another kakel's own vault, so it signs in with every laptop
  closed. While carried, anything run on that kakel can use it.
  Removing that kakel says to replace the key.
- **Remove, replace and recover.** *Remove from network…* on a kakel's
  card says what it may have reached, then shuts it out and seals what
  changes after with a new key. *Replace this kakel's keys…* and
  *Replace certificate…* replace keys in place. *Recover with a code*
  takes the network back on a fresh kakel when every laptop and desktop
  is lost.
- **`kakel -relay-pipe <name>`** reaches a kakel of your network by
  name, for plain ssh's `ProxyCommand`. It tries the network's relays
  in order. Plain ssh signs in with your own key, so let it in first.
- **Kakels you saved before move into your network.** When a kakel
  you saved, by an address or a relay code, joins your network, kakel
  asks once: *Move these kakels into your network?* Each one ticked
  moves to its card under Your kakels, keeping its name, its folder,
  its kept tunnels and the reconnect at start, and leaves the saved
  list. One connected now is connected again through the network, with
  its tabs. The match is by host key, never by name, and the Window Log
  says what moved. Nothing moves without the yes.
- **The network's relays in the Sharing pane.** Set up › Relays lists
  them as "Home (your kakels only)", with their address. They are never
  offered for links or shares: share links keep going through the
  public relays, so a guest on a phone types in a shared window while
  your network kakels keep working.
- **Phones on your network.** A phone with the WireGuard app, and no
  kakel on it, opens the services you choose on your kakels. A network
  relay started with `-wireguard-listen :51820` is the tunnel's other end,
  and needs no root. Settings › Network › Phones › Add a phone… tries
  each relay's tunnel from outside and from here, then shows one QR code
  per relay. Phones shows when each phone connected last, and renames it,
  shows its codes again, gives it a new key or removes it. The Window Log
  says when a phone comes in through another relay or from another
  address. See USAGE.md › Phones on your network.
- **Phone addresses.** Settings › Network › Phone addresses gives a port a
  kakel offers an address in the tunnel, as `10.98.99.2:3773`. A service
  keeps its own port, so several share one address. You pick which relays
  carry each address. Names, as `t3.desktop.kakel`, are a switch, and
  start off.
- **A start page for phones**, at `http://10.98.99.1`: what the phone can
  open, which kakels are on the relay, and a box that opens a pairing link
  made for the computer's own address.
- **Offer this computer's SSH** offers port 22 here in one click, for your
  kakels and for phones you give an address for it.
- **Folders in the Machines pane.** Add › New Folder… makes one, and
  folders can hold folders. Drag a saved server or a folder onto a
  folder to move it, or use the ⋯ menu or the keys: N, F2, M, Delete,
  and Alt with the arrow keys. A removed folder comes back with Undo. In
  a wide pane, a list down the left picks what the cards show:
  Connected, Jump hosts, All machines or one folder.
- **Add to Agent Share in the palette.** Ctrl+Shift+K offers "Add to
  Agent Share: \<name\>" for each agent share the terminal in front is
  not in yet.
- **USAGE.md › "Your kakel network"** walks through all of the above:
  creating a network, invites, relays and what to back up, direct at
  home, shared machines, machines of one kakel, your keys on your
  servers, Forward agent, lending and carrying keys, ports, removing,
  replacing and recovering, and links beside the network.

### Changed

- A machine's card groups its tabs by the window they are in, when kakel
  has more than one window or the machine keeps windows of its own. A
  click on a window's row brings it to the front.
- A saved server that others connect through is one small line while
  nothing is open on it. Press J, or use its menu, to set its size. Its
  card says how many connections go through it.
- kakel offers an update only after checking its signature.
  Before, the signature was checked only when it was installed.
- A portable copy's name in a network ends in "(portable)", so it and
  the kakel installed on the same computer have two cards you can tell
  apart.
- A kakel's record in the network now carries its host key from before
  it joined, signed with that key, and a slow salted hash of its relay
  code, for the move above. A kakel that can't sign with the host key it
  names is never offered, so a stolen server can't pose as another
  kakel. The hash takes years to undo by trying every code, and the code
  itself is never written. Older kakels ignore both.

### Fixed

- The quick picker opens at the top of its list. With more than ten
  items it opened a few pixels down.
- An update that could not finish at its first start is finished soon
  after, so Windows' list of installed apps no longer keeps the old
  version until the next start.
- On Windows, text no longer jumps as a control greys out or comes back.

## v0.12.2-beta.30

No relay update is needed: a relay at v0.12.2-beta.29 does everything
here. The new ways of working with a server need this release on both
the server and the laptop. One setting this release writes does not
load in v0.12.2-beta.29: a tunnel's name. That kakel refuses a settings
file with a named tunnel in it, so clear the names before going back.

### Added

- **`kakel -serve` runs kakel on a Linux server with no screen.** It
  opens no window and needs no display. It turns Everything on through
  a relay, the one given with `-relay` or the default one, and prints
  the link, the code and the host key's fingerprint. `-port N` listens
  on a port as well. With no key let in yet, the link carries a
  one-time code after a `+`. The first kakel to connect with it is let
  in, and its key is kept. The code then lets nobody else in, and
  twenty wrong tries use it up. `-allow a.pub,b.pub` lets keys in
  directly. `kakel -serve -install` writes a systemd user unit and says
  how to turn it on. USAGE.md › "Running kakel on a server" has the
  steps.
- **A server's shells outlive kakel.** Under `kakel -serve`, the shells
  run in a small process of their own, the holder. When kakel stops or
  restarts, the shells keep running. When it starts again, each comes
  back as a tab with its screen and scrollback. A shell that ended
  meanwhile shows "The shell has finished" with its exit status.
  Closing a tab ends its shell. `systemctl --user restart kakel`
  restarts kakel alone. The desktop kakel starts its shells as before.
- **Updating kakel on a server keeps every shell.** When `kakel -serve`
  starts as a newer version, the holder moves to it in place. The
  shells keep running, and every terminal keeps its screen, scrollback,
  size and title. If the newer version cannot take over, the holder
  goes back to the old one, and the Window Log says why.
- **A server keeps its windows across a restart.** Its windows, tabs,
  splits, the tab in front and the names given to tabs come back as
  they were, each tab on its own shell. They are saved in `tabs.json`
  in the holder's folder. A shell the file does not list comes back as
  a tab in the first window. A tab whose shell has ended is left out,
  and the Window Log says so.
- **The laptop reconnects to your own kakel by itself.** When the
  connection to a kakel you reach with your own key drops, kakel tries
  again at once, then after longer and longer waits, up to every 30 s.
  It tries straight away when the computer wakes or its network
  changes. Each pane shows "Reconnecting…", then goes back to the same
  shell with its screen. A sign-in that needs you, such as a changed
  host key, stops the tries and says why. Disconnect on the card stops
  them too.
- **kakel remembers your own kakel and connects to it at start.**
  Joining a kakel's Everything with your own key saves it in Machines,
  once. Connecting opens the tabs it has open, in its order, and a new
  shell only when it has none. kakel notes which of your own kakels are
  connected as it quits, and connects to them again at its next start.
- **Open a server's window on the laptop.** The ⋯ menu on the server's
  card lists its windows under Open Window. The window on the laptop is
  arranged like the server's and stays the same both ways: moving,
  splitting and reordering tabs, and the tab in front. A new tab opens
  on the server. Close Tab ends the shell on the server, and asks first
  while a program runs. Closing the laptop's window leaves the server's
  tabs open. The window's title starts with the server's name, and a
  thin edge in the card's colour fades in round it.
- **Tunnels have names.** The tunnel form has a Name field. A named
  tunnel shows its name in place of its ports in the machine pane, the
  sidebar, the launcher, the palette, the tunnel's bar and its notices.
  The launcher and the palette find it by its name.
- **A tunnel's log and the connection log can be selected and copied.**
  Drag to select lines, double-click for a word and triple-click for a
  line. Ctrl+C copies and Ctrl+A selects every line. A line cut short
  on screen is copied whole.
- **An agent asking in a pane out of sight gets your attention.** The
  window's edges ring and the bell sounds, as for a bell. When the
  window does not have the keyboard, it also asks for attention in the
  taskbar, and the edges ring again every 30 s, up to 10 times, until
  you see the ask. The pane's tab shows an "Agent asks" badge until the
  ask ends, and its sidebar row says "agent asks". This follows the
  bell's settings, whose row is now "The bell rings, or an agent asks".

### Changed

- **An open tunnel's ports are locked.** While a tunnel is open, Listen
  on, Forward to and Direction are disabled. Its name and Connect
  automatically can still change, and a new name shows at once.
- **A dropped share connection says what happened in words**: "The
  connection broke." or "It stopped answering." The raw error goes to
  the Window Log. A connection to your own kakel shows no box, as it
  reconnects by itself.
- **kakel ends cleanly on SIGTERM and SIGHUP**, as on Ctrl+C. This
  holds for the desktop kakel too.

### Fixed

- **Relay notices no longer pile up after a sleep.** Opening the lid
  could show a dozen notices about relays that could not be reached. A
  relay connection that has worked before now warns only after about
  48 s of failed tries. One that has never worked still warns at once.
  Each connection has one notice at most, and it closes by itself when
  the relay is reached again. Every drop still goes to the Window Log.
- **Dragging several remote files out works on Windows.** Dragging them
  from a server's Files pane to Explorer, Slack or another program did
  nothing. One file worked.
- **An agent share shows one pill in the menu bar**, not two with the
  same name. A pill's name now ends in "…" past 220 px.
- **A tunnel whose settings cannot be saved does not open.** Before, it
  opened anyway and showed "Couldn't save the tunnel". It now shows
  "Couldn't open the tunnel" with the reason.
- **A link typed into Connect to Another kakel stays whole.** Before,
  it was split into relay and code as soon as its start read as a
  link, and what was typed after it was lost. A pasted link is still
  split.

## v0.12.2-beta.29

No relay update is needed: a relay at v0.12.2-beta.28 does everything
here. A relay updated to this release only says "shares" rather than
"shared windows" in its own messages. A guest's browser page comes from
the host's kakel, so the host needs this release for its guests to get
the new page. Settings this release writes still load in
v0.12.2-beta.28.

### Added

- **Every share's one-time link opens in a web browser.** New Link on a
  saved share makes a `relay/s/…` link. It opens in any browser, and the
  page offers Open in kakel. The link shows on the share's page with
  Copy and the time it runs out, and folds away once it is used, let go
  or out of time. It lets one person in, once. A link made before the
  share was turned off is refused after it is on again. The question
  names the guest as they named themselves, with their browser or
  kakel: "Someone calling themselves Bob asks to join Pairing". The
  share keeps its place on the relay across off, on and a restart, and
  Remove Share… has the relay forget it. Connect to Another kakel still
  reads the old `#code/share/secret` links, for this release.
- **The Everything share makes one-time links too, with a warning.**
  Remote access, now called the Everything share, has One-time links
  and New Link while it is on through a relay. Beside New Link, in red:
  "This link lets whoever opens it use this whole computer as you." Ask
  me each time comes with it, and ticking links turns Ask on, so an
  existing setup never lets a link in unasked. With Ask off, as to reach
  your own computer from a browser with nobody at home, a guest let in
  is told to you in a notice and the Window Log: "Bob is in, by a
  one-time link". A saved share with Ask off now says "Bob joined
  Pairing" the same way; before, nothing did. Remember them is never
  offered for a link guest.
- **A browser guest sees every window a share gives.** Before, only the
  first. On a desktop the windows stand side by side, and a window that
  opens later slides in at the right. On a phone, a switcher under the
  bar moves between them. A window opened from a layout shows the
  layout's name, such as "Customer X prod". Arrange like <host>, in
  kakel, now takes every window the share gives too.
- **Many agent shares.** Share with Agent… makes a new agent share each
  time, each with its own panes, options and code. An agent with one
  share's code reaches only that share's panes, and a pane can be in
  two shares with different options. Each agent share's page has New
  Code, which puts out the agent the old code let in, and Remove
  Share…. Codes now last across a restart, and so does whether the
  share is on. Codes now read `gt2-…` and carry no port: `kakel -mcp`
  finds kakel by a file in the settings folder, and gives a code only
  to the kakel that wrote it. Old `gt1-…` codes work for this release.
- **Picked panes and windows last a restart.** A share keeps each
  picked window's and pane's place in its layout. When the layout opens
  again, the share has them back and stays as it was. This holds for
  every agent share too. A pane picked from no layout shows as "Not
  open since kakel restarted", with Remove, and picking such a pane
  offers "Save this window as a layout to keep it shared after a
  restart". A picked pane that closes shows "Closed." and comes back
  when its layout opens it again. With a layout open twice, the share
  takes the window that opened first, and says so. New layouts get
  random ids, so a share can never reach a pane it was not picked as;
  existing layouts keep theirs, and their shortcuts still work.
- **A share names itself when you don't.** With the name left empty, a
  share is named after what it gives and to whom: Share 1, Everything
  2, Window "log", "make test" on picard, "make test" and 2 more,
  Folder "Downloads", Agent: "make test", or "make test" for Anna. The
  name follows the share until someone is first let in, then stays.
  A typed name is never replaced, and clearing it goes back to the
  made-up one. The page, the list, the card and the chip fade to a new
  name.
- **Come back from another tab is a share setting.** A tick under
  One-time links, off to begin with. With it on, a guest who opens the
  link again in a new tab comes straight back in.
- **Join a share by its code on a computer with no SSH key.** Before,
  Connect to Another kakel › Through a relay failed with "no keys to
  offer" when `~/.ssh` was empty and no SSH agent ran, as on most
  Windows computers. kakel now makes a key of its own for this,
  `kakel_key` in its settings folder, only when none of yours signs in.
  It never writes in `~/.ssh`. "Remember them for this share" works
  with it, so a remembered guest comes back in unasked. Help › File
  Locations and Settings › Files list it.

### Changed

- **Terminals draw in DejaVu Sans Mono by default**, in place of Go
  Mono, in all four styles: regular, bold, oblique and bold oblique.
  Settings › Appearance › "Go Mono (bundled)" brings back the old
  look. Anyone who picked Go Mono from the menu stays on it, and the
  `font.use.bundled` shortcut still picks it. The new default has
  `font.use.default`.
  - At the default 15 px the cells are the same size, 9 × 17, so a new
    window opens on 80 × 30 at 732 × 556, as before.
  - At some sizes a cell is one device pixel taller than in Go Mono,
    so a window of the same size shows a row or two fewer. At scale 1,
    16 px goes from 10 × 18 to 10 × 19, and a new window at 16 px opens
    at 812 × 616 rather than 812 × 586. Sizes 8 to 30 px at scales 1,
    1.25, 1.5 and 2 differ at 23 of those 92 pairs.
  - A new window opens at the size of the font it opens in, so the IBM
    VGA face now opens at its own size, not Go Mono's.
  - A guest's browser page draws DejaVu Sans Mono whatever font the
    host uses.
- **Off is a pause for every share.** Turning a share off puts out
  whoever is in and keeps everything else: name, where, who, what, the
  code, the port, the people and each pane's options. A code changes
  only on New Code, and Remove Share… is the only way to throw a share
  away. Before, turning the agent share off dropped its panes.
- **Share This Window… makes a saved share.** It has one-time links,
  Ask me each time, the default relay and Type, turns on, copies a
  link and opens the share's page. Doing it again on the same window
  makes a new link for the same share. Stop Sharing Window turns off
  every share that gives the window, and asks first, naming them, when
  one gives other windows too. Closing a shared window turns the share
  it made off, and Share This Window… on another window takes it up
  again. A share you set up by hand in Sharing stays on as before.
  Window links are no longer a feature of their own. The Allow
  question no longer offers Watch or Type: the guest gets what the
  share says, which its page changes at any time. Guest rows are back
  in the window's sidebar, as "Guest: Bob", with × to put them out.
- **The Sharing pane is rebuilt on gunim's widgets.** Remote access is
  called Everything everywhere, and is still found by "remote access"
  in the palette. Through shows only when there is a choice, and its
  first choice reads Directly. "Listen on: This computer only / All
  networks" is now "Reached from: Here only / Any network". Save folds
  in beside a name or port only once it changes. Badges mean the same
  everywhere: grey Off, green On, blue "On · N in", amber "N waits".
  Disabled controls are drawn at 60% rather than 40%, so their words
  read at 4.2:1 on light themes and 6.2:1 on dark. Making a share an
  agent's no longer drops picks without asking: it names what the
  agent cannot take, and Cancel leaves the share as it was.
- **Settings, Shortcuts and the window have gunim's stock look.**
  Settings sections are cards, with what each setting does in smaller
  words that wrap later. The title bar has a rule under it, the palette
  shows its Esc key, the gap between panes is 2 px with a faint grip,
  and base text is 13 px. Dialog headings are 15 px, from 17. The
  palette marks matched letters in the accent, not a filled box. The
  launcher's and the Shortcuts list's selection glide from row to row
  rather than jump. Saved text sizes draw as before, and colour edits
  of the old `kakel.row.active` and `kakel.row.hover` now apply to
  `row.select` and `row.hover`. The theme editor's Text size is in
  pixels, 8 to 32.
- **Every word reads and every choice stands apart, in every theme.**
  Words read at 4.5:1 or more on whatever they sit on. Settings
  captions read at 5.84:1 in Marshmallow, from 2.60, and 5.71:1 in
  Paper, from 3.22. A chosen row, in lists, tables, menus, the palette,
  the sidebar, the launcher, the Shortcuts list and the split chooser,
  carries an accent mark at its left, which stands 3:1 apart where the
  row's own wash does not. In Dark the palette's lit line stands 1.34:1
  apart and its mark 6.37:1. Marshmallow's pink is deeper for it. The
  Contrast theme is clearly stronger: its washes stand 3:1 apart on
  their own, its marks 4.5:1, and a line runs round the chosen row.
- **Space acts as it comes up**, on kakel's own button-like controls as
  on gunim's: the sidebar's rows, a machine card's header, the split
  chooser's pane pictures, the pane switcher, the start-lines map and
  the Jobs card's boxes. Before, each acted on Space down and again on
  every key repeat.
- **Words for shares.** "Join Shared Window" is now Join Share. A
  browser guest's page says "Join a share", and "You see the windows,
  panes or folders the host shares." A guest reads "stopped sharing."
  and "You left the share".

### Fixed

- **An agent whose client restarts `kakel -mcp` each turn leaves
  quietly.** On Windows it logged "wsarecv: An existing connection was
  forcibly closed" as an error each time. kakel now logs "Agent
  disconnected", and the agent is told to use the same code again,
  which still works while the share is on.
- **A saved share's folders open right after joining again.** A Files
  pane failed at once with "the shared folder is not reached now" if it
  asked before the host had said which folders it gives. It now waits
  for that, up to 30 seconds.
- **A guest kakel that quit just after joining keeps a key the host
  knows.** With Come back from another tab on, it could keep a key the
  host had not taken yet, and coming back said "This link was already
  used".
- **A ticked box on a share's page stays ticked.** On a busy computer,
  a box could untick for a moment and tick again.
- **Changing Size set by reaches guests already in.** Before, it
  changed nothing until they joined again.
- **An allowed guest no longer shows as waiting**, with no name, until
  something else changed.
- **A guest following you keeps track** when you work in a window the
  share does not give.
- **All Commands keeps the keyboard** when opened while a pane is still
  starting. Before, the pane took it as it came to the front, and
  clicking the field did not bring it back.
- **Share with Agent opens the new share's page**, not sometimes the
  overview.
- **A browser guest's page no longer leaks** the graphics program a
  renderer had started compiling when it was let go before it first
  drew.

## v0.12.2-beta.28

### Added

- **One Sharing pane for everything kakel shares.** Share → Sharing
  lists every way into this kakel: remote access, saved shares, window
  links and Share with Agent, with who is in each now. It also holds
  People, the relay list, and Tunnels with ssh with its commands filled
  in. The Share menu's sharing items and every sharing chip open it on
  their page, and Stop all sharing turns everything off at once. It
  replaces the Remote Access dialogs, the Share Window with Link
  dialog, the agent share's dialogs, Tunnels with ssh and Settings ›
  Sharing. Allow or Refuse, and "Turn on remote access again?" at
  start, are still dialogs.
- **Saved shares.** Name a share, then choose where it is reached (a
  relay, a port of this computer, or both), who may come in (people you
  know by their kakel's key, one-time links, a code, and Ask me each
  time), what they get (everything, or the windows, panes and folders
  you pick)
  and whether they watch or type. Size set by is part of each share,
  and by default the person joining sets it. Keep while away says how
  long a place is kept for someone whose connection drops. Each share
  turns on and off on its own, and the people in it are listed under it,
  with Disconnect. New Link makes a one-time link that lets one person
  in, once, within 15 minutes. Allowing someone can remember their key
  for that share alone, never for remote access. Another kakel joins a
  share with Connect to Another kakel…: by its address and a known key,
  by the relay and the share's code, or with a one-time link. A share
  reached through a relay needs the relay updated to this release.
- **People.** One list of the kakels you know, by their public key. A
  person's page says which shares let them in and whether they have
  remote access, and Remove Person… takes all of it away at once.
- **One relay list.** Remote access, saved shares, window links and
  Connect to Another kakel pick from one list, under Set up › Relays.
  The relays kakel kept apart for each are moved onto it as it reads its
  settings, each use keeping its own Through. The star picks the one new
  shares use.
- **A window link joined in kakel is in the Machines pane.** It stands
  under Shared with you, as a card with the host's name, what you may do
  and the host's panes. Its panes are ordinary panes: split, tabbed,
  moved to another window, saved in a layout, and handed to your own
  agent where you can type. Arrange like <host> and Follow <host> offer
  the host's arrangement without forcing it, Close Pane closes a pane
  here alone, and Open Folder opens the shared folder in a Files pane.
  This replaces the separate guest window.
- **A saved share you join is under Shared with you too.** Joined from
  Connect to Another kakel, by its code, a one-time link or your key,
  it gets the same card a window link gets, with what you may do, the
  host's panes, the switch to leave, Arrange like and Follow. The pane
  the host is in opens as you are let in, rather than a new shell.
  Remote access stays a machine under Connected.
- **Share folders in a saved share.** On a share's page, What they get
  › Pick has a Folders list. Add Folder… adds a folder of this
  computer, and each folder is None, Look or Change. Change lets them
  create, rename, write and delete there. Someone who joins the share
  in kakel opens its folders in a Files pane from the share's card.
  They reach nothing above a shared folder, and its files open only in
  kakel's viewer, or by Download.
- **The guest arranges the panes on a computer.** On the guest's page in
  a desktop browser, tabs and splits can be made, moved and closed as in
  kakel. A tab closed there closes for the guest alone: the host keeps
  the pane. Arrange like <host> on the bar puts the host's arrangement
  back, and Follow <host> still follows the host from pane to pane. A
  phone shows one pane at a time, as before. The page comes from the
  host's kakel, so the host needs this version for its guests to have it.

### Changed

- **Share with Agent has one name**, in place of "Share Panes…", "Share
  with an Agent", "Agent Share" and "Share Pane with Agent". It is a
  share of its own in the Sharing pane, reached on this computer only,
  and lists the terminals of every window, not only this one's. Each
  pane ticked starts Read only, with the other three boxes off, and a
  change to one pane changes that pane alone. Before, a new pane took
  the boxes last ticked anywhere. A pane of another kakel, or of a share
  you joined, can be ticked where you may type in it. A shortcut saved
  for the old command keeps working.
- **Remote access is the first share in the Sharing pane**, named Remote
  access, and works as before. Add Key… adds the key to People with
  remote access.
- **Window links run on the same protocol as remote access.** A host
  and a guest on different versions are told so, and the page says which
  is older.
- **One busy pane no longer holds up the others for a kakel connected
  over a slow line.** Output goes no faster than the other end takes it,
  and output that waited too long is replaced by the screen as it is
  now. On a 1 Mbit/s line with 150 ms there and back, an echo in another
  pane during a flood took 23.6 s and now takes 0.28 s. Output replaced
  this way is not in the other end's scrollback: scrolling back there
  jumps from the screen to what was before the flood. The pane here
  keeps every line.
- **Sharing says one name for each thing.** In the guest's choices,
  Only watch is now Watch, and Size for is Size set by. A person is
  removed with Remove Person…, not forgotten. The computer kakel runs on
  is "this computer" everywhere, as in This computer only on a share's
  port and in Through. A bad port, proxy or relay URL says Invalid port,
  Invalid proxy or Invalid relay URL, and an empty share name says Enter
  a name. The Pane menu of a joined share's pane says Share with Agent.

## v0.12.2-beta.27

### Added

- **Open a shared window in your own kakel.** A share link now opens in
  a kakel window, not only the browser. Paste it into Connect to Another
  kakel…, type it into the launcher or the palette (Join Shared Window),
  or start `kakel -join <link>`. The window asks for your name and waits
  for Join, as the browser page does, and gives no more than the page
  does. Files download and upload through the system's own dialogs, and
  open only in kakel's viewer.
- **Open in kakel on the guest's page.** On a computer with Windows or
  Linux, the page has Open in kakel, which hands the link to kakel
  through a `kakel://` link. The installer registers these links; an
  installed kakel gets them at its next update. Join Here stays on the
  page, to join in the browser after all. The relay must be updated for
  this button to work.
- **Versions are checked.** A host and a guest now say which version of
  the share's wire they speak. A kakel guest and a host on different
  versions are told so in plain words, with which kakel is older, and
  the guest's window offers Open in Browser.

### Changed

- **Files on a server go much faster.** Copying, moving, deleting,
  zipping and extracting on a machine over its kakel connection now
  work on many small files at once, not one after another. 200 small
  files over a 20 ms round trip took 26 s to copy from a server and
  now take 1.1 s. A big file is written with many pieces on their way:
  16 MB over a 20 ms round trip takes 0.5 s, from 11 s. Deleting a
  tree of many small folders is four to eight times faster.

### Fixed

- A password typed into Quick Connect as `user:password@host` no
  longer shows in the machine's name, in Machines, in popups or in the
  log, and is no longer sent as part of the login name. It is kept in
  memory only, for reconnecting. If the server refuses it, kakel tries
  the password saved in Secrets next, then asks.
- A guest knocking on a window that already has eight guests waiting
  is now told the window is busy, instead of timing out after twenty
  seconds with "context deadline exceeded". This needs the relay
  updated too.
- The top bar on a shared window's page no longer blinks when a
  terminal renames itself many times a second.

## v0.12.2-beta.26

### Changed

- When an agent asks you to type a password into a pane, a small chip
  at the end of the cursor's line says what it wants, and goes away
  once you have typed it and pressed Enter, or the agent stops waiting.
  Nothing is written into the terminal any more, so the program's
  screen, its cursor and the lines you scroll back through stay as the
  program left them. A guest on a shared window sees the chip too, and
  what the guest types answers the ask, as yours does.

## v0.12.2-beta.25

### Changed

- On the guest's page, with Size for: The guest, a phone's keyboard
  opening no longer shrinks the terminal's text and snaps it back. The
  text keeps its size and glides up, so the cursor's line stays in
  view, and stays put when the program's new size comes. As the
  keyboard closes, lines the program brings back glide down.

### Fixed

- On an iPhone or iPad, letters typed fast into a guest's terminal
  could be lost. Typing there now reaches the terminal without going
  through the page's hidden text field.

## v0.12.2-beta.24

### Changed

- On the guest's page, the row of keys for a phone has Enter at the
  right end of its first row, wider than the other keys. Ctrl moved to
  the second row, which the … key opens.
- A phone's keyboard opening or closing now resizes the program in a
  guest's terminal once, after the keyboard has stopped moving.
- On the guest's page in full screen, the bar folds away. Only the tabs
  stay at the top, with Exit Full Screen at their right end. The bar
  comes back when you leave full screen. On a phone the page now reaches
  the top of the screen, and the tabs sit beside the camera.

### Added

**Pick files apart from each other with the keys.** In a file manager,
hold `Ctrl` and move with the arrows, `Home` or `End`. An outline
moves, and the files selected stay selected.
`Ctrl+Space` adds the outlined file or takes it away. `Space` adds it
when it is not selected yet, and views a file already selected, as
before. This works in the details and the icon view. The outline glides
from row to row, and fades between icons.

- The guest can make the terminal's text smaller or larger, with
  Smaller Font and Larger Font in the second row of keys, or by pinching
  on the terminal. The text glides to its new size, the browser saves
  it, and where the terminals are sized for the guest's page, the
  program is resized to fit. Where the host sets the size, the two keys
  are off.

### Fixed

- On a phone in full screen, the bottom of the guest's page, with the
  second row of keys, no longer hides under the phone's keyboard, in
  Chrome on Android.

**A Windows shell no longer types over its own output after its pane was
made shorter and taller again.** In cmd or PowerShell, a pane made
shorter, then a command that scrolled, then the pane made taller, put
the cursor in the middle of the output on the next Up arrow. A phone's
keyboard opening and closing on a shared window did the same. Panes
whose program runs in Windows' console now grow the way that console
does, on this machine, on another computer, and over ssh.

## v0.12.2-beta.22

### Added

**Share a folder with the guest of a shared window.** A link now has a
folder, and Files: None, Look or Change. Files starts at None. The
folder starts as the one a Files pane in the window shows, and Choose…
picks another. You can change both at any time, in the share dialog or
on the link's card.

- On the guest's page, a Files pane is a file manager on that folder.
  Look lets them browse and download. Change also lets them upload,
  with a button or by dropping files, and create, rename, move and
  delete. With None the pane says "Not shared".
- The guest reaches the folder and what is under it, and nothing above
  it. They are told its name, never its path. Each request is checked
  against Files as it is at that moment.
- Downloads are written to disk as they come. In Chrome and Edge the
  guest chooses where. Other browsers download through a small worker
  the page installs. A browser that can do neither refuses a download
  over 512 MB.
- The Window Log keeps each upload, file read, rename, removal and new
  folder, at most 20 lines a minute for each share. An upload is one
  line with the file's own name, and says when it replaced a file of
  yours. A read is said as read, as a preview and a download look the
  same to your computer.
- A guest can't create names that hide what they are, such as ones with
  control or invisible characters, a trailing dot, or two spaces. On
  Windows, each file a guest writes gets the Mark of the Web, so Windows
  treats it as downloaded from the internet: it warns before running it,
  and Office opens it in Protected View.
- **Update the relay to this release.** With an older relay, downloads
  in Firefox and Safari stall. Chrome and Edge are unaffected.

**Size for: Me or The guest.** With The guest, the guest's page sets the
size of each terminal it shows, and the program is resized to fit it.
Your pane shows the program at that size, with the rest hatched and
"Sized for Bob's page" in it. Me, the default, keeps your sizes. You
can switch at any time, and your sizes come back when the guest leaves
or the share ends. A guest can always make a terminal 160 by 50, and
otherwise up to 3 times your pane each way, never past 400 by 200. A
share's terminals have at most 200,000 cells between them, and those
guests size keep at most twice the history of your sizes. You take 3
sizes at once, then one a second for each pane and at most 4 a second
for the share.

**Follow.** A guest who picked a tab of their own has a Follow <host>
button on the bar, which takes them back to following your tabs.

**Keep while away: 30 minutes, 8 hours or Until I stop.** A share was
ended after its guest had been away for 30 minutes, as when a phone
locks. Now you choose how long, in the share dialog or on the link's
card, at any time. The card says when the connection was lost and when
the share ends. The guest's page waits as long, and tries again at once
as a phone wakes. **Update the relay to this release**: an older one
tells a guest the share is gone once your kakel has been away from it
for 2 minutes. A new one has the guest wait, on a page that tries again
ever less often and, after an hour, says the host hasn't come back, with
Retry.

**Come back from another tab.** With this on, a guest who opens the link
again in a new tab, or from a phone's home screen, comes straight back
in. Off by default: anyone with the guest's device gets back in. Not on
a relay that takes unsigned pages.

### Changed

**The guest sees your window whole, at one size.** Each pane used to
scale its text on its own, with no edges. The guest's page now draws
your window as one picture scaled to fit, with one text size in every
pane, edges round the panes and a frame round the window. The guest's
pane has a gold ring, and yours a thin blue line with your name. A
phone or a narrow page still shows one pane at a time.

**The guest's bar has the title of the guest's own pane,** and so has
their browser tab, in place of your window's title.

**The link's card says where the guest is:** "Following you." or
"In <pane>.".

### Fixed

**A guest with their browser tab hidden stays with you.** A hidden page
draws nothing, so it never said which pane it had moved to, and your
pane kept the guest's name on the first tab. The guest now says whether
it follows you, and while it does it is in the pane you are in.

## v0.12.2-beta.21

### Changed

**A server whose host key changed can be accepted.** kakel used to refuse
the connection with no way past it. It now asks, and shows the old key's
fingerprint beside the new one. The question opens on Cancel. A yes
replaces the old entry in known_hosts and connects. Other hosts on the
same known_hosts line keep their entry. An entry that matches only
through a wildcard is left alone, and the error names the line to edit
by hand.

## v0.12.2-beta.20

### Changed

**kakel tells agents less, and they spend fewer tokens on it.** The MCP
server's instructions are 60% shorter, and its tool descriptions 70%
shorter. The notes after each screen are a line or two, such as `exit 0`,
in place of a paragraph. The instructions now open with the rule to ask
before anything that cannot be undone. Older Claude Code cut the
instructions short before they reached that rule.

**send_keys takes steps.** The older `text` and `keys` arguments are no
longer offered to agents, though a call that uses them still works.

**read_output is gone.** `wait_for` and a list of steps already give
what a command printed. They now give it also when the shell has no
shell integration and the prompt came back.

**Agent programs on an older MCP version are answered in it.** kakel
also marks its reading tools as read only, so an agent program can let
those through without asking you.

**A wrong argument is named.** A call with `"lines":"50"`, or an argument
no tool takes, now says which argument is wrong.

### Removed

**Write Skill and `kakel -mcp-skill`.** The skill repeated what the MCP
server already tells every agent that connects, and went stale when
kakel was updated. kakel offers once to remove a skill an earlier
version wrote, and leaves it if you say Keep.

### Fixed

**An agent's ask for a secret no longer stalls its other tools.** While
an agent waited for you to type a password, none of its other calls got
an answer, for up to 10 minutes. Its agent program gave up on them, and
could drop the connection to kakel altogether. One ask now waits at most
45 seconds. The line asking you stays on the pane for up to 10 minutes,
and the agent asks again to go on waiting.

**Stopping an agent stops what it is typing.** An agent's list of steps
went on typing after you pressed Esc in the agent program, or after the
program gave up on the call. It now stops before the next step. It also
stops when the agent program exits.

**One slow call no longer cuts an agent off.** A wait could hold up
every other call for up to 5 minutes, and enough of them made the agent
program drop kakel. A wait and a list of steps now take at most 45
seconds each, and the agent calls `wait_for` to go on waiting. A call
past the limit of 8 at once is turned away instead of stalling the rest.
Opening or restarting a slow pane no longer drops the connection. When
the connection is lost, the agent is told to use the same code again.

## v0.12.2-beta.19

### Added

**Share a window with a link.** Share → Share Window with Link… makes a
link that somebody with a web browser, and no kakel, opens to work in
that window's terminals with you. The link works once, expires in 15
minutes, and lets nobody in until you press Allow. You choose whether
the guest can type or only watch, and can change it at any time.

- The guest sees the terminals of that one window and nothing else.
  Those opened in it or moved into it later are shared too, and one
  moved out is gone from the guest's page at once.
- The guest's page has the window's panes, tabs and theme, scaled to fit
  a computer's screen or a phone's. Copy, paste, scrolling back and full
  screen work there, and a phone has a row of keys its keyboard has not.
  A guest who loses the connection or reloads the page comes back by
  itself, also after the relay was restarted.
- A chip on the menu bar, rings round the panes and the guest's name on
  the tab of the pane they are in say who is there.
- Stop Sharing Window ends it. So do closing the window and exiting, and
  the guest's page says which.
- It goes through a relay of your own, which serves the guest's page
  under `/s/`. **Update the relay to this release**: to one with an older
  kakel, sharing says that the relay needs a newer one. A proxy in front
  of it has to pass everything on to it, and not `/k/` alone: see Running
  a relay in `USAGE.md`. Whoever runs the relay could see everything.
- The guest's page is part of kakel, so a download is about 6.4 MB
  larger.

### Changed

**"Serve This Window…" is now "Remote Access…".** Serving never gave
only the window in front: it let another kakel, with an allowed key,
use every pane in every window, open shells, read and write files and
make tunnels, also with no window open. The name and the dialog now say
so. "Connect to Window…" is now "Connect to Another kakel…". What they
do is unchanged, and so are the settings, the saved servers, the keys
that may connect, the relay codes and the shortcuts.

- Both are still on the Share menu. Typing the old names in the palette
  still finds them.
- Settings › Sharing › Remote access has Turn On… and Turn Off, and the
  mark on the bar reads Remote Access while it is on.
- A kakel on another machine is called another kakel, or kakel, in the
  Machines pane, the launcher, the palette, the dialogs, the Window Log
  and what a relay answers. A window is only a window on the screen.

**A theme glides into the terminals.** Picking another theme changed the
terminals' colours at once while the window round them glided. They now
glide with it.

**A finger in a terminal.** A press takes effect as the finger lifts from
a tap, so scrolling with a finger keeps what is selected.

### Fixed

**A pane opens in the window it was asked for in.** A server that took
its time to answer put its pane in whatever window was in front by then.
It now opens where you asked for it.

**A pane on another kakel has its program's modes.** Opened while the
program was running, it did not know that the program had asked for the
mouse or for marked pastes. A click then selected text, and a paste of
several lines ran them one by one. It is now told with the first screen.

**Boxes, missing characters and accents in terminals.** Lines of a box
meet at every size of text, double lines too. A character that no font
has shows as an empty box. An accent that comes as a character of its
own is drawn on its letter.

## v0.12.2-beta.18

### Fixed

**Ctrl+Left and Ctrl+Right stop inside paths.** In a text field they
stopped only at spaces, so in a path or an address with none they
jumped to the start or the end, like Home and End. They now also stop
at punctuation, as most text fields do: Ctrl+Left in
`/home/me/my_file.txt` stops before `txt`, `my_file`, `me` and `home`.
The underscore stays part of a word.

- Ctrl+Shift+Left and Ctrl+Shift+Right select to the same places.
- Ctrl+Backspace and Ctrl+Delete delete up to them, and a double click
  selects the word between them.
- Settings › General › Typing › Word stops changes the characters.
  Saved empty, words end at spaces only. Reset brings back the list.

**A copy to a server that doesn't store permissions finishes.** Many
SFTP servers refuse to set a file's permissions, and answer "operation
unsupported" or "permission denied". A copy, move or upload to one
stopped at its first file, and took the file away. It now finishes:
every file arrives whole at its name, and one warning, once the copy
is over, says how many have the server's default permissions. Where a
file was readable only by you, the warning says others may now be able
to read it. A copy in the Files window still sets each file's time
where the server allows it. A copy whose bytes don't arrive still fails.

**The notice of an update that installed itself offers the restart.**
When kakel fetched a new release in the background, the notice said it
was ready and would start the next time kakel did, with only a What's
New link. It now has a Restart Now button beside What's New, and stays
until it is answered or closed.

- Restart Now asks first while anything is open, as Exit does. Told
  no, kakel offers the restart again.
- With kakel in the tray and no window open, the tray says the release
  is ready, and the notice waits for the next window.
- A later release's notice takes the place of an earlier one's, and
  What's New always opens the release that is waiting.

**A move between two drives counts right.** Moving folders to another
drive showed more items done than there were, as in "114 of 15", and
the speed graph filled to the right edge and stood still while the
move went on. The move now counts everything before it copies the
first file, so the numbers, the graph and the time left hold for the
whole move.

- The card says "Counting…" with the number of items found so far,
  and "Removing the originals" while a move deletes what it copied.
- How far along it is, and the time left, come from both the files and
  the bytes. Many small files no longer sit near 0% with a wild time
  left.
- A copy of many small files is quicker: it made a new 1 MB buffer for
  every file.
- The name of the file on the card changes twice a second at most, so
  it can be read.
- The finished card's items a second count every file, as the running
  card does.

### Changed

**A restart asks "Restart kakel?".** The question before a restart
into an update, or into the installed kakel, said "Exit kakel?" with
an Exit button. It now says what it does.

**Graphs take less to draw.** The speed graph on a copy's card, in
Jobs and on a machine's connection drew its fill as one shape for each
column of pixels. Each is one shape now, so a graph costs the same on
a screen scaled to 200% as at 100%. They look as they did.

## v0.12.2-beta.17

### Added

**Paste files another program copied, on Windows.** Paste in Files now
takes files that Explorer, or a Remote Desktop session, put on the
clipboard. Before, it took only what a kakel window had cut or copied
itself. The clipboard's files are pasted when they are newer than the
window's own cut or copy, and Paste in the right-click menu is enabled
for them. By Eriknord20.

- Files copied in Explorer are copied, into a folder on this computer
  or onto a server. Files cut in Explorer are moved, once: a second
  Ctrl+V does nothing.
- Files copied in a Remote Desktop session are fetched from the far
  computer as they are pasted, with the same progress card, replace
  question, Undo and Retry as any copy. Stop is heard within about two
  seconds.
- A paste stops, and says to paste again, when the clipboard changes
  while it runs. A file that arrives shorter or longer than the
  clipboard said fails, and does not replace the file already there.

### Fixed

**Delete works on a file that Files is reading, on Windows.** Delete,
move and trash failed now and then on a file whose preview or
thumbnail was being read at that moment. Files now opens what it reads
so that Windows lets it be deleted meanwhile.

### Changed

**A newer gunim.** kakel moves to gunim c713509.

## v0.12.2-beta.16

### Added

**Start lines for a layout's terminals.** A terminal in a layout can
hold start lines, which kakel types into its shell as the layout opens
it, each followed by Enter: `vite dev` in one pane, `tail -f
log/app.log` in another, `tmux attach` on a server. The first is typed
at the shell's first prompt and each after it at the next prompt, so
they go into the shell's history and Ctrl+C, Up, Enter runs one again.
A shell that does not say when it is at its prompt is typed into once
it has been quiet for a moment, and then a line still running does not
hold back the next. Anything typed or pasted into the pane cancels the
lines left, except the answer to a password question. Nothing is typed
into a password question, a pane through another kakel window, or a
shell started again. Saving the window again keeps them. They are saved in the settings file as plain
text, so keep passwords out of them. A kakel from v0.12.2-beta.15
opens these layouts without the lines, and drops the lines from the
file the next time it saves its settings.

To give a terminal its lines, press Start Lines… on the layout's card
in File › Layouts › Manage Layouts. The card counts the start lines its
layout's terminals type. The dialog draws the window across its width, each pane
where it stands, a terminal filled like the editor, and each group of
tabs as one box with its tabs, showing the names that fit whole, and in
a box too narrow for every icon, dots behind the tab in front. Pick a
pane with a click or the arrow keys; a click, Enter or Space puts the
keyboard in its lines. Under the
map is the pane's name and where it starts, its shell, machine and
folder, so no `cd` is needed, and an editor for its lines, one per
line, which reads `npm run dev` while empty. It is
coloured for that shell, and marks a line written for
another shell, such as "PowerShell command. This terminal starts
Bash." Save keeps the lines of the terminals whose lines you changed,
with spaces at the end and blank lines dropped; a space at the start
stays, to keep a line out of the shell's history. Two windows giving
lines to two terminals of one layout both keep theirs. A file manager,
a command pane and a terminal through another kakel window are on the
map too, quieter, and their page says what they are in place of an
editor; lines such a terminal
holds in the file stay as they are. Where another window removed the
layout, saved over it with other splits, tabs or panes, or changed the
same terminal's lines meanwhile, Save says so under the dialog and the
dialog stays open with what you typed. Where it was saved over with
nothing changed, Save saves, and a notice says the terminals opened
from an earlier save keep the lines they have. Lines given to a layout open in a window are kept when that
window is saved over the layout again. When the same layout is open
in two windows and one is saved over it, the other window's terminals
keep the lines they have and no longer follow the dialog. Lines saved
while a terminal is still starting are the ones typed.

### Fixed

**bash with a `PROMPT_COMMAND` of its own stood at its prompt as if a
command ran.** With Shell Setup on, bash marked a command started at
each prompt when its `PROMPT_COMMAND` ran something of its own, as
starship, direnv, zoxide, atuin or `history -a` add, and at a key bound
with `bind -x`, as fzf's Ctrl+R. kakel then took the shell to be
running a program while it sat at its prompt. On bash 4.4 and later
Shell Setup now marks each command from `PS0`, and never at an empty
prompt, and sets no debug trap, so a debug trap of the user's own
stays. A block of lines pasted at once is one command line to bash:
each command in it is marked, and kakel reads the block as one run that
ends at the next prompt. With bash-preexec hooked into the prompt, as
atuin and bash-it load it, Shell Setup hooks in through bash-preexec's
own lists, so its preexec hooks run once for each command, on every
bash.

`PROMPT_COMMAND` keeps its form: a string stays a string, exported if
it was, and an array stays an array. So starship, direnv and zoxide
still find their own hook in it when `.bashrc` is read again, and add
it no second time. What it runs sees the last command's status and
`$_`. Only the elements after the first of an array see `PIPESTATUS`,
on bash 5.1 and later.

Shell Setup's bash line no longer fails where `set -e` or an `ERR` trap
sees it. With `set -e`, Ctrl+C at an empty prompt ended the shell; an
`ERR` trap fired again at every prompt; and with `extdebug` on, a
failed command was followed by no prompt mark at all. A bash started
inside the pane with an exported `PROMPT_COMMAND` said `__gt_d: command
not found` at each prompt; it says nothing now, and what its
`PROMPT_COMMAND` runs sees each command's status.

A `.bashrc` read again that sets `PROMPT_COMMAND` afresh, as
`PROMPT_COMMAND='history -a'` does, takes Shell Setup's hook away: the
shell's prompts are no longer marked, and kakel takes the shell to be
running a program from that command on, until a new terminal opens. A
read-only `PROMPT_COMMAND` gets no marks at all, and a `PS0` set afresh
after Shell Setup ran gets no command marks.

Bash before 4.4, as macOS has, has no `PS0`, so Shell Setup keeps a
debug trap there. It now runs the trap that was there before after its
own, rather than replacing it. There a `bind -x` key, and a hook added
to `PROMPT_COMMAND` after Shell Setup ran, still mark a command at the
prompt. A tool that replaces the debug trap after Shell Setup ran ends
the command marks; prompts are still marked. direnv, read again there,
adds its hook a second time.

## v0.12.2-beta.15

### Added

**Layouts: save a window and open it again.** File › Layouts › Save
Layout… saves the window in front under a name: its splits and tabs,
its place on the screen, and how to start each terminal, command and
file manager again. Open one from File › Layouts, the palette, the
launcher or File › Layouts › Manage Layouts, and it opens in a new
window in the same shape, each pane started afresh. Each server is
connected to once; one that cannot be reached fails only its own
panes, with Retry. Panes through another kakel window are kept too:
the window is connected to once, and a pane the layout opened there
that is still open is watched again, its program still running;
otherwise a new pane opens on its machine or the machine it reaches, a
terminal on its own machine in the folder it was in. Closing such a
pane here leaves it open there. Manage Layouts has a card for each
layout with Open, Rename, Remove (with Undo) and an Open at start
switch, and Settings › Shortcuts can give each layout a key. Tool panes
are left out; so are readers and tunnels, and saving names those.

### Fixed

**A window opens at its own size after the display scale changed.**
kakel now saves the screen's scale with the window's place, so a window
saved at 100% and opened at 125% (or on another machine) keeps its
size.

### Changed

**A newer gunim.** kakel moves to gunim 8cde45d. Its notices were
reworked, a click on a tray message is heard on Windows, and a line in
the menu bar can open a submenu, which File › Layouts uses.

## v0.12.2-beta.14

### Added

**A profile can close its pane when the shell ends.** A profile's page
has a new When it ends menu, with three choices:

- **Always ask** shows Start Again and Close, as before. It is the
  default.
- **Ask when it fails** closes the pane when the shell exits with 0,
  and asks after any other exit.
- **Close the pane** closes it every time.

A server connection that is lost still asks, so Reconnect stays on
offer. A pane that runs a single command still asks too.

## v0.12.2-beta.13

### Fixed

**A terminal keeps its text when its pane gets narrower.** Splitting a
pane, dragging a divider or resizing the window used to cut every line
at the new width, in the scrollback too, and widening it again did not
bring the text back. Now the lines wrap onto more rows in a narrow pane
and join up again in a wide one. The cursor, the selection and where
you had scrolled back to stay on their text.

**A pane whose program has ended takes the room it is given**, rather
than keeping the size it had when the program ended.

## v0.12.2-beta.12

### Fixed

**All Panes shows each pane's tab over it.** It still drew the old pane
caption inside every pane of a split, which pushed the content down.
Now each pane's tab sits above it, and shrinks and grows with the pane,
so the panes match the real ones as All Panes opens and closes.

## v0.12.2-beta.11

### Changed

**Tabs now live in each pane.** A pane of a split has tabs of its own,
where a tab used to hold a whole split. The tabs along the window's top
stay in the title bar, in a split too: the left pane's after the menu
button, the right pane's before the window's buttons. A pane lower down
has its bar over it. Next Tab goes round the tabs of the pane with the
keyboard, and Close Tab closes that one pane.

**A tab dropped on a pane goes where you let it go.** Near an edge it
splits the pane on that side, and in the middle it joins that pane's
tabs.

**Pop Out moves a pane into the tabs beside it.** `Ctrl+Shift+U` is now
Pane into Tabs Beside.

**Closing a pane in a split no longer waits for it to fold.** The other
side grows over its room at once.

**New windows open 18 pixels shorter**, on a terminal of exactly 80 by
30.

### Added

**Maximize a pane.** Double-click a tab, or press `Ctrl+Shift+M`, and its
pane fills the window as the others slide away. Do it again, or click
the button at the end of its bar, and they slide back.

**Edit the shortcuts in Settings.** A Settings tab lists every shortcut.
A change saves at once, with Undo.

**Double and triple click in terminals.** A double click selects a word
and a triple click a line, growing from where you clicked.

### Removed

**Pane Titles and its setting.** Every pane has a bar of tabs now, which
names it.

### Fixed

**The file list's selection follows the Animations slider.** It slid at
the same speed at any setting, and did not stop sliding at 0.

**The cursor keeps blinking** after output moves it.

**About knows about a waiting update**, and offers the restart in place
of downloading it again.

**Tearing off a tab no longer crashes on Linux** with Mesa 25.3 or newer.

## v0.12.2-beta.10

### Added

**Each machine has its own folders in Files.** A machine's pane has a
This machine list: the folders kakel found there, its home and here
its drives, and locations, folders saved for that machine alone. Add
Location adds one. Drag them into order in the pane, or in the file
manager's sidebar. The file manager lists them at the top of its
sidebar under the name of the machine it shows, as PICARD, where it
said This computer; the heading fades to the new name as a window
moves to another machine.

**Favourites are their own list.** A machine's pane lists its
favourites under File favourites, with Add Favourite. The file manager
lists them whichever machine it shows, and its sidebar still puts the
favourites of every machine in order. Favourites saved before stay
favourites.

**Folders have a colour and an icon in a machine's pane.** Each
folder's page, found folders' too, has the colour and icon pickers of
the file manager's Edit favourite dialog. The rows show them.

**Files have a default.** The star beside a folder in a machine's pane
makes it where Files opens. A hidden folder is never the default: Files
opens at the first one shown.

### Changed

**No more "Terminal".** A machine's buttons and menus say the name of
the shell it opens, as tmux or PowerShell, and the name of its default
folder for Files. A terminal here is named after its shell, not
Terminal 4.

## v0.12.2-beta.9

### Added

**Tunnels are saved, and open by themselves or by hand.** Adding a
tunnel or SOCKS proxy saves it: the button is Save, and its Connect
automatically tick says whether it opens whenever its machine
connects, and at once if it is connected. Without the tick it waits to
be opened. A tunnel's page has its settings, to change and save; one
open whose ports change opens again as it is now.

**Everything about a tunnel is on its page.** An open tunnel's page
shows how it is doing, a graph of its traffic, and a Traffic section:
Watch the traffic writes what goes through it, both ways, into its log
on the page, which follows new lines. A tunnel's line on a machine's
card opens that page.

**Profiles go in the order you drag them into.** In a machine's pane,
drag a profile up or down among the others, or move it with Alt+Up and
Alt+Down. The pane, the ⋯ menu, the palette, the launcher and the tray
all list them in that order, a server's Login Shell too. The default
keeps its place; the star says which it is.

**A crash is shown the next time kakel starts.** A window of its own,
from the tray too, shows what kakel said as it crashed, which version
it was and where the log is. Copy copies all of it; Report on GitHub
opens a new issue with the version, the system and the trace filled
in, for you to say what you were doing.

### Changed

**The connection log is the page itself.** A machine's Connection log
row shows its log over all of the right side, scrolled wherever the
pointer is on it and fitting a narrow window; Copy is beside the
heading. The palette's Connection Log, which only said logs belong to
servers, is gone: a server's own log line in the palette, the launcher
and the tray opens its pane's log.

**A machine heads its pane.** The machine's row at the top of its
pane's sidebar is larger and bold, with who and where it is under it.

**A terminal running a profile is called after it**, as "tmux on
Picard", until its shell names it; before, it was "Picard" whichever
profile ran.

**The status switch, the traffic graphs, the log and the problem count
are gunim's own**, and move as gunim's widgets do: the switch fades
from one state's colour to the next, and new log lines grow in.

### Fixed

**Switching tabs leaves nothing of the tab before.** Going from the
Machines tab to a machine's, the Machines page's headings, search field
and buttons stood over the new tab until its cards had faded. A
machine's pane also opens with its sidebar whole, not unfolding row by
row.

**Opening a tunnel keeps it picked** in the machine's pane; it sent the
selection to the machine's row.

**Taking an open tunnel off the saved list no longer crashes kakel.**
Since its pages fade from one to the next, a tunnel's page built again
while it was showing, as Remove… does to one that is open, crashed
kakel as the page before faded out.

## v0.12.2-beta.8

### Changed

**A machine's pane moves.** In its sidebar, the fill under the row
picked glides to the next one. On the right, the next page slides in
from the side its row lies on, as the one before fades out. The count
of problems on the connection log's row grows and fades in and out.

### Fixed

**kakel no longer crashes with a machine's pane out of sight.** Once a
machine's pane had been swapped for another pane, the next change kakel
showed, such as an open tunnel's traffic each second, crashed it.

## v0.12.2-beta.7

### Added

**Connect without opening anything.** The status on a machine's card is
now a switch: on connects, opening no terminal and no log pane; off
disconnects; while it connects, off cancels; once the connection is
lost, on connects again. Its words say the state: the round trip and
how long it has been connected, `connecting`, `connection lost` or
`not connected`.

**Disconnect asks first while something is open.** It says what closes:
terminals, file managers, tunnels, running copies, and the servers that
use the machine as a jump host. "Don't ask again" is saved for that
machine; "Ask before disconnecting" on its page turns asking back on.
The palette's Disconnect asks the same way.

**A machine's connection is in its pane.** Its connection log is a row,
shown in place, counting the problems not read yet. Tunnels and SOCKS
proxies have a heading each, always there, with a + that adds one;
open and saved ones are listed together, open ones with a live dot and
their traffic, each with a page to close, open, save or remove it. The
connection switch is pinned at the bottom of the sidebar, with the last
seconds of the connection's traffic beside it. Connections made by
typing an address, and machines beyond another kakel window, have a
pane too.

**A crash is kept on disk.** kakel started from the Start menu, the
tray or with the computer has no console, so a crash left nothing
behind. What it says as it dies now goes to `crash.log` as well, in
`%LOCALAPPDATA%\kakel` on Windows, each under a line saying which
version it was and when it started.

### Changed

**The machine card is tidier.** A gear beside ⋯ opens the machine's
settings. Long names and addresses fade where they are cut, with a
tooltip, instead of running under the status. Cards are at least
330 px wide, so Terminal and Files keep their words. The ⋯ menu no
longer has Connection Log, Disconnect, Settings or Remove: they are on
the card or in the machine's pane, where Remove has a section of its
own.

**Tunnels are added in one place.** Tunnel… and SOCKS Proxy…, from the
⋯ menu and the palette, open the + in the machine's pane. The tunnel
dialog is gone. A failed connection's Show Log opens the log there too.

## v0.12.2-beta.6

### Changed

**Each machine's settings are a pane of its own.** A machine's card,
Settings… on its menu, or Add Server… opens it: the machine at the top
of a sidebar, its profiles under it, and what is picked on the right.
A new server is a pane too, not a dialog, so its address can be copied
from a terminal beside it; closed with something typed, it asks first.
Settings › Profiles, Settings › Terminal's This computer section and
the server dialog's Shell and Teach boxes are gone: all of it is in the
pane.

**Profiles are the terminals a machine opens.** A star marks the one
New Terminal opens on each machine, this computer's start folder and
shell moved into it. An eye hides a shell kakel found, which stays
listed, faint, to show again. Whether a shell is taught to say what it
is doing is ticked on each profile; the Shell Setup command is gone.

**A machine's folders are in its pane too.** Under its profiles, a
Files section lists its home folder and, here, each drive, which kakel
finds, then the folders saved as favourites. The eye hides a found one
everywhere, the file manager's sidebar included, and shows it again;
the sidebar's Hide is gone. Favourites are added, renamed, opened and
removed there too. A favourite with no name of its own goes by its
folder's name everywhere, as the sidebar called it, not by its path.

**What a machine keeps for next time is in its pane.** The commands kept
from Run Command, the copies kept from the file manager and the tunnels
kept for a machine are listed in its pane, each kind under its own
heading, to run again or take off the list.

## v0.12.2-beta.5

### Added

**Profiles, for shells kakel does not find.** Settings › Profiles adds a shell by its command line, such as MSYS2 with
`C:\msys64\usr\bin\bash.exe --login -i`, nushell or `ssh host`. A
profile can start in a folder of its own and set variables, which may
use ones set already, as `PATH=C:\tools;%PATH%` does. It is
listed with Command Prompt, PowerShell, Git Bash and the WSL
distributions everywhere they are: the palette, the split chooser, the
launcher, the tray and the Shell setting. kakel types its setup line
into bash, zsh, sh, ksh, dash, PowerShell, Command Prompt and WSL,
unless the profile gives it a command to run, as `bash -c` does;
another program starts as it is. A saved server has profiles of its
own, such as `tmux new -A -s main`, and its dialog can make one what
its New Terminal opens. These need a POSIX server: variables go through
`env`, the folder through `cd`, and `.profile` is read only when the
command asks for a login shell, as `bash -l` does.

**Every machine's profiles in one place.** Settings › Profiles is a tab
of its own, listing each machine's terminals and files. The ones kakel
finds count too: Command Prompt, PowerShell, Git Bash, each WSL
distribution, your home folder and each drive here, and each saved
server's login shell and home. You can rename those, give a shell here
a folder and variables of its own, or hide them. A hidden one is gone
everywhere: the palette, the launcher, the tray, the menus, the Shell
setting and the file manager's sidebar, whose places now have **Hide**
on their menu. A server with everything hidden, such as one used only
to reach others, drops out of those lists but stays in Settings ›
Machines. Favourites are listed as files profiles there, and can be
added, renamed and removed from the same page.

### Fixed

**The title bar is one colour again behind the tabs.** Since the tabs
moved to gunim's shared tab bar in v0.12.1, the room around the tabs
showed the terminal's darker background instead of the title bar's.

## v0.12.2-beta.4

### Added

**Disk usage reads a whole drive.** Right-click a drive, a user folder
or a favourite in the Files sidebar and pick Disk usage. Before, Disk
usage read only the folder showing or a folder inside it, so the root
of a drive was out of reach. A place on another machine than the
window's has no Disk usage line. Open a window there to read it. A
place that cannot be read shows the line dimmed. This comes with gunim
master 0f26d56.

## v0.12.2-beta.3

### Added

**Git Bash runs in a pane.** When Git for Windows is installed, Git
Bash is one of the shells under New Terminals, next to PowerShell and
the WSL distributions. Before, the way to run it was `git-bash.exe`,
which opens a window of its own. A Git Bash pane says which folder it
is in, so a new terminal from it starts there, and a file dropped on it
lands in that folder.

## v0.12.2-beta.2

### Fixed

**Commands with spaces in their path run.** Run Command split the line
at every space, even inside quotes, so a command such as
`"C:\Program Files\Git\git-bash.exe"` could not start. Double quotes
now keep a word whole, and so do single quotes at the start of a word.
Saved commands, pane titles and commands run through another kakel
window keep the quotes too.

**A SOCKS tunnel's refusal reaches the program on Windows.** When a
dynamic tunnel turned down a request, such as one with a bad host name,
Windows could reset the connection before the program read why. kakel
now reads the rest of the request before it closes the connection.

**Servers behind a window you let go of are not marked as lost.** A
server reached through another kakel window went with it when you
disconnected that window. Sometimes it was marked as dropped, with a
greyed row and a "Disconnected" notice, as if its connection had
failed. It is now let go of with the window every time.

## v0.12.2-beta.1

### Changed

**The palette starts with your machines, the one used last first.**
Ctrl+Shift+K now lists each machine before the commands. The machine
you last had a pane in front on comes first, then the ones before it,
then the rest. kakel keeps this order while it runs, and starts afresh
when it starts again.

### Removed

**New Terminal and Files lines in the palette.** The palette began with
"New PowerShell" (or the shell in front) and "Files on This computer".
Each machine's line has these as chips, so the separate lines are gone.
Typing "terminal" or "files" finds the machine lines. The File menu and
Ctrl+Shift+T still open a new terminal like the one in front.

## v0.12.1

Everything from the three betas, v0.12.1-beta.1 to v0.12.1-beta.3, for
those coming from v0.12.0, plus the changes made since. Each beta's own
notes are in CHANGELOG.md.

### Added

**Disk usage, to see what takes the room in a folder.** Pick View ›
Disk usage in the file manager, or Disk usage on a folder's menu. It
reads everything under the folder, on this computer or on any machine
the file manager reaches, and shows it three ways: boxes sized by what
each item holds, a tree of the folders with their sizes, and the types
of file. Double-click a box to go into its folder, and Backspace to come
back out. Files that OneDrive or another cloud provider keeps are
counted apart: what is only online, what is on this device and could be
freed, and what is always kept here. The boxes can be sized by what is
on this device or by what is online, and coloured by cloud, to find the
folders that hold the most offline files. Delete moves an item to the
trash, Shift+Delete deletes it for good after asking, and Show in Files
opens a new tab on the item with it selected.

**The file manager's filter can look in the folders under this one.**
Click the button beside the filter field, or pick Go › Filter
subfolders too. What you type then finds matching items anywhere under
the folder, and a Folder column says where each one sits. Right-click
an item and pick Go to its folder to open the folder it is in, with
the item selected. The search stops at 200,000 items or 30 seconds, and
the status bar says when it did.

**A relay, for windows that cannot reach each other.** `kakel -relay`
runs on a server with no screen and joins a served window and a window
connecting to it, over WebSockets on HTTPS. It gets a certificate from
Let's Encrypt with `-domain`, or runs on plain HTTP behind nginx or
Caddy. Its URL holds a secret, and it answers nothing without it. The
Serve dialog can serve through a relay, Connect to Window takes a
relay's URL and a code or the copied link, and a saved kakel window can
be one served through a relay. Kakel reaches a relay again by itself
when the network comes back, and through the proxy `HTTPS_PROXY` names
or, on Windows, the system's proxy; Settings › Sharing › Relays ›
Proxy overrides both. Serving, connecting and saved windows can all go
through a saved server, as servers behind a jump host do, and a saved
server's Through can be a saved kakel window.

**Tunnels with plain ssh.** A served window takes `ssh -N -L`, `-J`
and `-W` with the keys it allows. The user name says where the tunnel
goes out from: `kakel@` for the served machine, or a machine saved
there by name. With Settings › Sharing › Tunnels may connect on, a
saved server is connected to on the way when that needs nothing asked.
`kakel -relay-pipe` is the ProxyCommand that takes ssh through a relay.
"Tunnels with ssh…" explains it, with the commands for this window to
copy.

**Walk into zips in the file manager again.** A zip opens as a folder,
read in place rather than loaded into memory, so a large one on a
server opens as fast as a small one. A zip with a password asks for it.
Copy items out of a zip as out of any folder, to this machine or
another.

### Changed

**The tab bar is gunim's shared one,** the same as Hej DAW!'s. It looks
and works as before: tabs slide, the front tab's fill glides, and cut
titles show whole in a tooltip. A tab you drag now lifts as a card that
trails the pointer and says where it would land ("Dock here"), and a tab
you click comes to the front at once. The bar shows with one tab too, so
you can drag a lone pane by its tab onto another window; the window it
left closes.

**Copies show as cards in the corner of Files.** The progress panel
across the bottom is gone. Each copy, move or delete running has a card
over the bottom right corner, 360 px wide however wide the window. It
leads with how many files are done and the time left, names the source
and destination folders on their own line, and draws a graph of the
speed across how far the copy has got. While many items copy it shows
bytes and items a second; once done it shows both as averages, which
leave out time spent paused or waiting. Pause holds a copy and Resume
carries it on, and the card says when it waits on a Replace question.
The chevron folds a card to one line with a progress ring; a third copy
starting folds the oldest. The progress moves evenly, and the graph and
the words show the same speed. A finished copy shows Undo and a close
button instead of a toast, and a copy that took 15 seconds or more stays
until you close it.

**The palette (Ctrl+Shift+K) gives each machine one line with chips,**
as the launcher does. A machine is found by its name or address, and
what opens on it shows as chips: Terminal (or this computer's shells by
name), Files, Connection Log, and for a saved server Connect, Edit and
Remove. This computer also gets a Settings chip. Tab, Shift+Tab, Right
and Left move along the chips, and the chip last picked on a machine is
lit there next.

**The cursor's glide is a slider, and every animation has a speed.** In
the theme editor, Cursor sets how long the cursor takes to glide, from
Jumps up to a second. Motion › Animations sets how long all animations
take, from off to five times as long. Save applies them to every window.

**Error notices stay until you close them,** and their text can be
selected and copied.

**A finished job in a window behind others rings and sounds at once.**
Its rings and sound used to wait until the window came back into sight.

**A failed clipboard copy says so.** When the clipboard refuses a copy,
kakel shows a failed notice with why, which the Window Log keeps too.
A program copying bytes that are not text with OSC 52 (such as a
keystore sent through base64 once, which Windows refuses because it
holds a NUL) is turned away, instead of saying "Copied" and pasting
nothing; the notice says how to copy a file's base64 instead.

### Fixed

**The pin button is drawn properly on screens with a colour profile.**
On such screens, the pin before the minimize button showed as diagonal
streaks, and other icons and text could be sheared the same way.

**No dark strip beside the menu button.** Once a second tab opened, the
title bar showed a dark gap between the ☰ button and the first tab.

**A terminal tab through a window keeps its machine in the title** when
the tab is short of room, as "Windows PowerShell on XPS25" did not.

**A folder opened from the desktop opens on the screen.** Its window
opened beside the kakel window in front, past the edge of the screen
when that window was near the edge or minimized.

**A popup no longer hangs past the side of its window** when it fits in
the window's width: it slides sideways to stay inside.

**Disk usage scrolls the tree to the right row.** A box clicked deep
down often scrolled the tree to the wrong place; its row now goes to
the middle of the tree. A click on a row in the tree no longer scrolls
it.

**A pane opened through another kakel window keeps its tie to it.**
When the other window named the pane before it arrived here, the name
was lost, and starting the pane again opened a second shell on the
server instead of restarting the one that ended.

## v0.12.1-beta.3

### Changed

**The tab bar shows with one tab too.** A window with a single tab used
to show its title in place of the bar. Now the tab is there, so you can
drag a lone pane by its tab onto another window, to join its tabs or
dock beside one of its panes. The window it left closes.

**Copies show as cards in the corner of Files.** The progress panel
across the bottom is gone. Each copy, move or delete running now has a
card over the bottom right corner, 360 px wide however wide the window.
It shows the speed, the time left, and a graph of the speed across how
far the copy has got. Pause holds a copy and Resume carries it on. The
chevron folds a card to one line with a progress ring; a third copy
starting folds the oldest. The progress moves evenly rather than in
jumps, and the graph and the words show the same speed.

**Disk usage: Show in Files opens a new tab,** on the item's folder with
the item selected, and Disk usage stays as it was.

**Disk usage can delete.** Delete moves the item selected to the trash,
and Shift+Delete deletes it for good after asking. Right-click an item
for Move to trash and Delete permanently. The sizes take it off at once.

### Fixed

**Disk usage scrolls the tree to the right row.** A box clicked deep
down often scrolled the tree to the wrong place; its row now goes to
the middle of the tree, clear of the shading at the top. A click on a
row in the tree no longer scrolls it.

**A pane opened through another kakel window keeps its tie to it.**
When the other window named the pane before it arrived here, the name
was lost. Starting the pane again then opened a second shell on the
server instead of restarting the one that ended.

## v0.12.1-beta.2

### Added

**Disk usage, to see what takes the room in a folder.** Pick View ›
Disk usage in the file manager, or Disk usage on a folder's menu. It
reads everything under the folder, on this computer or on any machine
the file manager reaches, and shows it three ways: boxes sized by what
each item holds, a tree of the folders with their sizes, and the types
of file. Double-click a box to go into its folder, and Backspace to come
back out. Files that OneDrive or another cloud provider keeps are
counted apart: what is only online, what is on this device and could be
freed, and what is always kept here. The boxes can be sized by what is
on this device or by what is online, and coloured by cloud, to find the
folders that hold the most offline files. Show in Files takes you to an
item in the file list. On Windows, right-click an item in a OneDrive
folder for Free up space or Always keep on this device, as in Explorer.
The same works for a Windows machine's files through a kakel window
there, once that machine runs this kakel too.

**The file manager's filter can look in the folders under this one.**
Click the button beside the filter field, or pick Go › Filter
subfolders too. What you type then finds matching items anywhere under
the folder, and a Folder column says where each one sits. Right-click
an item and pick Go to its folder to open the folder it is in, with
the item selected. The search stops at 200,000 items or 30 seconds, and
the status bar says when it did.

**A relay, for windows that cannot reach each other.** `kakel -relay`
runs on a server with no screen and joins a served window and a window
connecting to it, over WebSockets on HTTPS. It gets a certificate from
Let's Encrypt with `-domain`, or runs on plain HTTP behind nginx or
Caddy. Its URL holds a secret, and it answers nothing without it.

**Serve a window through a relay.** The Serve dialog can serve through
a relay as well as on a port, or instead. Kakel makes a code to type at
the other end and keeps it from one run to the next. Copy Link and New
Code are in the served dialog, which says whether the relay is reached.
Kakel reaches the relay again by itself when the network comes back.

**Connect to a window through a relay.** Connect to Window takes a
relay's URL and a code, or the copied link pasted whole. A kakel window
in the server list can be one served through a relay, with its code.

**Relays through HTTP proxies.** Kakel reaches a relay through the
proxy `HTTPS_PROXY` names or, on Windows, the system's proxy. Settings ›
Sharing › Relays › Proxy overrides both, or says none.

**Windows and relays through a saved server.** Serving through a relay,
connecting to a window, and a saved kakel window can go through a saved
server, as servers behind a jump host do.

**Servers through a kakel window.** A saved server's Through can be a
saved kakel window, served directly or through a relay. Kakel connects
to the window first, and the window opens the stream to the server from
its own machine.

**Tunnels with plain ssh.** A served window takes `ssh -N -L`, `-J`
and `-W` with the keys it allows. The user name says where the tunnel
goes out from: `kakel@` for the served machine, or a machine saved
there by name. With Settings › Sharing › Tunnels may connect on, a
saved server is connected to on the way when that needs nothing asked;
off, as at first, only the servers connected there are reached.
`kakel -relay-pipe` is the ProxyCommand that takes ssh through a relay.
"Tunnels with ssh…" explains it, with the commands for this window to
copy.

**Walk into zips in the file manager again.** A zip opens as a folder,
read in place rather than loaded into memory, so a large one on a
server opens as fast as a small one. A zip with a password asks for it.
Copy items out of a zip as out of any folder, to this machine or
another.

### Changed

**The cursor's glide is a slider, and every animation has a speed.** In
the theme editor, Cursor sets how long the cursor takes to glide, from
Jumps up to a second. Motion › Animations sets how long all
animations take, from off to five times as long. Save applies them to
every window.

**Error notices stay until you close them,** and their text can be
selected and copied.

### Fixed

**No dark strip beside the menu button.** Once a second tab opened, the
title bar showed a dark gap between the ☰ button and the first tab.

**A terminal tab through a window keeps its machine in the title** when
the tab is short of room, as "Windows PowerShell on XPS25" did not.

**A folder opened from the desktop opens on the screen.** Its window
opened beside the kakel window in front, past the edge of the screen
when that window was near the edge or minimized.

**A popup no longer hangs past the side of its window** when it fits
in the window's width: it slides sideways to stay inside.

## v0.12.1-beta.1

### Fixed

**The pin button is drawn properly on screens with a colour profile.**
On such screens, the pin before the minimize button showed as diagonal
streaks. Other icons and text could be sheared the same way.

## v0.12.0

Everything from the 23 betas, v0.12.0-beta.1 to v0.12.0-beta.23, for
those coming from v0.11.1. Each beta's own notes are in CHANGELOG.md.

### Added

**The file manager is a pane.** It splits beside a terminal, goes in a
tab, docks, and moves between windows like any pane, and it takes
kakel's theme. Files opens one beside the pane in front. Files in a
New Window, and a folder opened from Windows, open a kakel window
holding one, which keeps its own size and place. Its dialogs cover the
pane alone, so the terminal beside it keeps working.

**One menu bar that follows the pane in front.** While a file manager
is in front, its lines join kakel's File, Edit and View menus, and a Go
menu comes after View. Edit's Cut, Copy, Paste and Select All act on
the files.

**In the file manager:**
- Open with… on a file's menu, on Windows, as a submenu.
- Extract… unpacks a zip or tar archive (.zip, .tar, .tar.gz, .tgz,
  .tar.bz2, .tbz2) into a new folder beside it, on servers too.
- Create zip… and Paste as zip…, across machines too.
- Zips with a password: it opens ZipCrypto and AES zips, and Create
  zip… and Paste as zip… can encrypt with AES-256. The password
  question offers your saved secrets.
- A viewer: Space, or View, shows a file over the window. Code is in
  its language's colours, Markdown is rendered, and anything else
  shows as hex. A Ctrl+click on a file's path in a terminal opens it
  at the line named.
- Git status: a pane showing a folder in a git repository says the
  branch, how far it is ahead or behind, and how many files changed,
  on a line along its bottom.
- The selection slides to its new place, and stretches with Shift.
- Back selects the folder you came out of.
- Files on a server are titled with the server, as "web: log", and
  the path bar starts with the machine's name.
- Show in folder selects the file, as Firefox asks for a download.

**A paste of several lines opens in an editor first**, coloured for the
pane's shell: bash, PowerShell or the Command Prompt. Lines written for
another shell get marked, with a note on what to write instead.
Settings › Terminal › Show before pasting turns it off.

**All Panes (Ctrl+Shift+A) shows every kakel window over the whole
screen**, as cards with live panes. Pick a pane to go to it, or drag
panes between windows. The launcher offers it too.

**A theme editor.** Edit Theme, in Settings › Appearance or the
palette, edits colours, motion, corners and text size, with a preview.
Nothing changes until you press Save.

**Panes in a split have titles you can drag**, to dock the pane
somewhere else, make it a tab, or give it a window of its own. A middle
click on the title closes it.

**Secrets can lock themselves after a time unused**, from 1 minute to 8
hours, or Never (the default).

**Beta releases.** Settings › General › Beta releases has updates take
betas. `install.ps1` and `install.sh` install the newest beta with
`KAKEL_BETA=1`.

### Changed

- Servers is now called Machines.
- Settings opens as a tab in the window in front.
- Switching tabs glides the highlight and fades in what the tab holds.
- The + on the tab bar opens a tab like the one in front.
- Dragging a tab or pane over another tab brings that tab to the
  front.
- The launcher (Win+Shift+K) and the palette (Ctrl+Shift+K) use the
  same words, list shells by name, and offer saved windows, copies and
  tunnels. A machine's choices are chips on its line.
- Files from the launcher or the tray open in a new tab. Settings ›
  General › Launcher › Files open in changes it.
- New terminal commands say what they open, such as "New PowerShell 7"
  or "New Terminal on skylake".
- A pane on a server is named after the server.
- A pane in another kakel window shows the window icon and says which
  machine it is on.
- Secrets: Edit shows the password, "For" is now "User name", and
  Type says which terminal it types into.
- A failed copy says in words what failed and why, and offers Retry.
- The Jobs pane lists the newest job first, with times, on redesigned
  cards. Click a folder on a card to open it in Files.
- A repeated job and the file manager ask the same Replace question.
- Remove, not Forget, for saved commands, tunnels, favourites and
  copies.
- Text that does not fit fades out instead of ending in "…". Hover to
  see it whole.
- The file list's Size and Modified columns fit their text.
- Coloured terminal text that contrasts less than 4.5:1 with its
  background is lightened or darkened until it reads.
- Number fields in the theme editor and Settings change as you drag
  them.
- Every notice and error kakel shows is also in the Window Log.

### Fixed

- No more freezes on Intel graphics on Windows (gunim issue #30).
- Ctrl+C stops a program in cmd or PowerShell again after an update.
- A folder opened from Windows comes to the front.
- Question windows keep their size and no longer snap to half the
  screen.
- A docked terminal keeps its text as it slides in.
- The file list stays where you scrolled it, and a long Shift+Down
  keeps its selection.
- The arrow keys move through a tall sidebar, and go on from where a
  deleted file was.
- A long path in the path bar scrolls with the wheel.
- Text keeps its width through a theme switch, and a row's text and
  icon scroll together.

### Removed

- The old file pane, with its key bar, Go To (`Ctrl+Shift+G`) and zip
  files opened as folders. The file manager does what the rest did.
- View in Reader and Follow in Reader. The viewer replaces them.
- The Updates dialog. Settings › General › Updates has the same choice.
- "New Terminal, Default Shell". Type a shell's name to open it.

## v0.12.0-beta.23

### Changed

**Job cards in the Jobs pane are redesigned.** Each card shows:
- A badge with the kind of job (copy, move or delete), coloured by how
  it is going: the accent while it runs, green when done, red when it
  failed, grey when stopped.
- A heading that says what it does to what, such as "Copying 6 items"
  or "Couldn't copy gone.txt", with one line on progress or how it
  ended.
- Where it copies from and to: two boxes, each with the machine, the
  folder's name and its full path. A delete shows the one folder.
- The files it works on, each marked waiting, in progress or done, up
  to 12.
- The progress bar and speed graph only while the job runs.
- Save as a bookmark button, Repeat, and an ✕ that takes a finished
  job off the list.

**Click a folder on a job card to open it in Files**, on its machine,
in a new tab. Tab and Enter work too.

**Text that does not fit fades out** instead of ending in "…", which
often cut off too much. This covers tab titles, the file list and
other tables. Hover to see the whole text.

**A server's tab keeps its folder name.** A Files tab on a server is
titled "Skylake: build". When that does not fit, the tab shows "build"
alone before fading.

**The file list's Size and Modified columns fit their text,** so Name
gets the room they leave. They widen if a wider value scrolls into
view and never narrow while the folder is open. Type keeps its width,
and you can still drag it.

**Secrets can lock themselves after a time unused.** The "Auto-lock:
…" button beside Lock (also Auto-Lock Secrets in the Secrets menu and
the palette) offers Never, 1, 5, 15 or 30 minutes, or 1, 4 or 8 hours.
Never is the default. The time counts from the last time a secret was
read or changed. It is kept inside the sealed secrets, so only someone
who can open them can change it.

### Fixed

- A Files tab on a server showed only "Skylake: " when tabs were
  narrow: the folder name was cut off.
- A job card opened after the job had ended showed an empty progress
  bar.

## v0.12.0-beta.22

### Changed

**The launcher (Win+Shift+K) offers everything saved.** Saved kakel
windows are listed as machines, with a window icon and "kakel window".
Saved copies ("Copy a.txt") and saved tunnels ("Tunnel …, via web") are
there too, and picking one runs it again. The palette (Ctrl+Shift+K)
lists saved kakel windows as well.

**Files from the launcher or the tray open in a new tab**, not split
beside a file manager in the window last worked in. Settings › General
› Launcher › Files open in changes it: New tab, Beside, or New window.

**A terminal on another kakel window says which machine it is on:**
"PowerShell 7 on skylake", in its tab, the window's title and All
Panes.

**Secrets: Edit shows the password.** Edit (was Change) opens with the
saved password or note in, hidden until Show password is ticked. "For"
is now "User name", the account the secret signs in as. A new secret
is named after the server in front. A secret saved at sign-in says
where it signs in by itself.

**Secrets: Type says which terminal it types into,** such as "Type
into PowerShell 7 on skylake", and types into that one only. With no
terminal to type into, it is greyed out.

**One replace question.** A repeated job and the file manager ask the
same way when a file is there already: Replace “name”?, with the sizes
and dates of both, Apply to all, and Skip, Keep Both, Stop and Replace.
Keep Both puts the new one beside under a free name.

**Remove, not Forget.** Saved commands, tunnels, favourites and copies
are removed, as servers, secrets and keys are.

### Fixed

- The title bar's "Agent Share" and "Serving" chips sat on a dark
  patch: the window's colour showed through behind them.
- An SSH agent message named a command that does not exist, "Forget
  unlocked keys". It now names Lock SSH Keys.

## v0.12.0-beta.21

### Changed

**A failed copy says why, and offers Retry.** "The copy stopped" and
the file manager's other failures now say in a sentence which item
failed and why, such as "app.exe wasn't put in place: access was
denied. It may be read-only or open in another program, or, if it is a
program, running." The system's own error follows, small, to copy.
Retry starts the operation again for what is left: the items a copy or
a move didn't bring, or the ones a delete didn't reach.

**The Jobs pane lists the newest job first, and says when each ran:**
"17:02, took 4 s", or "started 17:02" while it runs.

## v0.12.0-beta.20

### Changed

**A new terminal says what it opens.** In the command palette
(Ctrl+Shift+K) and the File menu, "New Terminal" is called for what
Ctrl+Shift+T opens from the pane in front: "New PowerShell 7" or "New
Command Prompt", the shell of the pane in front or else your default,
or "New Terminal on skylake" for a pane on a server. "New File Manager"
is "Files on This computer", or on the server in front, and "New File
Manager Window" is "Files in a New Window". The old words still find
them. "New Terminal, Default Shell" is gone: type a shell's name to
open it.

### Fixed

**The launcher's chips brighten as the light slides onto them.** A
chip's text changed at once as Tab lit it, while the light was still
on its way.

## v0.12.0-beta.19

### Added

**The paste dialog marks lines written for another shell.** Pasting
bash into PowerShell, PowerShell into the Command Prompt, or either
into bash, the lines that won't work there get a red line number, a
wavy line under the part that is wrong, and a short note on what to
write instead, such as "bash: write $env:NAME = 'value'". The dialog
says how many lines look written for another shell, and the marks
follow your edits.

**Settings and About kakel in the launcher.** Win+Shift+K finds them
by name, and by words like "preferences", "version" and "updates".

### Changed

**The launcher and the command palette use the same words.** Both say
"Terminal on X", "Files on X" and a favourite by its name, so "files on
skylake" finds the same thing in either. The palette's old words, such
as "new file manager", still find them. The palette also lists saved
servers you aren't connected to.

**This computer's shells go by their names.** Where kakel knows the
shells here, both boxes list each one by name instead of "Terminal",
the one a new terminal starts first and marked "default".

**A machine's choices are chips on its line in the launcher.** The
machine lit shows what can be opened on it at the end of its line, the
one Enter opens lit. Tab and Shift+Tab, or Right and Left, slide the
light along them; a click opens one. This replaces the second list Tab
used to open.

### Removed

**The Updates dialog.** Settings › General › Updates has the same
choice, beside Beta releases and About kakel.

## v0.12.0-beta.18

### Fixed

**The arrow keys move through the file manager's sidebar.** In a sidebar
too tall for its window, Up and Down scrolled it instead of moving from
place to place. They now move the keyboard on, and scroll only past the
first or the last.

**After a delete, the arrow keys go on from where the file was.** With
the keyboard on a file and the file deleted, the next Down started from
the top of the view. Down now goes to the file that came after the one
deleted, in the order the list is sorted, and Up to the one before. In
the icons, Right goes to the tile that took its place.

## v0.12.0-beta.17

### Changed

**Show in folder selects the file.** When kakel opens folders and a
program asks Windows to show a file in its folder, as Firefox does for a
download, the file is selected. Windows gives kakel only the folder, so
kakel selects the newest file in it from Windows' Recent items, where
Firefox puts each download. `-files` also takes a file now, and opens its
folder with the file selected.

### Fixed

**The file list stays where you scrolled it.** After Page Down, or
scrolling away with the wheel, the list no longer jumps back to the
selected row a moment later.

**A long Shift+Down keeps its selection.** Every couple of seconds the
selection could restart from the row the keyboard was on, dropping the
rows above it.

**The folder's preview stays still.** With nothing selected, the preview
of the folder no longer slides in again each time the folder changes.

**Text keeps its width through a theme switch.** Switching to a theme
with another text size, such as Paper to Phosphor, no longer makes the
text jump narrower as the switch settles. Text at sizes between whole
pixels, such as the file list's, was spaced a little too wide and is now
spaced right.

**A row's text and icon scroll together.** Lists scroll by whole screen
pixels, so a row's text no longer wavers a pixel against its icon while
the list slides.

## v0.12.0-beta.16

### Added

**Zips with a password.** Extract… opens a zip a password protects,
made by kakel, 7-Zip, WinZip or `zip -P`, both the old kind and AES. It
asks for the password before it makes the folder, and again when the
password is wrong. Create zip… and Paste as zip… have a box, Protect
with a password, that encrypts what the zip holds with AES-256. The
password question offers your saved secrets, and can save what you type
in them once it has worked. A secret named like the zip opens it
without asking. Before, such a zip failed with "flate: corrupt input"
or "unsupported compression algorithm".

### Changed

**A file manager window opens where the last one closed, and as big.**
A window holding only file managers, as a folder opened from Windows'
Run box gets, keeps its own size and place, apart from the terminals'
window. The next one opens there, maximized if it was. One opened while
another is still there opens a step down and right of it.

### Fixed

**Long names in the file manager's sidebar no longer run past their
row.** A favourite, place or machine whose name is too wide ends in
"…", and so does its note. Rest the pointer on it to read it whole.

## v0.12.0-beta.15

### Changed

**The file list's selection slides.** In a file manager's details view,
the highlight slides to its new place instead of jumping: for the arrow
keys, `Page Up`, `Page Down`, `Home` and `End`, a click, and a name
typed at the list. With `Shift`, the selection stretches and shrinks,
and `Ctrl+A` stretches it over every row. A move farther than the view
still jumps, and rows picked apart with `Ctrl` and a click do not slide.

**Back comes back to the folder you left.** `Backspace` (or Back) now
selects the folder you came out of, at every level. So you can select a
folder, press `Enter` to look in, press `Backspace`, then `Down` and
`Enter` to look in the next one. Forward does the same.

## v0.12.0-beta.14

### Changed

**The git status is in the file manager, not under terminals.** A file
manager pane showing a folder on this computer that is in a git
repository says the branch, how far it is ahead of or behind its
upstream, and how many files have changed, on its own line along the
bottom. The line under the panes no longer says it for a terminal. It
is read again every 3 seconds, and at once when the pane opens another
folder.

## v0.12.0-beta.13

### Fixed

**No more freezes on Intel graphics.** Two hangs that stopped every
window at once, "Not Responding", are gone (gunim issue #30):

- Intel's Windows graphics driver could deadlock when one window blurred
  while another made a picture. kakel now makes its smaller copies of
  pictures itself, on the graphics card, without the driver call that
  deadlocked.
- kakel ran its threads at raised priority. Under heavy load, that kept
  Windows from running the threads Go needs to hand work between them,
  and everything stood still for 4 to 11 seconds. Threads now run at
  the priority Windows gives them. Frames may drop when other programs
  load the machine heavily, but nothing freezes.

**All Panes puts windows back at their own size.** Closing All Panes,
the cards could land smaller than the windows they stand for. Each
window's place is now measured by All Panes' own window, at the scale
it draws at, not worked out from the monitor's. The windows also fade
back in at their own size, where before they grew from a little
smaller. If a card still lands at the wrong size, start kakel with
`KAKEL_DEBUG_OVERVIEW=1` and the Window Log says where each window was
measured.

## v0.12.0-beta.12

### Added

**A paste is coloured for its shell.** The editor a multi-line paste
opens in now colours the code the way the pane's shell reads it: bash
and other POSIX shells, PowerShell, or the Command Prompt. Variables,
strings, keywords, commands and comments each get a colour from the
theme's terminal palette. The text stays plain while a program is
running in the shell.

**Extract archives in the file manager.** Right-click a zip or a tar
archive (.zip, .tar, .tar.gz, .tgz, .tar.bz2, .tbz2) and choose
Extract… to unpack it into a new folder beside it. It asks for the
folder's name first. Undo moves the folder to the trash. It works on
servers too.

**Git status on the status line.** In a terminal on this computer whose
shell is in a git repository, the line under the panes says the branch,
how far it is ahead of or behind its upstream, and how many files have
changed. The branch is read from the repository's own files. `git
status` runs only where the repository's settings name no program for
it to run (a filter or a file monitor), so opening a folder never runs
code from it.

### Changed

**A new viewer for files.** Space, or View on a file's menu in the file
manager, shows the file over the window: code in its language's
colours, Markdown rendered (with its source a click away), and anything
else as its bytes in hex. A Ctrl+click on a file's path in a terminal
opens the same viewer, at the line named. It reads at most 4 MB, and
only from a real file. A link in a Markdown document opens only when it
is a web address. View in Reader is gone from the file manager's menu.

**A pane on a server is named after the server.** A new terminal on
"Mikronika" is called Mikronika, and the next one Mikronika 2, until its
shell gives it a title of its own. It was "Terminal 3", counted across
every pane.

**The preview colours code and renders Markdown.** Its picture of a
file without a thumbnail is now the file's own icon, as the icon view
shows it, not a coloured square.

**All Panes clears the screen.** Ctrl+Shift+A fades kakel's windows out
as their cards come out of them, and fades them back in as All Panes
goes. A click outside All Panes, as on another monitor, closes it, with
the same animation.

**Tabs open under a drag.** Drag a tab, or a pane by its title, and
hold it over another tab: that tab comes to the front, so you can dock
the pane beside one there. Let it go on the tab bar instead, and it is
a tab of its own again, in front, where you dropped it.

**A middle click on a pane's title closes it**, as it closes a tab.

**Every notice is in the Window Log.** Each toast and pop-up kakel
shows is written to the Window Log too, so you can read it after it has
gone. Before, only failures were.

### Removed

**Follow in Reader.** The file manager no longer tails a file, and a
scrollback reader no longer follows its pane; Ctrl+F there does nothing.

## v0.12.0-beta.11

### Added

**Create zip and Paste as zip in the file manager.** Right-click items
and choose Create zip… to put them in a zip beside them. Or copy items,
go to another folder, and choose Paste as zip… there. That works across
machines too: copy on this computer, and paste as a zip on a server.
Each asks for the zip's name first. It suggests the item's name, or the
source folder's name for several items.

**Files on a server say which server.** A Files pane on a server is
titled with the server's name and the folder, as "web: log", in its tab
and in the window's title. The bar of folders above the files starts
with the machine's name too. Click it to go to your home folder there.

### Fixed

**A long path scrolls.** When the folders of a path don't fit in the bar
above the files, the mouse wheel or a touchpad scrolls them. They fade
at an edge where more are hidden.

**File icons stay after a Files pane moves.** A Files pane moved to
another window lost the icons of its folder until you changed folder.

**Every failure you see is in the Window Log.** A copy or paste in the
file manager that failed showed its error in a dialog, and the Window
Log had nothing about it. Now every error kakel shows goes there too.
That covers the file manager's dialogs, folders it can't list, and
previews that fail. It also covers a reader that can't read or save
its file, and why a remote window refused or ended a pane. And it
covers each failed step while connecting, a lost connection's reason,
a shortcuts file that names unknown commands, and the update window's
failures. A few failures that showed nothing at all now say so: a link
that didn't open, and settings that couldn't be saved.

**A failure names its file once.** "open D:\x: open D:\x: denied" now
reads "open D:\x: denied".

## v0.12.0-beta.10

### Added

**Panes in a split have titles you can drag.** Each pane in a split
has a line along its top naming it, and the one with the keyboard is
marked. Drag the line to dock the pane on another side of another pane,
onto the tab bar as a tab of its own, or outside the window into a
window of its own. With one tab, let it go above the panes to give it a
tab. A pane dragged from another window docks beside the pane it is let
go over, as a tab does.

### Changed

**The theme editor changes nothing until you press Save.** Your edits
show in its preview only. Save keeps them and restyles every window.
Discard takes them back to what was saved. Closing the editor without
saving drops them.

### Fixed

**Coloured text stays readable on coloured backgrounds.** Some programs
colour text too close to its background in kakel's themes: `ls` shows a
folder anyone may write to as blue on green, and PowerShell shows every
folder on blue. Text that contrasts less than 4.5:1 with its background
is now lightened or darkened until it reads. Text that reads already,
box lines, blocks and Powerline symbols keep their colours.

**A docked terminal keeps its text as it slides in.** While a pane slid
in beside another, both terminals were resized on every frame, so the
program in them wrapped or cut its output to the narrow sizes on the
way. Each pane now keeps its size during the slide and is resized once
at the end.

**A tab docks beside a Files pane.** Dragging a tab to the side of a
Files pane lit up where it would go, but letting go did nothing.

**All Panes fades the screen in.** `Ctrl+Shift+A` turned the whole
screen dark in a flash before the cards came in. Now the screen
darkens smoothly behind them.

**The Ctrl+Tab list closes on Settings.** Walking to Settings or the
theme editor with `Ctrl+Tab` left the list of panes on screen after
`Ctrl` was let go.

## v0.12.0-beta.9

### Added

**A paste of several lines opens in an editor first.** Text of more
than one line, or over 5 KB, shows in a dialog before it reaches the
pane, with Paste and Cancel. Change it there: `Enter` pastes,
`Shift+Enter` starts a new line, `Escape` cancels. Where the program
treats each line break as `Enter`, the dialog says so. Settings ›
Terminal › Show before pasting turns it off.

### Changed

**Number fields drag.** The theme editor's numbers and Settings' font
size change as you drag them up or down: finer with `Shift`, faster
with `Ctrl`. The serving port stays a field you type in.

### Fixed

**Text no longer flickers after saving a theme's edits.** The text in
Settings dipped toward black and back on every update after the theme
editor's changes were saved.

## v0.12.0-beta.8

### Changed

**All Panes lets the screen show through**, darkened, behind the
cards, where the system lets a window be see-through, as Windows does.
Its window has no line round it.

### Fixed

**Terminals in All Panes stay live.** They showed what their windows
last drew, and the windows draw nothing while All Panes covers them;
now All Panes reads each terminal's screen itself, cursor and all.

## v0.12.0-beta.7

### Changed

**All Panes shows every window, over the whole screen.** `Ctrl+Shift+A`
shrinks each kakel window from where it stands into a card, holding its
tabs with their splits as they stand, every pane live. Pick a pane and
it grows back into its window, which comes to the front on that tab;
`Escape` puts every window back. Drag a pane onto a pane to join it in
a split, onto a window's card to move it there on a tab of its own, or
onto empty room to give it a window of its own there. The launcher
offers it as All Panes, so it opens from any program.

**The theme editor is laid out like Settings.** Its values sit in
cards and keep the theme as it was, while a preview beside them shows
the changes and plays each motion. A motion is Instant, Snappy, Gentle,
Bouncy or Custom, with Speed and Bounce, and only a changed value shows
a mark and a reset.

## v0.12.0-beta.6

### Added

**A theme editor.** Edit Theme, in Settings › Appearance or the
palette, opens it in a tab, on the theme the window is drawn in. The
cursor comes first: it glides along a line, or jumps. Then the motion,
the accent and other colours, the corners and the text size; All
values lists every value of the theme, to search. A change shows as it
is made, and is kept in `themes.json` under the theme's name, built-in
themes too.

## v0.12.0-beta.5

### Changed

**Open with is a submenu** in a file's right-click menu. It opens
beside the menu as the pointer rests on it, or with the Right arrow,
and lists the apps once Windows has found them.

**New Terminal and New File Manager come first in the palette**, said
alike. New File Manager was Files Here, and Files in a New Window is
New File Manager Window, further down. The File menu and a machine's
menu use the same words. The old words still find them.

**A drag scrolls a list sooner near its edge.** It starts 48 px from
the edge, at once, and speeds up toward it. A dragged file keeps the
list scrolling just past its edge.

### Fixed

**Ctrl+C stops a program in cmd or PowerShell again.** After an update,
kakel started again ignoring Ctrl+C, and so did every shell in it.

**A file's right-click menu shows all its lines.** It was cut at 480
px and scrolled; now it is as tall as the screen allows.

**F5 refreshes the file manager in front**, also after a click on its
tab or the sidebar. Ctrl+R does too.

## v0.12.0-beta.4

### Changed

**A pane in another kakel window shows that it is.** Its tab has the
window icon in place of the terminal icon, so it is not taken for a
shell on this computer.

**Focus rings fade in place**, and the echo after a click sends one
soft wave. An update starts with a glow round the icon.

### Fixed

**A pane in another kakel window has that window's name for it.** A
Command Prompt there was called `C:\WINDOWS\system32\cmd.exe` here; now
it is called Command Prompt, as it is there.

**The Serving chip sits on the line of the tab titles**, where it sat
about 3 pixels above them.

**The installer's last lines stay clear of its buttons.** With all of
kakel's offers, "For you alone…" and "Or run it without installing"
ran into the Update button. The icon now shrinks to make room.

**Updating over a copy that never recorded its version** said "From
to 0.12.0-beta.4". It now says "To 0.12.0-beta.4, in place of the copy
installed".

## v0.12.0-beta.3

### Changed

**Servers is now called Machines**: the pane, the menu, the tray's
line, the launcher's line and the file manager's group of places. It
lists this computer and WSL as well as servers, so the old name fit
badly.

**Settings opens as a tab** in the window in front, as Machines does,
where it opened in a window of its own. Asked for again, it goes to
the tab where it is.

**Switching tabs shows in motion.** The front tab's highlight glides to
the tab picked, and what it holds fades in from that side, in 150 ms.
What you type goes to the new tab at once.

### Fixed

**A question window keeps its size.** Connect to Server, a password
ask and the other question windows could not be sized or maximized,
yet Windows still snapped them to half the screen or maximized them,
from a drag to the screen's edge or the Windows key and an arrow. Now
they stay as they open.

## v0.12.0-beta.2

### Changed

**One menu bar that follows the pane in front.** The file manager's
own menu button is gone: while a file manager is in front, its lines
join kakel's File, Edit and View menus, a Go menu comes after View, and
the lines for a terminal alone leave. Edit's Cut, Copy, Paste and
Select All act on the files, and `Ctrl+Shift+X` cuts.

**The + on the tab bar opens a tab like the one in front**: a file
manager at the same folder, or a terminal. A right click offers either.

### Fixed

**A folder opened from Windows comes to the front**, as Win+R and
"Documents" with kakel running ask: the kakel started for it lets the
one running bring its window forward, where Windows left it behind.

### Added

**Open with…** on a file's menu in the file manager, on Windows: the
programs Windows offers for the file, and Choose another app…, which
shows Windows' own dialog. A file on a server is fetched first.

## v0.12.0-beta.1

A beta: the file manager as a pane, for those who take betas to try
before it is a release.

### Changed

**The file manager is a pane.** It splits beside a terminal, goes in a
tab, docks, and moves between windows like any pane, and it takes
kakel's theme. Its menus are behind a button left of Back. Its dialogs
cover the pane alone, so the terminal beside it keeps working.

**It replaces the old file pane and the file manager's own windows.**
Files opens a file manager pane, beside the one in front. Files in a
New Window, and a folder opened from Windows, open a kakel window
holding one. The setting that chose between a window and a pane is
gone.

### Added

**Beta releases.** Settings › General › Beta releases has updates take
betas too. A beta takes the next beta by itself, until told otherwise.
`install.ps1` and `install.sh` install the newest beta with
`KAKEL_BETA=1`.

**View in Reader and Follow in Reader** on a file's menu in the file
manager open it in kakel's reader beside the pane, as F3 and F4 did in
the old file pane.

### Removed

**The old file pane, with its key bar, Go To (`Ctrl+Shift+G`) and zip
files opened as folders.** The file manager does what the rest did.

## v0.11.1

### Fixed

**Memory no longer grows as windows open and close.** Every closed
window stayed in memory with all it showed: its terminals and their
history, which can be over 100 MB a terminal. A row of a closed pane in
the Servers pane held its terminal too. Both let go now.

**Changing the theme no longer races a terminal being drawn.** The
colours changed under a window that was copying them, which could draw
a frame wrong.

### Added

**`GUNIM_DEBUG_POPUP=1` says how a dropdown's window is sized**, to find
why the Font list in Settings is cut short on Windows.

## v0.11.0

### Fixed

**Show in system file manager opens File Explorer**, also when kakel
opens folders. It opened kakel again, or failed with HRESULT 0x80004004.

**Ctrl+Tab in a window of one pane, as Settings is, no longer stops
every click there.** It left the ring it slides between panes over the
window, which took the pointer, the title bar's included, while the
keys went on working.

**What the file manager shows going wrong is in the Window Log too**,
past the banner it is dismissed from.

**A freeze that could stop every window on Windows.** A window's
OpenGL context was made, used and deleted partly on the thread every
window waits on, while other windows drew; a graphics driver can wait
there for the others. Each window's context is now made, used and
deleted on its own drawing thread.

### Changed

**Less drawing.** Long text, labels and previews draw only the lines in
view, and the GPU gets nothing that can't show. A scrollbar lingers
without drawing, and a transfer's speed graph draws 30 times a second
rather than at every refresh.

## v0.10.0

### Changed

**Settings is a window of its own, in tabs.** File › Settings… (Ctrl+,),
the gear on the Servers page, and the tray all open it. It holds what
the Options and Font menus did, which are gone: General (start with the
computer, the tray, the default file manager, the launcher key, the
title bar, updates), Appearance (the theme, the font and its size),
Terminal (where terminals start, the shell, TERM_PROGRAM),
Notifications (sounds and rings), Sharing (serving, and the keys that
may connect) and Files (where kakel keeps them, and the themes and
shortcuts files). A switch or a choice takes effect at once; a line
typed is kept with the Save beside it. Sharing also says what kakel
does as it starts when the window was served as it last closed: ask,
serve again, or not, which before only "Don't ask again" could set.

**A stress test for the What's New freeze.** `KAKEL_STRESS_WINDOWS=15m`
has kakel open the What's New window, close it a few seconds later, and
go again, for that long. Should the windows freeze, the hang report says
where. Release notes read once are kept 10 minutes, so the windows don't
ask GitHub each time.

**What's New and the installer's windows are smooth again.** Long notes
draw only the lines in view, and the installer's icon comes to rest
after a few seconds, so the window stops drawing when nothing moves.

## v0.9.1

### Changed

**About kakel is a window of its own.** It shows the version, what each
release changed, and Check for Updates. The check runs with the window
open and says how it went there; a newer release turns the window to
it, to update now.

### Known problem

**Opening What's New froze kakel on Windows, and the cause isn't found
yet.** Should kakel's windows stop answering for 10 seconds, kakel now
writes where each part of it was to `gunim-hang-kakel-<pid>-<time>.txt`
in the temporary folder, which says what held them.

## v0.9.0

### Changed

**Every OneDrive state in the file manager, before the name.** The
cloud mark went after the name, so a long name hid it, and only files
kept online had one. Now a mark before the name says each state, as
Explorer does: a cloud for a file kept online only, a green tick for
one on this device, and a green pin for one always kept there. The
icon view shows the same mark over each tile's bottom right corner, the
same size at every zoom. Files
through a kakel window on Windows show them too, once that kakel is
this version.

**Folders open in kakel, if you like, on Windows.** The installer offers
"Open folders with kakel", and Options › Default File Manager turns it
on and off later. On, a folder or a drive opened anywhere, and Win+E,
open kakel's file manager in place of File Explorer. Off, or kakel
uninstalled, File Explorer comes back. `kakel -files <folder>` opens a
folder in the file manager from a shell.

**Windows' own file icons in the file manager.** On Windows, the file
manager shows the icons File Explorer does, in the details and on the
tiles. View › Windows icons switches back to kakel's own.

## v0.8.0

### Changed

**Updates show what they do.** A newer release opens a window with
what changed since your version, and Update Now. The download shows
its progress, and kakel restarts into the new release: the window says
so until the old kakel has closed, and then that kakel is up to date.
An update installed by itself says so on kakel's next start, with
What's New a click away. About kakel › What's New shows every
release's notes.

**Keys that may connect, from the Serve dialog.** The dialog lists the
keys that may take the window over. Add Key… takes a public key pasted,
or one from this machine's `~/.ssh`; Remove Key… takes one off, and
hangs up on the window it let in. A served window takes the change at
once, with no restart.

## v0.7.0

### Changed

**Back and Forward cross servers in the file manager.** Going from this
computer's files to a server's, or from one server to another, no
longer empties a window's history. Back returns to the folder you left,
connecting to its server first when needed.

**The installer waits for kakel to close.** Updating or uninstalling
while kakel runs goes on by itself once it has closed. Close kakel
there asks the running kakel to end, with a ring turning while it
does, and says so if it didn't.

**Signed updates.** Each release now carries `SHA256SUMS.sig`, a
signature of its checksums. An installed kakel puts an update in place
only when the signature matches kakel's own key, so a release that
anyone else put up never runs. Updates come over https only.

**Leaves other programs' files alone.** Installing and uninstalling
replace or take away a link in `~/.local/bin`, or a desktop file of
kakel's name, only when it starts kakel. An older kakel started from an
old shortcut hands over to a newer one installed, instead of copying
itself over it.

## v0.6.0

### Changed

**An installer of its own.** A kakel started from the zip or the
tarball opens an installer before anything else: kakel's icon on a glow
in its colours, the offers of a desktop shortcut, a start with the
computer and automatic updates, and a ring that goes round as it
installs. It can also run kakel as it is, without installing.
Installing an older or the same version says so, and offers to open the
one installed. `kakel -uninstall` and Installed apps open it to ask, and
it can take your settings and saved servers too.

**Installed on Linux in `~/.local/share/kakel`.** The program and its
files go there, with a link at `~/.local/bin/kakel`, so typing `kakel`
in a shell still starts it. A kakel installed in `~/.local/bin` by an
older release moves itself the first time it starts, keeping its start
with the computer and its shortcut on the desktop.

Both come from gunim, whose installer kakel's grew into, and so do the
updates now. They work as they did: Options › Updates… tells you of a
new release, installs it by itself, or does nothing, and what you had
chosen carries over. The installer's Keep kakel up to date sets it:
ticked, new releases install by themselves; unticked, kakel asks first.

### Fixed

**A new window opens in front on Windows.** A kakel started from
Explorer, the Start menu or a shortcut could open behind the window it
was started from, and had to be found on the taskbar.

## v0.5.0

### Added

**Settings, with sounds.** Options › Settings… is a table of what
kakel tells you of: a connection made, one lost, a long command or a
program ending, the bell, and other errors and finished work. Each can
play a sound and send rings out around the window, and buttons, menus
and switches can make quiet sounds of their own. Unless you choose
otherwise, the rings stay as they were and the bell makes a sound,
which otherwise says nothing in the pane you are looking at. The
speakers open only once a sound is turned on, and rest while kakel is
quiet.

**Use the system's title bar.** A box in Settings gives the windows
opened from then on the window manager's own title bar and frame, and
takes kakel's minimize, maximize, close and pin buttons away. File
manager windows follow it too.

**A bell you can see in the pane in front.** A bell rung where you are
looking lights the window's edges amber and lets them fade, and the
window flashes in the taskbar only when it lacks the keyboard.

**Open a server's files with this computer's programs.** Open and Open
With… on a server's file fetch it, and open it here. Edit it and save,
and kakel offers to send it back, in a notice that waits rather than
interrupts, with "Don't ask again".

**Drag a server's files anywhere.** Drag them onto this computer's
places in the sidebar, or out of the window into another program, as
a mail or a chat: kakel fetches them as the drag starts, and the hint
under the pointer says how far it has got, on a bar.

**Saved kakel windows are like servers.** Connect to one from the tray,
the launcher and the file manager, signing in with your secrets, with
no terminal opened you did not ask for.

**A Windows machine reached through kakel is written its own way.**
Paths read C:\Users\…, typed Windows paths are understood and their
letters' case is found, its drives are listed at the top, and its free
space shows.

**The sidebar can be arranged.** Its sections fold and move, and
favourites start with your Desktop, Documents, Downloads and the like,
each with a colour and an icon you can change with Edit Favourite.

**A terminal lights up under files dragged from another program,** and
a file manager folder lights under them before you let go.

### Changed

**Terminals draw far faster.** A full-screen animation, as termflix
draws, sent the graphics card tens of megabytes a frame; it now sends
about half a megabyte, as the cells, their colours and their letters
are drawn in one pass on the GPU. Output is parsed about twice as fast,
and kakel's own animations stay smooth while a terminal floods.

**Local panes on Windows run through OpenConsole.** It is the console
host Windows Terminal ships, and kakel carries it. Windows' own redrew
a full-screen animation on a timer and tore it across; now each frame
comes through whole. kakel uses Windows' own where OpenConsole cannot
be placed.

**Tabs come and go smoothly.** Closing the second tab fades the tab bar
out and the window's title in, and opening one does the reverse.

**One tray icon,** and a file manager window connects to a server
quietly, without opening the Servers pane.

**Serving at start can be decided once.** The question asks whether to
serve the window again, with a box to remember the answer.

**Chips in the title bar** are drawn as pills, in the middle of the bar.

**`go install github.com/marrasen/kakel@latest` works,** with no
replace directive left in kakel's modules.

### Fixed

**A folder copied from Windows to Linux can be emptied again.** Its
copy kept the Windows read-only attribute as mode 0555, so nothing in
it could be deleted without sudo, and other copies came out writable
by every user. Copies from Windows now get 0755 folders and 0644 files.

**Dropping files from Explorer onto a file pane works again** with the
newer gunim, which says what a drop of files carries.

**A program asked something answered once.** A pane shown in another
window answered a second time, late, as if typed: cmd.exe saw ^[[?6c
in front of the next command.

**Starting a pane again is no longer reported as failed** when it
worked.

**A file dropped into a pane says so once,** and a path typed into a
pane on a Windows window reads C:\Users\…

**A dragged file leaves kakel** for a program whose window is in front
of a kakel window.

**A setting written by a newer kakel is kept,** rather than the whole
file being refused.

**Check for Updates in About** closes the dialog first.

## v0.4.0

### Changed

**Every question is asked in a window of its own.** A password, a
passphrase, a choice, or word that a server waits on opens in a small
window over the others, centred over the window you last worked in,
with the keyboard in it. One asked from a file manager window, or
with kakel in the tray, opens no kakel window. Its title bar moves it
aside. Enter answers, and Escape or Cancel cancels.

**The Servers pane shows each machine as a card.** A card has a badge
in the machine's own colour, its name, who and where it is, and its
route. A pill says how its connection is doing: for a connected server,
its round trip and how long it has been connected. Terminal and Files,
or Connect, are on the card, ⋯ holds the rest, and what is open on the
machine is listed under them. Cards stand side by side under This
Computer, Connected and Saved, and narrow into one line each when the
pane is narrow. A field along the top finds a machine as you type, and
Enter connects to what you typed when it reads as an address. Add holds
Add Server, Quick Connect and Connect to Window. The arrow keys move
along the cards; Enter, F, E, Delete and Shift+F10 work on the card in
focus, and / goes to the field.

### Added

**A file manager, in windows of its own.** File › Open File Manager, a
server card's Files, the launcher and the tray open this computer's
files in a window built on gunim's Files: a sidebar of places, a path
bar, a filter, a details panel, list and icon views. Its places list
this computer's folders, then each saved server with how it is doing.
It keeps to windows of its own, outside kakel's tabs, and kakel runs
while one is open. Files open where you last chose: the machine menu
has Files in a Window and Files in a Pane, and Files remembers which.
A window's title names the machine first, as "Picard — Documents —
kakel".

- **Servers' files too.** A click on a server in the sidebar connects
  to it and turns the window to its files; Ctrl+click opens it in a
  window of its own. A connected server's icon is green, and its menu
  has Disconnect, or Connect. A machine reached through a kakel window
  opens the same way.
- **Copy and move between machines.** Drag items, or copy and paste
  them, between file manager windows on different machines: this
  computer to a server, a server to this computer, or one server to
  another. The window they go to shows the copy as its own, with its
  progress and speed and a Stop, and asks there whether to replace a
  file. kakel's Jobs list it too. A move between two machines that are
  one folder, as this computer and a server that is this computer, is
  refused rather than losing the files.
- **Favourites on any machine.** Pin a folder on any machine; every
  file manager window lists them all, a machine's menu and the palette
  list its own, and the launcher finds them. The folders saved for a
  server and for This Computer become favourites, once.
- **OneDrive's online-only files.** Through a kakel window on a Windows
  machine, files a cloud provider keeps online only are shown so, and
  aren't read for thumbnails or previews, which would download them.

**Add Saved Key.** Puts a key you already have on the saved keys, which
the server form offers: one of the private keys in ~/.ssh, listed, or
any other, by typing its path. On the SSH Keys menu and the palette.

**Use Secret (Ctrl+Shift+S).** Pick a secret and type it into the
terminal used last, or copy it, without opening the Secrets pane. The
secrets for the machine of the pane in front come first, and a field
finds among them all; locked, the secrets are asked to open first. The
palette offers only Use Secret, Manage Secrets and Lock Secrets for the
secrets; the rest is in the Secrets pane.

**Import from SSH Config.** On Add and the Servers menu, it saves the
machines ~/.ssh/config names that aren't saved yet, with their host,
user, port, key file and ProxyJump.

**kakel starts in the tray.** Started from its shortcut, or with
nothing to do, kakel goes to the tray and takes the launcher's key; a
window opens from the tray, the launcher, or kakel started again. The
first time, a pop-up says where it went. Where there is no tray, a
window opens at once.

**A password asked for interactively can be kept in the secrets.** A
server that asks for its password through keyboard-interactive sign-in
offers to keep it, as the plain password question does, and the
secrets answer it from then on.

**Dialogs have a title bar, and blur what is behind them much less.**

### Fixed

**Exit asks only about what it would lose:** copies running, terminals
and tunnels. A connection with nothing on it closes without a question,
and so does a window with one pane.

**On Windows, a drag drops on the window in front,** not on a kakel
window behind it, and a file can be dragged from a window behind
another without bringing it forward, as in Explorer.

**The file manager's menus follow the pointer on Windows.** An open
menu's shadow lay over the menu bar and took the pointer, so the bar
missed moves and clicks; and a click on one title could flip the menu
between it and another.

**A caret doesn't blink in a window without the keyboard,** so a field
there no longer looks ready to type into.

**Copies to and from servers are many times faster on a slow link.**
A copy read and wrote 64 KB at a time, each waiting a full round trip
to the server, so a server 50 ms away gave about 1.3 MB a second however
fast the line. Copies now keep many requests on their way at once. Over
a 20 ms round trip, 8 MB goes in about a fifth of a second either way,
where it took 2.8 s down and 5.4 s up.

**A server's own key is tried first.** A key chosen for a server was
tried only after the SSH agent's keys, so an agent that didn't answer
held the connection up for ten seconds before the key was tried. The
chosen key now goes before the agent, and an agent gets three seconds to
list its keys, not ten.

**Locking the secrets locks them.** Lock forgot what the secrets hold,
but kept the key that opens them unlocked, so they opened again at the
next click or the next look for a saved password, with no question. Lock
forgets that key too. One the SSH agent holds can't be made to ask
again; kakel says so.

**The server cards answer as buttons and keys should.** Their buttons
are gunim's, pressed on release with the keyboard's ring, and every card
has Terminal, Files and ⋯; Connect, which opened a terminal too, is gone.
Enter on a card opens the menu of what opens on it, the shells among
them, so the keyboard picks; Enter twice opens a terminal. The arrows go
to what is above, below or beside a card on the screen. Ctrl+PageUp and
Ctrl+PageDown go on to the next tab from the Servers pane. Enter in the
search field goes to the first machine found, and the field says / finds.
Cards slide to their new place as a server connects or disconnects, and
fade in and out as they come and go.

**A key's passphrase question is easy to read.** It names the key in
bold, with the comment it was made with under it, and its folder only
when that isn't ~/.ssh. Opening the secrets for a sign-in, it says what
they hold the sign-in for and which key opens them, each on a line of
its own. A wrong passphrase is said in red.

**Locked secrets are asked to open for a connection they hold the
sign-in for.** A key's passphrase or a server's password saved in the
secrets was only used when the secrets opened without asking. Now, when
they are locked and hold it, kakel asks to unlock the secrets first, and
then signs in with what they hold. kakel remembers which logins and keys
the secrets hold something for as hashes, which name none of them.

**The window no longer crashes when a pane's shell goes first.** A
terminal pane closed while the window was still showing it, as a
connection's is when the connection is given up, crashed the window.

**No windows flash up as kakel starts on Windows.** The release is now
linked as a windowed program, so Windows gives it no console window to
close. wsl.exe, which kakel asks for the WSL distributions, and the
command that opens a link in the browser start without windows of their
own too.

**Shortcuts work after a click on empty room.** A click under the list
in the Servers pane took the keyboard from everything, and no shortcut
worked until a pane was clicked. The click gives the Servers pane the
keyboard now, and with nothing focused the window's shortcuts still work.

## v0.3.0

### Added

**Sign in with the secrets.** When kakel asks for a server's password or
a key's passphrase, it offers your saved secrets to answer with, and a
box to save what you type. Either is kept once the connection goes
through, so a password the server refused is never saved. From then on
that login or key signs in without asking. A saved secret is tried
first, and if it is refused you are asked again on the same connection.
A login is user@host, with the port when it isn't 22. A secret shared by
several logins is never changed by a sign-in: a new password typed for
one of them is saved on its own.

**A mistyped password gets another try.** A refused password is asked
for again, up to three times, rather than ending the connection.

**This Computer's own settings.** Options › This Computer…, also on the
This computer menu in the Servers pane, sets the folder new terminals
start in, the shell they run, and folders to open files at, as Edit This
Server… does for a server. The start folder is used when kakel was
started from a shortcut, the Start menu or with the computer. Started
from a shell in a folder of your own, kakel opens there as before.

**Install kakel, and keep it up to date.** `install.ps1` on Windows and
`install.sh` on Linux fetch the newest release, check it, and install it
for you alone. A copy you downloaded does the same from Options ›
Install kakel…, or `kakel -install`. On Windows that is
`%LOCALAPPDATA%\Programs\kakel`, a Start menu shortcut and an entry
under Installed apps; on Linux `~/.local/bin/kakel` and a desktop file.
Options › Start with Computer starts it into the tray when you log in.
The installed copy looks for a newer release once a day, and Options ›
Updates… says whether it tells you, installs it by itself, or does
nothing. Check for Updates now offers the update itself, not only its
page. `kakel -tray` starts into the tray, and `kakel -quit` ends the kakel
running. On Windows none of this has yet been run on Windows itself.

**A launcher on Shift+Win+K.** From any program on Windows, and on
Ctrl+Alt+K under X11 on Linux, the key opens a small window that finds a
machine, a shell (cmd, wsl), files on a machine, a saved command or a
kakel window as you type; Enter opens a terminal there, or what was opened
there last since kakel started, and Tab lists the rest. Options › Launcher Key… changes the
key. Open Launcher does the same from the Servers menu and the tray, and
`kakel -launcher` from a key the desktop binds, as under Wayland. macOS
has no global key yet.

**kakel in the tray, one at a time.** An icon in the system tray lists
this computer and the saved servers, each with what can be opened on it,
and works with no window open. Closing the last window leaves kakel
running there, until Exit or Quit kakel. A kakel started meanwhile hands
its command line to the one running, which opens a window for it; set
`KAKEL_ALONE=1` to start one of its own. Options › Tray Icon turns the
tray off. On Windows the icon is new code that has not yet been run on
Windows itself.

**File panes work as a file manager does.** Files show their kind as an
icon, and Icon View (Ctrl+2) shows a folder as tiles with thumbnails of
its pictures. Files drag between file panes in any window, moving on one
disk and copying elsewhere, and a folder a drag rests on springs open.
Files drag in from other programs, and files on this computer drag out
to them. A move between two drives now copies and deletes, where it used
to fail.

**Tool windows.** Open Servers Window and Open Secrets Window give those
panes a window of their own, and Move Tab to New Window does it for any
tab. A pane opened from such a window opens in the window last worked
in, which comes to the front. Asked for again, the Servers pane or the
secrets are shown where they are rather than pulled into the window
asking.

**Tabs.** A window holds tabs, each a pane or a split, and the tab bar
shows in the title bar once there are two. Drag a tab to reorder it, onto
another window to move it there, onto a pane to split beside it, or out
of every window to open a window of its own. Ctrl+Shift+PageDown and
Ctrl+Shift+PageUp move the tab in front.

**The menus behind one button.** The title bar reads kakel's icon, a
menu button, "kakel" and the pane in front. The button lists the menus,
and each opens beside the list. Everything else on the title bar moves
the window, so a window mostly off the screen can still be dragged back.

**More than one window.** In the grid of every pane (`Ctrl+Shift+A`), a
pane dragged onto another kakel window moves there, and one let go
outside every window opens a window of its own. Each window has its own
panes and sidebar. A window left empty closes, and closing a window with
panes in it asks first.

**Icons, from Lucide.** Rows, close crosses and plus buttons are drawn
with Lucide's icons, in place of pictures built from rounded
rectangles. The menus and the command palette show an icon beside each
command, the machine menu beside each thing it opens, and the tunnel,
secrets and jobs panes on their buttons. A question shows one before
its title: a shield on "Trust this server?", a key on a passphrase, a
plug pulled on a lost connection. A question that can do harm shows a
warning.

**A notice says whether it is a failure or work done.** A failure's
toast has a red alert icon, and work done a green tick. Other notices
stay plain.

**The secrets open in a pane, and can be taken out again.** `Manage
Secrets` lists what is in the vault and the keys that open it, and is
where a secret is copied, read, changed and removed -- several at once,
without a dialog that goes away on the first pick. `Show Secrets` stays
as it was, because `Type` sends a secret to the program in the pane in
front and only a dialog drawn over that pane knows which one that is.

`Export Secrets` writes every secret to a plaintext CSV, and
`Import Secrets` reads one back. A password manager nobody can leave is
one nobody should adopt, so the way out is plain text -- that is what
every other manager reads -- in the columns a browser writes, which is
the nearest thing to a standard there is. The import knows the headers
Chrome, Bitwarden, LastPass, KeePassXC and 1Password write, because
none of them agree. Both say to remove the file afterwards: it is the
one place every secret sits in the clear.

**A passphrase can open the secrets, for when every key is gone.**
Every slot was an SSH key, so losing them all lost the secrets, and
copying the file did not help because the copy wanted the same keys.
`Add Secrets Passphrase` adds a slot opened by something known rather
than something held, and then a copy of the file is a backup that
survives losing the lot.

Nothing adds one. It is the weaker door -- an ed25519 key is a hundred
and twenty-eight bits in a file, and a passphrase is what somebody
typed -- so it is a command, the dialog says what it costs before it is
added, and it opens on `Cancel`. What a guess costs is written into the
slot, so it can be raised later without shutting anybody out of a vault
sealed under the old cost.

**An agent can type, press and wait in one call.** `send_keys` takes a
list of steps -- `type:`, `key:`, `wait:<ms>`, `until:<text>` and a bare
`until` -- and works them in order. What it is for is what does not
happen between them: a command, the program it starts, and what is typed
into that program used to be three calls with a gap in each, and in
every gap the pane could be something other than what the agent thought.
Driving vim to write a three-line file took an agent nineteen calls, and
takes six now, with the whole editing session in one of them. A step
that does not do what it says stops the list there and the answer says
which one, how the waiting ended, and what the pane looked like, so the
steps after it never go to the wrong program. A wait for text has to
have seen that text: one that ended because the command finished
instead -- `cd somewhere && vim notes.md` with the directory wrong --
stops the list rather than typing an editor's keystrokes at a shell
prompt. `require:<text>` and `fail:<text>` are the same check asked for
directly: go on only if the pane says this, or stop if it does.

**A list of steps answers with what each of its waits saw.** A list can
run several commands -- type, Enter, until, then the next one -- and the
answer carries each one's output, headed by the step and what that
command exited with. The alternative is what agents do without it: chain
three commands on one line with semicolons, where the outputs run
together and a single exit status covers all three. That is also what
leads an agent to clear the screen before every command so that what
comes back is only its own, which throws away what the user had in front
of them.

**A wait can watch for text to arrive rather than text being there.**
`wait_for` matches the screen as it already is, which is right for it:
sending keys and waiting are two calls, and anything short has finished
before the second one lands. But the text an agent waits for is usually
a word it just typed, and a terminal echoes what is typed -- so "wait
until it says done" after `echo done` ended before the command had run.
`since_keys` waits for the text to arrive instead. Inside a list of
steps it is always on, because a list has no gap in which the text could
arrive unseen.

**A vault for passwords and notes, opened by a key you already
unlock.** `Show Secrets` lists what is in it; `Add Secret` and `Add
Note` put things in; `Change Secret` and `Remove Secret` deal with what
is there. It is a file called `secrets.json` beside everything else the
window saves, sealed with a key of its own, and that key is wrapped once
for each SSH key allowed to open it. So `Add Secrets Key` lets a second
machine's key in without re-encrypting anything, and `Remove Secrets
Key` takes one away with only its own wrapping.

The key has to be ed25519, because a slot is opened by having the key
sign a fixed challenge and only ed25519 signs the same way every time.
It is one of the keys already unlocked to reach a server, so the vault
usually opens for nothing: the passphrase typed at the first connection
is the whole of it. `Lock SSH Keys` locks the vault with them.

No secret is ever drawn on a row. `Copy` puts one on the clipboard and
says so without showing it, and takes it back off thirty seconds later
unless something else has been copied since. A window closing does the
same thing there and then, because the timer that would have done it
posts work nobody is left to run. `Type` sends it to the program in the
pane in front, so it never reaches the clipboard at all; a return goes
with it only when something is waiting for a whole answer. `Show` is the
only thing that puts a secret on screen, and it has to be asked for.

**A password gridterm makes, and the machine in front of you
suggested.** `Generate` on the add and change dialogs writes twenty
characters and leaves the dialog open so they can be read back with
`Show`. They are letters and digits with the lookalike pairs left out --
no `l` or `1` or `I`, no `O` or `0` -- because a password kept in a
vault is still read aloud now and again. No symbols: a symbol buys about
as much as one more character does, and it is the thing a server's own
rules refuse.

The `For` field starts on the machine the user is looking at and offers
the rest of the machines the window knows of. It is a suggestion in a
field that can be cleared.

**A new SSH key can have its passphrase generated and kept in the
vault.** `New SSH Key` has a `Generate passphrase` tick. With it on,
gridterm makes the passphrase, locks the key with it and puts it in the
vault, and nobody is shown it -- there is nothing to write down and
nothing to lose. Unlocking that key from then on takes the passphrase
out of the vault instead of asking. One that the key refuses falls
through to the dialog, and a key the vault knows nothing about is asked
about the way it always was.

It only reads a vault that a key already unlocked opens: asking for a
passphrase to read a passphrase would be a dialog to spare a dialog, and
the key being unlocked may be the vault's own. The tick is only offered
where there is a vault to put one in.

A key whose passphrase is in the vault is no use as a spare for it: with
the other key gone, opening the vault needs this key and unlocking this
key needs the vault. `Add Secrets Key` marks that key in the list and
says so before adding it, and adds it anyway when told to -- the
passphrase can be copied out and kept elsewhere, and then it is a spare
like any other.

**A word before the secrets are trusted to a key the SSH agent has.** A
slot is opened by that key signing, and an agent signs for whoever it
is forwarded to, so `A server you forward the agent to can open any
copy of the secrets it has.` Starting a vault on such a key, or adding
one to a vault that exists, now says that first and goes ahead when
told to: it is a cost only to somebody who has a copy of the file as
well, and whether that is worth it is the user's to weigh.

This and the warning about a key whose passphrase is in the vault are
one question, because a key can have both against it. It opens on
`Cancel`, the way every question about exposing something does.

The agent is asked by fingerprint, off the `.pub` file beside the key,
so nothing has to be unlocked to ask, and a key with no public half or
an agent that will not answer gets no warning rather than one the
window cannot stand behind. It is a snapshot: the key may be added to
the agent a minute later. The key `New SSH Key` offers by default,
`id_ed25519_gridterm`, is not one most people load into an agent, and
agent forwarding is off unless a saved server turns it on.

### Changed

**The Servers pane replaces the sidebar.** Every machine, with what is
open on it in every window, is now listed in a pane of its own.
`Ctrl+Shift+L` opens it in a tab or goes to it, and `Ctrl+Shift+B`
opens or closes it. Drag its tab out to keep it in a window of its own.
A click on a pane in another window brings that window to the front.
Quick Connect and Add Server are along its top. The stage takes the
whole window, and a terminal's text sits a little in from its edges.

**Servers are known by an ID, not their name.** Everything open on a
saved server, its connection, panes, files, log and tunnels, goes by the
ID the server list gave it. Renaming a server is saving its new name:
nothing moves, and nothing is refused.

**Quick Connect replaces "+ Connect to server…".** It is on the Servers
menu, with the same shortcut. A server connected to by typing its
address gets an ID of its own, is listed marked "quick", and is
forgotten once it is not connected and nothing is open on it.

**Ctrl+PageDown and Ctrl+PageUp go to the next and previous tab.** They
used to go to the next and previous pane in the sidebar. Next Pane and
Previous Pane are still on the Pane menu and in the palette, with no
shortcut. A shortcuts file written before this change still binds them
to Ctrl+PageDown and Ctrl+PageUp. Delete those two lines to get the tab
keys.

**gridterm is now kakel, and its window is drawn with gunim.** Kakel is
Swedish for tile. The window was drawn with ebitengine; it is now drawn
with [gunim](https://github.com/marrasen/gunim), a GPU toolkit built
around animation, and the ebitengine window and its fork are gone. The
program is `kakel`, the module is `github.com/marrasen/kakel`, and
`go install github.com/marrasen/kakel@latest` installs it.

Your files come along. The first time kakel starts, it renames
gridterm's directory to kakel's, and a copy that carried a
`gridterm-files` directory beside it carries it on as `kakel-files`.
Shortcut files keep working, since the commands kept their names, and a
kakel and a gridterm still connect to each other. An agent set up for
gridterm is set up again for kakel: the MCP server is now called kakel.

With gunim came motion and a few things of its own:

- The window fades in as it opens and out as it closes, and the pane
  switcher zooms from every pane into the one you pick.
- An echo goes out past the window's edges when something happens you
  may be looking away from: red for a failure, green for work done,
  amber for a bell, and a faint grey ring while a connection is made. A
  theme's `Echo` block sets its colours and strength.
- `F11` fills the screen with the pane or split in front, and brings
  the menus and the sidebar back again.
- A program that wraps its frames in synchronized updates, as termflix
  does, is shown a whole frame at a time, and one that asks whether the
  terminal knows a mode is told.

**What this window is serving is a pane too.** It was a dialog, which
could only say who was connected at the moment it opened -- and what it
is about changes while it is up, as windows connect and go. The pane
follows: the address, the fingerprint to check this machine by, and one
line per window working here, with `Disconnect` and `Stop serving`
along the bottom. The row of a window working in this one opens it,
which is what that row could not do before: it stood in for a pane
because there was none to put in front.

**A finished drop says so without a dialog.** A file dropped on a pane
put up a box when it landed, which took the keys from whatever the user
had moved on to. It is said the way a program's message is now: a line
in the log, a pop-up outside the window, and a line on the bottom row.
A file whose pane closed before it landed still gets a dialog, because
its path could not be typed and the dialog's `Copy` is how to get it.

**File work is watched in a pane, not a dialog.** Clicking a copy's row
on the sidebar opened a box over the window, which took the keys and had
to be dismissed before anything else could be done -- for work that
takes as long as it takes. It opens a pane now, and the pane has room to
say more than the box could: how far it has got, drawn as a bar that
moves in eighths of a cell; how much has moved, how fast, and how long
is left; the last seconds of it as a run; and the names it was given,
ticked off as it passes them. `Cancel`, `Repeat` and the box that keeps
a copy are along the bottom, and `Close` takes the pane away and leaves
the work running. `Repeat` watches the new run in the same pane, so a
copy done again and again does not leave a pane for every time.

**A connection's account opens in a pane, and the row of a connection
that dropped opens it.** `Connection Log` showed the account in a dialog
that had to be dismissed; it is a pane now, the way the window log is,
so it scrolls and copies like anything else on screen. The row of a
machine with nothing open on it used to answer a click with nothing at
all, and the row of one that dropped did the same -- so the moment there
was most to explain was the moment the window had least to say. Both
open the account now, and it outlives the connection it is about: the
reason a connection was lost is written into the account, where there is
room for it, rather than onto the row, where a sentence either pushed
the name off the end or did not fit and was dropped without a mark.

**The secrets went through the wording rules a second time.** Five
dialogs said `Take "Add Secret"` where the vocabulary table has
`choose` for a menu line. The `Show` button on the add and change forms
renamed itself to `Hide`, which rule 9 calls a bug wearing an
explanation; it is a `Show the secret` tick now, beside the field it is
about. The list `Show Secrets` opens was titled `Secrets` and the two
key lists both said `Choose a key`, so two different jobs shared a
heading; each is titled with the command that opens it. The question
before a key is revoked offered `Remove` and `OK`, where `OK` reads as
agreeing to the removal, and carried a `Copy` button over a body with
nothing in it to copy; it is `Remove` and `Cancel`. Two warnings that
ran to two sentences are one each. And the line over the add and change
forms said `Sealed in the vault`, which was the only place on screen
that called the secrets anything but the secrets; it now says `Only
your key opens the secrets.`, which is the one thing the title cannot
say. Every error the `secrets` package reports went the same way: they
said `the vault`, and they are read under a heading that has just said
`the secrets`. The ones that also said make, take or holds now say
create, create and is, which is what the vocabulary table has.

**A list's buttons look and answer like every other dialog's.** The row
along the bottom of a chooser drew its actions as names in square
brackets, so `Show Secrets` offered `[ Type ] [ Copy ] [ Show ]
[ Cancel ]` while every dialog beside it drew real buttons. They are now
the same buttons, right aligned from the corner the eye lands on, and
clicking one works. A form also takes left and right along its button
row, which a notice and a chooser already did -- so every dialog in the
window is answered the same way. In a field the arrows are still the
caret's.

**The File menu's shells say only which shell they open.** Under the
`New Terminal In` heading each line read `New Terminal: Command Prompt`,
so the heading and the line said the same three words before either got
to the shell. The lines are now `Command Prompt`, `Windows PowerShell`
and the rest, which is what the same list already said on a machine's
plus menu. The commands keep their full titles for the palette, where
they are read with no heading around them.

### Fixed

**Edit This Server shows what was saved.** The window took in a saved
server again only when its name or address changed, so an edit to its
user, port, key or folders showed the old values the next time.

**A bell's rings show on the window that rang, on Windows.** They used
to show above every window. A window behind another drew its rings over
the one in front, and over other programs too, so they looked like
another window's. Now they stay with their own window and go behind
whatever is in front of it.

**The hand shows over a link with Ctrl held.** The pointer over a
terminal is the I-beam, and the hand where Ctrl and a click would follow
a link.

**A link's address no longer sticks after a Ctrl+click.** A browser the
click opened took the button's release, and the link stayed lit, its
address shown at the foot of the pane, until the next click.

**A delete's question shows which button Enter presses.** It opens on
Cancel, with its ring showing, and the arrow keys move between the
buttons.

**A folder that can't be opened is said in a notice.** It sends a red
echo, as a delete sends a green one, and the Window Log keeps it. The
line under the path that said "Click for why" is gone. Failures the
window finds itself, such as files dropped where they can't go, are
kept in the Window Log too, with the same red echo.

**Select text in the scrollback.** A selection stays on its text as the
view scrolls and as output moves it up, rather than on the rows of the
screen. A drag held past a pane's top or bottom scrolls toward it, faster
the further past, and the wheel scrolls during a drag too, so a
selection reaches as far back as the scrollback goes. Edit › Select All
selects all of it.

**Tabs open and close in motion.** A new tab grows in where it lands,
a closed one shrinks away, and the tabs beside it and the + slide into
place. They used to appear and vanish at once.

**Ctrl+wheel zooms when it should on Linux.** Under X11 a scroll just
after pressing Ctrl scrolled instead of zooming, and Ctrl stayed held
for the wheel after it was let go, so scrolling zoomed. kakel now asks
the system what is held as the wheel turns.

**A bell echoes from its own window.** A bell, or a long command
finishing, in a pane of a window behind sent its echo from the window in
front. Each window now counts its own, and asks for attention itself.

**A window closing waits for file work the user dismissed.** Dropping a
copy cancels it and takes its row away, and cancelling is not stopping:
the write it is in finishes, and one waiting on a machine that has
stopped answering waits however long that takes. The queue stopped
answering for it the moment it left the list, so a window could close
while it was still writing.

**A click in the file browser points at a name, and a double click
opens it.** One click opened, which took the user into a directory they
had only meant to pick out. The click that moves the keys to a pane
moves the bar as well now, so a double click on a pane without the keys
opens what it was aimed at.

**The file browser says it is reading.** A pane with nothing to show
said nothing while its first listing was on the way, so a slow machine
looked like an empty directory. It says `reading…` until the listing
arrives.

**Ctrl+D on a file goes back to the browser.** Closing a file, or the
scrollback of a pane, gives the keys back to the pane it was opened
from. They used to land wherever the window's layout put them, which
with another pane open was not the browser.

**The search match being on is marked.** "/" finds and Next moves
between the matches, and every match looked the same. The one Next
steps from is drawn in the selected text's colour on the match's own,
and underlined.

**The strip beside a file is drawn, and can be dragged.** It was made
of block characters, which could say how full a band of lines was in
five steps and nothing finer. It is drawn in pixels now, a bar per row
as long as the lines it stands for, with a log's bad parts in their
colour beside them. Dragging it scrolls the file, the way a scrollbar
does, and the file keeps following the pointer off the strip until the
button comes up.

**A copy of gridterm on a USB stick can serve.** The key a window serves
with was put in place with a hard link, so two windows making one at
once could not write over each other's. FAT32 and exFAT have no hard
links, so the link failed every time and serving was refused. Where
there are none, the name is claimed on its own and the finished key
moved onto it. The same goes for a new SSH key made there. On Linux and
macOS such a stick gives every file the mode it was mounted with, and a
key that mode opens to others is refused as before, now saying to mount
it with `fmask=0077`.

**A starting file is written whole or not at all.** The keyboard
shortcuts file and the theme file were created and then filled, so a
write that failed part way left a short file, and the next attempt
refused to write over it.

**Connecting to another window opens nothing on it, every way in.**
Connect to Server with a window's name, Reconnect after a window's
connection dropped, and a file pane asking for its window back each
still opened a terminal over there. They connect and nothing more; a
terminal on a window is asked for from its plus.

**A shell on another window that ends can be reconnected.** It said the
program had finished and offered nothing. It asks "Connection closed."
with Reconnect now, and Reconnect has that window start its own pane's
shell again and watches it, so no finished panes pile up over there. A
window of an older build is asked for a new shell instead.

**A pane beside a WSL one starts where that one is.** A split on cmd
from a WSL pane failed with "The directory name is invalid", because it
was handed the Linux path. It is handed the Windows path of the same
place, and a WSL shell beside it is sent back inside.

**A folder with a zip in it is copied with the zip.** The browser shows
a zip as a directory to walk into, and a copy of a folder took that view
and copied what was inside each zip instead of the zip. A copy, a move
and a delete now take a zip for the file it is. Only a file is taken for
an archive, so a real directory called `x.zip` is a directory, and a
link to a jar is the jar.

**A zip on a machine behind another window can be walked into.** It was
listed as a plain file, because that filesystem was the one built
without archives opened.

**The top of a Windows machine lists the drives that answer.** Going
above `/C:` over a connection to another gridterm failed with "The
device is not ready" when one drive, an empty card reader say, could
not be read, and took every other drive with it.

**The cross on a file's row closes it.** It did nothing on a row for a
file being read, a tunnel, a piece of file work or any other row that is
not a terminal or a file browser.

**A dropped file's row is under the machine it is going to.** A file
dropped on a pane on a server showed its copy under this machine,
because that is where the file was read. Work is filed under the
machine it writes to now, unless that is this one.

## v0.2.1

### Fixed

**The line along the bottom row is no longer hidden behind the
sidebar.** The sidebar is drawn on a layer of its own over its columns,
and the line started at the first of them: `Shortcuts reloaded` is
shorter than the sidebar is wide, so it was invisible altogether, and so
was the sentence a menu puts there for the row under the cursor. It now
starts beside the sidebar. This is also what `Check for updates` says
when this build is already the newest release, so in v0.2.0 that answer
could not be read at all.

## v0.2.0

Every dialog and every command title reworded, and the about dialog can
now say which build it is.

### Added

**The about dialog says which build this is, and checks for a newer
one.** It said `Version: development build` whatever it was. It now says
what the build calls itself -- the tag for a release, `dev-<commit>` for
a build from a working tree -- and it can be copied, because that is the
first thing a bug report needs. Beside `OK` is `Check for updates`,
which asks GitHub for the newest release. A newer release opens a dialog
naming both versions and the page it is on, with `Open`. A build that is
already the newest release, or later than it, gets a line along the
bottom row instead of a dialog to dismiss. A build from a working tree
is not put in that order at all, because it may hold work no release
has: both versions are named and the choice is left to whoever is
reading. The check is manual, and nothing asks GitHub until the button
is pressed.

**What a dialog needs, instead of a paragraph explaining itself.** A
field carries one hint line, drawn along the bottom while that field has
focus. A field that does not apply is disabled -- dim, taking no keys,
with the focus stepping over it -- rather than taken and quietly
dropped. A field with a list of values draws `Ctrl+↑↓` beside itself. A
notice leaves `Copy` out when there is nothing worth copying, and the
palette draws a tick for a switch the way a menu does. And there is a
status line: one line along the bottom row for four seconds, for an
action that worked and has nothing to read.

### Changed

**Every dialog is reworded, and eight behaviours changed rather than
being excused.** Titles say what happened, bodies add only what the
title cannot, buttons are one verb from a small set, errors are two or
three words, and placeholders are a format or the word `Optional`. Where
a sentence existed to excuse a behaviour, the behaviour changed instead:
the passphrase dialog asks until the key opens or you cancel, rather
than counting down from three tries on a file you can already read; the
tunnel's direction is a field rather than two buttons explained in the
body; the overwrite question has a `Cancel`, which is what dismissing it
already did; the copy dialog's button that renamed itself between
`Remember` and `Forget` is a tick box; the server dialog's jump host and
agent tick are disabled where a window cannot use them, rather than
taken and then explained away; two dialogs that only said something
worked are status lines; and the shortcuts file's rules are in the file,
where somebody editing it is looking. `Find in Scrollback` opens with
the find prompt up, so its name is true when it arrives. A server's
mid-handshake message can open the one link it carries, when it carries
exactly one and that link is http or https -- never on its own, and with
the focus staying on `Close`.

**Every command has a new title.** Title Case, verb first, two to four
words: `Close Pane`, `Reload Themes`, `Open Tunnel…`. An ellipsis means
the command asks something before it acts. Every word a title dropped is
still typed into the palette to find it, so whoever learned the old
wording still gets there. Command ids do not change, so a saved shortcut
still points at the same thing. A command that fails is headed by its
own title -- `Open Tunnel failed` -- and every error heading has one
shape: `Could not <verb> <object>`.

**The sidebar's rows say what a connection is, in the same words
everywhere.** Three were sentences that also named the window the row
sits under: `the window stopped sharing` is `stopped sharing`, `the
window closed this connection` is `closed by that window`, and `no
longer serving` is `connection lost` -- which is what a dropped
connection says whether it was carrying one pane or a whole window.
`given up on` is `cancelled`.

**The wording rules are written down.** WORDING.md is how a dialog,
button, menu row, command title and error are worded; DIALOGS.md and
COMMANDS.md record what those rules were applied to. Every button title,
field label and dialog title is a constant in one file, so no word can
drift from a second copy of itself.

### Fixed

**A wrong passphrase is asked about again, and said out loud.** Typing
the wrong passphrase for a private key used to be silent: the dialog
closed, the key was never offered, the connection went on to whatever
else it could try, and every line in the account stayed green. It is now
asked for again, with the dialog saying that the last one did not open
the key, until the key opens or you cancel. A wrong passphrase no longer
falls through to another way of signing in, and the key is named in what
the connection failed with -- even when the connection was made some
other way in the end.

**A window that stopped sharing is no longer reported as a connection
that dropped.** A window says so down the control channel before it
goes, so the other end can tell a deliberate stop from a connection that
broke. That line could be thrown away before it was read: the row then
said the connection was lost, with a reset beside it, and the window
offered to reconnect -- for something the user had done on purpose. The
window now waits for the other end to say it has the line.

## v0.1.0

The first release. Windows and Linux, on amd64.

### Added

**The terminal.** A GPU-rendered character grid: a full screen of text
is typically two `DrawTriangles` calls, and a screen that did not change
draws nothing at all. Alternate screen, scroll regions, scrollback, 256
and true colour, the text attributes, cursor shapes, device reports,
bracketed paste and mouse modes. bash, vim and less all run. Wide
characters take two columns, combining marks share a cell, and the box
and block characters are drawn at the exact cell size so a framed TUI
has unbroken lines.

**Keyboard.** Press, release and OS repeat with modifiers, correlated
with the text a keystroke produced, encoded to the bytes a program
expects -- including application cursor mode, which vim and readline
need.

**Shells here and on other machines.** A local pseudo-terminal, a ConPTY
on Windows, or SSH. One connection carries several things at once, so a
second terminal on a machine is a second channel rather than a second
login. A saved server can sit behind another one, and the second
connection rides inside a channel of the first.

**A file manager, with as many panes as you want.** Panes on this
machine and on any server at once, keyboard-driven the way a two-pane
browser has worked for thirty years, with copy, move and delete running
in the background and saying how far they have got. A name that is
already there is always asked about. Files land whole or not at all.

**A file reader without a shell.** Paging, search, go-to-line and a hex
dump, on this machine or a server. Code is coloured by what the file is
called, markdown gets its headings, and a picture file shows the
picture. A file can be tailed as it grows. A strip beside the file shows
the shape of the whole of it, with a second column for how bad a log
line got.

**JSON logs read as logs**, laid out in columns with the level coloured,
reading the field names every logger spells differently.

**Links and paths in the output.** Ctrl and a click follows an OSC 8
link, an address in the text, or a file the output named -- including on
a server, and at the line a compiler named. A path is checked against
the disk before it counts as a link.

**Pictures in a pane.** OSC 1337, on a layer of its own, scrolling with
the text.

**Files dragged into a pane**, landing in the directory the shell is in
rather than being typed, copied to the far machine first when the pane
is on one.

**Tunnels**: local, remote and SOCKS5, with a pane for each showing what
it is carrying and a way to watch what goes through it. Anything that
would let the rest of the network in asks first.

**One gridterm working inside another.** A window serves itself on a
port you opt into; another window takes it over, draws its panes, reads
its files over the same connection, and can join a program already
running there so both people see it. Key authentication only.

**Panes shared with an agent**, over the Model Context Protocol
(`gridterm -mcp`). One code lets an agent read and type into exactly the
panes you shared and nothing else. Nothing listens until you share a
pane, and taking the last one back makes the code useless at once.

**The WSL filesystems**, browsable like any other directory.

**A sidebar** rather than a row of tabs: every terminal, file pane,
tunnel and transfer under the machine it is on, with saved servers
listed whether or not anything is connected.

**Shell integration** that teaches bash, zsh, PowerShell and the Command
Prompt to say where they are and how each command went.

**Secrets asked for in the window** -- key passphrases, passwords,
one-time codes -- held in memory only. Unknown host keys are shown with
their fingerprint and recorded only on an explicit yes; a key that
changed is a hard failure. The SSH agent is carried to a machine only
when you turn it on for that machine.

**Linux support.** The window, the clipboard and the fonts all work on
X11. On a Wayland desktop it runs through XWayland. See
[LINUX.md](LINUX.md).

**Nothing to install to build it.** Every build is pure Go:
`CGO_ENABLED=0`, no C toolchain, no development headers, and each
platform cross-compiles from the other. The Linux binary asks for no
versioned glibc symbol at all, so it runs on far older distributions
than a cgo build would. arm64 builds for both platforms, though nobody
has run one. gridterm carries a fork of ebitengine for the key-event
pipeline; it is 404 lines on top of upstream v2.10.2, and **The ebiten
fork** in [BUILDING.md](BUILDING.md) says why.

**WSL panes are given paths their distribution can open.** A file
dropped on one, and a picture pasted into one, are named the way that
distribution names them -- `/mnt/c/...` rather than a Windows path the
program in the pane cannot open.

### Known gaps

No release for macOS. [GAPS.md](GAPS.md) says what else is not there
yet.

The cursor in a pane on another machine is held on for a fifth of a
second after a program hides it, so that the hide and show a repaint
makes never reaches the screen. It fixed a flicker that neither of the
two people who looked at it could reproduce directly, and it rests on
tests of the mechanism rather than on having watched the symptom go. If
a cursor lingers where it should not, that is the thing to suspect.
