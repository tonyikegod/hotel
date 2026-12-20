package cloud

import (
	"strings"
	"testing"
)

// T97: the owner dashboard starts once. Alpine calls owner().init() by
// itself; x-init="init()" on top of it started a second 20-second status
// timer and loaded the first tab twice.
func TestOwnerDashboardStartsOnce(t *testing.T) {
	if strings.Contains(string(ownerHTML), `x-init="init()"`) {
		t.Fatal(`owner_web/index.html calls init() through x-init as well; Alpine already calls it once`)
	}
}
