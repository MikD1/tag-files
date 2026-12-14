package storageprofile

import (
	"strings"
	"testing"
)

func TestSharedVolumeBindingFollowsTheBackingDirectory(t *testing.T) {
	const first = `23 10 0:45 /Users/Me/Library\040Files/data/media /data rw shared:86 - virtiofs desktop rw`
	const second = `81 53 0:99 /Users/Me /offline\040copy ro - virtiofs desktop rw`
	location := func(mounts, id, path, physical string) volumeLocation {
		t.Helper()
		got, err := mountedVolume(strings.NewReader(mounts), id, path, physical)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	original := location(first, "23", "/data", "boot1")
	remounted := location(second, "81", "/offline copy/Library Files/data/media", "boot2")
	if !original.shared || !remounted.shared || original.binding != remounted.binding || original.physical == remounted.physical {
		t.Fatal("same backing directory through another mount lost its binding")
	}
	otherDir := location(second, "81", "/offline copy/Library Files/other", "boot2")
	otherShare := location(strings.Replace(first, "desktop", "other", 1), "23", "/data", "boot1")
	if original.binding == otherDir.binding || original.binding == otherShare.binding {
		t.Fatal("different backing directories shared a binding")
	}
	for _, name := range []string{"fakeowner /run/host_mark/Users", "virtiofs host", "fuse grpcfuse", "fuse.osxfs osxfs"} {
		entry := strings.NewReplacer("virtiofs desktop", name, `Library\040Files`, "Photo\u00a0Library").Replace(first)
		got := location(entry, "23", "/data", "boot1")
		if !got.shared || !validDigest(got.binding) {
			t.Fatalf("failed to bind desktop directory on %s", name)
		}
	}
	for _, fs := range []string{"ext4 /dev/vda", "fuse.sshfs server", "fuse unknown"} {
		got := location(strings.Replace(first, "virtiofs desktop", fs, 1), "23", "/data", "native")
		if got.shared || got.binding != "native" {
			t.Fatalf("%s lost its physical root check", fs)
		}
	}
	for _, input := range []struct{ mounts, id, path string }{
		{first, "99", "/data"}, {first, "23", "/outside"}, {"23 10 0:45", "23", "/data"},
	} {
		if _, err := mountedVolume(strings.NewReader(input.mounts), input.id, input.path, "boot1"); err == nil {
			t.Fatal("accepted missing or inconsistent mount information")
		}
	}
}
