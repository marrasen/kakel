# What kakel does

The whole list. The [README](README.md) has the short version.

## What works

- **A real terminal.** bash, vim and less all run: alternate screen,
  scroll regions, scrollback, 256 and true colour, bold, dim, italic,
  underline, strikethrough and reverse video, window title, cursor
  shapes, a cursor that blinks when the program asks for one, device
  reports, bracketed paste and mouse modes.
- **Local shells and SSH.** One `session.Session` interface with two
  implementations. Nothing above it — the emulator, the grid, the
  window — can tell the difference.
- **Each machine's settings in a pane of its own.** A machine's card,
  its menu's Settings… or Add Server… opens the machine's pane: a
  sidebar with the machine at the top and its profiles under it, and
  what is picked there on the right. The machine's row holds how it is
  reached (address, user, port, key, the server it goes through), in a
  pane rather than a dialog, so an address can be copied from a
  terminal beside it. A new server is saved from its pane with Save or
  Save and Connect; closed with something typed in it, the pane asks
  first.
- **Profiles: the terminals a machine opens.** kakel finds this
  computer's shells (Command Prompt, PowerShell, Git Bash, each WSL
  distribution) and each server's login shell, and lists them with the
  profiles you add, such as MSYS2 by its command line
  (`C:\msys64\usr\bin\bash.exe --login -i`), nushell, `ssh host`, or
  on a server `tmux new -A -s main`. A star marks the one New Terminal
  opens on that machine; this computer's start folder and shell are
  that profile's folder and shell. An eye hides one kakel found, and
  a hidden one stays listed, faint, to show again: hidden, it is
  offered nowhere, not in the palette, the launcher, the tray, the
  menus or the split chooser. A server with everything hidden, used
  only as a jump host, drops out of them too. Each profile can be
  renamed, can start in a folder of its own with variables, one
  `NAME=value` a line (a value may use one set already, as
  `PATH=C:\tools;%PATH%` does, or `$PATH` on Linux and macOS), and says
  whether its shell is taught to say what it is doing. A WSL profile
  carries its variables into the distribution, a Windows path
  translated. A server's profiles need a POSIX server: variables go
  through `env` and the folder through `cd`.
