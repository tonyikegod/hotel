package backup

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
)

var tenantFile = regexp.MustCompile(`^[0-9]+\.db$`)

// CloudSources lists the VPS databases: control.db and every hotel copy in
// tenants/. It reads the folder, not the list of open databases, so hotels
// that have not been used since the VPS started are backed up too.
func CloudSources(dataDir string) ([]Source, error) {
	srcs := []Source{{Path: filepath.Join(dataDir, "control.db"), Name: "control.db"}}
	if g := filepath.Join(dataDir, "guide", "guide.db"); exists(g) { // the hotel guide (T77)
		srcs = append(srcs, Source{Path: g, Name: "guide.db"})
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "tenants"))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && tenantFile.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool {
		a, _ := strconv.Atoi(names[i][:len(names[i])-3])
		b, _ := strconv.Atoi(names[j][:len(names[j])-3])
		return a < b
	})
	for _, n := range names {
		srcs = append(srcs, Source{Path: filepath.Join(dataDir, "tenants", n), Name: "tenants/" + n})
	}
	return srcs, nil
}

// HotelSources lists the hotel PC's database.
func HotelSources(dataDir string) []Source {
	return []Source{{Path: filepath.Join(dataDir, "hotel.db"), Name: "hotel.db"}}
}
