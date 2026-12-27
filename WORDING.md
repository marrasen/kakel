# How kakel words things

Every dialog, button, menu row, command title and error in kakel is
written to these rules. They are here so a new one comes out right the
first time rather than being rewritten later.

## The rules

1. **Say what it is. Never what it is not.** No "not a path", "rather
   than", "nothing else", "nothing changes", "not what the shell ran".
2. **Use the words software uses.** Lost, invalid, failed, not found,
   cancel, retry, create, remove, save, reload. A program does not "go",
   "give up", "let go", "hold", "forget", "take", "kick out" or "say
   something else".
3. **The title is the message.** The body adds only what the title
   cannot: which machine, which path, one consequence. If the title says
   it all, there is no body.
4. **Never explain the program's reasoning.** The user needs the choice,
   not why kakel has to offer it.
5. **Buttons are one verb**, from a small fixed set: `OK` `Add` `Cancel`
   `Close` `Retry` `Wait` `Save` `Create` `Delete` `Remove` `Replace`
   `Skip` `Open` `Run` `Connect` `Generate` `Show` `Type` `Turn On`
   `Turn Off` `Allow` `Refuse` `Copy` `Stop` `Join` `Leave` `Use Here`
   `Follow` `Choose`. The guest's `Follow <host>` is an agreed
   exception: it names whom it follows. So is its `Arrange like <host>`,
   which puts the host's arrangement of the panes back. So is `Open in
   Browser`, on the page that says the host runs another version of
   kakel, and so are the guest page's `Open in kakel`, and `Join Here`,
   which joins in the page after the link was handed to kakel.
   No pronouns: never `Make it`, `Close it`, `Keep them`, `Leave it`.
   And never a button that renames itself to say what the next press does: that is
   rule 9. Use a tick box.
6. **`Cancel` cancels what the dialog is about. `Close` dismisses a
   dialog and leaves things running.** The same meaning everywhere.
7. **Errors are two or three words, sentence case, no full stop:**
   `Invalid passphrase`, `Enter a command`.
8. **Placeholders are a format or the word `Optional`.** Never a
   sentence, never "what to call it".
9. **If a sentence exists to excuse a behaviour, change the behaviour.**
   Retry limits, fields that are silently ignored and buttons that rename
   themselves are bugs wearing an explanation.
10. **A warning earns its place only where the action exposes something
    or cannot be undone**, and then it is one sentence stating the
    consequence.

## Vocabulary

| Was | Is |
|---|---|
| went, goes, gone | lost, closed, stopped, not found |
| give up | cancel |
| let go of | disconnect from |
| forget / forgotten | remove |
| remember / kept | save / saved |
| make | create |
| reread | reload |
| chord | shortcut |
| picture | image |
| things | items |
| hand-over | share |
| serve a window, serving | Everything, turned on or off |
| a kakel window (another machine's) | another kakel, a kakel on \<machine\> |
| take (a menu line) | choose |
| through (a server) | jump host |
| forget (a person) | remove |
| send away, put out | disconnect |
| this machine (the computer kakel runs on) | this computer |
| Remote access (the share of this whole kakel) | Everything |
| Share Panes, Agent Share, Share with an Agent | Share with Agent |
| Only watch | Watch |
| Size for | Size set by |
| Not a port, Not a proxy | Invalid port, Invalid proxy |
| Not a relay's URL | Invalid relay URL |
| network relay, the network's relays (where your computers meet) | hub, hubs |
| the hub or the relay, relays and hubs | the hub, hubs |
| A share needs a name | Enter a name |
| Take it off the list / favourites | Remove, Remove from favourites |

"Keys" means SSH keys throughout, and the keyboard kind is "shortcuts".

A **window** is only ever a window on the screen. In what the program
shows, kakel is lower case everywhere, at the start of a sentence and in
a title too.

The computer kakel runs on is **this computer**, never "this machine":
it is the heading in the Machines pane, and a field that can reach
through it offers it by that name. A *machine* is a server or another
kakel. A machine's own page heads its folders *This machine*: there it
means the machine the page is about.

### Hub and relay

Two servers, two words, never mixed.

- The **hub** is where your computers and phones meet. It takes one UDP port:
  kakels come in over QUIC, phones over WireGuard, and an older hub takes
  TCP too. It runs inside kakel (*This computer is the hub*), or on a
  server as `kakel -serve -hub`. The older `kakel -relay -network-listen`
  is **an older hub**, which takes TCP too. Everything of your network
  says hub: Settings › Network lists **Every hub, in order**, with *Add a hub…*, *Remove
  the hub at \<where\>?* and *Replace the certificate of the hub at \<where\>?*; a
  card says *Can't reach the hub*; a phone gets one code *for each hub*;
  the Window Log says *sync with the hub at \<where\>…*. Never "relay",
  "network relay" or "the hub or the relay" for it.
- The **relay** is the web server that brings a window to a browser, over
  HTTPS: share links, the web client, and shares for other people. It
  runs as `kakel -relay -domain relay.example.com`. It is listed in the
  Sharing pane under *Set up › Relays*, added with *Add a relay…*. Never
  "hub" for it.

One server can be both, *a hub and a relay*. The Sharing pane's
Relays page says what a relay is: *A relay is a web server that runs
kakel -relay. Links, shares, and kakels you reach with a code all go
through one.* In a network, and only there, it adds: *Your own computers and
phones in your network meet at its hub, not at a relay.* A link picked with no relay, in a
network, says *A link needs a relay: your hub is for your own computers and
phones, and a browser can't reach it.*

Code keeps its names (`network.Relay`, `NetRelay`, `-network-listen`):
only what a person reads changes.

### Sharing

Every way into this kakel is a **share**, and they are all set up in
the **Sharing pane** (Share › Sharing). Its list says **Shares**,
**People** and **Set up**, and **Stop all sharing** turns everything off.

- **Everything** gives another kakel, with an allowed key, this whole
  kakel: the panes of every window, shells, files and tunnels, also with
  no window open. It is turned on and off. In the Sharing pane it is the
  share named *Everything*, from `settings.EverythingName`, and its chip
  says *Everything*. The other end is **another kakel**, or *a kakel on
  \<machine\>*, and one saved in the server list a *saved kakel*.
- A **saved share** has a name the user gives it. Its page has four
  steps: *Where they reach it*, *Who may come in*, *What they get* and
  *What they may do*. They reach it through *A relay* or on *A port
  here*. Who may come in: *People you know*, *One-time links*, *A code*,
  and *Ask me each time*. What they get: *Everything* or *Pick*. What
  they may do in terminals: *Watch* or *Type*. Then *Size set by*, *Them*
  or *Me*, and *Keep while away*.
- **Share with Agent** is a share an AI agent reaches, on this computer
  or on one of *Your other computers*, ticked on its page: the command,
  the chip, the first agent share's row and the Pane menu line of a
  joined share's pane all say it, from `settings.AgentName`. Each agent
  share is named after its panes, as other shares are: Agent: "make test" and 1 more, or Agent before a
  pane is picked.
- A **shared window** is a saved share of one window, made with
  *Share This Window…* and ended with *Stop Sharing Window*. It is a
  share like any other, with its own row under Shares.

A **person** is a kakel known by its public key. **People** lists them.
A person is *added*, *let into* a share, let into *Everything* or not,
and *removed* with *Remove Person…*. As the host allows someone,
*Remember them for this share* adds their key to that share alone.

Somebody in a share is **disconnected**: *Disconnect* on their row, and
*Disconnect All* on Everything. A share is *turned on* and *off*, and
*removed* with *Remove Share…*.

The **relay list** is one list, under *Set up › Relays*. Every relay
field picks from it, and ends in *Add a relay…*. A relay whose URL
cannot be read is named *Unreadable relay URL* wherever a relay is
named. The star's tooltip says *Use for new shares*, and *Default for
new shares* once it is lit.

A **guest** is somebody who opened a link and joins with it, and **the
host** is who shares. The host *allows* or *refuses* a guest. A guest
*can type*, or *can only watch*, and the choice says *Type* or *Watch*.
A guest *joins*, *leaves* or *is disconnected*. A guest *follows* the
host, or is *in* a pane of its own. A share's terminals have their
*Size set by* *Them* or *Me*, and a pane *sized for* a guest's page says
so. A share gives **folders**, each with *Look* or *Change*; a pane the
guest may not see is *Not shared*.

A share joined in kakel, by its link, is a card in the Machines pane, under
**Shared with you**, named for the host: *Anna's share*. Its line says
*through \<relay host\>*. Its tags say what the guest may do: *Can
type* or *Watch only*, *Files: look* or *Files: change*, and *Size: you*
or *Size: \<host\>*. *Arrange like \<host\>* puts its panes as the
host has them, and *Close Pane* closes one here alone: *\<host\> keeps
it*. *Leave \<host\>'s Share* ends it. The launcher and the palette
join one with *Join Share*.

### Secrets kept on this computer only

A secret the user keeps out of the synced secrets is **kept on this computer
only**, and its row's *Where* says *On this computer only*. A line under the
secrets' header says what is wrong with their file, in these words alone, and
the Window Log has the rest, with the path:

- *Can't read the secrets kept on this computer only: see the Window Log*
- *Can't open the secrets kept on this computer only: they were saved with
  other secrets*, for a file of secrets created anew.
- *2 secrets kept on this computer only are missing: their file,
  secrets-here.json, was not found*, with **OK**, which stops it being said.
- *The secrets kept on this computer only that can't be opened were moved to
  secrets-here.json.unreadable-…*, with **OK**.
- *The file of the secrets kept on this computer only was deleted at 15:04, and
  saved again*, with **OK**. It goes when the secrets lock.

An import that leaves some out says *2 secrets kept on this computer only left
out: the secrets kept on this computer only can't be read. Import the file
again once they can*. A settling that holds records back says *1 waits until
the secrets kept on this computer only can be read*.

### Synced passwords, notes and SSH keys

The passwords, notes and SSH keys in Secrets are **synced**, or **kept the same**, on the
user's laptops and desktops; never "shared", which is for windows and
machines. The switch is *Keep passwords, notes and SSH keys the same on my laptops and
desktops*, in Secrets and in Settings › Network under **Passwords, notes and SSH keys**.
A computer that has them **gives** them to one that **asks**: *Give
robin-laptop your secrets?*, with **Allow** and **Refuse**, Refuse the default.
It is **let in** then. A server **can't read them**. The lines under the switch
say *The same on robin-laptop. Checked today at 14:02.*, *Waiting for your yes
on robin-desktop. Its secrets must be unlocked.*, *robin-desktop refused. Turn
this on to ask again.*, *Can't reach robin-laptop now…* and *Locked. Unlock to
get what changed on robin-laptop.*

An item with two different contents is **kept twice**, the second named after
its computer: *GitHub (robin-laptop)*. A removed item is under **Recently
deleted** for 30 days, and **Put Back** brings it back; *removed for good* is
when it goes from there. An item taken out of the sync is **kept on this
computer only** (above), and **Sync with my laptops and desktops** lets it sync
again. A password from another computer is **used here for the first time**
only after *Use the password nas on this computer?*. After a removal, the
passwords to change are **ticked off**.

An **SSH key** in Secrets is its key file and its passphrase, kept as one:
**Add SSH Key**, **Save as File…**, and Edit for a new passphrase. What Copy,
Type and Show give is its passphrase, and they say so: *Passphrase of id_work
copied*. A key with none says *id_work has no passphrase*, and copies nothing.
A key kakel doesn't sign with **doesn't sign in here**, and its Edit says what
puts that right, in plain ink, as Edit itself doesn't. A key added twice is *in
your secrets already, as id_work*.

What an item had is its **earlier values**, under **History** in its ⋯ menu:
never "versions" or "old passwords". Each has **Show**, **Hide**, **Copy** and
**Put Back**; *History of GitHub* is the page's title. **Forget History…**
**forgets** them, asking *Forget the history of GitHub?*; never "delete" or
"clear". The tick as an item kept here syncs again is *Send its earlier values
too*. A row says what changed as *Password changed*, *Name and notes changed,
was named Work mail*, *User changed, was for robin*: the field, and what it
was where that is a name, a user or a kind. An SSH key's new passphrase is
*Passphrase changed*, as the key is the same; another key is *Key and
passphrase changed*. Where what changed isn't known, the row says nothing,
never a guess. Asking, one is *Its earlier value
goes*, more *Its 3 earlier values go*.

A secrets file that another kakel holds is **busy**: *Your secrets are busy in
another kakel. Try again in a moment.* It never says "on this computer": on a
shared folder that kakel can be on another.

### Your network

Your computers together are **your network**, named by the user, as
*Home*. Each is **a kakel of your network**, with a card under **Your
computers**. A kakel *joins* with an **invite** and is *let in*; it is
*removed* with *Remove from network…*. The network meets at its **hub**,
listed in the Sharing pane as *\<network name\> (your computers only)*,
never offered for links. A machine is *shared with your
computers* or *kept on this computer only*, or *shown to your computers* by the
one kakel that reaches it. A kakel saved before the network **moves to
its card**: the question is *Move these kakels into your network?*, a
line says *Move \<name\> to its card*, and its buttons are *Move
Ticked* and *Not Now*, as the share offer's *Share Ticked*. A portable
copy is called *\<computer\> (portable)*.

A computer that joins shows **four words**, and the one that lets it in asks
*Let \<name\> in?* with three sets of them, and *None of these*. Both say *All four
must match*. We say *pick*
the words, *let in* and *not let in*, never "approve", "verify", "confirm" or
"safety number". It *waits to be let in*. Only with an older kakel do both show a
**device key**, with *Let It In* and *Refuse*. A computer in between the two is
*somebody in between*, never "man in the middle" or "attack". A join that gets no
answer says *\<network name\> didn't answer*, then why, and what to do. One whose
time is up says *The invite ran out*.

An **invite** is one link, `kakel://network?…`, shown also as a QR code
and as **one line** of text; each lets one kakel in. The launcher's line
for a pasted invite is *Join \<network name\>*, or *Join Network* when
the invite names none, noted *through \<hub host\>*. A spent invite
says which: *used already* or *closed by the kakel that made it*. The
network's hubs are under **Every hub, in order** in Settings › Network, added with *Add
a hub…*; each row has *Replace certificate…* and *Remove*. A kakel's
own keys are replaced with *Replace this kakel's keys…*. A network is
**home** (*This network is home*, under *Direct at home*), and a
connection is *direct* or through the hub's name.

