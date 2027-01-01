package cloud

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReceiptPDFPaperAndHistory(t *testing.T) {
	rc := receipt{Tenant: Tenant{Name: "Harbour Hotel"}, Link: "https://example.com/r/ABCDEFGHJKMN", Paid: 9900, Total: 10000, Balance: 100}
	rc.Booking.Ref = "BK-123"
	rc.Booking.CheckIn = "2026-12-30"
	rc.Booking.CheckOut = "2026-12-31"
	for i := 0; i < 96; i++ {
		rc.Lines = append(rc.Lines, receiptLine{What: fmt.Sprintf("Payment-%03d", i), When: "30 Dec 2026, 3:04pm", Kobo: 100})
	}
	for _, value := range []string{"a4", "58", "80"} {
		p, ok := receiptPaperFor(value)
		if !ok {
			t.Fatal(value)
		}
		pdf := string(receiptPDFForPaper(rc, p))
		if !strings.HasPrefix(pdf, "%PDF-") || !strings.Contains(pdf, fmt.Sprintf("/MediaBox[0 0 %.2f ", p.width)) || !strings.Contains(pdf, "Page 2 of") {
			t.Fatalf("%s: incorrect paper or pagination", value)
		}
		for i := range rc.Lines {
			if !strings.Contains(pdf, fmt.Sprintf("Payment-%03d", i)) {
				t.Fatalf("%s: dropped payment %d", value, i)
			}
		}
	}
	if _, ok := receiptPaperFor("arbitrary"); ok {
		t.Fatal("invalid paper accepted")
	}
}

func TestReceiptShareOnlyIncludesPrivateLink(t *testing.T) {
	rc := receipt{Tenant: Tenant{Name: "Hotel"}, Link: "https://example.com/r/ABCDEFGHJKMN", Paid: 50000}
	rc.Booking.Guest.Name = "Private Guest"
	share, err := url.Parse(rc.ShareURL())
	if err != nil || share.Host != "wa.me" || share.Query().Get("text") != "My hotel receipt: "+rc.Link || strings.Contains(share.String(), "Private") {
		t.Fatal("share URL not limited to private link")
	}
}

func TestReceiptVerificationAndHotelLogo(t *testing.T) {
	secret := strings.Repeat("a", 40)
	token := "ABCDEFGHJKMN"
	code := receiptVerificationCode(secret, 17, "BK-123456", token)
	tenant, ref, ok := parseReceiptVerificationCode(code)
	if !ok || tenant != 17 || ref != "BK-123456" || strings.Contains(code, token) {
		t.Fatal("verification code leaked private token or failed to parse")
	}
	if code == receiptVerificationCode(secret, 18, ref, token) ||
		code == receiptVerificationCode(secret, tenant, "BK-654321", token) ||
		code == receiptVerificationCode(secret, tenant, ref, "different-token") {
		t.Fatal("verification not bound to hotel and receipt")
	}
	rc := receipt{Tenant: Tenant{ID: tenant, Name: "Harbour Hotel", Slug: "harbour"}, Total: 50000, Paid: 50000}
	rc.Booking.Ref = ref
	rc.VerifyURL = "https://ghms.ng/v/" + code
	if len(rc.VerifyURL) > 62 || rc.VerifyQR() == "" {
		t.Fatal("verification QR exceeds capacity")
	}
	beforeLogo := receiptFingerprint(secret, rc)
	logo := image.NewRGBA(image.Rect(0, 0, 20, 10))
	logo.Set(0, 0, color.RGBA{R: 40, G: 90, B: 60, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, logo); err != nil {
		t.Fatal(err)
	}
	rc.Logo = buf.Bytes()
	rc.Fingerprint = receiptFingerprint(secret, rc)
	if rc.Fingerprint == beforeLogo {
		t.Fatal("fingerprint ignores hotel logo")
	}
	for _, value := range []string{"a4", "58", "80"} {
		p, _ := receiptPaperFor(value)
		body := string(receiptPDFForPaper(rc, p))
		if !strings.Contains(body, "/Subtype/Image") || !strings.Contains(body, "/Logo Do") ||
			!strings.Contains(body, rc.Fingerprint) || !strings.Contains(body, "VERIFY THIS RECEIPT") ||
			!strings.Contains(body, " re f") {
			t.Fatalf("%s: missing logo, fingerprint or vector verification mark", value)
		}
	}
	rc.Paid++
	if receiptFingerprint(secret, rc) == rc.Fingerprint {
		t.Fatal("fingerprint ignored changed amount")
	}
}

func TestReceiptCompanyAndPrintSample(t *testing.T) {
	rc := receipt{Tenant: Tenant{Name: "Harbour Grand Hotel", Slug: "harbour"}, Paid: 5000000, Company: 2500000, Total: 7500000}
	rc.Booking.Ref = "BK-20270101"
	rc.Booking.Guest.Name = "Sample Guest"
	rc.Booking.RoomType = "Executive Suite"
	rc.Booking.CheckIn, rc.Booking.CheckOut = "2027-01-01", "2027-01-03"
	rc.VerifyURL = "https://ghms.ng/v/1.BK-20270101.abcdefabcdefabcd"
	rc.Fingerprint = "0123456789ABCDEF"
	rc.Printed = "1 Jan 2027, 9:00am"
	rc.Lines = []receiptLine{{What: "Bank transfer", Kobo: rc.Paid}, {What: "Charged to company", Kobo: rc.Company}}
	for _, format := range []string{"a4", "58", "80"} {
		paper, _ := receiptPaperFor(format)
		data := receiptPDFForPaper(rc, paper)
		if !bytes.Contains(data, []byte("NO GUEST BALANCE DUE")) || bytes.Contains(data, []byte("PAID IN FULL")) {
			t.Fatalf("%s: company credit must not be shown as cash paid", format)
		}
		if format == "a4" {
			if !bytes.Contains(data, []byte("/BaseFont/Times-Bold")) || !bytes.Contains(data, []byte("BT /F3 ")) {
				t.Fatal("A4 receipt lost its display typography")
			}
			if !bytes.Contains(data, []byte("/Count 1>>")) {
				t.Fatal("ordinary A4 receipt should fit on one page")
			}
		} else if bytes.Contains(data, []byte("BT /F3 ")) {
			t.Fatal("thermal receipts must keep their fixed-width typography")
		}
		if dir := os.Getenv("HMS_RECEIPT_SAMPLES"); dir != "" {
			if err := os.WriteFile(filepath.Join(dir, "receipt-"+format+".pdf"), data, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
