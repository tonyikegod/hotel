package cloud

import (
	"context"
	"crypto/rand"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"hms/internal/auth"
	"hms/internal/guide"
)

// The admin console's side of the hotel guide (T77). Reviewers check records;
// only a super admin decides who owns a hotel or sends messages, and for
// ownership types a fresh code from their authenticator app each time.

func (s *Server) guideAdminRoutes(m *http.ServeMux) {
	// get and do turn a function into a handler; the guide writes its own
	// audit line inside each change.
	get := func(path string, fn func(*http.Request) (any, error)) {
		m.HandleFunc("GET /admin/api/guide"+path, s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
			w.Header().Set("Cache-Control", "no-store")
			v, err := fn(r)
			if err != nil {
				s.guideErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, v)
		}))
	}
	do := func(super bool, path string, fn func(*http.Request, Admin, map[string]any) (any, error)) {
		guard := s.reviewerAuth
		if super {
			guard = s.adminAuth
		}
		m.HandleFunc("POST /admin/api/guide"+path, guard(func(w http.ResponseWriter, r *http.Request, a Admin) {
			w.Header().Set("Cache-Control", "no-store")
			in := map[string]any{}
			if err := readJSON(w, r, &in, 64<<10); err != nil {
				s.writeErr(w, err)
				return
			}
			v, err := fn(r, a, in)
			if err != nil {
				s.guideErr(w, err)
				return
			}
			if v == nil {
				v = map[string]bool{"ok": true}
			}
			writeJSON(w, http.StatusOK, v)
		}))
	}
	id := func(r *http.Request) int64 { n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return n }
	num := func(r *http.Request, k string) int64 {
		n, _ := strconv.ParseInt(r.URL.Query().Get(k), 10, 64)
		return n
	}
	work := func(v url.Values) guide.Work {
		n, _ := strconv.ParseInt(v.Get("after"), 10, 64)
		page, _ := strconv.Atoi(v.Get("page"))
		size, _ := strconv.Atoi(v.Get("size"))
		return guide.Work{Queue: v.Get("queue"), State: v.Get("state"), City: v.Get("city"), Claim: v.Get("claim"), Q: clip(v.Get("q"), 100), After: n, Page: page, Size: size, Sort: v.Get("sort")}
	}

	get("/overview", func(r *http.Request) (any, error) {
		o, err := s.guide.Overview(r.Context())
		if err != nil {
			return nil, err
		}
		ctx := r.Context()
		s.lookAtFigures(ctx, false)
		n, err := s.hotelCounts(ctx, s.ask(30)) // the same counts as the lists of registered hotels
		if err != nil {
			return nil, err
		}
		stages, err := s.signupStages(ctx, s.now())
		if err != nil {
			return nil, err
		}
		o["registered"], o["booking_on"], o["subscribed"], o["held"] = n["all"], n["open"], n["paid"], n["held"]
		o["unfinished_signups"] = stages["hotel"] + stages["location"] + stages["review"] // proved their phone
		// A hotel that only signed up isn't one that uses the system.
		o["active"], o["goal"] = n["active"], goalHotels
		if o["steps"], err = s.ownerSteps(ctx, n["all"], n["active"]); err != nil {
			return nil, err
		}
		if list, ok := o["states"].([]guide.Row); ok {
			joined, err := s.joinedByState(r.Context())
			if err != nil {
				return nil, err
			}
			for _, row := range list {
				name, _ := row["state"].(string)
				row["registered"] = joined[name]
			}
		}
		o["public"], o["claims_on"], o["invites_on"], o["sms"] = guideOn(), claimsOn(), invitesOn(), s.otpVia() != nil
		return o, nil
	})
	get("/hotels", func(r *http.Request) (any, error) { return s.guide.Hotels(r.Context(), work(r.URL.Query())) })
	get("/hotels/{id}", func(r *http.Request) (any, error) { return s.guide.Record(r.Context(), id(r)) })
	get("/duplicates/settled", func(r *http.Request) (any, error) { return s.guide.SettledDoubles(r.Context(), num(r, "before")) })
	get("/duplicates", func(r *http.Request) (any, error) { return s.guide.Duplicates(r.Context(), num(r, "after")) })
	get("/imports", func(r *http.Request) (any, error) { return s.guide.Imports(r.Context(), num(r, "before")) })
	get("/imports/{id}/problems", func(r *http.Request) (any, error) {
		return s.guide.Problems(r.Context(), id(r), num(r, "after"))
	})
	get("/audit", func(r *http.Request) (any, error) { return s.guide.AuditLog(r.Context(), num(r, "before")) })

	do(false, "/hotels/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.Edit(r.Context(), a.Email, id(r), guide.Edit{Name: str(in, "name"), State: str(in, "state"), City: str(in, "city"), LGA: str(in, "lga"), Address: str(in, "address"), Type: str(in, "property_type"), Keep: in["keep"] == true})
	})
	do(false, "/lifecycle", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		ids := idList(in)
		if in["all"] == true { // everything in the list being looked at, 500 at a time
			var err error
			if ids, err = s.guide.IDs(r.Context(), guide.Work{Queue: str(in, "queue"), State: str(in, "state"), City: str(in, "city"), Claim: str(in, "claim"), Q: str(in, "q")}); err != nil {
				return nil, err
			}
		}
		if str(in, "to") == "published" {
			if err := s.markJoined(r.Context()); err != nil {
				return nil, err
			}
		}
		return s.guide.SetLifecycle(r.Context(), a.Email, ids, str(in, "to"), str(in, "basis"))
	})
	do(false, "/contacts/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.DecideContact(r.Context(), a.Email, id(r), in["approve"] == true, str(in, "note"), str(in, "shared"))
	})
	do(false, "/hotels/{id}/contacts", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.AddContact(r.Context(), a.Email, id(r), str(in, "kind"), str(in, "value"), str(in, "source"))
	})
	do(false, "/block", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.BlockContact(r.Context(), a.Email, str(in, "value"), str(in, "reason"))
	})
	do(false, "/hotels/{id}/pins", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		la, lo, err := parsePin(str(in, "lat"), str(in, "lng"), str(in, "link"))
		if err != nil {
			return nil, err
		}
		return nil, s.guide.AddPin(r.Context(), a.Email, id(r), float64(la)/1e6, float64(lo)/1e6, str(in, "source"), str(in, "evidence"), str(in, "precision"))
	})
	do(false, "/hotels/{id}/place-link", func(r *http.Request, a Admin, in map[string]any) (any, error) { return s.placeLink(r, a, id(r)) })
	do(false, "/pins/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		c := guide.PinChoice{ID: id(r), Version: str(in, "version"), Exact: str(in, "precision")}
		if c.Version == "" {
			return nil, errOldScreen
		}
		if in["correct"] == true { // changes what a person approved before
			return nil, s.guide.CorrectPin(r.Context(), a.Email, c, in["approve"] == true, str(in, "evidence"))
		}
		return nil, s.guide.DecideSeen(r.Context(), a.Email, c, in["approve"] == true, str(in, "evidence"))
	})
	s.pinDeskRoutes(do)
	s.photoRoutes(m, get, do)
	get("/photo-counts", func(r *http.Request) (any, error) { return s.guide.PhotoCounts(r.Context()) })
	do(false, "/photo-category", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.SetCategory(r.Context(), a.Email, idList(in), str(in, "category"))
	})
	do(false, "/images/{id}/main", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.SetMain(r.Context(), a.Email, id(r))
	})
	// Looks for lost files, 2,000 photos for each ask.
	do(false, "/photo-files", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		after, _ := in["after"].(float64)
		next, looked, broken, err := s.guide.CheckFiles(r.Context(), int64(after))
		return map[string]any{"next": next, "looked": looked, "broken": broken}, err
	})
	// The review lists in numbered pages. Who claims a hotel, and whom we
	// invited, is for super admins only.
	m.HandleFunc("GET /admin/api/guide/list/{what}", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		what := r.PathValue("what")
		if (what == "claims" || what == "invites") && !a.may("all") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "your account can't do this"})
			return
		}
		out, err := s.guide.ReviewList(r.Context(), what, r.URL.Query().Get("is"), int(num(r, "page")), int(num(r, "size")))
		if err != nil {
			s.guideErr(w, err)
			return
		}
		if what == "invites" {
			out["on"], out["per_day"] = invitesOn(), invitesPerDay()
		}
		writeJSON(w, http.StatusOK, out)
	}))
	get("/towns", func(r *http.Request) (any, error) { return s.guide.Towns(r.Context(), r.URL.Query().Get("state")) })
	get("/places", s.guidePlaces)
	// Following up hotels that haven't joined. Nothing here sends a message.
	get("/leads", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		return s.guide.Leads(r.Context(), guide.LeadAsk{Stage: q.Get("stage"), State: q.Get("state"), Q: clip(q.Get("q"), 100), Who: q.Get("who"), Due: q.Get("due"),
			Page: int(num(r, "page")), Size: int(num(r, "size"))}, lagosDate(s.now()))
	})
	get("/leads/{id}", func(r *http.Request) (any, error) { return s.guide.LeadNotes(r.Context(), id(r)) })
	do(false, "/leads/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.UpdateLead(r.Context(), a.Email, id(r), guide.LeadUpdate{Said: str(in, "said"), Who: clip(str(in, "who"), 160), Due: str(in, "due"), Note: str(in, "note")})
	})
	do(true, "/imports/{id}/stop", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.StopImport(r.Context(), a.Email, id(r))
	})
	do(true, "/imports/{id}/resume", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.ResumeImport(r.Context(), a.Email, id(r))
	})
	m.HandleFunc("GET /admin/api/guide/imports/{id}/problems.csv", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="import-`+strconv.FormatInt(id(r), 10)+`-problems.csv"`)
		out := csv.NewWriter(w)
		out.Write([]string{"Source ID", "Problem"})
		if err := s.guide.AllProblems(r.Context(), id(r), func(source, what string) error { return out.Write([]string{safeCell(source), safeCell(what)}) }); err != nil {
			s.log.Error("import report", "err", err)
		}
		out.Flush()
	}))
	get("/reports", func(r *http.Request) (any, error) {
		return s.guide.Reports(r.Context(), r.URL.Query().Get("done") == "", num(r, "after"))
	})
	do(false, "/reports/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.AnswerReport(r.Context(), a.Email, id(r), in["fixed"] == true, in["hide"] == true, str(in, "answer"))
	})
	// Publishing: what is eligible, what isn't and why, 500 at a time.
	get("/publishing", func(r *http.Request) (any, error) {
		if err := s.markJoined(r.Context()); err != nil {
			return nil, err
		}
		return s.guide.Publishing(r.Context(), r.URL.Query().Get("group"), r.URL.Query().Get("state"), num(r, "after"), int(num(r, "page")))
	})
	do(true, "/publish-next", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		if err := s.markJoined(r.Context()); err != nil {
			return nil, err
		}
		m, left, err := s.guide.PublishNext(r.Context(), a.Email, str(in, "basis"), str(in, "state"))
		return map[string]any{"changed": m.Changed, "asked": m.Asked, "refused": m.Refused, "left": left}, err
	})
	do(true, "/duplicates/far", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		n, left, err := s.guide.SettleFar(r.Context(), a.Email, str(in, "basis"))
		return map[string]int{"changed": n, "left": left}, err
	})
	do(true, "/imports/{id}/undo", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		n, err := s.guide.Undo(r.Context(), a.Email, id(r))
		return map[string]int64{"changed": n}, err
	})
	do(false, "/duplicates/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		keep, _ := in["keep"].(float64)
		return nil, s.guide.DecideDuplicate(r.Context(), a.Email, id(r), in["same"] == true, int64(keep))
	})
	do(true, "/duplicates/{id}/undo", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return nil, s.guide.UndoDuplicate(r.Context(), a.Email, id(r), str(in, "why"))
	})
	do(true, "/imports", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		n, err := s.guide.Queue(r.Context(), str(in, "kind"), str(in, "file"), in["dry"] == true, a.Email)
		return map[string]int64{"id": n}, err
	})
	m.HandleFunc("GET /admin/api/guide/images/{id}", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		path, err := s.guide.ImageFile(r.Context(), id(r), r.URL.Query().Get("large") == "1")
		s.privateFile(w, r, path, "image/jpeg", err)
	}))

	// Ownership and invitations: super admins only, reading included.
	m.HandleFunc("GET /admin/api/guide/claims", s.adminAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		list, err := s.guide.Claims(r.Context(), r.URL.Query().Get("status"), num(r, "before"))
		if err != nil {
			s.guideErr(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, list)
	}))
	m.HandleFunc("GET /admin/api/guide/evidence/{id}", s.adminAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		path, mime, err := s.guide.EvidenceFile(r.Context(), id(r))
		if err == nil {
			err = s.guide.Tell(r.Context(), a.Email, "document_opened", 0, "document "+r.PathValue("id"))
		}
		s.privateFile(w, r, path, mime, err)
	}))
	m.HandleFunc("GET /admin/api/guide/invites", s.adminAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		list, err := s.guide.Invites(r.Context(), num(r, "before"))
		if err != nil {
			s.guideErr(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"invites": list, "on": invitesOn(), "per_day": invitesPerDay()})
	}))
	do(true, "/claims/{id}", s.decideClaim)
	do(true, "/hold/{id}", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		note := clip(strings.TrimSpace(str(in, "note")), 300)
		if len(note) < 10 {
			return nil, bad("write how you checked who runs this hotel")
		}
		if err := s.useTOTP(r.Context(), a, str(in, "code")); err != nil {
			return nil, err
		}
		if _, err := s.control.TenantByID(r.Context(), id(r)); err != nil {
			return nil, err
		}
		if err := s.control.SetOwnershipHold(r.Context(), id(r), ""); err != nil {
			return nil, err
		}
		return nil, s.control.RecordAdmin(r.Context(), a, "ownership_checked", id(r), note)
	})
	m.HandleFunc("GET /admin/api/guide/held", s.adminAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		rows, err := s.control.db.QueryContext(r.Context(), `SELECT id,name,phone,city,ownership_hold FROM tenants WHERE ownership_hold!='' ORDER BY id DESC LIMIT 100`)
		if err != nil {
			s.writeErr(w, err)
			return
		}
		defer rows.Close()
		out := []map[string]any{}
		for rows.Next() {
			var id int64
			var name, phone, city, why string
			if rows.Scan(&id, &name, &phone, &city, &why) == nil {
				out = append(out, map[string]any{"id": id, "name": name, "phone": phone, "city": city, "why": why})
			}
		}
		writeJSON(w, 200, out)
	}))
	do(true, "/hotels/{id}/invite", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		if !invitesOn() {
			return nil, bad("invitations are switched off (HMS_DIRECTORY_INVITES)")
		}
		text, err := s.guide.DraftInvite(r.Context(), a.Email, s.cfg.PublicURL, Brand(), id(r), str(in, "basis"))
		return map[string]string{"text": text}, err
	})
	// One invitation for each press of the button: there is no "send all".
	do(true, "/invites/{id}/send", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		sms := s.smsProvider()
		if !invitesOn() || !sms.enabled() {
			return nil, bad("invitations or SMS are switched off")
		}
		if str(in, "confirm") != "send" {
			return nil, bad("read the message first, then confirm")
		}
		phone, text, err := s.guide.TakeInvite(r.Context(), a.Email, id(r), invitesPerDay())
		if err != nil {
			return nil, err
		}
		sent := s.track(0, "sms", "directory_invite", sms.Send(r.Context(), phone[1:], text))
		if err := s.guide.InviteDone(context.WithoutCancel(r.Context()), id(r), sent); err != nil {
			return nil, err
		}
		if sent != nil {
			return nil, bad("the SMS company refused the message. It is marked as failed")
		}
		return nil, nil
	})

	m.HandleFunc("POST /admin/api/mfa/start", s.adminMay("", s.mfaStart))
	m.HandleFunc("POST /admin/api/mfa/confirm", s.adminMay("", s.mfaConfirm))
}

func str(in map[string]any, k string) string {
	switch v := in[k].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func invitesPerDay() int {
	n, err := strconv.Atoi(os.Getenv("HMS_DIRECTORY_INVITES_PER_DAY"))
	if err != nil || n < 0 || n > 200 {
		return 20
	}
	return n
}

func (s *Server) privateFile(w http.ResponseWriter, r *http.Request, path, mime string, err error) {
	if err != nil {
		s.guideErr(w, err)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="document`+filepath.Ext(path)+`"`)
	http.ServeFile(w, r, path)
}