The keys sections are named for what they give: *Lend your keys*, with
*Off*, *Ask each time* and *Without asking*; *Carry keys to your
computers*, with a tick *Carry \<key\> to \<kakel\>*. The lend question is
*Lend your key to \<kakel\>?*, with *Allow*, *Allow anywhere for 10
minutes* and *Refuse*. A kakel card's ⋯ menu has the tick *Forward
agent*. A program is *shared* (*Share*, *Stop sharing*) and *turned on*
on another kakel, with *Open at start*.

A **layout** is one window saved to open again: its splits, tabs and the
recipe of each pane. It is never a "saved window", nor a "workspace" or
"session". A layout is saved, opened, renamed, removed,
and opens at start; a name another layout has *replaces* it. What it
does not keep is *left out*.

Every place your computers meet is a **hub**, whether it takes them over
UDP, TCP or both (see *Hub and relay*). Its row has *Let kakels in over UDP*, *Stop using TCP…* and *Use TCP
again…* on its row, *The hub's new address* with *Connect* when it
can't be reached. When no answer comes over UDP, kakel can't tell why,
so it says so: *No answer over UDP: the hub is off, its port is not
forwarded to it, or this network blocks UDP. kakel can't tell which
from here.* A hub with no TCP is named by where it is: *\<host\>, UDP
port \<port\>*, or *UDP port \<port\> at home*. Its row says *can take
your computers over UDP port \<port\> · not in the network yet*, then
*your computers come in over UDP port \<port\>*, with *, and TCP* while it
has TCP too. A kakel reached through a hub says *via
the hub* on its card, and one through a hub with a public name *via
\<host\>*. Every sentence that names a hub, on screen, in a
notice or in the Window Log (*The hub at \<where\> holds back…*,
*sync with the hub at \<where\>…*), names it by where it is, as above;
one the roster no longer lists is *the hub*. Add a phone calls it by its
name in the network, as *home*.

While no hub can be reached, a kakel's card says *Can't reach the
hub, last seen 18:40*, or *not seen yet* in the place of the time; with
several, *Can't reach the hubs*. The foot of Machines says *The hub can't
be reached: working from this kakel's copy*. Two kakels of one name are told
apart in the news of the network: *robin-laptop (key SHA256:…)*.

**Create a network** goes through steps: **Name**, **Hub**, **Router**,
**Address**, **Passphrase**, **Share** and **Recovery**, then a page titled
*\<network\> is ready*, or *is created* while its hub is off or blocked. Their
words are for somebody who knows nothing of networks: a *port* is *a numbered
door*, *the address your router shows for the internet* is never called a WAN
address, and *your home's name on the internet* never DDNS, though each is named
once as *often called …*, for the user to look for on the router's page. A
computer is a *computer* there, not a kakel, and **Add a computer…** adds one.

A network that can't be read is *kakel can't open your network*, with its reason,
**Try again** and **Set aside…**, and never a page that offers another one. To *set
aside* is to move a network's folder, and its hub's, out of the way: nothing is
deleted, so it is never *remove*, *reset* or *forget*. The page always says both what
to do when the keyring may be locked and when the keys are gone for good. A recovery
that was signed and can't go on is *A recovery that you signed waits on this
computer*, with the same two buttons.

The step Hub asks *Where do your computers meet?*: **This computer**, **Another
computer of mine** or **Later**. Away from home is **from outside**: *Works at
home only*, with **Set up away from home…**, *Nobody has come in from outside
yet*, with *It didn't work*, and *Reached from outside: \<computer\>, today at
14:02*, or *Reached from outside over IPv6 only: …*, which is no proof of the port
forward. **Change router and address…** goes through those two steps again, however
the hub stands. Never *works* before somebody came in: kakel *can't test the port forward
from inside the network the hub is on*: at the office too, not only at home. Windows is named only on Windows.

The hub can run in the desktop's own kakel.
On the network's page its section is **This computer's hub**, with the switch *This
computer is the hub*, its line *Runs on UDP port \<port\>…* or *Off…*,
what keeps the others out (a port in use, the firewall: on Windows, a
No given earlier, or the network the router forwards to called Public,
named as *Windows calls the network “\<name\>” on \<connection\>
Public…*, said only when no rule lets kakel in on Public), *Keep this
computer awake*, and, folded under *When a network blocks UDP*, *Also
listen on TCP*. Turning it off asks *Stop the hub?*, with *Stop*. Exit on
the hub says first: *This computer is \<network\>'s hub. While kakel is
closed, your computers can't reach each other from different places.*
The tray goes on with the hub, and says so once: *kakel stays in the
tray*. With no tray, or the tray off, the section says *Closing kakel's
last window asks whether to stop the hub*, and closing it asks Exit's
question. The line under it says the router *must forward* the port
until a kakel over QUIC, let in, or a phone has come in from out on the
internet over IPv4, and not from the hub's own network; then it
*forwards*. A connection over TCP or IPv6 never counts: neither says
anything of the forwarded UDP port. On another computer the line under the
network's name calls it *the hub at \<where\>*.

