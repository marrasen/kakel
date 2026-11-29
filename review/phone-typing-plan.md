# Plan: typing on an iPhone, and the keyboard's glide

Asked for on 29 November 2026, after v0.12.2-beta.24.

## What was found

1. **An iPhone loses letters typed fast** in a shared window's terminal.
   Android does not. Nobody has an iPhone to try it on here.
2. **The terminal zooms out and snaps back** as a phone's keyboard opens,
   with Size for: The guest.

## Why

1. For a terminal, gunim's web driver reads each letter out of its hidden
   text field and then empties the field from code, on every key
   (`driver/web/text.go`, `typedAsItComes`). Android's keyboard sends its
   keys as "Unidentified" and only the field's text counts. An iPhone's
   keyboard sends the key and keeps its own copy of the field's text, and
   a field emptied under it has to be caught up with. Letters typed in
   that moment can be lost, as input-masking libraries have found on iOS.
   This is the likeliest cause, not a proven one.
2. The keyboard makes the pane shorter at once. The screen still has the
   rows it had, so `termview.Term.Layout` draws a screen bigger than its
   pane shrunk to fit. A quarter of a second after the keyboard stops,
   the page says the new size, the host resizes the program, and the
   screen is its own size again.

## Steps

### 1. Typing on an iPhone or iPad (gunim, driver/web)

- Where a window keeps no text, as a terminal, and the device is an
  iPhone or iPad: text typed comes from `beforeinput` (`insertText`), and
  the browser is stopped from putting it in the field. The field is never
  written from code while typing.
- What cannot be stopped (`cancelable` false) or is composed by an input
  method goes as now. Android and desktop browsers go as now.

### 2. No zoom while the size is on its way (kakel, termview and guestview)

- A screen this page sizes is never drawn shrunk. While it is bigger than
  its pane, it is drawn at its own text size, cut at the pane's edge, with
  the cursor's row in view: the rows the program keeps when it is made
  shorter.
- When the new size comes, the screen stands where it stood. Where the
  program kept other rows, the lines glide to their place.
- When the pane grows (the keyboard closes), the screen keeps its place at
  the top, and the new rows come in below as the program has them. Lines
  a program brings back from its history glide down to their place.
- A screen sized by the host, or fitted, is shrunk to fit as now. So is
  one in a pane smaller than the least a program is given (20 columns by
  3 rows), whose own size never comes.

Each step is a pull request: an agent writes it, another reviews it,
findings fixed, CI green on Linux and Windows, then merged. Step 2's pull
request takes step 1's gunim. Then a beta.
