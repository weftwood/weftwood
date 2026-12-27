package webtest

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"net/url"
	"slices"
	"strings"
)

// policy is the part of a Content-Security-Policy that decides which scripts
// run and where forms go: one map of directives for each header.
type policy []map[string][]string

func parsePolicies(headers []string) policy {
	var out policy
	for _, header := range headers {
		for one := range strings.SplitSeq(header, ",") {
			directives := map[string][]string{}
			for d := range strings.SplitSeq(one, ";") {
				words := strings.Fields(d)
				if len(words) == 0 {
					continue
				}
				if name := strings.ToLower(words[0]); directives[name] == nil {
					directives[name] = append([]string{}, words[1:]...)
				}
			}
			if len(directives) > 0 {
				out = append(out, directives)
			}
		}
	}
	return out
}

// directive returns the directive that governs name, and whether there is one.
func directive(d map[string][]string, name string) ([]string, bool) {
	names := []string{name}
	if strings.HasPrefix(name, "script-src") {
		names = append(names, "script-src")
	}
	if name != "form-action" {
		names = append(names, "default-src")
	}
	for _, n := range names {
		if s, ok := d[n]; ok {
			return s, true
		}
	}
	return nil, false
}

func (p policy) inline(name, code, nonce string) bool {
	for _, d := range p {
		list, ok := directive(d, name)
		if !ok || nonce != "" && slices.Contains(list, "'nonce-"+nonce+"'") {
			continue
		}
		strict := false
		allowed := false
		for _, s := range list {
			alg, want, _ := strings.Cut(strings.Trim(s, "'"), "-")
			var sum []byte
			switch strings.ToLower(alg) {
			case "nonce":
				strict = true
				continue
			case "sha256":
				h := sha256.Sum256([]byte(code))
				sum = h[:]
			case "sha384":
				h := sha512.Sum384([]byte(code))
				sum = h[:]
			case "sha512":
				h := sha512.Sum512([]byte(code))
				sum = h[:]
			default:
				continue
			}
			strict = true
			// Hashes cover onclick and the like only with 'unsafe-hashes'.
			if base64.StdEncoding.EncodeToString(sum) == want && (name != "script-src-attr" || slices.Contains(list, "'unsafe-hashes'")) {
				allowed = true
			}
		}
		if !allowed && (strict || !slices.Contains(list, "'unsafe-inline'")) {
			return false
		}
	}
	return true
}

func (p policy) allows(name, rawURL, nonce string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	for _, d := range p {
		list, ok := directive(d, name)
		if !ok || nonce != "" && slices.Contains(list, "'nonce-"+nonce+"'") {
			continue
		}
		if !slices.ContainsFunc(list, func(s string) bool { return sourceMatches(s, u) }) {
			return false
		}
	}
	return true
}

func sourceMatches(source string, u *url.URL) bool {
	switch s := strings.ToLower(source); {
	case s == "'self'":
		return sameOrigin(u)
	case s == "*":
		return u.Scheme == "https" || u.Scheme == "http"
	case strings.HasPrefix(s, "'"):
		return false
	case strings.HasSuffix(s, ":"):
		return u.Scheme == strings.TrimSuffix(s, ":")
	default:
		scheme, rest, ok := strings.Cut(s, "://")
		if !ok {
			scheme, rest = "", s
		}
		host, path, _ := strings.Cut(rest, "/")
		if scheme != "" && scheme != u.Scheme && !(scheme == "http" && u.Scheme == "https") {
			return false
		}
		if name, ok := strings.CutPrefix(host, "*."); ok {
			if !strings.HasSuffix(u.Host, "."+name) {
				return false
			}
		} else if host != u.Host {
			return false
		}
		return path == "" || u.Path == "/"+path || strings.HasSuffix(path, "/") && strings.HasPrefix(u.Path, "/"+path)
	}
}