A hub can run on a server too, as `kakel -serve -hub`. What it prints is
the **hub's line**, the one that starts `kakelhub1.`: *paste this one
line into kakel on a laptop or desktop*, which *claims* the hub and
*makes this kakel one of yours*. The line *stays good until it is used*;
`kakel -hub-claim` *prints it again*. The list **Every hub, in order** has **Add a
hub…**, whose field takes *The hub's line, kakelhub1.…, or its
host:port*; a hub run with `kakel -relay -network-listen` takes its
address, the *Fingerprint the hub printed* and the *Claim token the hub
printed*; a line pasted folds the fingerprint and the token away.
kakel asks first, *Add this hub?* or *Create the network on this hub?*,
and shows where the hub is and the **device key** of the kakel that runs
it, which the server printed with the line. Added, it says *Added the
hub at \<where\>*. A line used before: *this hub was claimed already*.
One with no address: *start it with -hub-name*. A hub's line is never
shown in a notice or the Window Log: an error says it is *cut short or
changed*, and never a piece of it.

The hub can change computers. On the other laptops and desktops the
section **The hub** says *\<name\> is the hub*, or *…, and can't be reached
now*. While it answers there is **Move the hub here…**, and its question
*Move the hub here?*, with *Move it here*. While it doesn't there is
**Make this computer the hub**: the new one *takes the old one's place*.
We never say "take over", "promote", "migrate" or "fail over". Its page
says *Heard from:* and *Not heard from:*, and asks for *Your recovery
sheet, or its code*. **I don't have the sheet** asks *Go on without the
recovery sheet?*, with *Go on without it*. After it comes *Your new
recovery sheet*, with *Copy* and *I have it on paper*. The paper is the
**recovery sheet**, and the code on it the **recovery code**. A code
that was used is *used up*.

The sheet's lines are *Network*, *Hub address*, *UDP port*, *Door key* and
*Recovery code*, and for a hub run with `kakel -relay -network-listen`
*Hub over TCP* and *Hub fingerprint*. A sheet from an older kakel says *Relay*
and *Relay fingerprint* there, and still reads. Under them
stand *Copy*, *Save as a file…*, *Save a backup…* and the tick *I have it on
paper*. The section on the network's page is **Recovery sheet**. A sheet is
*old* when something on it has changed, with what: *Your recovery sheet is
old: the hub's address has changed.* **Make a new sheet…** shows one with the
same code, and *Not now* puts it away. A sheet with another code was
*replaced*. A **backup file** is *saved* and *opened*, never "exported",
"restored" or "imported": *What came later isn't in it.*

**Recover a network** takes the sheet, or a backup file with its code. We say
that every laptop and desktop is *lost*, and speak of the computers that are
*left*. They *come*, and each *hands over its copy*: never "sync", "seed" or
"replica". *Nobody has come yet.* is the start. Its question is *Who stays in
\<network\>?*, with **Recover the network**, and then *\<network\> is
recovered*. We never say "disaster recovery", "bootstrap" or "vouch".

A hub nobody vouched for is asked about, with *Yes, I did* and *No*. The
title is short, as a long one is cut: *A new hub for \<network\>?*,
*Another hub for \<network\>?*, *A hub of \<network\> changed* or *Take a
hub off \<network\>?* The text says it in full: *\<name\> says it is
\<network\>'s new hub. Did you do this?*, or *\<name\> is to be reached at
\<where\> as a hub of \<network\>.*, or *Something else is to be said of
\<name\> as a hub of \<network\>, as its key for phones.* A network's name keeps its own letters,
also first in a sentence.
After a No the page says so, with *It was me after all*. On a server
`kakel -network-accept-hub` asks the same, and takes *yes* or *no*. The
new hub says *This computer is \<network\>'s hub now*, the others
*\<name\> is \<network\>'s hub now*, and the old one, which **stands
down**, *This computer is no longer \<network\>'s hub*.

Every change of the hubs is a notice on the other computers, with who
signed it: *\<name\> is a hub of \<network\> too now*, *\<name\> is no
longer a hub of \<network\>*, *\<name\> has a new certificate for its
hub*, *\<name\> is reached another way as \<network\>'s hub*, *\<name\>
replaced its keys*, and *Signed by \<name\>.* or *Signed with the recovery sheet.* A
computer's name keeps its own letters, also first in a sentence.
**Remove** on a hub's row asks *Remove \<name\> as a hub?* Nobody's yes
to that: *\<name\> is to be no hub of \<network\> any more. Did you do
this?* One that doesn't answer asks for the **Recovery sheet**.

The recovery sheet *signs a list*: every computer, hub and phone, each with a
tick. *After this, your network is exactly this list. Ticked stays, and the
rest is removed: untick what isn't yours.* Its headings are *Look at these
first*, *Also in the network* and *Not in the network now*. A row is
*\<name\>, laptop or desktop*, *\<name\>, server*, *The hub on \<name\>*,
*\<name\>, a phone* or *An unknown admin key*. Under it stands who: *Let in by
\<name\>*, *Removed by \<name\>*, and when only if it is known: *at 18:40*, *on
2 January 18:40*, or *on 2 January 2025* for another year. Then what to do:
*Tick to put it back*, or *It needs a new invite to come back.* A computer
whose name nobody knows is *kakel \<eight letters of its ID\>* everywhere.
What came while the list was read: *\<name\> was let in while you were
looking. Invite it again.*

Removing with the admin key lists who came in through it: *\<name\> let these
into \<network\>. They stay, unless you tick them.* Each is *Remove \<name\>
too*. *Somebody may be working against this* is said only when others changed
the network first, and never of a hub that just doesn't answer.

When the network has another port or key for phones than the hub runs with,
its computer says *The network is wrong about the hub here* if it can't put it
right yet, and *What the network says of the hub here is right again* once it
did.

Two computers that each changed the network without knowing of the other
are on two **sides**: *\<network\> went two ways*. The sheet *settles it*,
with **Keep this computer's side**, and then *\<network\> is one again*.
Before it signs, the list is shown: *Who stays in \<network\>?*, with *Settle
it*.
We never say "fork", "split" or "conflict".

### Phones

A **phone** is in your network by its key alone, with no kakel on it. It
is never a kakel, nor a "device" or a "member". It is *added*, *renamed*,
*given a new key* and *removed*. Each hub that runs WireGuard is one
**tunnel** on the phone, with one code. The hub and its tunnel have the
same name: the first part of the hub's host, as *home* for
`home.example.net`, or the whole host where two would be alike. The
network's own name is never used for either, as hubs never learn it.

A **phone address** is an address and port in the tunnel, as
`10.98.99.2:3773`, that leads to one port a kakel offers. The service
keeps its own port, so several ports share one address. Only 443 and 53
move, to 8443 and 5353. An address is **carried by** the hubs ticked for
it: *\<hub\> carries \<port\>*, never "routes" or "forwards". The
**start page** is the hub's page at `http://10.98.99.1`, which lists
what the phone can open. **Names** are the addresses' names, as
`t3.desktop.kakel`.

The sentences below are the ones on screen. \<hub\> is a hub's name,
\<phone\> a phone's, \<kakel\> a kakel's, \<port\> an offered port's and
\<network\> the network's. \<why\> is an error in words. A name is shown
as it is. Only at the start of a sentence does it get a capital, as
\<Hub\> says: *Home answers*, but *From this Wi-Fi, home's tunnel*.

**Settings › Network › Every hub, in order**, under a hub:

- *runs WireGuard · not in the network yet*, with *Add to the network*
  (*Let phones use this hub, with the WireGuard app*)
- *WireGuard for phones, on UDP \<number\>*
- *its WireGuard key is not the one the network has for it, so no phone
  gets in by it*, with *This hub's WireGuard key changed…* (*Put the key
  the hub has now in the network*)
- The question *Where do phones reach \<hub\>?*: *The hub's address,
  \<host\>, is private: a phone on mobile data can't reach it. Give a
  public name or address that leads to it.* For a hub with no public
  name it starts *The hub is at \<where\>, with no public name*.
  Field: *Public name or address*. Button: *Add to the network*.
- *Adding \<hub\>'s WireGuard to the network…*, then *\<Hub\>'s
  WireGuard is in the network*: *Phones can use this hub now. Add one
  under Phones.* Or *Couldn't add the hub's WireGuard to the network*.
- The question *Use \<hub\>'s new WireGuard key?*: *It runs WireGuard
  with another key than the network has for it, so no phone gets in by it.
  That is so after its folder was lost or replaced. If you didn't change
  anything on it, find out why first: whoever holds the new key reads what
  phones send through it.* Then *With the new key in the network, each
  phone needs its \<hub\> code again: \<phones\>. Their other tunnels
  work on.* or *With the new key in the network, phones you add can use
  it.* Button: *Use the new key*. A phone in the list is followed by
  *(codes on this kakel)*, *(codes on \<kakel\>)* or *(codes lost: give it
  a new key)*.
- *Putting \<hub\>'s new WireGuard key in the network…*, then
  *\<Hub\>'s new WireGuard key is in the network*: *Phones can use
  \<hub\> again.* or *Each phone needs its \<hub\> code again:
  \<phones\>. Choose Show the codes again… from its menu under Phones.*
  Trouble: *Couldn't change \<hub\>'s WireGuard key* and *Not every
  hub has \<hub\>'s new key yet*.

**Settings › Network › Phones**:

- *No phone is in your network yet.* *A phone gets into
  your network with the WireGuard app. It opens the programs you picked,
  and kakel in its browser on the computers it may use.*
- *Each phone has a key of its own, and you can remove it here. All
  your phones can open the same programs: those under What your phones can
  open below.*
- On a server: *A laptop or desktop in the network adds phones. This
  computer only lists them.*
