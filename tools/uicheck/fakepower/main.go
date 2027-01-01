// Command fakepower runs pretend smart switches for the browser checks: one
// on 127.0.1.1, one on 127.0.1.2 and so on, all on port 6668 like real ones.
// It switches nothing real.
//
// It reads commands on standard input: "on 3", "off 3", "stop 3" (no longer
// answers) and "start 3".
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"

	"hms/internal/tuya"
)

const key = "0123456789abcdef"

func main() {
	n := flag.Int("n", 1, "how many switches")
	flag.Parse()
	all := make([]*tuya.FakeDevice, *n)
	start := func(i int) {
		f, err := tuya.StartFakeOn(fmt.Sprintf("127.0.1.%d:6668", i+1), fmt.Sprintf("fake%d", i+1), key, "3.5")
		if err != nil {
			log.Fatal(err)
		}
		all[i] = f
	}
	for i := range all {
		start(i)
	}
	fmt.Println("ready")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var what string
		var i int
		if _, err := fmt.Sscan(in.Text(), &what, &i); err != nil || i < 1 || i > *n {
			log.Fatalf("not understood: %q", in.Text())
		}
		switch i--; what {
		case "on", "off":
			all[i].Flip("1", what == "on")
		case "stop":
			all[i].Close()
		case "start":
			start(i)
		}
		fmt.Println("done")
	}
}
