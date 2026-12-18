package guide

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Folder is what a folder of downloaded photos holds: <folder>/<hotel ID>/
// with picture files, and often .json notes about them.
type Folder struct {
	Hotels, Photos, Unusable, Unfinished int
}

// PhotoFolder writes a photo list (for an import of kind "images") for such a
// folder inside the inbox. The folder's name is the hotel's ID, so a photo can
// only ever reach its own hotel. Notes are used for the room and the
// permission when they name the file.
func (g *Store) PhotoFolder(folder, list string) (f Folder, err error) {
	inbox := filepath.Join(g.Dir, "inbox")
	root, err := os.OpenRoot(inbox) // refuses ".." and links that lead outside
	if err != nil {
		return f, err
	}
	defer root.Close()
	dir, err := root.Open(folder)
	if err != nil {
		return f, problem("there is no folder %s in the inbox", folder)
	}
	ids, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return f, err
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].Name() < ids[j].Name() })
	out, err := os.CreateTemp(inbox, ".list-*")
	if err != nil {
		return f, err
	}
	defer os.Remove(out.Name())
	w := bufio.NewWriter(out)
	enc := json.NewEncoder(w)
	for _, id := range ids {
		if !id.IsDir() || strings.HasPrefix(id.Name(), ".") {
			continue
		}
		at := filepath.ToSlash(filepath.Join(folder, id.Name()))
		d, err := root.Open(at)
		if err != nil {
			return f, err
		}
		files, err := d.ReadDir(-1)
		d.Close()
		if err != nil {
			return f, err
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Name() < files[j].Name() })
		notes, found := map[string]record{}, 0
		for _, x := range files {
			if strings.EqualFold(filepath.Ext(x.Name()), ".json") && x.Type().IsRegular() {
				if b, err := root.Open(at + "/" + x.Name()); err == nil {
					var v any
					if json.NewDecoder(bufio.NewReader(b)).Decode(&v) == nil {
						gather(v, notes, 0)
					}
					b.Close()
				}
			}
		}
		for _, x := range files {
			name := x.Name()
			if !x.Type().IsRegular() {
				continue
			}
			switch strings.ToLower(filepath.Ext(name)) {
			case ".json", ".txt", ".csv":
				continue
			case ".jpg", ".jpeg", ".png":
			case ".part", ".tmp", ".download", ".partial":
				f.Unfinished++
				continue
			default:
				f.Unusable++
				continue
			}
			if strings.HasPrefix(name, ".") { // how rsync names a file it is still writing
				f.Unfinished++
				continue
			}
			row := map[string]any{"hotel_id": id.Name(), "file": at + "/" + name}
			if n := notes[name]; n != nil {
				for field, key := range map[string]string{"room": "room", "url": "source_url", "reuse": "reuse_status", "sha256": "sha256"} {
					if v := n.str(field, 500); v != "" {
						row[key] = v
					}
				}
			}
			if err := enc.Encode(row); err != nil {
				return f, err
			}
			f.Photos++
			found++
		}
		if found > 0 {
			f.Hotels++
		}
	}
	if err := w.Flush(); err != nil {
		return f, err
	}
	if err := out.Close(); err != nil {
		return f, err
	}
	return f, os.Rename(out.Name(), filepath.Join(inbox, list))
}

// gather finds every note that names a file, however deep it sits.
func gather(v any, notes map[string]record, depth int) {
	if depth > 6 {
		return
	}
	switch x := v.(type) {
	case []any:
		for _, y := range x {
			gather(y, notes, depth+1)
		}
	case map[string]any:
		if name := record(x).str("file", 400); name != "" && !strings.Contains(name, "://") {
			notes[filepath.Base(filepath.ToSlash(name))] = x
		}
		for _, y := range x {
			gather(y, notes, depth+1)
		}
	}
}
