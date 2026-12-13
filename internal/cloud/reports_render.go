package cloud

import (
	"fmt"
	"html/template"
	"strings"
)

// renderReport turns a report into the plain-text and HTML parts of the
// email. The HTML is deliberately plain: tables and inline styles only, no
// images, scripts or web fonts, because that is what Gmail and phone mail
// apps show reliably.
func renderReport(v reportView) (text, html string, err error) {
	var b strings.Builder
	if err := reportHTML.Execute(&b, v); err != nil {
		return "", "", err
	}
	return reportText(v), b.String(), nil
}

func reportText(v reportView) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n%s: %s\n", v.Hotel, v.Title, v.Subtitle)
	for _, n := range v.Notes {
		fmt.Fprintf(&b, "Note: %s\n", n)
	}
	b.WriteString("\n")
	for _, st := range v.Stats {
		fmt.Fprintf(&b, "%s: %s", st.Label, st.Value)
		if st.Change != "" {
			fmt.Fprintf(&b, " (%s)", st.Change)
		}
		b.WriteString("\n")
	}
	for _, sec := range v.Sections {
		fmt.Fprintf(&b, "\n%s\n%s\n", strings.ToUpper(sec.Title), strings.Repeat("-", len(sec.Title)))
		for _, l := range sec.Lines {
			b.WriteString(l + "\n")
		}
		for _, row := range sec.Rows {
			cells := []string{}
			for _, c := range row {
				if c != "" {
					cells = append(cells, c)
				}
			}
			b.WriteString("- " + strings.Join(cells, " | ") + "\n")
		}
		if len(sec.Lines) == 0 && len(sec.Rows) == 0 && sec.Empty != "" {
			b.WriteString(sec.Empty + "\n")
		}
	}
	b.WriteString("\n")
	for _, f := range v.Footer {
		b.WriteString(f + "\n")
	}
	fmt.Fprintf(&b, "\nTo change the time of these emails or stop them, open your dashboard, then Alerts:\n%s\n", v.Settings)
	return b.String()
}

var reportHTML = template.Must(template.New("report").Funcs(template.FuncMap{
	"last": func(i int, row []string) bool { return i == len(row)-1 },
}).Parse(`<!DOCTYPE html>
<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:0;background:#f3f4f6;font-family:Arial,Helvetica,sans-serif;color:#1f2937">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#f3f4f6"><tr><td align="center" style="padding:16px 8px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:600px;background:#ffffff;border-radius:8px">
<tr><td style="padding:20px 20px 8px">
<div style="font-size:13px;color:#6b7280">{{.Hotel}}</div>
<h1 style="margin:4px 0 2px;font-size:22px;color:#111827">{{.Title}}</h1>
<div style="font-size:14px;color:#4b5563">{{.Subtitle}}</div>
{{range .Notes}}<div style="margin-top:10px;padding:8px 10px;background:#fef3c7;border-radius:6px;font-size:13px;color:#78350f">{{.}}</div>{{end}}
</td></tr>
{{if .Stats}}<tr><td style="padding:8px 20px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:14px">
{{range .Stats}}<tr>
<td style="padding:7px 0;border-bottom:1px solid #e5e7eb;color:#4b5563">{{.Label}}</td>
<td align="right" style="padding:7px 0;border-bottom:1px solid #e5e7eb;font-weight:bold;color:#111827">{{.Value}}{{if .Change}}<br><span style="font-weight:normal;font-size:12px;color:{{if .Good}}#047857{{else if .Bad}}#b91c1c{{else}}#6b7280{{end}}">{{.Change}}</span>{{end}}</td>
</tr>{{end}}
</table></td></tr>{{end}}
{{range $sec := .Sections}}<tr><td style="padding:14px 20px 4px">
<h2 style="margin:0 0 6px;font-size:16px;color:#111827">{{.Title}}</h2>
{{range .Lines}}<p style="margin:0 0 6px;font-size:14px;color:#374151">{{.}}</p>{{end}}
{{if .Rows}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="font-size:13px">
{{if .Head}}<tr>{{range $i, $h := .Head}}<th {{if last $i $sec.Head}}align="right"{{else}}align="left"{{end}} style="padding:5px 6px 5px 0;border-bottom:2px solid #e5e7eb;color:#6b7280;font-weight:normal">{{$h}}</th>{{end}}</tr>{{end}}
{{range $row := .Rows}}<tr>{{range $i, $c := $row}}<td {{if last $i $row}}align="right"{{end}} style="padding:5px 6px 5px 0;border-bottom:1px solid #f3f4f6;color:#1f2937">{{$c}}</td>{{end}}</tr>{{end}}
</table>{{else if not .Lines}}<p style="margin:0 0 6px;font-size:14px;color:#6b7280">{{.Empty}}</p>{{end}}
</td></tr>{{end}}
<tr><td style="padding:18px 20px 20px;font-size:12px;color:#6b7280">
{{range .Footer}}<div>{{.}}</div>{{end}}
<p style="margin:12px 0 0">To change the time of these emails or stop them, open <a href="{{.Settings}}" style="color:#1d4ed8">your dashboard</a>, then Alerts.</p>
</td></tr>
</table></td></tr></table>
</body></html>
`))
