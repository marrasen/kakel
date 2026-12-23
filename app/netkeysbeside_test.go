package app

import (
	"context"
	"testing"

	"github.com/marrasen/kakel/network"
)

// Two programs on one folder, as kakel -serve beside the desktop's: one replaces
// the keys, and the other takes them on and serves and reaches with them, without
// a start again. Its device key, and so its fingerprint, is the new one.
func TestTheOtherProgramOnTheFolderServesWithTheNewKeys(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	twin := beside(t, lap)
	waitAll(t, "the twin in the network", func() bool { return twin.net.m != nil && twin.st.Network.In }, desk, lap, twin)
	// The twin takes no step while the laptop replaces its keys: else it may
	// finish the replacement itself from the next keys beside the old, and not
	// read what the laptop wrote after.
	release, held := make(chan struct{}), make(chan struct{})
	go func() {
		_ = twin.net.mu.Do(t.Context(), func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	was := lap.net.info
	lap.handle(NetworkReplaceKeys{})
	waitAll(t, "a question", func() bool { return len(lap.st.Asks) > 0 }, desk, lap, twin)
	lap.handle(AskAnswered{ID: lap.st.Asks[0].ID, Yes: true})
	waitAll(t, "the new keys", func() bool { return lap.net.info.Device != was.Device && lap.net.busy == "" }, desk, lap, twin)
	close(release)
	waitAll(t, "the twin on the new keys", func() bool {
		return twin.net.m != nil && twin.net.info.Device == lap.net.info.Device && twin.net.print == lap.net.print
	}, desk, lap, twin)
	if got := twin.net.m.KeysNow().Line(network.RoleAdmin).ID; got != lap.net.info.Device {
		t.Errorf("the twin serves with the keys of %s, not the new %s", got, lap.net.info.Device)
	}
}
