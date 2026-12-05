package cli

import (
	"fmt"
	"html"
	"regexp"
	"strings"

	"github.com/bart1208/ksuite-cli/internal/api"
)

var (
	reHidden = regexp.MustCompile(`(?is)<(style|script|head|title)\b.*?</(style|script|head|title)\s*>`)
	reBlock  = regexp.MustCompile(`(?i)</?(p|div|br|tr|li|h[1-6]|blockquote|table)\b[^>]*>`)
	reTag    = regexp.MustCompile(`(?s)<[^>]*>`)
	reSpaces = regexp.MustCompile(`[ \t\r\f\v]+\n`)
	reBlank  = regexp.MustCompile(`\n{3,}`)
)

// HTMLToText turns a mail body into readable text: no tags, no styles, blocks on their own lines.
func HTMLToText(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	s = reHidden.ReplaceAllString(s, "")
	s = reBlock.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, " ", " ")
	s = reSpaces.ReplaceAllString(s, "\n")
	return strings.TrimSpace(reBlank.ReplaceAllString(s, "\n\n"))
}

// TextToHTML wraps plain text as the HTML body kMail expects.
func TextToHTML(s string) string {
	body := strings.ReplaceAll(html.EscapeString(s), "\n", "<br>")
	return `<html><body><div style="font-family: Helvetica, Arial, sans-serif; font-size: 14px;">` + body + `</div></body></html>`
}

func people(rs []api.Recipient) string {
	var parts []string
	for _, r := range rs {
		if r.Email == "" {
			continue
		}
		if r.Name != "" {
			parts = append(parts, fmt.Sprintf("%s <%s>", r.Name, r.Email))
		} else {
			parts = append(parts, r.Email)
		}
	}
	return strings.Join(parts, ", ")
}

func humanSize(n int64) string {
	f := float64(n)
	for _, unit := range []string{"B", "KB", "MB", "GB", "TB"} {
		if f < 1024 || unit == "TB" {
			if unit == "B" {
				return fmt.Sprintf("%.0f B", f)
			}
			return fmt.Sprintf("%.1f %s", f, unit)
		}
		f /= 1024
	}
	return ""
}

// shortDate turns "2026-12-03T12:58:00+0100" into "2026-12-03 12:58".
func shortDate(s string) string {
	s = strings.Replace(s, "T", " ", 1)
	if len(s) > 16 {
		s = s[:16]
	}
	return s
}
