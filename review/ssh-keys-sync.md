# SSH keys sync with their passphrases

Issue #516, on top of the synced secrets of #473 and #474
(`secrets-versions.md`, part 15 of `network-from-nothing-plan.md`). A key file
and the passphrase that opens it become one item, **SSH key**, which syncs as a
password does. Every row of `secrets-versions.md` holds for it unchanged: an SSH
key is one more kind of item, and its key file is one more field of the item.

## The item

In the vault an SSH key is an item of kind `ssh-key`:

| Field | What it holds |
|---|---|
| `value` | the passphrase, "" for a key that has none |
| `key` | the private key file, byte for byte as it was on disk, still locked with that passphrase. In the sealed half, beside `value`, never in the list |
| `public` | the public key, as `authorized_keys` writes it, for the list to show the kind and fingerprint without reading the sealed half. Worked out by the vault from `key` at every write; never taken from another computer |
| `name`, `notes` | as for a password. `user`, `address`, `logins` and `file` stay empty |

The key and the passphrase are one value. They are written in one save, are
compared as one (the item's sum and "same content" both take `key`), and are
kept apart, kept on this computer only, removed and restored together. #517's
history will keep earlier versions of the item whole, so an earlier SSH key is
the earlier pair, never one half of it.

A vault file with an SSH key in it has version 2, as one that syncs does. A
released kakel reads version 1 only, so it refuses the file and drops nothing,
as it refuses a file that syncs today. That holds with syncing off too: the
file isn't kept at version 1 where it could be, as a key kept there that an
older kakel saved over would be lost. **Add SSH key…** says so before the
first one, where syncing is off: *Once your secrets hold an SSH key, an older
kakel on this computer can't open them.* The export has a `key` column at the end,
and kakel's import reads it back. An `ssh-key` row with no key is left out and
counted.

## The record

The record is the one of `secrets-versions.md`: no new kind, no new rule. The
item in the version gets the field `key` (bytes, base64 in JSON), which was
reserved for this. An item of kind `ssh-key` holds a key of 1 byte to 32 KiB.
`Check` refuses one without, and a record that doesn't pass `Check` is junk
(row 16), as any other. Two copies with other key bytes are other content, so
two changes made apart are both kept (row 6) and the second is named after its
computer, as for passwords. Each copy is a whole pair, so neither locks a key.

**Sizes.** The largest RSA key OpenSSH makes (16384 bits) is about 13 KiB
locked. A key file over 32 KiB stays on its computer, said as too large
(`NotSyncedLarge`), as a note over 60 KiB does. The passphrase and notes keep
their 60 KiB. In base64 a key of 32 KiB is about 43 KiB, so the largest version
is under the 192 KiB a version may be, and leaves room for #517's history.

## Who may be an SSH key

**Add SSH key…** asks for a key file. kakel reads that one file and nothing else.
It is taken when it is a private key that x/crypto/ssh reads: OpenSSH's own
format, or PEM (PKCS #1, PKCS #8, SEC 1); ed25519, RSA, ECDSA, and DSA where an
old file has one; with or without a passphrase. Where the secrets keep a
passphrase for that file (a `passphrase` item with `file`), it is taken with it,
and that item becomes the SSH key: one item, not two. Else the dialog asks for
the passphrase. Before anything is saved, kakel opens the key with the
passphrase, off the window's goroutine as OpenSSH's KDF takes a moment. A
passphrase that doesn't open it is said: *That passphrase doesn't open the key.*

Refused, each with a sentence of its own, at Add, at import and in the vault
itself:

- **The key that unlocks these secrets** (any of the vault's key slots): *This
  key unlocks the secrets, so it can't be kept in them.*
- **The network's admin keys**, and the device and host keys of its kakels:
  *This is kakel's own key for your network. It never leaves this computer.*
- **A carried key** (one kakel holds for another of the user's computers):
  *kakel carries this key for another of your computers, so it never leaves this
  one.*
- **Security keys** (`sk-ssh-ed25519@openssh.com`, `sk-ecdsa-sha2-nistp256@openssh.com`):
  the file holds only a handle, and signing needs the token. x/crypto/ssh can't
  sign with one: *kakel can't sign with a security key by itself. Keep using it
  through your SSH agent.*
- Phone keys and the vault key are not SSH keys, so no key file is one. They stay
  out as their kinds always did.

**An SSH key that comes from another computer is never refused**, also one of
the above. A refusal there would fight the sync: the item would stay out of the
vault file, and its edits wait for ever. It is taken as any synced item, so
nothing is lost, but kakel doesn't sign with it here. Its row says why. For the
key that unlocks this store, the row and a line over the list say: *This key
also unlocks your secrets here, and your other computers have it now. Add
another way to unlock them, and remove this key from them.* That is the sane
thing to do: the key is already on the others, and the user is the one who can
take it out of the slots.

## The passphrase items there are

Today a `passphrase` item with `file` opens a key file on this computer, and
doesn't sync. "All keys sync" makes those keys sync too, without kakel reading
more of `~/.ssh` than it does today:

- **While syncing is on**, before each settling (at unlock, after a sync, after
  an edit), each `passphrase` item with a `file` is made an SSH key, in place
  (the same item ID): kakel reads that one file, which it already opens with
  that passphrase to sign in, checks that the passphrase opens it and that it
  isn't refused, and keeps the bytes and the passphrase as one item. `file` is
  cleared: a key changed on another computer is no longer the file here, and a
  path names nothing on the others.
- **When syncing is turned on**, the question counts them: *Your 12 passwords,
  3 notes and 2 SSH keys go to …* Nothing is sent before that yes.
- One whose file is gone, doesn't read, isn't opened by its passphrase, or is
  refused, stays a `passphrase` item on this computer, as today. Its row says
  why it doesn't sync.
- A key in `~/.ssh` with no saved passphrase comes in only by **Add SSH key…**.
  kakel never looks for keys to bring in.
- **With syncing off**, nothing changes: a `passphrase` item stays one, and
  an SSH key added stays here until syncing is turned on. **Keep on this
  computer only** (in the row's ⋯ menu, while syncing is shown and off) keeps
  a key, or a key file's passphrase, out of the sync before it starts. Add SSH
  Key's own "Keep on this computer only" holds the same way, also where a
  passphrase was saved for that file before: while it adds, the file is held
  from a settling, which would make that passphrase an SSH key that syncs
  (`HoldAdoption`). One a settling made an SSH key just before is kept here
  where it hasn't gone out yet; where it has, the form says *it went to your
  other computers already*, and never that it stays here.
- **A key is kept once.** Adding a key the secrets keep already, by hand or
  by the settling, says *already in your secrets, as id_work*, and adds
  nothing. A passphrase whose key is kept already stays a passphrase.
- **The same key on two computers**, each making its file's passphrase an SSH
  key before it had the other's, becomes one SSH key at the next settling
  where both are here, and the passphrase is the same: the one of the lower
  record ID stays, so each computer keeps the same one (when each was made
  isn't the same everywhere: each computer keeps the time it first had it),
  or of keys not synced yet the one made first, with the other's logins, notes and earlier values, and its
  name in the notes where it had another. Where the passphrases differ, both
  stay: each opens a file somewhere, and a lost one would leave that file
  shut. kakel signs with the key once either way.
- **The join is in the sync** (row 49 of `secrets-versions.md`). The record
  of the key that goes ends as gone, on purpose: a version marked `joined`,
  with no item, that names the record it went into (`into`, always a lower
  one, so a chain of joins ends), made from the version it ends and that
  record, so two computers that join at once write the same one, as each
  keeps the lowest, and one that joins later or was away ends the same. It is no removal: nothing goes to Recently deleted, as the user
  removed nothing. Its pages keep their tombstones, and its values go on
  in the kept key's. An edit made apart on the key that went wins over the join
  as it does over a removal (rows 8 and 9): the key comes back with it, and
  is joined again at the next settling, the edit kept. A computer that has
  the join from another follows `into` to the record the key lives on in, and
  gives it the earlier values its copy has only here, not sent yet, whatever
  its passphrase is by now; no passphrase is compared. Kept here, they stay
  here; removed, they go to its Recently deleted entry. Where that record
  isn't here yet, the copy keeps its mark and waits, so a key given a new
  passphrase, or removed, after a join never comes back from a computer
  that was away. What was forgotten of either key stays forgotten, also on
  a computer that was away for the join.
- **Slow disks**: the settling reads each file only where it is a regular
  file, 2 seconds each and 5 in all, off the window's goroutine. A file that
  doesn't answer stays a passphrase for now, and the settling goes on.
- A password with `file` (a password that also opens a key) stays as today:
  on this computer. It is a password with logins, and making it an SSH key would
  change what it is.

The file in `~/.ssh` is read, never changed, moved or removed. kakel signs with
the store's copy from then on, and passes over the file (below).

## How kakel signs with them

At each unlock, and after each settling that changes an SSH key, the app opens
each SSH key it may use with its passphrase, in memory, and holds it in its key
ring (`remote.Ring`) under the name `secrets:<item ID>`: a name, never a path,
and no file is written. The ring is what kakel's connections, jump hosts, file
copies, tunnels, and the keys it lends to its other kakels already sign with,
so all of them find the store's keys there. When the secrets lock (by hand, by
the timer, or with Lock SSH Keys) they are forgotten. Opening a key is done off
the window's goroutine, once per version. Two items with one key (kept twice)
give one key in the ring.

A connection started just after an unlock, while those keys are still being
opened, waits for them up to 2 seconds, then goes on without them.

### The order keys are offered in

A server hangs up after a few keys it refuses (MaxAuthTries: 6 in OpenSSH,
less on some), so the order matters. Each key is offered once:

1. the key named for this server: its file where it needs no question, or
   the store's copy of it;
2. the key that let this login in last time, by fingerprint, noted in memory
   on this computer only;
3. what kakel offered before the secrets held SSH keys: the key files
   unlocked or with no passphrase, the usual ones in `~/.ssh` (a store's copy
   of one of them in its place), then the agent's;
4. the other SSH keys in the secrets;
5. the key files that need a passphrase, one question at a time, then
   keyboard-interactive and a password.

No key that asks a question goes before one that needs none, as before this
change. The one place a question comes before a key that needs none is as it
was before: a named key file that needs its passphrase is asked for before
the agent's keys, after every key in hand.

A server that hangs up for too many tries while keys are left is connected to
again, offering only those, at most twice more: OpenSSH since 9.8
(PerSourcePenalties) shuts an address out for a while once four of its
connections have failed to sign in, and three leave the user's own next one in.
No password is asked for while keys are left. Where the keys ran out with the
server's tries (as many keys as MaxAuthTries), it is connected to once more,
within the same two, for keyboard-interactive or a password where the server
allows them. The errors say what happened:

- every key offered and refused: the error for keys refused (*it no longer
  lets your key in*);
- kakel stopped connecting again with keys not offered yet: that, with what
  to do, to choose the key for this server under **Key file**, so it goes
  first. It isn't said to be keys refused;
- a password or keyboard-interactive refused: the server's own error, not
  keys refused.

The same goes through a jump host. Paths in a connection's log stay as before.

A key file is read only where it is a regular file, within 2 seconds, and its
`.pub` the same way: never a pipe, and a home on a network that hangs doesn't
hold anything up. None is read on the window's goroutine: the passphrase for a
key file is looked up by its public key read before (`PassphraseForKey`), on
the connection's own goroutine.

A key file, in `~/.ssh` or named for a server, whose public key the ring holds
from the secrets is not asked for: its public key is read from the file's clear
header or its `.pub`. A key file named for a server that isn't on this computer
is passed over, said in the connection's log, while the secrets hold SSH keys:
a server set up on the laptop with `~/.ssh/id_work` signs in from the desktop
with the store's copy.

With the secrets locked, a key file whose passphrase became an SSH key is
still found: by the file's public key (clear header or `.pub`), so connecting
with it asks to unlock the secrets, not for the key's own passphrase. The
hint that says so while locked is kept by the key's fingerprint, on every
computer the key has come to. Carrying the key to another kakel, lending it,
and the "its passphrase is in the secrets" label find it the same way.

A key this computer carried to another kakel of the network, and that the
secrets have synced since, is wanted: all keys sync. A carried key's own copy
there stays in that kakel's vault, and is never made a way into the secrets.

A synced SSH key is never made a key that unlocks the secrets: it would let
each computer it goes to open them. The dialog that adds a way in says so, and
leaves such keys out; a key kept on this computer only may be one. When the
ways in change, each key is looked at again.

kakel never gives them to the system's SSH agent, which it doesn't touch, and
so doesn't forward them: as for a key file unlocked in kakel today.

## Save as file…

Writes the key, as the item holds it (locked with its passphrase), to a path the
user picks: mode 0600, and on Windows locked to the user as kakel's other key
files are (`remote.writeWhole`, as Make Key writes them). It never writes over a file: where one is there it says so and asks
for another name. Nothing else ever writes an SSH key to disk.

## A new passphrase

**Edit** on an SSH key (its name, and a new passphrase) opens the key with the passphrase it has,
locks it again with the new one in OpenSSH's format (a PEM key becomes an
OpenSSH one, with the item's name as its comment), and saves both as one edit.
An old DSA key can't be locked anew by x/crypto/ssh, and is said so. That edit is one version, so the
others get the file locked anew with it, and still sign. A file elsewhere, in
`~/.ssh` or saved earlier, keeps its old passphrase: the dialog says so.

## After a computer is removed

The list of what it could read names the synced SSH keys first, in a group of
their own, each with: *Make a new key, put it on the servers that take this
one, and take this one off them.* Ticked by hand, as a key isn't changed by an
edit here.

## Removing an SSH key

Removing a synced SSH key removes it on every computer, those that made it
from their own saved passphrase too, and the question says so. Key files stay
where they are, on each computer: kakel no longer signs in with the store's
copy.

## Logs

No key, passphrase, name or path of a secret is logged. Every error shown is
logged too, by the item's ID and what went wrong.

## Tests

The five of the issue, with real sign-ins against `internal/sshtest` from two
kakels in one network (`app/sshkeysync_test.go`); records, rules and the stop at
any write with keys in them (`network`, `netmember`); the fuzzers
(`TestSecretsPlay` and the kept ones) with SSH keys among their items; each key
kind with and without a passphrase, OpenSSH and PEM, and sk refused
(`secrets/sshkey_test.go`); and the page on every frame, as the other view
tests. Rows 30 to 33 in `secrets-versions.md` name each.
