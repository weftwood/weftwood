package compiler

// srcsetInIsland ends the error for srcset={...} in an island.
const srcsetInIsland = "; put the picture in a server component and call it as <server:Name .../> in the island"

// takesSources reports whether an attribute of a server component takes
// []render.ImageSource.
func takesSources(tag, attr string) bool {
	return attr == "srcset" && (tag == "img" || tag == "source")
}
