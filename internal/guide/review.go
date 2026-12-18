package guide

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Everything in this file is done by a signed-in reviewer and written to the
// audit log in the same transaction.

func clean(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > max {
		s = strings.ToValidUTF8(s[:max], "")
	}
	return s
}

func one(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return problem("someone else has already dealt with this. Refresh the list")
	}
	return nil
}

// Edit changes a hotel's facts. What a person changes here, an import never
// changes back; the other facts go on being updated. Keep says the person has
// checked them all, so every one stays.
type Edit struct {
	Name, State, City, LGA, Address, Type string
	Keep                                  bool
}

func (g *Store) Edit(ctx context.Context, who string, id int64, e Edit) error {
	e = Edit{clean(e.Name, 160), State(e.State), clean(e.City, 80), clean(e.LGA, 80), clean(e.Address, 300), clean(e.Type, 60), e.Keep}
	if Key(e.Name) == "" || e.State == "" {
		return problem("give the hotel's name and state")
	}
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var was Edit
		var fixed string
		if err := tx.QueryRow(`SELECT name,state,city,lga,address,property_type,fixed FROM hotels WHERE id=?`, id).Scan(&was.Name, &was.State, &was.City, &was.LGA, &was.Address, &was.Type, &fixed); err != nil {
			return missing(err)
		}
		for _, f := range []struct{ name, now, was string }{{"name", e.Name, was.Name}, {"state", e.State, was.State}, {"city", e.City, was.City}, {"lga", e.LGA, was.LGA}, {"address", e.Address, was.Address}, {"type", e.Type, was.Type}} {
			if (e.Keep || f.now != f.was) && !strings.Contains(fixed, ","+f.name+",") {
				fixed = strings.TrimSuffix(fixed, ",") + "," + f.name + ","
			}
		}
		ok := StreetAddress(e.Address, e.City, e.State)
		if _, err := tx.Exec(`UPDATE hotels SET name=?,name_key=?,name_ok=?,state=?,city=?,lga=?,address=?,address_ok=?,property_type=?,fixed=?,updated_at=? WHERE id=?`, e.Name, Key(e.Name), !oddName(e.Name), e.State, e.City, e.LGA, e.Address, ok, e.Type, fixed, g.ts(), id); err != nil {
			return err
		}
		if !ok { // without a street address a pin can't be trusted
			if _, err := tx.Exec(`UPDATE hotels SET lat_e6=NULL,lng_e6=NULL,pin_precision='' WHERE id=?`, id); err != nil {
				return err
			}
		}
		if err := g.log(tx, who, "edit", id, e.Name+", "+e.Address+", "+e.City+", "+e.State); err != nil {
			return err
		}
		// A public hotel that no longer has what it needs leaves the site.
		res, err := tx.Exec(`UPDATE hotels SET lifecycle='reviewed' WHERE id=? AND lifecycle='published' AND (state='' OR address_ok=0 OR name_ok=0)`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return g.log(tx, who, "set_reviewed", id, "taken off the site: it lost its street address or name")
		}
		return nil
	})
}

// sharedBy is how many other hotels list the same contact.
func sharedBy(tx *sql.Tx, kind, value string, hotel int64) (n int, err error) {
	err = tx.QueryRow(`SELECT count(DISTINCT hotel_id) FROM contacts WHERE kind=? AND value=? AND hotel_id!=? AND status!='rejected'`, kind, value, hotel).Scan(&n)
	return n, err
}

