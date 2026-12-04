package storageprofile

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Retained files corroborate a marker on a remounted desktop share. This check
// also runs in the read-only backup container and never creates missing state.
func verifySharedStorage(root string, state StorageState) error {
	for _, name := range []string{"master", "filerldb2", "config", proofDirectory} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.IsDir() {
			return fmt.Errorf("missing native storage directory %s", name)
		}
	}
	for _, name := range []string{lockFilename, "config/s3.json"} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing native storage file %s", name)
		}
	}
	config, err := readConfig(filepath.Join(root, "config", "s3.json"))
	if err != nil || digest(config) != state.ConfigSHA256 {
		return ErrIncompatibleStorage
	}
	proofs := proofStore{root: filepath.Join(root, proofDirectory), storageID: state.ID}
	if err := proofs.readFormat(); err != nil {
		return err
	}
	for _, name := range []string{"master", "filerldb2"} {
		found := false
		err := filepath.WalkDir(filepath.Join(root, name), func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() {
				info, err := d.Info()
				if err != nil {
					return err
				}
				if info.Size() > 0 {
					found = true
					return fs.SkipAll
				}
			}
			return nil
		})
		if err != nil || !found {
			return fmt.Errorf("missing native storage metadata in %s", name)
		}
	}
	return verifyNativeVolumes(root)
}

// Even an empty ready mini installation has allocated a data volume when
// installing the filer's global fsync rule. A populated filer alone can still
// describe objects whose chunks vanished.
func verifyNativeVolumes(root string) error {
	const superBlockBytes = 8 // SeaweedFS 4.53 storage/super_block.SuperBlockSize
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	found := false
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		var pairedExt string
		switch ext {
		case ".dat":
			pairedExt = ".idx"
			found = true
		case ".idx", ".vif":
			pairedExt = ".dat"
		default:
			continue
		}
		paired := strings.TrimSuffix(entry.Name(), ext) + pairedExt
		info, err := os.Lstat(filepath.Join(root, paired))
		if !entry.Type().IsRegular() || err != nil || !info.Mode().IsRegular() || (pairedExt == ".dat" && info.Size() < superBlockBytes) {
			return fmt.Errorf("incomplete native volume %s", entry.Name())
		}
	}
	if !found {
		return fmt.Errorf("missing native volume data")
	}
	return nil
}
