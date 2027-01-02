package cloud

import (
	"context"

	"hms/internal/guide"
)

// borders is the state and local government area around a point, from the
// named borders only.
func (x *indexedGeography) borders(ctx context.Context, lat, lng, accuracy float64) (*mappedLocation, error) {
	rs, err := x.regions(ctx, lat, lng, accuracy+3, false)
	if err != nil {
		return nil, err
	}
	var named boundaryIndex
	for _, r := range rs {
		if r.rank > 2 {
			continue
		}
		if name := mappedState(r.name); r.rank == 1 && name != "" {
			r.name = name
		}
		named = append(named, r.boundaryFeature)
	}
	return named.locate(lat, lng, accuracy), nil
}

// stateAround is the state that holds the whole circle a rough reading can be
// in, or "". A reading right to 20 km says nothing about a neighbourhood, and
// still may leave no doubt about the state.
func (x *indexedGeography) stateAround(ctx context.Context, lat, lng, accuracy float64) string {
	rs, err := x.regions(ctx, lat, lng, accuracy, false)
	if err != nil {
		return ""
	}
	return onlyState(rs, lat, lng, accuracy)
}

func onlyState(rs []indexedRegion, lat, lng, accuracy float64) string {
	found := ""
	scaleX := lngMetres(lat)
	for _, r := range rs {
		if r.rank != 1 {
			continue
		}
		certain, possible := r.at(lat, lng, accuracy, scaleX)
		name := mappedState(r.name)
		if possible && !certain || certain && (name == "" || found != "" && found != name) {
			return "" // two states could be meant
		}
		if certain {
			found = name
		}
	}
	return found
}

// named is the settlements of the bigger list with a name, when the file has
// been given its table of names (optimize_index.py --names).
func (x *indexedGeography) named(ctx context.Context, key string) []guide.MapPlace {
	if !x.names || len(key) < 3 {
		return nil
	}
	rows, err := x.db.QueryContext(ctx, `SELECT p.name,p.lat,p.lng FROM point_names n JOIN points p ON p.id=n.id WHERE n.key=? LIMIT 60`, key)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []guide.MapPlace
	for rows.Next() {
		p := guide.MapPlace{Kind: "village"}
		if rows.Scan(&p.Name, &p.Lat, &p.Lng) != nil {
			return nil
		}
		if guide.InNigeria(p.Lat, p.Lng) {
			out = append(out, p)
		}
	}
	if rows.Err() != nil {
		return nil
	}
	return out
}
