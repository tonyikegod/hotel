package hotel

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"hms/internal/store"
)

func testPNG(w, h int, clear bool) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{20, 60, 160, 255}
			if clear && (x < w/4 || x > 3*w/4) {
				c = color.NRGBA{}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func testJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(i * 7)
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	return buf.Bytes()
}

// A hotel that set its check-in rules, check-out rules and invoice text
// before T25 keeps them after the upgrade.
func TestProfileMigrationKeepsOldSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hotel.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	all, _ := fs.Sub(migrationsFS, "migrations")
	names, _ := fs.Glob(all, "*.sql")
	for _, n := range names {
		if n < "0014" {
			b, _ := fs.ReadFile(all, n)
			before[n] = &fstest.MapFile{Data: b}
		}
	}
	if err := store.Migrate(db, before); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"checkout_time": "11:00", "late_fee_kobo": "500000", "late_fee_pct": "0",
		"registration_required": "id_type,id_number", "invoice_header": "12 Marina Road", "invoice_footer": "GTBank 0123",
		"receipt_width": "58"} {
		if _, err := db.Exec(`INSERT INTO meta (key, value) VALUES (?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	h, err := Open(path) // runs 0014
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	p, err := h.GetProfile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := CheckoutRules{CheckInTime: "14:00", CheckoutTime: "11:00", LateFeeKobo: 5_000_00}
	if p.Checkout != want || !reflect.DeepEqual(p.Registration, []string{"id_type", "id_number"}) ||
		p.Invoice != (InvoiceSettings{Header: "12 Marina Road", Footer: "GTBank 0123", ReceiptWidth: 58}) {
		t.Fatalf("after the upgrade: %+v", p)
	}
}

func TestHotelProfile(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)

	p, _ := h.GetProfile(ctx)
	if p.Checkout != (CheckoutRules{CheckInTime: "14:00", CheckoutTime: "12:00"}) || p.Invoice.ReceiptWidth != 80 ||
		len(p.Registration) != 0 || p.Logo != "" {
		t.Fatalf("new hotel profile: %+v", p)
	}

	for _, bad := range []Contact{
		{Phone: "call me maybe"}, {Email: "bookings@"}, {Website: "javascript:alert(1)"}, {Address: strings.Repeat("a", 301)},
	} {
		if _, err := h.SaveContact(ctx, bad); CodeOf(err) != "invalid" {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}
	p, err := h.SaveContact(ctx, Contact{Address: " 12 Marina Road, Lagos ", Phone: "+234 803 000 0000",
		Email: "Bookings@Hotel.NG", Website: "https://hotel.ng"})
	if err != nil || p.Address != "12 Marina Road, Lagos" || p.Email != "bookings@hotel.ng" || p.UpdatedAt == "" {
		t.Fatalf("save contact: %v %+v", err, p)
	}

	if _, err := h.SetCheckoutRules(ctx, CheckoutRules{CheckInTime: "2pm", CheckoutTime: "12:00"}); CodeOf(err) != "invalid" {
		t.Fatalf("bad check-in time: %v", err)
	}
	if _, err := h.SetCheckoutRules(ctx, CheckoutRules{CheckInTime: "13:00", CheckoutTime: "11:30", LateFeePct: 50}); err != nil {
		t.Fatal(err)
	}
	h.SetRequiredRegistration(ctx, []string{"nationality", "id_number"})
	h.SetInvoiceSettings(ctx, InvoiceSettings{Header: "TIN 1234", Footer: "Thank you", ReceiptWidth: 58})

	// Logos: a wide PNG with a clear background stays PNG at 400 px; a photo
	// becomes a JPEG; anything else is refused; an empty upload removes it.
	p, err = h.SetLogo(ctx, testPNG(1600, 800, true))
	if err != nil || !strings.HasPrefix(p.Logo, "data:image/png;base64,") {
		t.Fatalf("PNG logo: %v %.40s", err, p.Logo)
	}
	mime, data, err := h.LogoImage(ctx)
	img, _ := png.Decode(bytes.NewReader(data))
	if err != nil || mime != "image/png" || img.Bounds().Dx() != 400 || img.Bounds().Dy() != 200 || len(data) > MaxLogoBytes {
		t.Fatalf("stored logo: %v %s %v %d bytes", err, mime, img.Bounds(), len(data))
	}
	if p, err = h.SetLogo(ctx, testJPEG(3000, 2000)); err != nil || !strings.HasPrefix(p.Logo, "data:image/jpeg;base64,") {
		t.Fatalf("JPEG logo: %v", err)
	}
	if _, err := h.SetLogo(ctx, []byte("<svg onload=alert(1)>")); CodeOf(err) != "invalid" {
		t.Fatalf("not a picture: %v", err)
	}

	// Everything reaches the VPS copy through the change log.
	dst := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 1000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	src, _ := h.GetProfile(ctx)
	vps, _ := dst.GetProfile(ctx)
	if !reflect.DeepEqual(src, vps) {
		t.Fatalf("VPS copy differs:\n%+v\n%+v", src, vps)
	}
	if vps.Checkout.CheckInTime != "13:00" || vps.Invoice.ReceiptWidth != 58 || len(vps.Registration) != 2 || vps.Phone != "+234 803 000 0000" {
		t.Fatalf("VPS copy: %+v", vps)
	}
	// ...and back onto a replacement PC.
	rows, seq, err := dst.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fresh := newTestHotel(t, c)
	if err := fresh.Restore(ctx, rows, seq); err != nil {
		t.Fatal(err)
	}
	if restored, _ := fresh.GetProfile(ctx); !reflect.DeepEqual(restored, src) {
		t.Fatalf("restored profile differs:\n%+v", restored)
	}

	if p, _ = h.SetLogo(ctx, nil); p.Logo != "" {
		t.Fatal("logo not removed")
	}
	if _, _, err := h.LogoImage(ctx); err != ErrNotFound {
		t.Fatalf("removed logo: %v", err)
	}
}

func TestLogProfileOnce(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)}

	// A new, empty PC logs nothing, so it can still be restored.
	empty := newTestHotel(t, c)
	if err := empty.LogProfileOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if ch, _ := empty.ChangesAfter(ctx, 0, 10); len(ch) != 0 {
		t.Fatalf("an empty PC logged %d changes", len(ch))
	}
	if err := empty.Restore(ctx, nil, 0); err != nil {
		t.Fatalf("an empty PC started once can't be restored: %v", err)
	}

	// A PC with hotel data logs its profile once, however often it starts.
	h := newTestHotel(t, c)
	seed(t, h, "101")
	before, _ := h.ChangesAfter(ctx, 0, 1000)
	for range 3 {
		if err := h.LogProfileOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	after, _ := h.ChangesAfter(ctx, 0, 1000)
	if len(after) != len(before)+1 || after[len(after)-1].Entity != "hotel_profile" {
		t.Fatalf("profile logged %d times", len(after)-len(before))
	}
}