- A phone's line: *through \<hub\> · handshake 40 s ago* while
  connected, *\<hub\> · 3 h ago* after, else *never
  connected*, *hasn't used its new key yet*, *waiting for \<hub\> to say
  when it connected* or *waiting for the hubs to say when it connected*.
  Its tooltip is *From \<address\>*, and its dot is *connected* or *not
  connected* to a screen reader.
  On a server: *Its key is in this kakel's secrets*, *Its key is in
  \<kakel\>'s secrets* or *A phone in your network*.
  On a laptop or desktop the line starts with what the phone may use, as
  the plan draws it: *all your computers · via \<hub\> · 2 min ago*,
  *laptop and nas · via \<hub\> · 3 h ago*, *programs only · …*, and
  before it came in *all your computers · never connected*.
- A phone's note: *codes lost: give it a new key*; *Its name hasn't
  reached this kakel yet*; *Adding it was cut short. kakel takes it off
  again once every hub answers and your secrets are unlocked.* Where the
  key is kept here it ends *…are unlocked, unless you choose Show the codes
  again… first*. A phone
  whose name is unknown is *phone \<start of its ID\>*. For kakel on the
  phone, in this order: *Locked after too many wrong PINs. Choose Unlock
  from its menu to let it try again* (trouble); *kakel isn't paired with
  its browser yet. Choose Show the codes again… from its menu to pair it,
  or Remove from network…* (trouble); *Its WireGuard code doesn't lead to
  kakel through \<hubs\> yet. Choose What it can use… from its menu to
  show it again* (trouble); *kakel on \<computers\> is too old to be used
  from the phone: update it there.*
- Its ⋯ menu (*More for \<phone\>*): *What it can use…*, *Rename…*,
  *Show the codes again…*, *Give it a new key…*, *Unlock* while it is
  locked, and *Remove from network…*. Where the codes can't
  be shown, that row says why: *\<phone\>'s codes are lost* or *\<phone\>'s
  codes are on \<kakel\>*.
- *Add a phone…* opens the steps below.
- The Window Log's line as a phone comes in through another hub, or from
  another address, than last: *the phone \<phone\> came in through \<hub\>
  from \<address\> at 14:02:10, then through \<hub\> from \<address\> at
  14:03:05*. With the date where it wasn't today: *on 16 Dec 2026 at
  14:02:10*. It says where the phone was, and no more: a move is ordinary.

**kakel on the phone** (review/phone-kakel-plan.md). The phone acts as
the user: the words never call a tick a wall.

- The step *Computers*, first of Add a phone: *Which computers may this
  phone use?* *The phone can open terminals and files on them, with all
  the rights you have there.* Cards: *All my computers* / *Also ones you
  add later.*; *Only these* / *The ones you tick below.*; *None* / *The
  phone opens only the programs you pick below.* Under Only these: *The
  phone acts as you. From a computer it may use, it reaches your other
  computers as you can there, by SSH or otherwise: a tick picks what kakel
  opens on the phone.*, then a tick for each computer, *\<name\> · this
  computer* for this one, and under a computer too old *kakel there is too
  old to be used from the phone: update it there.* Under All my computers,
  where some are too old: *kakel on \<computers\> is too old to be used
  from the phone: update it there.* Trouble: *Tick a computer under Only
  these, or choose None.*
- *PIN on the phone*, the tick *Ask for a PIN when kakel is opened on the
  phone* / *So somebody who picks up the unlocked phone can't use your
  computers.* Hidden with None.
- The fold *Other programs, such as T3 Code*, open with None: *Other
  programs are the same for all your phones.*, then the programs as below.
  The field is *Port number of another program on this computer*, with
  *A port number, as 8080*; a name typed there is refused as *"\<text\>" is
  a name: this field takes a program's port number, as 8080. The phone's
  name comes on the next step*. Where the programs were asked before: *Other
  programs are the same for all your phones. They open \<programs\>. Change
  them in Settings › Network under What your phones can open.* or *…They
  open none yet: add one in Settings › Network under What your phones can
  open.*
- The last step is *kakel on the phone* where the phone uses a computer,
  else *Start page* as before. *Now scan this with the phone's camera, not
  with WireGuard.* Beside the code: *It opens kakel in the phone's
  browser.*; *The phone asks there for a new PIN, twice.*, *The phone asks
  for a PIN there, twice.*, once a browser chose it *The PIN is chosen. Any
  other browser on this phone uses the same one.*, or *It asks for no PIN: you
  turned that off.*;
  **Then add the page to the phone's home screen, and open kakel from there
  from now on.**; *iPhone: tap Share, then Add to Home Screen.*; *Android:
  tap ⋮, then Add to Home screen.* Each browser paired grows in: *\<browser\>
  on \<phone\> paired at 14:05*. *Four browsers paired, the most at one
  time. Show the codes again… pairs more.* Trouble: *Couldn't pair the
  browser: \<why\>.* Under it: *kakel opens on the phone only while
  WireGuard is on and \<hub\> is on. If the page doesn't load, open the
  WireGuard app and turn \<hub\> on.*: the tunnel is named after the hub.
  The hub's code step leaves out *The phone has no program to open through
  \<hub\> yet.* for a phone that opens kakel. The browser is refused with
  `failed` where the computer couldn't save it (serve.PhoneFailed), for the
  page to say so and to try again.
- Where the phone has codes for more hubs that show kakel: *This code is for
  \<hub\>: open kakel with the \<hub\> tunnel on. Through \<hubs\>, kakel
  can't open on this phone yet.*
- What keeps it from pairing, said before the scan: *Your hub doesn't show
  kakel on your phones yet. Tick it below if it runs on a computer you own.
  Whoever runs it could use your computers through your phones.* (or *No hub
  shows kakel on your phones yet. Tick one below that runs on a computer you
  own. …*), with the hubs'
  ticks; *\<phone\> may not use this computer, so its browser can't pair
  here. Pair it from a laptop or desktop it may use: open Settings › Network
  there, find \<phone\> under Phones, and choose ⋯ › Show the codes
  again….*; *\<phone\>'s WireGuard code is from before \<hub\> showed
  kakel. Show it again, and scan it with WireGuard first.* with the button
  *Show*; *\<Hub\> can't reach this computer now, so kakel won't open on the
  phone until it can. Check that this computer is online.*; *Everything is
  off on this computer, so kakel won't open on the phone. Turn it on in
  Settings › Everything.* Where kakel ticked a hub as the phone was added,
  or as What it can use… gave it computers: *Your phones reach kakel through
  \<hub\>. You can change that in Settings › Network, under Phones reach
  kakel through.*
- Window Log: *shows the code that pairs \<phone\>'s browser, through
  \<hub\>*; *paired \<browser\> on \<phone\>, through the hub at
  \<address\>*; *couldn't pair \<browser\> on \<phone\>: \<why\>*;
  *\<Hub\> shows kakel on your phones now, ticked as the first phone that
  opens kakel was added*, or *…ticked as \<phone\> was given computers to
  use*; closed with no browser paired: *\<phone\> is in
  the network, and no browser of it is paired with kakel yet: choose Show
  the codes again… from its menu to pair one, or Remove from network…*.
  Never a secret or a PIN.
- *What it can use…*, the page *What \<phone\> can use*: the step
  Computers, *Which computers may \<phone\> use?*, None says *The phone
  opens only the programs your phones open.*, and *Save*. Where its code
  lacks a hub's address: *\<phone\>'s WireGuard code doesn't lead to kakel
  through \<hubs\> yet. Saving shows its codes again, to scan.* Busy:
  *Saving what \<phone\> can use…*; trouble *Couldn't change what \<phone\>
  can use*, and *A newer kakel wrote what \<phone\> may use. Update kakel
  here to change it.* Window Log: *\<phone\> may use \<what\> now*.
- *Unlock*: busy *Unlocking \<phone\>…*, trouble *Couldn't unlock
  \<phone\>*, Window Log *unlocked \<phone\>: its PIN may be tried again*.
- **Phones reach kakel through**, under the phones: *Your phones reach your
  computers through these. Whoever runs one could use your computers
  through your phones, so tick only computers you own, not a rented
  server.* A tick for each hub. Unticked, it says why: one kakel can't take
  for the user's own, never ticked, *kakel can't tell if this is your own
  computer. Leave it unticked if you rent it.*; one unticked
  before *Unticked, here or on another of your laptops and desktops.*

**Add a phone**, what it opens. Asked first while the phones can open
nothing, as the step *Programs*. The word *port* is explained where it is
asked for, and the page says it isn't the router's:

- *What should the phone be able to open?* *The phone gets into your
  network by itself. It can then open the programs that you pick here: web
  pages that run on your computers, and SSH with an SSH app.* A tick for
  each program shared, *\<program\> on \<computer\>*, with *At
  \<address\> there* under it, for SSH with *The phone needs an SSH app for
  it.* With nothing picked: *With nothing picked, the phone still gets into
  your network. It has nothing to open there until you add a program, in
  Settings › Network under What your phones can open.*
- *Another program on this computer*, field *The program's port number, as
  8080*. Under it: *Each program that others can reach has a port, a number:
  often 22 for SSH, and 8080 or 3000 for a web page. This isn't the port you
  opened in your router. Your other computers and all your phones can open
  the program too.* It is shared as *Port \<number\>*, with *Sharing port
  \<number\> with your computers…* The port of this computer's SSH is
  shared as *SSH*, once it answers: *Looking for this computer's SSH
  server…*, with the trouble *Share this computer's SSH* has.
- *The program is on another computer* folds out how to share it there.
- The step with the code is *Code* where there is one hub, and *Code for
  \<hub\>* where there are more; the second code of a hub is *At home*.
- Buttons: *Next* and *Cancel*. The name's step then has *Back*.
- As the phone is added: *Asking every hub…*, *Giving the phone its
  addresses…* Trouble: *\<Kakel\> no longer shares \<port\>: pick
  another*; *Every address for phones is taken*.
