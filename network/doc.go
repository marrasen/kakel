// Package network holds the rules of a kakel network: which kakels are
// yours, what they may write, and how shared config is sealed so a
// relay can store it without reading it. It does no networking and
// draws nothing. The relay (#347), enrolment (#349) and sync (#351)
// build on it.
//
// The parts, and what each is for:
//
//   - Roster: the signed list of your kakels. Each Device has a role, a
//     device key (who it is), a network host key (pinned, so it is
//     reached without a fingerprint question) and a box key (which
//     receives the data key); no two devices share any of them, or an
//     ID prefix. A device's ID is DeviceID of its device key, and its
//     role never changes while it is in the roster: a demotion is a
//     removal and a new device. The roster also lists the admin keys, the recovery key
//     and recovery box key, the data key's epoch and check value, and
//     the relays with their certificate pins. Sign makes a version;
//     Verify accepts the next one only when an admin key or the
//     recovery key of the version before signed it and it is exactly
//     one up, so nobody else can add a device and nothing can go back.
//     The epoch never goes down, and the key check changes only with
//     it. Only the recovery key may change the recovery keys.
//   - Secrets: who may open the synced passwords, notes and SSH keys. It is in
//     the roster too: the secrets key's epoch and check value, the
//     vault key of each laptop and desktop let in, and the secrets key
//     wrapped for each and for the recovery code. A server never is.
//     See secrets.go, and netmember/secrets.go for how it is used.
//   - First rosters: Verify needs a roster held. A kakel's first comes
//     from Trust (the hash an invite carries), Recover (the recovery
//     code) or Sign (making the network); a roster that only signs
//     itself proves nothing.
//   - Forks: when two versions follow one version, the first held
//     stays, except that one the recovery key signed beats one it did
//     not (Fork). So the recovery code takes a network back from a
//     thief, or from an admin that signed a version of its own while
//     being removed. No fork drops a version the recovery key of the
//     version before signed (CheckDrop), so a code that was replaced
//     cannot roll the network back to before it was. The relay applies
//     the same rule.
//   - Format: a roster of a higher format is taken while the fields
//     this kakel knows check, and the fields it does not know are kept
//     and signed on, on the roster, each device and each relay.
//   - Invite: a one-use way in, for the role its maker chose. Its secret
//     derives the enrolment key (the relay knows only its public half,
//     to let the joining kakel in) and the key that seals the joining
//     kakel's Enrolment, so the relay passing it on can neither read
//     nor change it.
//   - Record: one item of shared config. The writer signs the record in
//     the clear (with its ID, kind and revision), and Seal then seals it
//     with the data key of the roster's epoch, with ID, kind, revision
//     and epoch as extra data, so the relay cannot move a record to
//     another ID or revision. The device that seals it signs the
//     outside too (the sealer's signature over ID, kind, revision,
//     epoch and a hash of the box), and CheckSealed checks that without
//     the data key: the relay runs it on every record pushed, so no
//     device can jam another's record with junk it cannot open. A
//     shared record is sealed by an admin device, an own record by its
//     owner (or an admin device once the owner left). An admin can seal
//     a shared record again under a new epoch and the writer's
//     signature still holds; a device seals its own records again
//     itself. OpenRecord checks all of it, and who may write what. An owned record's ID
//     starts with its owner's ID prefix (NewOwnID), so no device can
//     claim another's. A deleted record stays as a marker. Revisions
//     stop at MaxRevision. Unknown kinds and fields are kept: the signed
//     bytes are never encoded again, except when TakeOver signs a new
//     revision, and then the unknown fields go along.
//   - TakeOver: OpenRecord refuses a record whose writer has left the
//     roster. So removing a device goes with TakeOver, which re-signs
//     the records it wrote last under the admin device removing it, one
//     revision up. It refuses while the records held are behind the
//     heads held (ErrSyncFirst).
//   - Head: each writer signs the revisions of the records it wrote
//     last. Heads.Check catches a relay serving an old revision of one
//     record; a head counts only for records its writer may write, so
//     a stolen server cannot freeze others' records. Heads.Missing
//     lists what the relay is holding back.
//   - DataKey: the key records are sealed with, one per epoch.
//     WrapDataKey wraps it for a box key with HPKE (RFC 9180), for each
//     device and for the recovery box key. Rotating to a new epoch must
//     wrap the new key for the recovery box key too, or the recovery
//     code can no longer read the config: rotate with WrapForAll, which
//     wraps for every device and the recovery box key at once. HPKE
//     base mode does not say who wrapped a key, so a key is taken only
//     when it matches the roster's KeyCheck, which an admin signed.
//   - RecoveryCode: at least 128 bits on paper. It derives the recovery
//     key and the recovery box key, to take the network back and read
//     its config. The kakel that makes a code vouches for that roster
//     version with it, so Recover can tell the real roster from one a
//     relay made up. Recover trusts the relay only to hand over the
//     whole chain; see Recover for what a chain stopped short leads to.
//   - Store: the local copy, on disk under a directory it is given. It
//     keeps every roster version since the first it trusted, verified
//     on the way in and again when read, the newest copy of each
//     record, the heads, the wrapped data keys (checked), the recovery
//     vouch, the outbox of edits not yet sent and the invites this
//     kakel made. Every file is written whole with internal/newfile,
//     and never over another.
//
// JSON read from outside is read strictly: a name given twice, or a
// field's name in another case, makes the document malformed, so no
// two readers can take it two ways.
//
// When two kakels change one record, the later edit wins (Newer); no
// fields are merged. Accepting a record from a relay takes three
// checks: OpenRecord (sealer, signature, seal, who may write it), Heads.Check
// (not older than a head says) and Newer (it beats the copy held).
package network
