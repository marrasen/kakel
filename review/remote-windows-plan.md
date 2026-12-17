# Remote windows with names, remembered in the pickers, and folders in the rail

What was asked for:

- When a remote kakel has windows, their names can be changed from here.
- Remote windows show up in both quick pickers (the launcher and the
  command palette), also when the kakel is not connected: kakel
  remembers the windows since the last connection, connects, finds the
  window by its name and opens it when it is picked.
- The rail of the Machines pane: right click to create, rename and
  delete folders, double click to rename, drag and drop to arrange them.

Decided by the user: the name belongs to the kakel that has the window,
so every kakel of theirs sees the same one. A remembered window that has
gone is not made again: the ones that are there are offered instead.

Three pull requests here, 1 then 2 (finding a window by name needs names
that stay put), 3 on its own, with one in gunim before it.

## 1. A window's name

Today a remote window has no name: `app/mirror.go` `windowName` makes one
of its layout's name, else its tabs' titles, else its number, and numbers
(`a.nextWin`) start over with each run.

- `ownWin` gets `name` (given), and `called`, what it is called: the given
  name, else its layout's name, else "Window N". It is set once and
  stays until the user or the layout says otherwise. Names are unique in
  one kakel: a given name another window has is refused, and a layout
  open in two windows has the second called "Build 2".
- A window that shows another kakel's has no name of its own here.
- `serve.WindowLayout` gets `Name`, additive: always filled, unique, and
  `Mirror` for a window that shows another kakel's, so an empty name
  always means an older build. `Title` carries the given name or the
  layout's, so an older client shows a given name too. The protocol
  number does not change. A guest scoped to a share is told neither, and
  its `Title` is the layout's name only, never one the user gave.
- A window here that shows one there follows it by name once that kakel
  has started again, as windows are numbered afresh then.
- A new request, `rename-window@kakel` {window, name}, beside
  `reqArrange` and `reqEnd` in `serve/wire.go`, behind the same
  `ownsAll`. It wants an answer. An empty name goes back to the automatic
  one. An older host refuses it: "Update kakel there". An SSH answer
  carries only yes or no, so the client checks for a name taken before it
  asks.
- `kakel -serve` keeps the given name and what the window was called in
  `tabs.json` (`tabsWindow`).
- Intents: `RenameWindow{Window, Name}` for a window of this kakel's or a
  mirror (which renames there), `RenameServerWindow{Machine, Window,
  Name}` from a card.
- UI: right click and F2 on the window's row on the machine's card (not a
  double click: one click there opens the window), and "Rename Window…" in the palette and menu for the
  window in front. Dialog as `renameLayoutDialog`. The title bar, the
  All Panes switcher and the card's groups use the name; it fades across.

## 2. Remembered windows in both pickers

- Settings: a top-level map from machine id to the window names last
  heard, for saved kakels and kakels on the network. Top-level, as an
  older kakel keeps a setting it does not know there, and nowhere else.
  Not quick connections, not shares, not windows with `Mirror`. Written only from a layout really heard, and only when the set
  of names changes. Not emptied by a connection dropping, by a host that
  is quitting, or before the first layout. Names that go right after that
  kakel started again are held back a while, as it may still be bringing
  windows back. Dropped with the machine, by `removeServer`, on leaving
  the network, and for a kakel taken out of it once the roster is
  loaded; moved by `MoveMachineID`.
- One list in the app's state for both pickers: live where connected,
  else remembered. A line reads "Build", with "home · not connected".
  Found by window, by machine and by "window". Also in the machine's
  menu while it is not connected. The palette is built again as the list
  changes.
- Intent `OpenKeptWindow{Machine, Name}`:
  1. Mirrored here already: bring it to the front.
  2. Else open a window at once, with a waiting pane that looks as those
     of `app/layoutopen.go`: "Connecting to home…". Those run on saved
     panes, so this wait has a record of its own, with Retry, and Cancel
     as the pane closes.
  3. Connect: one way in for saved kakels (`dialInPlace`) and those on
     the network (`reachWindow`), which opens no tabs of its own. An
     attempt under way is joined; one that gave up is not waited for.
  4. Find the window by name, waiting up to `listWaitFor` (5 s) since the
     layouts may come after the first list, or be old. Turn the waiting
     window into the mirror.
  5. Failing to connect: why, with Retry. No such window: say so, offer
     the ones that are there, and forget the name.
- An older host sends no `Name`: use `Title`, else "Window N" by place.
- The waiting pane goes once the first pane of the window there is in.
  `leaveEmpty` must not close the window meanwhile, `syncMirror` must not
  keep the pane as a tab of its own, and no layout saves it.

## 3. Folders in the rail

The app has every intent already (`app/folders.go`), and the headings in
the grid have the menu, the keys and dragging. The rail
(`view/machinerail.go`, gunim's `Tree`) only takes drops into a folder.

- gunim `Tree`: a context menu callback with the row's key or none for
  empty space (pointer, Menu key, Shift+F10); renaming in the row, by
  double click and F2 (Enter saves, Escape cancels, an error stays up);
  rows that can be dragged; drops before, into and after a row, with a
  line that glides to the place, and scrolling at the edges. Follows
  `WIDGETS.md`, with tests on every frame.
- Rail: right click on a folder: New Folder Inside, Rename, Move to, Move
  Up, Move Down, Remove Folder. On empty space and All machines: New
  Folder. N, Delete and Alt+arrows as on the headings.
- Removing keeps what it does: contents move up a level, with Undo.
- `dropInto` serves the grid, and stays as it is. The rail has a drop of
  its own, of a parent and the folder to stand before, with places
  between rows only for folders. Below an open folder with folders in it
  means first inside. A machine's card still drops into a folder.
- The rail lists every folder, whether or not its group in the grid is
  shut.
- New Folder puts a row in the rail with its name to type; Escape takes
  it away again, and only Enter makes the folder.
- The menus of `view/folderacts.go` are tied to `*groupHead`; they serve
  both.

## Checked by

Wire compatibility both ways; a rename from another kakel; names taken;
`-serve` restarted; opening a remembered window connected, not connected,
connecting, asking for a password, gone, with late layouts, and on the
network; every drop position; every frame of each motion; screenshots on
a private Xvfb. USAGE.md, CHANGELOG.md, FEATURES.md.