func (s *Server) decideClaim(r *http.Request, a Admin, in map[string]any) (any, error) {
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	reason := str(in, "reason")
	switch act := str(in, "action"); act {
	case "reject":
		return nil, s.guide.RejectClaim(ctx, a.Email, id, reason)
	case "approve":
		if err := s.mayApprove(ctx, a, id); err != nil {
			return nil, err
		}
		if err := s.useTOTP(ctx, a, str(in, "code")); err != nil {
			return nil, err
		}
		phone, name, hotelID, err := s.guide.ApproveClaim(ctx, a.Email, id, guide.Decision{Evidence: str(in, "evidence"), Callback: str(in, "callback")})
		if err != nil {
			return nil, err
		}
		s.control.RecordAdmin(ctx, a, "claim_approved", 0, fmt.Sprintf("claim %d, %s", id, name))
		// Someone who registered while waiting gets the record now.
		var tenant int64
		next := "The owner can now sign up with the same phone number."
		if s.control.db.QueryRowContext(ctx, `SELECT o.tenant_id FROM owners o JOIN tenants t ON t.id=o.tenant_id WHERE o.phone=? AND t.ownership_hold!=''`, phone).Scan(&tenant) == nil {
			if t, err := s.control.TenantByID(ctx, tenant); err == nil && guide.Key(t.Name) == guide.Key(name) {
				if err := s.joinOwner(ctx, a, hotelID, t, phone); err != nil {
					return nil, err
				}
				next = "Their registered hotel is joined and can take bookings once it is set up."
			}
		}
		if sms := s.smsProvider(); sms.enabled() {
			s.track(0, "sms", "claim_approved", sms.Send(ctx, phone[1:], fitBest(name, "Your claim to (hotel) is approved. Sign up or log in with this number: "+s.cfg.PublicURL+"/signup")))
		}
		return map[string]string{"next": next}, nil
	case "suspend", "restore":
		if err := s.useTOTP(ctx, a, str(in, "code")); err != nil {
			return nil, err
		}
		tenant, err := s.guide.SuspendClaim(ctx, a.Email, id, act == "suspend", reason)
		if err != nil || tenant == 0 {
			return nil, err
		}
		why := ""
		if act == "suspend" {
			why = "Ownership is being reviewed."
		}
		if err := s.control.SetOwnershipHold(ctx, tenant, why); err != nil {
			return nil, err
		}
		return nil, s.control.RecordAdmin(ctx, a, "claim_"+act, tenant, reason)
	case "link":
		tenant, _ := strconv.ParseInt(str(in, "tenant"), 10, 64)
		t, err := s.control.TenantByID(ctx, tenant)
		if err != nil {
			return nil, err
		}
		if err := s.useTOTP(ctx, a, str(in, "code")); err != nil {
			return nil, err
		}
		var phone string
		var hotelID int64
		if err := s.guide.DB.QueryRowContext(ctx, `SELECT phone,hotel_id FROM claims WHERE id=? AND status='approved'`, id).Scan(&phone, &hotelID); err != nil {
			return nil, bad("only an approved claim can be joined to a registered hotel")
		}
		return nil, s.joinOwner(ctx, a, hotelID, t, phone)
	}
	return nil, bad("unknown action")
}

