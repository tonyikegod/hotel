package cloud

import (
	"os"
	"strings"
	"testing"
)

// On a phone, "₦246,700" in a narrow card broke into "₦246,70" and "0".
// An amount now stays on one line and owner.js makes it smaller to fit.
func TestOwnerAmountsStayOnOneLine(t *testing.T) {
	page, err := os.ReadFile("owner_web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	js, err := os.ReadFile("owner_web/owner.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), ".stat .v{display:block;white-space:nowrap;overflow:hidden") {
		t.Error("the figures may break across lines again")
	}
	if !strings.Contains(string(js), "v.scrollWidth > v.clientWidth") {
		t.Error("nothing makes a figure that doesn't fit smaller")
	}
}
