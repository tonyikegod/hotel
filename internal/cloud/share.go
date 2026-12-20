package cloud

import (
	"fmt"
	"net/url"
	"strings"
)

// shareHotel opens WhatsApp with a hotel's name, address, place on the map and
// page ready to send (T110). The person chooses who gets it and presses send.
// Without an approved position there is no map link: the address has to do.
func shareHotel(name, where string, lat, lng float64, link string) string {
	text := "*" + strings.ReplaceAll(name, "*", "") + "*\n" + where
	if lat != 0 || lng != 0 {
		text += fmt.Sprintf("\nMap: https://www.google.com/maps/search/?api=1&query=%.6f,%.6f", lat, lng)
	}
	return "https://wa.me/?text=" + url.QueryEscape(text+"\nMore: "+link)
}