- When the phone isn't added after all, what this page offered and gave
  an address goes again: *Taking back what the phone was to open…*
  Trouble: *Couldn't take back yet what the phone was to open, so your
  phones can still open \<port\> at \<address\>: \<why\>. kakel takes it
  back once your hubs answer and your secrets are unlocked*, naming only
  ports still offered, and without *so your phones can still open…* where
  none is; *Couldn't stop offering \<port\>*, with *Take it away under
  Programs this computer shares.*; *Another change of the phone addresses is
  under way: try again once it is made*; *Couldn't note what the phone is
  to open: \<why\>*.
- What somebody uses or changed meanwhile stays, with a line in the Window
  Log alone: *phones still reach \<port\> at \<address\>: the phone it was
  for wasn't added, but another phone was since*, or *…but the address was
  changed since*.
- When kakel can't read its note of what to take back: *Check your phone
  addresses*, with *The note is damaged. kakel can't take back by itself
  what it offered for a phone that wasn't added. Look under What your phones can open
  and Programs this computer shares, and take away what you don't want phones to
  open.*

**Add a phone**, first step:

- *What do you call the phone?* Field: *Name, as pixel*. *Meanwhile kakel
  tries each hub's tunnel, as the phone will use it.*
- Buttons: *Show the code*, *Try again* (*Try every hub's tunnel again*;
  off: *Every hub is fine, or still being tried*) and *Cancel*.
- Of a hub: *Asking \<hub\> whether it runs WireGuard…*; *\<Hub\>
  runs WireGuard. Its key goes in the network before it is tried.*;
  *Adding the hubs' WireGuard keys to the network…*
- *\<Hub\> runs no WireGuard, so the phone can't use it. Start
  it with -wireguard-listen :51820, then try again.*
- *\<Hub\> can't be reached now: \<why\>. A phone, and what it opens,
  can be added once every hub answers.* Of a phone in the network:
  *\<Hub\> can't be reached now: \<why\>. Its code works once it can.*, or
  with no WireGuard of its in the network *\<Hub\> can't be reached now,
  so the phone gets no code for it: \<why\>.*
- *\<Hub\> can't be set up for phones: \<why\>.* One \<why\> is *it has
  the same WireGuard key as \<hub\>. Each hub needs a key of its own:
  remove the file wireguard_key from the folder of the one that was
  copied, and start it again*.
- *\<Hub\>'s WireGuard key is not the one the network has for it, so
  phones can't use it. Close this, and choose This hub's WireGuard key
  changed… under Every hub, in order.*
- *\<Hub\>'s address, \<host\>, is private*, *\<Hub\> is at
  \<where\>, with no public name* (a hub with none, as *UDP port 51820
  at home*), or *\<Hub\>'s public name,
  \<host\>, leads to a private address*, then *: a phone on mobile data
  can't reach it. Give a public name or address that leads to it.* Field:
  *Public name or address, as home.example.net*. Button: *Use it*.
- *Phones reach \<hub\> at \<host\>. To change that, type another name
  or address.* A port typed after it: *The port you typed, \<number\>,
  isn't used: phones use UDP \<number\>, the port the hub listens on.*
- A host refused: *Type \<hub\>'s public name or address, as
  home.example.net.*; *\<host\> is a private name or address too: a phone
  on mobile data can't reach it.*; *\<host\> has no address: check the
  name, and that this computer is online.*; *"\<host\>" isn't a host name
  or address: give it without a port, as home.example.net.*
- From outside: *From outside: trying…*; *\<Hub\> answers on UDP
  \<number\> from outside (\<hub\> tried it).*; *kakel can't check
  from here whether the phone gets in over mobile data. Try that with its
  Wi-Fi off once you are done. The router must forward UDP port
  \<number\>.*; *\<Hub\> can't be reached now, so kakel can't check
  whether the phone gets in over mobile data. Try that with its Wi-Fi off
  once you are done.*; *From outside, \<host\> has no address: check the name.*;
  *kakel couldn't try \<hub\> from outside: \<why\>. Try it on mobile
  data once you are done.*
- *The phone can't get in to \<hub\> from the internet: check the
  router forwards UDP \<number\> to the hub's box.* For every hub but
  the first: *check the server's firewall lets UDP \<number\> in.* Both
  end *Until then it doesn't work on mobile data.*
- Of a hub whose tunnel doesn't answer at its public name from here:
  *…can't be reached. The phone gets a second code, for use at
  home.* With no answer in 10 seconds: *From this Wi-Fi, \<hub\> hasn't
  answered yet. The phone gets a second code, for use at home.* Of a
  hub with no public name: *\<Hub\> has no public name, so
  the phone gets a code for home alone: it reaches \<hub\> on the Wi-Fi
  at home, at \<address\>. Give a public name for a code that works
  anywhere.*, and from here *\<Hub\> answers at \<address\> from this
  Wi-Fi.* or *From this Wi-Fi, \<hub\> can't be reached at \<address\>.
  If this computer is away from home, that is why: the code works on the
  Wi-Fi at home.*
- From here: *From this Wi-Fi: trying…*; *\<Hub\> answers from this
  Wi-Fi.*; *\<Hub\> also answers from this Wi-Fi.*; *From this Wi-Fi,
  \<host\> has no address: check the name.*; *kakel couldn't try \<hub\>
  from this Wi-Fi: \<why\>.*; *From this Wi-Fi, \<hub\> can't be
  reached by its public name*, where outside worked *, as with many
  routers*, and then *On this Wi-Fi the phone will need \<hub\>.*
- A \<why\> of both: *it has too many tests running; try again in a
  minute*.
- While a hub is asked, *Use it* is off: *Wait for the hub to answer*.
- Why *Show the code* is off: *Wait for the hubs to answer*; *Give
  \<hub\>'s public name or address first*; *\<Hub\>'s WireGuard key is
  not in the network yet: try again*; *Wait for kakel to try \<hub\>
  from this Wi-Fi*; *No hub runs WireGuard for the phone yet*.
- *Adding \<phone\> to the network…*, then the first code. Trouble:
  *Couldn't add a phone*, with *Only a laptop or desktop holding the
  network's admin key adds phones.*; *Couldn't add \<phone\>*; *Add a
  phone was closed*.
- Taken back: *Taking \<phone\> off again…* Trouble: *Couldn't take
  \<phone\> off again yet*: *Add a phone was closed while \<phone\> was
  being added.* And where it isn't known to be gone: *It may still be in
  the network. kakel keeps its key, and takes both away once every hub
  answers and your secrets are unlocked.*

**Add a phone**, a hub's code. The steps at the top are *Code*, or
the hubs' names where there are more, and *Start page*:

- A hub's **code at home** is a step of its own after its other code,
  *\<hub\> at home*, or *At home* where no other hub has a code. Its
  tunnel is the other's name with *-at-home*, at most 15 characters, and a
  number where another has that, as *-at-home-2*. It says first: *This
  second code is for when you are at home. Turn it on there, and
  \<tunnel\> when you are out.* With no public name: *\<Hub\>
  has no public name, so this code works on the Wi-Fi at home only.*
- The code, for a screen reader: *The code for \<hub\>'s tunnel*.
- *On the phone, install **WireGuard** from the Play Store or App Store.*
  For the second hub: *Open **WireGuard** on the phone again.* For codes
  shown again: *Open **WireGuard** on the phone. If it has a tunnel called
  **\<tunnel\>**, delete that first.*
- *Tap **+**, then **Scan from QR code**, and scan this.*
- *Name the tunnel **\<tunnel\>**, and turn it on.*
- *Waiting for \<phone\> to reach \<hub\>…*, then *\<phone\> reached
  \<hub\>*, which a screen reader says as it comes, also for a hub
  whose step was left.
- *Only your computers' addresses, 10.98.99.0/24, go through the tunnel. The
  rest of the phone's traffic goes out as before.*
- *This code is \<phone\>'s key: show it to nobody else. The tunnel ends
  at \<hub\>, which can read what the phone sends through it. If
  \<hub\> is a server you rent, think of who else can get into it.*
- *Whoever controls \<hub\> could also open the addresses \<hub\>
  carries as if they were \<phone\>. Today \<hub\> carries: \<port\> on
  \<kakel\>.* Or *Today \<hub\> carries nothing.* With SSH: *SSH stays
  safe: it signs in end to end.* A kakel removed since is *a kakel no
  longer here*.
- With two hubs: *Android runs one VPN at a time: turn one tunnel on,
  and the other goes off. Both tunnels give the phone the same addresses.*
- Buttons: *Next* and *Close* (*The phone stays in the network*).

**Add a phone**, the start page:

- The code, for a screen reader: *The start page's link, as a QR code*.
- *Leave one tunnel turned **on**.* *Scan this with the phone's
  **camera**, and open the link.* *Add the page to the phone's **home
  screen**, to find it again.*
- *The start page lists what the phone can open. Chrome says "Not secure"
  beside its address, as it is plain http: the tunnel under it is
  encrypted as far as the hub.*
- Button: *Done*.

**Show the codes again…** is titled *\<phone\>'s codes*, and after a new
key *\<phone\>'s new codes*. Its first step shows only where a hub has
something to say:

- *Each hub has a code of its own.* Buttons: *Show the codes*, *Try
  again* (*Ask every hub again*; off: *Every hub is fine, or still
  being asked*) and *Close*.
- *Couldn't show \<phone\>'s codes*: *\<phone\>'s key is not in this
  kakel's secrets. Choose Give it a new key… from its menu: its tunnels
  work until then.*
- *Giving every hub \<phone\>…*, for one whose adding was cut short.
- *These codes no longer work*: *\<phone\> was removed from \<network\> on
  another kakel.* or *\<phone\> was given a new key on another kakel, which
  shows its new codes.*
- *\<phone\>'s new codes didn't show*: *Settings was closed. Its tunnels
  are dead until it has them: choose Show the codes again… from its menu
  in Settings › Network › Phones.* For several: *The new codes of
  \<phones\> didn't show*: *Settings was closed. Their tunnels are dead
  until they have them: choose Show the codes again… from each one's menu
  in Settings › Network › Phones.*

