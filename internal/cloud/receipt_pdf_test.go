package cloud

import (
	"fmt"
	"net/url"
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
