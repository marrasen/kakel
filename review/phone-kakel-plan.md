# kakel on the phone: your computers' terminals and files in its browser

Drafted 2026-12-26 against main 2a4742bb, for issue #586. Claims about
today's code name their file. Drawings: `review/phone-kakel/drawings.png`.

## The goal

Somebody with a network adds their phone. From mobile data they open one
page on it, see their computers, take over a terminal that runs on one of
them, and type in it. They start a new terminal, and fetch and send files.
They shared no program, typed no port number, and installed only WireGuard.

**Done when** the goal test (issue 2) passes and the user has done this on
their own phone, with their own hub.

## The short version

- **The hub shows the page.** `http://10.98.99.1`, which lists links today,
  gets a button, **Open kakel**. It opens kakel's web client, the one guests
  of a share get.
- **Which computers is picked for each phone** as it is added: all, only
  some, or none. It can be changed later.
- **Each computer decides for itself** whether to let the phone in, from the
  roster (the signed list of your computers and phones). The hub only carries.
- **The phone has a key of its own for this**, beside its WireGuard key. A
  hub can't make up a phone that opens a terminal.
- **A PIN** guards the page, on unless unticked.
- **Whoever controls the hub controls the page**, and so could use what the
  phone can. So only hubs you tick show it, and a rented server starts
  unticked.
- Terminals first, then files.

## What exists today

- **The web client** (`webclient`, `guestview`) draws terminals and files in a
  browser, with a phone's layout, a row of keys (Esc, Tab, Ctrl…) and coming
  back after a lost connection. Released kakels have it inside
  (`webbundle/embedded.go`). It knows one thing: a window shared by a link.
- **The protocol** (`serve`) already lets one of your computers list another's
  open terminals (`Window.Opens`), take one over (`Attach`), start one
  (`OpenInWindow`, `OpenOn` for a machine it reaches) and read files (`Files`).
- **The way in**: a phone's connection to an address of the roster reaches the
  hub, which asks the computer (`relay/wgcarry.go`), which runs five checks
  against its own roster (`app/netphones.go`) before anything opens.
- **A window opened from afar** stays hidden unless kakel has a window open
  there (`app/farwindows.go`), with a small notice.

What is missing: the hub serving the client, a list of computers in it, and a
way for a computer to know the phone without a share link.

## What the user sees

### Add a phone

The first page asks **Which computers may this phone use?** *All my
computers* (also ones added later), *Only these* with a tick for each, or
*None*. *All my computers* is picked to begin with. Below it, **Ask for a PIN
when kakel is opened**, ticked, and **Other programs, as T3 Code**, folded:
today's page. With *None* that fold opens, as nothing else is left to pick.

This page is asked for every phone, not only the first. Other programs stay
the same for all phones, and the fold says so.

Name and Code stay as they are. The last step is called **kakel on the
phone**. Its code opens the page and pairs the phone, as below, and the step
ticks when it has. With *None* it is today's start page.

Where no hub may show the page, the step says which hub to tick, and why it
is unticked.

### The phone's row

⋯ gets **What it can use…**: the same questions, and **Pair the phone's
browser again…** and **Unlock** when wrong PINs locked it. The row says *all
your computers*, *laptop and nas*, or *programs only*.

### On the phone

1. **The PIN**, chosen on the phone the first time, six digits. Asked when
   the page is opened and after 15 minutes out of sight.
2. **Your computers**: each with a dot, its terminals with their titles,
   **New terminal** and **Files**. One that is off says when it was last seen.
   Programs are listed last, as links. ⋯ on a computer has the machines it
   signs in to, to open a terminal there.
3. **A terminal**, filling the screen, with the row of keys. It takes the
   phone's size while the phone is in it, and the computer's again after.
   Back goes to the list, and leaves the terminal running.
4. **Files**: browse, look at, save to the phone, send.

The phone sleeps all the time. Coming back must show the same terminal, with
nothing pressed, within a few seconds. A new terminal therefore lives on the
computer, in a window named after the phone, and not in the connection.

## How it works

### The roster

`network.Phone` gets a field `kakel`, signed by an admin like the rest:

    kakel: { all: true | devices: [ids], keys: [ed25519 public keys], pin: true }

`network.Relay` gets `phoneKakel: true` on a hub that may show the page. Both
are carried unread by older kakels (`Unknown`). A phone without `kakel` can do
what it can today. `Phone` stays no device: it gets no data key, and no door
of the network but this one.

### The page

The hub answers `/kakel/` on 10.98.99.1 with the web client in it, to a phone
in the roster that has `kakel`, while its own entry has `phoneKakel`. A build
with no web client says so on the start page. Files are named by their hash
and kept by the browser, so mobile data fetches them once for each version.

