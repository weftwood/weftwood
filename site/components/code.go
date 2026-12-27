package components

import (
	_ "embed"
	"strings"

	"github.com/weftwood/weftwood/site/guides"
)

//go:embed fabric.weft
var fabricSource string

// FabricCode is the source of Fabric, as the compiler reads it.
var FabricCode = guides.Highlight("weft", strings.TrimSpace(strings.TrimPrefix(fabricSource, "package components")))