// joinOwner joins a record to a registered hotel whose owner signed up with
// the claim's own number.
func (s *Server) joinOwner(ctx context.Context, a Admin, hotelID int64, t Tenant, phone string) error {
	var owner string
	if err := s.control.db.QueryRowContext(ctx, `SELECT coalesce(phone,'') FROM owners WHERE tenant_id=? AND phone_verified_at IS NOT NULL`, t.ID).Scan(&owner); err != nil || owner != phone {
		return bad("the registered owner's phone isn't the one this claim was approved for")
	}
	if err := s.guide.Link(ctx, a.Email, hotelID, t.ID, owner); err != nil {
		return err
	}
	if err := s.control.SetOwnershipHold(ctx, t.ID, ""); err != nil {
		return err
	}
	return s.control.RecordAdmin(ctx, a, "claim_linked", t.ID, fmt.Sprintf("guide record %d", hotelID))
}

// mayApprove stops a person approving their own claim, and, when there is a
// second super admin who could do it, approving a hotel whose phone number
// they checked themselves.
func (s *Server) mayApprove(ctx context.Context, a Admin, claim int64) error {
	var phone, checkedBy string
	err := s.guide.DB.QueryRowContext(ctx, `SELECT c.phone,coalesce((SELECT decided_by FROM contacts WHERE hotel_id=c.hotel_id AND kind='phone' AND value=c.phone AND status='approved'),'') FROM claims c WHERE c.id=?`, claim).Scan(&phone, &checkedBy)
	if err != nil {
		return guide.ErrNotFound
	}
	var own int
	if err := s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM owners WHERE phone=? AND lower(coalesce(email,''))=?`, phone, a.Email).Scan(&own); err != nil {
		return err
	}
	if own > 0 {
		return bad("you can't approve your own claim")
	}
	var others int
	if err := s.control.db.QueryRowContext(ctx, `SELECT count(*) FROM admins WHERE role='super' AND totp_on=1 AND id!=?`, a.ID).Scan(&others); err != nil {
		return err
	}
	if checkedBy == a.Email && others > 0 {
		return bad("you checked this hotel's phone number, so another super admin must approve the claim")
	}
	return nil
}

// ---- authenticator app ----

func (s *Server) totpSecret(ctx context.Context, a Admin) (secret string, last int64, on bool, err error) {
	var sealed []byte
	if err = s.control.db.QueryRowContext(ctx, `SELECT totp,totp_step,totp_on FROM admins WHERE id=?`, a.ID).Scan(&sealed, &last, &on); err != nil || len(sealed) == 0 {
		return "", last, false, err
	}
	for _, key := range append([]string{s.cfg.Secret}, s.cfg.PreviousSecrets...) {
		if key == "" {
			continue
		}
		c, e := providerCipher(key)
		if e != nil || len(sealed) < c.NonceSize() {
			continue
		}
		if b, e := c.Open(nil, sealed[:c.NonceSize()], sealed[c.NonceSize():], []byte("totp")); e == nil {
			return string(b), last, on, nil
		}
	}
	return "", last, on, errors.New("the saved authenticator key can't be read; was HMS_SECRET changed?")
}

// useTOTP accepts a code once.
func (s *Server) useTOTP(ctx context.Context, a Admin, code string) error {
	secret, last, on, err := s.totpSecret(ctx, a)
	if err != nil {
		return err
	}
	if !on {
		return bad("set up your authenticator app first (Hotel guide, Security)")
	}
	key := accountKey("admin-code", a.Email)
	if wait := s.accountFails.Wait(key); wait > 0 {
		return bad("too many wrong codes. Wait a few minutes")
	}
	step, ok := auth.CheckTOTP(secret, strings.ReplaceAll(code, " ", ""), s.now(), last)
	if ok {
		res, err := s.control.db.ExecContext(ctx, `UPDATE admins SET totp_step=? WHERE id=? AND totp_step<?`, step, a.ID, step)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return nil
		}
	}
	s.accountFails.Fail(key)
	return bad("that code isn't right. Type the newest one from your authenticator app")
}

func (s *Server) mfaStart(w http.ResponseWriter, r *http.Request, a Admin) {
	w.Header().Set("Cache-Control", "no-store")
	if a.MFA {
		s.writeErr(w, bad("your authenticator app is already set up"))
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		s.writeErr(w, err)
		return
	}
	c, err := providerCipher(s.cfg.Secret)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	nonce := make([]byte, c.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		s.writeErr(w, err)
		return
	}
	if _, err := s.control.db.ExecContext(r.Context(), `UPDATE admins SET totp=?,totp_step=0 WHERE id=? AND totp_on=0`, c.Seal(nonce, nonce, []byte(secret), []byte("totp")), a.ID); err != nil {
		s.writeErr(w, err)
		return
	}
	link := "otpauth://totp/" + url.PathEscape(Brand()+":"+a.Email) + "?" + url.Values{"secret": {secret}, "issuer": {Brand()}}.Encode()
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "link": link})
}

func (s *Server) mfaConfirm(w http.ResponseWriter, r *http.Request, a Admin) {
	var in struct{ Code string }
	if err := readJSON(w, r, &in, 1024); err != nil {
		s.writeErr(w, err)
		return
	}
	secret, last, on, err := s.totpSecret(r.Context(), a)
	if err != nil || on || secret == "" {
		s.writeErr(w, bad("start again: ask for a new key"))
		return
	}
	step, ok := auth.CheckTOTP(secret, strings.ReplaceAll(in.Code, " ", ""), s.now(), last)
	if !ok {
		s.writeErr(w, bad("that code isn't right. Check the phone's clock and type the newest code"))
		return
	}
	if _, err := s.control.db.ExecContext(r.Context(), `UPDATE admins SET totp_on=1,totp_step=? WHERE id=?`, step, a.ID); err != nil {
		s.writeErr(w, err)
		return
	}
	s.control.RecordAdmin(r.Context(), a, "authenticator_on", 0, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// SetAdminRole changes what an admin may do (command line only).
func SetAdminRole(ctx context.Context, dataDir string, id int64, role string) error {
	if _, ok := adminRoles[role]; !ok {
		return errors.New("the role is super, reviewer, support, finance or marketing")
	}
	c, err := openControl(filepath.Join(dataDir, "control.db"))
	if err != nil {
		return err
	}
	defer c.close()
	_, err = c.db.ExecContext(ctx, `UPDATE admins SET role=? WHERE id=?`, role, id)
	return err
}

// goalHotels is the owner's aim for the first year (T88): registered hotels,
// never names in a list. How many really use the system is shown beside it.
const goalHotels = 1000

// errOldScreen: a decision must say which version of a position it is about.
const errOldScreen = guide.Problem("this page is from before an update. Reload it and look again")

// pinChoices reads the positions a person decided, each with the version the
// screen showed and what they saw there (T149).
func pinChoices(in map[string]any) ([]guide.PinChoice, error) {
	list, _ := in["pins"].([]any)
	var out []guide.PinChoice
	for _, x := range list {
		m, _ := x.(map[string]any)
		id, _ := m["id"].(float64)
		c := guide.PinChoice{ID: int64(id), Version: str(m, "version"), Exact: str(m, "exact")}
		if c.Version == "" {
			return nil, errOldScreen
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, guide.Problem("choose at least one position. If you did, reload the page")
	}
	return out, nil
}

func idList(in map[string]any) (ids []int64) {
	list, _ := in["ids"].([]any)
	for _, x := range list {
		if f, ok := x.(float64); ok {
			ids = append(ids, int64(f))
		}
	}
	return ids
}

func (s *Server) joinedByState(ctx context.Context) (map[string]int, error) {
	rows, err := s.control.db.QueryContext(ctx, `SELECT state,count(*) FROM tenants GROUP BY state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

// ownerSteps is how far hotels get, from confirming a phone to real use.
func (s *Server) ownerSteps(ctx context.Context, registered, active int) (list [][2]any, err error) {
	var tried, ready, booked int
	err = s.control.db.QueryRowContext(ctx, `SELECT (SELECT count(DISTINCT phone) FROM signups WHERE purpose='signup' AND verified_at IS NOT NULL),
	 (SELECT count(*) FROM listings WHERE ready=1),(SELECT count(DISTINCT tenant_id) FROM payments WHERE status='confirmed')`).Scan(&tried, &ready, &booked)
	return [][2]any{{"Confirmed a phone", max(tried, registered)}, {"Registered", registered}, {"Page ready for guests", ready}, {"Paid online or by transfer at least once", booked}, {"Took a booking this month", active}}, err
}

// markJoined tells the directory which hotels have joined, by name and state.
func (s *Server) markJoined(ctx context.Context) error {
	rows, err := s.control.db.QueryContext(ctx, `SELECT name,state FROM tenants`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var joined []guide.Joined
	for rows.Next() {
		var j guide.Joined
		if err := rows.Scan(&j.Name, &j.State); err != nil {
			return err
		}
		joined = append(joined, j)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return s.guide.MarkJoined(ctx, joined)
}

// guidePlaces joins two separate counts for each place: records in the
// directory, and hotels that really registered.
func (s *Server) guidePlaces(r *http.Request) (any, error) {
	q := r.URL.Query()
	state, by := q.Get("state"), q.Get("by")
	page, size := paging(q, 40)
	out, err := s.guide.Places(r.Context(), state, by, q.Get("q"), page, size)
	if err != nil || by == "lga" { // a registered hotel doesn't give its LGA
		return out, err
	}
	towns := url.Values{}
	if state != "" {
		towns.Set("towns", "1")
	}
	list, _, _, _, err := s.areas(r.Context(), s.ask(30), towns, true)
	if err != nil {
		return nil, err
	}
	have := map[string]map[string]any{}
	for _, x := range list {
		if state == "" {
			have[strings.ToLower(x["state"].(string))] = x
		} else if x["state"] == state {
			have[strings.ToLower(x["city"].(string))] = x
		}
	}
	for _, p := range out["places"].([]guide.Row) {
		x := have[strings.ToLower(p["place"].(string))]
		for _, k := range []string{"total", "open", "bookings", "paying"} {
			p["reg_"+k] = 0
			if x != nil {
				p["reg_"+k] = x[k]
			}
		}
	}
	return out, nil
}
