package guide

// The map's word on where a hotel is (Agent D, version 1). Everything that
// shows or uses a hotel's position (search, "near me", the map, structured
// data) reads it from here and never works it out again, so one rule decides
// what counts as exact:
//
//   - verified_building: a person approved the position at the building, the
//     one approval agrees with the stored position and the hotel has a street
//     address. Only this grade has Exact = true and a precise position.
//   - verified_street: approved as the hotel's street, not its building. An
//     approximate position (3 decimals, about 100 m) for grouping and "about
//     N km", never for directions.
//   - needs_audit: a position is stored but its approval doesn't back it up
//     (older pins, two approvals, no address). No position here until a
//     person checks it again; public pages still show what they showed
//     before, until the owner decides (docs/geospatial-trust-architecture.md).
//   - pending: proposals wait for a person.
//   - no_address: no street address, so nothing can be approved yet.
//   - unlocated: nothing at all.
//
// A record that isn't public (draft, archived, registered hotel) says so and
// carries no position. Revision changes whenever anything in the record
// changes, so a cache keyed on it can't keep a revoked pin.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
)

// ContractVersion is the version of LocationRecord. A change that removes or
// changes the meaning of a field gets a new version.
const ContractVersion = 1

// Grades of LocationRecord.
const (
	GradeBuilding  = "verified_building"
	GradeStreet    = "verified_street"
	GradeAudit     = "needs_audit"
	GradePending   = "pending"
	GradeNoAddress = "no_address"
	GradeUnlocated = "unlocated"
	GradePrivate   = "not_public"
)

// gradeOf maps the coverage outcome (coverage.go) to a grade.
var gradeOf = map[string]string{"building": GradeBuilding, "street": GradeStreet, "audit": GradeAudit,
	"review": GradePending, "address": GradeNoAddress, "none": GradeUnlocated}

// GradeLabels are what a guest may be told about each grade.
var GradeLabels = map[string]string{
	GradeBuilding:  "Exact location checked by ghms.ng",
	GradeStreet:    "Street checked, not the building: call the hotel for directions",
	GradeAudit:     "Location being checked again",
	GradePending:   "Location not checked yet",
	GradeNoAddress: "No street address yet",
	GradeUnlocated: "Location not known yet",
	GradePrivate:   "",
}

// LocationRecord is one hotel's location, for every reader of positions.
type LocationRecord struct {
	V          int      `json:"v"`
	HotelID    int64    `json:"hotel_id"`
	Public     bool     `json:"public"`
	State      string   `json:"state"` // NoState when unknown, so counts never lose a hotel
	City       string   `json:"city"`
	Grade      string   `json:"grade"`
	Exact      bool     `json:"exact"`
	Lat        *float64 `json:"lat,omitempty"` // only when Exact
	Lng        *float64 `json:"lng,omitempty"`
	ApproxLat  *float64 `json:"approx_lat,omitempty"` // verified_street only, rounded
	ApproxLng  *float64 `json:"approx_lng,omitempty"`
	VerifiedAt string   `json:"verified_at,omitempty"` // when the approval was made
	// SecondCheck, for verified_building: one_person, agreed or disputed
	// (secondcheck.go). A disputed pin stays exact until a third person
	// settles it; a reader may choose to say less.
	SecondCheck string `json:"second_check,omitempty"`
	Proposals   int    `json:"proposals"`
	Label       string `json:"label"`
	Revision    string `json:"revision"`
}

// MaxLocationRecords caps one call.
const MaxLocationRecords = 500

// LocationRecords gives the record of each hotel asked for that exists.
func (g *Store) LocationRecords(ctx context.Context, ids []int64) (map[int64]LocationRecord, error) {
	if len(ids) > MaxLocationRecords {
		return nil, problem("ask for at most %d hotels at once", MaxLocationRecords)
	}
	out := map[int64]LocationRecord{}
	if len(ids) == 0 {
		return out, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)*2)
	for _, id := range ids {
		args = append(args, id)
	}
	for _, id := range ids {
		args = append(args, id)
	}
	for _, id := range ids {
		args = append(args, id)
	}
	// Public hotels get their outcome from the same rule as the coverage
	// screen; the rest are listed so a reader learns they are not public.
	q := outcomesSQL("public") + `, approved AS (SELECT p.hotel_id,max(p.decided_at) at FROM pins p JOIN hotels h ON h.id=p.hotel_id
	  WHERE p.status='approved' AND p.lat_e6=h.lat_e6 AND p.lng_e6=h.lng_e6 AND p.hotel_id IN (` + marks + `) GROUP BY p.hotel_id),
	 checked AS (SELECT c.hotel_id,sum(c.verdict='agree') agrees,sum(c.verdict='dispute') disputes FROM pin_checks c JOIN pins p ON p.id=c.pin_id JOIN hotels h ON h.id=p.hotel_id
	  WHERE p.status='approved' AND p.lat_e6=h.lat_e6 AND p.lng_e6=h.lng_e6 AND c.hotel_id IN (` + marks + `) GROUP BY c.hotel_id)
	 SELECT h.id, r.id IS NOT NULL, CASE h.state WHEN '' THEN '` + NoState + `' ELSE h.state END, h.city, coalesce(r.outcome,''), coalesce(r.proposals,0),
	  h.lat_e6, h.lng_e6, coalesce(a.at,''), coalesce(k.agrees,0), coalesce(k.disputes,0)
	 FROM hotels h LEFT JOIN result r ON r.id=h.id LEFT JOIN approved a ON a.hotel_id=h.id LEFT JOIN checked k ON k.hotel_id=h.id WHERE h.id IN (` + marks + `)`
	rows, err := g.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r LocationRecord
		var outcome, at string
		var lat, lng *int64
		var agrees, disputes int64
		if err := rows.Scan(&r.HotelID, &r.Public, &r.State, &r.City, &outcome, &r.Proposals, &lat, &lng, &at, &agrees, &disputes); err != nil {
			return nil, err
		}
		r.V, r.Grade = ContractVersion, GradePrivate
		if r.Public {
			r.Grade = gradeOf[outcome]
		}
		switch r.Grade {
		case GradeBuilding:
			a, b := float64(*lat)/1e6, float64(*lng)/1e6
			r.Exact, r.Lat, r.Lng, r.VerifiedAt, r.SecondCheck = true, &a, &b, at, secondCheckOf(agrees, disputes)
		case GradeStreet:
			a, b := math.Round(float64(*lat)/1e3)/1e3, math.Round(float64(*lng)/1e3)/1e3
			r.ApproxLat, r.ApproxLng, r.VerifiedAt = &a, &b, at
		}
		if !r.Public {
			r.Proposals = 0
		}
		r.Label = GradeLabels[r.Grade]
		r.Revision = r.revision()
		out[r.HotelID] = r
	}
	return out, rows.Err()
}

func (r LocationRecord) revision() string {
	f := func(p *float64) string {
		if p == nil {
			return ""
		}
		return fmt.Sprintf("%.6f", *p)
	}
	s := fmt.Sprint(r.V, "|", r.HotelID, "|", r.Public, "|", r.State, "|", r.City, "|", r.Grade, "|", f(r.Lat), "|", f(r.Lng), "|",
		f(r.ApproxLat), "|", f(r.ApproxLng), "|", r.VerifiedAt, "|", r.Proposals, "|", r.SecondCheck)
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}
