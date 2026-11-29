# Plan: the shared window on a phone

Asked for on 29 November 2026, after Marcus watched and typed into a
shared window from a phone's browser (v0.12.2-beta.22), with Size for:
The guest.

## What Marcus found

1. **No Enter key in the key row.** He wants Enter at the right end of
   the first row. Ctrl may move to the second row.
2. **The cursor lands in the middle after the keyboard closes.** With
   the phone's keyboard up he typed `dir` and Enter, then closed the
   keyboard. The page looked right, the cursor at the bottom. Up arrow
   then put the cursor in the middle of the screen, where it was while
   the keyboard was up, and what he typed went over the listing.
3. **Text size.** He wants to make the terminal's text smaller, to see
   more, or larger.

## Why the cursor jumps

Opening the keyboard makes the guest's terminal shorter, and the host
resizes the program to match. Output then scrolls lines off the top.
Closing the keyboard makes the terminal taller again. kakel's emulator
(`vt/buffer.go` `resize`, and `reflow` for a new width) pulls the lines
that scrolled off back onto the screen, and moves the cursor down with
them. On Windows the program runs in a ConPTY (Windows' pseudoconsole),
which does not: it adds blank rows below and keeps the cursor on the
row it was on. The two disagree. The next time the shell moves the
cursor to a row by number (cmd and PowerShell redraw the line on Up),
it lands on ConPTY's row, in the middle of kakel's screen.

The same happens on the host alone: make a kakel window shorter, run
something, make it taller.

The keyboard also slides in and out over several frames. Each step can
send a size, so one keyboard opening can resize the program several
times.

## Steps

### 1. The key row and text size (guestview)

- First row: Esc, Tab, Left, Down, Up, Right, More Keys, Enter. Enter at
  the right end, and wider than the others.
- Second row (folded out by More Keys): Ctrl, Alt, Home, End, PgUp,
  PgDn.
- Text size: pinch on a terminal, and Smaller / Larger in the second
  row. Remembered on the device. Where the page sets the size, a new
  text size gives new columns and rows.
- A size is said only once the keyboard has stopped moving, so the
  program is resized once per opening and once per closing.

### 2. A taller terminal over a ConPTY (vt, session)

- A terminal whose program runs in a ConPTY grows as ConPTY does: no
  lines back from history, the cursor on its row. That holds for a
  taller window and for a new width.
- How kakel knows: a local terminal on Windows, a kakel agent on
  Windows, and, for any other session, ConPTY's own opening sequence
  (`ESC [ ? 9001 h`, win32-input-mode) seen in the output.
- Every other terminal grows as now.

Each step is a pull request: an agent writes it, another reviews it,
findings fixed, CI green on Linux and Windows, then merged. Then a beta
and the relay on picard.
