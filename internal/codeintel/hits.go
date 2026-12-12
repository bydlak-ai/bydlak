package codeintel

import (
	"strconv"
	"strings"
)

// SearchHit is one hit of a search_code result, as the text shows it.
type SearchHit struct {
	Path    string `json:"path"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Reason  string `json:"reason"`
	Label   string `json:"label,omitempty"`
	Snippet string `json:"snippet"`
}

// ParseSearchHits reads the hits back out of search_code's text, in rank
// order, with the same block rules filterSearch applies: a hit runs from its
// numbered title line to the blank line before the next title, inside the
// repository-data fence. Text without hits gives none.
func ParseSearchHits(text string) []SearchHit {
	lines := strings.Split(text, "\n")
	open, closing := -1, -1
	for i, l := range lines {
		if strings.HasPrefix(l, fenceOpenPrefix) {
			open = i
			break
		}
	}
	for i := len(lines) - 1; i > open; i-- {
		if lines[i] == fenceClose {
			closing = i
			break
		}
	}
	if open < 0 || closing < 0 {
		return nil
	}
	var hits []SearchHit
	var body [][]string
	for i := open + 1; i < closing; i++ {
		l := lines[i]
		if m := searchTitle.FindStringSubmatch(l); m != nil && m[1] == strconv.Itoa(len(hits)+1) && (i == open+1 || lines[i-1] == "") {
			if h, ok := parseTitle(m[2], m[3]); ok {
				hits = append(hits, h)
				body = append(body, nil)
				continue
			}
		}
		if len(hits) > 0 {
			body[len(body)-1] = append(body[len(body)-1], l)
		}
	}
	for i := range hits {
		b := body[i]
		for len(b) > 0 && b[len(b)-1] == "" {
			b = b[:len(b)-1]
		}
		hits[i].Snippet = strings.Join(b, "\n")
	}
	return hits
}

// parseTitle splits a title's tail ":start-end (reason) label".
func parseTitle(path, rest string) (SearchHit, bool) {
	h := SearchHit{Path: path}
	rest = strings.TrimPrefix(rest, ":")
	span, rest, ok := strings.Cut(rest, " (")
	if !ok {
		return h, false
	}
	a, b, ok := strings.Cut(span, "-")
	if !ok {
		return h, false
	}
	var err error
	if h.Start, err = strconv.Atoi(a); err != nil {
		return h, false
	}
	if h.End, err = strconv.Atoi(b); err != nil {
		return h, false
	}
	h.Reason, h.Label, ok = strings.Cut(rest, ")")
	if !ok {
		return h, false
	}
	h.Label = strings.TrimPrefix(h.Label, " ")
	return h, true
}
