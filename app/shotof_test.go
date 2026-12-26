package app

import (
	"context"
	"errors"
	"image"
	"testing"

	"github.com/marrasen/gunim"
)

// lateFrame is a window whose frame comes at the ask numbered at.
type lateFrame struct {
	at, asked int
	err       error
}

func (f *lateFrame) Shot(context.Context) (*image.RGBA, error) {
	if f.asked++; f.asked < f.at {
		return nil, f.err
	}
	return image.NewRGBA(image.Rect(0, 0, 1, 1)), nil
}

// A frame that a busy machine draws late is waited for. A window that never
// draws, or can't, is said.
func TestAShotWaitsForALateFrame(t *testing.T) {
	late := errors.New("the window drew no frame")
	if img, err := shotOf(t.Context(), &lateFrame{at: 3, err: late}); err != nil || img == nil {
		t.Errorf("a frame at the third ask: %v, %v", img, err)
	}
	if _, err := shotOf(t.Context(), &lateFrame{at: 1000, err: late}); !errors.Is(err, late) {
		t.Errorf("a window that never draws: %v", err)
	}
	none := &lateFrame{at: 1000, err: gunim.ErrNoPixels}
	if _, err := shotOf(t.Context(), none); !errors.Is(err, gunim.ErrNoPixels) || none.asked != 1 {
		t.Errorf("a window with no pixels: asked %d times, %v", none.asked, err)
	}
}
