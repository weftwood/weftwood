package mail

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
)

// node is an element, or a text run when tag is empty.
type node struct {
	tag      string
	attrs    map[string]string
	text     string
	children []*node
}

const maxDepth = 500

var (
	voidTags = words("area base br col embed hr img input link meta param source track wbr")
	rawTags  = words("style title")
	// Mail clients drop these, or refuse the whole message.
	bannedTags = words("applet audio base button embed form frame frameset iframe input link math noscript object optgroup option plaintext script select svg template textarea video xmp")
	urlAttrs   = words("action background cite classid codebase data dynsrc formaction href icon itemid longdesc lowsrc manifest poster profile src usemap")

	tagName    = regexp.MustCompile(`^[a-z][a-z0-9-]*`)
	attribute  = regexp.MustCompile(`^\s+([^\s"'<>/=]+)(?:="([^"]*)")?`)
	hiddenRule = regexp.MustCompile(`(?i)(?:^|;)\s*display\s*:\s*none`)
)

func words(s string) map[string]bool {
	set := make(map[string]bool)
	for word := range strings.FieldsSeq(s) {
		set[word] = true
	}
	return set
}

// parse reads the HTML that compiled components write. It is strict on
// purpose: markup a browser would have to repair is an error here.
func parse(src string) (*node, error) {
	root := &node{}
	stack := []*node{root}
	for src != "" {
		top := stack[len(stack)-1]
		lt := strings.IndexByte(src, '<')
		if lt != 0 {
			if lt < 0 {
				lt = len(src)
			}
			top.children = append(top.children, &node{text: html.UnescapeString(src[:lt])})
			src = src[lt:]
			continue
		}
		var ok bool
		switch {
		case strings.HasPrefix(src, "<!--"):
			if _, src, ok = strings.Cut(src[4:], "-->"); !ok {
				return nil, errors.New("unclosed comment")
			}
		case strings.HasPrefix(src, "<!"):
			if _, src, ok = strings.Cut(src, ">"); !ok {
				return nil, errors.New("unclosed declaration")
			}
		case strings.HasPrefix(src, "</"):
			name := tagName.FindString(src[2:])
			src, ok = strings.CutPrefix(src[2+len(name):], ">")
			if !ok || name == "" || name != top.tag {
				return nil, fmt.Errorf("unexpected closing tag </%s>", name)
			}
			stack = stack[:len(stack)-1]
		default:
			el, rest, err := openTag(src[1:])
			if err != nil {
				return nil, err
			}
			src = rest
			top.children = append(top.children, el)
			switch {
			case voidTags[el.tag]:
			case rawTags[el.tag]:
				var body string
				if body, src, ok = strings.Cut(src, "</"+el.tag+">"); !ok {
					return nil, fmt.Errorf("unclosed <%s>", el.tag)
				}
				el.children = []*node{{text: html.UnescapeString(body)}}
			default:
				if len(stack) == maxDepth {
					return nil, errors.New("elements are nested too deeply")
				}
				stack = append(stack, el)
			}
		}
	}
	if len(stack) > 1 {
		return nil, fmt.Errorf("unclosed <%s>", stack[len(stack)-1].tag)
	}
	return root, nil
}

func openTag(src string) (*node, string, error) {
	el := &node{tag: tagName.FindString(src), attrs: make(map[string]string)}
	if el.tag == "" {
		return nil, "", errors.New("malformed tag")
	}
	if bannedTags[el.tag] {
		return nil, "", fmt.Errorf("<%s> does not work in email", el.tag)
	}
	src = src[len(el.tag):]
	for {
		m := attribute.FindStringSubmatch(src)
		if m == nil {
			break
		}
		src = src[len(m[0]):]
		name, value := strings.ToLower(m[1]), html.UnescapeString(m[2])
		if err := checkAttr(el.tag, name, value); err != nil {
			return nil, "", err
		}
		el.attrs[name] = value
	}
	src = strings.TrimLeft(src, " \t\r\n")
	src = strings.TrimPrefix(src, "/")
	src, ok := strings.CutPrefix(src, ">")
	if !ok {
		return nil, "", fmt.Errorf("malformed <%s> tag", el.tag)
	}
	return el, src, nil
}

// checkAttr never puts a value in its error: links in emails carry secrets,
// and errors end up in logs.
func checkAttr(tag, name, value string) error {
	switch {
	case name == "data-island":
		return fmt.Errorf("<%s> is an island, which does not work in email", tag)
	case strings.HasPrefix(name, "on"), name == "srcdoc", name == "srcset":
		return fmt.Errorf("%s on <%s> does not work in email", name, tag)
	case name == "http-equiv" && !strings.EqualFold(value, "content-type") && !strings.EqualFold(value, "x-ua-compatible"):
		return fmt.Errorf("http-equiv on <%s> does not work in email", tag)
	case !urlAttrs[name]:
		return nil
	}
	if value == "#ZgotmplZ" {
		return fmt.Errorf("%s on <%s> has an unsafe URL", name, tag)
	}
	if strings.HasPrefix(value, "#") && (name == "href" || name == "usemap") {
		return nil
	}
	if u, err := url.Parse(value); err == nil {
		switch u.Scheme {
		case "http", "https":
			if u.Hostname() != "" {
				return nil
			}
		case "mailto", "tel":
			if name == "href" && u.Opaque != "" {
				return nil
			}
		case "cid":
			if tag == "img" && name == "src" {
				if id, ok := contentID(value); ok && validContentID(id) {
					return nil
				}
				return fmt.Errorf("%s on <%s> has an invalid cid URL", name, tag)
			}
		}
	}
	return fmt.Errorf("%s on <%s> must be an absolute URL", name, tag)
}

// validContentID reports whether id means the same in a header and in a cid URL. A
// percent sign does not: mail clients decode it in the URL only.
func validContentID(id string) bool {
	return id != "" && len(id) <= 255 && ascii(id) && !strings.ContainsAny(id, " <>\"\\?/#%")
}

// contentID returns the ID of a cid URL.
func contentID(url string) (id string, ok bool) {
	url = strings.Trim(url, " \t\r\n\f")
	if len(url) < 4 || !strings.EqualFold(url[:4], "cid:") {
		return "", false
	}
	return url[4:], true
}

// Unlike parse, these also read HTML that was not written by a component.
var (
	imageTag  = regexp.MustCompile(`(?is)<!--.*?-->|<img[\s/]((?:"[^"]*"|'[^']*'|[^"'>])*)>`)
	imageAttr = regexp.MustCompile(`([^\s"'<>/=]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?`)
)

// imageIDs returns the IDs that the <img> tags of src take from attachments.
func imageIDs(src string) (ids []string) {
	for _, tag := range imageTag.FindAllStringSubmatch(src, -1) {
		for _, attr := range imageAttr.FindAllStringSubmatch(tag[1], -1) {
			if strings.EqualFold(attr[1], "src") {
				if id, ok := contentID(html.UnescapeString(attr[2] + attr[3] + attr[4])); ok {
					ids = append(ids, id)
				}
				break // browsers take the first
			}
		}
	}
	return ids
}

func (n *node) find(tag string) *node {
	if n.tag == tag {
		return n
	}
	for _, child := range n.children {
		if found := child.find(tag); found != nil {
			return found
		}
	}
	return nil
}

func (n *node) hidden() bool {
	_, hidden := n.attrs["hidden"]
	return hidden || hiddenRule.MatchString(n.attrs["style"])
}
