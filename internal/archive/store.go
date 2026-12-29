package archive

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// dedupe hard-links every recorded file to a blob named by its SHA-256 in data/blobs, so
// fonts and libraries shared by many sites are stored once while each site keeps its
// readable <host>/<path> files. Files are never written through these links (see writeFile).
func dedupe(dir string, manifest map[string]Recorded) error {
	for _, rec := range manifest {
		if rec.File == "" {
			continue
		}
		file := filepath.Join(dir, rec.File)
		sum, err := fileHash(file)
		if err != nil {
			return err
		}
		blob := filepath.Join(DataDir, "blobs", sum[:2], sum)
		if _, err := os.Stat(blob); os.IsNotExist(err) {
			if err := os.MkdirAll(filepath.Dir(blob), 0o755); err != nil {
				return err
			}
			if err := os.Link(file, blob); err != nil && !os.IsExist(err) {
				return err
			}
			continue
		}
		// Rename between two links of the same inode is a no-op that leaves tmp behind.
		a, errA := os.Stat(file)
		b, errB := os.Stat(blob)
		if errA == nil && errB == nil && os.SameFile(a, b) {
			continue
		}
		tmp := file + ".link"
		if err := os.Link(blob, tmp); err != nil {
			return err
		}
		if err := os.Rename(tmp, file); err != nil {
			return err
		}
	}
	return nil
}

func fileHash(file string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// GC removes blobs no site links to any more (re-saved or deleted sites leave them behind).
func GC() (removed int, freed int64, err error) {
	err = filepath.WalkDir(filepath.Join(DataDir, "blobs"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink == 1 {
			if err := os.Remove(p); err != nil {
				return err
			}
			removed++
			freed += info.Size()
		}
		return nil
	})
	return removed, freed, err
}