**Rename…**: *Rename \<phone\>*, *The name is for your computers. The phone
itself, and its tunnels, stay as they are.* Button: *Rename*. *Renaming
\<phone\>…* Trouble: *Couldn't rename \<phone\>* or *Couldn't rename the
phone*.

**Give it a new key…**: *Give \<phone\> a new key?*

- *Its old key stops working on both hubs at once, and its WireGuard
  tunnels go dead. kakel then shows its new codes, to scan with the phone.
  It keeps its address, and reaches the same services.* With one hub
  *the hub*, with three or more *every hub*. Where another kakel kept
  the key: *From then on this kakel keeps its key, and shows its codes.*
  Button: *Give it a new key*.
- *Giving \<phone\> a new key…*
- *Couldn't give \<phone\> a new key*: *\<why\>. Its old key still works.*
  or *\<why\>. Nothing was changed: its old key still works.*
- *Not known yet whether \<phone\> has a new key*: *\<why\>. kakel keeps
  the new key in your secrets until every hub says whether it has it.*
  No \<why\> at all is *The hub gave no answer*.
- *Gave \<phone\> a new key, with trouble*
- *\<phone\>'s old key still works on a hub*: *\<hub\>, the hub at
  \<address\>, didn't take the change: \<why\>. It takes the change as soon
  as a kakel reaches it. Until it does, the old key works there, and the
  new code for it doesn't.*

**Remove from network…**: *Remove \<phone\> from \<network\>?*

- *Its key stops working on both hubs at once, and its WireGuard tunnels
  go dead. Anything it already opened, it may have kept.* *Its tunnels
  stay in the WireGuard app but reach nothing. Delete them there. To use
  the phone again, add it again: it gets a new key.* The fact is *Phone
  key*. Buttons: *Remove* and *Cancel*.
- *Removing \<phone\>…*, then *Removed \<phone\>*: *Its key works on no
  hub now. Delete its tunnels in the WireGuard app.*
- *Couldn't remove \<phone\>*: *\<why\>. Nothing was changed.*
- *Not known yet whether \<phone\> was removed*: *\<why\>. If it is still
  under Phones once every hub answers, remove it again.*
- *Removed \<phone\>, with trouble*
- *\<phone\>'s key still works on a hub*: as for a new key, then *Until
  it does, \<phone\> can connect there, but your computers refuse it once they
  know it was removed.*

Why a phone can't be changed now: *Only a laptop or desktop holding the
network's admin key does that.*; *The phone is not in the network any
more.*; *Close the codes shown first.*; *Wait for this to finish first:
\<what\>.*; *kakel is taking it off the network now, as adding it was cut
short.*

**Removing a kakel** that keeps phones' keys adds to its question:
*\<Kakel\> keeps the key of \<phone\>, and whoever has \<kakel\> can use
it. With new keys, the old ones stop working as \<kakel\> goes, and kakel
shows the new codes after, to scan.* Its tick is *Give \<phones\> new codes
here*. With the recovery code: *Give it a new key after, from a laptop or
desktop: nobody can show the codes once \<kakel\> is gone.* For several,
*the keys of \<phones\>* and *them*. Trouble:

- *The old phone keys still work on a hub*
- *\<phone\> may have its new key already, and its old codes be dead.* For
  several, *may have their new keys already, and their old codes be dead.*
  Then *If tunnels stop, choose Show the codes again… under Phones once
  the hubs answer.*
- *Not known yet whether \<phone\> has a new key* (for several *have new
  keys*): *kakel keeps the new key* (or *the new keys*) *in your secrets
  until every hub says. Then choose Show the codes again… under Phones.*

**Settings › Network › What your phones can open**:

- *The programs on your computers that your phones can open, each at an
  address of its own. Besides these, a phone opens only kakel, on the
  computers it may use.*
- *Phones can open nothing on your computers yet.* *None of your computers
  shares a program yet. Share one under Programs this computer shares, and
  then pick it here.*
- On a server: *Only a laptop or desktop holding the network's admin key
  changes the phone addresses.*
- *Carried by*, before the hubs as buttons: *\<Hub\> carries \<port\>:
  click to stop it* and *\<Hub\> doesn't carry \<port\>: click to have
  it carry*. For addresses to come, *new addresses* stands for the port.
- Before a hub is lit, with *Allow* and *Cancel*: *\<Hub\> can read
  this, and whoever controls \<hub\> can open it as your phone. If
  \<hub\> is a server you rent, think twice for \<port\>.* For several,
  *either of them* or *any of them*, and *If one of them is a server you
  rent*. For SSH: *\<Hub\> can't read this: SSH is encrypted all the way
  to the kakel. Whoever controls \<hub\> can reach its sign-in as your
  phone, but not past it. That is fine on a server you rent too.* For new
  addresses: *\<Hub\> can read what phones open at new addresses, and
  whoever controls \<hub\> can open them as your phone. If \<hub\> is a
  server you rent, think twice for anything but SSH.*
- *\<Hub\> starts carrying \<port\>…* and *\<Hub\> stops carrying
  \<port\>…*
- *Phones open new programs through \<hubs\>.* *Pick the hubs that
  phones open new programs through.* *Saving which hubs carry new addresses…* *Phones
  open new programs through no hub now: the one that was picked is out of
  the network. Pick one.*
- An address's ⋯ menu (*More for \<address\>, \<port\> on \<kakel\>*):
  *Copy link* or *Copy ssh command*, *Name…* and *Delete*. *Link copied*:
  *\<link\> opens on a phone while its tunnel is on.* *Command copied*:
  *Write your user name in place of user: ssh user@10.98.99.2.*

What keeps phones from opening an address, under it:

- *\<Kakel\> is offline now, so this doesn't answer.*
- *\<Kakel\> no longer shares \<port\>. Offer it there again, or delete
  this address.*
- *Everything is off on this kakel, so this doesn't answer. Turn it on
  under Programs this computer shares.* or *Everything is off on \<kakel\>, so
  this doesn't answer. Turn it on there.*
- *No hub carries this, so phones can't open it. Tick one.*
- *Another address is called \<name\> too, so the name works for neither.
  Change one of them.*
- *The kakel this led to is no longer in your network, so phones can't
  open it.*
- *Your computers and hubs skip this address, so phones can't open it.* Or
  what is wrong with it, and *Until then phones can't open this: delete
  it, and add it again.* One with none is *No address*.

**Add an address…**:

- *Which port do phones reach?* *kakel picked a free address. You can
  change it, and the port in it.* Fields: *Address and port, as
  10.98.99.2:3773* and *Name, as t3.desktop.kakel, or none*, with *(names
  are off)* where they are. Button: *Add* (*Asks to unlock your secrets
  first, if they are locked*).
- *Port 443 is kept for HTTPS, so this is at port 8443.* *Port 53 is the
  tunnel's name server, so this is at port 5353.*
- A port gone meanwhile is *\<port\> · no longer offered*: *\<Kakel\> no
  longer offers \<port\>. Pick another port.* or *None of your computers
  offers a port now.*

**Names for phones**:

- The tick: *Let phones open a service by a name, as t3.desktop.kakel*
- *With names on, every hub is told each address's name, with the
  kakel's name in it, as t3.desktop.kakel. Turned off, the names leave the
  network's list, though a hub may remember them. They come back when
  you turn names on again.*
- *The hub also sees every name the phone looks up while the tunnel is
  on, and if the hub is down the phone can't look up anything until you
  turn the tunnel off.*
- *Names don't work on a phone with a Private DNS provider set, in
  Android's Settings › Network & internet › Private DNS. The addresses
  always do.*
- *Turning names on…* and *Turning names off…*
- After turning them on: *\<Phone\> got its codes while names were off, so
  it doesn't know the names. It opens your services by their addresses, as
  before. To give it the names, choose Show the codes again… from its menu
  under Phones, and scan them.* For several: *\<Phones\> got their codes
  while names were off, so they don't know the names. They open your
  services by their addresses, as before. To give them the names, choose
  Show the codes again… from each one's menu under Phones, and scan them.*
- After turning them off: *\<Phone\> got its codes while names were on, so
  it can look nothing up while its tunnel is on now, not even a web page.
  Turn names on again, or choose Show the codes again… from its menu under
  Phones, and scan them.* For several: *\<Phones\> got their codes while
  names were on, so they can look nothing up while their tunnels are on
  now, not even a web page. Turn names on again, or choose Show the codes
  again… from each one's menu under Phones, and scan them.*
- **Name…** asks *What do phones call \<port\> on \<kakel\>?*: *A phone
  opens it by this name, or at \<address\>. The name ends in .kakel. Leave
  it empty for no name.* Field: *Name, as t3.desktop.kakel*. With names off:
  *Names are off now: phones look this up, and your hubs are told it, once
  they are on.* Button: *Save*. *Saving the name…*

**Programs this computer shares**:

- *Your other computers can turn these on. Phones reach one only once it has
  an address under What your phones can open.*
- *Share this computer's SSH*: *It lets your other computers, and phones you
  give an address for it, reach the SSH server here, at port 22. They
  still sign in to it.*
- With Everything off: *Your other computers and your phones can't reach
  these ports until Everything is on here: they come in through it.*
- *Couldn't offer this computer's SSH*: *something answers at \<address\>,
  but it isn't an SSH server* or *nothing answers at \<address\>, where
  this computer's SSH server would.* Then, on Linux: *If one is installed,
  start it, as with: sudo systemctl enable --now ssh (on some systems it
  is called sshd). If not, install the package openssh-server first. Then
  click this again.* On Windows: *If OpenSSH Server is installed, start
  it: open Services, and start OpenSSH SSH Server. Set it to Automatic to
  have it start with Windows. If it isn't, add it first under Optional
  features: on Windows 11 in Settings › System, on Windows 10 in Settings
  › Apps. Then click this again.* On macOS: *Turn it on in System Settings
  › General › Sharing › Remote Login. Then click this again.*