- **A machine's folders.** The Files section of a machine's pane lists
  its home folder and, on this computer, each drive, which kakel finds
  and an eye hides everywhere (the file manager's sidebar too) or shows
  again, and the folders saved as favourites, which are added, renamed,
  opened and removed there. A favourite with no name of its own goes by
  its folder's name.
- **What a machine keeps.** The commands kept from Run Command, the
  copies kept from the file manager, to or from the machine, and the
  tunnels kept through it are listed in its pane under their own
  headings, to run again or take off the list.
- **Connections, not just shells.** One SSH connection carries several
  things at once, so a second terminal on a machine is a second channel
  rather than a second login. A command runs on a channel of the same
  connection, in a pane named by what it runs. Connect from inside the
  window with `Ctrl+Shift+N`.
- **Shares, set up in one Sharing pane.** Every way into this kakel is
  a share, and Share → Sharing lists them all: Everything, saved
  shares, shared windows and Share with Agent, with who is in each now,
  the people kakel knows, the relay list and the ssh commands. A chip
  on the menu bar says what is shared, and opens its page. Stop all
  sharing turns everything off at once. Everything, saved shares and
  shared windows all run on one protocol, SSH, and each reaches only what
  it gives: anything it does not name is refused.
- **Everything, from another kakel.** Turn it on, and your own kakel
  on another computer can connect and use this whole kakel: the panes of
  every window, shells, files and tunnels, also with no window open.
  What it has open appears in the other's Machines pane under its name,
  and a pane opened there is drawn here. Key authentication only, from
  the keys you let into Everything; there is no password and no way past
  an unknown host key but saying yes to its fingerprint, and a host key
  that changed is a hard failure. The kakel connected to keeps drawing
  and says who is working in it. Closing the connection gives it its
  screen back.
- **Saved shares.** Add a share and choose its four parts: where it is
  reached (a relay, a port of this computer, or both), who may come in
  (people you know by their key, one-time links, a code, and Ask me each
  time), what they get (everything, or the windows and panes you pick)
  and whether they watch or type. Who sets the size of the panes is
  part of each share: by default the person joining. Each share can be
  turned on and off on its own, and off is a pause: its code, where its
  links open and what it gives all stay. The people in it are listed
  under it, to disconnect. Allowing someone who asked can remember their
  key for that share alone. A name is optional: kakel makes one up from
  what the share gives, such as "alpha" and 1 more, and keeps it once
  someone joins. New Link shows a one-time link and copies it, turning
  the share on if it is off; it opens in a web browser, or in kakel.
  While the relay is still reaching a share just turned on, New Link
  waits for it, up to 15 seconds. What a share picked from a layout
  comes back to it when kakel starts again.
- **People.** One list of the kakels you know, by their public key. A
  person's page says which shares let them in, Everything among them,
  and Remove Person… takes all of it away at once.
- **Joining a share from another kakel.** Connect to Another kakel…
  takes an address and a key, a relay and a code, or a one-time link.
  A saved share lands in the Machines pane under Shared with you, on
  the same card a shared window gets: what you may do, the host's panes,
  the switch to leave, Arrange like and Follow. Its panes are ordinary
  panes. Everything, reached with your own key, stays a machine
  under Connected. A pane you may type in can be handed to your own
  agent.
- **A window shared with a link.** Share This Window… makes a saved
  share of one window, turns it on and copies a one-time link.
  Somebody with a web browser and no kakel opens the link and works in the terminals of one window with you,
  typing too if you allow it. The link works once, expires in 15
  minutes, and lets nobody in until you press Allow. They see that
  window's terminals and nothing else, the window whole at your size or
  sized for their page, as you choose. They follow your tabs until they
  pick their own, and a button takes them back. On a computer they can
  split, move and close tabs on their page as they like, for themselves
  alone, and Arrange like you puts yours back. You can also share one
  folder, for them to look at or to change, in a file manager on their
  page, with downloads and uploads; nothing above the folder is reached.
  On a phone they get a row of the keys its keyboard lacks, Enter among
  them, and can make the text smaller or larger.
  A chip, rings round the panes and the guest's name say who is there,
  the Window Log what they did with files, and Stop Sharing Window
  pauses it at once. It
  goes through a relay of yours, which carries what passes encrypted
  from end to end and serves a page signed with kakel's release key.
- **A share joined in your own kakel.** Any share's link, a shared
  window's or another's, joins in kakel too, not only the browser: paste
  the link into Connect to Another kakel…, the launcher or the palette,
  or start `kakel -join <link>`.
  On a computer with Windows or Linux, the guest's page has Open in
  kakel, which hands the link to kakel through a `kakel://` link. The
  share is listed in the Machines pane under Shared with you, and its
  panes are ordinary panes: split, tabbed, moved, saved in a layout and
  handed to an agent. Arrange like and Follow offer the host's
  arrangement without forcing it. The shared folder opens in a Files
  pane that downloads and uploads through the system's own dialogs, and
  opens files only in kakel's viewer. A host on another version of
  kakel is said so in plain words, with Open in Browser.
- **Through a relay, when neither can reach the other.** `kakel -relay`
  runs on a server with no screen. One relay list in the Sharing pane
  serves Everything, saved shares and Connect to
  Another kakel, each relay with the server it is reached through. A
  share reached through a relay gets a code, kept from one run to the
  next, and a kakel connecting gives the relay that code. Both reach it
  over WebSockets on HTTPS, which gets through HTTP proxies. The relay
  only carries bytes: the two kakels speak SSH through it, the keys
  allowed in are the same, and the host key is checked as for any kakel.
- **Your kakel network, in place of Tailscale.** Your laptop, desktop
  and `kakel -serve` kakels form a network of their own through a
  hub you run: in kakel itself, or on a server (`kakel -serve -hub`, or
  `kakel -relay -network-listen`). A signed
  roster says which kakels are yours; only a laptop or desktop with the
  admin key changes it, and the hub stores your shared config as
  ciphertext it cannot read. Create the network in Settings › Network,
  add a computer with a one-time invite and four words that both
  screens show, and every kakel shows
  the others as cards under Your kakels, opened with no code and no
  fingerprint. On a home network they connect directly. A machine can
  be shared with every kakel, or shown by one kakel that reaches it
  alone. A port on one kakel, as T3 Code, answers on another's
  localhost. A lost laptop is removed in seconds, keys and the hub's
  certificate are replaced in place. If every laptop and desktop is
  lost, a printed recovery sheet takes the network back from any
  computer that is left, or from a backup file. Kakels saved before
  move to their cards after one yes, matched by host key, keeping
  names, folders and kept tunnels. A portable copy joins as a kakel of
  its own. Share links stay on the relays, the web servers for browsers: the hub
  answers your kakels and phones alone.
- **Joining your network, every way.** An invite is a
  `kakel://network` link, a QR code and one line of text, all on one
  page. A new computer joins on one page: the invite, a passphrase for
  its secrets and what it shares. The launcher (*Join Home*), a link and
  `kakel -network-join` open that page filled in. On a server, `kakel
  -serve -install -network-join` does it all, and `kakel -network-leave`
  takes it out of its network again. You pick the four words
  that the new computer shows among three sets, and a wrong pick lets
  nobody in. Either computer can restart meanwhile, and goes on where it
  was. A spent invite says whether it was used or closed.
- **More than one hub.** Settings › Network › Every hub, in order adds a
  hub with its claim token, replaces a hub's certificate and removes
  one. Your kakels try the hubs in order, and so does `kakel
  -relay-pipe <name>` for plain ssh. `kakel -relay -check` tests a hub
  from outside, and `-install` (with `-system` and `-name`) writes its
  systemd unit.
- **Direct at home, found by itself.** The hub tells your kakels its
  LAN addresses, so a kakel at home goes direct even when the roster
  names the hub by a public name. Settings has a switch for it, and a
  headless kakel takes `kakel -serve -home`. On Linux and Windows.
- **Your keys follow you.** kakel keeps a marked block in
  `authorized_keys` on each shared machine (and the Windows
  administrators file), holding your kakels' device keys and the keys
  you list, with a tick per server kakel. Forward agent on a kakel's
  card carries your SSH agent there, and the shells `kakel -serve` holds
  keep one `SSH_AUTH_SOCK` across connections. Both ends sign only SSH
  sign-ins, never the vault's challenge.
- **Keys while your laptops are closed.** A desktop left on lends its
  keys: Off, Ask each time (the question names the server signed in
  to, with Allow, or Allow anywhere for 10 minutes) or Without asking. The key stays on
  the desktop. Or a key is carried, sealed, into another kakel's own
  vault, with its risk said beside the tick, and kakel says to replace
  it when that kakel is removed.
- **Ports and machines for headless kakels too.** `-offer-port`,
  `-use-port 'nas/T3 Code'`, `-show` and `-home` give a `kakel -serve`
  what Settings › Network gives a desktop. Each flag is the whole list
  it manages. `-home` and `-use-port` leave choices made in Settings
  alone.
- **Phones, through the WireGuard app.** A phone needs no kakel and no
  account: it scans one QR code per hub. The hub speaks
  WireGuard itself (`-wireguard-listen :51820`), with no root and no
  network interface. Add a phone tries each hub's tunnel from outside
  and from here before it shows a code.
- **Only the services you pick.** A phone reaches the phone addresses and
  nothing else: each is an address in the tunnel for one port a kakel
  offers, as `10.98.99.2:3773`. You pick the hubs that carry each one,
  with the risk said beside them. The rest of the phone's traffic goes
  out as before.
- **A start page on the phone.** `http://10.98.99.1` lists the services,
  with a green dot where the kakel is on the hub, and opens a pairing
  link made for the computer's own address. A service that can't be
  reached answers with a page that says why.
- **Phones kept in order.** Settings › Network shows by which hub each
  phone came in last, and when. A phone can get its codes again, a new
  key, or be removed, which stops its key on every hub. Names, as
  `t3.desktop.kakel`, are a switch.
- **Tunnels for plain ssh.** `ssh -N -L`, `-J` and `-W` work against a
  kakel with Everything on, with the keys it allows. The user name
  picks where the tunnel goes out from: its machine, or a machine saved
  there, connected to on the way when nothing has to be asked.
- **Working in a shell that is already running over there.** The other
  kakel says what it has open, and choosing one of those rows opens a
  pane here on the program that is already running there, starting with
  the screen as it stands. Both people see it and either can type. It
  keeps running over there when this kakel disconnects. A pane already
  watching something comes forward rather than opening a second one, and
  the row says when somebody elsewhere is reading it.
- **The files of another kakel's machine.** The same connection carries
  them, as SFTP on a channel of its own, so a file manager pane on that
  machine costs no second login. A kakel that would rather not offer its
  files refuses the channel by name.
- **The machines beyond another kakel.** The servers it is connected to
  get a heading each under its name, and their plus offers what a server
  of your own does: a terminal, a command, files and its saved folders,
  a tunnel or SOCKS proxy, its connection log, and Disconnect, which
  asks that kakel to close its connection. Each rides the one connection
  to that kakel. A tunnel through it listens here; a remote forward
  needs a connection of your own. An
  agent handed a pane out there works in it as in any other.
- **Panes shared with an agent.** Set the panes up -- through whatever
  machines, as whatever user, with whatever credentials -- put them in a
  share, and give a program you are talking to the one code for it. The
  code is the whole of what lets it in, and with it the agent can read
  those panes, type into them, and wait for them to settle. It reaches
  no other pane, no connection of yours and no file except through the
  panes you shared. Add a pane while it works and it is there the next
  time the agent asks what it has; take one out and it is gone at once.
  So "set this up across three machines" is one code and one prompt. It
  is a narrow way in rather than a fence around what follows: what it
  types goes into live shells running as whoever you set those panes up
  as, and they do whatever those shells do — in your panes, in front of
  you, and you can take them back. Each pane ticked starts Read only.
  Nothing listens until you turn the share on or tick a pane, the port
  is on the loopback address, and turning the share off makes the code
  useless at once.
  `kakel -mcp` is the Model Context Protocol server the agent runs;
  it holds no credentials and reaches nothing until you give it a code.
  The agent can run on another kakel of your network too: tick that
  kakel for the share, and the code works there. The panes stay here,
  and this kakel decides each request.
- **One machine reached through another.** A saved server can say it is
  behind another one. The second connection is carried inside a channel
  of the first, so no local port is opened for it and nothing else on
  the machine can use it. Closing the one in the middle closes what
  rides on it. A saved server can be behind another kakel too, reached
  directly or through a relay: that kakel opens the stream from its own
  machine, so a server on that machine's network is reached from
  anywhere the kakel is.
- **Tabs in each pane.** A window is split into panes, and each pane
  holds tabs, as an editor's do. A window's tabs stand in the title bar,
  even with only one tab, so a lone pane can be dragged by its tab to
  another window. In a split, the bars along the window's top are its
  title bar, the left one after the menu button, the right one before the
  window's buttons, and the room after their tabs moves the window; a bar
  lower down stands over its own pane. Click a tab to show it.
  Middle-click it, or click its ×, to close it. Ctrl+PageDown and
  Ctrl+PageUp go to the next and the previous tab of the pane with the
  keyboard, and Ctrl+Shift+PageDown and Ctrl+Shift+PageUp move the tab.
  Drag a tab along its bar to move it, onto another bar to join those
  tabs, in this window or another. Drop it on a pane: near an edge it
  splits the pane on that side, and in the middle it joins its tabs. Let
  it go outside every window and it opens a window of its own.
- **Windows with names.** Give a window a name with Rename Window…, or
  with F2 on its row in Machines, also a window of another of your
  kakels. The name is kept where the window is, and shows on every kakel
  of yours and to no guest.
- **Windows of your other kakels from anywhere.** The palette and the
  launcher list them by name, also of a kakel that is not connected.
  Pick one, and kakel connects, finds the window and shows it, or offers
  the others if it has gone.
- **Maximize a pane.** Double-click a tab, or press Ctrl+Shift+M, and its
  pane fills the window, the others sliding away. Double-click it again,
  press the same key, or click the button at the end of its bar, and they
  slide back. Asking for another pane puts them back too.
- **In the tray, and one kakel at a time.** kakel shows an icon in the
  system tray, whose menu lists this computer and every saved server,
  each with Terminal, Files and the rest, and Machines, New Window,
  Secrets and Quit kakel. They work with no window open. Closing the
  last window leaves kakel running there; Exit, or Quit kakel, ends it.
  Starting kakel again, from a shortcut or a shell, hands its command
  line to the kakel running, which opens a window for it in the folder
  it was started from. `KAKEL_ALONE=1` starts one of its own. Settings ›
  General › Show kakel in the tray turns the tray off, and with it kakel ends with its last
  window, as before.
- **A launcher from any program.** Shift+Win+K on Windows, and
  Ctrl+Alt+K on Linux under X11, opens a small window over everything
  that finds a machine by its name as you type, and once you type, the
  shells here by name (`cmd`, `wsl`, PowerShell), files on any machine
  or in a WSL distribution, your saved commands, and the Machines,
  Secrets and a new window. Enter on a machine opens what you
  opened there last since kakel started, a terminal at first, in the
  window you last worked in; Tab lists the rest, as Files and, while
  connected, the Connection Log, and Escape goes back and then closes
  it. Files from the launcher or the tray open in a new tab of that
  window; Settings › General › Files open in can split them beside its
  file manager instead, or give them a window of their own.
  Settings › General › Launcher key sets another key with Ctrl, Alt or Win in
  it, or none; kakel says so if another program has it. Open Launcher,
  on the Machines menu and the tray's, opens it anywhere, and so does
  `kakel -launcher`, for a key bound in the desktop's own settings
  where kakel can take none, as under Wayland.
- **Tool windows.** View › Open Machines Window and Secrets › Open
  Secrets Window give those panes a window of their own. Tab › Tab to
  New Window does it for the tab in front. In a window that holds only
  the Machines pane or the secrets, a pane you open opens in the window
  you last worked in, and that window comes to the front. A pane you ask
  for again is shown where it is. A secret you type goes to the terminal
  you last used, in whichever window.
- **Layouts: a window saved, to open again.** File › Layouts › Save
  Layout… writes the window in front down under a name: its splits and
  tabs, where it stood on the screen, and for each terminal, command and
  file manager the machine, shell or profile, folder and command it
  runs. Opening a layout, from File › Layouts, the palette, the launcher
  or File › Layouts › Manage Layouts, opens a new window in that shape
  and starts every pane afresh: nothing that ran is kept. Each server is
  connected to once for all its panes; one that cannot be reached fails
  only its own panes, which say why and offer Retry. A pane through
  another kakel is kept too, by that kakel and the machine beyond it: it
  is connected to once, and a pane the layout opened there that is still
  open is watched again, program and screen as they are; otherwise a new
  one opens, in the same folder on that kakel's own machine. Closing it
  here leaves it open there. A terminal can hold start lines, which kakel types into its shell as the layout opens it,
  one at each prompt, so they land in the shell's history; anything
  typed or pasted into the pane cancels the lines left, except the
  answer to a password question. Start Lines… on a layout's card in
  Manage Layouts draws the window across the dialog, each pane where it
  stands, and gives the terminal picked an editor for its lines,
  coloured for its shell and marking a line written for another one;
  the card counts the lines its terminals type. Two windows can give
  lines to two terminals of one layout, and a window saved over its
  layout keeps the lines given since. A window opened from an older
  save of the layout, before another window was saved over it, keeps
  the lines it has. A layout can open as
  kakel starts, and be given a key in Settings › Shortcuts. Tool panes
  such as Settings are left out; so are readers and tunnels, and saving
  names those.
- **Splits that ask in place.** Split Right and Split Down split at
  once, and the new half offers what goes there: `+ Terminal`, one
  button for each shell here and each machine, `+ Command…`, and small
  live images of the other panes, to move one in. Escape gives the
  half back.
- **Typing in every pane of a split at once.** Pane › Type in All
  Panes sends what is typed to every terminal in the split on screen,
  each showing its cursor, for the same command on several servers. A
  chip in the title bar says so while it is on, and its × turns it
  off.
- **A file manager in a pane.** The file manager is a pane like a
  terminal: split it beside a terminal, put it in a tab, dock it, or drag
  it to another window, and it keeps its folder, its history and what is
  selected. It takes kakel's theme. Open one from Files on a machine's
  card, beside the file manager in front, or with New File Manager Window
  in a window of its own; a folder opened from Windows opens in one too.
  Its places are the machines: this computer's folders, and each saved
  server under Machines, connected to when you go there. Its menus sit
  behind the button left of Back. Copy, cut and paste work between
  folders and between machines, as kakel's background copies, and a drag
  does too, from Explorer or another program as well. Files on a machine
  with exactly one saved folder open at that folder; with none or
  several, at home. Its dialogs, such as a rename or a name that clashes,
  cover the pane alone, so the terminal beside it keeps working. Its own
  keys work while it has the keyboard, and `Ctrl+Shift` keys stay
  kakel's. A pane narrower than 860 pixels folds its preview away.
- **A viewer for a file, without a shell.** Space or View in the file
  manager, or Ctrl+click on a path in a terminal, shows a file over the
  window, on this machine or on a server: code coloured for some forty
  kinds of file, Markdown rendered with its source a click away, and
  anything else as its bytes in hex. It reads the first 4 MB of a file,
  and only a file: never a device or a pipe. A Markdown document loads
  nothing it points at, and its links open in the browser only when
  they are web addresses. The file manager's preview colours code and
  renders Markdown the same way.
- **A reader for a terminal's scrollback**, from Find in Scrollback,
  that works the way `less` does: a page at a time, "/" to search, "n"
  and "N" for the next match and the one before, ":" to go to a line,
  and Ctrl+H for a hex dump.
- **A strip beside the file**, where a code editor puts its minimap and
  doing the same job: the shape of the whole file at once, drawn in
  pixels, the pane's place in it as a box, and a click or a drag to go
  there. A log's strip is wider and marks how bad each part got, so one
  error in a thousand quiet lines is found by looking rather than by
  scrolling. `Ctrl+M` turns it off.
- **A log of JSON lines read as a log.** A file whose lines are JSON
  objects is laid out in columns -- the time, the level, the message,
  and the rest of the fields after it -- with the level coloured for
  what it means. It turns itself on for a file that looks like one, and
  `Ctrl+J` puts the JSON back. Every logger spells the fields
  differently, so `time`, `ts`, `@timestamp`, `level`, `severity`,
  `msg` and `message` are all read.
- **Links and file paths in the output.** Ctrl and a click follows a
  link a program declared with OSC 8, an address written out in the
  text, or a file the output named. Holding ctrl marks what is under
  the pointer and writes where it goes along the bottom row, because a
  program can put any address under any words. A file opens in the
  viewer and a directory in the browser, at the line a compiler named
  when it named one. A path with a space in it counts when it is in
  quotes, as in "My Notes/todo.md", with a line named inside the quotes,
  after them, or the way Python names one: `"my file.py", line 12`. A path is checked against the disk
  before it counts as a link, so a run of characters naming nothing is just
  text. It works on a server too: the machine at the far end is asked
  over the connection the window already has, and what it says is kept,
  so a path lights up a moment after the pointer reaches it. A relative
  name needs the shell to say where it is, which kakel sets up
  itself; see **Shell integration** below.
- **The files inside WSL.** Every distribution installed is a line on
  the plus for this machine, and the browser reads it like any other
  directory: Windows serves them on a share, so nothing of kakel's
  own is needed. A file dropped on a WSL pane lands in the directory
  that shell is in, on the same share.
- **An image a program put in its output.** OSC 1337, the sequence
  iTerm2 made and the terminals after it copied. The pane holds the
  image on the line it landed on and it scrolls with the text, on a
  layer of its own. It travels to a window watching the pane: a screen
  is sent as the escape sequences that draw it, so the images go the
  same way. Only an inline image is taken -- the same sequence asks a
  terminal to save a file, which a pane should not be able to make this
  window do. An inline image that can't be shown leaves a line saying
  why, such as "[image not shown: it is over 16 MB]".
- **Files dragged into a pane.** They land in the directory the shell
  said it was in, and nothing is typed: the file is already where the
  program is looking. The window says when it has arrived. A pane on a
  server has the file copied there first, with a row saying how far it
  has got. A shell that has not said where it is leaves nowhere to put
  the file, and then the path is typed instead.
- **File work in the background.** Copying, moving and deleting, on one
  machine or between two, with how far along it is and a way to stop it.
  A name that is already there is asked about — replace, skip, rename, or
  stop — and never decided alone. A file is written beside its name and
  moved onto it at the end, so what is at that name is either the file
  that was there or the whole of the new one, never half of either. Every
  failure stops the job and says why: half a directory that says it
  worked is worse than one that stopped.
- **Tunnels you can find again and look inside.** Clicking a tunnel's
  row opens a pane for it: what it has been doing, a way to watch what
  goes through it, and the button that closes it. Watching is off
  until asked for, because a tunnel carries whatever it carries. A
  tunnel can be kept the way a command can, and each one kept is a
  line on the palette. One kept with Connect automatically opens
  whenever its machine connects. kakel connects to a saved SSH server
  with such a tunnel as it starts. When the connection drops, kakel
  connects to the machine again by itself and opens the tunnel again.
- **Tunnels.** A port here that stands for a service over there, a port
  over there that stands for one here, or a SOCKS5 proxy that reaches
  whatever it is asked for as the far machine sees it. A tunnel with no
  address of its own listens on that machine only, and one that would
  let the rest of the network through asks before it opens — as does
  every remote forward, because where the far machine really binds it is
  the far machine's decision. The panel shows what each is carrying: how
  many streams, how fast, and how many failed.
- **A Machines pane.** `Ctrl+Shift+L` opens it in a tab of its own, or
  goes to it where it is; drag its tab out to give it a window of its
  own. It lists every terminal, file manager pane, tunnel and transfer, in every
  window, under the machine it is on with this one at the top. A click
  on a row in another window brings that window to the front. Every
  saved server is on it whether or not anything is connected, and every
  machine carries a plus that drops a menu of what can be opened there.
  Quick Connect and Add Server are along its top. A row's hand-drawn kind icon is coloured for what it is
  doing — green for open, brightening and dimming while bytes are going
  past, grey once it has finished — and a machine's own heading carries a
  dot in the same colours, as does a row in a pane too narrow to draw an
  icon. The row of the pane last worked in is lit. A server not saved
  is connected to with Quick Connect, and listed, marked "quick", while
  anything is open on it. Nothing polls: the row is worked out afresh
  each frame from when the last byte went by, so an idle list redraws
  nothing at all. `Ctrl+Shift+B` opens and closes it.
- **Machine folders.** Saved servers go in folders, and folders go in
  folders. Add › New Folder… creates one. A machine's menu, or `M` on
  its card, moves it to a folder, and so does dragging its card onto
  the folder, in the pane or on the rail. A folder's heading drags into
  another folder the same way. A folder's heading expands and
  collapses with a click, `Enter` or the arrow keys, and says how many
  machines it holds and how many are on. Its ⋯ menu renames, moves and
  removes it, and a removed folder can be put back with Undo. Wide, a
  rail down the left shows Connected, Jump hosts, All machines or one
  folder. A server that only carries connections to others shows small,
  as one line, while nothing is open on it. `J` on a card, or its menu,
  sets its size by hand. The folders are saved in the settings file.
- **Arrange folders on the rail.** Right-click a folder there for New
  Folder Inside, Rename, Move to…, Move Up, Move Down and Remove Folder,
  or the empty room for New Folder. A new folder is a row with its name
  to type. Double-click a folder, or press F2, to rename it in its row.
  Drag one onto another to put it inside, or between two to put it there.
  N, Delete, M and Alt with the arrows work as on a folder's heading.
- **Machines are saved.** A machine you add gets a line on the Machines
  menu and an entry in the palette, kept in a JSON file under the OS
  configuration directory. It holds no secret and never will. A list
  that cannot be read is reported and is never written over, because a
  file nobody could parse is still somebody's list of servers.
- **Secrets are asked for where you work.** A key passphrase, an account
  password, the secrets' passphrase and a one-time code each open in a
  small window of their own, over the other windows and with the
  keyboard in the field, so one asked for from a file manager pane is
  typed right there. Enter answers, and Escape or closing
  the window cancels. Several wait their turn, one window at a time. A
  passphrase that does not open the key is asked for again, with no
  limit, and the window says the last one did not work; Cancel stops
  the asking. An unlocked
  key is kept in memory until the window closes or Lock SSH Keys is
  chosen, and never written anywhere, so the second connection to a
  machine asks nothing.
- **Unknown host keys are shown, not assumed.** A host that is not in
  `known_hosts` gets a dialog with its fingerprint, and only an explicit
  yes records it. A key that does not match one already recorded is
  refused with no button to press.
- **The SSH agent is carried only where you say.** "Forward this
  computer's SSH agent to it" in the server dialog lets that machine
  reach the agent running
  here, so a jump onward from it signs with the keys held here and no
  key is copied over. It is off until you turn it on, per machine, and
  while it is on anyone who is root on that machine can sign with those
  keys for as long as the connection is up. A machine that will not
  carry the agent opens no pane, rather than opening one that quietly
  has no keys.
- **Drawn by gunim.** The window is drawn on the GPU by gunim, a
  pure-Go GUI framework by the same author. It loads OpenGL at run time,
  and presents through DXGI on Windows.
- **A theme editor.** Edit Theme, in Settings › Appearance or the
  palette, opens gunim's theme editor in a tab, on the theme the window
  is drawn in. The cursor comes first: it glides along a line, or jumps.
  Then the motion, the accent and other colours, and how round things
  are; All values lists every value gunim and kakel theme, to search.
  A change shows as it is made, and is kept in `themes.json` under the
  theme's name, built-in themes too.
- **The window opens where it was.** Its place and size, and whether it
  was maximized, are kept from the last run. A window whose screen has
  gone opens on one that is there.
- **Damage tracking.** Writing a cell that already holds the same
  content does not dirty its row, and only the rows that changed are
  passed on to be drawn.
- **Wide characters and combining marks.** CJK and emoji take two
  columns; a base character and its marks share one cell. Emoji are
  drawn from the system's emoji font, in colour.
- **Box drawing that joins up.** The box and block characters are drawn
  in code at the exact cell size, so framed TUIs have unbroken lines.
- **A real key pipeline.** Press, release and OS repeat with modifiers,
  correlated with the text they produced, encoded to the bytes a program
  expects — including application cursor mode, which vim and readline
  need.
- **Mouse, selection and clipboard.** Programs that ask for the mouse
  get it; hold Shift to select text anyway. Drag to select, Alt+drag for
  a rectangle. A program may copy text with OSC 52, as an editor over
  SSH does, up to 4 MB; asking to read the clipboard is never
  answered.
- **A window log.** Help → Window Log shows what the window did: when
  it started, each pane opened and closed, how a shell ended,
  connections made and lost, Everything turned on and off, windows
  shared with a link, the guests let in or refused and what they did
  with shared files, and every failure
  a pop-up told of. It keeps the last 2,000 lines, until the
  window closes. Find in Scrollback searches it, and a connection log,
  as it does a terminal.
- **A crash log.** Should kakel crash, what it said as it died is kept
  in `crash.log`, in `%LOCALAPPDATA%\kakel` on Windows and kakel's
  settings folder elsewhere, under the version and when it started.
  The next kakel to start shows it in a window of its own, to copy, or
  to report as a GitHub issue filled in with the version and the trace.

![selecting text with the mouse](docs/selection.png)

![vim running on the alternate screen](docs/vim.png)

## Telling a program which terminal this is

`TERM` names a kind of terminal and every terminal borrows the same few
names, so a program reading it learns nothing about this one. Kakel
says which it is in two ways:

- **`TERM_PROGRAM` and `TERM_PROGRAM_VERSION`** in every pane it starts.
  A pane in a WSL distribution gets them too: a Windows variable does
  not cross unless `WSLENV` names it, and kakel adds the two names to
  whatever is already carried.
- **XTVERSION**, `CSI > q`, answered with the same name and version.
  That is the way of asking that survives ssh and tmux, where an
  environment variable does not.

Both say `kakel`, which is true and which no program has heard of
yet. TERM_PROGRAM in Settings › Terminal changes the
name to a terminal a program does know, which is how to make one show
images before it has heard of this one. It may then send the rest of
that terminal's sequences, and whatever kakel does not read lands on
the screen as text. That is the trade, and it is why the honest name is
the default.

## Shell integration

A shell is a separate program, and kakel only sees the bytes it
prints. So it cannot know which directory the shell is in, or where one
command's output ends and the next begins, unless the shell says so. The
shell says so by printing escape sequences nobody sees: OSC 7 or OSC 9;9
for the directory, OSC 133 around each command.

Kakel sets this up itself. As a shell starts it types a few lines in,
the way you would type them, and then clears the pane. There is nothing to
install and no profile to edit.

- **On this machine it is on**, and "Shell Setup" on the Machine menu
  turns it off. It is invisible: kakel
  builds the lines for whichever shell the pane runs. A profile gets it
  only when it runs one of the shells in the table below.
- **On a server it is off**, and "Let kakel follow the shell's folder
  and commands" on a profile in the server's settings pane turns it on
  for that profile, Login Shell included. It is off because the lines
  go into whatever login shell that account has. bash and zsh
  understand them; fish, a device CLI or a menu would answer with an
  error.
- **Another kakel is never set up from here.** The window over there
  starts the shell and applies its own answer.

A program can say things of its own through the same channel. A
message (OSC 9) goes on the pane's row in the Machines pane, into the
window's log, and up as a Windows notification, so one that arrives
while you are looking elsewhere is still seen. How far along it is
(OSC 9;4) goes on the row.

Not a dialog: a dialog takes the keyboard, and anything that can write
to a pane could send one of these one after another. For the same
reason there is one pop-up every two seconds at most, and the ones
left out are still on the row and in the log. The notification is a
balloon in the notification area, which Windows 10 and 11 turn into a
toast and a line in the action centre. The icon appears the first time
a program asks for one and goes when the window closes.

A program may also ask what colour something is drawn in: the text
(OSC 10), the background (OSC 11), the cursor (OSC 12, the text's
colour, which it is drawn in) or one of the 256 palette entries
(OSC 4). All are answered, which is how a program works out whether it
is on a dark theme and picks a colour that will show against it.
Setting a colour is not: the colours are the window's theme, and a
pane left unlike every other one would have nothing to put it back.

What each shell is told:

| Shell | Directory | Command marks |
|---|---|---|
| PowerShell, pwsh | OSC 7, wrapping the prompt already there | yes, with PSReadLine |
| bash, zsh, WSL, Git Bash, a server's login shell | OSC 7 | yes |
| Command Prompt | OSC 9;9 | no |
| A profile running any other program, such as nushell or ssh | none | no |

The Command Prompt builds its prompt out of what `cmd.exe` substitutes,
and none of those pieces makes a URL, so it sends the plain path that
Windows Terminal uses. It has no hook for a command starting or ending.
