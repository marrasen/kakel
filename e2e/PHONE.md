# The goal of "kakel on the phone": what it runs, and what it doesn't prove

`TestPhoneGoal` (`phonegoal_linux_test.go`) follows Robin through the goal in
`review/phone-kakel-plan.md`: a phone added in the desktop's own window opens
kakel in its browser, from mobile data, and uses a terminal on each computer.
Issue #593.

## Run it

    KAKEL_E2E_PHONE=1 KAKEL_E2E_SHOTS=/tmp/shots \
      go test ./e2e -run '^TestPhoneGoal$' -v -timeout 30m

`KAKEL_E2E_PHONE_TO=pair` ends it after the stage so called, and
`KAKEL_E2E_PHONE_STAGES=use,remove` runs only those after the first three
(network, add and pair), which every run has. Each stage
says in the log what it waited for, and a stage that fails says what the
window or the page showed.

It needs what `TestFromNothing` needs (`NOTHING.md`: Xvfb, `ip`, `nft`, and
user namespaces, which Ubuntu 24.04 and later allow only once told
`sudo sysctl -w kernel.apparmor_restrict_unprivileged_userns=0`), and
Chrome. The stage `older` needs the tag `v0.12.2-beta.35`:
`git fetch origin tag v0.12.2-beta.35`.

Checks runs it in three parts side by side, beside `from-nothing`, each
from a fresh network and pairing: `phone-goal 4-7` (terminal, sleep,
restart, pins), `phone-goal 8-9` (use, remove) and `phone-goal 10`
(older), about 10, 5 and 5 minutes. Nightly runs `phone-goal` too: all ten
stages in order, one after the other, as Robin would. Each part keeps its
pictures as the run's artifact of its name. The page takes light or dark
as it opens, so the parts set the phone to dark
(`KAKEL_E2E_PHONE_SCHEME=dark`) and the whole run leaves it light.

## What it runs

Nothing is a stand-in. Each computer, and the phone, is a Linux network
namespace behind a pretend router, as in `TestFromNothing`:

- **robin-desktop**, kakel in its window on a private X server, at home.
- **box**, `kakel -serve -hub` at home: the network's hub, and a computer
  with terminals. Its shells are in its holder, so they outlive a restart.
- **pixel**, the phone, on mobile data behind a carrier's router. Its
  WireGuard tunnel is a real network device, made from the exact text of the
  code the desktop shows, and headless Chrome runs there, at 360×740 with
  touch, with no proxy. It opens the second code as the phone's camera
  does, in a new tab.

Robin clicks and types in the desktop's windows, and taps on the page. The
test reads the windows as a screen reader does, and the page the same way
(`kakelGuest.said`, `at`, `atAfter`, in the web client built for the tests).

## The stages

1. **network**: the desktop makes the network with **Another computer of
   mine**: Robin runs the command the page shows on the box (without
   `-install`), `kakel -hub-claim` as it then says, and pastes the line.
2. **add**: Add a phone… with all computers and a PIN. The phone's tunnel
   comes up from the code shown, and the page slides on to the second code.
3. **pair**: the second code in Chrome; a PIN chosen twice; the desktop says
   the browser paired; the page lists both computers.
4. **terminal**: a terminal open on the desktop, with text in it, is taken
   over: the text is there, what is typed runs there, `stty size` says the
   phone's size there and the desktop's again after Back. A new terminal on
   the box.
5. **sleep**: the page goes out of sight and is frozen, and the tunnel
   stops, for 75 seconds, past the page's minute out of sight; it wakes, and
   the terminal goes on with no PIN. Then 15 minutes out of sight: the PIN
   is asked.
6. **restart**: kakel on the box, which is the hub too, is stopped with the
   box's terminal open on the phone, and started again: the page says the
   connection was lost. kakel there forgets a PIN given as it restarts, so
   the page asks it by itself, over the terminal, and then comes back to the
   same shell, with the keyboard.
7. **pins**: wrong PINs, each computer counting its own: from the fifth
   at one, a wait of 3 seconds there, and the next goes to the other; on to
   the lock, 19 in all with two computers (9 at each, and the tenth at
   one), and Unlock on the desktop, a fresh start at both. Forgot the
   PIN?, Show the codes again…, the second code scanned, a new PIN; the
   old one is refused in the first tab, after a quarter of an hour away (it
   is the same browser, which the computers remember until then).
8. **use**: What it can use… takes the desktop away from pixel. The page
   can't reach it, and the hub refuses a WebSocket that Chrome opens
   straight to it, with 4000.
9. **remove**: pixel is removed with the box's terminal open: it closes, the
   page loaded again reaches nothing, and the hub takes no handshake from
   the WireGuard key the phone kept.
10. **older**: kakel `v0.12.2-beta.35`, before kakel's page, adds pixel2 on
    the desktop. Today's kakel gives it the computers in What it can use…,
    and the phone gets the page by scanning what it is shown: the tunnel
    for away again, now with kakel's hub in it, the one for at home, and
    the browser's code.

Each stage keeps a picture of each of the desktop's windows, the page in
the run's scheme, and frames of what changed.

## Times not really waited

- **15 minutes out of sight** would take that long. The waits after wrong
  PINs, 3 seconds, are waited for real. In a build for the tests, `POST /phones {"op": "page-later"}` has each computer's clocks for
  them run ahead (`app/e2ephones.go`, `netmember/e2e.go`): the computers'
  own test clocks, reached from outside. The page's own times are real: the
  minute out of sight before it hangs up is waited.
- **The web client** is the one built for the tests, with their hooks, and
  signed by a throwaway key the hubs of a build for the tests take in place
  of kakel's release key (`relay/e2e.go`). The desktop gives it to the hub
  as a release gives its own.

## What it doesn't prove

- **A real phone.** Chrome here is headless on Linux, with touch emulated.
  A phone's own keyboard, its sleep, a page frozen by Android and the
  WireGuard app's Always-on are not here: the sleep is the page told it is
  out of sight and frozen, and the tunnel stopped.
- **Firefox**, which the trial on a real phone used, and **Safari on an
  iPhone**, which nothing has tried. Nor the copy on the home screen.
- **The QR codes as pictures.** The test takes each code's text from what
  the picture is drawn from, not by reading the picture.
- **Mobile data's slowness and losses.** The pretend internet is quick and
  loses nothing.
- **A real 15 minutes** (above).
- **Dark mode turned on with the page open.** The page takes light or dark
  as it opens, and keeps it: the test sets it before.
- **The tunnel for at home.** The phone is on mobile data all along: it
  scans the code for at home, but never uses it.
- **The stages in parts.** A part of Checks starts from a fresh network
  and pairing, so a fault that needs the stages before it in the same run
  shows only in Nightly's whole run.
