package storageprofile

import "github.com/mikd1/tag-files/app/internal/domain"

type volumeLocation struct {
	physical string // current kernel view, also the format 2 fingerprint
	binding  string // persistent location used by v3 markers
	shared   bool
}

func newVolumeID() string { return digest([]byte(domain.NewUUID())) }
