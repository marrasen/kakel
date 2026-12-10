package app

// lostTries is how many tries in a row have to fail, once a place on a
// relay has been had and lost, before the user is told: with the
// relay's waits between tries, about 48 s. A lid shut and opened again,
// or a network that comes and goes as the computer sleeps, loses the
// relay for a moment, and kakel has it back before that.
const lostTries = 6

// relayWoe is how a place on a relay is going, and the notice that
// tells of it not going.
type relayWoe struct {
	// reached says the relay has the place, and trouble why not.
	reached bool
	trouble string
	// had says the relay has had the place since it was started, and
	// fails how many tries in a row have failed since it last had it.
	had   bool
	fails int
	// shown is the key of the notice up for the trouble, "" for none.
	shown string
}

// relayHad notes the relay has the place again, and takes the notice
// of its trouble away.
func (a *app) relayHad(w *relayWoe) {
	w.reached, w.trouble, w.had, w.fails = true, "", true, 0
	if w.shown != "" {
		a.unpost(w.shown)
		w.shown = ""
	}
}

// relayLost notes one more failed try at a place on a relay, and tells
// the user, in a notice of title keyed by key: at once while the relay
// has not had the place since it started, and only once the trouble has
// lasted lostTries tries after that. One notice tells of it until the
// relay has the place again.
func (a *app) relayLost(w *relayWoe, key, title, why string) {
	w.reached, w.trouble = false, why
	w.fails++
	if w.shown != "" || w.had && w.fails < lostTries {
		return
	}
	w.shown = key
	a.post(Notice{Title: title, Body: why + "\n\nkakel keeps trying.", Kind: NoticeFailed, Key: key})
	a.problem()
}

// unpost takes away the toast showing with key, from whichever window
// shows it.
func (a *app) unpost(key string) {
	for _, w := range a.liveWins() {
		a.notices++
		a.st.Notices = append(a.st.Notices, Notice{ID: a.notices, Key: key, Close: true, win: w.id})
	}
	a.trimNotices()
}