### Reaching a computer

The page opens a WebSocket (a two-way connection from a web page) at
`/kakel/to/<device>`. The hub knocks that computer as for a phone's address
today, with the address `kakel`. The computer checks, against its own roster:

1. The phone is in it, and its `kakel` has this computer.
2. The hub that knocked is in it, with `phoneKakel`.
3. Everything is on here.

Then `serve` takes the connection, on a door that lets in only this phone's
`keys`. The computer's host key is in the list the page is given. What is
said inside is SSH, so the hub sees only that something is said.

The checks run again at each new roster. A phone removed, or a computer
unticked, ends what is open at once, as for phones' streams today.

The hub can refuse a page from elsewhere to open the WebSocket: it checks
`Origin` and `Host`, so a web page the phone visits can't.

### Pairing

The last code is `http://10.98.99.1/kakel/#<secret>`. The page makes a key in
the browser, and gives its public half to the computer that shows the code,
which signs it into `keys`. What follows `#` is never sent to the hub as the
page loads. The secret works for ten minutes, while that step is open, and
for at most four browsers: on an iPhone the page added to the home screen
keeps its data apart from Safari, so it pairs by itself. The step lists what
paired.

A browser that lost its data says so, and how to pair it again.

### The PIN

A PIN checked by the page alone stops nobody who can read the phone's
storage. So the computers check it. The verifier (a slow hash with a salt) is
in the phone's sealed record. The page sends the PIN inside the SSH
connection, and a computer opens nothing before it is right. After five wrong
ones a computer locks the phone out until **Unlock** on any laptop or
desktop, or the recovery of the phone by pairing it again.

A PIN is not asked again on a reconnect within 15 minutes.

### Copy and paste

A browser gives a page the clipboard freely only over HTTPS, and this page is
plain HTTP inside the tunnel. gunim's web driver uses only that way for a
button (`driver/web/platform.go`). It gets a fallback: copy through a hidden
text field, and **Paste** opens a small field to paste into with the phone's
own menu.

### Why not HTTPS

A certificate the phone trusts needs a public name and a proof of it, over a
TCP port or the name provider's own interface. The goal of the last milestone
was to need neither. WireGuard encrypts the way to the hub already. The cost:
no fingerprint, no notifications, and no real app on the home screen, only a
shortcut on Android.

## Security, said plainly

- **Whoever controls a ticked hub** can send the phone a page of their own.
  When you next open it, that page can use the phone's key and PIN, and so
  every computer the phone may use. It can't do so before you open it. For a
  hub at home this means: somebody who takes the hub's computer can reach the
  others through your phone. Today a server can't do that by itself.
- **A stolen, unlocked phone** meets the PIN. Remove the phone on any laptop
  or desktop.
- **A stolen, locked phone** has the phone's own lock before all this.
- **The phone acts as you**: what it opens has Everything on that computer.
  There is no *look only* in this plan.
- **Another app on the phone** can reach the page through the tunnel, but has
  neither the key nor the PIN.
- **A photo of the last code** pairs a browser only within its ten minutes,
  and only from inside the tunnel. The step shows that it did.

## The issues

1. **Try it on a real phone.** The web client from the hub over mobile data:
   time to open, typing, copy and paste, coming back after sleep, and what an
   iPhone's home screen keeps. A throwaway branch. What fails changes this
   plan before the rest starts.
2. **The goal as a test.** A phone in its own network namespace, as in
   `e2e/nothing_linux_test.go`, with Chrome: pair, PIN, take over a terminal,
   sleep, come back, and be removed.
3. **The roster and records**: the fields, who may sign them, older kakels.
4. **The hub**: serves the client and carries the WebSocket. Limits as for
   phones' streams.
5. **The computer**: the door, the checks, the phone's own window, and the end
   of it all when the phone is removed.
6. **The page**: your computers, their terminals, new terminal, and back.
7. **Pairing and the PIN**, with **Unlock**.
8. **Add a phone and What it can use…**, as drawn.
9. **Copy and paste without HTTPS**, in gunim.
10. **Terminals on the machines** a computer signs in to. One that asks for
    something says to sign in once on the computer.
11. **Files**: look, save, send.
12. **The words, and a last review**, with the whole day done by hand.

3 to 5 and 9 can be built side by side after 1. Terminals are usable after 8,
and that is worth a beta. Then 10 to 12.

## Left out

- *Look only*, and picking terminals one by one.
- Fingerprint, notifications and HTTPS.
- Using the page from a browser on a computer.
- A kakel app for Android.