// DecideContact approves or rejects a contact. Approving needs a note of how
// it was checked to be the hotel's own; one that several hotels list needs
// the written permission for this hotel as well.
func (g *Store) DecideContact(ctx context.Context, who string, id int64, approve bool, note, shared string) error {
	note, shared = clean(note, 400), clean(shared, 400)
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var hotel int64
		var kind, value string
		if err := tx.QueryRow(`SELECT hotel_id,kind,value FROM contacts WHERE id=?`, id).Scan(&hotel, &kind, &value); err != nil {
			return missing(err)
		}
		status := "rejected"
		if approve {
			status = "approved"
			if len(note) < 10 {
				return problem("write how you checked that this is the hotel's own contact, for example who answered and when")
			}
			var why string
			if err := tx.QueryRow(`SELECT reason FROM blocked_contacts WHERE value=?`, value).Scan(&why); err == nil {
				return problem("this contact is blocked: %s", why)
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			n, err := sharedBy(tx, kind, value, hotel)
			if err != nil {
				return err
			}
			if n > 0 && len(shared) < 10 {
				return problem("%d other hotels list this contact. Write down the permission you were given for this hotel, or reject it", n)
			}
			if shared != "" {
				note += " | Shared contact: " + shared
			}
			if _, err := tx.Exec(`UPDATE contacts SET status='candidate' WHERE hotel_id=? AND kind=? AND status='approved'`, hotel, kind); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE hotels SET `+kind+`=?,updated_at=? WHERE id=?`, value, g.ts(), hotel); err != nil {
				return err
			}
		} else if _, err := tx.Exec(`UPDATE hotels SET `+kind+`='',updated_at=? WHERE id=? AND `+kind+`=?`, g.ts(), hotel, value); err != nil {
			return err
		}
		// A code already sent to the old number must not work any more.
		if kind == "phone" {
			if _, err := tx.Exec(`UPDATE claims SET code_hash='' WHERE hotel_id=? AND status='code'`, hotel); err != nil {
				return err
			}
		}
		if err := one(tx.Exec(`UPDATE contacts SET status=?,note=?,decided_by=?,decided_at=? WHERE id=?`, status, note, who, g.ts(), id)); err != nil {
			return err
		}
		return g.log(tx, who, "contact_"+status, hotel, kind+" "+value+": "+note)
	})
}

func missing(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// AddContact records a contact found by a person (an official letter, a call).
func (g *Store) AddContact(ctx context.Context, who string, hotel int64, kind, value, source string) error {
	v := Phone(value)
	if kind == "email" {
		if v = strings.ToLower(strings.TrimSpace(value)); !strings.Contains(v, "@") || strings.ContainsAny(v, " <>") {
			v = ""
		}
	} else if kind != "phone" {
		return problem("add a phone or an email")
	}
	if source = clean(source, 200); v == "" || source == "" {
		return problem("give a valid contact and say where it came from")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO contacts(hotel_id,kind,raw,value,source,import_id,created_at) VALUES(?,?,?,?,?,0,?)`, hotel, kind, clean(value, 120), v, source, g.ts()); err != nil {
			return problem("this contact is already on the hotel's list")
		}
		return g.log(tx, who, "contact_added", hotel, kind+" "+v+" from "+source)
	})
}

// BlockContact marks a booking agency or support line: it is rejected
// everywhere and can't be approved for any hotel.
func (g *Store) BlockContact(ctx context.Context, who, value, reason string) error {
	v := Phone(value)
	if strings.Contains(value, "@") {
		v = strings.ToLower(strings.TrimSpace(value))
	}
	if reason = clean(reason, 200); v == "" || reason == "" {
		return problem("give the number or email, and why it is blocked")
	}
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		for _, q := range []string{`INSERT OR REPLACE INTO blocked_contacts(value,reason,created_at) VALUES(?1,?2,?3)`,
			`UPDATE contacts SET status='rejected',note='Blocked: '||?2,decided_by=?4,decided_at=?3 WHERE value=?1`,
			`UPDATE hotels SET phone='' WHERE phone=?1`, `UPDATE hotels SET email='' WHERE email=?1`,
			`UPDATE claims SET code_hash='' WHERE phone=?1 AND status='code'`} {
			args := []any{v, reason, g.ts(), who}
			n := 4
			for n > 1 && !strings.Contains(q, "?"+string(rune('0'+n))) {
				n--
			}
			if _, err := tx.Exec(q, args[:n]...); err != nil {
				return err
			}
		}
		return g.log(tx, who, "contact_blocked", 0, v+": "+reason)
	})
}

// AddPin records a position found by a person, as a candidate.
func (g *Store) AddPin(ctx context.Context, who string, hotel int64, lat, lng float64, source, evidence, precision string) error {
	if source = clean(source, 100); source == "" || !(lat >= -90 && lat <= 90 && lng >= -180 && lng <= 180) {
		return problem("give the position and where it came from")
	}
	if precision != "area" && precision != "street" && precision != "building" {
		return problem("say how exact the position is: area, street or building")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var state string
		if err := tx.QueryRow(`SELECT state FROM hotels WHERE id=?`, hotel).Scan(&state); err != nil {
			return missing(err)
		}
		if err := g.addPin(tx, hotel, state, lat, lng, source, clean(evidence, 400), precision); err != nil {
			return err
		}
		return g.log(tx, who, "pin_added", hotel, source)
	})
}

