package migrate

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestHashPassProbesEveryValidImageAndVideo(t *testing.T) {
	ffprobe, e := exec.LookPath("ffprobe")
	if e != nil {
		t.Skip("ffprobe unavailable")
	}
	ffmpeg, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("ffmpeg unavailable")
	}
	p := legacyFixture(t)
	s := fixtureSource()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	var pngBytes bytes.Buffer
	if e = png.Encode(&pngBytes, img); e != nil {
		t.Fatal(e)
	}
	video := filepath.Join(t.TempDir(), "fixture.mp4")
	out, e := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=16x16:d=0.2", "-c:v", "libx264", "-threads", "1", "-pix_fmt", "yuv420p", "-y", video).CombinedOutput()
	if e != nil {
		t.Fatalf("fixture ffmpeg: %v %s", e, out)
	}
	videoBytes, e := os.ReadFile(video)
	if e != nil {
		t.Fatal(e)
	}
	s.setData("image.jpg", pngBytes.Bytes())
	s.setData("video.mp4", videoBytes)
	f := catalogFixture(t, p, s, "probe")
	m, report, e := Freeze(ctx, FreezeConfig{Dir: f.dir, FFprobe: ffprobe}, f.catalogManifest, s)
	if e != nil || !report.Complete || len(report.Results) != 2 {
		t.Fatal(report, e)
	}
	if e = ValidateProbe(m, report, nil); e != nil {
		t.Fatal(e)
	}
	if entries, _ := os.ReadDir(f.dir); len(entries) != 4 {
		t.Fatalf("probe temporary file was not removed: %v", entries)
	}
}
func TestHashPassProbeReportsCorruptBytesWithoutChangingSource(t *testing.T) {
	if _, e := exec.LookPath("ffprobe"); e != nil {
		t.Skip("ffprobe unavailable")
	}
	s := fixtureSource()
	before := map[string]string{}
	for id, b := range s.data {
		before[id] = string(b)
	}
	f := catalogFixture(t, legacyFixture(t), s, "corrupt-probe")
	m, report, e := Freeze(ctx, FreezeConfig{Dir: f.dir, FFprobe: "ffprobe"}, f.catalogManifest, s)
	if e != nil || report.Complete || len(report.Results) != 2 {
		t.Fatal(report, e)
	}
	if e = ValidateProbe(m, report, nil); e == nil {
		t.Fatal("unopenable media passed the probe gate")
	}
	for id, b := range s.data {
		if before[id] != string(b) {
			t.Fatal("probe changed source bytes")
		}
	}
	// A failed probe is not reused: a rerun reads and probes only the two
	// unopenable objects again, never the other checkpointed objects.
	reads := s.reads
	if _, again, e := Freeze(ctx, FreezeConfig{Dir: f.dir, FFprobe: "ffprobe"}, f.catalogManifest, s); e != nil || again.Complete || s.reads != reads+2 {
		t.Fatalf("rerun reads %d -> %d, want only the 2 failed probes again: %v", reads, s.reads, e)
	}
}
