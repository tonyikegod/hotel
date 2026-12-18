package guide

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"hms/internal/imageutil"
)

const maxImage = 15 << 20

var boxes = []int{800, 400}

// image checks one photo from a manifest and keeps it in private staging. It
// is shown to guests only after a reviewer approves its licence.
func (j *job) image(hotel int64, sid string, r record) (int, error) {
	name := filepath.ToSlash(r.str("file", 400))
	if name == "" {
		j.note(sid, "a photo without a file name")
		return skipped, nil
	}
	if strings.Contains(name, "://") {
		j.note(sid, "a photo that is only a web link. Download it first; we never show other sites' files")
		return skipped, nil
	}
	f, err := j.root.Open(name)
	if err != nil {
		j.note(sid, "photo not found, or outside the inbox folder")
		return skipped, nil
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() > maxImage {
		j.note(sid, "a photo that is too large, or not a file")
		return skipped, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, maxImage+1))
	if err != nil {
		return 0, err
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if want := strings.ToLower(r.str("sha256", 100)); want != "" && want != hash {
		j.note(sid, "a photo that doesn't match its checksum")
		return skipped, nil
	}
	var n int
	if err := j.tx.QueryRow(`SELECT count(*) FROM images WHERE hotel_id=? AND sha256=?`, hotel, hash).Scan(&n); err != nil {
		return 0, err
	} else if n > 0 {
		if back, err := j.again("images", "staged", "hotel_id=? AND sha256=?", hotel, hash); back || err != nil {
			return added, err
		}
		return same, nil
	}
	mime := http.DetectContentType(data)
	if mime != "image/jpeg" && mime != "image/png" {
		j.note(sid, "a photo of a kind we can't use ("+mime+")")
		return skipped, nil
	}
	sizes, err := imageutil.Photo(data, boxes...)
	if err != nil {
		j.note(sid, "a photo that can't be opened")
		return skipped, nil
	}
	if sizes[0].Width < 200 || sizes[0].Height < 150 {
		j.note(sid, "a photo that is too small")
		return skipped, nil
	}
	small, err := imageutil.Decode(sizes[len(sizes)-1].JPEG)
	if err != nil {
		return 0, err
	}
	blank, clear := imageutil.Look(small)
	if blank {
		j.note(sid, "a picture of one plain colour, not a photo")
		return skipped, nil
	}
	clear = clear && sizes[0].Width >= 600
	if !j.dry {
		if err := writeOnce(filepath.Join(j.g.Dir, "originals", hash), data); err != nil {
			return 0, err
		}
		for i, box := range []string{"-800.jpg", "-400.jpg"} {
			if err := writeOnce(filepath.Join(j.g.Dir, "photos", hash+box), sizes[i].JPEG); err != nil {
				return 0, err
			}
		}
	}
	_, err = j.tx.Exec(`INSERT INTO images(hotel_id,sha256,original,source_url,licence,room,width,height,bytes,clear,import_id,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		hotel, hash, name, safeURL(r.str("url", 500)), r.str("reuse", 200), r.str("room", 120), sizes[0].Width, sizes[0].Height, len(data), clear, j.id, j.g.ts())
	return added, err
}

func writeOnce(path string, data []byte) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
