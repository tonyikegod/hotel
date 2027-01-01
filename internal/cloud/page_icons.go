package cloud

import "html/template"

// pageIcons are the outlines on a hotel's page and in its social links form,
// one 24 by 24 path each. The networks' are plain pictures of our own (a
// camera, people, a briefcase), always next to the name: the companies' logos
// are theirs, with rules on how they may be shown.
var pageIcons = map[string]string{
	"facebook":  "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7M2.5 20a6.5 6.5 0 0 1 13 0M16 4.3a3.5 3.5 0 0 1 0 6.4M18 14a6.5 6.5 0 0 1 3.5 6",
	"instagram": "M4 8h3l2-3h6l2 3h3v11H4zM12 16.5a3.2 3.2 0 1 0 0-6.4 3.2 3.2 0 0 0 0 6.4",
	"x":         "M4 10v4h3l8 4V6l-8 4zM18.5 9a4 4 0 0 1 0 6M8 14.5V19h3v-3",
	"tiktok":    "M7 3h10v18H7zM10.5 9v6l4-3z",
	"youtube":   "M3 5h18v12H3zM8 21h8M12 17v4",
	"linkedin":  "M3 8h18v11H3zM9 8V5h6v3M3 13h18",
	"threads":   "M3 5h12v8H9l-3 3v-3H3zM18 9h3v8h-2v3l-3-3h-5",
	"snapchat":  "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18M12 7v5l3 2",
	"pinterest": "M6 3h12v18l-6-4-6 4z",
	"telegram":  "M3 6h18v12H3zM3 7l9 7 9-7",
	"pin":       "M12 21s7-6.2 7-11a7 7 0 1 0-14 0c0 4.8 7 11 7 11M12 12.5a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5",
	"phone":     "M5 4h4l2 5-2.5 1.5a11 11 0 0 0 5 5L15 13l5 2v4a1 1 0 0 1-1 1A15 15 0 0 1 4 5a1 1 0 0 1 1-1",
	"mail":      "M3 6h18v12H3zM3 7l9 7 9-7",
	"web":       "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18M3 12h18M12 3c3.5 4 3.5 14 0 18M12 3c-3.5 4-3.5 14 0 18",
}

// pageIcon draws one; a name we don't know draws nothing.
func pageIcon(name string) template.HTML {
	d := pageIcons[name]
	if d == "" {
		return ""
	}
	return template.HTML(`<svg class="ic" viewBox="0 0 24 24" aria-hidden="true"><path d="` + d + `"/></svg>`)
}
