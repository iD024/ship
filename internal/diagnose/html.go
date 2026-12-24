package diagnose

import (
	"encoding/json"
	"html/template"
	"io"
	"strings"
	"time"
)

// RenderHTML writes the timeline as one static, self-contained page: inline CSS, no
// scripts needed (rows open with <details>), light and dark by the reader's setting.
func RenderHTML(in *Input, w io.Writer) error {
	type hrow struct {
		Day, Time, Role, Text string
		Warn, NewDay          bool
		Item, Ref, JSON       string
		Tail                  string
	}
	var rows []hrow
	day := ""
	for _, r := range Timeline(in) {
		h := hrow{Time: r.TS.Local().Format("15:04:05"), Role: r.Role, Text: r.Text, Warn: r.Warn, Item: r.Item, Ref: r.Ref()}
		if d := r.TS.Local().Format("Mon 2 Jan 2006"); d != day {
			day, h.NewDay, h.Day = d, true, d
		}
		var js []string
		for _, l := range r.Lines {
			b, _ := json.Marshal(l)
			js = append(js, string(b))
		}
		h.JSON = strings.Join(js, "\n")
		if r.Failure != nil {
			h.Tail = r.Failure.Tail
		}
		rows = append(rows, h)
	}
	data := struct {
		Header   []string
		Rows     []hrow
		Made     string
		Degraded bool
	}{Header: Header(in), Rows: rows, Made: time.Now().Format("2006-01-02 15:04:05"), Degraded: in != nil && in.Degraded}
	return pageTmpl.Execute(w, data)
}

var pageTmpl = template.Must(template.New("page").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>SHIP timeline</title>
<style>
:root{--bg:#fff;--fg:#1c1e21;--dim:#6b7280;--line:#e5e7eb;--warn:#b45309;--warnbg:#fef3c7;--code:#f3f4f6}
@media (prefers-color-scheme:dark){:root{--bg:#14161a;--fg:#e5e7eb;--dim:#9ca3af;--line:#2a2e35;--warn:#fbbf24;--warnbg:#3a2e10;--code:#1d2026}}
body{background:var(--bg);color:var(--fg);font:14px/1.45 system-ui,sans-serif;margin:0;padding:1.5rem;max-width:70rem}
h1{font-size:1.2rem;margin:0 0 .6rem}
pre{margin:0;white-space:pre-wrap;word-break:break-word}
.head{background:var(--code);padding:.6rem .8rem;border-radius:6px;margin-bottom:1rem;font:13px/1.4 ui-monospace,monospace}
.day{color:var(--dim);margin:1rem 0 .3rem;font-weight:600}
details{border-bottom:1px solid var(--line)}
summary{display:grid;grid-template-columns:5.5rem 6rem 1fr;gap:.6rem;padding:.25rem .3rem;cursor:pointer;list-style:none}
summary::-webkit-details-marker{display:none}
.t,.r{color:var(--dim);font-family:ui-monospace,monospace;font-size:13px}
.warn summary{background:var(--warnbg)}
.warn .x{color:var(--warn);font-weight:600}
.body{padding:.3rem .3rem .6rem 12.6rem;font:12px/1.4 ui-monospace,monospace;color:var(--dim)}
.tail{background:var(--code);color:var(--fg);padding:.4rem .6rem;border-radius:4px;margin-top:.4rem}
.ref{margin-top:.2rem}
</style></head><body>
<h1>SHIP timeline</h1>
<div class="head"><pre>{{range .Header}}{{.}}
{{end}}</pre></div>
{{range .Rows}}{{if .NewDay}}<div class="day">{{.Day}}</div>{{end}}
<details class="{{if .Warn}}warn{{end}}"><summary><span class="t">{{.Time}}</span><span class="r">{{.Role}}</span><span class="x">{{.Text}}</span></summary>
<div class="body">{{if .JSON}}<pre>{{.JSON}}</pre>{{end}}{{if .Ref}}<div class="ref">from {{.Ref}}</div>{{end}}</div></details>{{if .Tail}}<div class="body"><div class="tail"><pre>{{.Tail}}</pre></div></div>{{end}}
{{end}}
<p class="t">Made {{.Made}} by ship timeline --html. Nothing here was sent anywhere.</p>
</body></html>
`))
