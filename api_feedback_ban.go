// api_feedback_ban.go — the feedback list is public, so it must not carry
// object-level land detail: no unit identifiers, no register figures, no
// names of the retired object-level routes. One rule, three places:
//   - POST (public and private) is refused with 400 and the offending words,
//   - PATCH resolutions likewise,
//   - the public GET skips any stored row that would still hit (belt and
//     braces for rows written before the rule or straight into the DB).
//
// ?trace=1 records are exempt: private tier only, gone after 24 h.
// Keep feedbackBanNote in step with llm.txt (api_docs_public.go).
package main

import (
	"regexp"
	"strings"
)

// feedbackWordRe — the NE public ban (nePublicWordRe) plus land-register
// vocabulary; feedbackIDRe — `KKKKK-n`, `KKKKK-n/m`, `KKKKK-.n` identifiers.
var (
	feedbackWordRe = regexp.MustCompile(`(?i)grundbuch|grundstueck|parzelle|flurst|eigent(ü|ue)mer|land.?register|\bgst\b|\bgb\b|benützungsart|benuetzungsart`)
	feedbackIDRe   = regexp.MustCompile(`\b\d{5}-\.?\d+(/\d+)?\b`)
)

const feedbackBanNote = "not stored — the feedback list is public. Please resubmit without object identifiers or register detail: name places by KG code, coordinates or H3 cell"

// feedbackBanned — every banned match across the given fields (deduplicated).
func feedbackBanned(fields ...string) []string {
	s := strings.Join(fields, "\n")
	out := nePublicBannedWords(s)
	seen := map[string]bool{}
	for _, x := range feedbackWordRe.FindAllString(s, -1) {
		if x = strings.ToLower(x); !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	if feedbackIDRe.MatchString(s) {
		out = append(out, "<kg>-<number> identifier")
	}
	return out
}
