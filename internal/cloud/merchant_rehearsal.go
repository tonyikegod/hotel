package cloud

// Offline rehearsal only. No server, handler, production migration or provider
// implements this adapter. The caller supplies an isolated synthetic database.
// Verification is evidence for review, never permission to confirm or refund.
import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type rehearsalRoute struct {
	tenant int64
	hotel  string
	stay   string
	ref    string
	key    string

	provider string
	account  string
	version  string
	mode     string
	currency string
	kobo     int64
	at       string
}

type rehearsalEvidence struct {
	route  rehearsalRoute
	status string
	fee    int64
}

type rehearsalProvider interface {
	begin(context.Context, rehearsalRoute) error
	verify(context.Context, rehearsalRoute) (rehearsalEvidence, error)
}

var errRouteConflict = errors.New("merchant evidence needs review")

const rehearsalSchema = `
CREATE TABLE rehearsal_attempt (
 tenant INTEGER NOT NULL, hotel TEXT NOT NULL, stay TEXT NOT NULL,
 ref TEXT PRIMARY KEY, idem TEXT NOT NULL, provider TEXT NOT NULL,
 account TEXT NOT NULL, version TEXT NOT NULL, mode TEXT NOT NULL,
 currency TEXT NOT NULL, kobo INTEGER NOT NULL, created TEXT NOT NULL,
 UNIQUE(tenant,stay), UNIQUE(tenant,idem)
);
CREATE TRIGGER rehearsal_immutable BEFORE UPDATE ON rehearsal_attempt
 BEGIN SELECT RAISE(ABORT,'frozen route'); END;
CREATE TRIGGER rehearsal_keep BEFORE DELETE ON rehearsal_attempt
 BEGIN SELECT RAISE(ABORT,'retained route'); END;
CREATE TABLE rehearsal_verified (
 ref TEXT PRIMARY KEY REFERENCES rehearsal_attempt(ref),
 fee INTEGER NOT NULL CHECK(fee>=0)
);`

type merchantRehearsal struct {
	db *sql.DB
	// Supplied by the trusted synthetic registry, never callback data.
	allowed func(rehearsalRoute, bool) bool
	fake    rehearsalProvider
}

func (m merchantRehearsal) start(ctx context.Context, r rehearsalRoute) error {
	if r.tenant <= 0 || r.hotel == "" || r.stay == "" || r.ref == "" || r.key == "" ||
		r.provider != "paystack" || r.account == "" || r.version == "" ||
		r.mode != "test" || r.currency != "NGN" || r.kobo <= 0 || !m.allowed(r, true) {
		return errRouteConflict
	}
	if at, err := time.Parse(time.RFC3339, r.at); err != nil || at.UTC().Format(time.RFC3339) != r.at {
		return errRouteConflict
	}
	// The unique insert commits before the call. An ambiguous failure may
	// only be followed by lookup, including on a fresh process.
	result, err := m.db.ExecContext(ctx, `INSERT INTO rehearsal_attempt
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, r.tenant, r.hotel, r.stay,
		r.ref, r.key, r.provider, r.account, r.version, r.mode, r.currency, r.kobo, r.at)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		old, err := m.lookup(ctx, r.tenant, r.ref)
		if err != nil || old != r {
			return errRouteConflict
		}
		return m.check(ctx, r.tenant, r.ref)
	}
	if err := m.fake.begin(ctx, r); err != nil {
		return errRouteConflict
	}
	return m.check(ctx, r.tenant, r.ref)
}

func (m merchantRehearsal) lookup(ctx context.Context, tenant int64, ref string) (rehearsalRoute, error) {
	var r rehearsalRoute
	err := m.db.QueryRowContext(ctx, `SELECT tenant,hotel,stay,ref,idem,provider,account,version,mode,currency,kobo,created
		FROM rehearsal_attempt WHERE tenant=? AND ref=?`, tenant, ref).Scan(&r.tenant, &r.hotel, &r.stay, &r.ref, &r.key,
		&r.provider, &r.account, &r.version, &r.mode, &r.currency, &r.kobo, &r.at)
	return r, err
}

func (m merchantRehearsal) check(ctx context.Context, tenant int64, ref string) error {
	r, err := m.lookup(ctx, tenant, ref)
	if err != nil || !m.allowed(r, false) {
		return errRouteConflict
	}
	e, err := m.fake.verify(ctx, r)
	if err != nil || e.route != r || e.status != "success" || e.fee < 0 || e.fee > r.kobo {
		return errRouteConflict
	}
	if _, err := m.db.ExecContext(ctx, `INSERT INTO rehearsal_verified(ref,fee) VALUES(?,?) ON CONFLICT DO NOTHING`, ref, e.fee); err != nil {
		return err
	}
	var fee int64
	if err := m.db.QueryRowContext(ctx, `SELECT fee FROM rehearsal_verified WHERE ref=?`, ref).Scan(&fee); err != nil || fee != e.fee {
		return errRouteConflict
	}
	return nil
}
