// Package negotiate parses HTTP content negotiation headers.
package negotiate

import "strings"

// Gzip reports whether Accept-Encoding header values prefer or allow gzip.
// Explicit codings take precedence over *. Identity is acceptable by default
// and wins when explicitly preferred. When nothing matches, serve identity.
func Gzip(headers []string) bool {
	gzip, identity, wildcard := -1, -1, -1
	for _, header := range headers {
		for item := range strings.SplitSeq(header, ",") {
			coding, param, hasParam := strings.Cut(item, ";")
			q := 1000
			if hasParam {
				q = quality(strings.TrimSpace(param))
			}
			switch strings.ToLower(strings.TrimSpace(coding)) {
			case "gzip":
				gzip = combineQuality(gzip, q)
			case "identity":
				identity = combineQuality(identity, q)
			case "*":
				wildcard = combineQuality(wildcard, q)
			}
		}
	}
	if gzip == -1 {
		gzip = wildcard
	}
	return gzip > 0 && gzip >= identity
}

// Repeated exclusions still apply if another field lists the same coding.
func combineQuality(previous, q int) int {
	if previous < 0 {
		return q
	}
	return min(previous, q)
}

func quality(param string) int {
	name, value, ok := strings.Cut(param, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
		return 0
	}
	whole, fraction, _ := strings.Cut(strings.TrimSpace(value), ".")
	if (whole != "0" && whole != "1") || len(fraction) > 3 {
		return 0
	}
	q := 0
	for _, c := range fraction {
		if c < '0' || c > '9' || (whole == "1" && c != '0') {
			return 0
		}
		q = q*10 + int(c-'0')
	}
	if whole == "1" {
		return 1000
	}
	for range 3 - len(fraction) {
		q *= 10
	}
	return q
}