**Secrets**. A phone's key is named *Phone key: \<phone\>*, noted *Opens your
network to the phone \<phone\>.*

- *A phone's key isn't shown*, *A phone's key isn't copied*, *A phone's key
  isn't typed* and *A phone's key can't be edited*: *kakel made it for a
  phone on your network, and it goes only to that phone, in its codes.*
- Removing one: *The phone goes on working, but this kakel can no longer
  show its codes. This can't be undone.*
- Importing secrets: *2 keys of your network left out, as a file can't
  bring those back: add the phone, or join the network, again.*

**What is wrong with a phone or an address**. These start with a capital
and end in a full stop where they stand alone:

- A phone's name: *give the phone a name, as pixel*; *a phone's name is 64
  bytes at most: give it a shorter one*; *a phone's name can't hold
  control characters*; *a phone called \<phone\> is in the network
  already: give this one another name*; *the phone's name hasn't reached
  this kakel yet: try again once it has*
- A phone: *only a laptop or desktop in the network adds or changes
  phones*; *the phone is not in the network any more*; *the network has
  \<number\> phones, the most it takes: remove one to add \<phone\>*; *no
  address in \<range\> is free for \<phone\>*; *another phone has that ID:
  try again*; *a kakel has an ID like the phone's: try again*; *that
  WireGuard key is \<whose\>'s already*; *a WireGuard key is 32 bytes, not
  \<number\>*; *\<phone\> doesn't have that key any more*
- Half done: *\<phone\> is in the network, but its name wasn't kept:
  \<why\>*; *the phone is off the network, but its name stays until the
  next try: \<why\>*; *\<phone\> has its new key, but its record doesn't
  say this kakel keeps it yet: \<why\>*; *the names couldn't be kept for
  later, so they stay on: \<why\>*
- An address: *give \<port\> an address and port, as 10.98.99.2:3773*;
  *name the port at \<address\> in 1 to 64 bytes, as T3 Code*; *\<port\>
  is at \<address\>, outside 10.98.99.2 to 10.98.99.254: phones open
  services only there*; *give \<port\> at \<address\> a port*; *port 53 is
  the tunnel's name server: give \<port\> another port*; *port 443 is kept
  for HTTPS: give \<port\> another port*; *\<address\> is taken: \<port\>
  on \<kakel\> has it. Give \<port\> another address or port*; *two
  services are at \<address\>: give each its own address or port*; *the
  network takes \<number\> addresses at most, not \<number\>*
- Its name: *"\<name\>" isn't a name phones can look up: use lower-case
  letters, digits and hyphens, ending in .kakel*; *start.kakel is the
  start page's name: give \<port\> another*; *the name \<name\> is taken:
  \<port\> on \<kakel\> has it. Give \<port\> another*; *two addresses are
  called \<name\>: give each its own name*
- Its kakel and port: *pick a kakel and one of its ports first*; *that
  kakel is no longer in the network: pick another*; *\<kakel\> no longer
  offers \<port\>: pick another port*
- Who carries it: *tick a hub to carry \<port\>: no hub carries it
  now*; *tick a hub to carry \<port\> at \<address\>: no hub carries it
  now*; *none of the hubs ticked for \<port\> runs WireGuard in the
  network, so no phone could reach it: tick \<hub\>*; *\<hub\> is the
  one hub that carries \<port\>: tick another first, or delete the
  address*; *a hub must carry new addresses: tick another first*; *the
  network has no hub to carry an address*
- The hub: *\<hub\> doesn't run WireGuard yet, so no phone could reach
  \<port\>. Start \<hub\> with -wireguard-listen, then add the
  address*; *\<hub\> can't be reached now, so kakel can't ask whether it
  runs WireGuard. Try again once it answers*; *\<hub\> hasn't said
  whether it runs WireGuard yet. Try again in a moment*; *\<hub\> runs
  WireGuard, but didn't give its key for the network*; *\<hub\> has
  another WireGuard key than a moment ago: try again*; *couldn't put
  \<hub\>'s WireGuard key in the network: \<why\>*; *it holds another
  version of the network*
- The title over those that aren't about one address: *Couldn't change the
  phone addresses*
- Someone else was first: *another kakel changed the phone addresses
  meanwhile: look at them again, then save*; *the address was deleted on
  another kakel before its name was saved*; *another change was on its
  way, so the name wasn't saved: try again*; *kakel was busy with
  something else as your secrets opened: try again*
- The hub's key in the network: *the roster lists no hub at
  \<address\>*; *the hub at \<address\> has another WireGuard key in the
  network: say its key changed instead*; *the hub at \<address\> has no
  WireGuard key in the network yet: add it to the network first*;
  *\<number\> is no UDP port: give one from 1 to 65535*; *pick the hubs
  new addresses start with again, in What your phones can open*; *the hub's new
  key is in the network, but the hubs new addresses start with still
  name its old one*; *the hubs new addresses start with name a hub key
  the network no longer has*

**The start page**, *Your services · kakel*:

- *You're in through \<hub\>*, or *this hub*. *These are the services
  this phone can open. A green dot means its kakel is on this hub now.*
- **Open kakel**, above them, on a hub that shows kakel to this phone. It
  opens kakel's page, at the hub's own address, as `http://10.98.100.1`.
- **Services**, each with *Ready*, *Only through \<hub\>*, *No hub
  carries it now*, *Its kakel isn't on this hub now* or *Its kakel is
  too old for phones*. With none: *Nothing is mapped for phones yet. Add a
  service on a kakel, in Settings › Network › What your phones can open.*
- With names on: *Names ending in .kakel work only while the tunnel is on.
  If this phone has a Private DNS provider set, in Android's Settings ›
  Network & internet › Private DNS, the names don't work on it. The
  addresses always do.*
- **Open a pairing link**: *Some apps, as T3 Code, pair with a link that
  names their computer's own address, such as
  http://192.168.1.20:3773/pair. Paste it here, and this page opens it at
  that service's address in the tunnel instead. The swap is made on this
  phone, and the part after # isn't sent when the link opens.* Field:
  *Pairing link*. Button: *Open*. Without JavaScript: *This box needs
  JavaScript, which is off in this browser. The rest of the page works
  without it.*
- Its answers: *Paste a pairing link first.*; *That doesn’t look like a
  link. Paste the whole link, starting with http://.*; *This box opens
  http and https links only.*; *No service here is at \<host\> now. Check
  the link, or make a new one.*; *Nothing at \<host\>* or *No service
  here*, then *uses port \<number\>. Check the link, or add the service on
  a kakel, in Settings › Network › What your phones can open.*; *Opening
  \<service\>…*; *\<service\> can’t be opened here: \<why\>.*; *More than
  one service uses port \<number\>. Which one is it?*; *None of the
  services on port \<number\> can be opened here:*. One \<why\> is *it’s
  SSH, not a web page*.
- When it can't tell which service a link is for, as always with port 443:
  *This link may be for this service, or for one that isn’t listed. Open it
  only if the link came from it:*; *This link may be for one of these, or
  for a service that isn’t listed. Open one only if the link came from
  it:*; *None of the services this link may be for can be opened here
  now:*. After a service: *Its kakel hasn’t said if it is at port 443.* or
  *may be the one, but can’t be opened here: \<why\>*.
- A service that speaks HTTPS is shown with it, as
  *https://10.98.99.2:8443*.

**The page in place of a service**, *\<port\> can't be reached*. It says
*\<port\> at \<address\> can't be reached:* and one of:

- *this hub, \<hub\>, doesn't carry it.* *In the WireGuard app, turn
  on \<tunnel\>.* or *No hub that runs WireGuard carries it. Tick a
  hub for it on a kakel, in Settings › Network › What your phones can open.*
- *its kakel isn't on this hub now.* *Last seen 12 minutes ago.* or *It
  hasn't been on this hub since the hub started.* Then *Check that the
  computer is on and kakel is running there.*
- *its kakel is too old for phones.* *Update kakel on that computer.*
- *its kakel has Everything off.* *Turn Everything on in that kakel, in
  Settings › Network.*
- *its kakel no longer shares \<port\>.* *Share it again on that computer, in
  Settings › Network › Programs this computer shares.*
- *its kakel doesn't know this phone.* *Its kakel may not have the newest
  list of phones yet: try again in a moment. If this phone was removed
  from the network, add it again.*
- *its kakel is busy with other phones' connections.*, *its kakel didn't
  answer.* or *its kakel said no.* With the first two: *Try again in a
  moment.*

Every such page ends *Reload this page to try again.* and the link *All
your services*. A page asked for by a name that isn't the tunnel's says
*That address isn't served here.*

**kakel's page on the phone**, at the hub's own address. A hub with no web
client to show: *kakel can't open here*, *This hub has no web client to
open kakel with.* *Update kakel on the hub to a released version.* A
request after the hub stopped showing kakel to the phone: *This hub
doesn't show kakel to this phone now.* A stream another page opened:
*kakel's page opens its own streams only.*

The page itself (`phoneview/words.go`). Each line names the computer and
the phone, *pixel* here, which is *this phone* until a computer says it.
A computer whose name the page doesn't know yet is *Computer 1e493c…*,
six hex digits of its ID, and *it* in the words under that: *It hasn't
heard of this browser yet. It will in a minute.*, *Update kakel there to
use it from here.*, *Everything is off there. Turn it on in its Settings
› Network to use it from here.*

- The list: *Your computers*, a card for each, with its terminals and
  *New terminal*. While none has come: *Looking for your computers…*;
  with none for the phone: *No computers for this phone*, *On a laptop
  or desktop, choose which computers pixel may use: Settings › Network ›
  Phones › pixel › ⋯ › What it can use…* A terminal's row says *ended*
  at its right once its program has.
