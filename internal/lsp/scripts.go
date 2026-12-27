package lsp

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/weftwood/weftwood/compiler"
)

// declared finds which of an island's names a word in a script or shader refers
// to. inScript is false elsewhere. at is negative for another name.
func (m *module) declared(f *goFile, name string, start int) (at int, inScript bool, err error) {
	inside := func(code compiler.Name) bool { return code.At <= start && start < code.At+len(code.Text) }
	for n := range f.names.Islands {
		i := &f.names.Islands[n]
		if inside(i.Shader) {
			for _, d := range i.Declared {
				if list, _ := i.UniformUses(name); d.Text == name && slices.Contains(list, start) {
					return d.At, true, nil
				}
			}
			return -1, true, nil
		}
		if !slices.ContainsFunc(i.Code, inside) {
			continue
		}
		for _, d := range i.Declared {
			if d.Text != name {
				continue
			}
			list, err := scriptUses(i, d)
			if err != nil {
				return -1, true, err
			}
			if slices.ContainsFunc(list, func(u use) bool { return u.at == start }) {
				return d.At, true, nil
			}
		}
		return -1, true, nil
	}
	return 0, false, nil
}

const marker = "__weftName"

// scriptUses finds the uses of a declared name in the scripts and handlers of an
// island. esbuild knows the scopes of TypeScript: it replaces a name only where
// nothing declares it. So the uses are what it replaces as soon as the
// declaration is gone.
func scriptUses(i *compiler.Island, name compiler.Name) ([]use, error) {
	if !slices.ContainsFunc(i.Code, func(code compiler.Name) bool { return hasWord(code.Text, name.Text) }) {
		return nil, nil
	}
	all, without := i.Script(-1), i.Script(name.At)
	free := make(map[int]bool)
	list, _, err := undeclared(&all, name.Text)
	if err != nil {
		return nil, err
	}
	for _, u := range list {
		free[u.at] = true
	}
	list, kept, err := undeclared(&without, name.Text)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(u use) bool { return free[u.at] })
	types, err := typeUses(&without, name.Text, list, kept)
	return append(list, types...), err
}

// undeclared finds where code uses a name that it does not declare. kept has the
// offsets in code that are still there without its types and comments.
func undeclared(code *compiler.Copy, name string) (list []use, kept map[int]bool, err error) {
	result := api.Transform(code.Text, api.TransformOptions{
		Loader: api.LoaderTS, LogLevel: api.LogLevelSilent, Sourcemap: api.SourceMapExternal,
		Define: map[string]string{name: marker},
	})
	if len(result.Errors) != 0 {
		return nil, nil, fmt.Errorf("the script has an error; fix it first: %s", result.Errors[0].Text)
	}
	out, in := newText(string(result.Code)), newText(code.Text)
	from, err := sourceMap(result.Map, out, in)
	if err != nil {
		return nil, nil, err
	}
	kept = make(map[int]bool)
	for _, at := range from {
		kept[at] = true
	}
	// The first name of a line has its place at the start of the line.
	place := func(at int) (int, bool) {
		for at > 0 && out.src[at-1] == ' ' {
			if start, ok := from[at]; ok {
				return start, true
			}
			at--
		}
		start, ok := from[at]
		return start, ok
	}
	for _, at := range words(out.src, marker) {
		u := use{}
		start, ok := place(at)
		// { name } became { name: marker }, and both have the same place.
		if before, found := strings.CutSuffix(out.src[:at], name+": "); found {
			key, written := place(len(before))
			u.shorthand = !written || !ok || key == start
			if !ok {
				start, ok = key, written
			}
		}
		if ok && strings.HasPrefix(in.src[start:], name) {
			u.at, ok = code.Source(start)
		} else {
			ok = false
		}
		if !ok {
			return nil, nil, fmt.Errorf("a use of %s in the script cannot be placed", name)
		}
		list = append(list, u)
	}
	return list, kept, nil
}

var typeQuery = regexp.MustCompile(`\btypeof(?:\s|/\*(?s:.*?)\*/|//[^\n]*\n)+$`)

// typeUses finds the name in types such as ReturnType<typeof name>, which
// esbuild removes. They are certain if nothing else in the code has the name.
func typeUses(code *compiler.Copy, name string, list []use, kept map[int]bool) ([]use, error) {
	known := make(map[int]bool)
	for _, u := range list {
		known[u.at] = true
	}
	var found []use
	others := false
	for _, at := range words(code.Text, name) {
		source, ok := code.Source(at)
		if !ok || known[source] {
			continue
		}
		if kept[at] {
			others = others || !strings.HasSuffix(strings.TrimRight(code.Text[:at], " \t\r\n"), ".")
			continue
		}
		// In a comment or a string, anything can stand in the place of the name.
		probe := code.Text[:at] + "@" + code.Text[at+len(name):]
		if len(api.Transform(probe, api.TransformOptions{Loader: api.LoaderTS, LogLevel: api.LogLevelSilent}).Errors) == 0 {
			continue
		}
		if typeQuery.MatchString(code.Text[max(0, at-1000):at]) {
			found = append(found, use{at: source})
		} else {
			others = true
		}
	}
	if len(found) != 0 && others {
		return nil, fmt.Errorf("the script has the type typeof %[1]s and also uses the name %[1]s for something else; rename that first", name)
	}
	return found, nil
}

// sourceMap returns the offsets in one text for those in another.
func sourceMap(data []byte, out, in *text) (map[int]int, error) {
	var m struct{ Mappings string }
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	const digits = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	result := make(map[int]int)
	line, column := 0, 0
	for n, segments := range strings.Split(m.Mappings, ";") {
		at := 0
		for segment := range strings.SplitSeq(segments, ",") {
			var fields []int
			value, shift := 0, 0
			for _, c := range segment {
				digit := strings.IndexRune(digits, c)
				value |= digit & 31 << shift
				if shift += 5; digit&32 != 0 {
					continue
				}
				if value&1 != 0 {
					value = -value
				}
				fields = append(fields, value/2)
				value, shift = 0, 0
			}
			if len(fields) < 4 {
				continue
			}
			at, line, column = at+fields[0], line+fields[2], column+fields[3]
			result[out.offset(position{n, at})] = in.offset(position{line, column})
		}
	}
	return result, nil
}
