package storageprofile

import "github.com/mikd1/tag-files/app/internal/domain"

type volumeLocation struct {
	physical string // current kernel view, also the legacy v2 fingerprint
	binding  string // persistent location used by v3 markers
	shared   bool
}

func newVolumeID() string { return digest([]byte(domain.NewUUID())) }

// NewVolumeBinding gives a freshly created or cold-restored library its own
// incarnation, even if an earlier library occupied the same deployment path.
func NewVolumeBinding(root string) (volumeID, rootBinding string, err error) {
	location, err := observeVolume(root)
	if err != nil {
		return "", "", err
	}
	return newVolumeID(), location.binding, nil
}
