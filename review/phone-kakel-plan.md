# kakel on the phone: your computers' terminals and files in its browser

Drafted 2026-12-26 against main 2a4742bb, for issue #586, and changed after
two reviews the same day. Agreed, and tried on a real phone, the same day: see
*What the trial showed*. Claims about
today's code name their file. Drawings: `review/phone-kakel/drawings.png`.

## The goal

Somebody with a network adds their phone. From mobile data they open one
page on it, see their computers, take over a terminal that runs on one of
them, and type in it. They start a new terminal, and fetch and send files.
They shared no program, typed no port number, and installed only WireGuard.

**Done when** the goal test (issue 2) passes and the user has done this on
their own phone, with their own hub.

## The short version

- **The hub shows the page.** It opens kakel in the phone's browser, drawn by
  the same parts as the page guests of a share get.
- **You pick which computers each phone may use** as you add it: all, only
  some, or none. You can change it later.
- **Each computer decides for itself** whether to let the phone in, from the
  roster (the signed list of your computers and phones). The hub only carries.
- **The phone's browser has a key of its own for this**, beside the phone's
  WireGuard key, and it works through the one hub it was paired at.
- **A PIN** guards the page, on unless unticked.
- **Whoever controls the hub controls the page**, and so could use what the
  phone can. So only hubs you tick show it, a rented server starts unticked,
  and each hub has its own address, so that an unticked one can't pose as it.
- **Open it only with WireGuard on.** Without it, the Wi-Fi the phone is on can
  answer in the hub's place. The last step has the phone keep WireGuard on.
- Terminals first, then files.

## What the trial showed