// DecidePin approves or rejects a position. Only a checked street or building
// position of a hotel with a street address can go on the map.
func (g *Store) DecidePin(ctx context.Context, who string, id int64, approve bool, precision, evidence string) error {
	evidence = clean(evidence, 400)
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var hotel, lat, lng int64
		var warning, state string
		var addressOK bool
		if err := tx.QueryRow(`SELECT p.hotel_id,p.lat_e6,p.lng_e6,h.state,h.address_ok FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.id=?`, id).Scan(&hotel, &lat, &lng, &state, &addressOK); err != nil {
			return missing(err)
		}
		status := "rejected"
		if approve {
			status = "approved"
			warning = CheckPin(state, float64(lat)/1e6, float64(lng)/1e6)
			switch {
			case !addressOK:
				return problem("add the hotel's street address first. A position without one isn't shown")
			case warning != "":
				return problem("this position can't be used: %s", warning)
			case precision != "street" && precision != "building":
				return problem("only a position exact to the street or the building can be shown")
			case len(evidence) < 10:
				return problem("write how you checked the position")
			}
			if _, err := tx.Exec(`UPDATE pins SET status='candidate' WHERE hotel_id=? AND status='approved'`, hotel); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE hotels SET lat_e6=?,lng_e6=?,pin_precision=?,updated_at=? WHERE id=?`, lat, lng, precision, g.ts(), hotel); err != nil {
				return err
			}
		} else {
			precision = "unknown"
			if _, err := tx.Exec(`UPDATE hotels SET lat_e6=NULL,lng_e6=NULL,pin_precision='' WHERE id=? AND EXISTS(SELECT 1 FROM pins WHERE id=? AND status='approved')`, hotel, id); err != nil {
				return err
			}
		}
		if err := one(tx.Exec(`UPDATE pins SET status=?,precision=?,evidence=?,decided_by=?,decided_at=? WHERE id=?`, status, precision, evidence, who, g.ts(), id)); err != nil {
			return err
		}
		return g.log(tx, who, "pin_"+status, hotel, evidence)
	})
}

// DecideImage approves a photo for guests, which needs the right to use it.
func (g *Store) DecideImage(ctx context.Context, who string, id int64, approve bool, licence string) error {
	return g.DecideImages(ctx, who, []int64{id}, approve, licence)
}

// DecideImages gives one answer for photos seen together, such as all those a
// hotel sent with one letter of permission. All are done, or none.
func (g *Store) DecideImages(ctx context.Context, who string, ids []int64, approve bool, licence string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return problem("choose between 1 and 100 photos")
	}
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		for _, id := range ids {
			if err := g.decideImage(tx, who, id, approve, clean(licence, 300)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *Store) decideImage(tx *sql.Tx, who string, id int64, approve bool, licence string) error {
	var hotel int64
	if err := tx.QueryRow(`SELECT hotel_id FROM images WHERE id=?`, id).Scan(&hotel); err != nil {
		return missing(err)
	}
	status := "rejected"
	if approve {
		if status = "approved"; len(licence) < 10 {
			return problem("write who gave permission to use this photo, and when")
		}
		// One picture can't be of two hotels: it is a stand-in, or one of them
		// has the wrong photo.
		var others int
		if err := tx.QueryRow(`SELECT count(DISTINCT x.hotel_id) FROM images i JOIN images x ON x.sha256=i.sha256 AND x.hotel_id!=i.hotel_id AND x.status!='rejected' WHERE i.id=?`, id).Scan(&others); err != nil {
			return err
		}
		if others > 0 {
			return problem("the same picture is listed for another hotel (%d in all). Reject it for every hotel it doesn't show first", others+1)
		}
	}
	if err := one(tx.Exec(`UPDATE images SET status=?,note=?,decided_by=?,decided_at=? WHERE id=?`, status, licence, who, g.ts(), id)); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE hotels SET updated_at=?,cover=coalesce((SELECT sha256 FROM images WHERE hotel_id=hotels.id AND status='approved' ORDER BY id LIMIT 1),'') WHERE id=?`, g.ts(), hotel); err != nil {
		return err
	}
	return g.log(tx, who, "photo_"+status, hotel, licence)
}

// DecideDuplicate says whether two records are one hotel. For the same hotel
// the second is archived; nothing is deleted.
func (g *Store) DecideDuplicate(ctx context.Context, who string, id int64, sameHotel bool, keep int64) error {
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var a, b int64
		if err := tx.QueryRow(`SELECT a,b FROM duplicates WHERE id=? AND status='open'`, id).Scan(&a, &b); err != nil {
			return missing(err)
		}
		status := "different"
		if sameHotel {
			status = "same"
			drop := b
			if keep == b {
				drop = a
			} else if keep != a {
				return problem("choose which record to keep")
			}
			if err := one(tx.Exec(`UPDATE hotels SET lifecycle='archived',updated_at=? WHERE id=? AND claim_state='unclaimed' AND tenant_id IS NULL`, g.ts(), drop)); err != nil {
				return problem("that record has an ownership claim. Deal with the claim first")
			}
			if err := g.log(tx, who, "archived_duplicate", drop, ""); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE duplicates SET status=?,decided_by=? WHERE id=?`, status, who, id); err != nil {
			return err
		}
		return g.log(tx, who, "duplicate_"+status, a, "")
	})
}
