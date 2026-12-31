package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestReview(t *testing.T) {
	data, err := os.ReadFile("example.json")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(data), "Demo 01", "<script>bad</script>", 1)
	var b bytes.Buffer
	if err = render(t.Context(), strings.NewReader(s), &b); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"₦201,250.00", "₦1,250.00", "₦300,000.00", "₦2,450,000.00", "−₦30,000.00", "Unavailable", "&lt;script&gt;"} {
		if !strings.Contains(b.String(), want) {
			t.Fatal(want)
		}
	}
	if strings.Contains(b.String(), "<script>") || b.Len() > 50000 {
		t.Fatal("unsafe or excessive output")
	}
	for _, bad := range []string{s + "{}", strings.Replace(s, "Practice Hotel", "Other", 1), strings.Repeat(" ", 1<<20) + s, strings.Replace(s, "ObservedAt", "credentials", 1)} {
		b.Reset()
		if err := render(t.Context(), strings.NewReader(bad), &b); err == nil || b.Len() != 0 {
			t.Fatal("accepted bad input")
		}
	}
	if money(-1<<63) != "−₦92,233,720,368,547,758.08" {
		t.Fatal(money(-1 << 63))
	}
}