2026-12-26, on an Android phone with Firefox, over mobile data, through a hub
at home (#592). It was a page of its own with today's web client in it, not
the page of this plan.

- **Fast enough.** A key press took 45 to 79 ms there and back. The client, 10.7
  MB packed, was sent in 1.6 and 3.8 seconds.
- **It was sent anew each time**, as each link has an address of its own. The
  page here has one address, so its files must be kept by their hash.
- **Copy works without HTTPS** through a hidden text field, and paste with the
  phone's own menu.
- **After 3 minutes locked, the connection was gone.** The page was told nothing
  until it was in sight again, and then connected in 0.15 seconds. So it
  connects as it comes into sight, and doesn't wait for a timer.
- **The home screen's page had the same data as the browser's**, and what
  follows the `#`. It opens in the browser, with the address bar.
- **After the phone restarted**, the page opened and had kept its data.

Not tried: an iPhone, Chrome, and whether a browser drops the data after some
days unused. So nothing may lean on the data being there: a browser that lost it
pairs again, as the table below says. The goal test runs in Chrome, and the last
review tries Firefox too.

## What exists today

- **Drawing** (`guestview`): terminals and files in a browser, with a phone's
  layout and a row of keys (Esc, Tab, Ctrl…). Released kakels have the web
  client inside (`webbundle/embedded.go`).
- **The connection under it doesn't fit.** `guestconn` is made for a share: a
  link's key, a guest's seat, one window (`guestconn/session.go`). The phone
  needs a new layer, on `serve.Dial`, with one connection for each computer.
  It is the biggest piece of this plan.
- **The protocol** (`serve`) already lets one of your computers list another's
  open terminals (`Window.Opens`), take one over (`Attach`), start one
  (`Open`, and `OpenOn` for a machine it reaches) and read files (`Files`).
- **A terminal opened from afar outlives its connection** (`serve/host.go`).
- **The way in**: a phone's connection to an address of the roster reaches the
  hub, which asks the computer (`relay/wgcarry.go`), which runs five checks
  against its own roster (`app/netphones.go`) before anything opens.

## What the user sees

### Add a phone

1. **Computers.** *Which computers may this phone use?* **All my computers**
   (also ones added later), picked to begin with, **Only these** with a tick
   for each, or **None**. Below: *Ask for a PIN when kakel is opened on the
   phone*, ticked, and **Other programs, such as T3 Code**, shown folded; it
   is today's page. With None the fold is open, as nothing else is left to
   pick. This is asked for every phone. Other programs stay the same for all
   phones, and the fold says so.
2. **Name**, as today.
3. **Code**: *Scan this with the WireGuard app.* As today, and then: *Have the
   phone keep WireGuard on, so kakel always opens. Android: Settings › Network
   & internet › VPN › WireGuard › Always-on VPN. iPhone: in the WireGuard app,
   edit the tunnel and turn on On Demand.* The tunnel carries only what is for
   your computers. A phone runs one VPN at a time: with another, such as
   Tailscale, turn WireGuard on before you open kakel.
4. **kakel on the phone**: *Now scan this with the phone's camera, not with
   WireGuard. It opens kakel in the phone's browser.* The phone asks for the
   PIN there, twice. Then: *Add the page to the phone's home screen, and open
   kakel from there from now on. iPhone: tap Share, then Add to Home Screen.
   Android: tap ⋮, then Add to Home screen.* The step lists each browser that
   paired, with its time. It stays open until **Done**.

With None, step 4 is today's start page. Where no hub may show kakel, step 4
says which hub to tick, and why it is unticked.

A phone added before this has a WireGuard code without the new address. **What
it can use…** says so and shows its code again.

### The phone's row, and the hubs

⋯ gets **What it can use…**: the same questions. **Show the codes again…** has
the WireGuard code and then the browser's, which also sets a new PIN. **Unlock**
is there while wrong PINs have locked the phone. All three are on laptops and
desktops alone, as they change the roster. The row says *all your computers ·
via home · 2 min ago*, *laptop and nas*, or *programs only*.

Under the phones, **Phones reach kakel through**: *Your phones reach your
computers through these. Whoever runs one could use your computers through your
phones, so tick only computers you own, not a rented server.*

### On the phone

1. **The PIN**: asked when the page is opened, and after 15 minutes out of
   sight.
2. **Your computers**: each with a dot, its terminals with their titles, **New
   terminal** and **Files**. Programs come last, as links. ⋯ on a computer has
   **Other machines…**: a terminal on a machine that computer signs in to.
3. **A terminal**, filling the screen, with the row of keys. It always takes
   the phone's size while it is on the phone's screen, and the computer's again
   when it isn't. Back goes to the list, and leaves the terminal running.
4. **Files**: browse, look at, **Save to phone**, **Add from phone**.

The names, last known, are kept in the browser, so the list is there at once
and fills in as each computer answers.

### When something is wrong

| What happened | What the phone says |
|---|---|
| Wrong PIN | Wrong PIN. Try again. |
| Wrong, five tries or fewer left | Wrong PIN. 4 tries left before the phone is locked. |
| From the fifth wrong: a wait of 3 seconds | *Wrong PIN. Try again in 3 s* on the keys, counting down, while they rest; under them, 5 tries left before the phone is locked. |
| Wrong at one computer, which waits, while another still asks | Wrong PIN. Try again. The keys don't rest: the next PIN goes to the other. |
| Ten wrong: locked | Too many wrong PINs. Unlock it on a laptop or desktop: Phones › pixel › ⋯ › Unlock. |
| **Forgot the PIN?**, under the keys | On one of your laptops or desktops, open Settings › Network, find pixel under Phones and choose ⋯ › Show the codes again…. You choose a new PIN with the second code. |
| The browser lost its data | This browser isn't paired with your computers. On one of your laptops or desktops, open Settings › Network, find pixel under Phones, choose ⋯ › Show the codes again… and scan the second code with this phone's camera. |
| A computer can't be reached | Not reached since 18:40. Is it on, with kakel running? |
| A computer doesn't let phones in | laptop doesn't let phones in now, and which setting there to turn on, by its name. |
| A computer is behind | nas hasn't heard of this phone yet. It will once it has been online for a minute. |
| A computer's kakel is too old | Update kakel on laptop to use it from here. |

With WireGuard or the hub off, the browser shows its own error, and kakel can
say nothing there. Step 4 and USAGE.md say: *kakel opens on the phone only
while WireGuard is on and home is on. If the page doesn't load, open the
WireGuard app and turn home on.* The tunnel is named after the hub.

A new phone: *Add it as a new phone, then remove the old one.*

## How it works

### The roster

All of it is signed by a laptop or desktop, and carried unread by older kakels
(`Unknown`).

    Phone.kakel: { all: true | devices: [ids],
                   keys: [{hub, key, browser, at}],
                   pin: {hash, salt, time, memory} | noPin: true }
    kakelHubs:   [{ hub: <the relay's address>, addr: "10.98.100.<n>", off }]

The hubs' addresses are a list of the roster's own, not a field of each
`Relay`: an older kakel takes any change of a hub's entry for another hub,
and an older hub would keep that version out (`network.Keeps`). An entry is
never taken off, also after its hub is removed, so no address is given twice.
A key's `hub` is that address. The PIN's hash is Argon2id, with what it cost.

A phone without `kakel` can do what it can today. `Phone` stays no device: it
gets no data key, and no door of the network but this one. Each field gets its
row in the sheet's list, a notice and a log line, as
`netmember/rosterfields_test.go` asks.

### An address for each hub

Every hub answers at 10.98.99.1 today, so to the phone's browser all hubs are
one site: a page from one could read what another's page keeps, or leave a
false copy in the browser's cache. So a ticked hub gets an address of its own
in 10.98.100.0/24, kept for ever. Only the WireGuard code for that hub sends
that address into the tunnel. The start page at 10.98.99.1 gets a button,
**Open kakel**, that leads there. The page has that one address, and no name.

### The page

The hub answers there with the web client, to a phone whose roster entry has
`kakel`. The first file is never kept by the browser (`no-store`), and names
the others by their hash, which it checks before running them. So mobile data
fetches the rest once for each version. Other pages can't frame it.

A hub shows the newest signed client it has: its own, or one that a computer
uploaded, as for shares (`relay/bundles.go`). A build with none says so.

The hub's page server allows 10 seconds for a request today
(`relay/wgpage.go`). A large file over mobile data, and the connection below,
need the slower limits shares have (`relay/guestdoor.go`).

### Reaching a computer

The page opens a WebSocket (a two-way connection from a web page) at
`/to/<device>`. The hub knocks that computer as for a phone's address today,
with the address `kakel`. The computer checks, against its own roster:

1. The phone is in it, and its `kakel` has this computer.
2. The hub that knocked is in it, with `phoneKakel`.
3. The computer lets its owner's other computers in to everything.

Then `serve` takes the connection on a door of its own. It lets in only this
phone's `keys` for that hub, and the PIN is checked as part of signing in, so
nothing opens before it is right. These keys are in no list another door reads.

The checks run again at each new roster. A phone removed, or a computer
unticked, ends what is open at once, and its seat with it (`Server.Kick`).

The computer gives its own name and terminals inside that connection: the hub
knows computers by ID alone. The hub adds when each was last seen, and whether
its kakel is new enough (a new word beside `phones` as a kakel connects). A
computer of another version fails alone, never the whole page.

The hub refuses a WebSocket that another web page opens (`Origin`, `Host`).

### What passes between the page, the hub and a computer

Fixed before parts 4 to 7, so that they can be built side by side.

- **The hub's list.** `GET /computers` on the page's address answers JSON:
  `{"computers": [{"id": "<device>", "online": true, "seen": <Unix ms, 0 for
  never>, "page": true}]}`. They are the computers this phone may use, by the
  roster the hub holds, the hub's own included. `page` says that its kakel is
  new enough. The page asks again as it comes into sight, and every 15 seconds
  while it is.
- **The way to a computer.** A WebSocket at `/to/<device>`, of binary messages:
  the bytes of one `serve` connection, as a share's stream is carried. The hub
  closes one it can't open with code 4000 and one of these reasons: `offline`,
  `old`, `not-allowed`, `behind`, `everything-off`, `busy`. The page has words
  for each.
- **The knock** has the phone's ID and the address `kakel`. A kakel that takes
  such knocks says `page=1` as it opens its control socket, beside `phones=1`,
  and no other is knocked so.
- **Signing in** is the browser's key, and then, where the computer wants it, one
  secret: the PIN, or the pairing secret. The computer says which, and why one
  was refused, in a form a program reads: `pin` with the tries left before the
  lock (refusing a wrong PIN, and the seconds of the wait it brings where it
  brings one: `pin 5 3`), `wait` with the tries left and the seconds, for a
  try in a wait, which tried nothing (`wait 5 2`), `locked`, `unpaired`. The
  names are in `serve`, for both ends.

- **Pairing** is a sign-in too. The code is `http://10.98.100.<n>/#<secret>`,
  the secret being 16 random bytes in base64url without padding. A key that the
  computer doesn't know, while that phone is being paired there through that
  hub, is asked for `pair-pin` where a PIN is to be chosen, and for `pair` where
  none is: the phone asks for no PIN, or a browser chose it already while the
  step is open. The answer is JSON of at most 256 bytes: `{"secret": "…", "pin":
  "<six digits, only for pair-pin>", "browser": "Firefox"}`. `browser` is only
  shown to the user.
  - A sign-in isn't held open while the person chooses: the page answers `""`,
    which counts as no try, hangs up, asks for the PIN twice, and signs in again.
  - A wrong secret is refused as `unpaired`. A right secret with no PIN, or one
    that isn't six digits, is refused as `pair-pin` and isn't counted.
  - A browser that is paired already may scan the code too, as after **Forgot
    the PIN?**. So while the step is open and no PIN is chosen at it, such a
    browser is asked for `pair-pin` as well, also where the phone is locked,
    waits, or would be let in without its PIN. An answer with the secret pairs
    it again, with the PIN chosen. A page without the secret answers as it would
    have: six digits are tried as the PIN there is, and `""` gets what it would
    have got: in, or `pin`, `wait` or `locked`.
  - The computer writes the key and the PIN's hash in one change of the roster.
    The browser is then in, there, without being asked for the PIN.
  - The other computers hear of it by the roster. So for two minutes after it
    paired, the page tries one that says `unpaired` again, with waits between.
  - The secret stays in the page's address, for a copy on the home screen. The
    page takes it out once the computer says that the step has closed, or on
    the first open where the browser is paired and no computer asks for it.

### The phone's own window

A new terminal goes into a window on that computer named after the phone. It is
made hidden, and stays hidden until somebody there opens it, whether or not
kakel shows a window. Today it would open in the window in front
(`app/serving.go`), before whoever sits there.

It lives while the phone sleeps, on every computer. It lives through a restart
of kakel only under `kakel -serve` on Linux and macOS, where shells are held
(`hold`). After a restart the page finds it by window and title.

As the page goes out of sight it says so, so the terminal gets the computer's
size back at once, and not as the connection times out.

### Pairing

The last code is `http://10.98.100.<n>/#<secret>`, with 128 random bits. The
browser makes a key, signs in with it and the secret as shares do with a
one-time link (`serve/server.go`, `spendClaim`), and sends the PIN chosen.
The computer showing the code signs the key and the PIN's hash into the roster.

- It takes the secret only on a knock for the phone being added.
- The secret works while the step is open, for at most four browsers, and is
  made anew every ten minutes. Wrong ones are limited.
- Four, as a page on an iPhone's home screen keeps its own data, apart from
  Safari, and pairs separately. The secret stays in the page's address until
  the step closes, so that the copy on the home screen has it. This is not
  tried on an iPhone.

### The PIN

A computer that finds `kakel` for the phone and no PIN where one is asked for
refuses: it never takes that for "choose one".

Each computer counts the wrong tries made at it, for itself, online or not:
the counts and the waits are not shared. The first four wrong bring no wait.
From the fifth on, each brings a wait of 3 seconds, never longer: the lock is
what stops guessing, and a person in a hurry who mistyped can try again at
once. The keys rest, visibly, and come back by themselves as the wait ends,
with nothing to press and no reconnecting to see; nothing typed is lost or
counted in it. The wait is counted at the computer, also over a restart.
After ten it locks the phone, in a record all computers read, until
**Unlock** or a new pairing. A right PIN starts the count again.

From five tries left before the lock, the page always says how many are
left, waiting or not. A PIN typed is tried at one computer first, and goes on
to the others only if it is right, to one that waits as its wait ends. While
one waits, the next goes to another that still asks: three seconds aren't
worth a sentence about which computer, so the page says only what became of
the PIN typed. A lock it names.

So with N computers, up to 9·N+1 wrong PINs can be tried before the lock: 9
at each, and the tenth at one of them locks the phone on all. Against six
digits, a million PINs, that is still few.

**Unlock** and a new PIN (a browser paired with **Forgot the PIN?**, which
always brings a new salt) are a fresh start on every computer: each starts its
count, and its wait, again. **Unlock** is on laptops and desktops only while
the phone is locked.

A PIN isn't asked again within 15 minutes. Each computer remembers this for
itself, and forgets it as kakel restarts.

### Copy and paste

A browser gives a page the clipboard freely only over HTTPS, and this page is
plain HTTP inside the tunnel. gunim's web driver uses only that way for a
button (`driver/web/platform.go`). It gets a fallback: copy through a hidden
text field, inside the browser's own click, and **Paste** opens a small field
to paste into with the phone's own menu.

### Why not HTTPS

A certificate the phone trusts needs a public name and a proof of it, over a
TCP port or the name provider's own interface. The goal of the last milestone
was to need neither. WireGuard encrypts the way to the hub already. The cost:

- With WireGuard off, nothing proves who answers. See below.
- A script on the page can read the browser's key. HTTPS has a way to hide it.
- No fingerprint, no notifications, and no real app on the home screen.

## Security, said plainly

- **With WireGuard off, the Wi-Fi the phone is on can answer the page's
  address.** A page made for this could ask for the PIN, stay open, and use
  your computers once WireGuard is on. It would have to be made for kakel.
  Keeping WireGuard on, as step 3 says, prevents it. Nothing in the page can.
- **Whoever controls a ticked hub** can send the phone a page of their own, and
  that page can use every computer the phone may use. It can't before you open
  kakel through that hub, or while the browser still keeps a page it gave. Today
  such a hub reaches only the programs you let phones open, such as T3 Code.
  With this, it reaches every terminal and file there.
- **If a hub was taken over**, show the phone's codes again to replace its keys,
  and clear the phone browser's data for the page.
- **An unticked hub** has no address for the page, and no computer lets a phone
  in through it.
- **A stolen, unlocked phone** opens your computers without a PIN for up to 15
  minutes after you last used kakel, and always if you turned the PIN off.
  Remove the phone at once, on any laptop or desktop.
- **A stolen, locked phone** has the phone's own lock before all this. Remove it
  anyway.
- **The PIN stops somebody who has only the phone.** Every computer of yours,
  and every hub that is one of them, can read its hash, and six digits can be
  found from that by trying them all.
- **The phone acts as you**: what it opens has all your rights on that computer.
  There is no *look only* in this plan.
- **A removed phone** is refused by each computer that has the new roster. One
  that has been offline may let it in through a hub that is behind too, as for
  a removed computer today.
- **Another app on the phone** can reach the page through the tunnel, but has
  neither the key nor the PIN.
- **A photo of the last code** pairs a browser only on that same phone's
  WireGuard key, while the step is open. The step lists each that paired.

## The issues

1. **Try it on a real phone**, Android and iPhone. The web client from the hub
   over mobile data: time to open, typing, copy and paste, coming back after
   sleep, Always-on and On Demand, and what the home screen's copy keeps and
   carries. Safari may delete what a page keeps after 7 days. A throwaway
   branch. *Done on Android: see above.*
2. **The goal as a test.** A phone in its own network namespace, as in
   `e2e/nothing_linux_test.go`, with Chrome: pair, PIN, take over a terminal,
   sleep, come back, kakel restarted, be removed, and fail to come back.
3. **The roster and records**: the fields, who may sign them, the hub's
   address, older kakels, and the lock.
4. **The hub**: its address, the client, the WebSocket and the limits.
5. **The computer's door**: the checks, the keys, the PIN, and the end of it all
   when the phone is removed.
6. **The phone's own window**, hidden, and found again after a restart.
7. **The page's connections**: one for each computer, names, versions, coming
   back. The biggest.
8. **The page**: your computers, their terminals, and every line of the table.
9. **Pairing**, the PIN's screens, and **Unlock**.
10. **Add a phone and What it can use…**, as drawn.
11. **Copy and paste without HTTPS**, in gunim.
12. **Other machines…** One that asks for something says to sign in once on the
    computer.
13. **Files**: look, **Save to phone** and **Add from phone**. Without HTTPS a
    file saved is held whole in memory, so there is a limit, and the page says
    it.
14. **The words, and a last review**, with the whole day done by hand.

3 comes first after 1. Then 4, 5, 6, 7 and 11 can be built side by side.
Terminals are usable after 11, and that is worth a beta. Then 12 to 14.

## Left out

- *Look only*, and picking terminals one by one.
- Fingerprint, notifications and HTTPS.
- Using the page from a browser on a computer.
- A kakel app for Android.
