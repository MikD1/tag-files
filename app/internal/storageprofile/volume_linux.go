package storageprofile

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mikd1/tag-files/app/internal/diskspace"
)

// VolumeIdentity is the physical fingerprint stored by version 2. It also
// identifies the directory within a single storage process lifetime.
func VolumeIdentity(root string) (string, error) {
	snapshot, err := diskspace.Measure(root)
	return snapshot.RootIdentity, err
}

func observeVolume(root string) (volumeLocation, error) {
	file, err := os.OpenFile(root, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return volumeLocation{}, err
	}
	defer file.Close()
	snapshot, err := diskspace.MeasureFile(file)
	if err != nil {
		return volumeLocation{}, err
	}
	fd := file.Fd()
	info, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", fd))
	if err != nil {
		return volumeLocation{}, err
	}
	var mountID string
	for line := range strings.SplitSeq(string(info), "\n") {
		if id, ok := strings.CutPrefix(line, "mnt_id:"); ok {
			mountID = strings.TrimSpace(id)
			break
		}
	}
	path, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
	if err != nil {
		return volumeLocation{}, err
	}
	mounts, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return volumeLocation{}, err
	}
	defer mounts.Close()
	return mountedVolume(mounts, mountID, path, snapshot.RootIdentity)
}

var unescapeMount = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// For a desktop file share the kernel's mount root plus the path within that
// mount names the backing directory. /data in storage and /storage in a backup
// helper can refer to the same directory through different bind mounts.
func mountedVolume(mounts io.Reader, mountID, path, physical string) (volumeLocation, error) {
	scanner := bufio.NewScanner(mounts)
	// Overlay mounts can list many lowerdirs before the entry we need.
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), " ")
		if len(fields) == 0 || fields[0] != mountID {
			continue
		}
		sep := 6
		for sep < len(fields) && fields[sep] != "-" {
			sep++
		}
		if sep+3 >= len(fields) {
			return volumeLocation{}, fmt.Errorf("invalid mountinfo for storage directory")
		}
		typeName, source := fields[sep+1], fields[sep+2]
		switch typeName {
		case "virtiofs", "fuse.grpcfuse", "fuse.osxfs", "grpcfuse", "osxfs", "fakeowner":
		case "fuse":
			if source != "grpcfuse" && source != "osxfs" {
				return volumeLocation{physical: physical, binding: physical}, nil
			}
		default:
			return volumeLocation{physical: physical, binding: physical}, nil
		}
		mountRoot := unescapeMount.Replace(fields[3])
		mountPoint := unescapeMount.Replace(fields[4])
		relative, err := filepath.Rel(mountPoint, path)
		if err != nil || !filepath.IsAbs(mountRoot) || !filepath.IsLocal(relative) {
			return volumeLocation{}, fmt.Errorf("cannot locate storage directory on its file share")
		}
		backing := filepath.Join(mountRoot, relative)
		return volumeLocation{physical: physical, shared: true, binding: digest([]byte("tag-files/shared-root/v1\x00" + unescapeMount.Replace(source) + "\x00" + backing))}, nil
	}
	if err := scanner.Err(); err != nil {
		return volumeLocation{}, err
	}
	return volumeLocation{}, fmt.Errorf("cannot identify mount for storage directory")
}
