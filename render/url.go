package render

import "strings"

const unsafeURL = "#ZgotmplZ"

// SafeURL accepts relative URLs and the http, https, mailto, and tel schemes.
// It replaces other schemes and URLs containing ASCII controls with #ZgotmplZ.
// The result still needs HTML escaping before it is written to an attribute.
func SafeURL(url string) string { return safeURL(url, false) }

// SafeImageURL is SafeURL for the src of an <img>, which also accepts the cid scheme: it
// shows an image that is attached to the same email.
func SafeImageURL(url string) string { return safeURL(url, true) }

func safeURL(url string, image bool) string {
	for i := 0; i < len(url); i++ {
		if url[i] < ' ' || url[i] == 0x7f {
			return unsafeURL
		}
	}
	url = strings.Trim(url, " ")
	if i := strings.IndexAny(url, ":/?#"); i >= 0 && url[i] == ':' {
		switch strings.ToLower(url[:i]) {
		case "http", "https", "mailto", "tel":
		case "cid":
			if !image {
				return unsafeURL
			}
		default:
			return unsafeURL
		}
	}
	return url
}
