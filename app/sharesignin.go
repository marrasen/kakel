package app

import "github.com/marrasen/kakel/serve"

// goingSaid is what this kakel says of a window that sent it away on
// purpose, by the reason it gave, and "" for none it knows.
func goingSaid(why string) string {
	switch why {
	case serve.GoingStopped:
		return "Remote access was turned off there."
	case serve.GoingKicked:
		return "It disconnected this kakel."
	case serve.GoingRefused:
		return "It said no to this kakel."
	case serve.GoingUnanswered:
		return "Nobody there answered in time."
	case serve.GoingReplaced:
		return "This kakel connected to it again, from elsewhere."
	}
	return ""
}
