# The lab: try "Your first network" as Robin

The lab gives you Robin's computers on this Linux computer, empty, so
you can follow [Your first network](../../USAGE.md#your-first-network)
step by step, as a stranger would. It does nothing in Robin's place: you
install kakel, make the network, open the router's port and join each
computer yourself, through the screen, the mouse and the keyboard.

## Start and stop

From the top of the kakel checkout:

```sh
e2e/lab/lab start     # builds kakel from this checkout, starts it all
L=~/.cache/kakel-lab/lab
$L machines           # what is there
$L stop               # ends everything the lab started, removes its folder
```

`start` takes a minute or two. It builds kakel as the next release, so
it behaves as a downloaded one: unpacked, it opens its installer. The
lab lives in `~/.cache/kakel-lab` (`KAKEL_LAB_DIR` picks another
folder). `lab stop --keep` keeps the folder, to read logs after.

The places need network namespaces. Where Linux lets a user make none
(Ubuntu's `kernel.apparmor_restrict_unprivileged_userns=1`), the lab
runs in a Docker container, from the `alpine:3` image, which must be
there (`docker pull alpine:3`). Nothing in it reaches the real internet
or your own home folder.

## Robin's computers

| Machine | Its name | Where | Screen |
|---|---|---|---|
| `desktop` | robin-desktop | home, stays on | 1440x900 |
| `laptop` | robin-laptop | home | 1440x900 |
| `office` | robin-office | the office | 1440x900 |
| `cabin` | cabin | the cabin | none: a server |

The desktop and laptop stand in for Robin's Windows computers: they run
Linux, so the Windows steps (SmartScreen, the firewall question) are not
there to try. There is no phone: the phone's step needs a QR code read
off the screen.

Each machine has its own empty home folder, its own screen with a small
window manager, and its own address behind its place's router. The
release kakel is in `~/Downloads` on each machine with a screen, as if
Robin had downloaded it, and `install.sh` works from a shell as on the
real internet. Nothing else does: the lab has no internet beyond that.

## Doing things on a machine

```sh
$L run laptop                     # a shell on the laptop, as Robin
$L run office -- 'ls ~/Downloads' # one command
$L run desktop --bg -- '<cmd>'    # leave it running; prints its log file
$L shot laptop laptop.png         # a picture of the screen
$L click laptop 640 410           # also dclick, rclick, mclick, hover
$L drag laptop 100 100 400 300
$L scroll laptop 700 500 down 3
$L type laptop 'my passphrase'
$L key laptop ctrl+v Return       # chords, as ctrl+shift+t, alt+F4, Tab
$L clip desktop                   # what the clipboard holds
$L clip laptop --set '<text>'     # put text on it
```

Start a program with a screen with `--bg`, as
`$L run desktop --bg -- 'cd ~/Downloads && tar xzf kakel_*.tar.gz && ./kakel'`.
Take a picture after each step to see what the screen shows; a page
slides in, so wait a second after a click.

To carry text from one computer to another, as Robin would by mail or
chat, read it with `lab clip` on one and put it on the other with
`lab clip --set`.

A menu shows in a dark box as large as its window: with no compositor,
the part of a menu's window that is meant to be clear is dark. The menu
in it works as on a desktop. `lab windows <m>` lists the screen's
windows, bottom first, if something seems hidden.

A link kakel opens in the browser is not opened; it is written to
`~/.lab/opened` on that machine.

## The routers

```sh
$L router home                                       # its page
$L router home forward udp 20364 192.168.1.20 20364  # add a port forward
$L router home unforward udp 20364
$L router home ddns robin-home.example.net           # a name for home
```

The page shows the internet address, the computers on the LAN with their
addresses, the forwards and the name. Robin reads the internet address
there, as on a real router's page. A name set with `ddns` leads to the
place's internet address on every machine.

## Power and moving

```sh
$L power laptop off       # everything on it ends
$L power laptop on        # Robin signs in again; what starts then, starts
$L move laptop office     # home, office, cabin or hotspot (mobile data)
```

On the cabin, `systemctl --user`, `journalctl`, `loginctl` and `sudo` are
the lab's own stand-ins: a service starts and keeps running, and comes
back at power on if Robin lingers (`sudo loginctl enable-linger
"$USER"`), as on a real server.

## What the lab can't show

- Windows: SmartScreen, the firewall question, the installer's look
  there. See below.
- A real router's page, and a real DDNS service's sign-up.
- The phone.
- Sleep: a machine is on or off.

## A try on Windows

Not built. GitHub's Windows runners (`.github/workflows/windows.yml`)
run as a signed-in user with a desktop, so a workflow could unpack the
release zip there, start `kakel.exe`, and drive it with screenshots and
`SendInput` (or UI Automation) the way this lab drives X: install,
create a network with "Later" for the router, and join a second kakel
on the same runner with the invite. That shows the installer, the
Network pages and the joining on Windows.

It can't show what Robin meets first: a runner trusts what it runs, so
SmartScreen's "Windows protected your PC" and the firewall's question
don't come, and it has no router, no second computer and no sleep. The
owner tries those by hand on a real Windows computer: the downloaded zip
and SmartScreen, the firewall question at Create, the hub staying up
over a night with "Keep this computer awake", and a laptop joining from
outside through a real router.
