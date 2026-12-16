// search_privacy.go — what a reader types into a search box is not kept.
//
// The routes below take free text (a name, an address, a pasted position). For them:
//
//   - the access log line and the in-flight table hold the PATH only — no query string, so no
//     `q`, no `near=`/`c=` position either (searchLogURL; api.go, main.go);
//   - no error line quotes the text;
//   - an answer to a request that carried a query is `Cache-Control: private, no-store`, so no
//     shared cache keeps the URL (searchSeal, through loggingResponseWriter.noStore);
//   - the parameters may come in a POST body instead (JSON object or form), so the text stays
//     out of URLs — and with them out of every proxy log in front of us (searchBodyParams).
//
// Nothing here stores anything. TestSearchTextNotLogged greps the log of a run over all routes.
// Keep /datenschutz §2.1 and llm.txt ("kept of a search question: nothing") in step.
package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// searchTextPath — routes whose query is typed text.
func searchTextPath(p string) bool {
	switch p {
	case "/api/v1/addresses/search", "/api/v1/toponyms/search", "/api/v1/toponyms", "/api/v1/lookup",
		"/api/v1/ne/glyph/admin", "/api/v1/find", "/api/v1/coord",
		"/api/v1/natura2000/search", "/api/v1/legal/search":
		return true
	}
	return strings.HasPrefix(p, "/api/v1/search/")
}

// searchLogURL — a URL as logs and the in-flight table may hold it.
func searchLogURL(u *url.URL) string {
	if searchTextPath(u.Path) {
		return u.Path
	}
	return neUpRedact(acctURL(u))
}

// searchSeal — headers of an answer to typed text.
func searchSeal(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Del("ETag")
}

const searchBodyMax = 8 << 10

// searchBodyParams — POST on a search route: the body's parameters (a flat JSON object, or a
// form) join the query and the request goes on as a GET. false = the body was not understood
// (answered 400).
func searchBodyParams(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, searchBodyMax))
	if err != nil {
		apiError(w, "body too large (8 KB)", http.StatusRequestEntityTooLarge)
		return false
	}
	q := r.URL.Query()
	if strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
		var m map[string]interface{}
		if json.Unmarshal(body, &m) != nil {
			apiError(w, `body: a JSON object such as {"q":"…","limit":8}`, 400)
			return false
		}
		for k, v := range m {
			switch t := v.(type) {
			case string:
				q.Set(k, t)
			case float64:
				q.Set(k, strconv.FormatFloat(t, 'f', -1, 64))
			case bool:
				q.Set(k, strconv.FormatBool(t))
			case []interface{}:
				parts := make([]string, 0, len(t))
				for _, e := range t {
					switch x := e.(type) {
					case string:
						parts = append(parts, x)
					case float64:
						parts = append(parts, strconv.FormatFloat(x, 'f', -1, 64))
					}
				}
				q.Set(k, strings.Join(parts, ","))
			}
		}
	} else if len(body) > 0 {
		f, err := url.ParseQuery(string(body))
		if err != nil {
			apiError(w, `body: a JSON object such as {"q":"…"} or a form (q=…)`, 400)
			return false
		}
		for k, v := range f {
			if len(v) > 0 {
				q.Set(k, v[0])
			}
		}
	}
	r.URL.RawQuery = q.Encode()
	r.Method = http.MethodGet
	r.Body = http.NoBody
	return true
}
