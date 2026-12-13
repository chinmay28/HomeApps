package discover

import (
	"html"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxName is the longest name Classify returns: the limit on an app's name.
const MaxName = 64

var titleRE = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)

// Classify decides whether an HTTP answer is something a person opens in a
// browser, and names it from the page's <title> when it has one.
//
//   - a page (2xx, HTML) is an app;
//   - a login wall (401, 403) is an app: a router's admin page looks like this;
//   - a redirect that was not followed, because it leaves the host, is an app:
//     it sends the browser to sign in somewhere;
//   - anything else is not: a JSON API, a metrics endpoint, a database's port
//     answering 400, a server error.
//
// Pure. body need only be the start of the page.
func Classify(status int, contentType string, body []byte) (name string, ok bool) {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		if isHTML(contentType, body) {
			name = Title(body)
		}
		return name, true
	case status >= 300 && status < 400:
		return "", true
	case status >= 200 && status < 300 && isHTML(contentType, body):
		return Title(body), true
	}
	return "", false
}

// isHTML trusts a declared type and sniffs only when there is none.
func isHTML(contentType string, body []byte) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil || mt == "" {
		return strings.HasPrefix(http.DetectContentType(body), "text/html")
	}
	return mt == "text/html" || mt == "application/xhtml+xml"
}

// Title is the text of a page's <title>, as one line of at most MaxName
// characters with entities decoded; "" when there is none. Pure.
func Title(page []byte) string {
	m := titleRE.FindSubmatch(page)
	if m == nil {
		return ""
	}
	text := strings.ToValidUTF8(html.UnescapeString(string(m[1])), "")
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > MaxName {
		text = strings.TrimSpace(string([]rune(text)[:MaxName]))
	}
	return text
}
