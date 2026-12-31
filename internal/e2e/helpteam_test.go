package e2e

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Several people work on guests' requests: who has one is seen by the hotel
// and never by the guest, two at once can't both take it, and a message that
// couldn't be sent says so instead of looking delivered (T193).
func TestWorkingOnRequestsTogether(t *testing.T) {
	box, clock := newSMSBox(t), &testClock{t: time.Now()}
	ts, _ := transferCloud(t, t.TempDir(), box, clock)
	owner, admin, rt := cloudHotel(t, ts, "palmcourt")
	_, other, _ := cloudHotel(t, ts, "lagoonview")
	_, page := helpStay(t, box, ts.URL, owner, "palmcourt", rt, "req-1", "Tolu Bakare")
	person := func(name string) *client {
		admin.must("POST", "/api/v1/staff", map[string]any{"username": name, "full_name": "Ms " + name, "password": name + "-password", "role": "frontdesk"})
		return staffLogin(t, ts.URL+"/h/palmcourt/staff", name, name+"-password")
	}
	ada, bisi := person("ada"), person("bisi")
	for i, about := range []string{"other", "arrival"} {
		clock.move(time.Minute)
		if postHelp(t, ts.URL+page+"/help", url.Values{"about": {about}, "words": {"Question " + about}, "once": {fmt.Sprint("guest-ask-", i)}}) != 303 {
			t.Fatal("asking")
		}
	}
	list := func(c *client, show string) (out []map[string]any) {
		for _, x := range c.must("GET", "/api/v1/help?show="+show, nil)["items"].([]any) {
			out = append(out, x.(map[string]any)["request"].(map[string]any))
		}
		return
	}
	n := 0
	do := func(c *client, r map[string]any, what, words string) (int, map[string]any) {
		n++
		code, out := c.call("POST", "/api/v1/help/"+jsonText(r["id"]), map[string]any{"rev": r["rev"], "do": what, "words": words, "once": fmt.Sprint("desk-one-", n)})
		if code == 200 {
			for k, v := range out["request"].(map[string]any) {
				r[k] = v
			}
		}
		return code, out
	}
	all := list(ada, "open")
	first, second := all[0], all[1]
	mine := map[string]any{"id": second["id"], "rev": second["rev"]}

	if c, _ := do(other, second, "took", ""); c != 404 {
		t.Error("another hotel took it", c)
	}
	if c, out := do(ada, second, "took", "hidden words"); c != 200 || second["taken_by"] != "Ms ada" || strings.Contains(fmt.Sprint(out["log"]), "hidden words") || out["told"] == true {
		t.Fatal(c, out)
	}
	if c, _ := do(bisi, mine, "took", ""); c != 409 {
		t.Error("two people took it at once", c)
	}
	if c, _ := do(ada, second, "took", ""); c != 400 {
		t.Error("taken twice", c)
	}
	if free := list(bisi, "free"); len(free) != 1 || free[0]["id"] != first["id"] {
		t.Error("the list of those nobody has:", free)
	}
	if c, _ := do(bisi, second, "took", ""); c != 200 || second["taken_by"] != "Ms bisi" {
		t.Error("taking over", c)
	}
	due := second["due"]
	if c, _ := do(bisi, second, "urgent", ""); c != 200 || second["urgent"] != true || second["due"] != due {
		t.Error("urgent changes no deadline:", second)
	}
	if now := list(ada, "open"); now[0]["id"] != second["id"] {
		t.Error("the urgent one comes first")
	}
	if p := getPage(t, ts.URL+page+"/help"); strings.Contains(p, "bisi") || strings.Contains(p, "urgent") || strings.Contains(p, "Took") {
		t.Error("the guest sees how the hotel works")
	}

	// Whoever answers first has it. The SMS company is down: the answer is
	// kept, and the screen doesn't call it sent.
	box.set(true)
	c, out := do(ada, first, "wrote", "Yes.")
	if c != 200 || first["taken_by"] != "Ms ada" || out["message"] != "waiting" {
		t.Fatal(c, first, out["message"])
	}
	box.set(false)
	if log := fmt.Sprint(admin.must("GET", "/api/v1/audit", nil)); !strings.Contains(log, "guest_help_took") || !strings.Contains(log, "guest_help_urgent") {
		t.Error("the activity log should say who took and marked it")
	}
	if c, _ := do(ada, first, "gave_back", ""); c != 200 || first["taken_by"] != "" {
		t.Error("giving it back", c)
	}
}
