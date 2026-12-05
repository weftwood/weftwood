// Package client embeds the Weftwood browser runtime so Go tools can bundle it
// without Node.js or a node_modules directory.
package client

import _ "embed"

// ImportPath is the module specifier island code uses to import the runtime.
const ImportPath = "@weftwood/runtime"

// Source is the runtime's ES module source (client/src/index.js).
//
//go:embed src/index.js
var Source string
