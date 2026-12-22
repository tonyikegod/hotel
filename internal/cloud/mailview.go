package cloud

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
)

// Emails as clean HTML (T117). Every email is sent with two parts: the plain
// text it always had, and the same words laid out as a simple page that
// reads well in Gmail, Outlook and phone mail apps, light or dark. Mail apps
// ignore most CSS, so the layout is tables with inline styles, one column,
// at most 560 px wide, no outside pictures and no script. The plain text is
// what the HTML is made from, so the two never say different things.

// mailView is what one email shows.
type mailView struct {
	Subject   string
	Preheader string // the grey line mail apps show beside the subject
	Text      string // the message in plain text, as always
	Code      string // a one-time code, shown large
	Button    string // the words on the button for a link alone on its line
	QR        bool   // a booking QR code attached as cid:booking@hms
	From      string // whose email it is, for the footer: the hotel or the platform
}

// mailFact is one "Label: value" line. The value may hold a link.
type mailFact struct {
	Label string
	Value template.HTML
}

type mailBlock struct {
	Kind  string // "p", "facts", "button"
	Lines []string
	Facts []mailFact
	HTML  template.HTML
	URL   string
	Label string
}

var (
	factLine = regexp.MustCompile(`^([A-Z][A-Za-z0-9 ’'()/-]{0,28}): (.+)$`)
	urlOnly  = regexp.MustCompile(`^https?://\S+$`)
	anyURL   = regexp.MustCompile(`https?://[^\s<>"]+[^\s<>".,;:!?)]`)
)

// mailBlocks reads plain text into paragraphs, lists of facts
// ("Check-in: 2 Jan") and buttons (a link alone in its paragraph).
func mailBlocks(text, button string) []mailBlock {
	var out []mailBlock
	for _, para := range strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n\n") {
		var lines []string
		for _, l := range strings.Split(para, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) == 0 {
			continue
		}
		if len(lines) == 1 && urlOnly.MatchString(lines[0]) {
			label := button
			if label == "" {
				label = "Open the link"
			}
			out = append(out, mailBlock{Kind: "button", URL: lines[0], Label: label})
			continue
		}
		// Lines of facts become a table; other lines around them stay text.
		var plain []string
		var facts []mailFact
		flush := func() {
			if len(plain) > 0 {
				out = append(out, mailBlock{Kind: "p", HTML: linkify(plain)})
				plain = nil
			}
			if len(facts) > 0 {
				out = append(out, mailBlock{Kind: "facts", Facts: facts})
				facts = nil
			}
		}
		// Facts come in twos or more ("Reference: …", "Room: …"); one line
		// with a colon is a sentence.
		n := 0
		for _, l := range lines {
			if m := factLine.FindStringSubmatch(l); m != nil && len(m[2]) <= 80 {
				n++
			}
		}
		for _, l := range lines {
			if m := factLine.FindStringSubmatch(l); n >= 2 && m != nil && len(m[2]) <= 80 {
				if len(plain) > 0 {
					flush()
				}
				facts = append(facts, mailFact{m[1], linkify([]string{m[2]})})
				continue
			}
			if len(facts) > 0 {
				flush()
			}
			plain = append(plain, l)
		}
		flush()
	}
	return out
}

// linkify escapes lines of text and makes their links clickable.
func linkify(lines []string) template.HTML {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteString("<br>")
		}
		last := 0
		for _, m := range anyURL.FindAllStringIndex(l, -1) {
			b.WriteString(template.HTMLEscapeString(l[last:m[0]]))
			u := template.HTMLEscapeString(l[m[0]:m[1]])
			b.WriteString(`<a href="` + u + `" style="color:#1d4ed8;text-decoration:underline;word-break:break-all">` + u + `</a>`)
			last = m[1]
		}
		b.WriteString(template.HTMLEscapeString(l[last:]))
	}
	return template.HTML(b.String())
}

// The layout. Colours: the site's blue (#1d4ed8) on white, grey text #475569.
// The "dark" meta tags let phone mail apps darken it sensibly.
var mailPage = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:0;background:#f1f5f9;-webkit-text-size-adjust:100%">
{{with .Preheader}}<div style="display:none;max-height:0;overflow:hidden;opacity:0;color:transparent">{{.}}</div>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="background:#f1f5f9"><tr><td align="center" style="padding:24px 12px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:560px">
<tr><td style="padding:0 4px 14px;font:700 18px/1.3 -apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#0f172a">{{.Brand}}</td></tr>
<tr><td style="background:#ffffff;border:1px solid #e2e8f0;border-radius:12px;padding:28px 24px;font:16px/1.55 -apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#0f172a">
<h1 style="margin:0 0 16px;font-size:21px;line-height:1.3;font-weight:700;color:#0f172a">{{.Heading}}</h1>
{{with .Code}}<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:4px 0 20px"><tr><td style="background:#eff6ff;border:1px solid #bfdbfe;border-radius:10px;padding:14px 22px;font:700 32px/1 'SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace;letter-spacing:8px;color:#1d4ed8">{{.}}</td></tr></table>{{end}}
{{range .Blocks}}{{if eq .Kind "p"}}<p style="margin:0 0 16px">{{.HTML}}</p>
{{else if eq .Kind "facts"}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 18px;border-top:1px solid #e2e8f0">{{range .Facts}}<tr><td style="padding:9px 12px 9px 0;border-bottom:1px solid #e2e8f0;color:#475569;font-size:14px;white-space:nowrap;vertical-align:top">{{.Label}}</td><td style="padding:9px 0;border-bottom:1px solid #e2e8f0;font-weight:600;text-align:right">{{.Value}}</td></tr>{{end}}</table>
{{else if eq .Kind "button"}}<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:4px 0 20px"><tr><td style="border-radius:10px;background:#1d4ed8"><a href="{{.URL}}" style="display:inline-block;padding:13px 22px;font-weight:700;font-size:16px;color:#ffffff;text-decoration:none;border-radius:10px">{{.Label}}</a></td></tr></table>
<p style="margin:0 0 16px;font-size:13px;color:#475569">Or copy this link: <span style="word-break:break-all">{{.URL}}</span></p>
{{end}}{{end}}
{{if .QR}}<p style="margin:8px 0 0;text-align:center"><img src="cid:booking@hms" width="180" height="180" alt="Your booking QR code" style="display:inline-block;border:0"></p>{{end}}
</td></tr>
<tr><td style="padding:16px 4px 0;font:13px/1.5 -apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#64748b">{{.Footer}}</td></tr>
</table></td></tr></table></body></html>`))

// mailHTML lays out an email.
func mailHTML(v mailView) string {
	heading := v.Subject
	if v.Code != "" {
		heading = "Your code"
	}
	footer := "This is an automatic email from " + Brand() + ". Please don't reply to it."
	if v.From != "" && v.From != Brand() {
		footer = "Sent for " + v.From + " by " + Brand() + "."
	}
	blocks := mailBlocks(v.Text, v.Button)
	if v.Code != "" { // the code is shown large: the sentence that holds it goes
		keep := blocks[:0]
		for _, b := range blocks {
			if !strings.Contains(string(b.HTML), v.Code) {
				keep = append(keep, b)
			}
		}
		blocks = keep
	}
	var b bytes.Buffer
	mailPage.Execute(&b, map[string]any{
		"Subject": v.Subject, "Preheader": v.Preheader, "Heading": heading, "Code": v.Code, "QR": v.QR,
		"Blocks": blocks, "Brand": Brand(), "Footer": footer,
	})
	return b.String()
}
