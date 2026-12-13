package qr

import (
	"os"
	"strings"
	"testing"
)

// Generated independently with python-qrcode 8.2 QRData(mode=MODE_8BIT_BYTE),
// QRCode(version=4,error_correction=ERROR_CORRECT_M,mask_pattern=0,border=0).
func TestVectors(t *testing.T) {
	for name, s := range map[string]string{"code": "BK-AX34EF", "lan": "http://192.168.1.250:9090/staff/", "limit": strings.Repeat("a", 62)} {
		want, err := os.ReadFile("testdata/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		m, err := encode(s)
		if err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		for _, row := range m {
			for _, dark := range row {
				if dark {
					got.WriteByte('#')
				} else {
					got.WriteByte('.')
				}
			}
			got.WriteByte('\n')
		}
		if got.String() != string(want) {
			t.Errorf("%s mismatch", name)
		}
	}
	if _, err := SVG(strings.Repeat("a", 63)); err == nil {
		t.Fatal("oversize")
	}
}
