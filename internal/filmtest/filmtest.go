// Package filmtest films a test as it runs, for a person to look at what
// moves: each frame is kept as a picture, and ffmpeg makes them a film.
// It is for tests run by hand, with KAKEL_FILM naming the folder.
package filmtest

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Dir is the folder KAKEL_FILM names, and skips the test where it names
// none.
func Dir(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("KAKEL_FILM")
	if dir == "" {
		t.Skip("KAKEL_FILM names no folder to film into")
	}
	return dir
}

// Film is one film being made.
type Film struct {
	t      testing.TB
	dir    string
	frames string
	name   string
	n      int
	// ext is what the frames are: png, or jpg.
	ext string
}

// New begins a film called name, in dir.
func New(t testing.TB, dir, name string) *Film {
	t.Helper()
	frames := filepath.Join(dir, name+"-frames")
	if err := os.RemoveAll(frames); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(frames, 0o755); err != nil {
		t.Fatal(err)
	}
	return &Film{t: t, dir: dir, frames: frames, name: name, ext: "png"}
}

// Add keeps img as the next frame.
func (f *Film) Add(img image.Image) {
	f.t.Helper()
	out, err := os.Create(f.next())
	if err != nil {
		f.t.Fatal(err)
	}
	if err := png.Encode(out, img); err != nil {
		f.t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		f.t.Fatal(err)
	}
}

// AddPNG keeps a picture already a PNG as the next frame.
func (f *Film) AddPNG(b []byte) {
	f.t.Helper()
	f.ext = "png"
	f.write(b)
}

// AddJPEG keeps a picture already a JPEG as the next frame. A film's
// frames are all one or all the other.
func (f *Film) AddJPEG(b []byte) {
	f.t.Helper()
	f.ext = "jpg"
	f.write(b)
}

func (f *Film) write(b []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.next(), b, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *Film) next() string {
	f.n++
	return filepath.Join(f.frames, fmt.Sprintf("%05d.", f.n)+f.ext)
}

// Done makes the frames a film of fps frames a second, and is its path.
func (f *Film) Done(fps float64) string {
	f.t.Helper()
	out := filepath.Join(f.dir, f.name+".mp4")
	cmd := exec.Command("ffmpeg", "-y", "-loglevel", "error", "-framerate", fmt.Sprintf("%.3f", fps),
		"-i", filepath.Join(f.frames, "%05d."+f.ext),
		"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-pix_fmt", "yuv420p", "-c:v", "libx264", out)
	if said, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("ffmpeg: %v: %s", err, said)
	}
	f.t.Logf("film: %s (%d frames)", out, f.n)
	return out
}
