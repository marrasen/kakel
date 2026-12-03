package serve

import (
	"bytes"
	"testing"
)

// Nothing the other end sends down a screens channel makes a reader hold
// more than the kind of frame may be, or panic.
func FuzzFrames(f *testing.F) {
	f.Add(typedFrame(1, []byte("hello")))
	f.Add([]byte{frameTyped, 0xff, 0xff, 0xff, 0xff, 1})
	f.Add(append(screenFrame(80, 24, []byte("\x1b[H")), frame(frameData, []byte("x"))...))
	f.Add(fitFrame(cells{80, 24}))
	f.Add(programFrame(true, 3))
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, of := range []frameMosts{screensToClient, screensToHost} {
			r := bytes.NewReader(b)
			for {
				kind, body, err := readFrame(r, of, nil)
				if err != nil {
					break
				}
				most, known := of[kind]
				if !known || len(body) > most {
					t.Fatalf("a frame %q of %d bytes was taken", kind, len(body))
				}
				if again := frame(kind, body); !bytes.Contains(b, again) {
					t.Fatalf("%q is not what was sent", again)
				}
				if kind == frameFit {
					if c, ok := readFit(body); ok && c != (cells{}) && !goodScreen(c.cols, c.rows) {
						t.Fatalf("a fit of %v was taken", c)
					}
				}
			}
		}
	})
}
