package relay

import (
	"os"
	"testing"

	"github.com/marrasen/kakel/internal/unhurried"
)

func TestMain(m *testing.M) {
	unhurried.Off = true
	os.Exit(m.Run())
}