- What a card says, the plan's table of what went wrong: *Connecting…*;
  *Not reached since 18:40. Is it on, with kakel running?*, or *since
  the hub started*; *Update kakel on desk to use it from here.*; *desk
  doesn't let pixel in now. On a laptop or desktop, check that pixel may
  use it, under Settings › Network › Phones › pixel › ⋯ › What it can
  use…, and that this hub is ticked under Phones reach kakel through.*;
  *desk hasn't heard of pixel yet. It will once it has been online for a
  minute.*; *Everything is off on desk. Turn it on there, in Settings ›
  Network, to use it from here.*; *desk is busy with other phones'
  connections. Trying again…*; *desk asks for the PIN.*; *desk asks for
  a PIN to be chosen.*; *This browser isn't paired with desk.*; *desk
  hasn't heard of this browser yet. It will in a minute.*; *desk refused
  this code: it was used, or has expired.*; *desk couldn't save the
  pairing. Try again.*; *Connection lost. Trying again…*; *Not connected, as this phone has as many open as it may.*
  Its links: `Type the PIN`, `Retry`, `Connect`.
- The hub: *The hub doesn't answer*, *kakel opens on the phone only while
  WireGuard and the hub are on. Open the WireGuard app and turn on the
  tunnel to your hub. Trying again…* (the tunnel is named after the hub,
  whose name the page doesn't know); *This hub doesn't show kakel to this phone now*,
  *On a laptop or desktop, tick it under Settings › Network › Phones
  reach kakel through.*
- Storage refused: *This browser keeps nothing for this page, so it
  pairs again each time kakel opens. Allow it to keep data for this
  page, or leave private browsing.*
- The PIN, under *kakel*: *PIN for pixel*; *Wrong PIN. Try again.* for
  the first ones; from five tries left, always how many, waiting or not:
  *Wrong PIN. 4 tries left before the phone is locked.*, *1 try left
  before the phone is locked.* In the wait of 3 seconds from the fifth
  wrong PIN, the keys rest and say *Wrong PIN. Try again in 3 s*, counting
  down (gunim's pad), with the tries left under them; on a computer's card
  in the list, *Wrong PIN. Try again in 3 seconds.* One computer waiting
  while another still takes the PIN says only what became of the PIN
  typed: *Wrong PIN. Try again.* A lock: *Too many wrong PINs. Unlock it
  on a laptop or desktop: Phones › pixel › ⋯ › Unlock.*, and where some
  computers haven't heard of it yet, *Locked on box after too many wrong
  PINs. The PIN still goes to robin-desktop.*; *Checking the PIN…*. The
  link *Forgot the PIN?* opens *On one
  of your laptops or desktops, open Settings › Network, find pixel under
  Phones, and choose Show the codes again… from its ⋯ menu. You choose a
  new PIN with the second code.*
- Pairing: *Choose a PIN*, *Six digits. Each time kakel opens on this
  phone, it asks for them.*, then *The same PIN again*; two that differ:
  *The PINs differ. Choose one again.* A browser no computer knows: *This
  browser isn't paired*, *This browser isn't paired with your computers.
  On one of your laptops or desktops, open Settings › Network, find pixel
  under Phones, and choose Show the codes again… from its ⋯ menu and scan
  the second code with this phone's camera.* A code used or closed: *This code was
  used, or has expired*, with the same, and *A code works only while its
  step is open.*
- A terminal, under its title and ←: *Opening…*; *Connection lost.
  Reconnecting…*, with what the card says after it while the computer
  isn't reached; *This terminal is no longer open on the computer.*; *Its
  program has ended.*; *Couldn't open a terminal*; *Couldn't take over
  the terminal*. What a program copies goes on the phone's clipboard; a
  browser that refuses it, as one on plain http does, is said once, for a
  while: *Not copied: this browser doesn't let the page use the
  clipboard.*
- Loading the page, where it comes all at once: the busy bar, then after
  15 seconds *The network is slow. kakel opens once all of it has
  arrived.*, and after a minute *Still coming. kakel opens once all of it
  has arrived. Retry starts the download again.* with `Retry` beside it.
  The download goes on meanwhile, up to the hub's 20 minutes.

## Command titles

A command title is read in a flat list in the palette, with no menu or
header around it, and it heads the notice shown when the command fails.

1. **A title is a name, in Title Case, two to four words, verb first:**
   `Close Pane`, `Reload Themes`, `Open Tunnel…`. No articles, no "this
   pane's", no commas, no clauses.
2. **A title stands alone.** `Split Right`, never bare `Right`. A menu
   row may be shorter than the title only where its header already says
   the missing word.
3. **`…` means the command asks something before it acts.** A command
   that shows something and asks nothing has none: `About kakel`,
   `File Locations`, `Typing History`.
4. **Every word a title loses goes into `commandAlso`** in
   `view/keys.go`, along with the
   ordinary synonyms and both spellings, so whoever learned the old
   wording still finds the command by typing it.

A toggle is named for the thing it shows and the tick says the rest.
"Show or hide" and "on or off" never appear in a title.

**Command IDs never change.** `edit.copy`, `pane.close` and the rest are
what a saved key binding, a menu line and the shortcuts file refer to.
Renaming one breaks whatever pointed at it. Titles are free to edit. If
an ID ever has to move, `keys.Renamed` keeps the old one working.

## Status text: a row in the Machines pane

A row says what a connection **is**, now. It is scanned in a narrow
column beside a dozen others rather than read, so it is written to be
taken in at a glance and not to be read as a sentence.

1. **A state is a short phrase, lower case, no full stop:** `connecting`,
   `taken over`, `connection lost`, `cancelled`. A sentence in a column
   is the thing read last, if at all.
2. **The row is already named, so the state does not name it again.** The
   row carries the machine's or kakel's name beside the state. `the
   kakel stopped sharing` says it twice; `stopped sharing` says it once.
3. **The label is what the row is. The note is one fact about it** — who
   it is for, where it came from, how fast it is going. Not a second
   sentence.
4. **The same thing gets the same words on every surface.** A connection
   that dropped reads `connection lost` whether it carried a pane or
   another kakel. Where a state is shown in two places it is written once.
5. **A note is shown while it is changing and then goes quiet.** It
   stands for four seconds (`noteFor` in `view/view.go`), and then comes
   off the row; the pointer on the row brings it back, and so does the
   keyboard. A note takes its room from
   the name, which is what the row is for, so it earns that room while
   it is saying something new and gives it back afterwards. A copy says
   `3 of 7` and then `4 of 7`, so its note is up the whole time it runs.
6. **Nothing lives only in a note.** A note can be dropped by a narrow
   pane and is gone four seconds after it settles, so anything that
   has to be read later belongs where it can be read later. The reason a
   connection was lost goes in the account, not on the row.

A row also carries what can be done with it, drawn as something to
press: `Watch the traffic`, `Close the tunnel`. Those are actions, not
states, and follow the button rules rather than these.

## Error headings

One shape: `Couldn't <verb> <object>`. A partial success is `<What
worked>, but <what did not>`. Two failures the user cannot act on
differently get one heading between them — the body carries the error.
A command that fails is headed by `failedTitle` in `app/app.go`:
`Couldn't open the tunnel`.

## Reach for a widget, not a sentence

These exist so a dialog does not need a paragraph explaining itself. Use
them before adding body text. They are gunim's widgets.

| Instead of | Use |
|---|---|
| A sentence saying a field is ignored here | `Disabled` on the field: drawn dim, and it takes no keys |
| A field whose answer must be one of a list, typed and then refused | `widget.Dropdown` |
| A dialog that only says something worked | a toast: `(*app).worked` |

## A word shown in two places is written once

The tick boxes an agent is told to look for live in `agent`
(`agent.BoxRestart` and the rest), because the MCP server quotes them
back. The window's other words are written where the view makes them.

**Copies drift.** The MCP server once told an agent to ask the user to
tick "Restart a closed connection" after the dialog had renamed that box.
Both halves worked; only the pair was wrong.

## Tests

The rules above are about what the program says. This one is about what
is written to check it.

**A test that restates the code tests nothing.** If a dialog declares two
buttons and a test asserts that it has those two buttons in that order,
the test holds no information the code does not. It cannot fail except
when somebody deliberately changes the declaration, and then it fails by
construction rather than because anything broke. The author of the list
writes the assertion about the list; both say the same thing twice.

Worth testing is what is *computed or chosen*, where reading the code
does not tell you the answer:

| Restates the code | Worth testing |
|---|---|
| These are the buttons, in this order | A stray Enter lands on the safe one |
| The body says this sentence | A field that cannot apply takes no keys |
| The menu has this row | The row names a command that is registered |
| The title is this string | Every line fits the width the dialog draws |
| This value was set | A wrong passphrase is asked about again |

**If you find a test that restates the code, do not correct it.** Correcting
it is the work this rule exists to avoid. Instead:

1. **Make it unnecessary.** Usually the test exists because the same
   wording is in two places and something has to check they agree. Put
   the wording in one place and the test has nothing left to catch.
2. **Delete it** once it is unnecessary, or if it always was.

A test that is merely *coupled* to wording — one that presses a button by
its title on the way to checking something real — is not restating
anything. Do not delete it.

The general form, which is not only about wording: **a test asserting
that two things agree is usually a sign they should be one thing.** The
test is a runtime check of an invariant that could be structural, and it
only checks the pairings some test happens to reach. Making the two into
one moves the check to the compiler, where it covers every use and costs
no lines. The same applies to a default written in two places, a limit, a
path, a format.

One test from this codebase was worse than useless: it asserted that a
dialog carried a sentence explaining that a field would be ignored. Rule
9 says that sentence is a bug. The test pinned the bug in place, so
fixing the field failed the build. Watch for tests that defend the things
these rules remove.

## Dialog titles

A dialog opened by a command is titled with the command's title, less
the `…`: `Connect to Another kakel`, `Agent Permissions`. Where it names its
target it may drop the verb: `Run Command on <where>`.
